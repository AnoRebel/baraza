package api

import "sync"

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
	addresses map[string]string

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
	s.who.mu.Lock()
	defer s.who.mu.Unlock()
	if s.who.addresses == nil {
		s.who.addresses = map[string]string{}
	}
	s.who.addresses[server] = address
}

// SignedOut forgets it.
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
	delete(i.addresses, server)
}

// signedInTo is who is signed in to a server, or empty for nobody.
func (s *Service) signedInTo(server string) string {
	s.who.mu.RLock()
	defer s.who.mu.RUnlock()
	return s.who.addresses[server]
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
