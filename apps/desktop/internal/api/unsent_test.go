package api

import (
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func texts(replies []UnsentReply) string {
	var all []string
	for _, reply := range replies {
		all = append(all, reply.State+" "+reply.Text)
	}
	return strings.Join(all, ", ")
}

// Whatever happens to the application while an answer is on its way, the words
// are already on the disk, and nobody else on the machine can read them.
func TestAnAnswerIsWrittenDownBeforeItIsSent(t *testing.T) {
	path := filepath.Join(t.TempDir(), "baraza", "unsent-replies.json")
	stub := newBarazaStub(t)
	service := New()
	KeepUnsentIn(service, path)
	target := signedInAt(t, service, stub)

	var during string
	stub.before(func() {
		raw, _ := os.ReadFile(path)
		during = string(raw)
		if found := service.UnsentReplies(target.Who, target.Room, target.Thread); len(found) != 0 {
			t.Errorf("one still being sent was offered: %v", found)
		}
	})
	if err := service.Answer(t.Context(), target, "on my way"); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(during, "on my way") {
		t.Errorf("while it was being sent the file held %q", during)
	}
	if info, err := os.Stat(path); err != nil || runtime.GOOS != "windows" && info.Mode().Perm() != 0o600 {
		t.Errorf("the file is %v (%v), not its owner's alone", info.Mode(), err)
	}
	if raw, _ := os.ReadFile(path); strings.Contains(string(raw), "on my way") {
		t.Errorf("once sent it is still held: %s", raw)
	}
	if left, _ := filepath.Glob(path + ".*"); len(left) != 0 {
		t.Errorf("left behind: %v", left)
	}
}

func TestAnswersThatFailAreAllKept(t *testing.T) {
	path := filepath.Join(t.TempDir(), "unsent-replies.json")
	stub := newBarazaStub(t)
	service := New()
	KeepUnsentIn(service, path)
	target := signedInAt(t, service, stub)

	stub.does(0, http.StatusForbidden)
	for _, text := range []string{"one", "two"} {
		if service.Answer(t.Context(), target, text) == nil {
			t.Fatal("a refused answer was reported as sent")
		}
	}
	elsewhere := target
	elsewhere.Thread = "$another"
	_ = service.Answer(t.Context(), elsewhere, "three")

	// By another run of the application, as well as this one.
	again := New()
	KeepUnsentIn(again, path)
	if _, err := again.UseServer(target.Server); err != nil {
		t.Fatal(err)
	}
	for _, s := range []*Service{service, again} {
		mine := s.UnsentReplies(target.Who, target.Room, target.Thread)
		if got := texts(mine); got != "failed one, failed two" {
			t.Errorf("kept %q", got)
		}
		if other := s.UnsentReplies("somebody@else.example", target.Room, target.Thread); len(other) != 0 {
			t.Errorf("somebody else was given %v", other)
		}
	}

	service.LetGoOfReplies([]string{service.UnsentReplies(target.Who, target.Room, target.Thread)[0].Token})
	if got := texts(service.UnsentReplies(target.Who, target.Room, target.Thread)); got != "failed two" {
		t.Errorf("after letting go of the first, %q", got)
	}
}

func TestAnAnswerCutShortByQuittingMayHaveArrived(t *testing.T) {
	path := filepath.Join(t.TempDir(), "unsent-replies.json")
	held := `[{"token":"t","who":"me@a.example","server":"https://a.example","room":"r1","text":"on my way","state":"sending"}]`
	if err := os.WriteFile(path, []byte(held), 0o600); err != nil {
		t.Fatal(err)
	}
	service := New()
	KeepUnsentIn(service, path)
	if _, err := service.UseServer("https://a.example"); err != nil {
		t.Fatal(err)
	}
	if got := texts(service.UnsentReplies("me@a.example", "r1", "")); got != "unsure on my way" {
		t.Errorf("found %q", got)
	}
}

func TestAFileThatCannotBeReadIsReplaced(t *testing.T) {
	path := filepath.Join(t.TempDir(), "unsent-replies.json")
	if err := os.WriteFile(path, []byte(`[{"token":`), 0o600); err != nil {
		t.Fatal(err)
	}
	stub := newBarazaStub(t)
	service := New()
	KeepUnsentIn(service, path)
	target := signedInAt(t, service, stub)
	stub.does(0, http.StatusForbidden)
	_ = service.Answer(t.Context(), target, "on my way")
	if raw, _ := os.ReadFile(path); !strings.Contains(string(raw), `"text":"on my way"`) {
		t.Errorf("the file holds %s", raw)
	}
	aside, _ := filepath.Glob(path + ".unreadable-*")
	if len(aside) != 1 {
		t.Fatalf("what could not be read is in %v", aside)
	}
	if raw, _ := os.ReadFile(aside[0]); string(raw) != `[{"token":` {
		t.Errorf("it became %s", raw)
	}
}

/*
Signing out says that nothing should be left. A session that ended by itself, or
a change of baraza, says nothing of the kind.
*/
func TestOnlySigningOutForgetsUnsentAnswers(t *testing.T) {
	for _, c := range []struct {
		name string
		then func(*Service, Target)
		want string
	}{
		{"a session that ended", func(s *Service, _ Target) { s.SignedOut() }, "failed on my way"},
		{"signing out", func(s *Service, _ Target) {
			_, _ = s.Send(t.Context(), Request{Method: http.MethodPost, Path: "/api/auth/signout"})
		}, ""},
		{"removing the baraza", func(s *Service, target Target) {
			if err := s.ForgetServer(target.Server); err != nil {
				t.Error(err)
			}
			_, _ = s.UseServer(target.Server)
		}, ""},
	} {
		t.Run(c.name, func(t *testing.T) {
			stub := newBarazaStub(t)
			service := New()
			target := signedInAt(t, service, stub)
			stub.does(0, http.StatusForbidden)
			_ = service.Answer(t.Context(), target, "on my way")
			c.then(service, target)
			if got := texts(service.UnsentReplies(target.Who, target.Room, target.Thread)); got != c.want {
				t.Errorf("held %q, want %q", got, c.want)
			}
		})
	}
}

func TestAnAnswerThatEndsAfterSigningOutIsNotPutBack(t *testing.T) {
	stub := newBarazaStub(t)
	service := New()
	target := signedInAt(t, service, stub)
	stub.does(0, http.StatusForbidden)
	stub.before(func() {
		stub.before(nil)
		_, _ = service.Send(t.Context(), Request{Method: http.MethodPost, Path: "/api/auth/signout"})
	})
	if err := service.Answer(t.Context(), target, "on my way"); !errors.Is(err, ErrSignedOut) {
		t.Errorf("it ended with %v", err)
	}
	if found := service.UnsentReplies(target.Who, target.Room, target.Thread); len(found) != 0 {
		t.Errorf("held %v", found)
	}
}

// Typed in a notification that outlived the session it was shown in.
func TestAnAnswerIsKeptUnlessItsWriterSignedOut(t *testing.T) {
	for _, c := range []struct {
		name      string
		then      func(*Service, Target)
		signedOut bool
		want      string
	}{
		{"a session that ended", func(s *Service, _ Target) { s.SignedOut() }, false, "failed on my way"},
		{"signing out", func(s *Service, _ Target) {
			_, _ = s.Send(t.Context(), Request{Method: http.MethodPost, Path: "/api/auth/signout"})
		}, true, ""},
		{"removing the baraza", func(s *Service, target Target) { _ = s.ForgetServer(target.Server) }, true, ""},
	} {
		t.Run(c.name, func(t *testing.T) {
			stub := newBarazaStub(t)
			service := New()
			target := signedInAt(t, service, stub)
			c.then(service, target)
			err := service.Answer(t.Context(), target, "on my way")
			if errors.Is(err, ErrSignedOut) != c.signedOut || !errors.Is(err, ErrNotSignedIn) {
				t.Errorf("it ended with %v", err)
			}
			// Nor offered to them later.
			signedInAt(t, service, stub)
			if got := texts(service.UnsentReplies(target.Who, target.Room, target.Thread)); got != c.want {
				t.Errorf("held %q, want %q", got, c.want)
			}
			if err := service.Answer(t.Context(), target, "back again"); err != nil {
				t.Errorf("signed in again, it ended with %v", err)
			}
		})
	}
}

// With their writer, and so does what they type in a notification from before.
func TestUnsentAnswersMoveWithAChangeOfUsername(t *testing.T) {
	stub := newBarazaStub(t)
	service := New()
	target := signedInAt(t, service, stub)
	stub.does(0, http.StatusForbidden)
	_ = service.Answer(t.Context(), target, "one")
	service.SignedInAs("new@first.test", target.Who)
	_ = service.Answer(t.Context(), target, "two")
	if got := texts(service.UnsentReplies("new@first.test", target.Room, target.Thread)); got != "failed one, failed two" {
		t.Errorf("under the new name are %q", got)
	}
	if left := service.UnsentReplies(target.Who, target.Room, target.Thread); len(left) != 0 {
		t.Errorf("under the old one are %v", left)
	}
}
