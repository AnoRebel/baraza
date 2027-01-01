package httpapi_test

import (
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

/*
TestSigningInThroughAProviderInBrowsers serves the built web application beside
a provider of its own and has browsers sign in through it, as apps/web/tests/
provider says.

Only where BARAZA_TEST_ENGINES names them, such as "chromium firefox webkit":
it needs them, and the application built with an empty NUXT_PUBLIC_API_BASE.
The server itself refuses a provider on its own machine, so this one is run from
here and not from the program.
*/
func TestSigningInThroughAProviderInBrowsers(t *testing.T) {
	engines := strings.Fields(os.Getenv("BARAZA_TEST_ENGINES"))
	if len(engines) == 0 {
		t.Skip("set BARAZA_TEST_ENGINES to the browsers to check in")
	}
	web, err := filepath.Abs("../../../apps/web")
	if err != nil {
		t.Fatal(err)
	}

	for _, engine := range engines {
		t.Run(engine, func(t *testing.T) {
			listener, err := (&net.ListenConfig{}).Listen(t.Context(), "tcp4", "127.0.0.1:0")
			if err != nil {
				t.Fatal(err)
			}
			address := strings.Replace("http://"+listener.Addr().String(), "127.0.0.1", "localhost", 1)
			previousAddress, previousRoot := canonicalAddressForTest, webRootForTest
			canonicalAddressForTest, webRootForTest = address, filepath.Join(web, ".output", "public")
			t.Cleanup(func() { canonicalAddressForTest, webRootForTest = previousAddress, previousRoot })

			handler := withProvider(t, providerWithPages(t))
			completeSetup(t, handler)
			register(t, handler, "amina", "amina@example.test")
			register(t, handler, "asha", "asha@example.test")
			server := &http.Server{Handler: handler, ReadHeaderTimeout: 10 * time.Second}
			go func() { _ = server.Serve(listener) }()
			defer func() { _ = server.Close() }()

			check := exec.CommandContext(t.Context(), "bunx", "playwright", "test",
				"--config=tests/provider/playwright.config.ts", "--project="+engine)
			check.Dir = web
			check.Env = append(os.Environ(), "BARAZA_TEST_URL="+address, "BARAZA_TEST_PASSWORD="+testPassword)
			if output, err := check.CombinedOutput(); err != nil {
				t.Errorf("%v\n%s", err, output)
			}
		})
	}
}

/*
providerWithPages is a provider somebody can look at: it asks which account they
are, by the name of a link, and sends them back. The code it gives is the name.
*/
func providerWithPages(t *testing.T) *fakeProvider {
	t.Helper()
	accounts := map[string]map[string]any{}
	for _, name := range []string{"amina", "asha", "juma", "neema", "zawadi"} {
		accounts[name] = map[string]any{"sub": name, "preferred_username": name}
	}
	for _, name := range []string{"amina", "asha"} {
		accounts[name]["email"], accounts[name]["email_verified"] = name+"@example.test", true
	}

	mux := http.NewServeMux()
	mux.HandleFunc("/authorize", func(w http.ResponseWriter, r *http.Request) {
		back := func(with, label string) {
			target := r.FormValue("redirect_uri") + "?state=" + url.QueryEscape(r.FormValue("state")) + "&" + with
			_, _ = fmt.Fprintf(w, "<p><a href=\"%s\">%s</a></p>", strings.ReplaceAll(target, "&", "&amp;"), label)
		}
		w.Header().Set("Content-Type", "text/html")
		for name := range accounts {
			back("code="+name, name)
		}
		back("error=access_denied", "decline")
	})
	mux.HandleFunc("/token", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{"access_token": r.FormValue("code"), "token_type": "bearer"})
	})
	mux.HandleFunc("/user", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(accounts[strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer ")])
	})
	provider := &fakeProvider{server: httptest.NewServer(mux)}
	t.Cleanup(provider.server.Close)
	return provider
}
