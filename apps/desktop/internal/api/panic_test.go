package api

import (
	"context"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
	"time"

	"github.com/coder/websocket"
)

// failingOnce is a notifier that panics at the first banner it is asked for.
type failingOnce struct {
	spyNotifier
	once sync.Once
}

func (f *failingOnce) Show(title, body string, kind Kind, target Target, how How) error {
	f.once.Do(func() { panic("no banner can be made of it") })
	return f.spyNotifier.Show(title, body, kind, target, how)
}

/*
A message no banner can be made of is one banner less: the window has it all the
same, and the next message has its banner.
*/
func TestABannerThatPanicsLeavesTheConnection(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		conn, err := websocket.Accept(w, r, nil)
		if err != nil {
			return
		}
		for range 2 {
			_ = conn.Write(r.Context(), websocket.MessageText, messageFrame("juma@elsewhere.example", "Karibu", nil))
		}
		_, _, _ = conn.Read(context.Background())
	}))
	t.Cleanup(server.Close)
	service := New()
	if _, err := service.UseServer(server.URL); err != nil {
		t.Fatal(err)
	}
	service.UseChoices("", Choices{Default: Choice{Level: "all"}})
	var mu sync.Mutex
	events := map[string]int{}
	notifier := &failingOnce{}
	bridge := NewLiveBridge(service, func(name string, _ ...any) bool {
		mu.Lock()
		defer mu.Unlock()
		events[name]++
		return true
	}, notifier)
	t.Cleanup(bridge.Close)
	if err := bridge.Connect(); err != nil {
		t.Fatal(err)
	}

	for deadline := time.Now().Add(5 * time.Second); notifier.count() == 0; time.Sleep(10 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatal("the second message had no banner")
		}
	}
	mu.Lock()
	defer mu.Unlock()
	if events[LiveFrameEvent] != 2 || events[LiveCloseEvent] != 0 {
		t.Errorf("the window was told %v; want both messages and no closing", events)
	}
}

// The keychain is used one after another, and one that panics gives up its turn.
func TestAKeychainThatPanicsIsStillUsedAfter(t *testing.T) {
	service := New()
	used := make(chan struct{})
	service.inKeychain(func(keeper) { panic("a keychain that cannot be read") })
	service.inKeychain(func(keeper) { close(used) })
	select {
	case <-used:
	case <-time.After(5 * time.Second):
		t.Fatal("the keychain is still held")
	}
}

type panics struct{}

func (panics) RoundTrip(*http.Request) (*http.Response, error) {
	panic("an answer that cannot be read")
}

// What was typed is there to send again now, not after the next start.
func TestAnAnswerCutShortByAPanicIsKept(t *testing.T) {
	stub := newBarazaStub(t)
	service := New()
	target := signedInAt(t, service, stub)
	service.mu.Lock()
	for _, client := range service.clients {
		client.Transport = panics{}
	}
	service.mu.Unlock()
	func() {
		defer func() { _ = recover() }()
		_ = service.Answer(context.Background(), target, "on my way")
	}()
	kept := service.UnsentReplies(target.Who, target.Room, target.Thread)
	if len(kept) != 1 || kept[0].Text != "on my way" || kept[0].State != answerUnsure {
		t.Errorf("kept: %+v", kept)
	}
}

// Whoever waits for the keychain is told there is nothing in it.
func TestAKeychainThatPanicsOnOpeningKeepsNobodyWaiting(t *testing.T) {
	service := New()
	if _, err := service.UseServer("https://baraza.example"); err != nil {
		t.Fatal(err)
	}
	keepSessionsIn(service, func() (keeper, error) { panic("a keychain that cannot be opened") })
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if here := service.SessionHere(ctx, true); here.Held || ctx.Err() != nil {
		t.Errorf("%+v, %v", here, ctx.Err())
	}
}
