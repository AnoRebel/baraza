package notify

import (
	"cmp"
	"encoding/json"
	"log"
	"strings"

	"github.com/wailsapp/wails/v3/pkg/services/notifications"
)

// Kind is what a notification is about, which decides what it offers to do.
type Kind string

const (
	// KindMessage offers a reply, and marking the message as read.
	KindMessage Kind = "message"
	// KindCall offers declining the call.
	KindCall Kind = "call"
	// KindPlain offers nothing but being pressed.
	KindPlain Kind = "plain"
)

// What somebody may ask for from a notification.
const (
	ActionOpen    = "open"
	ActionReply   = "reply"
	ActionRead    = "read"
	ActionDecline = "decline"
)

// Action is what somebody asked for, and what the notification was about.
type Action struct {
	Kind string
	// Text is what was typed, for a reply, and never empty there.
	Text   string
	Target Target
}

/*
buttonReply is what a typed reply comes back as.

Wails' own name for it on Windows and macOS, which it does not export. The
other buttons come back under the name of the action they stand for.
*/
const buttonReply = "TEXT_REPLY"

/*
maxBody is how much of a message a notification shows, in characters.

Every system cuts a long one short anyway. Windows refuses a notification over
about five kilobytes, and each button carries the whole of it again.
*/
const maxBody = 200

// Words are what the buttons say, in the language the interface is read in.
// One left empty keeps its English.
type Words struct {
	Reply      string `json:"reply"`
	WriteReply string `json:"writeReply"`
	MarkRead   string `json:"markRead"`
	Decline    string `json:"decline"`
}

// categories are the buttons for each kind that has any.
func categories(words Words) []notifications.NotificationCategory {
	return []notifications.NotificationCategory{
		{
			ID: string(KindMessage),
			Actions: []notifications.NotificationAction{
				{ID: ActionRead, Title: cmp.Or(words.MarkRead, "Mark as read")},
			},
			HasReplyField:    true,
			ReplyPlaceholder: cmp.Or(words.WriteReply, "Write a reply"),
			ReplyButtonTitle: cmp.Or(words.Reply, "Reply"),
		},
		{
			ID: string(KindCall),
			Actions: []notifications.NotificationAction{
				{ID: ActionDecline, Title: cmp.Or(words.Decline, "Decline")},
			},
		},
	}
}

/*
UseWords puts the buttons in another language, by registering them again.

Not to be called before the application has started: the platform's service
reads the buttons it kept from the last run as it starts, over any it was given
earlier. The interface calls it, so it has.
*/
func (n *Notifier) UseWords(words Words) {
	n.buttons.Lock()
	defer n.buttons.Unlock()
	n.register(words)
}

// needButtons registers them in English if the interface has not spoken yet.
func (n *Notifier) needButtons() {
	n.buttons.Lock()
	defer n.buttons.Unlock()
	if !n.registered {
		n.register(Words{})
	}
}

/*
register is called with the lock held, so that of two languages the last one
stays. A failure is logged and not tried again for every message: without its
buttons a notification is still shown, and still opens the conversation.
*/
func (n *Notifier) register(words Words) {
	n.registered = true
	for _, category := range categories(words) {
		if err := n.service.RegisterNotificationCategory(category); err != nil {
			log.Printf("baraza: the buttons of a %s notification could not be set: %v", category.ID, err)
		}
	}
}

// actionFrom reads what a response asks for. Anything unknown is a press.
func actionFrom(response notifications.NotificationResponse, target Target) Action {
	switch response.ActionIdentifier {
	case buttonReply:
		if text := strings.TrimSpace(response.UserText); text != "" {
			return Action{Kind: ActionReply, Text: text, Target: target}
		}
	case ActionRead, ActionDecline:
		return Action{Kind: response.ActionIdentifier, Target: target}
	}
	return Action{Kind: ActionOpen, Target: target}
}

/*
ForgetUnsent forgets the replies somebody could not send, when they sign out.

Their notifications are taken down. Windows offers no way to do that, so one
pressed there afterwards still opens the conversation, without the words.
*/
func (n *Notifier) ForgetUnsent(who string) {
	n.mu.Lock()
	var gone []string
	for id, whose := range n.unsent {
		if whose == who {
			n.unsent[id] = ""
			gone = append(gone, id)
		}
	}
	n.mu.Unlock()
	for _, id := range gone {
		_ = n.service.RemoveDeliveredNotification(id)
	}
}

/*
data is the target as the notification carries it, and targetFrom reads it back.

Through JSON because every platform takes it that way, and so that a field added
to Target cannot be forgotten in one of the two.
*/
func (t Target) data() map[string]any {
	raw, _ := json.Marshal(t)
	var data map[string]any
	_ = json.Unmarshal(raw, &data)
	return data
}

func targetFrom(data map[string]any) Target {
	raw, _ := json.Marshal(data)
	var target Target
	if json.Unmarshal(raw, &target) != nil {
		return Target{}
	}
	return target
}

// cut shortens a message, saying that it did.
func cut(text string) string {
	runes := []rune(text)
	if len(runes) <= maxBody {
		return text
	}
	return strings.TrimSpace(string(runes[:maxBody-1])) + "…"
}
