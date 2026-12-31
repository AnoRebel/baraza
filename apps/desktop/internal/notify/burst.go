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

	// How long a message waits to hear whether it is in front of somebody. See
	// How.Beside.
	besideFor = 2 * time.Second
)

// How is what else decides when a message is shown, and what its title says.
type How struct {
	// Mention is that it names the person, who hears of it at once and by
	// itself, whatever else is being said. Not where it was missed.
	Mention bool
	// Direct is that nobody else is there, so it is never far behind.
	Direct bool
	// Beside is that it may be in front of somebody, which is heard a moment
	// later: it is in a thread of the conversation that is, or came before the
	// window had said again what is.
	Beside bool

	// Missed is how many messages it stands for, where it came while there was
	// no connection, and 0 where it did not.
	Missed int
	// Several is how the title says how many, if there is more than one: around
	// "{name}", which is the rest of it, and "{count}".
	Several string
	// Where is the name of the conversation it is in, which the title says after
	// who wrote it, or by itself where that is not known. Empty where there is
	// nothing to say of it, as in a direct one, and while words are hidden.
	Where string
}

// conversation is what notifications go together by: a conversation, or one
// thread in it, as one person sees it.
type conversation struct {
	server, room, thread, who string
	// A message that is shown by itself, by its identifier.
	alone string
}

func conversationOf(target Target) conversation {
	return conversation{server: target.Server, room: target.Room, thread: target.Thread, who: target.Who}
}

type burst struct {
	kind    Kind
	waiting []said
	more    bool
	// Whether it waits to hear if somebody is reading it. See How.
	beside bool
	// Whether what was missed is among those that wait.
	missed bool
	// How long the next ones wait, and whether that grows.
	every time.Duration
	grows bool
	timer *time.Timer
}

/*
gather keeps a message back if another in its conversation was just shown, and
says so. Otherwise it is to be shown now. Called with the lock held.

One with no buttons is not kept back for that: it takes the place of the last. But
it joins what was missed in its conversation and still waits, or one of the two
would take the place of the other. In any thread of it, as neither says which.
*/
func (n *Notifier) gather(one said, kind Kind, how How) bool {
	about := conversationOf(one.target)
	joins := false
	if kind == KindPlain {
		for other, b := range n.bursts {
			if b.missed && len(b.waiting) > 0 && other.server == about.server && other.room == about.room && other.who == about.who {
				about, joins = other, true
				break
			}
		}
		if !joins && !how.Beside {
			return false
		}
	}
	// What was missed is one notification for its conversation, with whatever
	// else is said there meanwhile.
	if how.Mention && how.Missed == 0 && !joins {
		if !how.Beside {
			return false
		}
		about.alone = one.target.Message
	}
	b := n.bursts[about]
	if b == nil {
		b = &burst{beside: how.Beside, every: gatherFor, grows: !how.Direct}
		n.bursts[about] = b
		wait := b.every
		if b.beside {
			wait = besideFor
		}
		b.timer = time.AfterFunc(wait, func() { n.due(about, b) })
		if !b.beside {
			return false
		}
	} else if how.Missed > 0 {
		// Long enough to hear what is in front, and no longer.
		b.timer.Reset(besideFor)
	}
	if how.Missed > 0 {
		// The baraza counted what waits here as well.
		b.missed, one.missed = true, max(how.Missed-count(b.waiting), 1)
	}
	b.kind, b.waiting = kind, append(b.waiting, one)
	switch {
	case n.hidden:
		// See HideWords.
		b.waiting, b.more = []said{one.counting(b.waiting)}, false
	case len(b.waiting) > gatherMost:
		// It is counted still, by the next.
		b.waiting[1] = b.waiting[1].counting(b.waiting[:2])
		b.waiting, b.more = b.waiting[1:], true
	}
	return true
}

func (n *Notifier) due(about conversation, b *burst) {
	n.mu.Lock()
	// Read, or gone with its person, as the time came.
	if n.bursts[about] != b {
		n.mu.Unlock()
		return
	}
	if len(b.waiting) == 0 {
		delete(n.bursts, about)
		n.mu.Unlock()
		return
	}
	n.put(b.kind, b.waiting, b.more)
	b.waiting, b.more, b.missed = nil, false, false
	if b.grows && !b.beside {
		b.every = min(2*b.every, gatherForMost)
	}
	b.beside = false
	b.timer.Reset(b.every)
	n.mu.Unlock()
	n.start()
}

/*
HideWords has messages say something else in place of their words, or nothing
where that is empty, or their words again. The name of their conversation is
hidden with them.

What waits to be shown too, whose words were gathered before. Only the last of
those is told, as the rest would say the same, and with no buttons: it would be
answered unread.
*/
func (n *Notifier) HideWords(hidden bool, instead string) {
	n.mu.Lock()
	defer n.mu.Unlock()
	n.hidden, n.instead = hidden, instead
	if !hidden {
		return
	}
	for _, w := range slices.Clone(n.queued) {
		// What is queued is still to be shown, even where one it replaces is.
		if saysWords(w.target()) && !w.gone {
			last := w.all[len(w.all)-1]
			n.unqueue(w)
			n.put(KindPlain, []said{last.wordless(instead).counting(w.all)}, false)
		}
	}
	for _, b := range n.bursts {
		if last := len(b.waiting) - 1; last >= 0 {
			b.waiting, b.more = []said{b.waiting[last].wordless(instead).counting(b.waiting)}, false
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
		if name := oneLine(one.title); name != "" && !slices.Contains(names, name) {
			names = append(names, name)
		}
	}
	for _, one := range all {
		line := oneLine(one.body)
		if line == "" {
			// Its words are hidden, with nothing to say instead.
			continue
		}
		if name := oneLine(one.title); len(names) > 1 && name != "" {
			line = name + ": " + line
		}
		lines = append(lines, line)
	}
	if more {
		lines = slices.Insert(lines, 0, "…")
	}
	// They are all from one conversation.
	return said{title: strings.Join(names, ", "), body: strings.Join(lines, "\n"), where: all[len(all)-1].where}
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
	n.dropAll(func(w *notice) bool {
		target := w.target()
		return isMessage(target) && target.Server == server && target.Room == room && target.Thread == thread
	})
	n.mu.Unlock()
	n.start()
}

/*
isMessage leaves out a call, which goes when it stops ringing, and a reply that
was not sent, which has to be seen.
*/
func isMessage(target Target) bool { return target.Call == "" && !target.Unsent && !target.Update }

// saysWords is whether a notification is about a message, and so has words in it
// that may be hidden or edited. A reminder of an event has not.
func saysWords(target Target) bool { return isMessage(target) && target.Message != "" }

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
		n.mu.Lock()
		n.dropAll(func(w *notice) bool {
			return w.shown && isMessage(w.target()) && conversationOf(w.target()) == about
		})
		n.mu.Unlock()
		n.start()
	}
}
