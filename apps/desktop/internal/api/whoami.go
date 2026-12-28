package api

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/cookiejar"
	"net/url"
	"sync"
	"time"
)

/*
Who is signed in, as far as Go needs to know it.

Only the address — "someone@server" — so that a message this person sent
themselves does not raise a banner on their own machine, and so that a banner is
answered only as the person it was shown to. The session, the
password and everything else stay where they are; this is a label, not a
credential, and it is deliberately not enough to act as anybody.

Told rather than discovered: the webview learns who it is from /api/me during
sign-in, and Go has no reason to ask a second time. It is cleared on sign-out
for the same reason a session is — the next person at this machine is not the
last one.
*/
type identity struct {
	mu sync.RWMutex
	// By server, since each has its own session and a banner may be answered
	// after another has been chosen.
	people map[string]person

	/*
		Whether banners keep what was written to themselves, and what they say
		instead. The account's "keep messages off the lock screen", which the
		web client applies to its push notifications; a desktop banner is shown
		to whoever is at the screen just the same. The words are the webview's,
		in this person's language.
	*/
	private     bool
	placeholder string
}

// person is who signed in to a server, and the session they were given.
type person struct{ address, session string }

/*
KeepContentPrivate says whether message banners show what was written, and
what they say in its place when they do not.
*/
func (s *Service) KeepContentPrivate(private bool, placeholder string) {
	s.who.mu.Lock()
	defer s.who.mu.Unlock()
	s.who.private = private
	s.who.placeholder = placeholder
}

// bannerBody is what a message's banner says, its words or the placeholder,
// and whether the words are kept back.
func (s *Service) bannerBody(words string) (string, bool) {
	s.who.mu.RLock()
	defer s.who.mu.RUnlock()
	if s.who.private && s.who.placeholder != "" {
		return s.who.placeholder, true
	}
	return words, s.who.private
}

// SignedInAs records who the webview signed in as, on the current server.
func (s *Service) SignedInAs(address string) {
	server := s.CurrentServer()
	_, session := s.frozen(server)
	s.who.know(server, person{address, session})
}

func (i *identity) know(server string, who person) {
	i.mu.Lock()
	defer i.mu.Unlock()
	if i.people == nil {
		i.people = map[string]person{}
	}
	i.people[server] = who
}

/*
SignedOut forgets it. Also when a session ended by itself, so it says nothing
about what was typed: only signing out does. See signingOut.
*/
func (s *Service) SignedOut() {
	s.who.forget(s.CurrentServer())
	s.who.mu.Lock()
	defer s.who.mu.Unlock()
	// The next person at this machine has their own setting.
	s.who.private = false
}

func (i *identity) forget(server string) {
	i.mu.Lock()
	defer i.mu.Unlock()
	delete(i.people, server)
}

// signedInTo is who is signed in to a server, or empty for nobody.
func (s *Service) signedInTo(server string) string {
	s.who.mu.RLock()
	defer s.who.mu.RUnlock()
	return s.who.people[server].address
}

/*
signingOut is somebody saying that they are done here: what they typed and could
not send goes with them. Heard from their asking the server for it, which is the
only thing that means it, and before the server has answered, as they may have
no connection.
*/
func (s *Service) signingOut(server string) {
	who := s.signedInTo(server)
	if who == "" {
		return
	}
	s.who.forget(server)
	s.unsent.drop(func(reply UnsentReply) bool { return reply.Server == server && reply.Who == who })
	s.forgotten(server, who)
}

/*
frozen is a client with the session a server has given this one, and which
session that is. A later one does not reach it.
*/
func (s *Service) frozen(server string) (*http.Client, string) {
	s.mu.RLock()
	client := s.clients[server]
	s.mu.RUnlock()
	address, err := url.Parse(server)
	if client == nil || err != nil {
		return nil, ""
	}
	cookies := client.Jar.Cookies(address)
	jar, _ := cookiejar.New(nil)
	jar.SetCookies(address, cookies)
	session := ""
	for _, cookie := range cookies {
		session += cookie.String() + ";"
	}
	return &http.Client{Jar: jar, Transport: client.Transport, Timeout: client.Timeout}, session
}

/*
sessionOf is a client that acts as one person on one server, whoever signs in
there meanwhile.

A session other than the one they are known by is asked whose it is. It may be
theirs, given again when they changed something about their account, or that of
somebody who has just signed in.
*/
func (s *Service) sessionOf(ctx context.Context, server, who string) (*http.Client, error) {
	s.who.mu.RLock()
	known := s.who.people[server]
	s.who.mu.RUnlock()
	client, session := s.frozen(server)
	if client == nil || who == "" || known.address != who {
		return nil, ErrNotSignedIn
	}
	if session == known.session {
		return client, nil
	}

	response, err := send(ctx, client, server, Request{Method: http.MethodGet, Path: "/api/me"})
	if err != nil {
		return nil, err
	}
	var me struct {
		Address string `json:"address"`
	}
	if !response.OK || json.Unmarshal(response.Body, &me) != nil || me.Address != who {
		return nil, ErrNotSignedIn
	}
	return client, nil
}

/*
isMe reports whether an address is the person signed in to a server here.

Empty is nobody: before sign-in, or after sign-out, nothing is suppressed —
which errs towards showing a notification rather than swallowing one, and a
banner for a message nobody sent is not a state this can reach.
*/
func (s *Service) isMe(server, address string) bool {
	me := s.signedInTo(server)
	return me != "" && me == address
}

// Presence is what a server says about who is signed in there.
type Presence struct {
	// Added is whether it is one of this person's servers at all.
	Added bool `json:"added"`
	// Answers is whether it could be asked.
	Answers bool `json:"answers"`
	// Who is signed in there, or empty for nobody.
	Who string `json:"who"`
}

/*
WhoIsAt asks one of the servers who is signed in there, without going to it, so
that somebody can stay where they are if it is of no use.
*/
func (s *Service) WhoIsAt(ctx context.Context, server string) Presence {
	client, _ := s.frozen(server)
	if client == nil {
		return Presence{}
	}
	// Somebody has pressed something and is waiting.
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	response, err := send(ctx, client, server, Request{Method: http.MethodGet, Path: "/api/me"})
	var me struct {
		Address string `json:"address"`
	}
	switch {
	case err != nil:
	case response.Status == http.StatusUnauthorized, response.Status == http.StatusForbidden:
		return Presence{Added: true, Answers: true}
	case response.OK && json.Unmarshal(response.Body, &me) == nil && me.Address != "":
		return Presence{Added: true, Answers: true, Who: me.Address}
	}
	return Presence{Added: true}
}
