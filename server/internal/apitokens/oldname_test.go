package apitokens_test

import (
	"testing"

	"github.com/AnoRebel/baraza/server/internal/apitokens"
)

func TestOldTokenPrefixUnknown(t *testing.T) {
	if apitokens.Looks("tdc_abcdefghijklmnopqrstuvwxyz0123456789") {
		t.Error("a tdc_ credential was taken for an API token")
	}
	if !apitokens.Looks("baraza_abcdefghijklmnopqrstuvwxyz0123456789") {
		t.Error("a baraza_ credential was not taken for an API token")
	}
}
