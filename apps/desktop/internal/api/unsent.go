package api

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"log"
	"os"
	"path/filepath"
	"slices"
	"sync"
	"time"
)

/*
What somebody typed in a notification, until the server has it or it is back in
their message box.

On this device only, and written down before it is sent: the notification it was
typed in is gone by then, and the one that says it failed may be dismissed,
refused by the system or lost with a restart. Given only to whoever wrote it,
and forgotten when they sign out.
*/

// How far an answer got.
const (
	// answerSending is on its way. Found so when the application starts, it is
	// one that was cut short, and may have arrived.
	answerSending = "sending"
	answerFailed  = "failed"
	answerUnsure  = "unsure"
)

// UnsentReply is one answer that is not known to have arrived.
type UnsentReply struct {
	// Token is what the server recognises a second try by, and what names it
	// here.
	Token  string `json:"token"`
	Who    string `json:"who"`
	Server string `json:"server"`
	Room   string `json:"room"`
	Thread string `json:"thread,omitempty"`
	Text   string `json:"text"`
	State  string `json:"state"`
}

type unsentReplies struct {
	mu sync.Mutex
	// path is empty where there is nowhere to write, and then they last as long
	// as the application runs.
	path string
	// Oldest first.
	held []UnsentReply
}

/*
KeepUnsentIn says where unsent answers are written, and reads those already
there. A function rather than a method, so that it is not bound.
*/
func KeepUnsentIn(s *Service, path string) {
	u := &s.unsent
	u.mu.Lock()
	defer u.mu.Unlock()
	var held []UnsentReply
	var read bool
	if u.path, read = readPrivately(path, &held); !read {
		return
	}
	for i := range held {
		held[i].Server = Spelled(held[i].Server)
		if held[i].State == answerSending {
			held[i].State = answerUnsure
		}
	}
	u.held = append(held, u.held...)
}

// change edits what is held and writes it down.
func (u *unsentReplies) change(edit func([]UnsentReply) []UnsentReply) {
	u.mu.Lock()
	defer u.mu.Unlock()
	u.held = edit(u.held)
	if u.path == "" {
		return
	}
	if err := writePrivately(u.path, u.held); err != nil {
		log.Printf("baraza: the unsent replies could not be written: %v", err)
	}
}

func (u *unsentReplies) add(reply UnsentReply) {
	u.change(func(held []UnsentReply) []UnsentReply { return append(held, reply) })
}

// settle records how one ended. One that was forgotten meanwhile stays so.
func (u *unsentReplies) settle(token, state string) {
	u.change(func(held []UnsentReply) []UnsentReply {
		for i := range held {
			if held[i].Token == token {
				held[i].State = state
			}
		}
		return held
	})
}

// cutShort is for one whose sending stopped before it was settled, by a panic:
// it may have arrived, and what was typed is not to wait for the next start.
func (u *unsentReplies) cutShort(token string) {
	u.mu.Lock()
	sending := slices.ContainsFunc(u.held, func(reply UnsentReply) bool {
		return reply.Token == token && reply.State == answerSending
	})
	u.mu.Unlock()
	if sending {
		u.settle(token, answerUnsure)
	}
}

func (u *unsentReplies) drop(gone func(UnsentReply) bool) {
	u.change(func(held []UnsentReply) []UnsentReply { return slices.DeleteFunc(held, gone) })
}

/*
UnsentReplies are what somebody typed in answer in a conversation of the current
server, or in one of its threads, and could not send. Oldest first, and without
any still on their way.
*/
func (s *Service) UnsentReplies(who, room, thread string) []UnsentReply {
	server := s.CurrentServer()
	s.unsent.mu.Lock()
	defer s.unsent.mu.Unlock()
	found := []UnsentReply{}
	for _, reply := range s.unsent.held {
		if reply.Who == who && reply.Server == server && reply.Room == room &&
			reply.Thread == thread && reply.State != answerSending {
			found = append(found, reply)
		}
	}
	return found
}

// LetGoOfReplies forgets answers that are safe somewhere else, or that their
// writer does not want.
func (s *Service) LetGoOfReplies(tokens []string) {
	s.unsent.drop(func(reply UnsentReply) bool { return slices.Contains(tokens, reply.Token) })
}

/*
readPrivately reads what writePrivately wrote, and says whether there was
anything to read and where to write from now on.

A file that cannot be read is moved aside: somebody may still get something out
of it, and what comes next needs the place. Where it cannot be moved, nothing is
written over it, and there is nowhere to write.
*/
func readPrivately(path string, into any) (writeTo string, read bool) {
	raw, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return path, false
	}
	if err == nil {
		err = json.Unmarshal(raw, into)
	}
	if err == nil {
		return path, true
	}
	name := filepath.Base(path)
	log.Printf("baraza: %s could not be read: %v", name, err)
	if err := os.Rename(path, fmt.Sprintf("%s.unreadable-%d", path, time.Now().Unix())); err != nil {
		log.Printf("baraza: nor moved aside, so what belongs in %s lasts only while the application runs: %v", name, err)
		return "", false
	}
	return path, false
}

/*
writePrivately puts something in a file only this person can read, whole or not
at all: written beside it and swapped in, so that a crash leaves what was there.
*/
func writePrivately(path string, what any) error {
	raw, err := json.Marshal(what)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	// Made for its owner alone, on every system.
	file, err := os.CreateTemp(filepath.Dir(path), filepath.Base(path)+".*")
	if err != nil {
		return err
	}
	defer func() { _ = os.Remove(file.Name()) }()
	_, err = file.Write(raw)
	// Down to the disk before the swap, or a power cut could leave neither.
	if err := errors.Join(err, file.Sync(), file.Close()); err != nil {
		return err
	}
	return os.Rename(file.Name(), path)
}
