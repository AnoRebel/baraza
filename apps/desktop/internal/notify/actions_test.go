package notify

import (
	"encoding/base64"
	"encoding/json"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/wailsapp/wails/v3/pkg/services/notifications"
)

/*
What can be done from a notification without opening the application: answering
a message, marking it as read, and declining a call.
*/

// What the platform would hand back for a button, through JSON as it keeps it.
func (f *fakePlatform) press(t *testing.T, sent notifications.NotificationOptions, button, typed string) {
	t.Helper()
	raw, err := json.Marshal(sent.Data)
	if err != nil {
		t.Fatal(err)
	}
	var info map[string]any
	if err := json.Unmarshal(raw, &info); err != nil {
		t.Fatal(err)
	}
	f.responder(notifications.NotificationResult{Response: notifications.NotificationResponse{
		ID: sent.ID, ActionIdentifier: button, UserText: typed, UserInfo: info,
	}})
}

var about = Target{
	Server: "https://a.example", Room: "general", Message: "$m1", Thread: "$root",
	Who: "me@a.example", HostedElsewhere: true,
}

// What each kind offers, taken from the buttons registered for it.
func TestEachKindOffersItsOwnActions(t *testing.T) {
	for _, c := range []struct {
		kind    Kind
		reply   bool
		buttons []string
	}{
		{KindMessage, true, []string{"Mark as read"}},
		{KindCall, false, []string{"Decline"}},
		{KindPlain, false, nil},
	} {
		platform := &fakePlatform{allowed: true}
		if err := New(platform).Show("amina", "Karibu", c.kind, about); err != nil {
			t.Fatal(err)
		}
		sent := platform.sent[0]
		if platform.withActions[sent.ID] != (c.kind != KindPlain) {
			t.Errorf("%s: sent with buttons is %v", c.kind, platform.withActions[sent.ID])
			continue
		}
		if c.kind == KindPlain {
			continue
		}
		offered, known := platform.categories[sent.CategoryID]
		var titles []string
		for _, action := range offered.Actions {
			titles = append(titles, action.Title)
		}
		if !known || offered.HasReplyField != c.reply || !slices.Equal(titles, c.buttons) {
			t.Errorf("%s offers %+v", c.kind, offered)
		}
		if c.reply && (offered.ReplyButtonTitle != "Reply" || offered.ReplyPlaceholder != "Write a reply") {
			t.Errorf("the box for a reply reads %+v", offered)
		}
	}
}

func TestAResponseBecomesWhatWasAskedFor(t *testing.T) {
	platform := &fakePlatform{allowed: true}
	notifier := New(platform)
	var asked []Action
	notifier.OnAction(func(action Action) { asked = append(asked, action) })
	if err := notifier.Show("amina", "Karibu", KindMessage, about); err != nil {
		t.Fatal(err)
	}

	for _, c := range []struct {
		button, typed string
		want          Action
	}{
		{"TEXT_REPLY", "  on my way ", Action{Kind: ActionReply, Text: "on my way", Target: about}},
		// Nothing was said, so there is nothing to send.
		{"TEXT_REPLY", "  ", Action{Kind: ActionOpen, Target: about}},
		{notifications.DefaultActionIdentifier, "", Action{Kind: ActionOpen, Target: about}},
		{"read", "", Action{Kind: ActionRead, Target: about}},
		{"decline", "", Action{Kind: ActionDecline, Target: about}},
	} {
		asked = nil
		platform.press(t, platform.sent[0], c.button, c.typed)
		if !slices.Equal(asked, []Action{c.want}) {
			t.Errorf("%q with %q asked for %+v", c.button, c.typed, asked)
		}
	}
}

// Buttons follow the language of the interface, whenever it changes.
func TestButtonsAreInTheLanguageGiven(t *testing.T) {
	platform := &fakePlatform{allowed: true}
	notifier := New(platform)
	_ = notifier.Show("amina", "one", KindMessage, about)
	notifier.UseWords(Words{Reply: "Jibu", WriteReply: "Andika jibu", MarkRead: "Weka", Decline: "Kataa"})
	_ = notifier.Show("amina", "two", KindMessage, about)

	message := platform.categories[platform.sent[1].CategoryID]
	if message.ReplyButtonTitle != "Jibu" || message.ReplyPlaceholder != "Andika jibu" ||
		message.Actions[0].Title != "Weka" {
		t.Errorf("a message's buttons read %+v", message)
	}
	if call := platform.categories[string(KindCall)]; call.Actions[0].Title != "Kataa" {
		t.Errorf("a call's button reads %+v", call)
	}

	// A word left out keeps its English.
	notifier.UseWords(Words{Reply: "Jibu"})
	if call := platform.categories[string(KindCall)]; call.Actions[0].Title != "Decline" {
		t.Errorf("without a word the button reads %+v", call)
	}
}

/*
Nothing is registered before it is needed: the platform's service reads what it
kept from the last run as it starts, over anything given to it earlier.
*/
func TestNothingIsRegisteredBeforeTheFirstNotification(t *testing.T) {
	platform := &fakePlatform{allowed: true}
	New(platform)
	if len(platform.categories) != 0 {
		t.Errorf("registered %v at once", platform.categories)
	}
}

// That something was not sent is not replaced by the next message.
func TestAnUnsentReplyIsNotReplacedByTheNextMessage(t *testing.T) {
	platform := &fakePlatform{allowed: true}
	notifier := New(platform)
	unsent := about
	unsent.Unsent = true
	_ = notifier.Show("Your reply wasn't sent", "", KindPlain, unsent)
	_ = notifier.Show("amina", "Karibu", KindMessage, about)
	other := unsent
	other.Message = "$m2"
	_ = notifier.Show("Your reply wasn't sent", "", KindPlain, other)

	ids := []string{platform.sent[0].ID, platform.sent[1].ID, platform.sent[2].ID}
	slices.Sort(ids)
	if len(slices.Compact(ids)) != 3 {
		t.Errorf("the three share identifiers: %v", ids)
	}

	var asked Action
	notifier.OnAction(func(action Action) { asked = action })
	platform.press(t, platform.sent[0], notifications.DefaultActionIdentifier, "")
	if asked != (Action{Kind: ActionOpen, Target: unsent}) {
		t.Errorf("pressing it asked for %+v", asked)
	}
}

/*
What was shown to somebody goes when they do, or with its server. Another
person's stay.
*/
func TestNotificationsAreTakenDownWithTheirPersonOrServer(t *testing.T) {
	mine, theirs, there := about, about, about
	theirs.Who, theirs.Room = "other@a.example", "another"
	there.Server, there.Who = "https://b.example", "me@b.example"

	for who, want := range map[string]int{mine.Who: 1, "": 2} {
		platform := &fakePlatform{allowed: true}
		notifier := New(platform)
		for _, target := range []Target{mine, theirs, there} {
			_ = notifier.Show("amina", "Karibu", KindMessage, target)
		}
		notifier.TakeDown(mine.Server, who)
		slices.Sort(platform.removed)
		expected := []string{platform.sent[0].ID, platform.sent[1].ID}[:want]
		slices.Sort(expected)
		if !slices.Equal(platform.removed, expected) {
			t.Errorf("for %q it took down %v, want %v", who, platform.removed, expected)
		}
	}
}

// Some systems deliver one answer twice. It is one answer.
func TestAnAnswerDeliveredTwiceIsActedOnOnce(t *testing.T) {
	platform := &fakePlatform{allowed: true}
	notifier := New(platform)
	_ = notifier.Show("amina", "Karibu", KindMessage, about)
	var asked []string
	notifier.OnAction(func(action Action) { asked = append(asked, action.Kind+" "+action.Text) })

	platform.press(t, platform.sent[0], buttonReply, "yes")
	platform.press(t, platform.sent[0], buttonReply, "yes")
	platform.press(t, platform.sent[0], buttonReply, "and no")
	// The same again, much later.
	notifier.lastAt = notifier.lastAt.Add(-time.Minute)
	platform.press(t, platform.sent[0], buttonReply, "and no")
	if want := []string{"reply yes", "reply and no", "reply and no"}; !slices.Equal(asked, want) {
		t.Errorf("it was asked for %q", asked)
	}
}

// A press may be what starts the application, before anything can hear of it.
func TestAPressWaitsUntilItIsAskedForOnce(t *testing.T) {
	notifier := New(&fakePlatform{allowed: true})
	service := NewService(notifier)
	if waiting := service.Opening(); waiting != nil {
		t.Fatalf("with nothing pressed, %+v", waiting)
	}
	notifier.Open(Target{Room: "earlier"})
	notifier.Open(about)
	if waiting := service.Opening(); waiting == nil || *waiting != about {
		t.Errorf("what waited is %+v", waiting)
	}
	if waiting := service.Opening(); waiting != nil {
		t.Errorf("asked again, %+v", waiting)
	}
}

// A call and a message in one conversation are two things to act on.
func TestACallAndAMessageDoNotReplaceEachOther(t *testing.T) {
	platform := &fakePlatform{allowed: true}
	notifier := New(platform)
	ring := Target{Server: "s", Room: "general", Call: "c1"}
	_ = notifier.Show("amina is calling", "", KindCall, ring)
	_ = notifier.Show("juma", "Karibu", KindMessage, Target{Server: "s", Room: "general", Message: "$m"})
	_ = notifier.Withdraw(ring)
	if platform.sent[0].ID == platform.sent[1].ID || !slices.Equal(platform.removed, []string{platform.sent[0].ID}) {
		t.Errorf("sent %q and %q, took down %v", platform.sent[0].ID, platform.sent[1].ID, platform.removed)
	}
}

/*
Windows takes about five kilobytes, and Wails puts the whole notification in it
again for every button. A long message must still be shown.
*/
func TestALongMessageStillFitsWithItsButtons(t *testing.T) {
	platform := &fakePlatform{allowed: true}
	long := about
	long.Server = "https://" + strings.Repeat("a", 40) + ".example"
	long.Room = "0197a1b2-c3d4-7e5f-8a9b-0c1d2e3f4a5b"
	long.Message = "$" + strings.Repeat("m", 43)
	long.Thread = "$" + strings.Repeat("t", 43)
	if err := New(platform).Show(strings.Repeat("n", 40), strings.Repeat("neno ", 800), KindMessage, long); err != nil {
		t.Fatal(err)
	}
	raw, _ := json.Marshal(platform.sent[0])
	// Pressing it, Mark as read and Reply, and what is shown around them.
	if size := 3*base64.StdEncoding.EncodedLen(len(raw)) + len(platform.sent[0].Body) + 900; size > 5000 {
		t.Errorf("it takes about %d bytes", size)
	}
	if !strings.HasSuffix(platform.sent[0].Body, "…") {
		t.Errorf("a cut message does not say so: %q", platform.sent[0].Body)
	}
}

// Where nothing can be shown, whoever asked is told, to say it another way.
// Nothing else is worth that.
func TestAnUnsentReplyThatCannotBeSaidIsReported(t *testing.T) {
	notifier := New(&fakePlatform{allowed: false})
	unsent := about
	unsent.Unsent = true
	if err := notifier.Show("Your reply wasn't sent", "", KindPlain, unsent); err == nil {
		t.Error("nobody was told")
	}
}
