package notify

import (
	"errors"
	"slices"
	"strconv"
	"strings"
	"time"
)

/*
What is showing, and what is on its way to be, is kept here and nowhere else.

Nobody who asks for something to be shown or taken down waits for it: a desktop's
service can take seconds to answer. Each is noted, and then done one at a time by
whatever is true once its turn comes, so what stopped being wanted meanwhile is
not shown, or is taken down as soon as it has been.
*/
const (
	// The most messages waiting for a service that is slow, or has stopped.
	// The oldest go first.
	waitingMost = 50

	// The most that are thought to be showing. Not every system says when one is
	// gone, so past that the oldest is taken down.
	showingMost = 200
)

// said is one thing told in a notification.
type said struct {
	title, body string
	target      Target
	// What else the title says: the name of its conversation, and how many this
	// stands for, in which words. See How.
	where   string
	missed  int
	several string
}

// heading is the title as it is shown: who, where that was, and how many. Empty
// where neither of the first two is known.
func (s said) heading() string {
	title, where := s.title, oneLine(s.where)
	switch {
	case strings.TrimSpace(title) == "":
		title = where
	case where != "":
		title += " · " + where
	}
	if title != "" && s.several != "" {
		return strings.ReplaceAll(strings.ReplaceAll(s.several, "{count}", strconv.Itoa(s.missed)), "{name}", title)
	}
	return title
}

// count is how many messages these stand for.
func count(all []said) int {
	sum := 0
	for _, one := range all {
		sum += max(one.missed, 1)
	}
	return sum
}

// counting has one of several messages, which stands for them all, say how many
// that is where any of them was to say so.
func (s said) counting(all []said) said {
	s.missed, s.several = count(all), ""
	for _, one := range all {
		if one.several != "" {
			s.several = one.several
		}
	}
	return s
}

/*
wordless is a message with its words hidden, and something in place of them, if
anything. The name of its conversation goes too, which may be a private one. One
from nobody known had only that, and goes by the application's.
*/
func (s said) wordless(instead string) said {
	s.body, s.where = instead, ""
	if strings.TrimSpace(s.title) == "" {
		s.title = "Baraza"
	}
	return s
}

// notice is one notification, by its identifier: on its way, showing, or both
// where it is about to be replaced.
type notice struct {
	id   string
	kind Kind
	all  []said
	// Whether some were left out, being too many.
	more bool

	sending, shown bool
	// To be taken down.
	gone bool
	// Closed since it was last sent.
	closed bool
	// Whoever is waiting to hear how it went.
	tell []chan error
	// When it was last sent, among the others.
	turn int
}

// target is what answering it answers: the last thing said.
func (w *notice) target() Target { return w.all[len(w.all)-1].target }

// urgent is what does not wait behind messages.
func (w *notice) urgent() bool {
	return w.gone || w.target().Call != "" || w.target().Unsent
}

func (w *notice) told(err error) {
	for _, waiting := range w.tell {
		waiting <- err
	}
	w.tell = nil
}

// put has a notification shown, in place of one with its identifier. This and
// the rest are called with the lock held, and start once it is not.
func (n *Notifier) put(kind Kind, all []said, more bool) *notice {
	w := &notice{kind: kind, all: all, more: more}
	w.id = identify(w.target())
	if kind == KindMessage {
		w.id += ":" + w.target().Message
	}
	if before := n.notices[w.id]; before != nil {
		before.kind, before.all, before.more, before.gone = kind, all, more, false
		w = before
	}
	n.notices[w.id] = w
	n.queue(w)

	waiting := slices.DeleteFunc(slices.Clone(n.queued), (*notice).urgent)
	if len(waiting) > waitingMost {
		n.unqueue(waiting[0])
	}
	return w
}

func (n *Notifier) queue(w *notice) {
	if !slices.Contains(n.queued, w) {
		n.queued = append(n.queued, w)
	}
}

// unqueue leaves it as it is, and forgets it if that is not showing.
func (n *Notifier) unqueue(w *notice) {
	n.queued = slices.DeleteFunc(n.queued, func(other *notice) bool { return other == w })
	w.told(nil)
	if !w.shown && !w.sending {
		delete(n.notices, w.id)
	}
}

func (n *Notifier) drop(w *notice) {
	if w.shown || w.sending {
		w.gone = true
		n.queue(w)
		return
	}
	n.unqueue(w)
}

func (n *Notifier) dropAll(which func(*notice) bool) {
	for _, w := range n.notices {
		if which(w) {
			n.drop(w)
		}
	}
}

// start does what is waiting, if nothing is at it already.
func (n *Notifier) start() {
	n.mu.Lock()
	idle := !n.busy
	n.busy = true
	n.mu.Unlock()
	if idle {
		n.run(n.work)
	}
}

func (n *Notifier) work() {
	for {
		n.mu.Lock()
		if len(n.queued) == 0 {
			n.busy = false
			if n.finished != nil {
				close(n.finished)
				n.finished = nil
			}
			n.mu.Unlock()
			return
		}
		next := max(0, slices.IndexFunc(n.queued, (*notice).urgent))
		w := n.queued[next]
		n.queued = slices.Delete(n.queued, next, next+1)
		if w.gone {
			delete(n.notices, w.id)
			w.told(nil)
			n.mu.Unlock()
			_ = n.service.RemoveDeliveredNotification(w.id)
			continue
		}
		w.sending, w.closed = true, false
		kind, all, more := w.kind, slices.Clone(w.all), w.more
		n.mu.Unlock()

		err := n.show(w.id, kind, all, more)

		n.mu.Lock()
		w.sending = false
		// One that is late may still come.
		if err == nil || errors.Is(err, errLate) {
			w.shown = !w.closed
		}
		w.told(err)
		n.turn++
		w.turn = n.turn
		if !w.shown && (w.gone || !slices.Contains(n.queued, w)) {
			n.unqueue(w)
		}
		n.keepFew()
		n.mu.Unlock()
	}
}

func (n *Notifier) keepFew() {
	var oldest *notice
	showing := 0
	for _, w := range n.notices {
		// A reply that was not sent is said once, and has to be seen.
		if !w.shown || w.gone || w.target().Unsent {
			continue
		}
		showing++
		if oldest == nil || w.turn < oldest.turn {
			oldest = w
		}
	}
	if showing > showingMost {
		n.drop(oldest)
	}
}

// isClosed forgets one that the system says is not showing any more.
func (n *Notifier) isClosed(id string) {
	n.mu.Lock()
	defer n.mu.Unlock()
	w := n.notices[id]
	if w == nil {
		return
	}
	w.shown, w.closed = false, true
	if w.gone || !slices.Contains(n.queued, w) {
		n.unqueue(w)
	}
}

/*
Removed is that a message is not there any more, and nor should its words be. If
it is told with others in a notification that is showing, they all go: showing
that again without it would replace what somebody may be typing in.
*/
func (n *Notifier) Removed(server, room, message string) {
	n.mu.Lock()
	is := func(one said) bool { return one.target.isAbout(server, room, message) }
	for _, b := range n.bursts {
		b.waiting = slices.DeleteFunc(b.waiting, is)
	}
	n.dropAll(func(w *notice) bool {
		if !isMessage(w.target()) || !slices.ContainsFunc(w.all, is) {
			return false
		}
		if w.shown || w.sending || len(w.all) == 1 {
			return true
		}
		// Not shown yet. It is still named by the message that was its last,
		// which nothing else is.
		w.all = slices.DeleteFunc(w.all, is)
		return len(w.all) == 0
	})
	n.mu.Unlock()
	n.start()
}

// Edited has a message that waits to be shown say what it says now. One that is
// showing is left: replacing it would lose what somebody may be typing.
func (n *Notifier) Edited(server, room, message, body string) {
	if oneLine(body) == "" {
		n.mu.Lock()
		waits := n.waits(server, room, message)
		n.mu.Unlock()
		if waits {
			n.Removed(server, room, message)
		}
		return
	}
	n.mu.Lock()
	defer n.mu.Unlock()
	n.eachWaiting(func(one *said) {
		if one.target.isAbout(server, room, message) {
			one.body = body
		}
	})
}

func (n *Notifier) waits(server, room, message string) (found bool) {
	n.eachWaiting(func(one *said) { found = found || one.target.isAbout(server, room, message) })
	return found
}

// eachWaiting is each message still to be shown, with buttons or without. None
// while words are hidden, which stay so.
func (n *Notifier) eachWaiting(do func(*said)) {
	if n.hidden {
		return
	}
	for _, b := range n.bursts {
		for i := range b.waiting {
			do(&b.waiting[i])
		}
	}
	for _, w := range n.queued {
		if saysWords(w.target()) && !w.gone {
			for i := range w.all {
				do(&w.all[i])
			}
		}
	}
}

func (t Target) isAbout(server, room, message string) bool {
	return t.Server == server && t.Room == room && t.Message == message
}

/*
End takes down everything that can be answered, and every call, as nobody will be
here to hear it, and shows nothing more. It waits for that, but not for longer than given.
*/
func (n *Notifier) End(within time.Duration) {
	n.mu.Lock()
	n.ended = true
	n.forget(func(conversation) bool { return true })
	n.dropAll(func(w *notice) bool { return w.kind != KindPlain || w.target().Call != "" || !w.shown })
	finished := make(chan struct{})
	n.finished = finished
	n.mu.Unlock()
	n.start()
	select {
	case <-finished:
	case <-time.After(within):
	}
}
