package notify

import (
	"context"
	"maps"
	"slices"
	"strings"
	"sync"
	"time"
	"unicode"

	"github.com/godbus/dbus/v5"
	"github.com/wailsapp/wails/v3/pkg/application"
	"github.com/wailsapp/wails/v3/pkg/services/notifications"

	"github.com/AnoRebel/baraza/apps/desktop/internal/guard"
)

/*
The notification service every desktop has under this name.
https://specifications.freedesktop.org/notification/latest/
*/
const (
	serviceName = "org.freedesktop.Notifications"
	servicePath = "/org/freedesktop/Notifications"
)

/*
actionInlineReply is a box to type in, which is KDE's own and in no
specification. A service that has one lists this name among what it can do, shows
the box for an action of this name, and says what was typed in a signal of its
own, NotificationReplied.
https://invent.kde.org/plasma/plasma-workspace/-/blob/master/libnotificationmanager/notification.cpp
*/
const actionInlineReply = "inline-reply"

/*
desktop shows notifications on Linux.

Its own, as the one Wails has cannot show a box to type in, and takes any
program's word for what somebody pressed.

Nothing is sent but what is to be read: what a notification is about stays here,
where other programs cannot see it, and is forgotten when this one ends.
*/
type desktop struct {
	// within is how long showing one may take in all, with a service that has to
	// be started, or that has stopped answering.
	within time.Duration
	// lateMost is how long after asking for one its number is still of use.
	lateMost time.Duration

	buttons sync.Mutex
	kinds   map[string]notifications.NotificationCategory

	// Held while one is being shown, so that what is heard about it at once is
	// not taken for somebody else's.
	mu      sync.Mutex
	respond func(notifications.NotificationResult)
	bus     *dbus.Conn
	// Which program is the service now, by the name that only it can have, and
	// what it can do.
	owner string
	can   []string
	// What it is showing for us, by its own numbers.
	showing map[uint32]delivered
	// What it was asked to show and has not answered, by identifier.
	late map[string]*dbus.Call
	// Told when one is gone. See OnClosed.
	closed func(identifier string)
}

type delivered struct {
	options notifications.NotificationOptions
	// What each action it was given stands for.
	actions map[string]string
	// When it was first shown, as the bus counts. Its number may have been
	// another program's before that.
	since dbus.Sequence
}

// NewPlatform is this machine's notification service.
func NewPlatform() Platform {
	return &desktop{
		within: 5 * time.Second, lateMost: 10 * time.Minute,
		kinds: map[string]notifications.NotificationCategory{},
	}
}

// Services are what has to run beside it, which is nothing.
func Services() []application.Service { return nil }

// There is no permission to ask for. Whether anything is shown is the desktop's
// to decide, and it does not say.
func (d *desktop) CheckNotificationAuthorization() (bool, error)   { return true, nil }
func (d *desktop) RequestNotificationAuthorization() (bool, error) { return true, nil }

func (d *desktop) OnNotificationResponse(respond func(notifications.NotificationResult)) {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.respond = respond
}

// OnClosed says what to do when one is gone, however that came about.
func (d *desktop) OnClosed(closed func(identifier string)) {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.closed = closed
}

func (d *desktop) RegisterNotificationCategory(kind notifications.NotificationCategory) error {
	d.buttons.Lock()
	defer d.buttons.Unlock()
	d.kinds[kind.ID] = kind
	return nil
}

func (d *desktop) SendNotification(options notifications.NotificationOptions) error {
	return d.send(options, notifications.NotificationCategory{})
}

func (d *desktop) SendNotificationWithActions(options notifications.NotificationOptions) error {
	d.buttons.Lock()
	kind := d.kinds[options.CategoryID]
	d.buttons.Unlock()
	return d.send(options, kind)
}

func (d *desktop) send(options notifications.NotificationOptions, kind notifications.NotificationCategory) error {
	d.mu.Lock()
	defer d.mu.Unlock()
	ctx, done := context.WithTimeout(context.Background(), d.within)
	defer done()
	if err := d.reach(ctx, options.ID); err != nil {
		return notShown{err}
	}

	// In pairs: a name, and what the button says. What pressing the notification
	// itself does is called the application's name where a desktop shows it.
	offered := []string{}
	stands := map[string]string{}
	hints := map[string]dbus.Variant{}
	offer := func(name, says, means string) {
		offered = append(offered, name, says)
		stands[name] = means
	}
	if slices.Contains(d.can, "actions") {
		offer("default", "Baraza", notifications.DefaultActionIdentifier)
		switch {
		case kind.HasReplyField && slices.Contains(d.can, actionInlineReply):
			offer(actionInlineReply, kind.ReplyButtonTitle, buttonReply)
			hints["x-kde-reply-placeholder-text"] = dbus.MakeVariant(kind.ReplyPlaceholder)
			hints["x-kde-reply-submit-button-text"] = dbus.MakeVariant(kind.ReplyButtonTitle)
		case kind.HasReplyField:
			// With no box, a button in its place, which opens the conversation.
			offer(buttonReply, kind.ReplyButtonTitle, buttonReply)
		}
		for _, action := range kind.Actions {
			offer(action.ID, action.Title, action.ID)
		}
	}

	var replaces uint32
	for shown, one := range d.showing {
		if one.options.ID == options.ID {
			replaces = shown
		}
	}
	body := printable(options.Body)
	if slices.Contains(d.can, "body-markup") {
		body = asWritten.Replace(body)
	}
	call := d.bus.Object(d.owner, servicePath).Go(serviceName+".Notify", 0, make(chan *dbus.Call, 1),
		"Baraza", replaces, "", printable(options.Title), body, offered, hints, int32(-1))
	one := delivered{options: options, actions: stands}
	delete(d.late, options.ID)
	select {
	case <-call.Done:
		return d.answered(call, one, replaces)
	case <-ctx.Done():
	}
	d.late[options.ID] = call
	owner := d.owner
	go func() {
		answered := false
		select {
		case <-call.Done:
			answered = true
		case <-time.After(d.lateMost):
			// Nobody is still looking for it.
		}
		d.mu.Lock()
		defer d.mu.Unlock()
		wanted := d.late[options.ID] == call
		if wanted {
			delete(d.late, options.ID)
		}
		switch {
		case d.owner != owner:
		case wanted:
			if !answered || d.answered(call, one, replaces) != nil {
				d.isGone(options.ID)
			}
		case !answered:
		default:
			var id uint32
			// It may be the number of the one that took its place.
			if call.Store(&id) == nil {
				if _, taken := d.showing[id]; !taken {
					d.close(id)
				}
			}
		}
	}()
	return notShown{errLate}
}

// answered keeps the number that the service gave to one it shows. Called with
// the lock held.
func (d *desktop) answered(call *dbus.Call, one delivered, replaces uint32) error {
	var id uint32
	if err := call.Store(&id); err != nil {
		return notShown{err}
	}
	one.since = call.ResponseSequence
	if before, again := d.showing[replaces]; again && replaces == id {
		one.since = before.since
	}
	delete(d.showing, replaces)
	d.showing[id] = one
	return nil
}

// isGone says that one is not showing, unless an earlier one of the same name
// still is. Called with the lock held.
func (d *desktop) isGone(identifier string) {
	for _, one := range d.showing {
		if one.options.ID == identifier {
			return
		}
	}
	if d.closed != nil {
		d.closed(identifier)
	}
}

func (d *desktop) close(id uint32) {
	// Without waiting to hear that it is gone.
	_ = d.bus.Object(d.owner, servicePath).
		Call(serviceName+".CloseNotification", dbus.FlagNoReplyExpected, id).Err
}

/*
RemoveDeliveredNotification takes one down, without waiting to hear that it is
gone. Nothing showing is not an error.
*/
func (d *desktop) RemoveDeliveredNotification(identifier string) error {
	d.mu.Lock()
	defer d.mu.Unlock()
	// Taken down when its number comes, if it is not here yet.
	delete(d.late, identifier)
	for id, one := range d.showing {
		if one.options.ID == identifier {
			delete(d.showing, id)
			d.close(id)
		}
	}
	return nil
}

/*
reach finds the notification service, connecting first where that is needed.
Called with the lock held.

Asked each time: a desktop may start its service late, or change it for another,
which can do other things and knows nothing of what the last one showed. All of
that is gone, but for the one that is about to be shown again.
*/
func (d *desktop) reach(ctx context.Context, again string) error {
	if d.bus == nil || !d.bus.Connected() {
		bus, err := dial(ctx)
		if err != nil {
			return err
		}
		signals := make(chan *dbus.Signal, 16)
		bus.Signal(signals)
		go func() {
			for signal := range signals {
				guard.Run("a press on a notification", func() { d.hear(signal) })
			}
		}()
		d.bus, d.owner = bus, ""
	}

	ask := func() (owner string, err error) {
		err = d.bus.BusObject().CallWithContext(ctx, "org.freedesktop.DBus.GetNameOwner", 0, serviceName).Store(&owner)
		return owner, err
	}
	owner, err := ask()
	if err != nil {
		// Many are only started when somebody has something to show.
		started := d.bus.BusObject().CallWithContext(ctx, "org.freedesktop.DBus.StartServiceByName", 0, serviceName, uint32(0))
		if started.Err != nil {
			return started.Err
		}
		if owner, err = ask(); err != nil {
			return err
		}
	}
	if owner == d.owner {
		return nil
	}
	var can []string
	if err := d.bus.Object(owner, servicePath).CallWithContext(ctx, serviceName+".GetCapabilities", 0).Store(&can); err != nil {
		return err
	}
	gone := slices.Collect(maps.Keys(d.late))
	for _, one := range d.showing {
		gone = append(gone, one.options.ID)
	}
	d.owner, d.can = owner, can
	d.showing, d.late = map[uint32]delivered{}, map[string]*dbus.Call{}
	for _, identifier := range gone {
		if identifier != again {
			d.isGone(identifier)
		}
	}
	return nil
}

/*
dial connects to the session bus and listens to the notification service.

Never starting a bus where there is none, which the library's usual way does.
The limit is only on getting there, and the connection outlives it.
*/
func dial(ctx context.Context) (*dbus.Conn, error) {
	living, end := context.WithCancel(context.Background())
	stop := context.AfterFunc(ctx, end)
	bus, err := dbus.SessionBusPrivateNoAutoStartup(dbus.WithContext(living))
	if err == nil {
		err = bus.Auth(nil)
	}
	if err == nil {
		err = bus.Hello()
	}
	if err == nil {
		err = bus.AddMatchSignalContext(ctx, dbus.WithMatchSender(serviceName), dbus.WithMatchInterface(serviceName))
	}
	if !stop() && err == nil {
		err = ctx.Err()
	}
	if err != nil {
		end()
		return nil, err
	}
	return bus, nil
}

/*
hear takes what the service says of one of ours.

Only from the program that was asked to show it, by the name the bus gives each
and no other can take. Any program may send a signal straight to this one, past
what was asked to listen to, and it would be answering in somebody's name.
*/
func (d *desktop) hear(signal *dbus.Signal) {
	if len(signal.Body) != 2 {
		return
	}
	id, _ := signal.Body[0].(uint32)
	said, _ := signal.Body[1].(string)

	d.mu.Lock()
	one, ours := d.showing[id]
	respond, closed := d.respond, d.closed
	gone := false
	if !ours || signal.Sender != d.owner || signal.Sequence < one.since {
		d.mu.Unlock()
		return
	}
	means, typed := "", ""
	switch signal.Name {
	case serviceName + ".ActionInvoked":
		means = one.actions[said]
	case serviceName + ".NotificationReplied":
		means, typed = one.actions[actionInlineReply], said
	case serviceName + ".NotificationClosed":
		delete(d.showing, id)
		gone = true
		// Where there are no buttons, this is all that is heard of a press, and
		// it cannot be told from being dismissed.
		if why, _ := signal.Body[1].(uint32); why == 2 && len(one.actions) == 0 {
			means = notifications.DefaultActionIdentifier
		}
	}
	d.mu.Unlock()

	if gone && closed != nil {
		closed(one.options.ID)
	}
	if means == "" || respond == nil {
		return
	}
	respond(notifications.NotificationResult{Response: notifications.NotificationResponse{
		ID:               one.options.ID,
		ActionIdentifier: means,
		CategoryID:       one.options.CategoryID,
		Title:            one.options.Title,
		Body:             one.options.Body,
		UserText:         typed,
		UserInfo:         maps.Clone(one.options.Data),
	}})
}

// asWritten keeps a message's own marks from being read as links or formatting.
var asWritten = strings.NewReplacer("&", "&amp;", "<", "&lt;", ">", "&gt;")

// printable leaves out what the bus refuses to carry, and what a service that
// reads markup may stop at.
func printable(text string) string {
	return strings.Map(func(r rune) rune {
		if unicode.IsControl(r) && r != '\n' && r != '\t' {
			return -1
		}
		return r
	}, text)
}
