package httpapi_test

import (
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

// deadlines is an answer that says until when it could be written.
type deadlines struct {
	*httptest.ResponseRecorder
	set []time.Time
}

func (d *deadlines) SetWriteDeadline(until time.Time) error {
	d.set = append(d.set, until)
	return nil
}

func TestAPictureWaitingItsTurnIsStillAnswered(t *testing.T) {
	handler := newTestAPI(t)
	token := completeSetup(t, handler)
	roomID := makeRoom(t, handler, token, "general", "public")
	upload := beginUpload(t, handler, token, roomID, "picha.png", len(testPNG), http.StatusCreated)
	if got := sendPiece(t, handler, token, upload, 0, testPNG); got.Code != http.StatusOK {
		t.Fatalf("the piece returned %d", got.Code)
	}

	for _, asked := range []struct{ method, path string }{
		{http.MethodPost, "/api/uploads/" + upload + "/finish"},
		{http.MethodPost, "/api/rooms/" + roomID + "/attachments"},
		{http.MethodPut, "/api/me/avatar"},
		{http.MethodPut, "/api/me/chat-background"},
	} {
		request := httptest.NewRequest(asked.method, asked.path, http.NoBody)
		request.AddCookie(&http.Cookie{Name: "baraza_session", Value: token})
		answer := &deadlines{ResponseRecorder: httptest.NewRecorder()}
		handler.ServeHTTP(answer, request)
		if len(answer.set) != 1 || !answer.set[0].IsZero() {
			t.Errorf("%s returned %d, and may be written until %v, want no limit", asked.path, answer.Code, answer.set)
		}
	}
}
