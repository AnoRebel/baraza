package httpapi

import (
	"bytes"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"strings"
	"testing"
)

func TestTheAddressARequestCameFrom(t *testing.T) {
	trusted := []netip.Prefix{netip.MustParsePrefix("10.0.0.0/24"), netip.MustParsePrefix("2001:db8:1::/64")}
	for name, test := range map[string]struct {
		trusted []netip.Prefix
		from    string
		headers []string
		want    string
		ignored bool
	}{
		"no header":                     {trusted, "10.0.0.2:4000", nil, "10.0.0.2", false},
		"through the proxy":             {trusted, "10.0.0.2:4000", []string{"203.0.113.5"}, "203.0.113.5", false},
		"IPv6":                          {trusted, "[2001:db8:1::2]:4000", []string{"2001:db8:9::5"}, "2001:db8:9::5", false},
		"IPv6 in brackets":              {trusted, "10.0.0.2:4000", []string{"[2001:db8:9::5]"}, "2001:db8:9::5", false},
		"IPv4 written as IPv6":          {trusted, "[::ffff:10.0.0.2]:4000", []string{"::ffff:203.0.113.5"}, "203.0.113.5", false},
		"entries on the left":           {trusted, "10.0.0.2:4000", []string{"198.51.100.1, 203.0.113.5"}, "203.0.113.5", false},
		"rubbish on the left":           {trusted, "10.0.0.2:4000", []string{"rubbish,, 203.0.113.5"}, "203.0.113.5", false},
		"two proxies":                   {trusted, "10.0.0.2:4000", []string{"198.51.100.1, 203.0.113.5, 10.0.0.3"}, "203.0.113.5", false},
		"several headers":               {trusted, "10.0.0.2:4000", []string{"198.51.100.1", "203.0.113.5"}, "203.0.113.5", false},
		"empty header":                  {trusted, "10.0.0.2:4000", []string{""}, "10.0.0.2", false},
		"rubbish":                       {trusted, "10.0.0.2:4000", []string{"rubbish"}, "10.0.0.2", false},
		"a port":                        {trusted, "10.0.0.2:4000", []string{"203.0.113.5:9999"}, "10.0.0.2", false},
		"only trusted ones":             {trusted, "10.0.0.2:4000", []string{"10.0.0.9"}, "10.0.0.9", false},
		"straight from outside":         {trusted, "198.51.100.1:4000", []string{"203.0.113.5"}, "198.51.100.1", true},
		"outside, naming the proxy":     {trusted, "198.51.100.1:4000", []string{"203.0.113.5, 10.0.0.2"}, "198.51.100.1", true},
		"another private address":       {trusted, "10.0.1.2:4000", []string{"203.0.113.5"}, "10.0.1.2", true},
		"loopback, which was not named": {trusted, "127.0.0.1:4000", []string{"203.0.113.5"}, "127.0.0.1", true},
		"link-local":                    {trusted, "169.254.0.2:4000", []string{"203.0.113.5"}, "169.254.0.2", true},
		"nobody is trusted":             {nil, "127.0.0.1:4000", []string{"203.0.113.5"}, "127.0.0.1", true},
	} {
		t.Run(name, func(t *testing.T) {
			ignored := false
			request := httptest.NewRequest(http.MethodGet, "/", nil)
			request.RemoteAddr = test.from
			for _, header := range test.headers {
				request.Header.Add("X-Forwarded-For", header)
			}
			got := addressBehind(test.trusted, func() { ignored = true })(request)
			if got != test.want || ignored != test.ignored {
				t.Errorf("came from %q, header ignored: %v", got, ignored)
			}
		})
	}
}

// Whoever runs the server is told once that a header is not used, with the
// name of the setting and without who sent it.
func TestAnIgnoredHeaderIsLoggedOnce(t *testing.T) {
	var written bytes.Buffer
	server := New(Config{}, nil, Services{}, slog.New(slog.NewTextHandler(&written, nil)))
	written.Reset()
	for range 3 {
		request := httptest.NewRequest(http.MethodGet, "/", nil)
		request.RemoteAddr = "198.51.100.1:4000"
		request.Header.Set("X-Forwarded-For", "203.0.113.5")
		if got := requestIP(server.echo.NewContext(request, httptest.NewRecorder())).String(); got != "198.51.100.1" {
			t.Errorf("came from %s", got)
		}
	}
	log := written.String()
	if strings.Count(log, "\n") != 1 || !strings.Contains(log, "BARAZA_TRUSTED_PROXIES") ||
		strings.Contains(log, "198.51.100.1") || strings.Contains(log, "203.0.113.5") {
		t.Errorf("wrote %q", log)
	}
}
