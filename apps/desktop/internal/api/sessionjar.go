package api

import (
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

It also knows when the session ends, which a jar does not say, and tells whoever
keeps it that the server gave another.
*/
type sessionJar struct {
	home    string
	changed func()

	mu      sync.Mutex
	jars    map[string]*cookiejar.Jar
	session credentials.Session
	// The one the server took back.
	ended string
	// Whether it is for one call, and nobody's to keep.
	passing bool
}

func newSessionJar(server string, changed func()) *sessionJar {
	home := server
	if address, err := url.Parse(server); err == nil {
		home = originOf(address)
	}
	return &sessionJar{home: home, changed: changed, jars: map[string]*cookiejar.Jar{}}
}

// originOf spells an address in one way. A live connection is asked for as any
// other request is, over http or https.
func originOf(address *url.URL) string {
	scheme := strings.ToLower(address.Scheme)
	port := address.Port()
	if port == "" {
		port = map[string]string{"http": "80", "https": "443"}[scheme]
	}
	return scheme + "://" + strings.ToLower(address.Hostname()) + ":" + port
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
	j.mu.Lock()
	j.at(address).SetCookies(address, cookies)
	given := false
	for _, cookie := range cookies {
		if cookie.Name != sessionCookie || originOf(address) != j.home {
			continue
		}
		session := credentials.Session{Value: cookie.Value, Secure: cookie.Secure, Ends: cookie.Expires}
		if cookie.MaxAge > 0 {
			session.Ends = time.Now().Add(time.Duration(cookie.MaxAge) * time.Second)
		}
		if cookie.Value == "" || cookie.MaxAge < 0 || over(session) {
			j.ended, j.session = j.session.Value, credentials.Session{}
			continue
		}
		given = session.Value != j.session.Value
		j.session, j.passing = session, false
	}
	j.mu.Unlock()
	if given && j.changed != nil {
		j.changed()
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

// toKeep is the session there is, unless it is only passing.
func (j *sessionJar) toKeep() credentials.Session {
	session := j.holds()
	j.mu.Lock()
	defer j.mu.Unlock()
	if j.passing {
		return credentials.Session{}
	}
	return session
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

// pass says that the session there is, is for one call.
func (j *sessionJar) pass() {
	j.mu.Lock()
	defer j.mu.Unlock()
	j.passing = true
}

// put gives it a session that was kept, unless the server has given it one since.
func (j *sessionJar) put(session credentials.Session) {
	j.set("", session, &http.Cookie{
		Name: sessionCookie, Value: session.Value, Path: "/",
		Secure: session.Secure, HttpOnly: true, SameSite: http.SameSiteLaxMode, Expires: session.Ends,
	})
}

// drop takes a session out, if it is still the one there is.
func (j *sessionJar) drop(value string) {
	if value != "" {
		j.set(value, credentials.Session{}, &http.Cookie{Name: sessionCookie, Path: "/", MaxAge: -1})
	}
}

// set changes the session, if it is what it is taken to be.
func (j *sessionJar) set(from string, session credentials.Session, cookie *http.Cookie) {
	address, err := url.Parse(j.home)
	if err != nil {
		return
	}
	j.mu.Lock()
	defer j.mu.Unlock()
	if j.session.Value != from {
		return
	}
	j.at(address).SetCookies(address, []*http.Cookie{cookie})
	j.session, j.ended, j.passing = session, "", false
}
