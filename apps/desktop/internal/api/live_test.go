package api

import (
	"context"
	"errors"
	"net"
	"net/http"
	"net/http/httptest"
	"slices"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/coder/websocket"
)

// Sending before anything is open is refused rather than panicking on a nil
// connection — the webview's machinery sends on its own schedule.
func TestSendingWithoutAConnectionIsRefused(t *testing.T) {
	bridge := NewLiveBridge(New(), func(string, ...any) bool { return true }, nil)

	if err := bridge.Send([]byte(`{"action":"ping"}`)); err == nil {
		t.Fatal("sending with no connection was accepted")
	}
}

// Closing twice, or closing one that never opened, is safe: the webview calls
// it on teardown without tracking whether a connection was ever made.
func TestClosingIsSafeWhenNothingIsOpen(t *testing.T) {
	bridge := NewLiveBridge(New(), func(string, ...any) bool { return true }, nil)
	bridge.Close()
	bridge.Close()
}

/*
Reconnecting does not tell the webview the new connection closed.

The webview reconnects by calling Connect again, which ends the old socket.
That socket's reader then fails — after the new one has opened — and saying
"closed" for it had the webview reconnect again, in a loop that never kept a
connection long enough to deliver anything.
*/
func TestReconnectingReportsNoCloseForTheReplacedConnection(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		conn, err := websocket.Accept(w, r, nil)
		if err != nil {
			return
		}
		// Held open until the client goes.
		_, _, _ = conn.Read(context.Background())
	}))
	t.Cleanup(server.Close)

	service := New()
	if _, err := service.UseServer(server.URL); err != nil {
		t.Fatalf("using the server: %v", err)
	}
	var mu sync.Mutex
	var events []string
	bridge := NewLiveBridge(service, func(name string, _ ...any) bool {
		mu.Lock()
		defer mu.Unlock()
		events = append(events, name)
		return true
	}, nil)
	t.Cleanup(bridge.Close)

	for range 2 {
		if err := bridge.Connect(); err != nil {
			t.Fatalf("connecting: %v", err)
		}
	}
	time.Sleep(300 * time.Millisecond)

	mu.Lock()
	defer mu.Unlock()
	for _, name := range events {
		if name == LiveCloseEvent {
			t.Fatalf("the webview was told a connection closed while one is open: %v", events)
		}
	}
}

// lively is a baraza that says how many live connections it has, and whose
// each was. One that is held up does not answer until it is let.
type lively struct {
	*httptest.Server
	mu     sync.Mutex
	open   map[*websocket.Conn]string
	heldUp chan struct{}
	asked  chan struct{}
}

func newLively(t *testing.T) *lively {
	t.Helper()
	l := &lively{open: map[*websocket.Conn]string{}, asked: make(chan struct{}, 10)}
	l.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/live" {
			http.SetCookie(w, &http.Cookie{Name: sessionCookie, Value: "one", Path: "/", MaxAge: 3600})
			return
		}
		l.asked <- struct{}{}
		l.mu.Lock()
		heldUp := l.heldUp
		l.mu.Unlock()
		if heldUp != nil {
			<-heldUp
		}
		session := ""
		if cookie, _ := r.Cookie(sessionCookie); cookie != nil {
			session = cookie.Value
		}
		conn, err := websocket.Accept(w, r, nil)
		if err != nil {
			return
		}
		l.mu.Lock()
		l.open[conn] = session
		l.mu.Unlock()
		_, _, _ = conn.Read(context.Background())
		l.mu.Lock()
		delete(l.open, conn)
		l.mu.Unlock()
	}))
	t.Cleanup(l.Close)
	return l
}

func (l *lively) connections() int {
	l.mu.Lock()
	defer l.mu.Unlock()
	return len(l.open)
}

// settles waits until there are so many connections, and stay so.
func (l *lively) settles(t *testing.T, want int) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for l.connections() != want && time.Now().Before(deadline) {
		time.Sleep(5 * time.Millisecond)
	}
	time.Sleep(50 * time.Millisecond)
	if got := l.connections(); got != want {
		t.Fatalf("there are %d connections, want %d", got, want)
	}
}

func bridgeTo(t *testing.T, l *lively) (*Service, *LiveBridge, func() []string) {
	t.Helper()
	s := New()
	mustUse(t, s, l.URL)
	mustSend(t, s, "/api/auth/signin")
	s.SignedInAs("asha@one.test", "")
	var mu sync.Mutex
	var events []string
	bridge := NewLiveBridge(s, func(name string, _ ...any) bool {
		mu.Lock()
		defer mu.Unlock()
		events = append(events, name)
		return true
	}, nil)
	t.Cleanup(bridge.Close)
	return s, bridge, func() []string {
		mu.Lock()
		defer mu.Unlock()
		return events
	}
}

func TestConnectingTwiceAtOnceLeavesOne(t *testing.T) {
	server := newLively(t)
	_, bridge, _ := bridgeTo(t, server)
	var both sync.WaitGroup
	for range 4 {
		both.Go(func() { _ = bridge.Connect() })
	}
	both.Wait()
	server.settles(t, 1)
	bridge.Close()
	server.settles(t, 0)
}

// Whoever is listening is told, since nobody there asked for it to end.
func TestTheConnectionEndsWithTheSessionItWasOpenedWith(t *testing.T) {
	for name, ends := range map[string]func(*testing.T, *Service, *lively){
		"signing out":    func(t *testing.T, s *Service, _ *lively) { mustSend(t, s, "/api/auth/signout") },
		"another baraza": func(t *testing.T, s *Service, _ *lively) { mustUse(t, s, newLively(t).URL) },
		"removing it": func(t *testing.T, s *Service, l *lively) {
			if err := s.ForgetServer(l.URL); err != nil {
				t.Fatal(err)
			}
		},
		"a session that is over": func(_ *testing.T, s *Service, l *lively) { s.sessionOver(l.URL, "one") },
	} {
		t.Run(name, func(t *testing.T) {
			server := newLively(t)
			s, bridge, events := bridgeTo(t, server)
			if err := bridge.Connect(); err != nil {
				t.Fatal(err)
			}
			server.settles(t, 1)
			ends(t, s, server)
			server.settles(t, 0)
			if got := events(); !slices.Equal(got, []string{LiveOpenEvent, LiveCloseEvent}) {
				t.Errorf("the window was told %v", got)
			}
		})
		// One that is only being opened would be there after it.
		t.Run(name+", while connecting", func(t *testing.T) {
			server := newLively(t)
			s, bridge, events := bridgeTo(t, server)
			let := make(chan struct{})
			server.mu.Lock()
			server.heldUp = let
			server.mu.Unlock()
			connected := make(chan error, 1)
			go func() { connected <- bridge.Connect() }()
			<-server.asked
			ends(t, s, server)
			close(let)
			if err := <-connected; err == nil {
				t.Error("it connected all the same")
			}
			server.settles(t, 0)
			if got := events(); len(got) != 0 {
				t.Errorf("the window was told %v", got)
			}
		})
	}
}

func TestTheConnectionStaysWhereNothingChanges(t *testing.T) {
	server := newLively(t)
	s, bridge, _ := bridgeTo(t, server)
	if err := bridge.Connect(); err != nil {
		t.Fatal(err)
	}
	mustUse(t, s, server.URL)
	s.mu.Lock()
	s.order = append(s.order, "https://two.example")
	s.mu.Unlock()
	if err := s.ForgetServer("https://two.example"); err != nil {
		t.Fatal(err)
	}
	server.settles(t, 1)
}

/*
A server that stopped answering without a word, as after sleep or on another
network, is noticed: the window hears that the connection closed, and connects
again. Nobody reads what comes in there, so no ping is answered.
*/
func TestAConnectionThatDiedWithoutAWordIsClosed(t *testing.T) {
	gone := make(chan struct{})
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if conn, err := websocket.Accept(w, r, nil); err == nil {
			<-gone
			_ = conn.CloseNow()
		}
	}))
	t.Cleanup(server.Close)
	t.Cleanup(func() { close(gone) })
	service := New()
	mustUse(t, service, server.URL)
	closed := make(chan struct{}, 2)
	bridge := NewLiveBridge(service, func(name string, _ ...any) bool {
		if name == LiveCloseEvent {
			closed <- struct{}{}
		}
		return true
	}, nil)
	bridge.pingEvery, bridge.pingWithin = 20*time.Millisecond, 50*time.Millisecond
	if err := bridge.Connect(); err != nil {
		t.Fatal(err)
	}
	select {
	case <-closed:
	case <-time.After(5 * time.Second):
		t.Fatal("nobody was told")
	}
	if err := bridge.Send([]byte(`{}`)); !errors.Is(err, ErrNotConnected) {
		t.Errorf("it can still be sent to: %v", err)
	}
}

// One that answers stays, and once it is closed nobody goes on asking. It was
// known to be there as it was asked, however long the answer took.
func TestAConnectionThatAnswersStays(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		here, there := net.Pipe()
		var pings atomic.Int32
		handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			conn, err := websocket.Accept(w, r, &websocket.AcceptOptions{
				OnPingReceived: func(context.Context, []byte) bool {
					pings.Add(1)
					time.Sleep(3 * time.Second)
					return true
				},
			})
			if err == nil {
				_, _, _ = conn.Read(context.Background())
			}
		})
		server := &http.Server{Handler: handler, ReadHeaderTimeout: time.Second}
		listener := &onlyOne{conn: make(chan net.Conn, 1), closed: make(chan struct{})}
		listener.conn <- there
		go func() { _ = server.Serve(listener) }()
		client := &http.Client{Transport: &http.Transport{
			DialContext: func(context.Context, string, string) (net.Conn, error) { return here, nil },
		}}
		conn, _, err := websocket.Dial(t.Context(), "ws://one.test/api/live", &websocket.DialOptions{HTTPClient: client})
		if err != nil {
			t.Fatal(err)
		}
		var events []string
		bridge := NewLiveBridge(New(), func(name string, _ ...any) bool { events = append(events, name); return true }, nil)
		ctx, cancel := context.WithCancel(context.Background())
		bridge.conn, bridge.cancel = conn, cancel
		go bridge.pump(ctx, conn, "")
		start := time.Now()
		var asked []time.Duration
		go bridge.keepAsking(ctx, conn, func(sent time.Time) { asked = append(asked, sent.Sub(start)) })

		time.Sleep(5*time.Minute + 5*time.Second)
		synctest.Wait()
		if got := pings.Load(); got != 10 || len(events) != 0 {
			t.Errorf("it was asked %d times in five minutes, and the window told %v", got, events)
		}
		for i, at := range asked {
			if want := time.Duration(i+1) * 30 * time.Second; at != want {
				t.Errorf("it was there after %v, want %v, when it was asked", at, want)
			}
		}
		bridge.Close()
		_ = server.Close()
		// What is still running when this returns fails the check.
	})
}

// onlyOne is a listener that has one connection to give.
type onlyOne struct {
	conn   chan net.Conn
	closed chan struct{}
	once   sync.Once
}

func (l *onlyOne) Accept() (net.Conn, error) {
	select {
	case conn := <-l.conn:
		return conn, nil
	case <-l.closed:
		return nil, net.ErrClosed
	}
}
func (l *onlyOne) Close() error   { l.once.Do(func() { close(l.closed) }); return nil }
func (l *onlyOne) Addr() net.Addr { return &net.TCPAddr{} }
