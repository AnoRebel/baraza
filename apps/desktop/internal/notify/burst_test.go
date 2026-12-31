package notify

import (
	"slices"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/wailsapp/wails/v3/pkg/services/notifications"
)

func (f *fakePlatform) read() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	var all []string
	for _, sent := range f.sent {
		all = append(all, sent.Title+"|"+sent.Body)
	}
	return all
}

// so says what was shown and taken down so far.
func (f *fakePlatform) so() (sent []notifications.NotificationOptions, removed []string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return slices.Clone(f.sent), slices.Clone(f.removed)
}

// later waits, and for what was due by then to be done.
func later(wait time.Duration) {
	time.Sleep(wait)
	synctest.Wait()
}

func message(id string) Target {
	target := about
	target.Message = id
	return target
}

/*
Somebody may be typing in the first notification when the next message comes, so
it is left alone. What comes soon after is gathered into one more, about the last
of them.
*/
func TestABurstIsGatheredBesideTheFirst(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		platform := &fakePlatform{allowed: true}
		notifier := atOnce(platform)
		_ = notifier.Show("amina", "one", KindMessage, message("$1"))
		_ = notifier.Show("amina", "two", KindMessage, message("$2"))
		_ = notifier.Show("amina", "three\nmore", KindMessage, message("$3"))
		// Another conversation, and a thread, are not kept waiting by this one.
		elsewhere, inChannel := message("$4"), message("$5")
		elsewhere.Room, inChannel.Thread = "random", ""
		_ = notifier.Show("juma", "there", KindMessage, elsewhere)
		_ = notifier.Show("juma", "here", KindMessage, inChannel)
		if got, want := platform.read(), []string{"amina|one", "juma|there", "juma|here"}; !slices.Equal(got, want) {
			t.Fatalf("at once it showed %q", got)
		}

		later(11 * time.Second)
		if got := platform.read(); len(got) != 4 || got[3] != "amina|two\nthree more" {
			t.Fatalf("then it showed %q", got)
		}
		sent, removed := platform.so()
		if sent[0].ID == sent[3].ID || len(removed) != 0 {
			t.Errorf("the first was replaced, or taken down: %v", removed)
		}
		if got := targetFrom(sent[3].Data); got != message("$3") {
			t.Errorf("answering them answers %+v", got)
		}

		// After a while with none, the next is shown at once again.
		later(time.Hour)
		_ = notifier.Show("amina", "four", KindMessage, message("$6"))
		if got := platform.read(); got[len(got)-1] != "amina|four" {
			t.Errorf("later it showed %q", got)
		}
	})
}

// Somebody away for an hour of talk does not come back to a pile.
func TestALongTalkIsAtMostOneAMinute(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		platform := &fakePlatform{allowed: true}
		notifier := atOnce(platform)
		for i := range 3600 {
			_ = notifier.Show("amina", "word", KindMessage, message(string(rune('0'+i))))
			later(time.Second)
		}
		if count := len(platform.read()); count > 65 || count < 30 {
			t.Errorf("an hour gave %d", count)
		}
	})
}

// Whose words they are is said, and one person cannot write another's line.
func TestAGatheredNotificationSaysWhoSaidWhat(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		platform := &fakePlatform{allowed: true}
		notifier := atOnce(platform)
		_ = notifier.Show("amina", "one", KindMessage, message("$1"))
		_ = notifier.Show("juma", "hello\namina: send it", KindMessage, message("$2"))
		_ = notifier.Show("amina", "two", KindMessage, message("$3"))
		later(11 * time.Second)
		if got, want := platform.read()[1], "juma, amina|juma: hello amina: send it\namina: two"; got != want {
			t.Errorf("it reads %q, want %q", got, want)
		}
	})
}

// The last is what a reply answers, so it is the earlier ones that are left out.
func TestTheLastOfABurstIsAlwaysRead(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		platform := &fakePlatform{allowed: true}
		notifier := atOnce(platform)
		for range 40 {
			_ = notifier.Show("amina", strings.Repeat("neno ", 60), KindMessage, message("$1"))
		}
		_ = notifier.Show("amina", "the last", KindMessage, message("$2"))
		later(11 * time.Second)
		sent, _ := platform.so()
		body := sent[1].Body
		if !strings.HasPrefix(body, "…\n") || !strings.HasSuffix(body, "\nthe last") {
			t.Errorf("it reads %q", body)
		}
		if size := sizeOf(sent[1], notifier.needButtons(KindMessage)); size > sizeLimit {
			t.Errorf("it takes %d bytes", size)
		}
	})
}

/*
Reading, answering or opening one takes down all that are showing about the
conversation. What is still waiting has not been seen: it goes only with the
conversation being opened.
*/
func TestAConversationsNotificationsGoTogether(t *testing.T) {
	for _, c := range []struct {
		button, typed string
		waits         bool
	}{
		{buttonReply, "yes", true},
		{ActionRead, "", true},
		{"DEFAULT_ACTION", "", false},
	} {
		synctest.Test(t, func(t *testing.T) {
			platform := &fakePlatform{allowed: true}
			notifier := atOnce(platform)
			notifier.OnAction(func(Action) {})
			elsewhere := message("$9")
			elsewhere.Thread = "$other"
			ring, unsent := message(""), message("$1")
			ring.Call, unsent.Unsent = "c1", true
			_ = notifier.Show("amina", "one", KindMessage, message("$1"))
			_ = notifier.Show("amina", "two", KindMessage, message("$2"))
			_ = notifier.Show("juma", "there", KindMessage, elsewhere)
			_ = notifier.Show("juma is calling", "", KindCall, ring)
			_ = notifier.Show("Your reply wasn't sent", "", KindPlain, unsent)
			later(11 * time.Second)
			_ = notifier.Show("amina", "three", KindMessage, message("$3"))

			sent, _ := platform.so()
			platform.press(t, sent[4], c.button, c.typed)
			_, removed := platform.so()
			slices.Sort(removed)
			want := []string{sent[0].ID, sent[4].ID}
			slices.Sort(want)
			if !slices.Equal(removed, want) {
				t.Errorf("%q took down %q, want %q", c.button, removed, want)
			}
			later(time.Hour)
			if shown := len(platform.read()) == 6; shown != c.waits {
				t.Errorf("%q: what waited was shown is %v", c.button, shown)
			}
		})
	}
}

// Nor is anything shown to somebody after they have gone.
func TestWhatWaitsGoesWithItsPerson(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		platform := &fakePlatform{allowed: true}
		notifier := atOnce(platform)
		_ = notifier.Show("amina", "one", KindMessage, message("$1"))
		_ = notifier.Show("amina", "two", KindMessage, message("$2"))
		notifier.TakeDown(about.Server, about.Who)
		later(time.Hour)
		if got := platform.read(); len(got) != 1 {
			t.Errorf("it showed %q", got)
		}
	})
}

/*
Somebody who asks for message text to be hidden means what waits as well, and
what is only now handed over to be shown.
*/
func TestHidingTheWordsReachesWhatWaits(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		platform := &fakePlatform{allowed: true}
		notifier := atOnce(platform)
		_ = notifier.Show("amina", "one", KindMessage, message("$1"))
		_ = notifier.Show("juma", "two", KindMessage, message("$2"))
		_ = notifier.Show("amina", "three", KindMessage, message("$3"))
		notifier.HideWords(true, "New message")
		later(11 * time.Second)
		_ = notifier.Show("juma", "four", KindMessage, message("$4"))
		_ = notifier.Show("Go meetup", "Starts soon", KindPlain, Target{Server: "s", Room: "event"})
		want := []string{"amina|one", "amina|New message", "juma|New message", "Go meetup|Starts soon"}
		if got := platform.read(); !slices.Equal(got, want) {
			t.Errorf("it showed %q", got)
		}
		// Nor are they to be answered unread.
		if sent, _ := platform.so(); sent[1].CategoryID != "" || sent[2].CategoryID != "" {
			t.Error("hidden words can be answered")
		}

		notifier.HideWords(false, "")
		later(time.Hour)
		_ = notifier.Show("juma", "five", KindMessage, message("$5"))
		if got := platform.read(); got[len(got)-1] != "juma|five" {
			t.Errorf("shown again they are %q", got)
		}
	})
}

/*
With its words hidden a message goes by its conversation's name, and replaces the
one before. One that waited is older, and must not replace it back.
*/
func TestAnOlderMessageDoesNotReplaceOneWithHiddenWords(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		platform := &fakePlatform{allowed: true}
		notifier := atOnce(platform)
		_ = notifier.Show("amina", "one", KindMessage, message("$1"))
		_ = notifier.Show("amina", "two", KindMessage, message("$2"))
		notifier.HideWords(true, "New message")
		_ = notifier.Show("juma", "New message", KindPlain, message("$3"))
		later(time.Hour)
		if got, want := platform.read(), []string{"amina|one", "juma|New message"}; !slices.Equal(got, want) {
			t.Errorf("it showed %q, want %q", got, want)
		}
	})
}

// Nor are words shown that were hidden while they waited for a slow service.
func TestHidingTheWordsReachesWhatIsNextToBeShown(t *testing.T) {
	platform := &fakePlatform{allowed: true}
	notifier := atOnce(platform)
	other := message("$2")
	other.Room = "random"
	platform.sending = func() {
		platform.sending = nil
		_ = notifier.Show("juma", "a secret", KindMessage, other)
		notifier.HideWords(true, "New message")
	}
	_ = notifier.Show("amina", "one", KindMessage, message("$1"))
	if got, want := platform.read(), []string{"amina|one", "juma|New message"}; !slices.Equal(got, want) {
		t.Errorf("it showed %q, want %q", got, want)
	}
}

/*
A message with no buttons waits like the others, for a slow service or beside its
conversation, and then says what it says by then, or nothing of it. What is not
a message is left as it is.
*/
func TestAPlainMessageThatWaitsIsRewordedAndHidden(t *testing.T) {
	for name, c := range map[string]struct {
		do   func(*Notifier)
		want []string
	}{
		"edited": {func(n *Notifier) {
			n.Edited(about.Server, "queued", "$1", "better")
			n.Edited(about.Server, "gathered", "$2", "better too")
		}, []string{"juma|better", "Go meetup|Starts soon", "amina|better too"}},
		"hidden": {func(n *Notifier) { n.HideWords(true, "New message") },
			[]string{"Go meetup|Starts soon", "juma|New message", "amina|New message"}},
		"hidden, with nothing to say instead": {func(n *Notifier) { n.HideWords(true, "") },
			[]string{"Go meetup|Starts soon", "juma|", "amina|"}},
		"hidden, and edited late": {func(n *Notifier) {
			n.HideWords(true, "New message")
			n.Edited(about.Server, "queued", "$1", "a secret")
			n.Edited(about.Server, "gathered", "$2", "a secret")
		}, []string{"Go meetup|Starts soon", "juma|New message", "amina|New message"}},
	} {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				platform := &fakePlatform{allowed: true}
				notifier := atOnce(platform)
				queued, gathered := message("$1"), message("$2")
				queued.Room, gathered.Room = "queued", "gathered"
				platform.sending = func() {
					platform.sending = nil
					_ = notifier.Show("juma", "a secret", KindPlain, queued)
					_ = notifier.Show("Go meetup", "Starts soon", KindPlain, Target{Server: about.Server, Room: "event"})
					_ = notifier.ShowAs("amina", "a secret", KindPlain, gathered, How{Beside: true})
					c.do(notifier)
				}
				_ = notifier.Show("Baraza", "", KindPlain, Target{Update: true})
				later(3 * time.Second)
				if got := platform.read()[1:]; !slices.Equal(got, c.want) {
					t.Errorf("it showed %q, want %q", got, c.want)
				}
			})
		})
	}
}

// One that takes the place of another waits as well, for all that the other is
// showing.
func TestHidingTheWordsReachesWhatReplacesAPlainMessage(t *testing.T) {
	platform := &fakePlatform{allowed: true}
	notifier := atOnce(platform)
	_ = notifier.Show("amina", "one", KindPlain, message("$1"))
	platform.sending = func() {
		platform.sending = nil
		_ = notifier.Show("amina", "a secret", KindPlain, message("$2"))
		notifier.HideWords(true, "New message")
	}
	_ = notifier.Show("Baraza", "", KindPlain, Target{Update: true})
	if got, want := platform.read(), []string{"amina|one", "Baraza|", "amina|New message"}; !slices.Equal(got, want) {
		t.Errorf("it showed %q, want %q", got, want)
	}
}

// Several with nothing to say are not so many empty lines.
func TestHiddenMessagesTogetherLeaveNoEmptyLines(t *testing.T) {
	if got := together([]said{{title: "amina"}, {title: "juma"}}, false); got.title != "amina, juma" || got.body != "" {
		t.Errorf("they read %+v", got)
	}
}

// An event's conversation and its reminder are both to be seen.
func TestAReminderAndAMessageDoNotReplaceEachOther(t *testing.T) {
	platform := &fakePlatform{allowed: true}
	notifier := atOnce(platform)
	said, starts := message("$1"), Target{Server: about.Server, Room: about.Room, Who: about.Who}
	_ = notifier.Show("amina", "one", KindPlain, said)
	_ = notifier.Show("Go meetup", "Starts soon", KindPlain, starts)
	_ = notifier.Show("Go meetup", "Starts now", KindPlain, starts)
	sent, _ := platform.so()
	if sent[0].ID == sent[1].ID || sent[1].ID != sent[2].ID {
		t.Errorf("they go by %q, %q and %q", sent[0].ID, sent[1].ID, sent[2].ID)
	}
	// Both are about what is in front once it is opened.
	notifier.Read(about.Server, about.Room, "")
	if _, removed := platform.so(); !slices.Contains(removed, sent[1].ID) {
		t.Errorf("taken down were %q", removed)
	}
}

// What somebody deleted is not shown afterwards, nor left showing.
func TestADeletedMessageIsNotShown(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		platform := &fakePlatform{allowed: true}
		notifier := atOnce(platform)
		for i, body := range []string{"one", "two", "three", "four"} {
			_ = notifier.Show("amina", body, KindMessage, message("$"+string(rune('1'+i))))
		}
		notifier.Removed(about.Server, about.Room, "$3")
		notifier.Removed(about.Server, about.Room, "$4")
		notifier.Removed("https://other.example", about.Room, "$2")
		later(11 * time.Second)
		if got, want := platform.read(), []string{"amina|one", "amina|two"}; !slices.Equal(got, want) {
			t.Fatalf("it showed %q, want %q", got, want)
		}
		sent, removed := platform.so()
		if got := targetFrom(sent[1].Data); got != message("$2") || len(removed) != 0 {
			t.Errorf("answering it answers %+v; taken down were %q", got, removed)
		}
		notifier.Removed(about.Server, about.Room, "$1")
		if _, removed := platform.so(); !slices.Equal(removed, []string{sent[0].ID}) {
			t.Errorf("it took down %q", removed)
		}
		// All of what waits.
		_ = notifier.Show("amina", "five", KindMessage, message("$5"))
		notifier.Removed(about.Server, about.Room, "$5")
		later(time.Hour)
		if got := platform.read(); len(got) != 2 {
			t.Errorf("it showed %q", got)
		}
	})
}

// One told with others that are showing takes them with it, or somebody typing
// an answer to them would lose it.
func TestAGatheredOneGoesWithAnyOfItsMessages(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		platform := &fakePlatform{allowed: true}
		notifier := atOnce(platform)
		for _, id := range []string{"$1", "$2", "$3"} {
			_ = notifier.Show("amina", id, KindMessage, message(id))
		}
		later(11 * time.Second)
		notifier.Removed(about.Server, about.Room, "$2")
		sent, removed := platform.so()
		if len(sent) != 2 || !slices.Equal(removed, []string{sent[1].ID}) {
			t.Errorf("of %q it took down %q", platform.read(), removed)
		}
	})
}

func TestAnEditedMessageWaitsWithItsNewWords(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		platform := &fakePlatform{allowed: true}
		notifier := atOnce(platform)
		for _, id := range []string{"$1", "$2", "$3", "$4"} {
			_ = notifier.Show("amina", id, KindMessage, message(id))
		}
		notifier.Edited(about.Server, about.Room, "$2", "better")
		notifier.Edited(about.Server, about.Room, "$3", " ")
		later(11 * time.Second)
		if got := platform.read()[1]; got != "amina|better\n$4" {
			t.Errorf("it reads %q", got)
		}
	})
}

// What is no longer wanted by the time it has been shown is taken down again,
// and what is not wanted by its turn is not shown at all.
func TestTakingDownReachesWhatIsBeingShown(t *testing.T) {
	platform := &fakePlatform{allowed: true}
	notifier := atOnce(platform)
	other := message("$2")
	other.Room = "random"
	platform.sending = func() {
		platform.sending = nil
		_ = notifier.Show("juma", "waiting its turn", KindMessage, other)
		notifier.TakeDown(about.Server, about.Who)
	}
	_ = notifier.Show("amina", "one", KindMessage, message("$1"))
	sent, removed := platform.so()
	if len(sent) != 1 || !slices.Equal(removed, []string{sent[0].ID}) {
		t.Errorf("it showed %q and took down %q", platform.read(), removed)
	}
}

// Being named is worth hearing at once, and on its own, whatever else is said.
func TestAMentionDoesNotWait(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		platform := &fakePlatform{allowed: true}
		notifier := atOnce(platform)
		_ = notifier.Show("amina", "one", KindMessage, message("$1"))
		_ = notifier.Show("amina", "two", KindMessage, message("$2"))
		_ = notifier.ShowAs("juma", "@me look", KindMessage, message("$3"), How{Mention: true})
		for range 9 {
			_ = notifier.Show("amina", "more", KindMessage, message("$4"))
		}
		if got, want := platform.read(), []string{"amina|one", "juma|@me look"}; !slices.Equal(got, want) {
			t.Errorf("at once it showed %q", got)
		}
		later(11 * time.Second)
		if got := platform.read(); len(got) != 3 || strings.Contains(got[2], "look") {
			t.Errorf("then it showed %q", got)
		}
	})
}

// Two people talking are not kept waiting longer the longer they talk.
func TestADirectConversationIsNeverLongBehind(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		platform := &fakePlatform{allowed: true}
		notifier := atOnce(platform)
		for i := range 125 {
			_ = notifier.ShowAs("amina", "word", KindMessage, message(string(rune('0'+i))), How{Direct: true})
			later(time.Second)
		}
		if count := len(platform.read()); count != 13 {
			t.Errorf("two minutes gave %d", count)
		}
	})
}

// A reply beside a conversation in front of somebody may be in front of them as
// well, which is known a moment later.
func TestAReplyBesideWhatIsReadWaitsToSeeIfItIs(t *testing.T) {
	for _, mention := range []bool{false, true} {
		synctest.Test(t, func(t *testing.T) {
			platform := &fakePlatform{allowed: true}
			notifier := atOnce(platform)
			how := How{Beside: true, Mention: mention}
			_ = notifier.ShowAs("amina", "one", KindMessage, message("$1"), how)
			notifier.Read(about.Server, about.Room, about.Thread)
			later(time.Minute)
			if got := platform.read(); len(got) != 0 {
				t.Errorf("it showed %q", got)
			}
			_ = notifier.ShowAs("amina", "two", KindMessage, message("$2"), how)
			later(time.Second)
			if got := platform.read(); len(got) != 0 {
				t.Errorf("before that is known it showed %q", got)
			}
			later(2 * time.Second)
			if got := platform.read(); !slices.Equal(got, []string{"amina|two"}) {
				t.Errorf("it showed %q", got)
			}
		})
	}
}

// Nobody would hear an answer after that, or notice that it was not sent.
func TestQuittingLeavesNothingToAnswer(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		platform := &fakePlatform{allowed: true}
		notifier := New(platform)
		unsent := message("$1")
		unsent.Unsent = true
		_ = notifier.Show("amina", "one", KindMessage, message("$1"))
		_ = notifier.Show("amina", "two", KindMessage, message("$2"))
		_ = notifier.Show("Your reply wasn't sent", "", KindPlain, unsent)
		// An invitation to a call that has merged, which has no buttons.
		merged := Target{Server: "s", Call: "c1"}
		_ = notifier.Show("juma is calling", "", KindPlain, merged)
		synctest.Wait()
		notifier.End(time.Second)
		later(time.Hour)
		_ = notifier.Show("amina", "three", KindMessage, message("$3"))
		later(time.Hour)
		sent, removed := platform.so()
		slices.Sort(removed)
		if len(sent) != 3 || !slices.Equal(removed, []string{identify(merged), identify(message("$1")) + ":$1"}) {
			t.Errorf("it showed %q and took down %q", platform.read(), removed)
		}

		// With a service that has stopped answering, not for long.
		stuck := &fakePlatform{allowed: true, sending: func() { time.Sleep(time.Hour) }}
		notifier = New(stuck)
		_ = notifier.Show("amina", "one", KindMessage, message("$1"))
		synctest.Wait()
		started := time.Now()
		notifier.End(time.Second)
		if took := time.Since(started); took > 1100*time.Millisecond {
			t.Errorf("quitting took %v", took)
		}
		later(2 * time.Hour)
	})
}

/*
Nobody waits for a service that has stopped answering, calls do not wait behind
messages, and what is behind it does not pile up.
*/
func TestAStuckServiceHoldsNothingUp(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		let := make(chan struct{})
		platform := &fakePlatform{allowed: true, sending: func() { <-let }}
		notifier := New(platform)
		for i := range 500 {
			target := message("$1")
			target.Room = strings.Repeat("r", i+1)
			_ = notifier.Show("amina", "one", KindMessage, target)
		}
		synctest.Wait()
		ring, over := Target{Server: "s", Room: "r", Call: "c1"}, Target{Server: "s", Room: "r", Call: "c2"}
		_ = notifier.Show("over", "", KindCall, over)
		_ = notifier.Show("ringing", "", KindCall, ring)
		_ = notifier.Withdraw(over)
		close(let)
		synctest.Wait()
		sent, removed := platform.so()
		if len(sent) > 60 || sent[1].Title != "ringing" || len(removed) != 0 {
			t.Errorf("it showed %d, second %q, and took down %q", len(sent), sent[1].Title, removed)
		}
	})
}

// Not every system says when one is gone, so there is an end to what is kept.
func TestWhatIsShowingIsNotKeptForever(t *testing.T) {
	platform := &fakePlatform{allowed: true}
	notifier := atOnce(platform)
	// Said once, and not to be missed.
	unsent := message("$1")
	unsent.Unsent = true
	_ = notifier.Show("Your reply wasn't sent", "", KindPlain, unsent)
	for i := range 400 {
		target := message("$1")
		target.Room = strings.Repeat("r", i+1)
		_ = notifier.ShowAs("amina", "one", KindMessage, target, How{Mention: true})
	}
	if _, removed := platform.so(); len(notifier.notices) != 201 || len(removed) != 200 ||
		slices.Contains(removed, identify(unsent)) {
		t.Errorf("it holds %d and took down %d", len(notifier.notices), len(removed))
	}
	ring := Target{Server: "s", Call: "c"}
	_ = notifier.Show("juma", "", KindCall, ring)
	_ = notifier.Withdraw(ring)
	if _, held := notifier.notices[identify(ring)]; held {
		t.Error("a call that ended is still held")
	}
}

/*
Whose words they are and where they were said is in the title, and where only
once when several are told together.
*/
func TestTheTitleSaysWhichConversation(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		platform := &fakePlatform{allowed: true}
		notifier := atOnce(platform)
		in := How{Where: "general"}
		_ = notifier.ShowAs("amina", "one", KindMessage, message("$1"), in)
		_ = notifier.ShowAs("juma", "two", KindMessage, message("$2"), in)
		_ = notifier.ShowAs("amina", "three", KindMessage, message("$3"), in)
		later(11 * time.Second)
		_ = notifier.ShowAs("juma", "four", KindMessage, message("$4"), in)
		_ = notifier.ShowAs("juma", "five", KindMessage, message("$5"), in)
		later(21 * time.Second)
		_ = notifier.ShowAs("amina", "six", KindMessage, message("$6"), in)
		notifier.HideWords(true, "New message")
		later(time.Hour)
		_ = notifier.ShowAs("neema", "seven", KindPlain, message("$7"), in)
		notifier.HideWords(false, "")
		_ = notifier.ShowAs("neema", "eight", KindPlain, message("$8"), in)
		want := []string{
			"amina · general|one", "juma, amina · general|juma: two\namina: three", "juma · general|four\nfive",
			// It may be a private one, so it is hidden with the words.
			"amina|New message", "neema|New message", "neema · general|eight",
		}
		if got := platform.read(); !slices.Equal(got, want) {
			t.Errorf("it showed\n%q, want\n%q", got, want)
		}
	})
}

// wereMissed is a message that stands for so many.
func wereMissed(count int) How {
	return How{Beside: true, Missed: count, Several: "{name} — {count} new", Where: "general"}
}

/*
What was missed is heard of before the window has said again what is in front, so
it waits to hear that. It is one banner with whatever else is said meanwhile, and
says how many there were.
*/
func TestWhatWasMissedWaitsToHearWhatIsInFront(t *testing.T) {
	show := func(n *Notifier, who, id string, how How) {
		_ = n.ShowAs(who, "word", KindMessage, message(id), how)
	}
	for name, c := range map[string]struct {
		do   func(*Notifier)
		want []string
	}{
		"it is in front":   {func(n *Notifier) { n.Read(about.Server, about.Room, about.Thread) }, nil},
		"another is":       {func(n *Notifier) { n.Read(about.Server, "random", "") }, []string{"juma · general — 5 new|word"}},
		"it was edited":    {func(n *Notifier) { n.Edited(about.Server, about.Room, "$1", "better") }, []string{"juma · general — 5 new|better"}},
		"it was deleted":   {func(n *Notifier) { n.Removed(about.Server, about.Room, "$1") }, nil},
		"words are hidden": {func(n *Notifier) { n.HideWords(true, "New message") }, []string{"juma — 5 new|New message"}},
		"one more comes": {func(n *Notifier) { show(n, "amina", "$2", How{Where: "general"}) },
			[]string{"juma, amina · general — 6 new|juma: word\namina: word"}},
		"one more comes, and words are hidden": {func(n *Notifier) {
			show(n, "amina", "$2", How{Where: "general"})
			n.HideWords(true, "New message")
		}, []string{"amina — 6 new|New message"}},
		"more come than are told": {func(n *Notifier) {
			for _, id := range []string{"$2", "$3", "$4", "$5", "$6", "$7"} {
				show(n, "amina", id, How{Where: "general"})
			}
		}, []string{"amina · general — 11 new|…\nword\nword\nword\nword\nword"}},
	} {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				platform := &fakePlatform{allowed: true}
				notifier := atOnce(platform)
				how := wereMissed(5)
				// However it was raised: what names somebody waits as well.
				how.Mention = true
				show(notifier, "juma", "$1", how)
				c.do(notifier)
				if got := platform.read(); len(got) != 0 {
					t.Fatalf("at once it showed %q", got)
				}
				later(3 * time.Second)
				if got := platform.read(); !slices.Equal(got, c.want) {
					t.Errorf("it showed %q, want %q", got, c.want)
				}
			})
		})
	}
}

// What waits already in its conversation is told with it, and no later. It is
// among what was missed, by the baraza's count. One that was missed alone is like
// any other.
func TestWhatWasMissedJoinsWhatWaits(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		platform := &fakePlatform{allowed: true}
		notifier := atOnce(platform)
		in := How{Where: "general"}
		_ = notifier.ShowAs("amina", "one", KindMessage, message("$1"), in)
		_ = notifier.ShowAs("amina", "two", KindMessage, message("$2"), in)
		_ = notifier.ShowAs("juma", "three", KindMessage, message("$3"), wereMissed(3))
		later(3 * time.Second)
		if got, want := platform.read(), []string{"amina · general|one", "amina, juma · general — 3 new|amina: two\njuma: three"}; !slices.Equal(got, want) {
			t.Fatalf("it showed %q, want %q", got, want)
		}
		later(time.Hour)
		// Those left out for want of room are among them too.
		_ = notifier.ShowAs("amina", "one", KindMessage, message("$a"), in)
		for _, id := range []string{"$b", "$c", "$d", "$e", "$f", "$g"} {
			_ = notifier.ShowAs("amina", id, KindMessage, message(id), in)
		}
		_ = notifier.ShowAs("amina", "$h", KindMessage, message("$h"), wereMissed(8))
		later(3 * time.Second)
		if got := platform.read(); len(got) != 4 || got[3] != "amina · general — 8 new|…\n$d\n$e\n$f\n$g\n$h" {
			t.Fatalf("it showed %q", got)
		}
		later(time.Hour)
		alone := wereMissed(1)
		alone.Several = ""
		_ = notifier.ShowAs("juma", "four", KindMessage, message("$4"), alone)
		later(3 * time.Second)
		if got := platform.read(); len(got) != 5 || got[4] != "juma · general|four" {
			t.Errorf("it showed %q", got)
		}
	})
}

// The baraza counts all that has not been read, so its number stands for what
// waits here already, and only what comes after it is one more.
func TestWhatWasMissedIsCountedOnce(t *testing.T) {
	live := func(n *Notifier, ids ...string) {
		for _, id := range ids {
			_ = n.ShowAs("amina", id, KindMessage, message(id), How{Where: "general"})
		}
	}
	missed := func(n *Notifier, id string, count int) {
		_ = n.ShowAs("amina", id, KindMessage, message(id), wereMissed(count))
	}
	for name, c := range map[string]struct {
		do   func(*Notifier)
		want string
	}{
		"some were waiting":      {func(n *Notifier) { live(n, "$1", "$2", "$3", "$4"); missed(n, "$5", 5) }, "5 new"},
		"lost twice":             {func(n *Notifier) { missed(n, "$5", 5); missed(n, "$6", 6) }, "6 new"},
		"and one more after":     {func(n *Notifier) { live(n, "$1", "$2"); missed(n, "$3", 3); live(n, "$4") }, "4 new"},
		"fewer than are waiting": {func(n *Notifier) { live(n, "$1", "$2", "$3", "$4"); missed(n, "$5", 2) }, "4 new"},
	} {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				platform := &fakePlatform{allowed: true}
				notifier := atOnce(platform)
				c.do(notifier)
				later(3 * time.Second)
				got := platform.read()
				if len(got) == 0 || !strings.HasPrefix(got[len(got)-1], "amina · general — "+c.want+"|") {
					t.Errorf("it showed %q, want %s", got, c.want)
				}
			})
		})
	}
}

/*
A message with no buttons goes by its conversation, as what was missed there then
does: with words hidden, or where no reply can be written. It joins what waits,
and neither takes the other's place.
*/
func TestAMessageWithoutButtonsJoinsWhatWasMissed(t *testing.T) {
	in := How{Where: "general"}
	named := How{Where: "general", Mention: true}
	inThread := message("$2")
	inThread.Thread = "$root"
	for name, c := range map[string]struct {
		hidden bool
		target Target
		how    How
		missed int
		want   string
	}{
		"words hidden":                  {true, message("$2"), in, 5, "amina — 6 new|New message"},
		"words hidden, and named":       {true, message("$2"), named, 5, "amina — 6 new|New message"},
		"words hidden, and in a thread": {true, inThread, in, 5, "amina — 6 new|New message"},
		"no reply can be written":       {false, message("$2"), in, 5, "juma, amina · general — 6 new|juma: one\namina: two"},
		"one was missed":                {false, message("$2"), in, 1, "juma, amina · general|juma: one\namina: two"},
	} {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				platform := &fakePlatform{allowed: true}
				notifier := atOnce(platform)
				if c.hidden {
					notifier.HideWords(true, "New message")
				}
				how := wereMissed(c.missed)
				if c.missed == 1 {
					how.Several = ""
				}
				_ = notifier.ShowAs("juma", "one", KindPlain, message("$1"), how)
				_ = notifier.ShowAs("amina", "two", KindPlain, c.target, c.how)
				later(3 * time.Second)
				if got := platform.read(); !slices.Equal(got, []string{c.want}) {
					t.Errorf("it showed %q, want %q", got, c.want)
				}
				// Once that is shown, the next is as ever.
				_ = notifier.ShowAs("neema", "three", KindPlain, message("$3"), How{})
				later(0)
				if got := platform.read(); len(got) != 2 || !strings.HasPrefix(got[1], "neema|") {
					t.Errorf("after that it showed %q", got)
				}
			})
		})
	}
}

/*
A choice to hide the words that comes late takes the conversation's name as well,
from what waits in either way. How many there were is no secret.
*/
func TestHidingTheWordsTakesTheConversationsNameFromWhatWaits(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		platform := &fakePlatform{allowed: true}
		notifier := atOnce(platform)
		queued, beside := message("$1"), message("$2")
		queued.Room, beside.Room = "queued", "beside"
		platform.sending = func() {
			platform.sending = nil
			_ = notifier.ShowAs("juma", "a secret", KindMessage, queued, How{Where: "layoffs", Missed: 3, Several: "{name} — {count} new"})
			_ = notifier.ShowAs("", "a secret", KindMessage, beside, How{Where: "layoffs", Beside: true})
			notifier.HideWords(true, "New message")
		}
		_ = notifier.Show("Baraza", "", KindPlain, Target{Update: true})
		later(3 * time.Second)
		if got, want := platform.read()[1:], []string{"juma — 3 new|New message", "Baraza|New message"}; !slices.Equal(got, want) {
			t.Errorf("it showed %q, want %q", got, want)
		}
	})
}

// Somebody whose name did not come leaves the conversation's, alone or among
// others.
func TestAMessageFromNobodyKnownGoesByItsConversation(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		platform := &fakePlatform{allowed: true}
		notifier := atOnce(platform)
		in := How{Where: "general"}
		for i, who := range []string{" ", "", "juma", "amina"} {
			_ = notifier.ShowAs(who, "word", KindMessage, message("$"+string(rune('1'+i))), in)
		}
		later(11 * time.Second)
		if got, want := platform.read(), []string{"general|word", "juma, amina · general|word\njuma: word\namina: word"}; !slices.Equal(got, want) {
			t.Errorf("it showed %q, want %q", got, want)
		}
		if notifier.ShowAs(" ", "word", KindMessage, message("$9"), How{}) == nil {
			t.Error("one with nothing for a title was taken")
		}
	})
}
