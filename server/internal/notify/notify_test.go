package notify_test

import (
	"context"
	"testing"
	"time"
	"uuid"

	"github.com/AnoRebel/baraza/server/internal/db/dbgen"
	"github.com/AnoRebel/baraza/server/internal/notify"
)

// told is one thing a person's open desktop was told.
type told struct {
	who    uuid.UUID
	about  notify.Delivery
	reason notify.Reason
}

// desktop stands in for the live connections that asked to be told.
type desktop struct{ told []told }

func (d *desktop) Tell(_ context.Context, userID uuid.UUID, about notify.Delivery, reason notify.Reason) {
	d.told = append(d.told, told{userID, about, reason})
}

// telling is a channel with somebody who writes in it and somebody who may be
// told, by push and on their desktop.
type telling struct {
	queries      *dbgen.Queries
	service      *notify.Service
	desktop      *desktop
	devices      *recorder
	sender, juma person
	room         uuid.UUID
	sequence     int64
}

func newTelling(t *testing.T) *telling {
	t.Helper()
	pool := testPool(t)
	queries := dbgen.New(pool)
	s := &telling{queries: queries, desktop: &desktop{}, devices: &recorder{}}
	s.service = notify.NewService(pool, quietLogger()).WithPush(s.devices).WithTelling(s.desktop)
	s.sender, s.juma = createUser(t, queries, "amina"), createUser(t, queries, "juma")
	s.room = createRoom(t, queries, "general")
	return s
}

func (s *telling) prefers(t *testing.T, preference notify.Preference) {
	t.Helper()
	if err := s.service.SetPreference(t.Context(), s.juma.id, &s.room, preference); err != nil {
		t.Fatal(err)
	}
}

func (s *telling) event(t *testing.T) dbgen.Event {
	t.Helper()
	s.sequence++
	return eventIn(t, s.queries, s.room, s.sender.id, s.sequence)
}

// expect checks how often each of the two has been reached so far, and how many
// notifications are kept.
func (s *telling) expect(t *testing.T, when string, desktop, devices int, kept int64) {
	t.Helper()
	if len(s.desktop.told) != desktop || len(s.devices.reached) != devices {
		t.Errorf("%s: the desktop was told %d times and devices pushed %d, want %d and %d",
			when, len(s.desktop.told), len(s.devices.reached), desktop, devices)
	}
	if count, err := s.service.UnreadCount(t.Context(), s.juma.id); err != nil || count != kept {
		t.Errorf("%s: %d notifications are kept (%v), want %d", when, count, err, kept)
	}
}

func TestADesktopIsToldWhatItsPersonIsToHearOf(t *testing.T) {
	all := notify.Preference{Level: notify.LevelAll}
	for name, each := range map[string]struct {
		body       string
		preference *notify.Preference
		direct     bool
		reply      bool
		follows    bool
		want       notify.Reason
	}{
		"a direct message":                   {body: "habari", direct: true, want: notify.ReasonDirect},
		"a mention":                          {body: "@juma habari", want: notify.ReasonMention},
		"every message, where all are asked": {body: "habari", preference: &all, want: notify.ReasonThread},
		"a reply in a followed thread":       {body: "habari", reply: true, follows: true, want: notify.ReasonReply},
		"a reply in another thread":          {body: "habari", preference: &all, reply: true},
		"an ordinary message":                {body: "habari"},
		"a mention, at none": {
			body: "@juma habari", preference: &notify.Preference{Level: notify.LevelNone}},
		"a direct message, at none": {
			body: "habari", direct: true, preference: &notify.Preference{Level: notify.LevelNone}},
		"a mention, muted": {
			body: "@juma habari", preference: &notify.Preference{Level: notify.LevelAll, Muted: true}},
	} {
		t.Run(name, func(t *testing.T) {
			s := newTelling(t)
			if each.preference != nil {
				s.prefers(t, *each.preference)
			}
			event := s.event(t)
			about := notify.Delivery{Sender: "Amina", Room: "general", HostedElsewhere: true, NoReply: true}
			// The sender is in the conversation too, and is never told.
			if each.reply {
				root := "a-root"
				event.ThreadRootID = &root
				followers := []uuid.UUID{s.sender.id}
				if each.follows {
					followers = append(followers, s.juma.id)
				}
				s.service.ForReplyIn(t.Context(), event, each.body, members(s.sender, s.juma), each.direct, about, followers)
			} else {
				s.service.ForMessageIn(t.Context(), event, each.body, members(s.sender, s.juma), each.direct, about)
			}

			if each.want == "" {
				s.expect(t, name, 0, 0, 0)
				return
			}
			s.expect(t, name, 1, 1, 1)
			if len(s.desktop.told) != 1 {
				return
			}
			got := s.desktop.told[0]
			if got.who != s.juma.id || got.reason != each.want {
				t.Errorf("told %v for %q, want juma for %q", got.who, got.reason, each.want)
			}
			if got.about != s.devices.last {
				t.Errorf("the desktop was told %+v, and devices %+v", got.about, s.devices.last)
			}
		})
	}
}

// Somebody whose status says not to interrupt, or who chose a summary, is not
// interrupted on their desktop either.
func TestADesktopIsNotToldWhatSomebodyAskedNotToHear(t *testing.T) {
	s := newTelling(t)
	s.service.WithSuppression(nil, silencing{quiet: map[uuid.UUID]bool{s.juma.id: true}})
	s.service.ForMessageIn(t.Context(), s.event(t), "@juma habari", members(s.juma), false, notify.Delivery{})
	s.expect(t, "silenced", 0, 0, 0)

	s.service.WithSuppression(nil, nil).WithDigests(func(context.Context, uuid.UUID) bool { return true })
	s.service.ForMessageIn(t.Context(), s.event(t), "@juma habari", members(s.juma), false, notify.Delivery{})
	s.expect(t, "with a summary", 0, 0, 1)
}

// The window that gathers a burst into one push holds nothing back from a
// desktop, which gathers by itself. One message is still told of once.
func TestADesktopIsToldOfEachMessageInABurstOnce(t *testing.T) {
	s := newTelling(t)
	s.service.WithBatching(func(context.Context) time.Duration { return time.Minute })
	first := s.event(t)
	for _, event := range []dbgen.Event{first, s.event(t), s.event(t), first} {
		s.service.ForMessageIn(t.Context(), event, "@juma habari", members(s.juma), false, notify.Delivery{})
	}
	s.expect(t, "three messages, one of them twice", 3, 1, 3)
}

// slowPush stands in for a push service that holds up whoever delivers to it.
type slowPush struct {
	recorder
	hold func()
}

func (p *slowPush) Deliver(ctx context.Context, userID uuid.UUID, about notify.Delivery) {
	p.recorder.Deliver(ctx, userID, about)
	if hold := p.hold; hold != nil {
		p.hold = nil
		hold()
	}
}

// Nobody's notification, nor their desktop, waits for the push to somebody else.
func TestEverybodyIsToldBeforeAnybodyIsPushed(t *testing.T) {
	s := newTelling(t)
	neema := createUser(t, s.queries, "neema")
	ctx, timeIsUp := context.WithCancel(t.Context())
	defer timeIsUp()
	// It takes all the time there is.
	push := &slowPush{hold: timeIsUp}
	s.service.WithPush(push)
	s.service.ForMessageIn(ctx, s.event(t), "@juma @neema habari", members(s.juma, neema), false, notify.Delivery{})

	if len(push.reached) == 0 || push.reached[0] != s.juma.id {
		t.Fatalf("pushed to %v, want juma first", push.reached)
	}
	if len(s.desktop.told) != 2 || s.desktop.told[1].who != neema.id {
		t.Errorf("told were %+v, want neema as well", s.desktop.told)
	}
	if count, err := s.service.UnreadCount(t.Context(), neema.id); err != nil || count != 1 {
		t.Errorf("neema has %d notifications (%v), want 1", count, err)
	}
}

/*
Of a burst, the first message is pushed, though the next is sent before its push
has gone out: each is held back for one that was there before it, and never for
one that came after. Whoever is named hears of that as well.
*/
func TestABurstIsPushedOnceThoughThePushIsSlow(t *testing.T) {
	for body, want := range map[string]int{"habari": 1, "@neema habari": 2} {
		s := newTelling(t)
		s.service.WithBatching(func(context.Context) time.Duration { return time.Minute })
		neema := createUser(t, s.queries, "neema")
		all := notify.Preference{Level: notify.LevelAll}
		s.prefers(t, all)
		if err := s.service.SetPreference(t.Context(), neema.id, &s.room, all); err != nil {
			t.Fatal(err)
		}
		push := &slowPush{}
		s.service.WithPush(push)
		second := s.event(t)
		push.hold = func() {
			s.service.ForMessageIn(t.Context(), second, body, members(s.juma, neema), false, notify.Delivery{})
		}
		s.service.ForMessageIn(t.Context(), s.event(t), "habari", members(s.juma, neema), false, notify.Delivery{})

		pushed := map[uuid.UUID]int{}
		for _, who := range push.reached {
			pushed[who]++
		}
		if pushed[s.juma.id] != 1 || pushed[neema.id] != want {
			t.Errorf("%q: juma was pushed %d times and neema %d, want 1 and %d", body, pushed[s.juma.id], pushed[neema.id], want)
		}
	}
}

/*
A channel in front shows its own messages, but not the replies in its threads:
the desktop hears of those and decides, and nothing is pushed or kept.
*/
func TestAReplyBesideAWatchedChannelIsToldAndNotPushed(t *testing.T) {
	s := newTelling(t)
	inFront := watching{rooms: map[uuid.UUID]uuid.UUID{s.juma.id: s.room}}
	s.service.WithSuppression(inFront, nil)
	reply := func(body string) {
		event := s.event(t)
		root := "a-root"
		event.ThreadRootID = &root
		s.service.ForReplyIn(t.Context(), event, body, members(s.juma), false, notify.Delivery{}, []uuid.UUID{s.juma.id})
	}

	s.service.ForMessageIn(t.Context(), s.event(t), "@juma habari", members(s.juma), false, notify.Delivery{})
	s.expect(t, "a message in front", 0, 0, 0)

	reply("habari")
	s.expect(t, "a reply beside it", 1, 0, 0)
	if len(s.desktop.told) == 1 && s.desktop.told[0].about.ThreadRoot != "a-root" {
		t.Errorf("told of thread %q, want a-root", s.desktop.told[0].about.ThreadRoot)
	}

	s.service.WithSuppression(inFront, silencing{quiet: map[uuid.UUID]bool{s.juma.id: true}})
	reply("silenced")
	s.service.WithSuppression(inFront, nil).WithDigests(func(context.Context, uuid.UUID) bool { return true })
	reply("with a summary")
	s.expect(t, "replies nobody asked to be told of", 1, 0, 0)
}

// Whether push has keys has nothing to do with an open desktop.
func TestADesktopIsToldWithoutPush(t *testing.T) {
	s := newTelling(t)
	s.service.WithPush(nil)
	s.service.ForMessageIn(t.Context(), s.event(t), "@juma habari", members(s.juma), false, notify.Delivery{})
	s.expect(t, "without push", 1, 0, 1)
}

func TestWordsSaysWhatAMessageSays(t *testing.T) {
	for content, want := range map[string]string{
		`{"body":"**Habari**\nya asubuhi"}`:                                      "Habari\nya asubuhi",
		`{"body":" ","attachments":[{"filename":"a.png"},{"filename":"b.pdf"}]}`: "📎 a.png, b.pdf",
		`{"body":"tazama","attachments":[{"filename":"a.png"}]}`:                 "tazama",
		`{}`: "",
	} {
		if got := notify.Words([]byte(content)); got != want {
			t.Errorf("%s reads %q, want %q", content, got, want)
		}
	}
}

/*
What was missed is told by conversation, and by what somebody chose as it is told
rather than as it was raised.
*/
func TestWhatWasMissedIsByWhatSomebodyChoosesNow(t *testing.T) {
	s := newTelling(t)
	before := time.Now().Add(-time.Minute)
	var sent []string
	for range 7 {
		event := s.event(t)
		sent = append(sent, event.ID)
		s.service.ForMessageIn(t.Context(), event, "@juma habari", members(s.juma), false, notify.Delivery{})
	}
	s.service.About(t.Context(), s.juma.id, s.sender.id, "amina@here", s.room, sent[6], notify.ReasonReaction, "👍")
	missed := func(when string, want int) []notify.Missed {
		t.Helper()
		got, err := s.service.MissedSince(t.Context(), s.juma.id, before)
		if err != nil || len(got) != want {
			t.Errorf("%s: missed were %+v (%v), want %d", when, got, err, want)
		}
		return got
	}

	if got := missed("as it was", 1); len(got) == 1 {
		in := got[0]
		if in.RoomID != s.room || in.Count != 7 || len(in.Messages) != 5 ||
			in.Messages[0] != (notify.MissedMessage{EventID: sent[6], Reason: notify.ReasonMention}) || in.Messages[4].EventID != sent[2] {
			t.Errorf("missed were %+v, want the last five of seven, newest first", in)
		}
	}
	for preference, want := range map[notify.Preference]bool{
		{Level: notify.LevelAll, Muted: true}: false,
		{Level: notify.LevelNone}:             false,
		{Level: notify.LevelMentions}:         true,
	} {
		s.prefers(t, preference)
		if got := s.service.WantsAny(t.Context(), s.juma.id, s.room); got != want {
			t.Errorf("with %+v they want any: %v, want %v", preference, got, want)
		}
	}
	s.service.WithSuppression(nil, silencing{quiet: map[uuid.UUID]bool{s.juma.id: true}})
	missed("silenced", 0)
	s.service.WithSuppression(nil, nil).WithDigests(func(context.Context, uuid.UUID) bool { return true })
	missed("with a summary", 0)
}
