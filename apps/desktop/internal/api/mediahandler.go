package api

import (
	"io"
	"mime"
	"net/http"
	"net/url"
	"path"
	"regexp"
	"slices"
	"strings"
	"time"
	"uuid"
)

/*
Files the webview asks for by address.

A picture, a video or a sound is given an address and fetched by the webview
itself. The session is not there to go with it, so the server would refuse. The
address is the application's own instead, and this passes the request on with
the session and the answer back as it arrives.

Only attachments and the picture behind somebody's own chats, and only to be
read. The rest of the API is reached through Send, and must not be reachable by
anything that can name an address.
*/

const attachmentsPath = "/api/attachments"

// chatPicturePath is an address the server gives that picture. Written out in
// full, so that what fits it is passed on as it is.
var chatPicturePath = regexp.MustCompile(`^/api/me/chat-background/[0-9a-f]{24}$`)

/*
How long the server may take to begin answering, which for a file from another
baraza includes copying it. How long the answer then lasts has no limit: it is
as long as the video. A webview that stops wanting it ends it at once on Linux,
at the next piece on macOS, and not at all on Windows, where Wails says nothing
of it and holds the whole answer before showing any.
*/
var mediaTransport = func() http.RoundTripper {
	transport := http.DefaultTransport.(*http.Transport).Clone()
	transport.ResponseHeaderTimeout = 2 * time.Minute
	return transport
}()

// passedOn is what the webview is told about a file. A list of what to keep, so
// that the session, and anything a server says for itself, stays here.
var passedOn = []string{
	"Accept-Ranges",
	"Cache-Control",
	"Content-Length",
	"Content-Range",
	"Last-Modified",
	"X-Frame-Options",
}

/*
MediaHandler answers for these from the chosen server, and leaves every
other request to next. A function rather than a method so that it is not offered
to the webview.
*/
func MediaHandler(service *Service, next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		cleaned := path.Clean("/" + r.URL.Path)
		picture := chatPicturePath.MatchString(cleaned)
		if !picture && cleaned != attachmentsPath && !strings.HasPrefix(cleaned, attachmentsPath+"/") {
			next.ServeHTTP(w, r)
			return
		}
		if r.Method != http.MethodGet && r.Method != http.MethodHead {
			w.Header().Set("Allow", "GET, HEAD")
			refuseMedia(w, http.StatusMethodNotAllowed)
			return
		}
		if picture {
			service.serveMedia(w, r, cleaned)
			return
		}
		asked, ok := attachmentPath(cleaned)
		if !ok {
			refuseMedia(w, http.StatusNotFound)
			return
		}
		// The one thing a file is asked for with: uncovered, please.
		if r.URL.Query().Get("reveal") != "" {
			asked += "?reveal=1"
		}
		service.serveMedia(w, r, asked)
	})
}

// attachmentPath is the server's path for a file or its preview, written again
// from the id rather than passed on as it came.
func attachmentPath(cleaned string) (string, bool) {
	name, preview := strings.CutSuffix(strings.TrimPrefix(cleaned, attachmentsPath+"/"), "/preview")
	id, err := uuid.Parse(name)
	if err != nil {
		return "", false
	}
	asked := attachmentsPath + "/" + id.String()
	if preview {
		asked += "/preview"
	}
	return asked, true
}

func (s *Service) serveMedia(w http.ResponseWriter, r *http.Request, asked string) {
	s.mu.RLock()
	base, client := s.current, s.clients[s.current]
	s.mu.RUnlock()

	if base == "" || client == nil {
		refuseMedia(w, http.StatusNotFound)
		return
	}

	outgoing, err := http.NewRequestWithContext(r.Context(), r.Method, base+asked, nil)
	if err != nil {
		refuseMedia(w, http.StatusBadGateway)
		return
	}
	for _, name := range []string{"Range", "If-Range"} {
		if value := r.Header.Get(name); value != "" {
			outgoing.Header.Set(name, value)
		}
	}
	// As it is stored, so that its length and its parts mean what they say.
	outgoing.Header.Set("Accept-Encoding", "identity")

	media := &http.Client{
		Transport: mediaTransport, Jar: fileJar{client.Jar, outgoing.URL}, CheckRedirect: mayFollow,
	}
	incoming, err := media.Do(outgoing)
	if err != nil {
		refuseMedia(w, http.StatusBadGateway)
		return
	}
	defer incoming.Body.Close()

	header := w.Header()
	switch incoming.StatusCode {
	case http.StatusOK, http.StatusPartialContent:
	case http.StatusRequestedRangeNotSatisfiable:
		header.Set("Content-Range", incoming.Header.Get("Content-Range"))
		refuseMedia(w, incoming.StatusCode)
		return
	default:
		// The number and nothing else: the words may be a page of somebody's.
		refuseMedia(w, incoming.StatusCode)
		return
	}

	for _, name := range passedOn {
		if value := incoming.Header.Get(name); value != "" {
			header.Set(name, value)
		}
	}
	// A store the server sends the client on to says nothing of it. And the
	// picture behind somebody's chats is theirs alone: the server has a browser
	// keep it by session, and the webview has none to tell the next person by.
	if header.Get("Cache-Control") == "" || chatPicturePath.MatchString(asked) {
		header.Set("Cache-Control", "private, no-store")
	}
	setInert(header, incoming.Header)
	w.WriteHeader(incoming.StatusCode)
	// A failure part way has nobody to be told. To the webview an answer that
	// stops early has ended like any other.
	_, _ = io.Copy(w, incoming.Body)
}

/*
setInert makes sure that a file is shown or saved and never run.

Somebody else's upload is answered from the application's own origin, so a page
or a drawing with script in it, opened there, would be the application. The
server already says as much of what it serves, and that is kept. It is not
relied on: the server may be an old one, or may have sent the client on to a
store that repeats what the uploader said.

So a type is passed on only when it is known to be harmless, and anything else
is bytes to be saved.
*/
func setInert(header, from http.Header) {
	contentType := from.Get("Content-Type")
	kind, _, err := mime.ParseMediaType(contentType)
	family, _, _ := strings.Cut(kind, "/")

	// A drawing is a document: SVG is image/svg+xml.
	shown := err == nil && !strings.HasSuffix(kind, "xml") &&
		(family == "image" || family == "audio" || family == "video")
	if !shown && (err != nil || kind != "text/plain" && kind != "application/pdf") {
		contentType = "application/octet-stream"
	}
	header.Set("Content-Type", contentType)
	header.Set("X-Content-Type-Options", "nosniff")

	disposition := from.Get("Content-Disposition")
	if !shown && !strings.HasPrefix(strings.ToLower(disposition), "attachment") {
		disposition = "attachment"
	}
	if disposition != "" {
		header.Set("Content-Disposition", disposition)
	}

	// What is shown keeps every policy the server gave it, as one value, since
	// a webview may be handed only the first. What is saved has this
	// application's, whatever the server's allows.
	const policy = "default-src 'none'; frame-ancestors 'none'"
	given := slices.DeleteFunc(slices.Clone(from.Values("Content-Security-Policy")),
		func(each string) bool { return strings.TrimSpace(each) == "" })
	switch {
	case !shown:
		header.Set("Content-Security-Policy", policy+"; sandbox")
	case len(given) > 0:
		header.Set("Content-Security-Policy", strings.Join(given, ", "))
	default:
		header.Set("Content-Security-Policy", policy)
	}
}

func refuseMedia(w http.ResponseWriter, status int) {
	w.Header().Set("Cache-Control", "no-store")
	http.Error(w, http.StatusText(status), status)
}

/*
fileJar is a session that goes with the file it is for and nothing else.

A cookie belongs to a host whatever the port, so an ordinary jar would hand a
session to a file store running beside the server, and to any other path the
server named. Compared with the request itself, since an address is not always
written the way it is read: a name in another alphabet is not.

Reading a file changes nothing about the session, so nothing is put in.
*/
type fileJar struct {
	http.CookieJar
	asked *url.URL
}

func (j fileJar) Cookies(u *url.URL) []*http.Cookie {
	if u.Scheme != j.asked.Scheme || u.Host != j.asked.Host || u.Path != j.asked.Path {
		return nil
	}
	return j.CookieJar.Cookies(u)
}

func (fileJar) SetCookies(*url.URL, []*http.Cookie) {}
