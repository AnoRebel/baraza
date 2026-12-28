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
		notifier := New(platform)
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
		notifier := New(platform)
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
		notifier := New(platform)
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
		notifier := New(platform)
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
			notifier := New(platform)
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
		notifier := New(platform)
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
		notifier := New(platform)
		_ = notifier.Show("amina", "one", KindMessage, message("$1"))
		_ = notifier.Show("juma", "two", KindMessage, message("$2"))
		_ = notifier.Show("amina", "three", KindMessage, message("$3"))
		notifier.HideWords("New message")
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

		notifier.HideWords("")
		later(time.Hour)
		_ = notifier.Show("juma", "five", KindMessage, message("$5"))
		if got := platform.read(); got[len(got)-1] != "juma|five" {
			t.Errorf("shown again they are %q", got)
		}
	})
}
