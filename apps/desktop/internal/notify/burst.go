package notify

import (
	"slices"
	"strings"
	"time"
)

/*
A notification with a box in it is not replaced by the next message's: somebody
may be typing there, and what they have typed is the system's, not known here and
not to be had back. So each message would have one of its own, and a burst would
be a pile.

The first is shown at once. What comes in the conversation soon after waits, and
is shown together in one more.
*/
const (
	// How long the first ones wait, and what that grows to while they keep
	// coming. A minute is what the server leaves between pushes too.
	gatherFor     = 10 * time.Second
	gatherForMost = time.Minute

	// The most messages told in one. It is the last that a reply answers, so
	// earlier ones are left out.
	gatherMost = 5
)

// conversation is what notifications go together by: a conversation, or one
// thread in it, as one person sees it.
type conversation struct{ server, room, thread, who string }

func conversationOf(target Target) conversation {
	return conversation{target.Server, target.Room, target.Thread, target.Who}
}

type said struct{ title, body string }

type burst struct {
	kind    Kind
	waiting []said
	// Whether some were left out, being too many.
	more bool
	// What the last of them is about.
	last  Target
	every time.Duration
	timer *time.Timer
}

/*
gathered keeps a message back if another in its conversation was just shown.
Otherwise it is to be shown now, as returned: without its words, if they were to
be hidden after it was handed over.
*/
func (n *Notifier) gathered(one said, kind Kind, target Target) (said, Kind, bool) {
	about := conversationOf(target)
	n.mu.Lock()
	defer n.mu.Unlock()
	if n.instead != "" {
		return said{one.title, n.instead}, KindPlain, false
	}
	if kind != KindMessage {
		return one, kind, false
	}
	if b := n.bursts[about]; b != nil {
		b.waiting, b.last, b.kind = append(b.waiting, one), target, KindMessage
		if len(b.waiting) > gatherMost {
			b.waiting, b.more = b.waiting[1:], true
		}
		return one, kind, true
	}
	b := &burst{kind: KindMessage, every: gatherFor}
	n.bursts[about] = b
	b.timer = time.AfterFunc(b.every, func() { n.showWaiting(about, b) })
	return one, kind, false
}

func (n *Notifier) showWaiting(about conversation, b *burst) {
	n.mu.Lock()
	if n.bursts[about] != b {
		n.mu.Unlock()
		return
	}
	if len(b.waiting) == 0 {
		delete(n.bursts, about)
		n.mu.Unlock()
		return
	}
	all, more, target, kind := b.waiting, b.more, b.last, b.kind
	b.waiting, b.more = nil, false
	b.every = min(2*b.every, gatherForMost)
	b.timer.Reset(b.every)
	n.mu.Unlock()
	_ = n.show(all, more, kind, target)
}

/*
HideWords has messages say something else in place of their words, or their
words again where it is empty.

What waits to be shown too, whose words were gathered before. Only the last of
those is told, as the rest would say the same, and with no buttons: it would be
answered unread.
*/
func (n *Notifier) HideWords(instead string) {
	n.mu.Lock()
	defer n.mu.Unlock()
	n.instead = instead
	if instead == "" {
		return
	}
	for _, b := range n.bursts {
		if last := len(b.waiting) - 1; last >= 0 {
			b.waiting, b.more = []said{{b.waiting[last].title, instead}}, false
		}
		b.kind = KindPlain
	}
}

// forget drops what waits to be shown. Called with the lock held.
func (n *Notifier) forget(which func(conversation) bool) {
	for about, b := range n.bursts {
		if which(about) {
			b.timer.Stop()
			delete(n.bursts, about)
		}
	}
}

/*
together is several messages as one: who wrote them, and a line for each, with
whose it is where that is not plain. Each on one line of its own, or somebody
could write a line that reads as another person's.
*/
func together(all []said, more bool) said {
	var names, lines []string
	for _, one := range all {
		if name := oneLine(one.title); !slices.Contains(names, name) {
			names = append(names, name)
		}
	}
	for _, one := range all {
		line := oneLine(one.body)
		if len(names) > 1 {
			line = oneLine(one.title) + ": " + line
		}
		lines = append(lines, line)
	}
	if more {
		lines = slices.Insert(lines, 0, "…")
	}
	return said{strings.Join(names, ", "), strings.Join(lines, "\n")}
}

func oneLine(text string) string { return strings.Join(strings.Fields(text), " ") }

/*
Read takes down what is showing about a conversation, or one thread in it, that
somebody has opened, and drops what was still to be shown. Windows offers no way
to take one down.
*/
func (n *Notifier) Read(server, room, thread string) {
	n.mu.Lock()
	n.forget(func(about conversation) bool {
		return about.server == server && about.room == room && about.thread == thread
	})
	n.mu.Unlock()
	n.takeDown(func(target Target) bool {
		return isMessage(target) && target.Server == server && target.Room == room && target.Thread == thread
	})
}

/*
isMessage leaves out a call, which goes when it stops ringing, and a reply that
was not sent, which has to be seen.
*/
func isMessage(target Target) bool { return target.Call == "" && !target.Unsent && !target.Update }

// answered takes down what is showing in a conversation once one of its
// notifications has been acted on.
func (n *Notifier) answered(action Action) {
	target := action.Target
	switch {
	case !isMessage(target):
	case action.Kind == ActionOpen:
		n.Read(target.Server, target.Room, target.Thread)
	default:
		// What still waits came after, and nobody has seen it.
		about := conversationOf(target)
		n.takeDown(func(other Target) bool { return isMessage(other) && conversationOf(other) == about })
	}
}
