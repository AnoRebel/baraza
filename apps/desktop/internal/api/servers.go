package api

import (
	"log"
	"slices"
)

/*
The barazas somebody added, for the next time the application starts.

Addresses alone, which was in use, and whether the keychain holds a session for
each. Who somebody is there, and the session, are the keychain's to hold.
*/
type keptServers struct {
	Servers []string        `json:"servers"`
	Current string          `json:"current"`
	Notes   map[string]note `json:"notes,omitempty"`
	Tidied  bool            `json:"tidied,omitempty"`
}

/*
KeepServersIn says where the list of barazas is written, and reads the one
already there. A function rather than a method, so that it is not bound.

Each address is checked as one typed in is, so that a file somebody edited leads
nowhere that typing could not. Only the one in use is made ready to be asked
anything: the others are names on a list until somebody chooses them.
*/
func KeepServersIn(s *Service, path string) {
	s.mu.Lock()
	defer s.mu.Unlock()

	var kept keptServers
	var read bool
	s.serversPath, read = readPrivately(path, &kept)
	if !read {
		return
	}
	s.keeping.notes, s.keeping.tidied = notesOf(kept.Notes), kept.Tidied
	for server := range kept.Notes {
		// Tidied again, which moves what the keychain has under the old spelling.
		s.keeping.tidied = s.keeping.tidied && Spelled(server) == server
	}
	for _, address := range kept.Servers {
		checked, err := ParseAddress(address)
		if err != nil {
			log.Printf("baraza: an address on the list of barazas was left out: %v", err)
			continue
		}
		if !slices.Contains(s.order, checked.URL) {
			s.order = append(s.order, checked.URL)
		}
	}
	if len(s.order) == 0 {
		return
	}
	s.current = s.order[0]
	if last, err := ParseAddress(kept.Current); err == nil && slices.Contains(s.order, last.URL) {
		s.current = last.URL
	}
	s.clientFor(s.current)
}

// keepServers writes the list down. Called with the lock held.
func (s *Service) keepServers() {
	if s.serversPath == "" {
		return
	}
	if err := writePrivately(s.serversPath, keptServers{s.order, s.current, s.keeping.notes, s.keeping.tidied}); err != nil {
		log.Printf("baraza: the list of barazas could not be written: %v", err)
	}
}
