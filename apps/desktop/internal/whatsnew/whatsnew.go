/*
Package whatsnew reads the words written by hand for each release: what is
new, better and fixed, in English and Swahili.

They reach an installed application over the network, so they are signed with
the key updates are signed with, and held to the same rules on both sides:
whoever can change a download still cannot put words in front of anybody.
*/
package whatsnew

import (
	"bytes"
	"crypto/ed25519"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"io"
	"regexp"
	"strings"
	"time"
	"unicode/utf8"

	"golang.org/x/mod/semver"
)

// MaxSize is the most a published file may be, in bytes: far more than years
// of releases need, and little enough to read whole.
const MaxSize = 256 << 10

const (
	maxLines      = 12
	maxCharacters = 200
)

/*
firstLine goes before the words in what is signed, naming what they are. The
key signs updates too, and this is what keeps a signature made for one from
passing for the other.
*/
const firstLine = "baraza whats-new v1\n"

// Version is what one release says about itself.
type Version struct {
	Version string `json:"version"`
	Date    string `json:"date"`
	En      Lines  `json:"en"`
	Sw      Lines  `json:"sw"`
}

// Lines are the words in one language. They are text, never HTML or Markdown.
type Lines struct {
	New    []string `json:"new"`
	Better []string `json:"better"`
	Fixed  []string `json:"fixed"`
}

// published is the file a release carries: the words exactly as they were
// signed, which is why they are text inside it rather than part of it.
type published struct {
	Words     string `json:"words"`
	Signature string `json:"signature"`
}

var plainVersion = regexp.MustCompile(`^(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)$`)

/*
Parse reads the words as they are written for a release, newest first,
refusing any that break a rule.

A name it does not know is refused too: a misspelt group would otherwise be
dropped without a word, and the release go out missing its lines.
*/
func Parse(words []byte) ([]Version, error) {
	// Decoding would quietly replace what is not UTF-8, and signing would then
	// be over other bytes than were published.
	if !utf8.Valid(words) {
		return nil, errors.New("the words are not UTF-8 text")
	}
	decoder := json.NewDecoder(bytes.NewReader(words))
	decoder.DisallowUnknownFields()
	var all []Version
	if err := decoder.Decode(&all); err != nil {
		return nil, fmt.Errorf("the words cannot be read: %w", err)
	}
	if _, err := decoder.Token(); err != io.EOF {
		return nil, errors.New("there is something after the list of versions")
	}
	return checked(all)
}

// checked gives the versions back if they keep the rules.
func checked(all []Version) ([]Version, error) {
	if len(all) == 0 {
		return nil, errors.New("there are no versions in the words")
	}
	for i, v := range all {
		if err := v.check(); err != nil {
			return nil, err
		}
		if i == 0 {
			continue
		}
		switch order := compare(all[i-1].Version, v.Version); {
		case order == 0:
			return nil, fmt.Errorf("%s is there twice", v.Version)
		case order < 0:
			return nil, fmt.Errorf("%s comes after %s, and the versions go newest first", v.Version, all[i-1].Version)
		}
	}
	return all, nil
}

func (v Version) check() error {
	if !plainVersion.MatchString(v.Version) {
		return fmt.Errorf("%q is not a plain version, like 0.3.0", v.Version)
	}
	if _, err := time.Parse(time.DateOnly, v.Date); err != nil {
		return fmt.Errorf("%s: %q is not a date, like 2027-01-15", v.Version, v.Date)
	}
	lines := 0
	for _, group := range []struct {
		name   string
		en, sw []string
	}{
		{"new", v.En.New, v.Sw.New},
		{"better", v.En.Better, v.Sw.Better},
		{"fixed", v.En.Fixed, v.Sw.Fixed},
	} {
		if len(group.en) != len(group.sw) {
			return fmt.Errorf("%s: %q has %d lines in English and %d in Swahili", v.Version, group.name, len(group.en), len(group.sw))
		}
		if len(group.en) > maxLines {
			return fmt.Errorf("%s: %q has more than %d lines", v.Version, group.name, maxLines)
		}
		lines += len(group.en)
		for i := range group.en {
			for _, line := range []string{group.en[i], group.sw[i]} {
				if err := checkLine(line); err != nil {
					return fmt.Errorf("%s: line %d of %q: %w", v.Version, i+1, group.name, err)
				}
			}
		}
	}
	if lines == 0 {
		return fmt.Errorf("%s has no lines", v.Version)
	}
	return nil
}

func checkLine(line string) error {
	switch {
	case strings.TrimSpace(line) == "":
		return errors.New("a line is empty")
	case utf8.RuneCountInString(line) > maxCharacters:
		return fmt.Errorf("it is longer than %d characters", maxCharacters)
	case strings.ContainsAny(line, "\n\r\v\f\u0085\u2028\u2029"):
		return errors.New("it has a line break in it")
	case strings.Contains(line, "<"):
		return errors.New(`it may not have "<" in it`)
	}
	return nil
}

// Sign makes the file a release publishes. Words that Open would refuse are
// refused here, where somebody can still put them right.
func Sign(words []byte, key ed25519.PrivateKey) ([]byte, error) {
	if _, err := Parse(words); err != nil {
		return nil, err
	}
	signature := ed25519.Sign(key, append([]byte(firstLine), words...))
	file, err := json.Marshal(published{
		Words:     string(words),
		Signature: base64.StdEncoding.EncodeToString(signature),
	})
	if err != nil {
		return nil, err
	}
	if len(file) > MaxSize {
		return nil, tooLarge()
	}
	return file, nil
}

/*
Open reads a published file, and gives its words only if the key signed them
and they keep the rules.

Names it does not know are passed over here, unlike in Parse: a copy installed
today still has to read the words of a release that says more.
*/
func Open(file []byte, publicKeyPEM []byte) ([]Version, error) {
	if len(file) > MaxSize {
		return nil, tooLarge()
	}
	key, err := publicKey(publicKeyPEM)
	if err != nil {
		return nil, err
	}
	var p published
	if err := json.Unmarshal(file, &p); err != nil {
		return nil, fmt.Errorf("the published words cannot be read: %w", err)
	}
	signature, err := base64.StdEncoding.DecodeString(p.Signature)
	if err != nil {
		return nil, fmt.Errorf("the signature cannot be read: %w", err)
	}
	if !ed25519.Verify(key, []byte(firstLine+p.Words), signature) {
		return nil, errors.New("the signature does not hold, so these are not words from Baraza")
	}
	var all []Version
	if err := json.Unmarshal([]byte(p.Words), &all); err != nil {
		return nil, fmt.Errorf("the words cannot be read: %w", err)
	}
	return checked(all)
}

func tooLarge() error {
	return fmt.Errorf("the published words are larger than %d KB", MaxSize>>10)
}

func publicKey(text []byte) (ed25519.PublicKey, error) {
	block, _ := pem.Decode(text)
	if block == nil {
		return nil, errors.New("the public key is not a PEM file")
	}
	parsed, err := x509.ParsePKIXPublicKey(block.Bytes)
	if err != nil {
		return nil, fmt.Errorf("the public key cannot be read: %w", err)
	}
	key, ok := parsed.(ed25519.PublicKey)
	if !ok {
		return nil, fmt.Errorf("the public key is a %T, and an Ed25519 one is needed", parsed)
	}
	return key, nil
}

// Between is what somebody running one version has not seen of another: every
// version after the first, up to and with the second, in the order given.
func Between(all []Version, after, upTo string) []Version {
	var missed []Version
	for _, v := range all {
		if compare(v.Version, after) > 0 && compare(v.Version, upTo) <= 0 {
			missed = append(missed, v)
		}
	}
	return missed
}

// compare orders versions as numbers, so that 0.10.0 is newer than 0.9.0.
func compare(a, b string) int {
	return semver.Compare("v"+a, "v"+b)
}
