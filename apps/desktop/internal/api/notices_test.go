package api

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/coder/websocket"
)

// teller is a baraza that says over its live connection what a test has it say.
// Whether it knows of notices can change, as when it is updated or put back.
type teller struct {
	*httptest.Server
	knows atomic.Bool
	// What time it says it is, in milliseconds, or 0 where it does not.
	time atomic.Int64
	// Whether it takes no connection just now.
	refuses atomic.Bool
	conns   chan *websocket.Conn
	asked   chan string
}

func newTeller(t *testing.T, knows bool) *teller {
	t.Helper()
	s := &teller{conns: make(chan *websocket.Conn, 5), asked: make(chan string, 5)}
	s.knows.Store(knows)
	s.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/live" {
			http.SetCookie(w, &http.Cookie{Name: sessionCookie, Value: "one", Path: "/", MaxAge: 3600})
			return
		}
		s.asked <- r.URL.RawQuery
		if s.refuses.Load() {
			w.WriteHeader(http.StatusServiceUnavailable)
			return
		}
		if s.knows.Load() {
			w.Header().Set("Baraza-Notices", "1")
			if now := s.time.Load(); now != 0 {
				w.Header().Set("Baraza-Time", strconv.FormatInt(now, 10))
			}
		}
		conn, err := websocket.Accept(w, r, nil)
		if err != nil {
			return
		}
		s.conns <- conn
		// Also what answers when it is asked whether it is there.
		_, _, _ = conn.Read(context.Background())
	}))
	t.Cleanup(s.Close)
	return s
}

// desk is the application connected to a baraza, as Asha.
type desk struct {
	*teller
	service *Service
	bridge  *LiveBridge
	spy     *spyNotifier
	conn    *websocket.Conn
	pongs   chan struct{}
}

// newDesk is connected, and may show words.
func newDesk(t *testing.T, knows bool) *desk {
	t.Helper()
	d := unconnected(t, knows)
	hide(d.service, "asha@one.test", false)
	d.connect(t)
	return d
}

func unconnected(t *testing.T, knows bool) *desk {
	t.Helper()
	d := &desk{teller: newTeller(t, knows), service: New(), spy: &spyNotifier{}, pongs: make(chan struct{}, 5)}
	mustUse(t, d.service, d.URL)
	mustSend(t, d.service, "/api/auth/signin")
	d.service.SignedInAs("asha@one.test", "")
	d.bridge = NewLiveBridge(d.service, func(name string, data ...any) bool {
		if name == LiveFrameEvent && strings.Contains(data[0].(string), `"pong"`) {
			d.pongs <- struct{}{}
		}
		return true
	}, d.spy)
	t.Cleanup(d.bridge.Close)
	return d
}

func (d *desk) connect(t *testing.T) {
	t.Helper()
	if err := d.bridge.Connect(); err != nil {
		t.Fatal(err)
	}
	d.conn = <-d.conns
}

// hears has the baraza send frames, and waits until all of them were dealt with:
// they are read one after another, and the last is only for that.
func (d *desk) hears(t *testing.T, frames ...[]byte) {
	t.Helper()
	for _, frame := range append(frames, []byte(`{"type":"pong"}`)) {
		if err := d.conn.Write(t.Context(), websocket.MessageText, frame); err != nil {
			t.Fatal(err)
		}
	}
	select {
	case <-d.pongs:
	case <-time.After(5 * time.Second):
		t.Fatal("what was sent did not arrive")
	}
}

func privateFrame(kind string, payload map[string]any) []byte {
	raw, _ := json.Marshal(map[string]any{"type": kind, "roomId": payload["room"], "payload": payload})
	return raw
}

// noticeOf is a notice of a message, as a baraza sends one.
func noticeOf(message, words string, sequence int, edit func(map[string]any)) []byte {
	payload := map[string]any{
		"message": message, "room": "r", "name": "general", "direct": false, "hostedElsewhere": false,
		"noReply": false, "thread": "", "senderName": "Juma", "body": words, "reason": "reply", "sequence": sequence,
	}
	if edit != nil {
		edit(payload)
	}
	return privateFrame("notice", payload)
}

func reworded(message, words string, sequence int) []byte {
	payload := map[string]any{"message": message, "room": "r", "sequence": sequence, "gone": false}
	// Left out where there are none, as a baraza does.
	if words != "" {
		payload["body"] = words
	}
	return privateFrame("notice.changed", payload)
}

func goneFrom(message string) []byte {
	return privateFrame("notice.changed", map[string]any{"message": message, "room": "r", "gone": true})
}

// live is what arrives for a conversation that was opened: a message, or what
// became of one.
func live(id, kind string, sequence int, content map[string]any) []byte {
	return messageFrame("juma@one.test", "", func(frame map[string]any) {
		frame["roomId"], frame["room"], frame["sequence"] = "r", "general@one.test", sequence
		payload, _ := frame["payload"].(map[string]any)
		payload["id"], payload["type"], payload["content"] = id, kind, content
	})
}

func liveMessage(id, words string, sequence int) []byte {
	return live(id, "message.sent", sequence, map[string]any{"body": words})
}

// bodies is what each banner said.
func (s *spyNotifier) bodies() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	var said []string
	for _, shown := range s.shown {
		said = append(said, shown.body)
	}
	return said
}

func (s *spyNotifier) changes() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return slices.Clone(s.changed)
}

/*
A message has one banner, whichever of the two sides is the newer: from its
notice where the baraza sends those, and otherwise from the message itself, by
what was chosen for the conversation.
*/
func TestAMessageHasOneBannerWhicheverSideIsNewer(t *testing.T) {
	everything, nothing := Choice{Level: "all"}, Choice{Level: "none"}
	for name, c := range map[string]struct {
		knows  bool
		choice Choice
		frames [][]byte
		want   []string
	}{
		"a notice, then the message": {true, everything, [][]byte{noticeOf("$1", "notice", 1, nil), liveMessage("$1", "live", 1)}, []string{"notice"}},
		"the message, then a notice": {true, everything, [][]byte{liveMessage("$1", "live", 1), noticeOf("$1", "notice", 1, nil)}, []string{"notice"}},
		"a notice twice":             {true, everything, [][]byte{noticeOf("$1", "notice", 1, nil), noticeOf("$1", "notice", 1, nil)}, []string{"notice"}},
		// The baraza has decided, by what it knows better.
		"a notice, whatever was read of the choices": {true, nothing, [][]byte{noticeOf("$1", "notice", 1, nil)}, []string{"notice"}},
		"a message they were not to be told of":      {true, everything, [][]byte{liveMessage("$1", "live", 1)}, nil},
		"an older baraza":                            {false, everything, [][]byte{liveMessage("$1", "live", 1)}, []string{"live"}},
		"an older baraza, and nothing chosen":        {false, nothing, [][]byte{liveMessage("$1", "live", 1)}, nil},
		// One part of a baraza was updated, and the part connected to was not.
		"a notice that was not promised": {false, everything, [][]byte{noticeOf("$1", "notice", 1, nil), liveMessage("$1", "live", 1)}, []string{"live"}},
	} {
		t.Run(name, func(t *testing.T) {
			d := newDesk(t, c.knows)
			d.service.UseChoices("asha@one.test", Choices{Default: c.choice})
			d.hears(t, c.frames...)
			if got := d.spy.bodies(); !slices.Equal(got, c.want) {
				t.Errorf("shown were %q, want %q", got, c.want)
			}
			if asked := <-d.asked; asked != "notices=1" {
				t.Errorf("it asked for %q", asked)
			}
		})
	}
}

// What one connection was promised says nothing of the next.
func TestEachConnectionSaysAgainWhetherNoticesCome(t *testing.T) {
	d := newDesk(t, true)
	d.service.UseChoices("asha@one.test", Choices{Default: Choice{Level: "all"}})
	for i, knows := range []bool{true, false, true} {
		if i > 0 {
			d.knows.Store(knows)
			d.connect(t)
		}
		id := fmt.Sprint("$", i)
		d.hears(t, noticeOf(id, "notice", i+1, nil), liveMessage(id, "live", i+1))
	}
	if got, want := d.spy.bodies(), []string{"notice", "live", "notice"}; !slices.Equal(got, want) {
		t.Errorf("shown were %q, want %q", got, want)
	}
}

/*
A banner says the last of what its message says, in whatever order that is
heard, and nothing of one that is gone.
*/
func TestABannerFollowsItsMessage(t *testing.T) {
	first := noticeOf("$1", "first", 1, nil)
	liveEdit := live("$e", "message.edited", 2, map[string]any{"replaces": "$1", "body": "**second**"})
	liveEnd := live("$d", "message.deleted", 3, map[string]any{"redacts": "$1"})
	const at = "r $1"
	for name, c := range map[string]struct {
		frames  [][]byte
		shown   []string
		changed []string
	}{
		"changed":                         {[][]byte{first, reworded("$1", "second", 2)}, []string{"first"}, []string{at + ": second"}},
		"changed to nothing":              {[][]byte{first, reworded("$1", "", 2)}, []string{"first"}, []string{at + ": "}},
		"gone":                            {[][]byte{first, goneFrom("$1")}, []string{"first"}, []string{at + " removed"}},
		"changed before it was heard of":  {[][]byte{reworded("$1", "second", 2), first}, []string{"second"}, []string{at + ": second"}},
		"gone before it was heard of":     {[][]byte{goneFrom("$1"), first}, nil, []string{at + " removed"}},
		"gone, and changed late":          {[][]byte{first, goneFrom("$1"), reworded("$1", "second", 2)}, []string{"first"}, []string{at + " removed"}},
		"changes in the wrong order":      {[][]byte{first, reworded("$1", "third", 3), reworded("$1", "second", 2)}, []string{"first"}, []string{at + ": third"}},
		"a notice with later words":       {[][]byte{noticeOf("$1", "third", 3, nil), reworded("$1", "second", 2)}, []string{"third"}, nil},
		"told again, with later words":    {[][]byte{first, noticeOf("$1", "second", 2, nil), reworded("$1", "second", 2)}, []string{"first"}, []string{at + ": second"}},
		"a change, and nothing told":      {[][]byte{reworded("$1", "second", 2)}, nil, []string{at + ": second"}},
		"changed in the conversation":     {[][]byte{first, liveEdit, reworded("$1", "second", 2)}, []string{"first"}, []string{at + ": second"}},
		"changed there before":            {[][]byte{liveEdit, first}, []string{"second"}, []string{at + ": second"}},
		"gone from the conversation":      {[][]byte{first, liveEnd}, []string{"first"}, []string{at + " removed"}},
		"gone from there before":          {[][]byte{liveEnd, first}, nil, []string{at + " removed"}},
		"another message, and not theirs": {[][]byte{goneFrom("$2"), first}, []string{"first"}, []string{"r $2 removed"}},
	} {
		t.Run(name, func(t *testing.T) {
			d := newDesk(t, true)
			d.hears(t, c.frames...)
			want := slices.Clone(c.changed)
			for i := range want {
				want[i] = d.URL + want[i]
			}
			if got, changed := d.spy.bodies(), d.spy.changes(); !slices.Equal(got, c.shown) || !slices.Equal(changed, want) {
				t.Errorf("shown were %q and changed %q, want %q and %q", got, changed, c.shown, want)
			}
		})
	}
}

// What is remembered of messages does not grow with the time connected.
func TestOnlySoMuchIsRememberedOfWhatChanged(t *testing.T) {
	d := newDesk(t, true)
	var frames [][]byte
	for i := range heardMost + 50 {
		frames = append(frames, goneFrom(fmt.Sprint("$", i)))
	}
	d.hears(t, frames...)
	d.bridge.mu.Lock()
	kept, order := len(d.bridge.heard.messages), len(d.bridge.heard.order)
	d.bridge.mu.Unlock()
	if kept != heardMost || order != heardMost {
		t.Errorf("%d are remembered, in an order of %d, want %d", kept, order, heardMost)
	}
	// The latest are.
	d.hears(t, noticeOf(fmt.Sprint("$", heardMost+49), "late", 1, nil))
	if got := d.spy.bodies(); len(got) != 0 {
		t.Errorf("shown were %q", got)
	}
}

// What was told of is remembered longest: heard of again, it would be shown again.
func TestWhatWasNotToldOfIsForgottenFirst(t *testing.T) {
	d := newDesk(t, true)
	frames := [][]byte{noticeOf("$told", "one", 1, nil)}
	for i := range heardMost + 50 {
		frames = append(frames, reworded(fmt.Sprint("$", i), "changed", 1))
	}
	d.hears(t, append(frames, noticeOf("$told", "one", 1, nil))...)
	if got := d.spy.bodies(); !slices.Equal(got, []string{"one"}) {
		t.Errorf("shown were %q", got)
	}
	// And the oldest of them, once there is nothing else.
	frames = nil
	for i := range heardMost + 50 {
		frames = append(frames, noticeOf(fmt.Sprint("$n", i), "", 1, nil))
	}
	d.hears(t, frames...)
	d.bridge.mu.Lock()
	kept, old := len(d.bridge.heard.messages), d.bridge.heard.messages["$told"]
	d.bridge.mu.Unlock()
	if kept != heardMost || old != nil {
		t.Errorf("%d are remembered, the first of them as %+v", kept, old)
	}
}

// A message deleted before its notice has come has no banner, however many were
// told of before and are remembered.
func TestADeletionIsRememberedAmongManyThatWereTold(t *testing.T) {
	d := newDesk(t, true)
	var frames [][]byte
	for i := range heardMost {
		frames = append(frames, noticeOf(fmt.Sprint("$", i), "told", 1, nil))
	}
	d.hears(t, append(frames, goneFrom("$gone"), noticeOf("$next", "next", 1, nil), reworded("$other", "changed", 1),
		noticeOf("$gone", "deleted", 1, nil))...)
	if got := d.spy.bodies(); slices.Contains(got, "deleted") || !slices.Contains(got, "next") {
		t.Errorf("%d were shown, the last of them %q", len(got), got[len(got)-1])
	}
}

/*
As a connection opens, what is in front is not known until the interface has said
so, and whatever comes before that waits to hear it: a message just written as
well as what was missed. Not for long, as a window that is closed says nothing.
*/
func TestABannerWaitsUntilItIsKnownWhatIsInFront(t *testing.T) {
	missed := func(p map[string]any) { p["missed"] = 3 }
	for name, c := range map[string]struct {
		before func(*testing.T, *desk)
		want   bool
	}{
		"nothing was said yet": {func(*testing.T, *desk) {}, true},
		"another is in front":  {func(t *testing.T, d *desk) { d.views(t, "other") }, false},
		"nothing is in front":  {func(t *testing.T, d *desk) { d.views(t, "") }, false},
		"it was left since": {func(t *testing.T, d *desk) {
			d.views(t, "r")
			LookAway(d.service)
		}, false},
		"nothing was said for long": {func(_ *testing.T, d *desk) { d.settlesIn(-time.Second) }, false},
		"it is connected again": {func(t *testing.T, d *desk) {
			d.views(t, "other")
			d.connect(t)
		}, true},
	} {
		t.Run(name, func(t *testing.T) {
			d := newDesk(t, true)
			c.before(t, d)
			d.hears(t, noticeOf("$1", "one", 1, nil), noticeOf("$2", "two", 2, missed))
			if len(d.spy.shown) != 2 {
				t.Fatalf("shown were %q", d.spy.bodies())
			}
			for _, shown := range d.spy.shown {
				if shown.how.Beside != c.want {
					t.Errorf("%q waits: %v, want %v", shown.body, shown.how.Beside, c.want)
				}
			}
		})
	}
}

func (d *desk) views(t *testing.T, room string) {
	t.Helper()
	if err := d.bridge.Send(json.RawMessage(`{"action":"viewing","room":"` + room + `"}`)); err != nil {
		t.Fatal(err)
	}
}

// settlesIn sets how much longer the interface has to say what is in front.
func (d *desk) settlesIn(wait time.Duration) {
	d.service.onScreen.mu.Lock()
	defer d.service.onScreen.mu.Unlock()
	d.service.onScreen.settles = time.Now().Add(wait)
}

// Nothing is shown of what is in front, but for a thread of it, which may not be
// open.
func TestANoticeOfWhatIsInFrontIsNotShown(t *testing.T) {
	d := newDesk(t, true)
	if err := d.bridge.Send(json.RawMessage(`{"action":"viewing","room":"r"}`)); err != nil {
		t.Fatal(err)
	}
	d.hears(t,
		noticeOf("$1", "in front", 1, nil),
		noticeOf("$2", "in a thread of it", 2, func(p map[string]any) { p["thread"], p["reason"] = "$root", "thread" }),
		noticeOf("$3", "elsewhere", 3, func(p map[string]any) { p["room"] = "other" }),
	)
	if got, want := d.spy.bodies(), []string{"in a thread of it", "elsewhere"}; !slices.Equal(got, want) {
		t.Fatalf("shown were %q, want %q", got, want)
	}
	if thread, other := d.spy.shown[0], d.spy.shown[1]; !thread.how.Beside || thread.target.Thread != "$root" || other.how.Beside {
		t.Errorf("they became %+v and %+v", thread, other)
	}
}

// Hidden words stay so, whatever becomes of them and whenever that is heard.
func TestHiddenWordsStayHiddenInANotice(t *testing.T) {
	d := newDesk(t, true)
	hide(d.service, "asha@one.test", true)
	d.hears(t,
		noticeOf("$1", "secret", 1, nil), reworded("$1", "another secret", 2),
		reworded("$2", "a third", 4), noticeOf("$2", "a second", 3, nil),
		live("$e", "message.edited", 5, map[string]any{"replaces": "$1", "body": "a fourth"}),
	)
	if got, want := d.spy.bodies(), []string{"New message", "New message"}; !slices.Equal(got, want) {
		t.Fatalf("shown were %q", got)
	}
	if changed := d.spy.changes(); len(changed) != 0 {
		t.Errorf("the banners were told %q", changed)
	}
	if d.spy.shown[0].kind != KindPlain {
		t.Error("it could be answered unread")
	}
}

/*
Whether words may be shown is one person's to say, at one baraza, and they are
kept back until it is known: with both kinds of baraza, and with nothing to say
instead before the interface has given that.
*/
func TestWordsAreHiddenUntilItIsKnownThatTheyMayBeShown(t *testing.T) {
	const asha = "asha@one.test"
	for name, c := range map[string]struct {
		until func(*testing.T, *desk)
		want  recordedBanner
	}{
		"not said yet":           {func(*testing.T, *desk) {}, recordedBanner{body: "", kind: KindPlain}},
		"nor what to say either": {func(_ *testing.T, d *desk) { d.service.UseBannerWords(BannerWords{HiddenMessage: "New message"}) }, recordedBanner{body: "New message", kind: KindPlain}},
		"they may":               {func(_ *testing.T, d *desk) { hide(d.service, asha, false) }, recordedBanner{body: "secret", kind: KindMessage}},
		"they may not":           {func(_ *testing.T, d *desk) { hide(d.service, asha, true) }, recordedBanner{body: "New message", kind: KindPlain}},
		"somebody else's may": {func(_ *testing.T, d *desk) { hide(d.service, "juma@two.test", false) },
			recordedBanner{body: "New message", kind: KindPlain}},
		"signed out, and in again": {func(_ *testing.T, d *desk) {
			hide(d.service, asha, false)
			d.service.SignedOut("")
			d.service.SignedInAs(asha, "")
		}, recordedBanner{body: "New message", kind: KindPlain}},
		"been to another baraza": {func(t *testing.T, d *desk) {
			hide(d.service, asha, false)
			mustUse(t, d.service, "https://two.test")
			mustUse(t, d.service, d.URL)
		}, recordedBanner{body: "New message", kind: KindPlain}},
		"another was removed": {func(t *testing.T, d *desk) {
			hide(d.service, asha, false)
			if err := d.service.ForgetServer("https://two.test"); err != nil {
				t.Error(err)
			}
		}, recordedBanner{body: "secret", kind: KindMessage}},
		"moved on from one that was removed": {func(t *testing.T, d *desk) {
			hide(d.service, asha, false)
			mustUse(t, d.service, "https://two.test")
			d.service.SignedInAs("asha@two.test", "")
			hide(d.service, "asha@two.test", false)
			if err := d.service.ForgetServer("https://two.test"); err != nil {
				t.Error(err)
			}
		}, recordedBanner{body: "New message", kind: KindPlain}},
	} {
		for _, knows := range []bool{true, false} {
			t.Run(fmt.Sprintf("%s, notices %v", name, knows), func(t *testing.T) {
				d := unconnected(t, knows)
				c.until(t, d)
				d.service.UseChoices(asha, Choices{Default: Choice{Level: "all"}})
				d.connect(t)
				d.hears(t, noticeOf("$1", "secret", 1, nil), liveMessage("$1", "secret", 1),
					live("$e", "message.edited", 2, map[string]any{"replaces": "$1", "body": "secret too"}))
				if d.spy.count() != 1 {
					t.Fatalf("shown were %+v", d.spy.shown)
				}
				got := d.spy.shown[0]
				if got.body != c.want.body || got.kind != c.want.kind || got.title == "" {
					t.Errorf("it became %+v, want %+v", got, c.want)
				}
				// Nor is the channel named, which may be a private one. An older
				// baraza does not say what it is called.
				if named := got.how.Where == "general"; named != (knows && c.want.body == "secret") {
					t.Errorf("it names the conversation %q", got.how.Where)
				}
				if changed := d.spy.changes(); (len(changed) > 0) != (c.want.body == "secret") {
					t.Errorf("the banner was told %q", changed)
				}
			})
		}
	}
}

// Under a new username they are the same person, whose choice is known. Whoever
// has the old one next, or signs in after them, is not.
func TestTheChoiceAboutWordsGoesWithANewUsername(t *testing.T) {
	const before, after = "asha@one.test", "asha.m@one.test"
	for name, c := range map[string]struct {
		do   func(*Service)
		want string
	}{
		"they may be shown": {func(s *Service) {
			hide(s, before, false)
			s.SignedInAs(after, before)
		}, "words"},
		"they may not": {func(s *Service) {
			hide(s, before, true)
			s.SignedInAs(after, before)
		}, "New message"},
		"not known, and somebody else had the name": {func(s *Service) {
			hide(s, after, false)
			s.SignedInAs(after, before)
		}, "New message"},
		"somebody else has the old one now": {func(s *Service) {
			hide(s, before, false)
			s.SignedInAs(after, before)
			s.SignedInAs(before, "")
		}, "New message"},
		"somebody else signed in": {func(s *Service) {
			hide(s, before, false)
			s.SignedInAs("juma@one.test", "")
		}, "New message"},
	} {
		t.Run(name, func(t *testing.T) {
			d := unconnected(t, true)
			d.service.UseBannerWords(BannerWords{HiddenMessage: "New message"})
			c.do(d.service)
			d.connect(t)
			d.hears(t, noticeOf("$1", "words", 1, nil))
			if got := d.spy.bodies(); !slices.Equal(got, []string{c.want}) {
				t.Errorf("shown were %q, want %q", got, c.want)
			}
		})
	}
}

// Somebody whose name did not come is not passed over: where it was said is.
func TestANoticeWithoutANameGoesByItsConversation(t *testing.T) {
	d := newDesk(t, true)
	nameless := func(name string) func(map[string]any) {
		return func(p map[string]any) { p["senderName"], p["name"] = " ", name }
	}
	d.hears(t, noticeOf("$1", "one", 1, nameless("general")), noticeOf("$2", "two", 2, nameless("")))
	if len(d.spy.shown) != 1 || d.spy.shown[0].title != "" || d.spy.shown[0].how.Where != "general" {
		t.Errorf("they became %+v", d.spy.shown)
	}
	// Not where that is hidden with the words.
	hide(d.service, "asha@one.test", true)
	d.hears(t, noticeOf("$3", "three", 3, nameless("general")))
	if last := d.spy.shown[len(d.spy.shown)-1]; last.title != "Baraza" || last.how.Where != "" {
		t.Errorf("with words hidden it became %+v", last)
	}
}

func TestWhatABannerIsMadeOfFromANotice(t *testing.T) {
	d := newDesk(t, true)
	d.views(t, "other")
	d.hears(t,
		noticeOf("$1", "a_b *c*", 1, func(p map[string]any) { p["reason"], p["thread"] = "mention", "$root" }),
		noticeOf("$2", "x", 2, func(p map[string]any) { p["reason"], p["direct"], p["hostedElsewhere"] = "direct", true, true }),
		noticeOf("$3", "x", 3, func(p map[string]any) { p["noReply"] = true }),
		// Nothing to answer, and still something to tell of.
		noticeOf("$4", "", 4, nil),
		noticeOf("$5", "x", 5, func(p map[string]any) { p["name"] = " " }),
	)
	target := func(message string) Target {
		return Target{Server: d.URL, Room: "r", Message: message, Who: "asha@one.test"}
	}
	inThread, elsewhere := target("$1"), target("$2")
	inThread.Thread, elsewhere.HostedElsewhere = "$root", true
	want := []recordedBanner{
		// As it came: it is text already, and has no markers to take off.
		{"Juma", "a_b *c*", KindMessage, inThread, How{Mention: true, Where: "general"}},
		// Whatever a direct conversation goes by, it is whose it is that counts.
		{"Juma", "x", KindMessage, elsewhere, How{Direct: true}},
		{"Juma", "x", KindPlain, target("$3"), How{Where: "general"}},
		{"Juma", "", KindPlain, target("$4"), How{Where: "general"}},
		{"Juma", "x", KindMessage, target("$5"), How{}},
	}
	if !slices.Equal(d.spy.shown, want) {
		t.Errorf("they became\n%+v, want\n%+v", d.spy.shown, want)
	}
}

/*
What arrives as somebody goes is shown to nobody: neither once they have gone,
nor so late in their going that taking their banners down has missed it.
*/
func TestNothingIsShownForWhoeverHasLeft(t *testing.T) {
	for name, leaves := range map[string]func(*testing.T, *desk){
		"signing out":    func(t *testing.T, d *desk) { mustSend(t, d.service, "/api/auth/signout") },
		"another baraza": func(t *testing.T, d *desk) { mustUse(t, d.service, newTeller(t, true).URL) },
		"removing it": func(t *testing.T, d *desk) {
			if err := d.service.ForgetServer(d.URL); err != nil {
				t.Error(err)
			}
		},
	} {
		t.Run(name, func(t *testing.T) {
			for kind, frame := range map[string][]byte{
				"a notice": noticeOf("$1", "for Asha", 1, nil),
				"a call": []byte(`{"type":"call.ring","roomId":"r","payload":{"call":"c","kind":"direct",` +
					`"from":{"username":"juma"}}}`),
			} {
				d := newDesk(t, true)
				d.bridge.mu.Lock()
				conn := d.bridge.conn
				d.bridge.mu.Unlock()
				leaves(t, d)
				// Read before the connection was closed, and only now looked at.
				d.bridge.hear(conn, d.URL, frame)
				if d.spy.count() != 0 {
					t.Errorf("%s was shown: %+v", kind, d.spy.shown)
				}
			}
		})
		t.Run(name+", as it is being shown", func(t *testing.T) {
			d := newDesk(t, true)
			showing, let := make(chan struct{}), make(chan struct{})
			d.bridge.notifier = &slowNotifier{spyNotifier: d.spy, showing: showing, let: let}
			if err := d.conn.Write(t.Context(), websocket.MessageText, noticeOf("$1", "for Asha", 1, nil)); err != nil {
				t.Fatal(err)
			}
			<-showing
			gone := make(chan struct{})
			go func() { defer close(gone); leaves(t, d) }()
			select {
			case <-gone:
				t.Error("they had gone, and it was still to be shown")
			case <-time.After(100 * time.Millisecond):
			}
			close(let)
			<-gone
		})
	}
}

// slowNotifier takes its time over a banner.
type slowNotifier struct {
	*spyNotifier
	showing, let chan struct{}
}

func (s *slowNotifier) Show(title, body string, kind Kind, target Target, how How) error {
	close(s.showing)
	<-s.let
	return s.spyNotifier.Show(title, body, kind, target, how)
}

// missed is a notice that stands for so many messages.
func missed(count int) func(map[string]any) {
	return func(p map[string]any) { p["missed"] = count }
}

/*
One banner stands for what was missed in a conversation, and says how many there
were: of one, it is a banner like any other.
*/
func TestABannerSaysHowManyWereMissed(t *testing.T) {
	d := newDesk(t, true)
	d.service.UseBannerWords(BannerWords{HiddenMessage: "New message", Missed: "{name} — {count} mpya"})
	direct := func(p map[string]any) { p["missed"], p["direct"], p["name"], p["reason"] = 2, true, "", "direct" }
	d.hears(t, noticeOf("$1", "one", 1, missed(1)), noticeOf("$2", "five", 2, missed(5)), noticeOf("$3", "two", 3, direct))
	hide(d.service, "asha@one.test", true)
	d.service.UseBannerWords(BannerWords{HiddenMessage: "New message"})
	d.hears(t, noticeOf("$4", "a secret", 4, missed(3)))

	type banner struct {
		title, where  string
		missed        int
		several, body string
	}
	var got []banner
	for _, shown := range d.spy.shown {
		got = append(got, banner{shown.title, shown.how.Where, shown.how.Missed, shown.how.Several, shown.body})
	}
	want := []banner{
		{"Juma", "general", 1, "", "one"}, {"Juma", "general", 5, "{name} — {count} mpya", "five"},
		{"Juma", "", 2, "{name} — {count} mpya", "two"},
		// In English until the interface has given its words.
		{"Juma", "", 3, "{name} — {count} new", "New message"},
	}
	if !slices.Equal(got, want) {
		t.Errorf("they became\n%+v, want\n%+v", got, want)
	}
}

// A message has one banner, however often it is told of and over however many
// connections. What became of it meanwhile is remembered too.
func TestAMessageToldOfBeforeIsNotToldOfAgain(t *testing.T) {
	d := newDesk(t, true)
	d.hears(t, noticeOf("$1", "one", 1, nil), goneFrom("$2"))
	d.connect(t)
	d.hears(t, noticeOf("$1", "one", 1, missed(1)), noticeOf("$2", "gone", 2, missed(2)), noticeOf("$3", "three", 3, missed(4)))
	d.bridge.Close()
	d.connect(t)
	d.hears(t, noticeOf("$3", "three", 3, missed(4)), noticeOf("$4", "four", 4, nil))
	if got, want := d.spy.bodies(), []string{"one", "three", "four"}; !slices.Equal(got, want) {
		t.Errorf("shown were %q, want %q", got, want)
	}
}

// askedSince is what it was last asked for since, or 0 for nothing.
func (s *teller) askedSince(t *testing.T) int64 {
	t.Helper()
	var query string
	for len(s.asked) > 0 {
		query = <-s.asked
	}
	asked, err := url.ParseQuery(query)
	if err != nil || asked.Get("notices") != "1" {
		t.Fatalf("it asked for %q (%v)", query, err)
	}
	if !asked.Has("since") {
		return 0
	}
	since, err := strconv.ParseInt(asked.Get("since"), 10, 64)
	if err != nil {
		t.Fatal(err)
	}
	return since
}

/*
What was missed is asked for since the connection was last known to be alive, by
the clock of the baraza: this computer's own is years ahead of it here. Less a
minute, for what was on its way.
*/
func TestItAsksForWhatItMissedByTheClockOfTheBaraza(t *testing.T) {
	const minute = 60_000
	opened := time.Date(2001, 1, 1, 12, 0, 0, 0, time.UTC).UnixMilli()
	d := unconnected(t, true)
	d.bridge.pingEvery = 500 * time.Millisecond
	d.time.Store(opened)
	d.connect(t)
	if since := d.askedSince(t); since != 0 {
		t.Errorf("the first connection asked for what was missed since %d", since)
	}

	// Lost before it was asked whether it was there.
	d.time.Store(opened + 10*minute)
	d.connect(t)
	if since := d.askedSince(t); since != opened-minute {
		t.Errorf("it asked since %d, want %d, a minute before it had opened", since, opened-minute)
	}

	// And after it has said that it was.
	time.Sleep(800 * time.Millisecond)
	d.time.Store(0)
	d.connect(t)
	from := opened + 9*minute
	if since := d.askedSince(t); since < from+500 || since > from+5000 {
		t.Errorf("it asked since %d, want a little after %d", since, from)
	}

	// The last did not say what time it was.
	d.connect(t)
	if since := d.askedSince(t); since != 0 {
		t.Errorf("not knowing when, it asked since %d", since)
	}
}

/*
Only somebody who was here before is told what they missed, where they were. What
was told to anybody else is forgotten.
*/
func TestOnlyTheSamePersonAtTheSameBarazaAsksForWhatTheyMissed(t *testing.T) {
	const asha = "asha@one.test"
	for name, c := range map[string]struct {
		between func(*testing.T, *desk)
		asks    bool
	}{
		"nothing between": {func(*testing.T, *desk) {}, true},
		"it was closed":   {func(_ *testing.T, d *desk) { d.bridge.Close() }, true},
		"it could not be reached at first": {func(t *testing.T, d *desk) {
			d.refuses.Store(true)
			if d.bridge.Connect() == nil {
				t.Error("it connected")
			}
			d.refuses.Store(false)
			<-d.asked
		}, true},
		"a new username": {func(_ *testing.T, d *desk) { d.service.SignedInAs("asha.m@one.test", asha) }, true},
		"signed out, and in again": {func(t *testing.T, d *desk) {
			mustSend(t, d.service, "/api/auth/signout")
			mustSend(t, d.service, "/api/auth/signin")
			d.service.SignedInAs(asha, "")
		}, false},
		"somebody else": {func(_ *testing.T, d *desk) { d.service.SignedInAs("juma@one.test", "") }, false},
		"nobody known":  {func(_ *testing.T, d *desk) { d.service.SignedOut("") }, false},
		"been to another baraza": {func(t *testing.T, d *desk) {
			mustUse(t, d.service, newTeller(t, true).URL)
			mustUse(t, d.service, d.URL)
		}, false},
		"an older baraza since": {func(t *testing.T, d *desk) {
			d.knows.Store(false)
			d.connect(t)
			d.knows.Store(true)
			<-d.asked
		}, false},
	} {
		t.Run(name, func(t *testing.T) {
			d := unconnected(t, true)
			d.time.Store(time.Now().UnixMilli())
			d.connect(t)
			d.askedSince(t)
			d.hears(t, noticeOf("$1", "one", 1, nil))
			c.between(t, d)
			d.connect(t)
			if since := d.askedSince(t); (since != 0) != c.asks {
				t.Errorf("it asked since %d", since)
			}
			want := 2
			if c.asks || name == "an older baraza since" {
				want = 1
			}
			d.hears(t, noticeOf("$1", "one", 1, nil))
			if d.spy.count() != want {
				t.Errorf("one message was shown %d times, want %d", d.spy.count(), want)
			}
		})
	}
}

/*
One that is lost again before it was heard from may not have brought what was
missed. So the next asks since the same moment, however often that happens.
*/
func TestAConnectionLostBeforeItWasHeardFromIsAskedForAgain(t *testing.T) {
	const minute = 60_000
	opened := time.Now().UnixMilli()
	d := unconnected(t, true)
	d.time.Store(opened)
	d.connect(t)
	for i := range 3 {
		d.time.Store(opened + int64(i+1)*10*minute)
		d.connect(t)
		if since := d.askedSince(t); since != opened-minute {
			t.Errorf("time %d: it asked since %d, want %d", i+1, since, opened-minute)
		}
	}
}

// The interface may say who is here only after the connection has opened.
func TestWhoIsHereMayBeSaidAfterItHasOpened(t *testing.T) {
	d := unconnected(t, true)
	d.service.SignedOut("")
	d.time.Store(time.Now().UnixMilli())
	d.connect(t)
	d.service.SignedInAs("asha@one.test", "")
	d.connect(t)
	if d.askedSince(t) == 0 {
		t.Error("it did not ask for what they missed")
	}
}
