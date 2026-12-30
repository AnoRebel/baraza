package api

import (
	"bytes"
	"context"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"
)

/*
The one part of the server's API the webview reaches by address.

A picture, a video and a sound are given an address and fetched by the webview
itself, which holds no session. These check that attachments, and nothing else,
are answered with it.
*/

const fileID = "0197f3c2-5b1e-7a44-9c21-3f6d8e2b7a10"

// chatPicture is where the picture behind somebody's own chats is.
const chatPicture = "/api/me/chat-background/0a1b2c3d4e5f60718293a4b5"

// theApp stands for the application's own files.
var theApp = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("X-From", "the app")
	http.Error(w, "the app's own answer", http.StatusNotFound)
})

// signedInTo is a service that has signed in to a server run by handler.
func signedInTo(t *testing.T, handler http.HandlerFunc) (*Service, *httptest.Server) {
	t.Helper()

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/auth/signin" {
			http.SetCookie(w, &http.Cookie{Name: "session", Value: "amina", Path: "/", HttpOnly: true})
			return
		}
		handler(w, r)
	}))
	t.Cleanup(server.Close)

	service := New()
	if _, err := service.UseServer(server.URL); err != nil {
		t.Fatalf("choosing the server: %v", err)
	}
	if _, err := service.Send(t.Context(), Request{Method: "POST", Path: "/api/auth/signin"}); err != nil {
		t.Fatalf("signing in: %v", err)
	}
	return service, server
}

func ask(service *Service, method, target string, headers ...string) *httptest.ResponseRecorder {
	request := httptest.NewRequest(method, target, nil)
	for i := 0; i+1 < len(headers); i += 2 {
		request.Header.Set(headers[i], headers[i+1])
	}
	answer := httptest.NewRecorder()
	MediaHandler(service, theApp).ServeHTTP(answer, request)
	return answer
}

func TestAPictureIsFetchedWithTheSession(t *testing.T) {
	service, _ := signedInTo(t, func(w http.ResponseWriter, r *http.Request) {
		if cookie, err := r.Cookie("session"); err != nil || cookie.Value != "amina" {
			http.Error(w, "sign in first", http.StatusUnauthorized)
			return
		}
		w.Header().Set("Content-Type", "image/png")
		_, _ = io.WriteString(w, r.Method+" "+r.URL.RequestURI())
	})

	for target, want := range map[string]string{
		"/api/attachments/" + fileID:                             "GET /api/attachments/" + fileID,
		"/api/attachments/" + fileID + "/preview":                "GET /api/attachments/" + fileID + "/preview",
		"/api/attachments/" + fileID + "/preview?reveal=1&for=x": "GET /api/attachments/" + fileID + "/preview?reveal=1",
		"/api//attachments/./" + fileID:                          "GET /api/attachments/" + fileID,
		chatPicture + "?for=x":                                   "GET " + chatPicture,
	} {
		answer := ask(service, http.MethodGet, target)
		if answer.Code != http.StatusOK || answer.Body.String() != want {
			t.Errorf("%s gave %d %q, want %q", target, answer.Code, answer.Body, want)
		}
	}

	if answer := ask(service, http.MethodHead, "/api/attachments/"+fileID); answer.Code != http.StatusOK {
		t.Errorf("HEAD gave %d", answer.Code)
	}
}

/*
The server lets a browser keep the picture for a year, and tells it that the
copy is one session's alone. A webview has no session to tell apart, so the
next person to sign in would be shown it.
*/
func TestThePictureBehindChatsIsNotKept(t *testing.T) {
	service, _ := signedInTo(t, func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Cache-Control", "private, max-age=31536000, immutable")
		w.Header().Set("Vary", "Cookie")
		w.Header().Set("Content-Type", "image/jpeg")
	})

	for target, want := range map[string]string{
		chatPicture:                  "private, no-store",
		chatPicture + "?for=x":       "private, no-store",
		"/api/attachments/" + fileID: "private, max-age=31536000, immutable",
	} {
		if got := ask(service, http.MethodGet, target).Header().Get("Cache-Control"); got != want {
			t.Errorf("%s: Cache-Control is %q, want %q", target, got, want)
		}
	}
}

/*
A server's name may be written in any alphabet, and the address may end in a
bare colon. Neither is what the address looks like once it is read, and the
session goes all the same.
*/
func TestAServerWithAnyName(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if cookie, err := r.Cookie("session"); err != nil || cookie.Value != "amina" {
			http.Error(w, "sign in first", http.StatusUnauthorized)
			return
		}
		w.Header().Set("Content-Type", "image/png")
	}))
	defer server.Close()

	// Whatever name is asked for, this server answers.
	before := mediaTransport
	defer func() { mediaTransport = before }()
	mediaTransport = &http.Transport{
		DialContext: func(ctx context.Context, network, _ string) (net.Conn, error) {
			return new(net.Dialer).DialContext(ctx, network, server.Listener.Addr().String())
		},
	}

	for _, address := range []string{
		"http://bücher.localhost", "http://bücher.localhost:8080", "http://BARAZA.localhost", "http://baraza.localhost:",
	} {
		service := New()
		chosen, err := service.UseServer(address)
		if err != nil {
			t.Fatalf("choosing %s: %v", address, err)
		}
		home, err := url.Parse(chosen.URL)
		if err != nil {
			t.Fatalf("reading %s: %v", chosen.URL, err)
		}
		service.clients[chosen.URL].Jar.SetCookies(home, []*http.Cookie{{Name: "session", Value: "amina", Path: "/"}})

		if answer := ask(service, http.MethodGet, "/api/attachments/"+fileID); answer.Code != http.StatusOK {
			t.Errorf("a picture from %s gave %d", address, answer.Code)
		}
	}
}

/*
Nothing else is reached with the session, however the path is written.

The server here answers everything, so any request that gets to it is a
failure.
*/
func TestNothingButAttachmentsIsReached(t *testing.T) {
	service, _ := signedInTo(t, func(_ http.ResponseWriter, r *http.Request) {
		t.Errorf("the server was asked for %s %s", r.Method, r.URL)
	})

	for _, target := range []string{
		"/api/me",
		"/api/rooms",
		"/api/attachmentsandmore/" + fileID,
		"/api/attachments",
		"/api/attachments/",
		"/api/attachments/limits",
		"/api/attachments/not-an-id",
		"/api/attachments/" + fileID + "/sensitive",
		"/api/attachments/" + fileID + "/preview/more",
		"/api/attachments/../me",
		"/api/attachments/" + fileID + "/../../me",
		"/api/attachments/%2e%2e/me",
		"/api/attachments/..%2fme",
		"/api/attachments/" + fileID + "%2f..%2f..%2fme",
		"/api/attachments/" + fileID + "%2fsensitive",
		"/api/attachments/%252e%252e/me",
		"/api/attachments/" + fileID + "%3fa=b",
		"/api/attachments/..%5cme",
		"/api/me/chat-background",
		"/api/me/chat-background/",
		"/api/me/chat-background/not-a-name",
		chatPicture + "/more",
		chatPicture + "0",
		chatPicture + "/../../../me",
		"/api/me/chat-background/0A1B2C3D4E5F60718293A4B5",
		"/api/me/preferences/chats",
		"//elsewhere.example/api/me",
		"/index.html",
	} {
		if answer := ask(service, http.MethodGet, target); answer.Code != http.StatusNotFound {
			t.Errorf("%s gave %d", target, answer.Code)
		}
	}

	for _, method := range []string{"POST", "PUT", "PATCH", "DELETE", "OPTIONS"} {
		answer := ask(service, method, "/api/attachments/"+fileID)
		if answer.Code != http.StatusMethodNotAllowed {
			t.Errorf("%s gave %d", method, answer.Code)
		}
	}
}

// The application's own files, and every other path, are answered as before.
func TestEverythingElseGoesWhereItWent(t *testing.T) {
	service, _ := signedInTo(t, func(http.ResponseWriter, *http.Request) {})

	for _, target := range []string{"/", "/_nuxt/entry.js", "/api/me", "/wails/runtime"} {
		if got := ask(service, http.MethodPost, target).Header().Get("X-From"); got != "the app" {
			t.Errorf("%s was not left to the application", target)
		}
	}
	if got := ask(service, http.MethodGet, "/api/attachments/nothing").Header().Get("X-From"); got != "" {
		t.Error("an attachment that cannot be was left to the application")
	}
}

// Where the server is comes from what somebody chose, never from the request.
func TestTheRequestDoesNotChooseTheServer(t *testing.T) {
	asked := 0
	service, _ := signedInTo(t, func(w http.ResponseWriter, _ *http.Request) {
		asked++
		w.Header().Set("Content-Type", "image/png")
	})
	elsewhere := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {
		t.Error("another server was asked")
	}))
	defer elsewhere.Close()

	ask(service, http.MethodGet, elsewhere.URL+"/api/attachments/"+fileID,
		"Host", strings.TrimPrefix(elsewhere.URL, "http://"), "X-Forwarded-Host", elsewhere.URL)
	if asked != 1 {
		t.Errorf("the chosen server was asked %d times", asked)
	}
}

/*
A file may be kept in a store of its own, which the server sends the client on
to. The store is given what the address holds and never the session, on another
port of the same machine as much as on another machine.
*/
func TestARedirectElsewhereGoesWithoutTheSession(t *testing.T) {
	store := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if len(r.Cookies()) > 0 || r.Header.Get("Authorization") != "" {
			t.Errorf("the store was sent the session: %v", r.Header)
		}
		http.SetCookie(w, &http.Cookie{Name: "session", Value: "replaced", Path: "/"})
		w.Header().Set("Content-Type", "image/png")
		_, _ = io.WriteString(w, "from the store")
	}))
	defer store.Close()

	seen := ""
	service, _ := signedInTo(t, func(w http.ResponseWriter, r *http.Request) {
		if cookie, err := r.Cookie("session"); err == nil {
			seen = cookie.Value
		}
		http.Redirect(w, r, store.URL+"/bucket/file?signature=x", http.StatusFound)
	})

	for range 2 {
		answer := ask(service, http.MethodGet, "/api/attachments/"+fileID)
		if answer.Code != http.StatusOK || answer.Body.String() != "from the store" {
			t.Errorf("gave %d %q", answer.Code, answer.Body)
		}
		if answer.Header().Get("Location") != "" {
			t.Error("the webview was told where the store is")
		}
		if seen != "amina" {
			t.Errorf("the server was sent the session %q", seen)
		}
	}
}

// The session is for the file that was asked for, and goes to no other path of
// the same server.
func TestARedirectToAnotherPathGoesWithoutTheSession(t *testing.T) {
	reached := false
	service, _ := signedInTo(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/me" {
			http.Redirect(w, r, "/api/me", http.StatusFound)
			return
		}
		reached = true
		if len(r.Cookies()) > 0 {
			t.Errorf("another path was sent the session: %v", r.Header)
		}
	})

	ask(service, http.MethodGet, "/api/attachments/"+fileID)
	if !reached {
		t.Error("the redirect was not followed")
	}
}

// Reading a file leaves the session as it was: an answer to somebody whose
// session had ended may come after they have signed in again.
func TestReadingAFileLeavesTheSessionAlone(t *testing.T) {
	seen := []string{}
	service, _ := signedInTo(t, func(w http.ResponseWriter, r *http.Request) {
		if cookie, err := r.Cookie("session"); err == nil {
			seen = append(seen, cookie.Value)
		}
		http.SetCookie(w, &http.Cookie{Name: "session", Path: "/", MaxAge: -1})
		w.WriteHeader(http.StatusUnauthorized)
	})

	ask(service, http.MethodGet, "/api/attachments/"+fileID)
	ask(service, http.MethodGet, "/api/attachments/"+fileID)
	if len(seen) != 2 || seen[1] != "amina" {
		t.Errorf("the server was sent the sessions %q", seen)
	}
}

// A store says nothing of keeping what it sends, so the webview is told not to.
func TestAFileFromAStoreIsNotKept(t *testing.T) {
	service, _ := signedInTo(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/bucket/file" {
			w.Header().Set("Cache-Control", "private, no-store")
			http.Redirect(w, r, "/bucket/file", http.StatusFound)
			return
		}
		w.Header().Set("Content-Type", "image/png")
	})

	got := ask(service, http.MethodGet, "/api/attachments/"+fileID).Header().Get("Cache-Control")
	if got != "private, no-store" {
		t.Errorf("Cache-Control is %q", got)
	}
}

// Moving about in a video is asking for a part of it.
func TestAPartOfAFile(t *testing.T) {
	video := bytes.Repeat([]byte("0123456789"), 1000)
	service, _ := signedInTo(t, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "video/mp4")
		http.ServeContent(w, r, "clip.mp4", time.Unix(1, 0), bytes.NewReader(video))
	})

	whole := ask(service, http.MethodGet, "/api/attachments/"+fileID)
	if whole.Code != http.StatusOK || whole.Header().Get("Accept-Ranges") != "bytes" ||
		whole.Header().Get("Content-Length") != "10000" || whole.Body.Len() != len(video) {
		t.Errorf("the whole gave %d %v", whole.Code, whole.Header())
	}

	part := ask(service, http.MethodGet, "/api/attachments/"+fileID, "Range", "bytes=5000-5009")
	if part.Code != http.StatusPartialContent || part.Body.String() != "0123456789" {
		t.Errorf("a part gave %d %q", part.Code, part.Body)
	}
	if got := part.Header().Get("Content-Range"); got != "bytes 5000-5009/10000" {
		t.Errorf("Content-Range is %q", got)
	}
	if got := part.Header().Get("Content-Length"); got != "10" {
		t.Errorf("Content-Length is %q", got)
	}

	past := ask(service, http.MethodGet, "/api/attachments/"+fileID, "Range", "bytes=20000-")
	if past.Code != http.StatusRequestedRangeNotSatisfiable ||
		past.Header().Get("Content-Range") != "bytes */10000" {
		t.Errorf("past the end gave %d %v", past.Code, past.Header())
	}
}

func TestWhichHeadersAreKept(t *testing.T) {
	kept := map[string]string{
		"Content-Type":            "image/webp",
		"Content-Disposition":     `inline; filename="photo.webp"`,
		"X-Content-Type-Options":  "nosniff",
		"Content-Security-Policy": "default-src 'none'; sandbox; frame-ancestors 'none'",
		"Cache-Control":           "private, max-age=300",
		"X-Frame-Options":         "DENY",
	}
	service, _ := signedInTo(t, func(w http.ResponseWriter, _ *http.Request) {
		for name, value := range kept {
			w.Header().Set(name, value)
		}
		w.Header().Set("Set-Cookie", "session=amina; Path=/")
		w.Header().Set("X-Session", "amina")
		w.Header().Set("Access-Control-Allow-Origin", "*")
	})

	answer := ask(service, http.MethodGet, "/api/attachments/"+fileID)
	for name, want := range kept {
		if got := answer.Header().Values(name); len(got) != 1 || got[0] != want {
			t.Errorf("%s is %q, want %q", name, got, want)
		}
	}
	for _, name := range []string{"Set-Cookie", "X-Session", "Access-Control-Allow-Origin"} {
		if got := answer.Header().Get(name); got != "" {
			t.Errorf("%s reached the webview: %q", name, got)
		}
	}
}

/*
What somebody uploaded never runs as part of the application.

It is answered from the application's own origin, so a page opened there would
be the application. This holds whatever the server says of the file: it may be
an old one, or a store that says only what was uploaded.
*/
func TestAnUploadedPageDoesNotRun(t *testing.T) {
	for _, contentType := range []string{
		"text/html; charset=utf-8", "TEXT/HTML", "image/svg+xml", "application/xhtml+xml",
		"text/xml", "application/xml", "application/atom+xml", "application/mathml+xml",
		"text/javascript", "application/javascript", "application/wasm", "text/css",
		"multipart/x-mixed-replace; boundary=x", "text/html, image/png", "", "nonsense",
	} {
		service, _ := signedInTo(t, func(w http.ResponseWriter, _ *http.Request) {
			// Said to be nothing at all, where the test server would guess.
			w.Header()["Content-Type"] = nil
			if contentType != "" {
				w.Header().Set("Content-Type", contentType)
			}
			w.Header().Set("Content-Disposition", "inline")
			_, _ = io.WriteString(w, "<html><script>alert(1)</script></html>")
		})

		header := ask(service, http.MethodGet, "/api/attachments/"+fileID).Header()
		if got := header.Get("Content-Type"); got != "application/octet-stream" {
			t.Errorf("%q was passed on as %q", contentType, got)
		}
		if got := header.Get("Content-Disposition"); got != "attachment" {
			t.Errorf("%q has the disposition %q", contentType, got)
		}
		if got := header.Get("X-Content-Type-Options"); got != "nosniff" {
			t.Errorf("%q may be guessed at", contentType)
		}
		if got := header.Get("Content-Security-Policy"); !strings.Contains(got, "sandbox") ||
			!strings.Contains(got, "default-src 'none'") {
			t.Errorf("%q has the policy %q", contentType, got)
		}
	}
}

/*
Nor does it matter how much the server says, or how little it asks for: the
policy on anything to be saved is the application's own, and one type is
answered with whatever number were given.
*/
func TestTheServerCannotLoosenThePolicy(t *testing.T) {
	const own = "default-src 'none'; frame-ancestors 'none'; sandbox"
	for name, given := range map[string]struct {
		types, policies   []string
		wantType, wantCSP string
	}{
		"a weak policy": {
			[]string{"text/html"}, []string{"default-src *; sandbox allow-scripts allow-same-origin"},
			"application/octet-stream", own,
		},
		"a policy that is empty": {[]string{"text/html"}, []string{""}, "application/octet-stream", own},
		"several policies": {
			[]string{"image/svg+xml"}, []string{"default-src *", "script-src 'unsafe-inline'"},
			"application/octet-stream", own,
		},
		"a document":              {[]string{"application/pdf"}, []string{"default-src *"}, "application/pdf", own},
		"a page, then a picture":  {[]string{"text/html", "image/png"}, nil, "application/octet-stream", own},
		"a picture, then a page":  {[]string{"image/png", "text/html"}, []string{"img-src 'self'"}, "image/png", "img-src 'self'"},
		"a picture, two policies": {[]string{"image/png"}, []string{"img-src *", "sandbox"}, "image/png", "img-src *, sandbox"},
		"a picture, no policy": {
			[]string{"image/png"}, []string{""}, "image/png", "default-src 'none'; frame-ancestors 'none'",
		},
		"a picture, one of two empty": {[]string{"image/png"}, []string{"", "sandbox"}, "image/png", "sandbox"},
	} {
		service, _ := signedInTo(t, func(w http.ResponseWriter, _ *http.Request) {
			w.Header()["Content-Type"] = given.types
			w.Header()["Content-Security-Policy"] = given.policies
			_, _ = io.WriteString(w, "<html><script>alert(1)</script></html>")
		})

		header := ask(service, http.MethodGet, "/api/attachments/"+fileID).Header()
		if got := strings.Join(header.Values("Content-Type"), " + "); got != given.wantType {
			t.Errorf("%s: the type is %q, want %q", name, got, given.wantType)
		}
		if got := strings.Join(header.Values("Content-Security-Policy"), " + "); got != given.wantCSP {
			t.Errorf("%s: the policy is %q, want %q", name, got, given.wantCSP)
		}
	}
}

// A refusal is this application's plain words, not a page from the server or
// from something in front of it.
func TestARefusalIsPlain(t *testing.T) {
	service, _ := signedInTo(t, func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/html")
		w.Header().Set("Content-Security-Policy", "default-src *")
		w.WriteHeader(http.StatusUnauthorized)
		_, _ = io.WriteString(w, "<script>alert(1)</script>")
	})

	answer := ask(service, http.MethodGet, "/api/attachments/"+fileID)
	if answer.Code != http.StatusUnauthorized || strings.Contains(answer.Body.String(), "script") {
		t.Errorf("gave %d %q", answer.Code, answer.Body)
	}
	if got := answer.Header().Get("Content-Type"); !strings.HasPrefix(got, "text/plain") {
		t.Errorf("the refusal is %q", got)
	}
	if got := answer.Header().Get("Cache-Control"); got != "no-store" {
		t.Errorf("the refusal may be kept: %q", got)
	}
}

func TestAFileWithNoServerToAsk(t *testing.T) {
	answer := ask(New(), http.MethodGet, "/api/attachments/"+fileID)
	if answer.Code != http.StatusNotFound || answer.Header().Get("X-From") != "" {
		t.Errorf("with no server chosen it gave %d %v", answer.Code, answer.Header())
	}

	service, server := signedInTo(t, func(http.ResponseWriter, *http.Request) {})
	server.Close()
	if answer := ask(service, http.MethodGet, "/api/attachments/"+fileID); answer.Code != http.StatusBadGateway {
		t.Errorf("with the server gone it gave %d", answer.Code)
	}
}

/*
Passed on as it arrives, and for as long as somebody wants it.

The webview has the first part while the server is still sending, and the
server is told to stop when the webview does not want the rest.
*/
func TestAVideoIsStreamedUntilItIsClosed(t *testing.T) {
	// More than the buffers between here and there, so that what arrives has
	// come through while the server was still sending.
	part := bytes.Repeat([]byte("part"), 64<<10)
	stopped := make(chan struct{})
	service, server := signedInTo(t, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "video/mp4")
		_, _ = w.Write(part)
		w.(http.Flusher).Flush()
		<-r.Context().Done()
		close(stopped)
	})
	// What requests are given has nothing to do with how long a video is.
	service.clients[server.URL].Timeout = 100 * time.Millisecond

	app := httptest.NewServer(MediaHandler(service, theApp))
	defer app.Close()

	ctx, closeViewer := context.WithCancel(t.Context())
	defer closeViewer()
	request, _ := http.NewRequestWithContext(ctx, http.MethodGet, app.URL+"/api/attachments/"+fileID, nil)
	answer, err := app.Client().Do(request)
	if err != nil {
		t.Fatalf("asking: %v", err)
	}
	defer answer.Body.Close()

	if _, err := io.ReadFull(answer.Body, make([]byte, len(part)/2)); err != nil {
		t.Fatalf("while the server was still sending: %v", err)
	}

	select {
	case <-stopped:
		t.Fatal("the video was cut off")
	case <-time.After(400 * time.Millisecond):
	}

	closeViewer()
	select {
	case <-stopped:
	case <-time.After(5 * time.Second):
		t.Fatal("the server went on sending after the viewer closed")
	}
}
