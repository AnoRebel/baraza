/*
Package api carries requests from the window to a baraza.

The web client has a browser doing this: it keeps the cookie, follows the
redirect, and knows what origin it was served from. Here there is no origin —
the interface is served out of the binary — so the address is something a
person chooses and this package remembers, and the session cookie is something
this package holds rather than a browser.

Deliberately one method. The shared interface is a path, a body, and either an
answer or a refusal; every transport-shaped thing above it is written once in
TypeScript and sees only that.
*/
package api

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/AnoRebel/baraza/apps/desktop/internal/credentials"
)

/*
Request is one call, as the interface above sends it.

The field names are what the TypeScript sends, so the two definitions have to
agree — which is what the generated bindings are for: change this and the
frontend stops compiling rather than starting to fail at runtime.
*/
type Request struct {
	Method string          `json:"method"`
	Path   string          `json:"path"`
	Body   json.RawMessage `json:"body,omitempty"`
	/*
		As is the address of whoever this is for, as the window knows them, and
		empty where it knows nobody. An address names a baraza too, so what is
		for one is never sent to another. See isFor.
	*/
	As string `json:"as,omitempty"`
}

// Response is what came back, shaped as the shared ApiResponse.
type Response struct {
	Status int             `json:"status,omitempty"`
	Body   json.RawMessage `json:"body,omitempty"`
	OK     bool            `json:"ok"`
	// Seconds the server asked us to wait, when it said so.
	RetryAfterSeconds int `json:"retryAfterSeconds,omitempty"`
	// Where the address leads, when the request was not sent on there.
	Leads *Leads `json:"leads,omitempty"`

	// Whether it is the server's own, and not that of an address it sent the
	// request on to.
	own bool
	// The session it gave, or empty where it gave none.
	gave string
}

/*
Service sends requests to whichever server this client is signed in to.

One per application, holding every server somebody has added and the session
for each. A session is a cookie jar, and one jar shared between servers would
send one server's cookie to another — so each gets its own, and switching
between them is picking a different jar rather than signing in again.
*/
type Service struct {
	// Guards everything below. The window switches servers from one goroutine
	// and requests are made from others.
	mu sync.RWMutex

	// What stays when the application closes, for whoever asked for it. See
	// keeping.go.
	keeping keeping

	/*
		A client per server, because the session lives in its cookie jar.

		Keyed by the checked origin, so two spellings of the same server —
		with and without a trailing slash, say — are one entry rather than two
		half-signed-in ones.
	*/
	clients map[string]*http.Client

	/*
		How a URL leaves this application for the system browser.

		Nil in tests and until main wires it. A sign-in through a provider is
		refused rather than attempted when there is nothing to open it with,
		which is better than opening it in this window — see browser.go for why
		that window is the wrong place for it.
	*/
	opener Opener

	// The sign-in through a provider that is going on, or nil. See provider.go.
	provider *providerSignIn

	// chooser asks where to save a file, and is nil until main wires one.
	chooser SaveChooser

	// Ends the downloads still going when the application closes, and counts
	// them, so that it can wait while they tidy up. See save.go.
	closing      context.Context
	endDownloads context.CancelFunc
	downloads    sync.WaitGroup

	// Which server requests currently go to. Empty until somebody has chosen
	// one; a request before then is refused rather than sent somewhere
	// arbitrary.
	current string

	/*
		The servers somebody has added, in the order they added them.

		Kept separately from the clients so the interface can list them without
		holding the map, and so a server stays listed while its session is
		gone — being signed out of a server is not the same as not having it.
	*/
	order []string

	// Where that list and the current one are written down, or empty where they
	// last as long as the application runs. See servers.go.
	serversPath string

	// Who the webview signed in as, so a message this person sent does not
	// raise a banner on their own machine. See whoami.go.
	who identity
	// What banners say, in the interface's language.
	words bannerWords
	// What was typed in a notification and not sent. See unsent.go.
	unsent unsentReplies
	// Told whose notifications no longer belong here. See OnForgotten.
	forgotten func(server, who string)
	// Ends the live connection, which is one person's at one server. See live.go.
	hangUp func()
	// Told whether message text is hidden. See OnHidden.
	hidden func(hidden bool, instead string)
	// The servers somebody removed in this run, and has not added again.
	removed map[string]bool
	// What is in front of somebody. See onscreen.go.
	onScreen onScreen
}

// ErrNoServer is what a request before choosing a server gets.
var ErrNoServer = errors.New("no server chosen")

/*
New builds the service.

The timeout is a whole-request ceiling including the body, which is why it is
generous: a slow connection uploading an attachment is not a hung request, and
cutting it off at the usual few seconds would make large files impossible on
exactly the connections that most need patience. Requests that should give up
sooner pass their own context.
*/
func New() *Service {
	service := &Service{
		clients:   map[string]*http.Client{},
		removed:   map[string]bool{},
		forgotten: func(string, string) {},
		hidden:    func(bool, string) {},
		hangUp:    func() {},
		keeping: keeping{
			notes:  map[string]note{},
			wanted: map[string]credentials.Credential{},
			looked: map[string]chan struct{}{},
		},
	}
	service.closing, service.endDownloads = context.WithCancel(context.Background())

	return service
}

/*
OnForgotten says what to do about a person's notifications when they sign out of
a server, and about everybody's, with nobody named, when it is removed. A
function rather than a method, so that it is not bound.
*/
func OnForgotten(s *Service, do func(server, who string)) { s.forgotten = do }

/*
OnHidden says what to do about messages handed over and not yet shown, when
somebody chooses to have their text hidden, and has gone, or may see it again:
whether it is, and what to say instead, which may be nothing. A function for the
same reason.
*/
func OnHidden(s *Service, do func(hidden bool, instead string)) { s.hidden = do }

/*
clientFor returns the client holding this server's session, making one if this
is the first time this server has been used.

Called with the lock held.
*/
func (s *Service) clientFor(origin string) *http.Client {
	if existing, ok := s.clients[origin]; ok {
		return existing
	}

	jar := newSessionJar(origin)
	client := &http.Client{Jar: jar, Timeout: 2 * time.Minute, CheckRedirect: mayFollow}
	s.clients[origin] = client
	return client
}

/*
UseServer points subsequent requests at an address, adding it if it is new.

The address is checked here rather than by the caller. This is the only way in,
and a check somewhere else would be one a program calling these bindings could
skip — the refusal has to be where the decision is.

Returns the checked address so the interface can show what was actually used:
somebody who typed a bare host gets https:// added, and seeing that is how they
learn it was not sent in the clear.
*/
func (s *Service) UseServer(address string) (Address, error) {
	checked, err := ParseAddress(address)
	if err != nil {
		return Address{}, err
	}

	s.mu.Lock()
	if s.current != checked.URL {
		defer s.hangUp()
		s.who.chooseAgain()
	}
	defer s.mu.Unlock()

	s.clientFor(checked.URL)
	if !slices.Contains(s.order, checked.URL) {
		s.order = append(s.order, checked.URL)
	}
	s.current = checked.URL
	delete(s.removed, checked.URL)
	s.keepServers()
	s.look(checked.URL)

	return checked, nil
}

/*
Servers lists what somebody has added, in the order they added them. Where there
are none, it gives the keychain a few seconds to say which an earlier version
had: see tidy.
*/
func (s *Service) Servers() []string {
	s.mu.RLock()
	none := len(s.order) == 0
	s.mu.RUnlock()
	if none {
		s.waitForKeychain(context.Background(), "", startsWithin)
	}
	s.mu.RLock()
	defer s.mu.RUnlock()

	return slices.Clone(s.order)
}

// CurrentServer reports which one requests go to, or empty if none is chosen.
func (s *Service) CurrentServer() string {
	s.mu.RLock()
	defer s.mu.RUnlock()

	return s.current
}

/*
ForgetServer removes a server and the session held for it.

The session goes with it: somebody removing a server from this client means to
be rid of it, and leaving a signed-in jar behind so that re-adding it silently
resumes the old session would be a surprise — and on a shared machine, the
wrong kind.
*/
func (s *Service) ForgetServer(address string) error {
	checked, err := ParseAddress(address)
	if err != nil {
		return err
	}

	// Its notifications too, once nothing is held here.
	defer s.forgotten(checked.URL, "")

	s.mu.Lock()
	if s.current == checked.URL {
		defer s.hangUp()
	}
	defer s.mu.Unlock()

	delete(s.clients, checked.URL)
	s.removed[checked.URL] = true
	s.order = slices.DeleteFunc(s.order, func(held string) bool { return held == checked.URL })

	// What is kept goes with it. Leaving it behind so that re-adding a server
	// silently signed somebody back in would be a surprise, and on a shared
	// machine the wrong kind.
	s.letGo(checked.URL, false)
	s.who.forget(checked.URL)
	s.unsent.drop(func(reply UnsentReply) bool { return reply.Server == checked.URL })

	// Switching away from the one being removed rather than leaving requests
	// pointed at a server this no longer holds a session for.
	if s.current == checked.URL {
		s.current = ""
		if len(s.order) > 0 {
			s.current = s.order[0]
			// It may be on the list from an earlier run, and not used in this.
			s.clientFor(s.current)
			s.look(s.current)
		}
	}
	s.keepServers()

	return nil
}

/*
Send makes one request and reports what happened.

A refusal by the server is a Response with OK false, not a Go error: a 403 is
an answer, and the interface above needs the body to say why. An error is
returned only when there is no answer at all — the machine is unreachable, the
name does not resolve, the connection died mid-body.

That distinction is what the shared layer decides on: a refusal carries a
status and an unreachable server does not, and the difference is whether to
retry or to keep somebody's work rather than discard it.
*/
func (s *Service) Send(ctx context.Context, request Request) (Response, error) {
	return s.sendTo(ctx, s.CurrentServer(), request)
}

// sendTo is Send to one of the servers held here, whichever is in use by now.
func (s *Service) sendTo(ctx context.Context, base string, request Request) (Response, error) {
	s.mu.RLock()
	client := s.clients[base]
	s.mu.RUnlock()

	if base == "" || client == nil {
		return Response{}, ErrNoServer
	}
	jar, _ := client.Jar.(*sessionJar)
	session, had, who := jar.justHeld(), jar.holds().Value, jar.whose()
	path, _, _ := strings.Cut(strings.Trim(request.Path, "/"), "?")
	if !s.isFor(base, jar, request, path) {
		// As a server says it, and the window knows it: what waits goes on
		// waiting.
		return Response{
			Status: http.StatusPreconditionFailed,
			Body:   json.RawMessage(`{"message":"somebody else is signed in"}`),
		}, nil
	}
	guest := strings.HasPrefix(path, "api/call-links/") && strings.HasSuffix(path, "/guest")
	switch {
	case path == "api/auth/signout":
		// The request takes the session with it. It is gone here from now on,
		// whatever the server says, or if it says nothing.
		client, _ = s.frozen(base)
		jar.drop(session)
		s.hangUp()
		s.signingOut(base)
	case guest:
		asGuest := *client
		asGuest.Jar = guestJar{jar}
		client = &asGuest
	}
	s.readThread(base, request)
	response, err := send(ctx, client, base, request)
	switch {
	case err != nil:
	case guest || strings.HasPrefix(path, "api/auth/"):
		signedIn(jar, had, &response, guest)
		// The window says who is there when that changes, and here it has not.
		if now := s.signedInTo(base); now != "" && now == jar.whose() {
			s.keepSignedIn(base, now)
		}
	case path == "api/me" && request.Method == http.MethodGet:
		if response.saysOver() {
			s.sessionOver(base, session)
			break
		}
		var me struct {
			Address string `json:"address"`
		}
		if response.OK && response.own && json.Unmarshal(response.Body, &me) == nil {
			jar.belongs(session, me.Address)
		}
	case who != "" && who == s.signedInTo(base):
		// Given another while signed in, by a request of theirs.
		if now := jar.holds().Value; response.gave != "" && now == response.gave && now != session {
			jar.belongs(now, who)
			s.keepSignedIn(base, who)
		}
	}
	return response, err
}

/*
isFor is whether a request is for the baraza in use and whoever is there, by
what the server said of them or else the window did. Another may have been chosen
since it was begun, and then nothing of it may leave.

The window forgets who is here a moment before it goes to another baraza, and
then knows nobody. What only somebody signed in writes is not sent either.
*/
func (s *Service) isFor(server string, jar *sessionJar, request Request, path string) bool {
	switch {
	case path == "api/me" && request.Method == http.MethodGet, strings.HasPrefix(path, "api/auth/"):
		return true
	case request.As == "":
		return request.Method == http.MethodGet || !isPersonal(path)
	}
	owner, told := jar.whose(), s.signedInTo(server)
	if owner == "" && told == "" {
		// There is somebody, and neither has said who yet.
		return jar.holds().Value != ""
	}
	return request.As == owner || request.As == told
}

// isPersonal is whether a path takes somebody's own words, files, choices or
// what they have read. A guest of a call has none, and uses the rest.
func isPersonal(path string) bool {
	parts := strings.Split(path, "/")
	if len(parts) < 3 || parts[0] != "api" {
		return false
	}
	switch parts[1] {
	case "me", "uploads":
		return true
	case "rooms":
		return len(parts) > 3 && slices.Contains([]string{"messages", "read", "threads"}, parts[3])
	}
	return false
}

/*
signedIn takes the session out of the answer to a sign-in: the server puts it
there for programs that keep it themselves, and the window has no use for it.

It is normally given as a cookie too, but need not be.
*/
func signedIn(jar *sessionJar, before string, response *Response, guest bool) {
	var fields map[string]json.RawMessage
	if json.Unmarshal(response.Body, &fields) != nil || fields["token"] == nil {
		return
	}
	var token string
	var ends time.Time
	var user struct {
		Address string `json:"address"`
	}
	_ = json.Unmarshal(fields["token"], &token)
	_ = json.Unmarshal(fields["expiresAt"], &ends)
	_ = json.Unmarshal(fields["user"], &user)
	delete(fields, "token")
	// What was read as JSON is written as JSON.
	response.Body, _ = json.Marshal(fields)

	if token == "" || !response.OK || !response.own {
		return
	}
	if response.gave == "" && !guest {
		jar.put(before, credentials.Session{
			Value: token, Secure: strings.HasPrefix(jar.home, "https:"), Ends: ends,
		}, user.Address)
		return
	}
	jar.belongs(token, user.Address)
}

/*
saysOver is whether the server itself says that nobody is signed in, and not
something on the way to it.
*/
func (r Response) saysOver() bool {
	var refusal struct {
		Code    string `json:"code"`
		Message string `json:"message"`
	}
	if r.Status != http.StatusUnauthorized || !r.own || json.Unmarshal(r.Body, &refusal) != nil {
		return false
	}
	// A server from before there was a code says it in these words.
	return refusal.Code == "unauthenticated" ||
		refusal.Code == "" && refusal.Message == "authentication is required"
}

/*
refusedWith is the status of an answer that is not a yes. "See other" after
something was sent says that it was taken, or may have been, and that is what
counts, whatever is found at the other place.
*/
func refusedWith(answer *http.Response) int {
	for at := answer; at != nil; at = at.Request.Response {
		if at.StatusCode == http.StatusSeeOther {
			return at.StatusCode
		}
	}
	return answer.StatusCode
}

// send makes one request to a server, with the session its client holds.
func send(ctx context.Context, client *http.Client, base string, request Request) (Response, error) {
	var body io.Reader
	if len(request.Body) > 0 {
		body = bytes.NewReader(request.Body)
	}

	url := base + "/" + strings.TrimPrefix(request.Path, "/")

	outgoing, err := http.NewRequestWithContext(ctx, request.Method, url, body)
	if err != nil {
		return Response{}, fmt.Errorf("building the request: %w", err)
	}
	if body != nil {
		outgoing.Header.Set("Content-Type", "application/json")
	}
	outgoing.Header.Set("Accept", "application/json")

	incoming, err := client.Do(outgoing)
	var leads *Leads
	if errors.As(err, &leads) {
		// An answer, though of no use: the interface says where it leads.
		return Response{Status: refusedWith(incoming), Leads: leads}, nil
	}
	if err != nil {
		// Unreachable, not refused. The interface says "offline" for this.
		return Response{}, fmt.Errorf("reaching %s: %w", base, err)
	}
	defer incoming.Body.Close()

	/*
		Bounded, because a server this client does not control could otherwise
		hand back a body large enough to exhaust memory. Ten megabytes is far
		above any JSON this API produces and far below a problem; attachments
		do not come through here.
	*/
	raw, err := io.ReadAll(io.LimitReader(incoming.Body, 10<<20))
	if err != nil {
		return Response{}, fmt.Errorf("reading the response: %w", err)
	}

	response := Response{
		Status: incoming.StatusCode,
		OK:     incoming.StatusCode >= 200 && incoming.StatusCode < 300,
	}

	/*
		Only when it is JSON. A proxy returning an HTML error page is a real
		thing that happens, and handing that to a JSON parser above would
		report a parse failure where the useful fact is the status.
	*/
	if json.Valid(raw) && len(raw) > 0 {
		response.Body = raw
	}
	response.own = originOf(incoming.Request.URL) == originOf(outgoing.URL)
	if !response.OK && !response.own {
		// Not this server's word, least of all that nobody is signed in.
		return Response{Status: http.StatusBadGateway, Leads: leadsTo(outgoing.URL, incoming.Request.URL)}, nil
	}
	if !response.OK {
		response.Status = refusedWith(incoming)
	}
	for _, cookie := range incoming.Cookies() {
		if response.own && cookie.Name == sessionCookie && cookie.MaxAge >= 0 {
			response.gave = cookie.Value
		}
	}

	// Seconds only. The HTTP date form is allowed by the specification and
	// this API does not send it; a value that is not a count of seconds is
	// left absent rather than guessed at.
	if after := incoming.Header.Get("Retry-After"); after != "" {
		if seconds, err := strconv.Atoi(after); err == nil && seconds >= 0 {
			response.RetryAfterSeconds = seconds
		}
	}

	return response, nil
}
