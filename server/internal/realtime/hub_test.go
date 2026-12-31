package realtime

import (
	"context"
	"io"
	"log/slog"
	"sync"
	"testing"
	"time"
	"uuid"
)

// stubMembership lets a test change who is in a room between deliveries.
type stubMembership struct {
	mu      sync.RWMutex
	members map[uuid.UUID][]uuid.UUID
}

func newStubMembership() *stubMembership {
	return &stubMembership{members: make(map[uuid.UUID][]uuid.UUID)}
}

func (s *stubMembership) MemberIDs(_ context.Context, roomID uuid.UUID) ([]uuid.UUID, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.members[roomID], nil
}

func (s *stubMembership) set(roomID uuid.UUID, members ...uuid.UUID) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.members[roomID] = members
}

func discardLogger() *slog.Logger {
	return slog.New(slog.NewTextHandler(io.Discard, nil))
}

// receive waits briefly for a frame, reporting whether one arrived.
func receive(conn *Connection) (Frame, bool) {
	select {
	case frame := <-conn.Frames():
		return frame, true
	case <-time.After(250 * time.Millisecond):
		return Frame{}, false
	}
}

func TestSubscribedMemberReceivesEvents(t *testing.T) {
	membership := newStubMembership()
	hub := NewHub(membership, discardLogger())

	user := uuid.New()
	room := uuid.New()
	membership.set(room, user)

	conn := NewConnection(user)
	conn.Subscribe(room)
	hub.Add(conn)

	hub.Publish(context.Background(), room, Frame{Type: FrameEvent, RoomID: room.String(), Sequence: 1}, nil)

	frame, ok := receive(conn)
	if !ok {
		t.Fatal("a subscribed member received nothing")
	}
	if frame.Sequence != 1 {
		t.Errorf("sequence = %d, want 1", frame.Sequence)
	}
}

// A member who has not subscribed to a room must not receive its events, so
// opening one channel does not stream every room they belong to.
func TestUnsubscribedMemberReceivesNothing(t *testing.T) {
	membership := newStubMembership()
	hub := NewHub(membership, discardLogger())

	user := uuid.New()
	room := uuid.New()
	membership.set(room, user)

	conn := NewConnection(user)
	hub.Add(conn)

	hub.Publish(context.Background(), room, Frame{Type: FrameEvent, RoomID: room.String()}, nil)

	if _, ok := receive(conn); ok {
		t.Error("an unsubscribed connection received a room's events")
	}
}

// Subscribing to a room does not grant access to it: the hub checks
// membership at delivery, so a client cannot read a room by subscribing.
func TestNonMemberReceivesNothingEvenWhenSubscribed(t *testing.T) {
	membership := newStubMembership()
	hub := NewHub(membership, discardLogger())

	member := uuid.New()
	outsider := uuid.New()
	room := uuid.New()
	membership.set(room, member)

	conn := NewConnection(outsider)
	conn.Subscribe(room)
	hub.Add(conn)

	hub.Publish(context.Background(), room, Frame{Type: FrameEvent, RoomID: room.String()}, nil)

	if _, ok := receive(conn); ok {
		t.Error("a non-member received a room's events by subscribing to it")
	}
}

// The specification's requirement: removal takes effect on a live connection,
// without the client having to reconnect.
func TestRemovedMemberStopsReceivingWithoutReconnecting(t *testing.T) {
	membership := newStubMembership()
	hub := NewHub(membership, discardLogger())

	staying := uuid.New()
	leaving := uuid.New()
	room := uuid.New()
	membership.set(room, staying, leaving)

	stayingConn := NewConnection(staying)
	stayingConn.Subscribe(room)
	hub.Add(stayingConn)

	leavingConn := NewConnection(leaving)
	leavingConn.Subscribe(room)
	hub.Add(leavingConn)

	ctx := context.Background()
	hub.Publish(ctx, room, Frame{Type: FrameEvent, RoomID: room.String(), Sequence: 1}, nil)

	if _, ok := receive(stayingConn); !ok {
		t.Fatal("the staying member received nothing before the removal")
	}
	if _, ok := receive(leavingConn); !ok {
		t.Fatal("the leaving member received nothing before the removal")
	}

	// Removed from the room. The connection stays open.
	membership.set(room, staying)

	hub.Publish(ctx, room, Frame{Type: FrameEvent, RoomID: room.String(), Sequence: 2}, nil)

	if _, ok := receive(stayingConn); !ok {
		t.Error("the remaining member stopped receiving events")
	}
	if _, ok := receive(leavingConn); ok {
		t.Error("a removed member still receives events on an open connection")
	}
}

// A person's several devices all receive an event.
func TestEveryDeviceOfAMemberReceives(t *testing.T) {
	membership := newStubMembership()
	hub := NewHub(membership, discardLogger())

	user := uuid.New()
	room := uuid.New()
	membership.set(room, user)

	first := NewConnection(user)
	first.Subscribe(room)
	hub.Add(first)

	second := NewConnection(user)
	second.Subscribe(room)
	hub.Add(second)

	hub.Publish(context.Background(), room, Frame{Type: FrameEvent, RoomID: room.String()}, nil)

	if _, ok := receive(first); !ok {
		t.Error("the first device received nothing")
	}
	if _, ok := receive(second); !ok {
		t.Error("the second device received nothing")
	}
}

// Subscriptions change without tearing down the connection.
func TestSubscriptionsChangeInPlace(t *testing.T) {
	membership := newStubMembership()
	hub := NewHub(membership, discardLogger())

	user := uuid.New()
	first := uuid.New()
	second := uuid.New()
	membership.set(first, user)
	membership.set(second, user)

	conn := NewConnection(user)
	conn.Subscribe(first)
	hub.Add(conn)

	ctx := context.Background()

	// Adding a room mid-connection starts delivery for it.
	conn.Subscribe(second)
	hub.Publish(ctx, second, Frame{Type: FrameEvent, RoomID: second.String()}, nil)
	if _, ok := receive(conn); !ok {
		t.Error("a newly subscribed room delivered nothing")
	}

	// Removing one stops delivery for it, and leaves the other alone.
	conn.Unsubscribe(first)
	hub.Publish(ctx, first, Frame{Type: FrameEvent, RoomID: first.String()}, nil)
	if _, ok := receive(conn); ok {
		t.Error("an unsubscribed room still delivers")
	}

	hub.Publish(ctx, second, Frame{Type: FrameEvent, RoomID: second.String()}, nil)
	if _, ok := receive(conn); !ok {
		t.Error("unsubscribing from one room stopped delivery for another")
	}
}

// A client that cannot keep up is dropped rather than being allowed to stall
// delivery for everyone else in the room.
func TestSlowClientIsDropped(t *testing.T) {
	membership := newStubMembership()
	hub := NewHub(membership, discardLogger())

	slow := uuid.New()
	room := uuid.New()
	membership.set(room, slow)

	conn := NewConnection(slow)
	conn.Subscribe(room)
	hub.Add(conn)

	ctx := context.Background()
	// Publish far more than the buffer holds, without reading any of it.
	for i := range sendBuffer * 2 {
		hub.Publish(ctx, room, Frame{Type: FrameEvent, RoomID: room.String(), Sequence: int64(i)}, nil)
	}

	if hub.Count() != 0 {
		t.Error("a client that never reads was not dropped")
	}
}

// Removing a connection closes it, so its writer goroutine ends.
func TestRemoveClosesTheConnection(t *testing.T) {
	hub := NewHub(newStubMembership(), discardLogger())

	conn := NewConnection(uuid.New())
	hub.Add(conn)
	hub.Remove(conn)

	select {
	case <-conn.Closed():
	case <-time.After(time.Second):
		t.Error("removing a connection did not close it")
	}

	if hub.Count() != 0 {
		t.Errorf("hub still holds %d connections", hub.Count())
	}
}

// Closing twice must be safe: a connection can end from either side.
func TestClosingTwiceIsSafe(t *testing.T) {
	conn := NewConnection(uuid.New())
	conn.Close()
	conn.Close()
}

// The hub is shared across every request, so concurrent use must be safe.
func TestConcurrentUseIsSafe(t *testing.T) {
	membership := newStubMembership()
	hub := NewHub(membership, discardLogger())
	ctx := context.Background()

	room := uuid.New()
	var users []uuid.UUID
	for range 10 {
		user := uuid.New()
		users = append(users, user)
	}
	membership.set(room, users...)

	var wait sync.WaitGroup

	for _, user := range users {
		wait.Add(1)
		go func() {
			defer wait.Done()
			conn := NewConnection(user)
			conn.Subscribe(room)
			hub.Add(conn)
			// Drain, so the connection is not dropped for being slow.
			go func() {
				for {
					select {
					case <-conn.Frames():
					case <-conn.Closed():
						return
					}
				}
			}()
		}()
	}

	wait.Add(1)
	go func() {
		defer wait.Done()
		for i := range 50 {
			hub.Publish(ctx, room, Frame{Type: FrameEvent, Sequence: int64(i)}, nil)
		}
	}()

	wait.Wait()
	hub.CloseAll()

	if hub.Count() != 0 {
		t.Errorf("hub holds %d connections after CloseAll", hub.Count())
	}
}

func TestCloseAllEndsEveryConnection(t *testing.T) {
	hub := NewHub(newStubMembership(), discardLogger())

	var conns []*Connection
	for range 5 {
		conn := NewConnection(uuid.New())
		hub.Add(conn)
		conns = append(conns, conn)
	}

	hub.CloseAll()

	for i, conn := range conns {
		select {
		case <-conn.Closed():
		case <-time.After(time.Second):
			t.Errorf("connection %d was not closed", i)
		}
	}
}

// Somebody left out of one delivery is a member all the same: the next event
// reaches them, and nobody else loses this one.
func TestPublishSkipsOnlyThePeopleLeftOut(t *testing.T) {
	membership := newStubMembership()
	hub := NewHub(membership, discardLogger())

	reader, leftOut := uuid.New(), uuid.New()
	room := uuid.New()
	membership.set(room, reader, leftOut)

	connect := func(userID uuid.UUID) *Connection {
		conn := NewConnection(userID)
		conn.Subscribe(room)
		hub.Add(conn)
		return conn
	}
	readerConn := connect(reader)
	phone, laptop := connect(leftOut), connect(leftOut)

	hub.Publish(context.Background(), room, Frame{Type: FrameEvent, Sequence: 1},
		func(conn *Connection) bool { return conn.UserID == leftOut })
	hub.Publish(context.Background(), room, Frame{Type: FrameEvent, Sequence: 2}, nil)

	if frame, ok := receive(readerConn); !ok || frame.Sequence != 1 {
		t.Errorf("the reader received %v first, want the first event", frame.Sequence)
	}
	for _, conn := range []*Connection{phone, laptop} {
		if frame, ok := receive(conn); !ok || frame.Sequence != 2 {
			t.Errorf("the person left out received %v first, want only the second event", frame.Sequence)
		}
	}
}

// elsewhere stands in for the broker between two nodes: it hands a frame to the
// other one, and answers as soon as as many as were expected have acknowledged
// it, or when it has waited long enough.
type elsewhere struct {
	Alone
	node *Hub
}

func (e elsewhere) Whisper(_ context.Context, userID uuid.UUID, frame Frame, expect int, wait time.Duration) (int, error) {
	reached := e.node.SendToUser(userID, frame)
	if reached < expect {
		time.Sleep(wait)
	}
	return reached, nil
}

// A connection that may not have a frame has still been found, here or on
// another node: nobody waits for it to be reached somewhere else.
func TestNobodyWaitsForAConnectionThatMayNotHaveAFrame(t *testing.T) {
	here, there := NewHub(newStubMembership(), discardLogger()), NewHub(newStubMembership(), discardLogger())
	person := uuid.New()
	connect := func(hub *Hub, permits func(Frame) bool) *Connection {
		conn := NewConnection(person)
		conn.Permits = permits
		hub.Add(conn)
		return conn
	}
	nothing := func(Frame) bool { return false }
	withheld := []*Connection{connect(here, nothing), connect(there, nothing)}
	device := connect(there, nil)
	const connections = 3

	frame := Frame{Type: FrameCallSignal}
	found := here.SendToUser(person, frame)
	if found != 1 {
		t.Errorf("%d connections found here, want 1", found)
	}
	const wait = 2 * time.Second
	began := time.Now()
	found, _ = elsewhere{node: there}.Whisper(t.Context(), person, frame, connections-found, wait)
	if found != 2 || time.Since(began) >= wait {
		t.Errorf("%d connections found elsewhere after %s, want 2 at once", found, time.Since(began))
	}
	if _, ok := receive(device); !ok {
		t.Error("the device that may have it did not receive it")
	}
	for _, conn := range withheld {
		if _, ok := receive(conn); ok {
			t.Error("a connection received what it may not have")
		}
	}
}

// A notice is for the connections that asked for notices. The others are not
// sent it, nor counted as found, and are sent everything else as before.
func TestOnlyAConnectionThatAskedIsSentANotice(t *testing.T) {
	hub := NewHub(newStubMembership(), discardLogger())
	page := NewConnection(uuid.New())
	desktop := NewConnection(page.UserID)
	desktop.Notices = true
	hub.Add(page)

	for _, kind := range []string{FrameNotice, FrameNoticeChanged} {
		if found := hub.SendToUser(page.UserID, Frame{Type: kind}); found != 0 {
			t.Errorf("%s: found %d connections among those that did not ask", kind, found)
		}
	}
	hub.Add(desktop)
	for kind, want := range map[string]int{FrameNotice: 1, FrameNoticeChanged: 1, FramePrivate: 2} {
		if found := hub.SendToUser(page.UserID, Frame{Type: kind}); found != want {
			t.Errorf("%s: found %d connections, want %d", kind, found, want)
		}
		if _, sent := receive(page); sent != (want == 2) {
			t.Errorf("%s: sent to the page %v", kind, sent)
		}
		if _, sent := receive(desktop); !sent {
			t.Errorf("%s: not sent to the desktop", kind)
		}
	}
	if held := hub.Connections(page.UserID); held != 2 {
		t.Errorf("the person holds %d connections here, want 2", held)
	}
}

// What is on screen counts only for a conversation the connection receives,
// whichever of the two it said first.
func TestViewingCountsOnlyWhereSubscribed(t *testing.T) {
	hub := NewHub(newStubMembership(), discardLogger())
	conn, room := NewConnection(uuid.New()), uuid.New()
	hub.Add(conn)

	conn.Viewing(&room)
	if hub.IsWatching(conn.UserID, room) {
		t.Error("watching a conversation it is not subscribed to")
	}
	conn.Subscribe(room)
	if !hub.IsWatching(conn.UserID, room) {
		t.Error("not watching the conversation it is subscribed to and has on screen")
	}
	conn.Unsubscribe(room)
	if hub.IsWatching(conn.UserID, room) {
		t.Error("still watching a conversation it no longer receives")
	}
}
