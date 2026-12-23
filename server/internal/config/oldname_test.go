package config_test

import (
	"strings"
	"testing"

	"github.com/AnoRebel/baraza/server/internal/config"
)

// An operator whose .env still says TDC_DATABASE_URL must be told the new
// name, not left with a half-configured server.
func TestEnvPrefixIgnoresOldName(t *testing.T) {
	t.Setenv("TDC_DATABASE_URL", "postgres://u:p@localhost/db")
	t.Setenv("BARAZA_DATABASE_URL", "")

	_, err := config.Load("")
	if err == nil {
		t.Fatal("the old TDC_ name was accepted")
	}
	if !strings.Contains(err.Error(), "BARAZA_DATABASE_URL") {
		t.Errorf("error %q does not name BARAZA_DATABASE_URL", err)
	}
}

func TestDefaultsIntroduceBaraza(t *testing.T) {
	d := config.Default()
	if d.Server.Name != "Baraza" || d.Server.Description != "A community on Baraza" {
		t.Errorf("defaults are %q / %q", d.Server.Name, d.Server.Description)
	}
}
