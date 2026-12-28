/*
Command whats-new is what a release does with whats-new.json, the words written
by hand for each version. It reads the file from the directory it is run in,
which is the root of the repository:

	whats-new check -version 0.3.0
	whats-new sign -key baraza.key -out baraza-whats-new.json
	whats-new open -publickey baraza.key.pub -file baraza-whats-new.json
	whats-new notes -version 0.3.0
*/
package main

import (
	"crypto/ed25519"
	"crypto/x509"
	"encoding/base64"
	"encoding/pem"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"strings"

	"github.com/AnoRebel/baraza/apps/desktop/internal/whatsnew"
)

const source = "whats-new.json"

func main() {
	if err := run(os.Args[1:], os.Stdout); err != nil {
		fmt.Fprintln(os.Stderr, "whats-new:", err)
		os.Exit(1)
	}
}

func run(args []string, out io.Writer) error {
	if len(args) == 0 {
		return errors.New("say what to do: check, sign, open or notes")
	}
	switch command, rest := args[0], args[1:]; command {
	case "check":
		values, err := options(command, rest, "version")
		if err != nil {
			return err
		}
		_, err = wordsFor(values["version"])
		return err
	case "sign":
		values, err := options(command, rest, "key", "out")
		if err != nil {
			return err
		}
		return sign(values["key"], values["out"])
	case "open":
		values, err := options(command, rest, "publickey", "file")
		if err != nil {
			return err
		}
		return open(values["publickey"], values["file"])
	case "notes":
		values, err := options(command, rest, "version")
		if err != nil {
			return err
		}
		version, err := wordsFor(values["version"])
		if err != nil {
			return err
		}
		_, err = io.WriteString(out, notes(version.En))
		return err
	default:
		return fmt.Errorf("%q is not something this does: check, sign, open or notes", command)
	}
}

// options reads a command's flags, every one of which it needs.
func options(command string, args []string, names ...string) (map[string]string, error) {
	flags := flag.NewFlagSet(command, flag.ContinueOnError)
	flags.SetOutput(io.Discard)
	for _, name := range names {
		flags.String(name, "", "")
	}
	if err := flags.Parse(args); err != nil {
		return nil, err
	}
	if flags.NArg() > 0 {
		return nil, fmt.Errorf("%s does not take %q", command, flags.Arg(0))
	}
	values := map[string]string{}
	for _, name := range names {
		values[name] = flags.Lookup(name).Value.String()
		if values[name] == "" {
			return nil, fmt.Errorf("%s needs -%s", command, name)
		}
	}
	return values, nil
}

func wordsFor(version string) (whatsnew.Version, error) {
	words, err := os.ReadFile(source)
	if err != nil {
		return whatsnew.Version{}, err
	}
	all, err := whatsnew.Parse(words)
	if err != nil {
		return whatsnew.Version{}, fmt.Errorf("%s: %w", source, err)
	}
	for _, v := range all {
		if v.Version == version {
			return v, nil
		}
	}
	return whatsnew.Version{}, fmt.Errorf("%s has no words for %s; write what is new in it, in English and Swahili", source, version)
}

func sign(keyPath, out string) error {
	key, err := readKey(keyPath)
	if err != nil {
		return err
	}
	words, err := os.ReadFile(source)
	if err != nil {
		return err
	}
	signed, err := whatsnew.Sign(words, key)
	if err != nil {
		return fmt.Errorf("%s: %w", source, err)
	}
	return os.WriteFile(out, signed, 0o644)
}

func open(publicKeyPath, path string) error {
	key, err := os.ReadFile(publicKeyPath)
	if err != nil {
		return err
	}
	signed, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	if _, err := whatsnew.Open(signed, key); err != nil {
		return fmt.Errorf("%s: %w", path, err)
	}
	return nil
}

/*
readKey reads the private key in every form wails3 updater manifest reads its
own -key from, since one secret signs both: a PKCS#8 PEM file, or base64 of the
raw key or its seed. Wails keeps its reader to itself. No error says anything
of what the file held.
*/
func readKey(path string) (ed25519.PrivateKey, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	if block, _ := pem.Decode(raw); block != nil {
		if parsed, err := x509.ParsePKCS8PrivateKey(block.Bytes); err == nil {
			if key, ok := parsed.(ed25519.PrivateKey); ok {
				return key, nil
			}
		}
	} else if decoded, err := base64.StdEncoding.DecodeString(strings.TrimSpace(string(raw))); err == nil {
		switch len(decoded) {
		case ed25519.PrivateKeySize:
			return ed25519.PrivateKey(decoded), nil
		case ed25519.SeedSize:
			return ed25519.NewKeyFromSeed(decoded), nil
		}
	}
	return nil, fmt.Errorf("%s is not an Ed25519 private key", path)
}

// asWritten keeps a line reading on the release page as it does in the
// application, where nothing in it is Markdown.
var asWritten = strings.NewReplacer(
	`\`, `\\`, "`", "\\`", `*`, `\*`, `_`, `\_`, `~`, `\~`,
	`[`, `\[`, `]`, `\]`, `#`, `\#`, `&`, `\&`,
)

func notes(lines whatsnew.Lines) string {
	var page strings.Builder
	for _, group := range []struct {
		heading string
		lines   []string
	}{{"New", lines.New}, {"Better", lines.Better}, {"Fixed", lines.Fixed}} {
		if len(group.lines) == 0 {
			continue
		}
		page.WriteString("## " + group.heading + "\n\n")
		for _, line := range group.lines {
			page.WriteString("- " + asWritten.Replace(line) + "\n")
		}
		page.WriteString("\n")
	}
	return page.String()
}
