package api

import "testing"

// A version as people say it, in the interface's language once it has given
// the words, and in English until then.
func TestTheUpdateBannerNamesTheVersion(t *testing.T) {
	service := New()
	for version, want := range map[string]string{
		"0.3.0":  "Baraza 0.3 is ready",
		"0.3.1":  "Baraza 0.3.1 is ready",
		"0.3.10": "Baraza 0.3.10 is ready",
		"0.10.0": "Baraza 0.10 is ready",
		"1.0.0":  "Baraza 1.0 is ready",
		"1.0":    "Baraza 1.0 is ready",
	} {
		if got := UpdateReady(service, version); got != want {
			t.Errorf("%s: %q, want %q", version, got, want)
		}
	}

	service.UseBannerWords(BannerWords{UpdateReady: "Baraza {version} lipo tayari"})
	if got := UpdateReady(service, "0.3.0"); got != "Baraza 0.3 lipo tayari" {
		t.Errorf("in Swahili it says %q", got)
	}
}
