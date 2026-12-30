package api

import (
	"encoding/json"
	"slices"
	"sync"
	"testing"
)

/*
What is worth interrupting somebody for.

These are the rules the live bridge applies before raising a banner, and every
one of them is a way to annoy somebody: a notification for their own message, a
notification for a message that has been removed, a notification for a reaction.
None of them is visible from a screenshot, so they are written down here.

Whether the conversation is on screen is among them too: the server sends what is
said there like anything else, as the interface needs it.
*/

type recordedBanner struct {
	title, body string
	kind        Kind
	target      Target
	how         How
}

type spyNotifier struct {
	mu        sync.Mutex
	shown     []recordedBanner
	withdrawn []Target
	// What was said to have changed, as room, message and words.
	changed []string
}

func (s *spyNotifier) Removed(server, room, message string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.changed = append(s.changed, server+room+" "+message+" removed")
}

func (s *spyNotifier) Edited(server, room, message, body string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.changed = append(s.changed, server+room+" "+message+": "+body)
}

func (s *spyNotifier) Show(title, body string, kind Kind, target Target, how How) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.shown = append(s.shown, recordedBanner{title, body, kind, target, how})
	return nil
}

func (s *spyNotifier) Withdraw(target Target) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.withdrawn = append(s.withdrawn, target)
	return nil
}

func (s *spyNotifier) count() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.shown)
}

/** A frame as the server sends one, so these read like what actually arrives. */
func messageFrame(sender, body string, edit func(map[string]any)) []byte {
	payload := map[string]any{
		"id":      "evt-1",
		"type":    "message.sent",
		"sender":  sender,
		"content": map[string]any{"body": body},
	}
	frame := map[string]any{"type": "event", "roomId": "room-1", "payload": payload}
	if edit != nil {
		edit(frame)
	}
	raw, _ := json.Marshal(frame)
	return raw
}

func bridgeWith(t *testing.T, signedInAs string) (*LiveBridge, *spyNotifier) {
	t.Helper()
	service := New()
	if signedInAs != "" {
		service.SignedInAs(signedInAs, "")
	}
	// So that what a check is about is what decides.
	service.UseChoices(signedInAs, Choices{Default: Choice{Level: "all"}})
	hide(service, signedInAs, false)
	spy := &spyNotifier{}
	return NewLiveBridge(service, func(string, ...any) bool { return true }, spy), spy
}

// hide is the interface saying what somebody chose about their messages' words.
func hide(service *Service, who string, hidden bool) {
	service.UseBannerWords(BannerWords{HiddenMessage: "New message"})
	service.KeepContentPrivate(who, hidden)
}

func TestAMessageFromSomebodyElseIsAnnounced(t *testing.T) {
	bridge, spy := bridgeWith(t, "me@example.test")
	bridge.notify("", messageFrame("someone@example.test", "Are you around?", nil))

	if spy.count() != 1 {
		t.Fatalf("expected one banner, got %d", spy.count())
	}

	shown := spy.shown[0]
	if shown.title != "someone@example.test" {
		t.Errorf("the sender names the banner, got %q", shown.title)
	}
	if shown.body != "Are you around?" {
		t.Errorf("the message is the body, got %q", shown.body)
	}
	// A notification is only useful if it takes somebody to what it is about.
	if shown.target.Room != "room-1" || shown.target.Message != "evt-1" {
		t.Errorf("the banner does not know where it leads: %+v", shown.target)
	}
}

// Somebody with a display name is called by it, not by their address.
func TestAMessageBannerCallsTheSenderByTheirName(t *testing.T) {
	bridge, spy := bridgeWith(t, "me@example.test")
	bridge.notify("", messageFrame("amina@example.test", "Are you around?", func(f map[string]any) {
		f["payload"].(map[string]any)["senderName"] = "Amina Juma"
	}))

	if spy.count() != 1 || spy.shown[0].title != "Amina Juma" {
		t.Errorf("the banner reads %+v", spy.shown)
	}
}

/*
The one that makes people turn notifications off.

Somebody who has just pressed Enter does not need to be told they did.
*/
func TestOnesOwnMessageIsNotAnnounced(t *testing.T) {
	bridge, spy := bridgeWith(t, "me@example.test")
	bridge.notify("", messageFrame("me@example.test", "Something I typed", nil))

	if spy.count() != 0 {
		t.Fatalf("a banner was raised for this person's own message")
	}
}

// Before anybody has signed in there is nobody to be, so nothing is suppressed
// — which errs towards showing rather than swallowing.
func TestWithNobodySignedInNothingIsSuppressed(t *testing.T) {
	bridge, spy := bridgeWith(t, "")
	bridge.notify("", messageFrame("someone@example.test", "Hello", nil))

	if spy.count() != 1 {
		t.Fatalf("expected the banner to be shown, got %d", spy.count())
	}
}

// Signing out forgets who it was, so the next person at this machine is not
// mistaken for the last one.
func TestSigningOutForgetsWhoItWas(t *testing.T) {
	service := New()
	service.SignedInAs("me@example.test", "")
	if !service.isMe("", "me@example.test") {
		t.Fatal("the signed-in address was not recorded")
	}

	service.SignedOut("")
	if service.isMe("", "me@example.test") {
		t.Error("the address survived signing out")
	}
}

func TestOnlyAMessageIsAnnounced(t *testing.T) {
	cases := []struct {
		why   string
		frame []byte
	}{
		{
			"a reaction is not somebody saying something",
			messageFrame("someone@example.test", "", func(f map[string]any) {
				f["payload"].(map[string]any)["type"] = "reaction.added"
			}),
		},
		{
			"a control frame is not an event at all",
			messageFrame("someone@example.test", "x", func(f map[string]any) {
				f["type"] = "subscribed"
			}),
		},
		{
			"a removed message has nothing left to announce",
			messageFrame("someone@example.test", "gone", func(f map[string]any) {
				f["payload"].(map[string]any)["redacted"] = true
			}),
		},
		{
			"an empty body would show as a blank banner",
			messageFrame("someone@example.test", "   ", nil),
		},
		{"unreadable JSON says nothing", []byte("{not json")},
	}

	for _, test := range cases {
		bridge, spy := bridgeWith(t, "me@example.test")
		bridge.notify("", test.frame)
		if spy.count() != 0 {
			t.Errorf("%s: a banner was raised anyway", test.why)
		}
	}
}

// A build with no notifier shows nothing and carries on, rather than being a
// case every caller has to check for.
func TestWithoutANotifierNothingHappens(t *testing.T) {
	bridge := NewLiveBridge(New(), func(string, ...any) bool { return true }, nil)
	bridge.notify("", messageFrame("someone@example.test", "Hello", nil))
}

// Somebody calling is announced, by name, and leads to the conversation.
func TestARingIsAnnounced(t *testing.T) {
	bridge, spy := bridgeWith(t, "me@example.test")
	raw, _ := json.Marshal(map[string]any{
		"type": "call.ring", "roomId": "room-7",
		"payload": map[string]any{
			"call": "call-1", "roomId": "room-7", "roomName": "standup", "kind": "channel",
			"from": map[string]any{"userId": "u1", "username": "amina", "address": "amina@example.test"},
		},
	})
	bridge.notify("", raw)

	if spy.count() != 1 {
		t.Fatalf("a ring raised %d banners, want 1", spy.count())
	}
	shown := spy.shown[0]
	if shown.title != "amina is calling" || shown.body != "In #standup" || shown.target.Room != "room-7" {
		t.Errorf("the ring's banner reads %+v", shown)
	}
}

// A ring that stops — answered elsewhere, declined, given up — takes its
// banner down, and only its own.
func TestARingThatEndsTakesItsBannerDown(t *testing.T) {
	bridge, spy := bridgeWith(t, "me@example.test")
	raw, _ := json.Marshal(map[string]any{
		"type": "call.ring", "roomId": "room-7",
		"payload": map[string]any{
			"call": "call-1", "roomId": "room-7", "roomName": "standup", "kind": "channel",
			"from": map[string]any{"userId": "u1", "username": "amina", "address": "amina@example.test"},
		},
	})
	bridge.notify("", raw)

	other, _ := json.Marshal(map[string]any{"type": "call.ring_ended", "payload": map[string]any{"call": "call-9"}})
	bridge.notify("", other)
	if len(spy.withdrawn) != 0 {
		t.Fatalf("a call that never rang here took down %v", spy.withdrawn)
	}

	ended, _ := json.Marshal(map[string]any{"type": "call.ring_ended", "payload": map[string]any{"call": "call-1"}})
	bridge.notify("", ended)
	if len(spy.withdrawn) != 1 || spy.withdrawn[0].Room != "room-7" {
		t.Errorf("the ended ring withdrew %v, want the banner for room-7", spy.withdrawn)
	}
}

// A caller with a display name is called by it.
func TestARingCallsTheCallerByTheirName(t *testing.T) {
	bridge, spy := bridgeWith(t, "me@example.test")
	raw, _ := json.Marshal(map[string]any{
		"type": "call.ring", "roomId": "room-7",
		"payload": map[string]any{
			"call": "call-1", "roomId": "room-7", "roomName": "standup", "kind": "channel",
			"from": map[string]any{
				"userId": "u1", "username": "amina", "displayName": "Amina Juma", "address": "amina@example.test",
			},
		},
	})
	bridge.notify("", raw)

	if spy.count() != 1 || spy.shown[0].title != "Amina Juma is calling" {
		t.Errorf("the ring's banner reads %+v", spy.shown)
	}
}

// An invitation into a merged call names who invites, and nothing of the
// conversation the call belongs to.
func TestAConferenceInvitationIsAnnounced(t *testing.T) {
	bridge, spy := bridgeWith(t, "me@example.test")
	raw, _ := json.Marshal(map[string]any{
		"type": "call.ring",
		"payload": map[string]any{
			"call": "call-2", "roomId": "room-9", "kind": "conference", "conference": true,
			"from": map[string]any{"userId": "u1", "username": "amina", "address": "amina@example.test"},
		},
	})
	bridge.notify("", raw)
	if spy.count() != 1 || spy.shown[0].body != "Invites you to join a conference call" {
		t.Errorf("the conference invitation's banner reads %+v", spy.shown)
	}
}

// A reminder of an event names it, says when, and leads to the event.
func TestAnEventReminderIsAnnounced(t *testing.T) {
	bridge, spy := bridgeWith(t, "me@example.test")
	raw, _ := json.Marshal(map[string]any{
		"type": "event.reminder", "roomId": "event-3",
		"payload": map[string]any{"event": "event-3", "title": "Go meetup", "minutes": 15},
	})
	bridge.notify("", raw)
	if spy.count() != 1 {
		t.Fatalf("a reminder raised %d banners, want 1", spy.count())
	}
	if shown := spy.shown[0]; shown.title != "Go meetup" || shown.body != "Starts in 15 minutes" || shown.target.Room != "event-3" ||
		shown.target.Who != "me@example.test" {
		t.Errorf("the reminder's banner reads %+v", shown)
	}
}

// With messages kept off the lock screen, a banner says who wrote, not what.
func TestAPrivateBannerKeepsTheWordsBack(t *testing.T) {
	bridge, spy := bridgeWith(t, "me@example.test")
	hide(bridge.service, "me@example.test", true)
	bridge.notify("", messageFrame("someone@example.test", "the launch date is 3 March", nil))

	if spy.count() != 1 || spy.shown[0].body != "New message" {
		t.Errorf("the private banner reads %+v", spy.shown)
	}

	hide(bridge.service, "me@example.test", false)
	bridge.notify("", messageFrame("someone@example.test", "the launch date is 3 March", nil))
	if spy.shown[1].body != "the launch date is 3 March" {
		t.Errorf("the banner after turning it off reads %q", spy.shown[1].body)
	}
}

// Banners speak the interface's language once the webview gives the words.
func TestBannersUseTheWordsTheyAreGiven(t *testing.T) {
	bridge, spy := bridgeWith(t, "me@example.test")
	bridge.service.UseBannerWords(BannerWords{Calling: "{name} anapiga simu", InChannel: "Katika #{room}"})
	raw, _ := json.Marshal(map[string]any{
		"type": "call.ring", "roomId": "room-7",
		"payload": map[string]any{
			"call": "call-1", "roomId": "room-7", "roomName": "standup", "kind": "channel",
			"from": map[string]any{"userId": "u1", "username": "amina", "address": "amina@example.test"},
		},
	})
	bridge.notify("", raw)
	if shown := spy.shown[0]; shown.title != "amina anapiga simu" || shown.body != "Katika #standup" {
		t.Errorf("the ring's banner reads %+v", shown)
	}
}

// One hour, and one minute, are not plurals.
func TestAReminderCountsInWords(t *testing.T) {
	bridge, _ := bridgeWith(t, "me@example.test")
	for minutes, want := range map[int]string{
		60: "Starts in an hour", 180: "Starts in 3 hours", 1: "Starts in a minute",
		15: "Starts in 15 minutes", 0: "Starting soon", 2000: "Starts tomorrow",
	} {
		if got := bridge.service.startsIn(minutes); got != want {
			t.Errorf("%d minutes reads %q, want %q", minutes, got, want)
		}
	}
}

func changeFrame(kind string, content map[string]any) []byte {
	return messageFrame("someone@example.test", "", func(frame map[string]any) {
		payload, _ := frame["payload"].(map[string]any)
		payload["type"], payload["content"] = kind, content
	})
}

// A banner does not go on saying what somebody has taken back.
func TestAChangedMessageIsToldToWhatShowsIt(t *testing.T) {
	bridge, spy := bridgeWith(t, "me@example.test")
	for _, frame := range [][]byte{
		changeFrame("message.deleted", map[string]any{"redacts": "$1"}),
		changeFrame("message.edited", map[string]any{"replaces": "$2", "body": "**better**"}),
		changeFrame("message.updated", map[string]any{"updates": "$3", "body": "closed", "version": 2}),
		// Only its buttons.
		changeFrame("message.updated", map[string]any{"updates": "$3", "version": 3}),
		changeFrame("message.edited", map[string]any{"body": "of nothing"}),
		changeFrame("message.deleted", nil),
	} {
		bridge.notify("", frame)
	}
	want := []string{"room-1 $1 removed", "room-1 $2: better", "room-1 $3: closed"}
	if !slices.Equal(spy.changed, want) || spy.count() != 0 {
		t.Errorf("it was told %q, and showed %d", spy.changed, spy.count())
	}
}

// The server says who is named. One that does not know to say so sends the words
// alone, and a mention in them counts.
func TestAMentionIsTakenFromTheFrame(t *testing.T) {
	for name, c := range map[string]struct {
		mentions any
		words    string
		want     bool
	}{
		"me":                          {[]string{"juma", "asha"}, "@asha @juma", true},
		"somebody else":               {[]string{"ash", "juma"}, "@ash @juma", false},
		"me, on an older server":      {nil, "Ask **@asha**, or @juma.", true},
		"like me, on an older server": {nil, "@ashas and asha@example.test", false},
		"nobody, on whichever server": {nil, "hello", false},
	} {
		bridge, spy := bridgeWith(t, "Asha@example.test")
		bridge.notify("", messageFrame("someone@example.test", c.words, func(frame map[string]any) {
			if c.mentions != nil {
				payload, _ := frame["payload"].(map[string]any)
				payload["mentions"] = c.mentions
			}
		}))
		if spy.count() != 1 || spy.shown[0].how.Mention != c.want {
			t.Errorf("%s: it showed %+v", name, spy.shown)
		}
	}
}

// A direct conversation has no name of its own, and its address says so.
func TestADirectConversationIsKnownByItsAddress(t *testing.T) {
	for address, want := range map[string]bool{
		"0197a1b2-c3d4-7e5f-8a9b-0c1d2e3f4a5b@example.test": true,
		"general@example.test":                              false,
		"":                                                  false,
	} {
		bridge, spy := bridgeWith(t, "me@example.test")
		bridge.notify("", messageFrame("someone@example.test", "hello", func(frame map[string]any) {
			frame["room"] = address
		}))
		if spy.count() != 1 || spy.shown[0].how.Direct != want {
			t.Errorf("%q: it showed %+v", address, spy.shown)
		}
	}
}
