package notify

import (
	"encoding/base64"
	"encoding/json"
	"slices"
	"strings"
	"testing"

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

// Words that were not sent wait in a notification no later message replaces.
func TestUnsentWordsAreNotReplacedByTheNextMessage(t *testing.T) {
	platform := &fakePlatform{allowed: true}
	notifier := New(platform)
	unsent := about
	unsent.Text = "on my way"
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
Signing out forgets them: the notification is taken down, and one the system
keeps showing no longer has the words. Another person's stay.
*/
func TestSigningOutForgetsUnsentWords(t *testing.T) {
	platform := &fakePlatform{allowed: true}
	notifier := New(platform)
	mine := about
	mine.Text = "on my way"
	theirs := mine
	theirs.Server, theirs.Who = "https://b.example", "me@b.example"
	_ = notifier.Show("Your reply wasn't sent", "", KindPlain, mine)
	_ = notifier.Show("Your reply wasn't sent", "", KindPlain, theirs)

	NewService(notifier).ForgetUnsent(mine.Who)

	if !slices.Equal(platform.removed, []string{platform.sent[0].ID}) {
		t.Errorf("took down %v", platform.removed)
	}
	var texts []string
	notifier.OnAction(func(action Action) { texts = append(texts, action.Target.Text) })
	platform.press(t, platform.sent[0], notifications.DefaultActionIdentifier, "")
	platform.press(t, platform.sent[1], notifications.DefaultActionIdentifier, "")
	if !slices.Equal(texts, []string{"", "on my way"}) {
		t.Errorf("the words handed back are %q", texts)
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

// Where nothing can be shown, whoever holds the words is told, to put them
// somewhere else. Nothing else is worth saying so for.
func TestUnsentWordsThatCannotBeShownAreHandedBack(t *testing.T) {
	notifier := New(&fakePlatform{allowed: false})
	unsent := about
	unsent.Text = "on my way"
	if err := notifier.Show("Your reply wasn't sent", "", KindPlain, unsent); err == nil {
		t.Error("the words went nowhere, and nobody was told")
	}
}
