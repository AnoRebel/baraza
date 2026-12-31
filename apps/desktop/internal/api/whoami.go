package api

import (
	"context"
	"encoding/json"
	"maps"
	"net/http"
	"net/url"
	"slices"
	"sync"
	"time"
)

/*
Who is signed in, as far as Go needs to know it.

Only the address — "someone@server" — so that a message this person sent
themselves does not raise a banner on their own machine, and so that a banner is
answered only as the person it was shown to. The session and
everything else stay where they are; this is a label, not a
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
	// Who signed out in this run and has not signed in again, which is not the
	// same as nobody being known.
	left map[membership]bool
	/*
		What somebody goes by since they changed their username in this run, by
		the name they had. What was shown to them until then still names that.
	*/
	renamed map[membership]string
	// How much each wants to hear of, as the webview has read it.
	choices map[membership]Choices

	/*
		Whether banners keep what was written to themselves. The account's "keep
		messages off the lock screen", which the web client applies to its push
		notifications; a desktop banner is shown to whoever is at the screen just
		the same.

		They do for anybody not in here: until the webview has read the setting
		nobody knows, and words that were shown cannot be taken back.
	*/
	private map[membership]bool
}

// person is who signed in to a server, and the session they were given.
type person struct{ address, session string }

// membership is one person on one server.
type membership struct{ server, who string }

/*
KeepContentPrivate says whether somebody's message banners keep what was written
to themselves, on the current server, each time that is read or changed. Until
then, and after they or the baraza have gone, they do.
*/
func (s *Service) KeepContentPrivate(who string, private bool) {
	server := s.CurrentServer()
	s.who.mu.Lock()
	if s.who.private == nil {
		s.who.private = map[membership]bool{}
	}
	s.who.private[membership{server, who}] = private
	here := s.who.people[server].address
	s.who.mu.Unlock()
	// What waits to be shown is not for somebody who went to another baraza as
	// this was asked for them to decide on.
	if here == "" || here == who {
		s.hidden(private, s.insteadOfWords())
	}
}

// insteadOfWords is what a message says with its words hidden, or empty where the
// interface has not said yet.
func (s *Service) insteadOfWords() string {
	return s.banner(func(w BannerWords) string { return w.HiddenMessage }, nil)
}

// bannerBody is what the banner of a message on a server says, its words or what
// stands for them, and whether the words are kept back.
func (s *Service) bannerBody(server, words string) (string, bool) {
	s.who.mu.RLock()
	private, known := s.who.private[membership{server, s.who.people[server].address}]
	s.who.mu.RUnlock()
	if known && !private {
		return words, false
	}
	return s.insteadOfWords(), true
}

/*
SignedInAs records who the webview signed in as, on the current server, and the
address they had until now if they have just changed it: what they typed and
could not send is theirs under the new one.
*/
func (s *Service) SignedInAs(address, before string) {
	server := s.CurrentServer()
	s.mu.RLock()
	jar := s.jarOf(server)
	s.mu.RUnlock()
	_, session := s.frozen(server)
	if jar != nil {
		switch owner := jar.whose(); owner {
		case "", address:
		case before:
			jar.belongs(session, address)
		default:
			// Asked before the session there is now was given. Who has that one
			// is said next.
			return
		}
	}
	s.who.know(server, person{address, session}, before)
	s.keepSignedIn(server, address)
	if before == "" {
		return
	}
	s.unsent.change(func(held []UnsentReply) []UnsentReply {
		for i := range held {
			if held[i].Server == server && held[i].Who == before {
				held[i].Who = address
			}
		}
		return held
	})
}

// nowAt is the address somebody goes by on a server, given any they had in this
// run.
func (s *Service) nowAt(server, who string) string {
	s.who.mu.RLock()
	defer s.who.mu.RUnlock()
	return s.who.now(server, who)
}

// now is nowAt, with the lock held.
func (i *identity) now(server, who string) string {
	if now, changed := i.renamed[membership{server, who}]; changed {
		return now
	}
	return who
}

// names are all those somebody had on a server in this run, and has.
func (s *Service) names(server, who string) []string {
	s.who.mu.RLock()
	defer s.who.mu.RUnlock()
	names := []string{who}
	for had := range s.who.renamed {
		if had.server == server && s.who.now(server, had.who) == who {
			names = append(names, had.who)
		}
	}
	return names
}

/*
hasLeft reports whether somebody said that they are done on a server: signed
out, or removed it. A session that ended by itself is neither.
*/
func (s *Service) hasLeft(server, who string) bool {
	s.mu.RLock()
	removed := s.removed[server]
	s.mu.RUnlock()
	s.who.mu.RLock()
	defer s.who.mu.RUnlock()
	return removed || s.who.left[membership{server, s.who.now(server, who)}]
}

func (i *identity) know(server string, who person, before string) {
	i.mu.Lock()
	defer i.mu.Unlock()
	if i.people == nil {
		i.people = map[string]person{}
	}
	i.people[server] = who
	delete(i.left, membership{server, who.address})
	// Theirs from now on, whoever had it.
	delete(i.renamed, membership{server, who.address})
	if before != "" && before != who.address {
		if i.renamed == nil {
			i.renamed = map[membership]string{}
		}
		// Each leads to the last, not through names somebody else may take.
		for had, now := range i.renamed {
			if had.server == server && now == before {
				i.renamed[had] = who.address
			}
		}
		i.renamed[membership{server, before}] = who.address

		// Their choice about hidden words goes with them, and whoever else had
		// either name has left none behind.
		had, now := membership{server, before}, membership{server, who.address}
		private, known := i.private[had]
		delete(i.private, had)
		delete(i.private, now)
		if known {
			i.private[now] = private
		}
	}
}

/*
SignedOut forgets it. Also when a session ended by itself, so it says nothing
about what was typed: only signing out does. See signingOut.

Not where somebody has only gone to another baraza, before or after this is
heard: they are still signed in at theirs, and its notifications are answered as
them.
*/
func (s *Service) SignedOut(who string) {
	server := s.CurrentServer()
	if who != "" {
		s.mu.RLock()
		jar := s.jarOf(server)
		s.mu.RUnlock()
		if s.signedInTo(server) != who || jar != nil && jar.toKeep(who).Value != "" {
			return
		}
	}
	s.who.forget(server)
	// Nor is what still waits to be shown for whoever comes to this machine next.
	s.hidden(true, s.insteadOfWords())
}

func (i *identity) forget(server string) {
	i.mu.Lock()
	defer i.mu.Unlock()
	delete(i.people, server)
	maps.DeleteFunc(i.choices, func(of membership, _ Choices) bool { return of.server == server })
	maps.DeleteFunc(i.private, func(of membership, _ bool) bool { return of.server == server })
}

// Choice is how much somebody wants to hear of one conversation.
type Choice struct {
	// Level is "all", "mentions" or "none". Anything else is "mentions".
	Level string `json:"level"`
	Muted bool   `json:"muted"`
}

// Choices are somebody's default, and the conversations they set apart from it.
type Choices struct {
	Default Choice            `json:"default"`
	Rooms   map[string]Choice `json:"rooms"`
}

/*
UseChoices records how much somebody wants to hear of on the current server,
each time they are read or changed. Until then, and after they have gone, it is
what everybody starts with: mentions, and what is written to them alone.

Only for a server that does not send notices, being older. One that does goes by
them itself, and by what is not known here: which threads they follow, a status
that silences, a summary instead.
*/
func (s *Service) UseChoices(who string, choices Choices) {
	server := s.CurrentServer()
	s.who.mu.Lock()
	defer s.who.mu.Unlock()
	if s.who.choices == nil {
		s.who.choices = map[membership]Choices{}
	}
	s.who.choices[membership{server, who}] = choices
}

// chooseAgain forgets the choices, and whether words are hidden, which are read
// again wherever somebody goes.
func (i *identity) chooseAgain() {
	i.mu.Lock()
	defer i.mu.Unlock()
	clear(i.choices)
	clear(i.private)
}

// wants is whether who is signed in to a server wants to hear of a message in
// one of its conversations: one that is to them, or any. See UseChoices for where
// that is asked.
func (s *Service) wants(server, room string, toThem bool) bool {
	s.who.mu.RLock()
	defer s.who.mu.RUnlock()
	choices := s.who.choices[membership{server, s.who.people[server].address}]
	choice, apart := choices.Rooms[room]
	if !apart {
		choice = choices.Default
	}
	return !choice.Muted && choice.Level != "none" && (toThem || choice.Level == "all")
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
	s.mu.Lock()
	// What was last chosen there stays chosen.
	s.letGo(server, s.keeping.notes[server].Keep)
	s.mu.Unlock()
	who := s.signedInTo(server)
	if who == "" {
		return
	}
	s.who.forget(server)
	// Before their words are dropped, so that one being written down now is
	// dropped by whoever writes it.
	s.who.mu.Lock()
	if s.who.left == nil {
		s.who.left = map[membership]bool{}
	}
	s.who.left[membership{server, who}] = true
	s.who.mu.Unlock()
	names := s.names(server, who)
	s.unsent.drop(func(reply UnsentReply) bool {
		return reply.Server == server && slices.Contains(names, reply.Who)
	})
	for _, name := range names {
		s.forgotten(server, name)
	}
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
	jar := newSessionJar(server)
	jar.SetCookies(address, cookies)
	session := ""
	for _, cookie := range cookies {
		if cookie.Name == sessionCookie {
			session = cookie.Value
		}
	}
	return &http.Client{
		Jar: jar, Transport: client.Transport, Timeout: client.Timeout, CheckRedirect: client.CheckRedirect,
	}, session
}

/*
sessionOf is a client that acts as one person on one server, whoever signs in
there meanwhile.

A session other than the one they are known by is asked whose it is. It may be
theirs, given again when they changed something about their account, or that of
somebody who has just signed in.
*/
func (s *Service) sessionOf(ctx context.Context, server, who string) (*http.Client, error) {
	who = s.nowAt(server, who)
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
	if response.Leads != nil {
		return nil, response.Leads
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
	// Removed is whether somebody took it off their list. One that is merely
	// not on it was there in an earlier run, when the notification was shown.
	Removed bool `json:"removed"`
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
	s.mu.Lock()
	if s.keeping.notes[server].Entry == entryKept && !s.removed[server] {
		// Kept from an earlier run, and not used in this one yet.
		s.clientFor(server)
		s.look(server)
	}
	s.mu.Unlock()
	s.waitForKeychain(ctx, server, startsWithin)
	client, _ := s.frozen(server)
	if client == nil {
		s.mu.RLock()
		defer s.mu.RUnlock()
		// Nobody has a session where there is no client to hold it.
		return Presence{Removed: s.removed[server], Answers: !s.removed[server]}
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
		return Presence{Answers: true}
	case response.OK && json.Unmarshal(response.Body, &me) == nil && me.Address != "":
		return Presence{Answers: true, Who: me.Address}
	}
	return Presence{}
}
