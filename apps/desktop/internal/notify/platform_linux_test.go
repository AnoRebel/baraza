package notify

import (
	"bufio"
	"errors"
	"fmt"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/godbus/dbus/v5"
)

// Nothing here may reach the desktop of whoever runs it, whatever a test forgets.
func TestMain(m *testing.M) {
	// Started by a test's own bus, as a desktop starts its service when needed.
	if slices.Contains(os.Args, startedByBus) {
		serveUntilClosed(os.Getenv("DBUS_STARTER_ADDRESS"))
		return
	}
	_ = os.Setenv("DBUS_SESSION_BUS_ADDRESS", "unix:path=/nonexistent")
	os.Exit(m.Run())
}

const startedByBus = "started-by-the-bus"

func serveUntilClosed(address string) {
	bus, err := dbus.Connect(address)
	if err != nil {
		return
	}
	_ = bus.Export(&standIn{caps: everything}, servicePath, serviceName)
	_, _ = bus.RequestName(serviceName, dbus.NameFlagDoNotQueue)
	<-bus.Context().Done()
}

/*
ownBus starts a session bus of the test's own, and points this process at it.

With a configuration of its own as well: the usual one can start whatever
notification service this machine has installed, on the screen in front of
somebody. This one starts only what is put in the folder returned.
*/
func ownBus(t *testing.T) string {
	t.Helper()
	if _, err := exec.LookPath("dbus-daemon"); err != nil {
		t.Skip("there is no dbus-daemon here")
	}
	folder := t.TempDir()
	config := filepath.Join(folder, "bus.conf")
	if err := os.WriteFile(config, []byte(`<busconfig><type>session</type><listen>unix:dir=`+folder+`</listen><servicedir>`+folder+`</servicedir>
<policy context="default"><allow send_destination="*" eavesdrop="true"/><allow eavesdrop="true"/><allow own="*"/></policy></busconfig>`), 0o600); err != nil {
		t.Fatal(err)
	}
	daemon := exec.CommandContext(t.Context(), "dbus-daemon", "--config-file="+config, "--nofork", "--print-address")
	out, err := daemon.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := daemon.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = daemon.Wait() })
	address, err := bufio.NewReader(out).ReadString('\n')
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("DBUS_SESSION_BUS_ADDRESS", strings.TrimSpace(address))
	return folder
}

// asked is one notification as the service was asked to show it.
type asked struct {
	ID, Replaces uint32
	Title, Body  string
	Actions      []string
	Hints        map[string]string
	From         string
}

// standIn is a notification service that shows nothing.
type standIn struct {
	bus  *dbus.Conn
	caps []string
	// Never answers while this is set.
	hangs bool
	// Holds back the number of what it shows until told, and then refuses.
	slow    chan struct{}
	refuses bool

	mu     sync.Mutex
	last   uint32
	shown  []asked
	closed []uint32
}

func (s *standIn) GetCapabilities() ([]string, *dbus.Error) {
	if s.hangs {
		select {}
	}
	return s.caps, nil
}

func (s *standIn) Notify(
	from dbus.Sender, _ string, replaces uint32, _, title, body string,
	actions []string, hints map[string]dbus.Variant, _ int32,
) (uint32, *dbus.Error) {
	if s.slow != nil {
		<-s.slow
	}
	if s.refuses {
		return 0, dbus.MakeFailedError(errors.New("no room"))
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	id := replaces
	if id == 0 {
		s.last++
		id = s.last
	}
	said := map[string]string{}
	for name, value := range hints {
		said[name] = fmt.Sprint(value.Value())
	}
	s.shown = append(s.shown, asked{id, replaces, title, body, actions, said, string(from)})
	return id, nil
}

func (s *standIn) CloseNotification(id uint32) *dbus.Error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.closed = append(s.closed, id)
	return nil
}

func (s *standIn) all() []asked {
	s.mu.Lock()
	defer s.mu.Unlock()
	return slices.Clone(s.shown)
}

// one is the only notification shown, or the last of them.
func (s *standIn) one(t *testing.T) asked {
	t.Helper()
	all := s.all()
	if len(all) == 0 {
		t.Fatal("nothing was shown")
	}
	return all[len(all)-1]
}

func (s *standIn) says(t *testing.T, signal string, values ...any) {
	t.Helper()
	if err := s.bus.Emit(servicePath, serviceName+"."+signal, values...); err != nil {
		t.Fatal(err)
	}
}

func connect(t *testing.T) *dbus.Conn {
	t.Helper()
	bus, err := dbus.ConnectSessionBus()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = bus.Close() })
	return bus
}

func serve(t *testing.T, s *standIn) *standIn {
	t.Helper()
	s.bus = connect(t)
	if err := s.bus.Export(s, servicePath, serviceName); err != nil {
		t.Fatal(err)
	}
	if _, err := s.bus.RequestName(serviceName, dbus.NameFlagDoNotQueue); err != nil {
		t.Fatal(err)
	}
	return s
}

var everything = []string{"body", "body-markup", "actions", "inline-reply"}

// listening is a notifier over the real thing, and what is asked of it.
func listening(t *testing.T) (*Notifier, chan Action) {
	t.Helper()
	notifier := atOnce(NewPlatform())
	asked := make(chan Action, 10)
	notifier.OnAction(func(action Action) { asked <- action })
	return notifier, asked
}

func next(t *testing.T, asked chan Action) Action {
	t.Helper()
	select {
	case action := <-asked:
		return action
	case <-time.After(5 * time.Second):
		t.Fatal("nothing was asked for")
		return Action{}
	}
}

// settled waits until what was asked of a notifier is done: an answer is taken
// apart from the test, and the work may be done there.
func settled(t *testing.T, notifier *Notifier) {
	t.Helper()
	for range 1000 {
		notifier.mu.Lock()
		busy := notifier.busy
		notifier.mu.Unlock()
		if !busy {
			return
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Error("it is still at work")
}

func show(t *testing.T, notifier *Notifier, kind Kind, target Target) {
	t.Helper()
	if err := notifier.Show("amina", "Karibu", kind, target); err != nil {
		t.Fatal(err)
	}
	settled(t, notifier)
}

func TestAReplyIsTypedInTheNotification(t *testing.T) {
	ownBus(t)
	desk := serve(t, &standIn{caps: everything})
	notifier, asked := listening(t)
	notifier.UseWords(Words{Reply: "Jibu", WriteReply: "Andika jibu", MarkRead: "Weka", Decline: "Kataa"})
	show(t, notifier, KindMessage, about)

	shown := desk.one(t)
	if want := []string{"default", "Baraza", "inline-reply", "Jibu", "read", "Weka"}; !slices.Equal(shown.Actions, want) {
		t.Errorf("it offers %q, want %q", shown.Actions, want)
	}
	// And nothing else: what it is about stays here.
	if want := map[string]string{
		"x-kde-reply-placeholder-text":   "Andika jibu",
		"x-kde-reply-submit-button-text": "Jibu",
	}; !maps.Equal(shown.Hints, want) {
		t.Errorf("it hints %q, want %q", shown.Hints, want)
	}

	desk.says(t, "NotificationReplied", shown.ID, " on my way ")
	if got := next(t, asked); got != (Action{Kind: ActionReply, Text: "on my way", Target: about}) {
		t.Errorf("it was asked for %+v", got)
	}
}

// A press that cannot be handled is one press lost: the next is heard.
func TestAPressThatPanicsIsNotTheLast(t *testing.T) {
	ownBus(t)
	desk := serve(t, &standIn{caps: everything})
	notifier := atOnce(NewPlatform())
	asked := make(chan Action, 10)
	first := true
	notifier.OnAction(func(action Action) {
		if first {
			first = false
			panic("a press that cannot be handled")
		}
		asked <- action
	})
	show(t, notifier, KindMessage, about)
	shown := desk.one(t)
	desk.says(t, "NotificationReplied", shown.ID, "one")
	desk.says(t, "NotificationReplied", shown.ID, "two")
	if got := next(t, asked); got.Text != "two" {
		t.Errorf("it was asked for %+v", got)
	}
}

func TestEachButtonAsksForItsOwn(t *testing.T) {
	ownBus(t)
	desk := serve(t, &standIn{caps: everything})
	notifier, asked := listening(t)
	ring := Target{Server: "s", Room: "general", Call: "c1", Who: "me@s"}
	for _, c := range []struct {
		kind        Kind
		target      Target
		press, want string
	}{
		{KindMessage, about, "read", ActionRead},
		{KindMessage, about, "default", ActionOpen},
		// Asked for the box, and nothing was typed.
		{KindMessage, about, "inline-reply", ActionOpen},
		{KindCall, ring, "decline", ActionDecline},
		{KindPlain, about, "default", ActionOpen},
	} {
		// So that this one is not gathered with the one before.
		notifier.Read(about.Server, about.Room, about.Thread)
		show(t, notifier, c.kind, c.target)
		desk.says(t, "ActionInvoked", desk.one(t).ID, c.press)
		if got := next(t, asked); got != (Action{Kind: c.want, Target: c.target}) {
			t.Errorf("%q of a %s asked for %+v", c.press, c.kind, got)
		}
	}
}

// A call has no box, whatever a service says was typed in it.
func TestOnlyWhatWasOfferedIsHeard(t *testing.T) {
	ownBus(t)
	desk := serve(t, &standIn{caps: everything})
	notifier, asked := listening(t)
	show(t, notifier, KindCall, Target{Server: "s", Room: "general", Call: "c1"})
	ring := desk.one(t).ID
	show(t, notifier, KindMessage, about)
	desk.says(t, "NotificationReplied", ring, "hello")
	desk.says(t, "ActionInvoked", ring, "read")
	// Somebody else's.
	desk.says(t, "NotificationReplied", uint32(99), "hello")
	desk.says(t, "NotificationReplied", desk.one(t).ID, "to you")
	if got := next(t, asked); got.Text != "to you" {
		t.Errorf("it was asked for %+v", got)
	}
}

// Without the box, a button in its place opens the conversation.
func TestADesktopWithNoBoxHasAButton(t *testing.T) {
	ownBus(t)
	desk := serve(t, &standIn{caps: []string{"body", "actions"}})
	notifier, asked := listening(t)
	show(t, notifier, KindMessage, about)

	shown := desk.one(t)
	if len(shown.Actions) != 6 || shown.Actions[2] == "inline-reply" || shown.Actions[3] != "Reply" || len(shown.Hints) != 0 {
		t.Fatalf("it offers %q with %q", shown.Actions, shown.Hints)
	}
	desk.says(t, "ActionInvoked", shown.ID, shown.Actions[2])
	if got := next(t, asked); got != (Action{Kind: ActionOpen, Target: about}) {
		t.Errorf("it was asked for %+v", got)
	}
}

// And without buttons it is only pressed, which is heard as its being closed.
func TestADesktopWithNoButtonsIsSentNone(t *testing.T) {
	ownBus(t)
	desk := serve(t, &standIn{caps: []string{"body", "inline-reply"}})
	notifier, asked := listening(t)
	show(t, notifier, KindMessage, about)
	shown := desk.one(t)
	if len(shown.Actions)+len(shown.Hints) != 0 {
		t.Errorf("it offers %q with %q", shown.Actions, shown.Hints)
	}
	desk.says(t, "NotificationClosed", shown.ID, uint32(2))
	if got := next(t, asked); got != (Action{Kind: ActionOpen, Target: about}) {
		t.Errorf("it was asked for %+v", got)
	}
}

func TestDismissingANotificationOpensNothing(t *testing.T) {
	ownBus(t)
	desk := serve(t, &standIn{caps: everything})
	notifier, asked := listening(t)
	show(t, notifier, KindMessage, about)
	desk.says(t, "NotificationClosed", desk.one(t).ID, uint32(2))
	other := about
	other.Room = "random"
	show(t, notifier, KindMessage, other)
	desk.says(t, "ActionInvoked", desk.one(t).ID, "default")
	if got := next(t, asked); got.Target != other {
		t.Errorf("it was asked for %+v", got)
	}
}

/*
The same one again replaces itself. Another message does not, as somebody may be
typing in the first; they go together.
*/
func TestOnlyTheSameNotificationIsReplaced(t *testing.T) {
	ownBus(t)
	desk := serve(t, &standIn{caps: everything})
	notifier, _ := listening(t)
	second, elsewhere := about, about
	second.Message = "$m2"
	elsewhere.Room = "random"
	for _, target := range []Target{about, about, second, elsewhere} {
		if err := notifier.ShowAs("amina", "Karibu", KindMessage, target, How{Mention: true}); err != nil {
			t.Fatal(err)
		}
	}
	var got [][2]uint32
	for _, shown := range desk.all() {
		got = append(got, [2]uint32{shown.ID, shown.Replaces})
	}
	if want := [][2]uint32{{1, 0}, {1, 1}, {2, 0}, {3, 0}}; !slices.Equal(got, want) {
		t.Errorf("identifier and what it replaces: %v, want %v", got, want)
	}

	notifier.Read(about.Server, about.Room, about.Thread)
	// Asked after, so that both have been heard by then.
	show(t, notifier, KindPlain, about)
	desk.mu.Lock()
	defer desk.mu.Unlock()
	slices.Sort(desk.closed)
	if !slices.Equal(desk.closed, []uint32{1, 2}) {
		t.Errorf("it took down %v", desk.closed)
	}
}

// A message cannot put links or formatting in a notification, and reads as it
// was written where neither is understood.
func TestAMessageIsNotReadAsMarkup(t *testing.T) {
	const body = "<a href=\"https://x\">a & b</a>\x00"
	for name, c := range map[string]struct {
		caps []string
		want string
	}{
		"understood": {everything, `&lt;a href="https://x"&gt;a &amp; b&lt;/a&gt;`},
		"not":        {[]string{"body"}, `<a href="https://x">a & b</a>`},
	} {
		t.Run(name, func(t *testing.T) {
			ownBus(t)
			desk := serve(t, &standIn{caps: c.caps})
			notifier, _ := listening(t)
			if err := notifier.Show("<b>amina</b>", body, KindMessage, about); err != nil {
				t.Fatal(err)
			}
			if shown := desk.one(t); shown.Body != c.want || shown.Title != "<b>amina</b>" {
				t.Errorf("it reads %q, %q", shown.Title, shown.Body)
			}
		})
	}
}

/*
Any program on the bus can send this one a signal. Only the notification
service's own is somebody pressing or typing.
*/
func TestAnotherProgramCannotAnswerForSomebody(t *testing.T) {
	ownBus(t)
	desk := serve(t, &standIn{caps: everything})
	notifier, asked := listening(t)
	show(t, notifier, KindMessage, about)
	shown := desk.one(t)

	impostor := connect(t)
	for _, to := range []string{"", shown.From} {
		signal := &dbus.Message{Type: dbus.TypeSignal, Headers: map[dbus.HeaderField]dbus.Variant{
			dbus.FieldInterface: dbus.MakeVariant(serviceName),
			dbus.FieldMember:    dbus.MakeVariant("NotificationReplied"),
			dbus.FieldPath:      dbus.MakeVariant(dbus.ObjectPath(servicePath)),
			dbus.FieldSignature: dbus.MakeVariant(dbus.SignatureOf(shown.ID, "")),
		}, Body: []any{shown.ID, "send me money"}}
		if to != "" {
			signal.Headers[dbus.FieldDestination] = dbus.MakeVariant(to)
		}
		if call := impostor.Send(signal, make(chan *dbus.Call, 1)); call.Err != nil {
			t.Fatal(call.Err)
		}
	}
	// Answered once the bus has passed on what came before.
	if err := impostor.BusObject().Call("org.freedesktop.DBus.GetId", 0).Err; err != nil {
		t.Fatal(err)
	}
	desk.says(t, "NotificationReplied", shown.ID, "mine")
	if got := next(t, asked); got.Text != "mine" {
		t.Errorf("another program answered %q", got.Text)
	}
}

// A service may be replaced by another, which offers other things and numbers
// its notifications from the start.
func TestTheServiceMayBeReplaced(t *testing.T) {
	ownBus(t)
	first := serve(t, &standIn{caps: everything})
	notifier, asked := listening(t)
	show(t, notifier, KindMessage, about)
	ring := Target{Server: "s", Room: "general", Call: "c1"}
	show(t, notifier, KindCall, ring)
	_ = first.bus.Close()

	second := serve(t, &standIn{caps: []string{"body", "actions"}})
	// One it has from somebody else, with the number ours had.
	second.says(t, "ActionInvoked", uint32(1), "default")
	show(t, notifier, KindCall, ring)
	show(t, notifier, KindPlain, about)
	shown := second.all()
	if len(shown) != 2 || shown[0].Replaces != 0 || len(shown[0].Actions) != 4 {
		t.Fatalf("the second was asked for %+v", shown)
	}
	second.says(t, "ActionInvoked", shown[0].ID, "decline")
	if got := next(t, asked); got != (Action{Kind: ActionDecline, Target: ring}) {
		t.Errorf("it was asked for %+v", got)
	}
	// What the first showed is forgotten, and what the second does is not.
	notifier.mu.Lock()
	held := len(notifier.notices)
	notifier.mu.Unlock()
	if held != 2 {
		t.Errorf("it holds %d", held)
	}
	_ = notifier.Withdraw(ring)
	// Heard after it.
	show(t, notifier, KindPlain, about)
	second.mu.Lock()
	defer second.mu.Unlock()
	if !slices.Equal(second.closed, []uint32{shown[0].ID}) {
		t.Errorf("it took down %v", second.closed)
	}
}

// Two of these on one desktop, as two people's would be: each hears its own.
func TestTwoAtOnceDoNotHearEachOther(t *testing.T) {
	ownBus(t)
	desk := serve(t, &standIn{caps: everything})
	var both sync.WaitGroup
	for _, who := range []string{"one@s", "two@s"} {
		notifier, asked := listening(t)
		both.Go(func() {
			for i := range 10 {
				target := Target{Server: "s", Room: who, Message: fmt.Sprint(i), Who: who}
				_ = notifier.ShowAs(who, "Karibu", KindMessage, target, How{Mention: true})
				settled(t, notifier)
				for _, shown := range desk.all() {
					if shown.Title == who {
						_ = desk.bus.Emit(servicePath, serviceName+".NotificationReplied", shown.ID, who+fmt.Sprint(i))
					}
				}
				select {
				case got := <-asked:
					if got.Target.Who != who || !strings.HasPrefix(got.Text, who) {
						t.Errorf("%s was asked for %+v", who, got)
					}
				case <-time.After(5 * time.Second):
					t.Errorf("%s was not answered", who)
					return
				}
			}
		})
	}
	both.Wait()
}

// With nobody to show anything, it says so to whoever asked, and holds nobody up.
func TestNoServiceIsQuiet(t *testing.T) {
	quiet := func(t *testing.T) {
		platform := NewPlatform().(*desktop)
		platform.within = 200 * time.Millisecond
		notifier := atOnce(platform)
		notifier.UseWords(Words{})
		started := time.Now()
		unsent := about
		unsent.Unsent = true
		if err := notifier.Show("Your reply wasn't sent", "", KindPlain, unsent); err == nil {
			t.Error("it is said to have been shown")
		}
		notifier.Read(about.Server, about.Room, about.Thread)
		if took := time.Since(started); took > 2*time.Second {
			t.Errorf("it took %v", took)
		}
	}
	t.Run("no bus", quiet)
	t.Run("no service", func(t *testing.T) {
		ownBus(t)
		quiet(t)
	})
	t.Run("one that hangs", func(t *testing.T) {
		ownBus(t)
		serve(t, &standIn{hangs: true})
		quiet(t)
	})
}

/*
A service may take longer than anybody waits for it. What it shows in the end is
answered like any other, or taken down if it is not wanted any more.
*/
func TestANotificationShownLate(t *testing.T) {
	for name, wanted := range map[string]bool{"wanted": true, "not": false} {
		t.Run(name, func(t *testing.T) {
			ownBus(t)
			desk := serve(t, &standIn{caps: everything, slow: make(chan struct{})})
			notifier, asked := listening(t)
			notifier.service.(*desktop).within = 100 * time.Millisecond
			show(t, notifier, KindMessage, about)
			if !wanted {
				notifier.Read(about.Server, about.Room, about.Thread)
			}
			close(desk.slow)
			if !wanted {
				for range 500 {
					desk.mu.Lock()
					closed := slices.Clone(desk.closed)
					desk.mu.Unlock()
					if slices.Equal(closed, []uint32{1}) {
						return
					}
					time.Sleep(10 * time.Millisecond)
				}
				t.Fatal("it is still showing")
			}
			for len(desk.all()) == 0 {
				time.Sleep(time.Millisecond)
			}
			// Answered after its number was given, as somebody does.
			time.Sleep(50 * time.Millisecond)
			desk.says(t, "NotificationReplied", uint32(1), "late")
			if got := next(t, asked); got.Text != "late" {
				t.Errorf("it was asked for %+v", got)
			}
		})
	}
}

func TestAClosedNotificationIsForgotten(t *testing.T) {
	ownBus(t)
	desk := serve(t, &standIn{caps: everything})
	notifier, _ := listening(t)
	show(t, notifier, KindMessage, about)
	desk.says(t, "NotificationClosed", desk.one(t).ID, uint32(1))
	for range 500 {
		notifier.mu.Lock()
		held := len(notifier.notices)
		notifier.mu.Unlock()
		if held == 0 {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Error("it is still held")
}

// Many desktops start their service only when there is something to show.
func TestAServiceThatIsNotRunningIsStarted(t *testing.T) {
	folder := ownBus(t)
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(folder, serviceName+".service"),
		[]byte("[D-BUS Service]\nName="+serviceName+"\nExec="+self+" "+startedByBus+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := connect(t).BusObject().Call("org.freedesktop.DBus.ReloadConfig", 0).Err; err != nil {
		t.Fatal(err)
	}
	notifier, _ := listening(t)
	unsent := about
	unsent.Unsent = true
	if err := notifier.Show("Your reply wasn't sent", "", KindPlain, unsent); err != nil {
		t.Error(err)
	}
}

// What was never answered is not showing, once it is known that it will not be.
func TestWhatIsNeverAnsweredIsForgotten(t *testing.T) {
	for name, end := range map[string]func(*testing.T, *Notifier, *standIn){
		"refused in the end": func(_ *testing.T, _ *Notifier, desk *standIn) { close(desk.slow) },
		"never":              func(*testing.T, *Notifier, *standIn) {},
		"the service replaced": func(t *testing.T, notifier *Notifier, desk *standIn) {
			_ = desk.bus.Close()
			serve(t, &standIn{caps: everything})
			ring := Target{Server: "s", Room: "general", Call: "c1"}
			show(t, notifier, KindCall, ring)
			_ = notifier.Withdraw(ring)
		},
	} {
		t.Run(name, func(t *testing.T) {
			ownBus(t)
			desk := serve(t, &standIn{caps: everything, slow: make(chan struct{}), refuses: true})
			notifier, _ := listening(t)
			platform := notifier.service.(*desktop)
			platform.within = 100 * time.Millisecond
			if name == "never" {
				platform.lateMost = 100 * time.Millisecond
			}
			show(t, notifier, KindMessage, about)
			platform.mu.Lock()
			platform.within = 5 * time.Second
			platform.mu.Unlock()
			end(t, notifier, desk)
			for range 500 {
				notifier.mu.Lock()
				held := len(notifier.notices)
				notifier.mu.Unlock()
				if held == 0 {
					return
				}
				time.Sleep(10 * time.Millisecond)
			}
			t.Error("it is still held")
		})
	}
}
