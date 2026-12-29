package httpapi_test

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"strings"
	"testing"
	"time"

	"github.com/AnoRebel/baraza/server/internal/cache"
)

// trustedProxiesForTest are the proxies the handler built next believes.
var trustedProxiesForTest []netip.Prefix

// forwarded sends a request that arrives from peer and says who it is for.
func forwarded(handler http.Handler, peer, header, method, path string, body any, token string) *httptest.ResponseRecorder {
	encoded, _ := json.Marshal(body)
	request := httptest.NewRequest(method, path, bytes.NewReader(encoded))
	request.Header.Set("Content-Type", "application/json")
	request.Header.Set("X-Forwarded-For", header)
	request.RemoteAddr = peer + ":4000"
	if token != "" {
		request.Header.Set("Authorization", "Bearer "+token)
	}
	recorder := httptest.NewRecorder()
	handler.ServeHTTP(recorder, request)
	return recorder
}

// People behind one trusted proxy are told apart by the address it gives, and
// nobody has another address for saying so.
func TestPeopleBehindAProxyAreToldApart(t *testing.T) {
	const proxy, one, other, outside = "10.9.0.2", "203.0.113.5", "203.0.113.6", "198.51.100.1"
	trustedProxiesForTest = []netip.Prefix{netip.MustParsePrefix(proxy + "/32")}
	t.Cleanup(func() { trustedProxiesForTest = nil })
	handler, limits := newTestAPIWithLimits(t)
	admin := completeSetup(t, handler)
	registerAndSignIn(t, handler, "amina")
	signIn := func(peer, header string) *httptest.ResponseRecorder {
		return forwarded(handler, peer, header, http.MethodPost, "/api/auth/signin",
			map[string]string{"username": "amina", "password": testPassword}, "")
	}

	limit := cache.RateLimit{Attempts: 30, Window: 15 * time.Minute, LockoutAfter: 5 * time.Minute}
	useUp(t, limits, "signin:address:"+one, 31, limit)
	useUp(t, limits, "signin:address:"+outside, 31, limit)
	for _, refused := range [][2]string{
		{proxy, one}, {proxy, other + ", " + one}, {outside, other}, {outside, other + ", " + proxy},
	} {
		if code := signIn(refused[0], refused[1]).Code; code != http.StatusTooManyRequests {
			t.Errorf("from %s for %q was answered %d", refused[0], refused[1], code)
		}
	}
	let := signIn(proxy, one+", "+other)
	if let.Code != http.StatusOK {
		t.Fatalf("somebody else behind the proxy was answered %d", let.Code)
	}

	token, _ := decode(t, let)["token"].(string)
	sessions := call(t, handler, http.MethodGet, "/api/me/sessions", nil, token).Body.String()
	if !strings.Contains(sessions, `"`+other) || strings.Contains(sessions, proxy) {
		t.Errorf("the sessions are %s", sessions)
	}
	log := call(t, handler, http.MethodGet, "/api/admin/audit?limit=100&action=auth.signin.succeeded", nil, admin).Body.String()
	if !strings.Contains(log, other) || strings.Contains(log, proxy) {
		t.Errorf("the audit log is %s", log)
	}
}
