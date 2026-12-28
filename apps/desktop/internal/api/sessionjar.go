package api

import (
	"net"
	"net/http"
	"net/http/cookiejar"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/AnoRebel/baraza/apps/desktop/internal/credentials"
)

// sessionCookie is what a server calls the session it gives.
const sessionCookie = "baraza_session"

/*
sessionJar holds what one server gave this application: its session, and any
other cookie.

An address is a scheme, a host and a port here, where a cookie's is the host
alone: what one address gave goes to no other, wherever a request is sent on to.

It also knows when the session ends, which a jar does not say, and whose it is.
*/
type sessionJar struct {
	// The server's address, as it is asked and as originOf spells it. An
	// ordinary jar tells an address in numbers with its port from one without.
	server *url.URL
	home   string

	mu      sync.Mutex
	jars    map[string]*cookiejar.Jar
	session credentials.Session
	// Who the server said has that session, or empty until it has.
	owner string
	// The one the server took back.
	ended string
	// Whether it is for one call, and nobody's to keep.
	passing bool
}

func newSessionJar(server string) *sessionJar {
	jar := &sessionJar{home: server, jars: map[string]*cookiejar.Jar{}}
	if address, err := url.Parse(server); err == nil {
		jar.server, jar.home = address, originOf(address)
	}
	return jar
}

// originOf spells an address in one way. A live connection is asked for as any
// other request is, over http or https.
func originOf(address *url.URL) string {
	scheme := strings.ToLower(address.Scheme)
	port := address.Port()
	if port == "" {
		port = map[string]string{"http": "80", "https": "443"}[scheme]
	}
	return scheme + "://" + net.JoinHostPort(strings.ToLower(address.Hostname()), port)
}

// at is the jar of one address. Called with the lock held.
func (j *sessionJar) at(address *url.URL) *cookiejar.Jar {
	origin := originOf(address)
	if j.jars[origin] == nil {
		// Errors only on an invalid public-suffix list, which is compiled in.
		j.jars[origin], _ = cookiejar.New(nil)
	}
	return j.jars[origin]
}

func (j *sessionJar) Cookies(address *url.URL) []*http.Cookie {
	j.mu.Lock()
	defer j.mu.Unlock()
	return j.at(address).Cookies(address)
}

func (j *sessionJar) SetCookies(address *url.URL, cookies []*http.Cookie) {
	j.give(address, cookies, false)
}

// guestJar is the same jar for the request that makes somebody a guest of one
// call: what the server gives in answer to that is for the call.
type guestJar struct{ *sessionJar }

func (j guestJar) SetCookies(address *url.URL, cookies []*http.Cookie) {
	j.give(address, cookies, true)
}

func (j *sessionJar) give(address *url.URL, cookies []*http.Cookie, passing bool) {
	j.mu.Lock()
	defer j.mu.Unlock()
	j.at(address).SetCookies(address, cookies)
	for _, cookie := range cookies {
		if cookie.Name != sessionCookie || originOf(address) != j.home {
			continue
		}
		session := credentials.Session{Value: cookie.Value, Secure: cookie.Secure, Ends: cookie.Expires}
		if cookie.MaxAge > 0 {
			session.Ends = time.Now().Add(time.Duration(cookie.MaxAge) * time.Second)
		}
		if cookie.Value == "" || cookie.MaxAge < 0 || over(session) {
			j.ended, j.session, j.owner = j.session.Value, credentials.Session{}, ""
			continue
		}
		if session.Value != j.session.Value {
			j.owner, j.passing = "", passing
		}
		j.session = session
	}
}

func over(session credentials.Session) bool {
	return !session.Ends.IsZero() && !session.Ends.After(time.Now())
}

// holds is the session there is, or one with no value.
func (j *sessionJar) holds() credentials.Session {
	j.mu.Lock()
	defer j.mu.Unlock()
	if over(j.session) {
		return credentials.Session{}
	}
	return j.session
}

// toKeep is the session there is, if it is that person's and not only passing.
func (j *sessionJar) toKeep(who string) credentials.Session {
	j.mu.Lock()
	defer j.mu.Unlock()
	if j.passing || j.owner == "" || j.owner != who || over(j.session) {
		return credentials.Session{}
	}
	return j.session
}

// whose is who has the session there is, or empty where the server has not said.
func (j *sessionJar) whose() string {
	j.mu.Lock()
	defer j.mu.Unlock()
	return j.owner
}

// belongs is the server saying whose a session is. Of no matter if there is
// another by now.
func (j *sessionJar) belongs(value, who string) {
	j.mu.Lock()
	defer j.mu.Unlock()
	if value != "" && j.session.Value == value {
		j.owner = who
	}
}

// justHeld is the session there is, or else the one the server took back.
func (j *sessionJar) justHeld() string {
	if value := j.holds().Value; value != "" {
		return value
	}
	j.mu.Lock()
	defer j.mu.Unlock()
	return j.ended
}

// put gives it somebody's session that was not given as a cookie, in place of
// the one it is taken to have: if it has another, the server gave that since.
func (j *sessionJar) put(from string, session credentials.Session, who string) {
	j.set(from, session, who, &http.Cookie{
		Name: sessionCookie, Value: session.Value, Path: "/",
		Secure: session.Secure, HttpOnly: true, SameSite: http.SameSiteLaxMode, Expires: session.Ends,
	})
}

// drop takes a session out, if it is still the one there is.
func (j *sessionJar) drop(value string) {
	if value != "" {
		j.set(value, credentials.Session{}, "", &http.Cookie{Name: sessionCookie, Path: "/", MaxAge: -1})
	}
}

// set changes the session, if it is what it is taken to be.
func (j *sessionJar) set(from string, session credentials.Session, who string, cookie *http.Cookie) {
	j.mu.Lock()
	defer j.mu.Unlock()
	if j.server == nil || j.session.Value != from {
		return
	}
	j.at(j.server).SetCookies(j.server, []*http.Cookie{cookie})
	j.session, j.owner, j.ended, j.passing = session, who, "", false
}
