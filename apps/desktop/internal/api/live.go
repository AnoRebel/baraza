package api

import (
	"context"
	"encoding/json"
	"errors"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
	"uuid"

	"github.com/coder/websocket"

	"github.com/AnoRebel/baraza/apps/desktop/internal/guard"
)

/*
The live connection, opened from here rather than from the webview.

The web client opens a WebSocket the browser authenticates with its session
cookie. The desktop client's session is in this package's cookie jar, out of the
webview's reach on purpose, so the webview cannot open one that the server would
accept. This does it instead: it dials with the same per-server client every
request uses, so the handshake carries the session, and forwards each frame to
the webview as an event. Messages the webview sends — subscribe, viewing — come
back the other way.

The shared connection machinery above this — reconnection, backoff, replaying
subscriptions — stays in the webview. This is only the socket it was missing.
*/

// LiveBridge opens the live socket for the webview and pumps frames across.
//
// The emitter is how a frame reaches the webview; kept as an interface so the
// pump can be tested without a running application. In the application it is
// the Wails event processor.
// Notifier is the part of the system notifier this bridge uses.
//
// An interface rather than the concrete type so the pump can be tested without
// a desktop session behind it: showing a banner needs a notification daemon,
// and a test that required one would not run anywhere useful.
type Notifier interface {
	Show(title, body string, kind Kind, target Target, how How) error
	// Withdraw takes down the banner about a target, if one is showing.
	Withdraw(target Target) error
	// Removed and Edited are that a message there may be a banner about has
	// gone, or says something else.
	Removed(server, room, message string)
	Edited(server, room, message, body string)
}

// How is what else is known of a message, which decides when it is shown and
// what its title says. See notify.How.
type How struct {
	Mention, Direct, Beside bool

	Missed         int
	Several, Where string
}

// Kind is what a banner is about, which decides the buttons it has.
type Kind string

const (
	KindMessage Kind = "message"
	KindCall    Kind = "call"
	KindPlain   Kind = "plain"
)

// Target is where a notification takes somebody when it is pressed, and what
// acting on it without opening anything needs. See notify.Target.
type Target struct {
	Server          string `json:"server"`
	Room            string `json:"room"`
	Message         string `json:"message,omitempty"`
	Thread          string `json:"thread,omitempty"`
	Call            string `json:"call,omitempty"`
	Who             string `json:"who,omitempty"`
	HostedElsewhere bool   `json:"hostedElsewhere,omitempty"`
}

type LiveBridge struct {
	service  *Service
	emit     func(name string, data ...any) bool
	notifier Notifier

	// How often the server is asked whether it is there, and for how long an
	// answer is waited for.
	pingEvery, pingWithin time.Duration

	// Held while one is opened, so that there are never two.
	opening sync.Mutex

	mu sync.Mutex
	// The connection, once it is open, and what ends it, from before then.
	conn   *websocket.Conn
	cancel context.CancelFunc
	// What it has said of messages, or nil where it does not send notices, and
	// banners are raised from the messages themselves. See notices.go.
	heard *heard
	// What outlives it, if the next is for the same person. See memory.
	kept *memory

	/*
		The banner each ringing call raised, by the call's identifier, so the
		frame saying it stopped ringing — which names only the call — can
		take the right one down.
	*/
	ringsMu sync.Mutex
	rings   map[string]Target
}

// The events a frame, an opening and a closing arrive under in the webview.
// Named here and matched in the desktop's live plugin; a mismatch is a live
// connection that opens and is never heard from, so they are worth pinning.
const (
	LiveFrameEvent = "baraza:live:frame"
	LiveOpenEvent  = "baraza:live:open"
	LiveCloseEvent = "baraza:live:close"
)

/*
NewLiveBridge builds the bridge over a service, an emitter and a notifier.

The notifier may be nil, which is how a build without one behaves rather than a
special case to test for: no banners, everything else unchanged.
*/
func NewLiveBridge(service *Service, emit func(name string, data ...any) bool, notifier Notifier) *LiveBridge {
	b := &LiveBridge{
		service: service, emit: emit, notifier: notifier,
		pingEvery: 30 * time.Second, pingWithin: 10 * time.Second,
	}
	service.hangUp = b.hangUp
	return b
}

// ErrNotConnected is what sending before the socket is open reports.
var ErrNotConnected = errors.New("the live connection is not open")

/*
Connect opens the socket to the current server and starts pumping frames.

Idempotent in the sense that opening a second time closes the first: the webview
reconnects by calling this again, and two sockets to one server would deliver
every frame twice.

Closing it, or leaving the server or the session it is for, ends one that is
only being opened as well.
*/
func (b *LiveBridge) Connect() error {
	b.opening.Lock()
	defer b.opening.Unlock()

	// Any previous connection goes first, so a reconnection does not leave two.
	b.Close()
	// The webview says again what is in front, if something still is.
	s := b.service
	LookAway(s)

	/*
		The connection's own context, not the call's.

		A bound method is handed a context that Wails cancels when the call
		returns, and this call returns as soon as the socket is open. Dialling
		with it left a connection that the library tore down an instant later —
		the handshake succeeded, the first read failed with "context canceled",
		and the webview reconnected in a loop that never delivered a frame.

		This one lives as long as the connection, and Close is what ends it.
	*/
	pumpCtx, cancel := context.WithCancel(context.Background())
	b.mu.Lock()
	b.cancel = cancel
	b.mu.Unlock()

	// Read only now, when whoever changes it ends this.
	s.mu.RLock()
	base, client := s.current, s.clients[s.current]
	s.mu.RUnlock()
	if base == "" || client == nil {
		cancel()
		return ErrNoServer
	}
	asked := false
	url := strings.Replace(base, "http", "ws", 1) + "/api/live" + noticesQuery
	who := s.signedInTo(base)
	b.mu.Lock()
	if !b.kept.of(s, base, who) {
		b.kept = nil
	} else if asked = b.kept.alive != 0; asked {
		url += sinceQuery + strconv.FormatInt(b.kept.alive-missedMargin.Milliseconds(), 10)
	}
	b.mu.Unlock()

	// Bounded only for the handshake: dialling should not hang forever, but
	// what follows must outlive it.
	dialCtx, endDial := context.WithTimeout(pumpCtx, 30*time.Second)
	defer endDial()

	home := *client
	home.CheckRedirect = mayFollowHome
	conn, answer, err := websocket.Dial(dialCtx, url, &websocket.DialOptions{HTTPClient: &home})
	if err != nil {
		cancel()
		return err
	}
	// The server sends frames far larger than the default read limit once a
	// timeline replay carries attachments; lift it to the same ceiling media
	// uses rather than have a large frame close the connection.
	conn.SetReadLimit(mediaLimit)

	// How long it is since then is counted, not read from this computer's clock.
	opened := time.Now()
	there, _ := strconv.ParseInt(answer.Header.Get(timeHeader), 10, 64)

	b.mu.Lock()
	ended := pumpCtx.Err()
	if ended == nil {
		b.conn = conn
		if b.kept == nil {
			b.kept = &memory{server: base, heard: &heard{messages: map[string]*latest{}}}
		}
		b.kept.who = who
		// One that asked for what was missed may be lost before that has come, and
		// then the next has to ask for it again. A baraza that does not say what
		// time it is was not asked, for all it knows.
		if !asked || there == 0 {
			b.kept.alive = there
		}
		// Of this connection alone. The next may be to an older server.
		if answer.Header.Get(noticesHeader) == "1" {
			b.heard = b.kept.heard
		}
		s.connected()
	}
	b.mu.Unlock()
	if ended != nil {
		_ = conn.CloseNow()
		return ended
	}

	b.emit(LiveOpenEvent)
	go b.pump(pumpCtx, conn, base)
	go b.keepAsking(pumpCtx, conn, func(sent time.Time) {
		if there != 0 {
			b.isAlive(conn, there+sent.Sub(opened).Milliseconds())
		}
	})
	return nil
}

/*
keepAsking asks the server now and then whether it is still there, and closes
the connection when nothing answers. One that died without a word, as after
sleep or on another network, looks open for minutes otherwise. The pump then
says that it is gone, as for any other loss, and the webview connects again.
Each answer is reported with when it was asked for.
*/
func (b *LiveBridge) keepAsking(ctx context.Context, conn *websocket.Conn, answered func(sent time.Time)) {
	next := time.NewTicker(b.pingEvery)
	defer next.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-next.C:
		}
		sent := time.Now()
		asked, done := context.WithTimeout(ctx, b.pingWithin)
		err := conn.Ping(asked)
		done()
		if err != nil {
			// Not one that is being closed already, and properly.
			if ctx.Err() == nil {
				_ = conn.CloseNow()
			}
			return
		}
		answered(sent)
	}
}

/*
isAlive notes when a connection was last known to be alive, by the baraza's clock.
That is when it was asked, and not when the answer was dealt with: the computer
may have slept in between. If it slept before, and its clock for this stood still,
this is too early, and something is told of again rather than not at all.
*/
func (b *LiveBridge) isAlive(conn *websocket.Conn, at int64) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.conn == conn {
		b.kept.alive = at
	}
}

// pump reads frames until the connection closes, forwarding each to the webview.
func (b *LiveBridge) pump(ctx context.Context, conn *websocket.Conn, server string) {
	for {
		_, data, err := conn.Read(ctx)
		if err != nil {
			/*
				A read error is the connection ending, deliberately or not. The
				webview's machinery decides whether to reconnect; this only tells
				it the socket is gone — and only if it is still the socket. One
				replaced by a reconnection ends too, after the new one has
				opened, and saying so would have the webview reconnect again,
				and again.
			*/
			b.mu.Lock()
			current, cancel := b.conn == conn, b.cancel
			if current {
				b.conn, b.cancel, b.heard = nil, nil, nil
			}
			b.mu.Unlock()
			if current {
				cancel()
				b.emit(LiveCloseEvent)
			}
			return
		}
		if !b.isOpen(conn) {
			// Read just before it was closed, and nobody's to be shown now.
			return
		}
		b.emit(LiveFrameEvent, string(data))
		// By itself: a banner that cannot be made is no reason to lose the
		// connection, or the application.
		guard.Run("a banner for what the server sent", func() { b.hear(conn, server, data) })
	}
}

/*
hear has a frame notified of, if it came over the connection there is.

With the lock held, which ending the connection takes too. So whoever signs out
or goes to another baraza has nothing shown after that, and what was shown until
then is there for signing out to take down. Nothing here waits for the desktop.
*/
func (b *LiveBridge) hear(conn *websocket.Conn, server string, data []byte) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.conn == conn {
		b.notify(server, data)
	}
}

/*
Send passes one message from the webview to the server.

The message is the JSON the webview built — a subscribe or a viewing. Handed on
as a text frame unchanged, so the protocol lives in one place, the webview,
rather than being half here.
*/
func (b *LiveBridge) Send(message json.RawMessage) error {
	b.service.lookingAt(message)

	b.mu.Lock()
	conn := b.conn
	b.mu.Unlock()

	if conn == nil {
		return ErrNotConnected
	}

	// A write deadline of its own, for the same reason the dial has one: the
	// call's context is cancelled the moment this returns, and a write given it
	// would be cancelled mid-frame.
	ctx, done := context.WithTimeout(context.Background(), 10*time.Second)
	defer done()

	return conn.Write(ctx, websocket.MessageText, message)
}

func (b *LiveBridge) isOpen(conn *websocket.Conn) bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.conn == conn
}

// hangUp ends the connection because whose it was is not here any more. The
// webview did not ask for that, and is told.
func (b *LiveBridge) hangUp() {
	// Nor is the next one theirs, for all that is known here.
	if b.close(true) {
		b.emit(LiveCloseEvent)
	}
}

// Close ends the connection if one is open. Safe to call when none is.
func (b *LiveBridge) Close() { b.close(false) }

// close ends the connection, or the opening of one, and says whether it was open.
// What it knew is kept for the next, or forgotten.
func (b *LiveBridge) close(forget bool) bool {
	b.mu.Lock()
	conn, cancel := b.conn, b.cancel
	b.conn, b.cancel, b.heard = nil, nil, nil
	if forget {
		b.kept = nil
	}
	// Before one that is being opened can find that it has not ended.
	if cancel != nil {
		cancel()
	}
	b.mu.Unlock()

	if conn != nil {
		// Normal closure; the webview asked, or is replacing this connection.
		_ = conn.Close(websocket.StatusNormalClosure, "")
	}
	return conn != nil
}

/*
What a frame has to be before it is worth interrupting somebody.

Only the body of a message somebody else sent. Everything else the socket
carries — a reaction, an edit, a receipt, the control frames — is either not
about a person saying something or is already visible to somebody looking at
the conversation.
*/
type liveFrame struct {
	Type string `json:"type"`
	// Room is the conversation's address, which ends in the server hosting it.
	Room   string `json:"room"`
	RoomID string `json:"roomId"`
	// Sequence is the event's place in the conversation.
	Sequence int64 `json:"sequence"`
	Payload  struct {
		ID     string `json:"id"`
		Type   string `json:"type"`
		Sender string `json:"sender"`
		// SenderName is what to call the sender, absent for somebody on
		// another server.
		SenderName string `json:"senderName"`
		Content    struct {
			Body *string `json:"body"`
			// The message that a deletion, an edit or an update is about.
			Redacts  string `json:"redacts"`
			Replaces string `json:"replaces"`
			Updates  string `json:"updates"`
		} `json:"content"`
		Redacted   bool   `json:"redacted"`
		ThreadRoot string `json:"threadRoot"`
		// Mentions are the usernames a message names, left out where there are
		// none, and by a server that does not know to say so.
		Mentions []string `json:"mentions"`
	} `json:"payload"`
}

/*
notify raises a banner for a message from somebody else.

Here rather than in the webview, which is the whole reason it works: a window
that has been closed to the tray has no page running, so a notification asked
for by JavaScript would never be asked for at all. Go is still holding the
socket, and this is what it is holding it for.

What is decided here is that this is a message, that it has words in it, that
somebody else wrote it, that it is not in front of the person already, and that
they want to hear of it. The
server sends what is said in the conversation they are looking at like anything
else, since the window has to show it.

That is where the server does not send notices. Where it does, those say what to
tell of, and the message itself says nothing.

A message that is deleted or changed is told of as well, or a banner would go on
saying what somebody took back. One that expires is not heard of here: the server
does not say so.

The server is the one this socket is open to, which is not always the current
one: another may have been chosen a moment ago.
*/
func (b *LiveBridge) notify(server string, data []byte) {
	if b.notifier == nil {
		return
	}

	var frame liveFrame
	if err := json.Unmarshal(data, &frame); err != nil {
		return
	}

	if frame.Type == "call.ring" {
		b.announceRing(server, data)
		return
	}
	if frame.Type == "call.ring_ended" {
		b.withdrawRing(data)
		return
	}
	if frame.Type == "event.reminder" {
		b.announceReminder(server, data)
		return
	}

	if frame.Type == "notice" {
		b.announceNotice(server, data)
		return
	}
	if frame.Type == "notice.changed" {
		b.noticeChanged(server, data)
		return
	}

	if frame.Type != "event" {
		return
	}
	if frame.Payload.Type != "message.sent" {
		b.changed(server, frame)
		return
	}
	if b.heard != nil {
		// Its notice has the banner, if they are to be told of it at all.
		return
	}
	// A removed message has no body to show, and announcing one would be
	// telling somebody about something that is no longer there.
	if frame.Payload.Redacted {
		return
	}
	if words := frame.Payload.Content.Body; words == nil || strings.TrimSpace(*words) == "" {
		return
	}
	// A banner for something this person just typed is the interruption that
	// teaches people to switch notifications off.
	if b.service.isMe(server, frame.Payload.Sender) {
		return
	}
	inFront := b.service.inFront(server, frame.RoomID)
	if inFront && frame.Payload.ThreadRoot == "" {
		return
	}
	me := b.service.signedInTo(server)
	words := plainText(*frame.Payload.Content.Body)
	how := How{
		Mention: names(frame.Payload.Mentions, words, me),
		Direct:  isDirect(frame.Room),
		Beside:  inFront,
	}
	// As much as they chose to hear of from this conversation. The frame does
	// not say that a reply is in a thread they follow, so it is one like any
	// other message there.
	if !b.service.wants(server, frame.RoomID, how.Mention || how.Direct) {
		return
	}

	// Who wrote it is the title: the room's name is not in the frame, and a
	// person's name says more about whether to look than a channel identifier
	// would. Their display name, or for somebody on another server, whose name
	// this server does not know, their address.
	//
	// The body is Markdown source; a banner shows its words, not its markers.
	title := frame.Payload.SenderName
	if title == "" {
		title = frame.Payload.Sender
	}
	b.raise(title, words, Target{
		Server:          server,
		Room:            frame.RoomID,
		Message:         frame.Payload.ID,
		Thread:          frame.Payload.ThreadRoot,
		Who:             me,
		HostedElsewhere: !sameServer(frame.Room, me),
	}, how, true)
}

// raise shows a message, with its words or what stands for them, and with a way
// to answer it if there is one.
func (b *LiveBridge) raise(title, words string, target Target, how How, answerable bool) {
	body, hidden := b.service.bannerBody(target.Server, words)
	// With its words hidden, somebody would be answering or marking as read
	// what they cannot see. And there is nobody to do either as before the
	// interface has said who is signed in.
	kind := KindMessage
	if hidden || target.Who == "" || !answerable {
		kind = KindPlain
	}
	if hidden {
		// Nor is its conversation named, which may be a private one. That leaves
		// the application, for somebody whose own name did not come.
		how.Where = ""
		if title == "" {
			title = "Baraza"
		}
	}
	_ = b.notifier.Show(title, body, kind, target, how)
}

// changed passes on what became of a message there may be a banner about. Where
// notices come as well: a reply beside its conversation has one, and no notice of
// what became of it.
func (b *LiveBridge) changed(server string, frame liveFrame) {
	content := frame.Payload.Content
	switch frame.Payload.Type {
	case "message.deleted":
		if content.Redacts != "" {
			b.gone(server, frame.RoomID, content.Redacts)
		}
	case "message.edited", "message.updated":
		about := content.Replaces + content.Updates
		if about == "" || content.Body == nil {
			return
		}
		b.says(server, frame.RoomID, about, plainText(*content.Body), frame.Sequence)
	}
}

// aMention is a username in a message, as the server finds one.
var aMention = regexp.MustCompile(`(?:^|\s)@([a-zA-Z0-9._-]{1,64})\b`)

// names is whether somebody is among those a message names. Where the server
// names none, which may be for not knowing how to, its words are looked at. One
// in a piece of code then counts as well.
func names(mentions []string, words, address string) bool {
	username, _, _ := strings.Cut(address, "@")
	if len(mentions) == 0 {
		for _, found := range aMention.FindAllStringSubmatch(words, -1) {
			mentions = append(mentions, found[1])
		}
	}
	return username != "" && slices.ContainsFunc(mentions, func(name string) bool {
		return strings.EqualFold(name, username)
	})
}

// isDirect is whether an address is a direct conversation's. Those have no name
// of their own, and go by an identifier.
func isDirect(room string) bool {
	name, _, _ := strings.Cut(room, "@")
	_, err := uuid.Parse(name)
	return err == nil
}

/*
sameServer reports whether two addresses are on one server, as a conversation
hosted by the server somebody is signed in to is. Not knowing is no, which costs
a second try and never posts twice.
*/
func sameServer(one, other string) bool {
	_, first, found := strings.Cut(one, "@")
	_, second, _ := strings.Cut(other, "@")
	return found && strings.EqualFold(first, second)
}

/*
announceRing raises a banner for somebody calling.

The call itself rings in the window, which may be hidden behind others or
closed to the tray; the banner is what reaches somebody then, and pressing it
brings them to the conversation, where the call can be answered.
*/
func (b *LiveBridge) announceRing(server string, data []byte) {
	var ring struct {
		RoomID  string `json:"roomId"`
		Payload struct {
			Call     string `json:"call"`
			RoomName string `json:"roomName"`
			Kind     string `json:"kind"`
			From     struct {
				Username    string `json:"username"`
				DisplayName string `json:"displayName"`
				Address     string `json:"address"`
			} `json:"from"`
		} `json:"payload"`
	}
	if err := json.Unmarshal(data, &ring); err != nil || ring.Payload.From.Username == "" {
		return
	}

	where := b.service.banner(func(w BannerWords) string { return w.DirectCall }, nil)
	switch {
	case ring.Payload.Kind == "conference":
		// Somebody merging calls; the conversation is not theirs to see.
		where = b.service.banner(func(w BannerWords) string { return w.Conference }, nil)
	case ring.Payload.Kind != "direct" && ring.Payload.RoomName != "":
		where = b.service.banner(func(w BannerWords) string { return w.InChannel },
			map[string]string{"room": ring.Payload.RoomName})
	}

	// Called by their display name, or their username without one.
	from := ring.Payload.From.DisplayName
	if strings.TrimSpace(from) == "" {
		from = ring.Payload.From.Username
	}
	target := Target{
		Server: server, Room: ring.RoomID, Call: ring.Payload.Call, Who: b.service.signedInTo(server),
	}
	if ring.Payload.Call != "" {
		b.ringsMu.Lock()
		if b.rings == nil {
			b.rings = map[string]Target{}
		}
		b.rings[ring.Payload.Call] = target
		b.ringsMu.Unlock()
	}
	// Declining names the conversation, which an invitation to a merged call
	// has none of: it is simply not taken, as in the window.
	kind := KindCall
	if target.Room == "" || target.Who == "" {
		kind = KindPlain
	}
	_ = b.notifier.Show(b.service.banner(func(w BannerWords) string { return w.Calling },
		map[string]string{"name": from}), where, kind, target, How{})
}

/*
withdrawRing takes down a ringing call's banner once it has stopped ringing:
answered on another device, declined, or given up on by the caller. The web
client closes its own the same way; without this the banner went on saying
somebody was calling after the call had ended.
*/
func (b *LiveBridge) withdrawRing(data []byte) {
	var ended struct {
		Payload struct {
			Call string `json:"call"`
		} `json:"payload"`
	}
	if err := json.Unmarshal(data, &ended); err != nil || ended.Payload.Call == "" {
		return
	}
	b.ringsMu.Lock()
	target, ok := b.rings[ended.Payload.Call]
	delete(b.rings, ended.Payload.Call)
	b.ringsMu.Unlock()
	if ok {
		_ = b.notifier.Withdraw(target)
	}
}

/*
announceReminder raises a banner for an event somebody is going to that is
about to start. The server sends the frame only to people taking part who have
not muted the event; pressing the banner opens the event's conversation, which
the shared interface turns into the event's page.
*/
func (b *LiveBridge) announceReminder(server string, data []byte) {
	var reminder struct {
		RoomID  string `json:"roomId"`
		Payload struct {
			Title   string `json:"title"`
			Minutes int    `json:"minutes"`
		} `json:"payload"`
	}
	if err := json.Unmarshal(data, &reminder); err != nil || reminder.Payload.Title == "" {
		return
	}
	body := b.service.startsIn(reminder.Payload.Minutes)

	_ = b.notifier.Show(reminder.Payload.Title, body, KindPlain, Target{
		Server: server, Room: reminder.RoomID, Who: b.service.signedInTo(server),
	}, How{})
}
