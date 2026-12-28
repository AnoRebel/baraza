package api

import (
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestOnlyWhatAnswersAsABarazaIsOne(t *testing.T) {
	for name, given := range map[string]struct {
		status int
		body   string
		is     bool
	}{
		"a baraza":                           {200, `{"name":"","version":"0.2.0"}`, true},
		"a website that has every page":      {200, `<!DOCTYPE html><title>Welcome</title>`, false},
		"another service":                    {200, `{"status":"ok"}`, false},
		"a list":                             {200, `[]`, false},
		"a baraza that is private":           {404, `{"error":{"code":"not-found"}}`, false},
		"a refusal that looks like one":      {404, `{"version":"0.2.0"}`, false},
		"something that says nothing at all": {204, ``, false},
	} {
		t.Run(name, func(t *testing.T) {
			asked := ""
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				asked = r.URL.Path
				w.WriteHeader(given.status)
				_, _ = w.Write([]byte(given.body))
			}))
			defer server.Close()

			// It answered, whatever it is.
			is, err := (&Service{}).Reachable(server.URL)
			if is != given.is || err != nil {
				t.Errorf("Reachable said %v, %v", is, err)
			}
			if asked != "/api/server" {
				t.Errorf("asked %q", asked)
			}
		})
	}
}

func TestNothingThatAnswersIsNotTheSameAsNoBaraza(t *testing.T) {
	server := httptest.NewServer(http.NotFoundHandler())
	server.Close()

	for _, address := range []string{server.URL, "http://baraza.example.org"} {
		if is, err := (&Service{}).Reachable(address); is || err == nil {
			t.Errorf("Reachable said %v, %v of %s", is, err, address)
		}
	}
}
