package api

import (
	"encoding/json"
	"net/http"
	"strings"
	"sync"
	"time"
)

/*
What somebody has in front of them, so that notifications about it go.

Heard from what the interface tells the server: which conversation is on screen
while its window is in front, and which thread has been read. Not from a
conversation being marked as read, which is also done as messages arrive in a
window that can be seen but is not the one being used. Somebody may be answering
from the notification just then.
*/
type onScreen struct {
	mu sync.Mutex
	// The conversation in front, and the server it is on.
	server, room string
	// Until when the interface may still have to say what is in front, or zero
	// once it has. See settling.
	settles time.Time
	// A thread read while the window was not in front, which counts once it is.
	readAway struct{ room, thread string }
	// Told what has been opened. See OnOpened.
	opened func(server, room, thread string)
}

// How long the interface has, once a connection is open, to say what is in front.
// It does at once, unless nothing is: a window that is closed says nothing.
const settlesFor = 2 * time.Second

/*
OnOpened says what to do about notifications once their conversation, or one
thread in it, is in front of somebody. A function rather than a method, so that
it is not bound.
*/
func OnOpened(s *Service, do func(server, room, thread string)) { s.onScreen.opened = do }

/*
LookAway is that nothing is in front any more, whatever the interface said last:
it may not have noticed that its window was left, and a conversation wrongly
thought to be in front would be silent. It says so again when it is back. A
function rather than a method, as OnOpened is.
*/
func LookAway(s *Service) {
	s.onScreen.mu.Lock()
	defer s.onScreen.mu.Unlock()
	s.onScreen.room = ""
}

// inFront is whether somebody is looking at a conversation. A thread in it may be
// open or not.
func (s *Service) inFront(server, room string) bool {
	s.onScreen.mu.Lock()
	defer s.onScreen.mu.Unlock()
	return room != "" && s.onScreen.room == room && s.onScreen.server == server
}

// connected is that a connection is open, and the interface is to say again what
// is in front.
func (s *Service) connected() {
	s.onScreen.mu.Lock()
	defer s.onScreen.mu.Unlock()
	s.onScreen.settles = time.Now().Add(settlesFor)
}

// settling is whether what is in front is not known yet, on a connection that has
// just opened.
func (s *Service) settling() bool {
	s.onScreen.mu.Lock()
	defer s.onScreen.mu.Unlock()
	return time.Now().Before(s.onScreen.settles)
}

// lookingAt takes what the interface sends over the live connection.
func (s *Service) lookingAt(message json.RawMessage) {
	var said struct {
		Action string `json:"action"`
		Room   string `json:"room"`
	}
	if json.Unmarshal(message, &said) != nil || said.Action != "viewing" {
		return
	}
	server := s.CurrentServer()
	o := &s.onScreen
	o.mu.Lock()
	o.server, o.room, o.settles = server, said.Room, time.Time{}
	away := o.readAway
	if said.Room != "" {
		o.readAway.room, o.readAway.thread = "", ""
	}
	o.mu.Unlock()
	if said.Room == "" || o.opened == nil {
		return
	}
	o.opened(server, said.Room, "")
	if away.room == said.Room {
		o.opened(server, away.room, away.thread)
	}
}

// readThread takes a request that marks a thread as read; any other is nothing.
func (s *Service) readThread(server string, request Request) {
	parts := strings.Split(strings.Trim(request.Path, "/"), "/")
	if request.Method != http.MethodPost || len(parts) != 6 ||
		parts[0] != "api" || parts[1] != "rooms" || parts[3] != "threads" || parts[5] != "read" {
		return
	}
	room, thread := parts[2], parts[4]
	o := &s.onScreen
	o.mu.Lock()
	inFront := o.server == server && o.room == room
	if !inFront {
		o.readAway.room, o.readAway.thread = room, thread
	}
	o.mu.Unlock()
	if inFront && o.opened != nil {
		o.opened(server, room, thread)
	}
}
