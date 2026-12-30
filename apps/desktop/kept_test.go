package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestItStartsOnTheBarazaLastUsed(t *testing.T) {
	home := t.TempDir()
	for _, name := range []string{"XDG_CONFIG_HOME", "HOME", "AppData"} {
		t.Setenv(name, home)
	}
	path := serversPath()
	if !strings.HasPrefix(path, home) {
		t.Fatalf("the barazas are kept at %q, outside the folder of this test", path)
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(`{"servers":["https://one.example"],"current":"https://one.example"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if got := newAPIService().CurrentServer(); got != "https://one.example" {
		t.Errorf("it starts on %q", got)
	}
}
