package api

import (
	"log"
	"slices"
)

/*
The barazas somebody added, for the next time the application starts.

Addresses alone, and which was in use. Who somebody is there is the keychain's
to hold, and a session is held nowhere.
*/
type keptServers struct {
	Servers []string `json:"servers"`
	Current string   `json:"current"`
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
	if err := writePrivately(s.serversPath, keptServers{Servers: s.order, Current: s.current}); err != nil {
		log.Printf("baraza: the list of barazas could not be written: %v", err)
	}
}

/*
HasSession reports whether the current server has given this application a
session in this run. There is none when it starts, whoever the window remembers
from the last time.
*/
func (s *Service) HasSession() bool {
	_, session := s.frozen(s.CurrentServer())
	return session != ""
}
