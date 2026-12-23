package httpapi_test

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestOldSessionCookieIgnored(t *testing.T) {
	handler := newTestAPI(t)
	token := completeSetup(t, handler)

	for name, want := range map[string]int{"tdc_session": http.StatusUnauthorized, "baraza_session": http.StatusOK} {
		request := httptest.NewRequest(http.MethodGet, "/api/me", nil)
		request.AddCookie(&http.Cookie{Name: name, Value: token})
		recorder := httptest.NewRecorder()
		handler.ServeHTTP(recorder, request)
		if recorder.Code != want {
			t.Errorf("cookie %s: status %d, want %d (%s)", name, recorder.Code, want, strings.TrimSpace(recorder.Body.String()))
		}
	}
}

func TestOldHookPrefixUnknown(t *testing.T) {
	handler := newTestAPI(t)
	owner := completeSetup(t, handler)
	roomID := makeRoom(t, handler, owner, "builds", "public")
	token := createIncoming(t, handler, owner, roomID, "Build server")["token"].(string)

	rest, ok := strings.CutPrefix(token, "baraza_hook_")
	if !ok {
		t.Fatalf("credential %q lacks the baraza_hook_ prefix", token)
	}
	if got := postThrough(t, handler, token, map[string]any{"text": "hi"}); got.Code != http.StatusCreated {
		t.Fatalf("the real address returned %d: %s", got.Code, got.Body.String())
	}
	if got := postThrough(t, handler, "tdc_hook_"+rest, map[string]any{"text": "hi"}); got.Code != http.StatusNotFound {
		t.Errorf("the old-prefix address returned %d, want 404", got.Code)
	}
}

func TestOldFeedPrefixUnknown(t *testing.T) {
	handler := newTestAPI(t)
	amina := registerAndSignIn(t, handler, "amina")
	made := decode(t, mustCall(t, handler, http.MethodPost, "/api/me/calendar-feed", nil, amina, http.StatusCreated))
	path := made["path"].(string)
	mustCall(t, handler, http.MethodGet, path, nil, "", http.StatusOK)
	old := strings.Replace(path, "baraza_feed_", "tdcf_", 1)
	if old == path {
		t.Fatalf("feed path %q lacks baraza_feed_", path)
	}
	mustCall(t, handler, http.MethodGet, old, nil, "", http.StatusNotFound)
}
