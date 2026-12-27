package main

import (
	"bytes"
	"crypto/ed25519"
	"crypto/x509"
	"encoding/base64"
	"encoding/pem"
	"os"
	"strings"
	"testing"
)

const words = `[
  {"version": "0.3.0", "date": "2027-01-15",
   "en": {"new": ["Find *every* photo.", "A knocking sound."], "better": [], "fixed": ["It stops ringing."]},
   "sw": {"new": ["Pata picha zote.", "Sauti ya hodi."], "better": [], "fixed": ["Inaacha kuita."]}},
  {"version": "0.2.0", "date": "2026-12-23",
   "en": {"new": ["A new name."]}, "sw": {"new": ["Jina jipya."]}}
]`

// project is a directory holding the words and a key pair, made the way
// wails3 updater genkey makes one.
func project(t *testing.T) ed25519.PrivateKey {
	t.Helper()
	t.Chdir(t.TempDir())
	public, private, err := ed25519.GenerateKey(nil)
	if err != nil {
		t.Fatal(err)
	}
	privateDER, err := x509.MarshalPKCS8PrivateKey(private)
	if err != nil {
		t.Fatal(err)
	}
	publicDER, err := x509.MarshalPKIXPublicKey(public)
	if err != nil {
		t.Fatal(err)
	}
	write(t, "whats-new.json", []byte(words))
	write(t, "test.key", pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: privateDER}))
	write(t, "test.key.pub", pem.EncodeToMemory(&pem.Block{Type: "PUBLIC KEY", Bytes: publicDER}))
	return private
}

func write(t *testing.T, name string, content []byte) {
	t.Helper()
	if err := os.WriteFile(name, content, 0o600); err != nil {
		t.Fatal(err)
	}
}

func TestAReleaseWithoutWordsIsRefused(t *testing.T) {
	project(t)
	if err := run([]string{"check", "-version", "0.3.0"}, &bytes.Buffer{}); err != nil {
		t.Errorf("a version with words was refused: %v", err)
	}
	for _, command := range []string{"check", "notes"} {
		err := run([]string{command, "-version", "0.4.0"}, &bytes.Buffer{})
		if err == nil || !strings.Contains(err.Error(), "no words for 0.4.0") {
			t.Errorf("%s of a version without words said %v", command, err)
		}
	}
	write(t, "whats-new.json", []byte(strings.Replace(words, "2027-01-15", "soon", 1)))
	if err := run([]string{"check", "-version", "0.3.0"}, &bytes.Buffer{}); err == nil {
		t.Error("words breaking a rule passed the check")
	}
}

func TestWhatIsSignedOpensWithThePublicKeyOnly(t *testing.T) {
	project(t)
	if err := run([]string{"sign", "-key", "test.key", "-out", "signed.json"}, &bytes.Buffer{}); err != nil {
		t.Fatal(err)
	}
	open := []string{"open", "-publickey", "test.key.pub", "-file", "signed.json"}
	if err := run(open, &bytes.Buffer{}); err != nil {
		t.Errorf("what was just signed does not open: %v", err)
	}

	signed, err := os.ReadFile("signed.json")
	if err != nil {
		t.Fatal(err)
	}
	project(t) // another key
	write(t, "signed.json", signed)
	if err := run(open, &bytes.Buffer{}); err == nil {
		t.Error("it opened with a key it was not signed for")
	}
}

func TestTheNotesAreTheEnglishWordsWithoutEmptyGroups(t *testing.T) {
	project(t)
	var out bytes.Buffer
	if err := run([]string{"notes", "-version", "0.3.0"}, &out); err != nil {
		t.Fatal(err)
	}
	// The stars are words here, not Markdown.
	want := "## New\n\n- Find \\*every\\* photo.\n- A knocking sound.\n\n## Fixed\n\n- It stops ringing.\n\n"
	if out.String() != want {
		t.Errorf("notes are\n%s\nwant\n%s", out.String(), want)
	}
}

// The same forms Wails reads its -key from, since one secret signs both.
func TestTheKeyIsReadInEveryFormWailsReads(t *testing.T) {
	key := project(t)
	write(t, "raw", []byte(base64.StdEncoding.EncodeToString(key)+"\n"))
	write(t, "seed", []byte(base64.StdEncoding.EncodeToString(key.Seed())+"\n"))
	for _, name := range []string{"test.key", "raw", "seed"} {
		got, err := readKey(name)
		if err != nil || !key.Equal(got) {
			t.Errorf("%s was not read as the key: %v", name, err)
		}
	}
	for _, name := range []string{"whats-new.json", "test.key.pub", "missing"} {
		if _, err := readKey(name); err == nil {
			t.Errorf("%s was read as a private key", name)
		}
	}
}

func TestAnythingElseIsRefused(t *testing.T) {
	project(t)
	for _, args := range [][]string{nil, {"publish"}, {"check"}, {"check", "-version", "0.3.0", "extra"}, {"sign", "-key", "test.key"}} {
		if err := run(args, &bytes.Buffer{}); err == nil {
			t.Errorf("%q was accepted", args)
		}
	}
}
