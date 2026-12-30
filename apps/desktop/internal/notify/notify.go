/*
Package notify shows the notifications only a desktop application can.

The interface already has its own: a bell with a count, and a panel listing
what happened. Those are what somebody sees while looking at the application.
These are the other kind — the ones that arrive when they are not, which is
most of the time and the whole reason for installing this rather than keeping a
tab open.

Both are shown. A message that raised a system notification is also in the
panel, because somebody who dismissed a banner without reading it has not read
it, and a count that failed to include it would be lying.
*/
package notify

import (
	"errors"
	"fmt"
	"log"
	"reflect"
	"sync"
	"time"

	"github.com/wailsapp/wails/v3/pkg/services/notifications"
)

/*
Notifier shows system notifications, where this machine allows any.

Permission is a property of the machine and the person, not of this
application: a desktop environment with notifications switched off, or one
where somebody declined, is a machine this must work on quietly rather than
insist to.
*/
/*
Platform is the part of the operating system's notification service this uses.

An interface rather than the concrete service so the decisions here — when to
show, what to do when one is pressed, what happens without permission — can be
exercised without a desktop session. The real one talks to a notification
daemon that CI does not have, and logic that could only be tested by hand would
not be tested.
*/
type Platform interface {
	SendNotification(options notifications.NotificationOptions) error
	CheckNotificationAuthorization() (bool, error)
	RequestNotificationAuthorization() (bool, error)
	OnNotificationResponse(callback func(result notifications.NotificationResult))
	/*
		Taking one down. Wails' RemoveNotification does nothing on macOS, where
		this does; on Linux the two are the same, and on Windows neither can.
	*/
	RemoveDeliveredNotification(identifier string) error

	// The same with buttons, which are registered first, in a category that
	// the notification names.
	SendNotificationWithActions(options notifications.NotificationOptions) error
	RegisterNotificationCategory(category notifications.NotificationCategory) error
}

var errNotAllowed = errors.New("this application may not show notifications here")

// notShown is what a platform says when it could not show a notification at all,
// with its buttons or without.
type notShown struct{ error }

func (n notShown) Unwrap() error { return n.error }

// errLate is that a platform has not said yet that it is shown, and that nobody
// waits for that any longer. It may still be.
var errLate = errors.New("the notification service has not answered")

type Notifier struct {
	service Platform

	mu sync.RWMutex
	/*
		Whether the last check said this application may notify.

		Cached rather than asked each time: on some platforms asking prompts,
		and prompting on every incoming message would be intolerable.
	*/
	allowed bool
	// Whether permission has been asked for at all this run.
	asked bool

	/*
		What to do when somebody answers a notification.

		Set by the application, called from whichever goroutine the platform
		delivers the response on.
	*/
	do func(Action)

	// What is showing and on its way to be, by identifier, those that wait for
	// their turn, and whether one is being done. See showing.go.
	notices map[string]*notice
	queued  []*notice
	busy    bool
	turn    int
	// Starts the work, apart from whoever asked for it.
	run func(work func())
	// Set once the application is ending, and closed when all is done.
	ended    bool
	finished chan struct{}
	// What waits to be shown together, by conversation. See burst.go.
	bursts map[conversation]*burst
	// Whether messages keep their words to themselves, and what they say in place
	// of them, if anything. See HideWords.
	hidden  bool
	instead string

	// The last answer to one, and when it came. See again.
	last   notifications.NotificationResponse
	lastAt time.Time

	// What was pressed and not yet asked for by the interface.
	opening *Target

	// Held while buttons are registered, and apart from mu because macOS may
	// take seconds over it.
	buttons    sync.Mutex
	registered bool
	words      Words
}

/*
Target is the conversation a notification was about, or the update.

Carried through the notification itself rather than looked up when it comes
back: a notification may be activated minutes later, by which time whatever
produced it is long gone, and the alternative — an index of pending
notifications — is state to keep correct for no gain.

Except on Linux, where any program can read what is sent with one: there it is
kept in platform_linux.go for as long as the notification is showing.
*/
type Target struct {
	// Server the conversation is on, since this client may hold several.
	Server string `json:"server"`
	// Room to open.
	Room string `json:"room"`
	// Message to scroll to, where the notification was about one.
	Message string `json:"message,omitempty"`
	// Thread the message is in, by its first message, where it is in one.
	Thread string `json:"thread,omitempty"`
	// Call that is ringing, where the notification is about one.
	Call string `json:"call,omitempty"`
	/*
		Who was signed in to the server when this was shown. Acting on it as
		anybody else would be answering for them.
	*/
	Who string `json:"who,omitempty"`
	// HostedElsewhere is a conversation another server holds, where sending
	// twice posts twice.
	HostedElsewhere bool `json:"hostedElsewhere,omitempty"`
	// Unsent is set on the one saying that a reply was not sent. The words are
	// kept elsewhere: a notification can be dismissed.
	Unsent bool `json:"unsent,omitempty"`
	// Update is set, and the rest empty, on the one saying that a new version
	// is ready.
	Update bool `json:"update,omitempty"`
}

/*
Service is the notifier as the interface calls it.

Wails binds exported methods, so what the webview can reach is exactly what is
declared here: asking for permission, and reporting whether it was given. The
showing itself is done by Go when a message arrives, not asked for by the page.
*/
type Service struct{ notifier *Notifier }

// NewService wraps a notifier for binding.
func NewService(notifier *Notifier) *Service { return &Service{notifier: notifier} }

/*
MayNotify reports whether this machine will show notifications.

So the interface can offer to ask rather than presenting a switch that would do
nothing.
*/
func (s *Service) MayNotify() bool { return s.notifier.Allowed() }

/*
AskToNotify requests permission, once.

Called when somebody turns notifications on rather than at startup: an
application that asks before showing anybody anything is asking about something
they have no opinion on yet, and the usual answer to that is no.
*/
func (s *Service) AskToNotify() (bool, error) { return s.notifier.Ask() }

// UseWords takes the buttons' words in the interface's language.
func (s *Service) UseWords(words Words) { s.notifier.UseWords(words) }

/*
Opening is what was last pressed, once: nil if it has been asked for already.

Asked for by the interface, on hearing that something was pressed and when it
starts, as a press may be what started the application, and nobody was listening
yet.
*/
func (s *Service) Opening() *Target {
	n := s.notifier
	n.mu.Lock()
	defer n.mu.Unlock()
	target := n.opening
	n.opening = nil
	return target
}

// New builds a notifier over the platform's own service.
func New(service Platform) *Notifier {
	notifier := &Notifier{
		service: service, notices: map[string]*notice{}, bursts: map[conversation]*burst{},
		run: func(work func()) { go work() },
	}

	/*
		Registered once, at construction. A response may arrive at any time
		after a notification is shown — including after the window was closed
		and reopened — so there is no later moment at which this could be
		attached without losing some.
	*/
	service.OnNotificationResponse(notifier.handle)
	// Linux says when one is gone. Windows and macOS do not, through Wails.
	if says, ok := service.(interface{ OnClosed(func(identifier string)) }); ok {
		says.OnClosed(notifier.isClosed)
	}

	return notifier
}

/*
OnAction says what to do when a notification is answered.

Called by the application once. Pressing a notification is somebody saying
"show me this", and an application that merely came to the front without going
there would have understood half of it.

What is given must not wait for a server: macOS calls it on the thread that
draws, and Linux before it reads the next answer.
*/
func (n *Notifier) OnAction(do func(Action)) {
	n.mu.Lock()
	defer n.mu.Unlock()
	n.do = do
}

// Open leaves what was pressed for the interface to ask for. The latest press is
// the one somebody is waiting for.
func (n *Notifier) Open(target Target) {
	n.mu.Lock()
	defer n.mu.Unlock()
	n.opening = &target
}

/*
Allowed reports whether this machine will show notifications.

Asks the platform rather than trusting the cache, because somebody may have
changed it in system settings while the application was running — which is
exactly when they would expect it to take effect.
*/
func (n *Notifier) Allowed() bool {
	allowed, err := n.service.CheckNotificationAuthorization()
	if err != nil {
		// A platform that cannot say is treated as refusing. Showing nothing is
		// recoverable; assuming permission that is not there produces errors on
		// every message.
		allowed = false
	}

	n.mu.Lock()
	n.allowed = allowed
	n.mu.Unlock()

	return allowed
}

/*
Ask requests permission, once.

Deliberately not called at startup. An application that asks before it has
shown anybody anything is asking about a thing they have no opinion on yet, and
the usual answer to that is no — which is difficult to undo. The right moment
is after somebody has signed in and would actually receive something.
*/
func (n *Notifier) Ask() (bool, error) {
	n.mu.Lock()
	if n.asked {
		allowed := n.allowed
		n.mu.Unlock()
		return allowed, nil
	}
	n.asked = true
	n.mu.Unlock()

	allowed, err := n.service.RequestNotificationAuthorization()

	n.mu.Lock()
	n.allowed = allowed
	n.mu.Unlock()

	return allowed, err
}

/*
Show displays one notification, without waiting for that.

Silently does nothing where permission was refused. That is not an error to
report: somebody who turned notifications off has said what they want, and an
application complaining about it every time would be arguing with them.

Except about a reply that was not sent, which has to be said somehow: only that
is waited for, and whoever asked is told if it could not be.

A message that comes soon after another in its conversation is shown a little
later, with any others: see burst.go.
*/
func (n *Notifier) Show(title, body string, kind Kind, target Target) error {
	return n.ShowAs(title, body, kind, target, How{})
}

// ShowAs is Show for a message of which more is known.
func (n *Notifier) ShowAs(title, body string, kind Kind, target Target, how How) error {
	one := said{title, body, target, how.Where, how.Missed, how.Several}
	if one.heading() == "" {
		return fmt.Errorf("a notification with no title would show as an empty banner")
	}

	n.mu.Lock()
	if n.ended {
		n.mu.Unlock()
		return nil
	}
	if target.Message != "" && isMessage(target) {
		if n.hidden {
			// They may have been hidden after it was handed over.
			one, kind = one.wordless(n.instead), KindPlain
		}
		if (kind == KindMessage || how.Beside) && n.gather(one, kind, how) {
			n.mu.Unlock()
			return nil
		}
		if n.hidden {
			// It goes by its conversation's name now, as what waits would, and
			// that is older.
			n.forget(func(about conversation) bool {
				return about.server == target.Server && about.room == target.Room
			})
		}
	}
	w := n.put(kind, []said{one}, false)
	var went chan error
	if target.Unsent {
		went = make(chan error, 1)
		w.tell = append(w.tell, went)
	}
	n.mu.Unlock()
	n.start()
	if went != nil {
		return <-went
	}
	return nil
}

// show displays what was said about one target, in one notification.
func (n *Notifier) show(id string, kind Kind, all []said, more bool) error {
	if !n.Allowed() {
		return errNotAllowed
	}
	target := all[len(all)-1].target
	options := notifications.NotificationOptions{
		/*
			Identified by what it is about, so a second notification for the
			same conversation replaces the first rather than stacking. Except
			where somebody may be typing in the first.
		*/
		ID: id,

		/*
			Grouped by conversation, so a desktop environment that stacks
			related notifications stacks these correctly.
		*/
		ThreadID: target.Server + "|" + target.Room,

		/*
			The target travels with the notification and comes back on
			activation. A notification pressed an hour later still knows where
			it was going.
		*/
		Data: target.data(),

		/*
			Ordinary priority. A message is worth interrupting for and is not
			an emergency, and an application that marked its notifications
			time-sensitive would be overriding a judgement that is not its to
			make — which is what quiet hours exist to express.
		*/
		InterruptionLevel: "active",
	}

	var buttons []string
	if kind != KindPlain {
		options.CategoryID = string(kind)
		buttons = n.needButtons(kind)
	}
	// As many of the last as there is room for.
	for from := range all {
		one := all[from]
		if len(all) > 1 {
			one = together(all[from:], more || from > 0)
		}
		options.Title, options.Body = one.counting(all).heading(), one.body
		if sizeOf(options, buttons) <= sizeLimit {
			break
		}
	}

	if kind != KindPlain {
		withButtons := options
		fit(&withButtons, buttons)
		err := n.service.SendNotificationWithActions(withButtons)
		if err == nil {
			return nil
		}
		if errors.As(err, new(notShown)) {
			return err
		}
		options.CategoryID = ""
		// It can still be read, and pressed.
		log.Printf("baraza: a notification is shown without its buttons: %v", err)
	}
	fit(&options, nil)
	return n.service.SendNotification(options)
}

/*
Withdraw takes down the notification about a target, if one is showing.

For a banner that has stopped being true: a call that was answered on another
device, or that the caller gave up on, should not go on saying somebody is
calling. Nothing showing is not an error.
*/
func (n *Notifier) Withdraw(target Target) error {
	n.mu.Lock()
	if w := n.notices[identify(target)]; w != nil {
		n.drop(w)
	}
	n.mu.Unlock()
	n.start()
	return nil
}

/*
TakeDown takes down what was shown to somebody about a server, or to anybody
with nobody named. Windows offers no way to do that; there they stay until they
are dismissed.
*/
func (n *Notifier) TakeDown(server, who string) {
	n.mu.Lock()
	n.forget(func(about conversation) bool {
		return about.server == server && (who == "" || about.who == who)
	})
	n.dropAll(func(w *notice) bool {
		return w.target().Server == server && (who == "" || w.target().Who == who)
	})
	n.mu.Unlock()
	n.start()
}

/*
again reports whether an answer is the one that just came, delivered twice.
Called with the lock held.

Only within moments: the same words may well be typed in answer to the same
notification later, where the system keeps it.
*/
func (n *Notifier) again(response notifications.NotificationResponse) bool {
	same := reflect.DeepEqual(n.last, response) && time.Since(n.lastAt) < 3*time.Second
	n.last, n.lastAt = response, time.Now()
	return same
}

/*
handle takes an answered notification back to what it was about.

Runs on whatever goroutine the platform delivers on, which is why the callback
is read under the lock rather than captured.
*/
func (n *Notifier) handle(result notifications.NotificationResult) {
	if result.Error != nil {
		return
	}

	target := targetFrom(result.Response.UserInfo)

	n.mu.Lock()
	do := n.do
	again := n.again(result.Response)
	n.mu.Unlock()

	if do == nil || again {
		return
	}

	// Nothing to open. A notification with no room is one this did not send,
	// and guessing where to go would be worse than staying put.
	if target.Room == "" && !target.Update {
		return
	}

	action := actionFrom(result.Response, target)
	do(action)
	n.answered(action)
}

/*
identify names a notification by what it is about, so a later one for the same
conversation replaces it. One that offers a reply is named by its message too.

Except a call, which is declined rather than answered and is taken down when it
stops ringing, and a reply that was not sent, which has to be seen. And what is
about no message, as an event's reminder is: what is written in the event's
conversation is not to take its place, nor the other way round.
*/
func identify(target Target) string {
	switch {
	case target.Update:
		return "baraza:update"
	case target.Unsent:
		return "baraza:unsent:" + target.Server + ":" + target.Room + ":" + target.Message
	case target.Call != "":
		return "baraza:call:" + target.Server + ":" + target.Call
	}
	if target.Message == "" {
		return "baraza:about:" + target.Server + ":" + target.Room
	}
	return "baraza:" + target.Server + ":" + target.Room
}
