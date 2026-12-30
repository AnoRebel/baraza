// Package notify decides who is told about a message, and remembers it.
//
// Notifications are stored rather than only pushed, which is what makes them
// work across devices: one read on a phone withdraws what a laptop is showing,
// and a client that was closed finds what it missed on return.
package notify

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"regexp"
	"slices"
	"strings"
	"time"
	"uuid"

	"github.com/jackc/pgx/v5"

	"github.com/AnoRebel/baraza/server/internal/db"
	"github.com/AnoRebel/baraza/server/internal/db/dbgen"
	"github.com/AnoRebel/baraza/server/internal/events"
	"github.com/AnoRebel/baraza/server/internal/markup"
)

// Level is how much a person wants to hear about a conversation.
type Level string

const (
	// LevelAll notifies on every message.
	LevelAll Level = "all"
	// LevelMentions notifies only when named. The default, and the useful
	// middle a plain mute lacks: a busy channel somebody still wants pulling
	// into when addressed.
	LevelMentions Level = "mentions"
	// LevelNone never notifies.
	LevelNone Level = "none"
)

// Reason says why a notification was raised, so a client can group and phrase
// them differently.
type Reason string

const (
	ReasonMention Reason = "mention"
	ReasonDirect  Reason = "direct"
	ReasonThread  Reason = "thread"
	// ReasonReaction is somebody reacting to something you wrote.
	ReasonReaction Reason = "reaction"
	// ReasonReply is somebody replying in a thread you started.
	ReasonReply Reason = "reply"
	// ReasonJoin is somebody joining a conversation you are in.
	ReasonJoin Reason = "join"
	// ReasonForward is something you wrote being forwarded elsewhere.
	ReasonForward Reason = "forward"
	// ReasonPin is something you wrote being pinned.
	ReasonPin Reason = "pin"
	// ReasonMissedCall is a call somebody was rung into and did not answer.
	ReasonMissedCall Reason = "missed_call"

	// Events. The detail carries the event's title, so a notification
	// still says what it was about after the event is gone.
	//
	// ReasonEventInvite is being invited to one.
	ReasonEventInvite Reason = "event_invite"
	// ReasonEventReminder is one you are going to starting soon.
	ReasonEventReminder Reason = "event_reminder"
	// ReasonEventChanged is its time or place changing.
	ReasonEventChanged Reason = "event_changed"
	// ReasonEventCancelled is it being called off.
	ReasonEventCancelled Reason = "event_cancelled"
	// ReasonEventPromoted is a place freeing up for somebody waiting.
	ReasonEventPromoted Reason = "event_promoted"
)

// Preference is the setting that applies to one conversation.
type Preference struct {
	Level Level
	// Muted silences notifications without touching unread state. Somebody who
	// mutes a channel is asking not to be interrupted, not to be told nothing
	// happened — the badge still counts.
	Muted bool
}

// Notification is one thing somebody has been told about.
type Notification struct {
	ID      uuid.UUID
	RoomID  uuid.UUID
	EventID string
	Reason  Reason
	Sender  string
	Preview string
	// Actor is who did the thing. The same as Sender for a message, and
	// different for everything else: a reaction's event is the message that
	// was reacted to, whose sender is usually the person being notified.
	Actor string
	// Detail carries what the reason needs — the emoji, for a reaction. Kept
	// on the notification rather than looked up, so a reaction that has since
	// been taken back still explains the notification it raised.
	Detail string

	/*
		Count is how many unread notifications this one stands for.

		One when a notification is its own entry, more when it summarises a
		conversation: ten messages in a busy channel is one thing worth knowing
		about, not ten, and listing each separately buries every other
		conversation under the noisiest one.
	*/
	Count int64
	// Actors is how many different people are behind that count, which is what
	// separates "five from Amina" from "five people replied".
	Actors int64
}

/*
Watching reports whether somebody has a conversation on screen right now.

An interface rather than a direct dependency on the live connection hub,
because notify has no business knowing what a WebSocket is — and because a
server without live connections should still notify rather than fail.
*/
type Watching interface {
	IsWatching(userID, roomID uuid.UUID) bool
}

/*
Silencing reports whether somebody's status says not to interrupt them.

Statuses are the operator's to define, and each carries a flag saying whether
it suppresses notifications — "in a meeting" does, "away" might not. Reading it
here is what makes that flag mean anything.
*/
type Silencing interface {
	SuppressesNotifications(ctx context.Context, userID uuid.UUID) bool
}

// Service raises and reads notifications.
type Service struct {
	queries *dbgen.Queries
	log     *slog.Logger

	// Both optional: a server with neither still notifies, which is what makes
	// them safe to leave unset in a test or a minimal deployment.
	watching  Watching
	silencing Silencing

	// Optional for the same reason: an operator who has generated no keys
	// still gets notifications, in the application, where they have always
	// been.
	pushing Pushing
	// Optional as well, and apart from push: whether keys were generated says
	// nothing about an application that is open.
	telling Telling

	/*
		Both optional, and both about whether a notification reaches a device
		rather than whether it is raised: what is held back here is still
		stored, still counted and still in the list.

		batchWindow is how long after telling somebody about a conversation
		the server holds back from pushing about it again. digestChosen says
		whether somebody has asked for a summary instead of interruptions.
	*/
	batchWindow  func(ctx context.Context) time.Duration
	digestChosen func(ctx context.Context, userID uuid.UUID) bool
}

/*
Pushing tells a device about a notification that has just been raised.

An interface rather than the push service itself, so that deciding who hears
about a message stays independent of how they are reached. This package knows
who and why; it does not know what a VAPID key is.
*/
type Pushing interface {
	// Deliver reaches one person's subscribed devices. Called only for
	// notifications that survived every check here, so all it has left to ask
	// is whether the message is still there for them to read.
	Deliver(ctx context.Context, userID uuid.UUID, about Delivery)
}

/*
Telling reaches the applications somebody has open that raise notifications by
themselves, over the connection they already hold.

Beside Pushing rather than another of it, because the two are not told the same:
a burst is one push, and here it is every message, since such an application
gathers them itself.
*/
type Telling interface {
	// Tell says that somebody is to hear of a message, and why. Like Deliver,
	// it is called only once that has been decided.
	Tell(ctx context.Context, userID uuid.UUID, about Delivery, reason Reason)
}

/*
Delivery is what a raised notification amounts to, for a device.

Where the message was said, and by whom, is known by now and the same for
everybody, so it is carried rather than read again for each person. What it says
is not to be taken from here: it may have been edited, deleted or kept from them
since, so whoever tells them reads that as they do.
*/
type Delivery struct {
	// Sender is who sent it, as a display name.
	Sender string
	// Room is the conversation's name.
	Room string
	// Body is what the sender wrote. What the message says by the time somebody
	// is told of it is for whoever tells them to read.
	Body string
	// RoomID is where activating the notification should go.
	RoomID uuid.UUID
	// EventID names the message, so opening it can land on the right one.
	EventID string
	// ThreadRoot is the root of the thread the message is in, if it is in one.
	ThreadRoot string
	// HostedElsewhere marks a conversation another server hosts.
	HostedElsewhere bool
	// NoReply marks a conversation the application has no place to write in.
	NoReply bool
	// Private marks a conversation whose contents are not already visible to
	// everybody on the server.
	Private bool
}

func NewService(pool *db.Pool, log *slog.Logger) *Service {
	return &Service{queries: dbgen.New(pool), log: log}
}

/*
WithSuppression adds the two reasons a notification is not raised despite being
wanted: the person is looking at the conversation, or their status says not to
interrupt them.

Separate from NewService so that a caller without a live connection hub — a
test, or a server built before this existed — still gets a working service.
*/
func (s *Service) WithSuppression(watching Watching, silencing Silencing) *Service {
	s.watching = watching
	s.silencing = silencing
	return s
}

/*
WithPush adds delivery to devices that are not currently looking at anything.

Separate for the same reason as WithSuppression: a server whose operator has
generated no keys still raises notifications, and a test that does not care
about delivery does not have to construct one.
*/
func (s *Service) WithPush(pushing Pushing) *Service {
	s.pushing = pushing
	return s
}

// WithTelling adds the applications somebody has open; see Telling. Separate
// for the same reason as WithPush, and needing none of what that needs.
func (s *Service) WithTelling(telling Telling) *Service {
	s.telling = telling
	return s
}

/*
WithBatching gathers a burst in one conversation into one push.

The window is read on every notification rather than once, because it is the
operator's to change while the server runs. Separate from NewService for the
reason the others are: a caller that does not care still gets a working
service, which pushes every notification it raises.
*/
func (s *Service) WithBatching(window func(ctx context.Context) time.Duration) *Service {
	s.batchWindow = window
	return s
}

/*
WithDigests holds back pushes for somebody who has chosen a summary instead.

The function answers for one person at the moment of asking, and should answer
no whenever a summary could not actually reach them — a server whose mail has
since been switched off must go back to interrupting people rather than
leaving them with neither.
*/
func (s *Service) WithDigests(chosen func(ctx context.Context, userID uuid.UUID) bool) *Service {
	s.digestChosen = chosen
	return s
}

// summarised reports whether somebody asked for a summary instead of
// interruptions: what is raised for them stays in the list until it is sent.
func (s *Service) summarised(ctx context.Context, userID uuid.UUID) bool {
	return s.digestChosen != nil && s.digestChosen(ctx, userID)
}

// Missed is what somebody was notified of in one conversation while no
// application of theirs could be told.
type Missed struct {
	RoomID uuid.UUID
	// Count is how many messages there were.
	Count int64
	// Messages are the last few of them, newest first.
	Messages []MissedMessage
}

// MissedMessage is one of those, and why they were notified of it.
type MissedMessage struct {
	EventID string
	Reason  Reason
}

// missedEach is how many messages of a conversation are looked at for one that
// may still be shown.
const missedEach = 5

/*
MissedSince is what somebody was notified of since a moment and has not read, by
conversation, the one with the newest message first.

Nothing where they would not be told of it now: their status silences, or they
chose a summary. Whether they still want to hear of a conversation, as WantsAny has
it, and may still read a message, is for whoever tells them to ask, as with a
Delivery: they may have missed many, and are told of few.
*/
func (s *Service) MissedSince(ctx context.Context, userID uuid.UUID, since time.Time) ([]Missed, error) {
	if s.silenced(ctx, userID) || s.summarised(ctx, userID) {
		return nil, nil
	}
	rows, err := s.queries.ListMissedMessages(ctx,
		dbgen.ListMissedMessagesParams{UserID: userID, Since: since, Each: missedEach})
	if err != nil {
		return nil, fmt.Errorf("notify: reading what was missed: %w", err)
	}

	var missed []Missed
	for _, row := range rows {
		if len(missed) == 0 || missed[len(missed)-1].RoomID != row.RoomID {
			missed = append(missed, Missed{RoomID: row.RoomID, Count: row.InRoom})
		}
		last := &missed[len(missed)-1]
		last.Messages = append(last.Messages, MissedMessage{EventID: row.EventID, Reason: Reason(row.Reason)})
	}
	return missed, nil
}

// WantsAny is whether somebody wants to be told of anything in a conversation:
// they have not muted it, nor chosen to hear nothing.
func (s *Service) WantsAny(ctx context.Context, userID, roomID uuid.UUID) bool {
	preference := s.preferenceFor(ctx, userID, roomID)
	return !preference.Muted && preference.Level != LevelNone
}

/*
inBurst reports whether a notification that has been raised is part of a burst,
and should stay in the list rather than being pushed.

They were told about this conversation moments ago and have not read it since,
so the conversation's entry in their list already stands for this message too,
and a second push says nothing the first did not. Being named is news all the
same, unless they just were.
*/
func (s *Service) inBurst(
	ctx context.Context, userID, roomID uuid.UUID, eventID string, reason Reason,
) bool {
	if s.batchWindow == nil {
		return false
	}
	window := s.batchWindow(ctx)
	if window <= 0 {
		return false
	}

	recent, err := s.queries.RecentlyNotifiedInRoom(ctx, dbgen.RecentlyNotifiedInRoomParams{
		UserID:        userID,
		RoomID:        roomID,
		EventID:       eventID,
		MentionsOnly:  reason == ReasonMention,
		WindowSeconds: window.Seconds(),
	})
	if err != nil {
		// Pushing when unsure. A second push about a busy channel is a
		// nuisance; a mention that never arrived is a failure.
		s.log.Debug("cannot tell whether a notification is part of a burst", "error", err)
		return false
	}
	return recent
}

/*
suppressed reports whether a notification should be withheld despite being
wanted.

Checked after the preference, not before: the preference decides whether
somebody wants to hear about this at all, and this decides whether now is the
moment. Both have to say yes.

Unread state is untouched either way. Somebody who was looking at a channel has
read what arrived; somebody whose status silenced it has not, and the badge is
what tells them so when they come back.
*/
func (s *Service) suppressed(ctx context.Context, userID, roomID uuid.UUID) bool {
	return s.watched(userID, roomID) || s.silenced(ctx, userID)
}

// watched is whether somebody has a conversation on screen. A notification for
// a message they just watched arrive is the interruption that teaches people to
// switch notifications off.
func (s *Service) watched(userID, roomID uuid.UUID) bool {
	return s.watching != nil && s.watching.IsWatching(userID, roomID)
}

// silenced is whether somebody's status says not to interrupt them.
func (s *Service) silenced(ctx context.Context, userID uuid.UUID) bool {
	return s.silencing != nil && s.silencing.SuppressesNotifications(ctx, userID)
}

/*
mentionPattern finds an @name in a message.

Deliberately conservative. A pattern that matched too eagerly would notify
somebody every time an email address or a code sample appeared, which teaches
people to ignore notifications — the failure that makes the whole feature
worthless.
*/
var mentionPattern = regexp.MustCompile(`(?:^|\s)@([a-zA-Z0-9._-]{1,64})\b`)

// MentionsIn returns the usernames a message names.
//
// Code is left out: "@Component" in a code sample, or a shell prompt's
// user@host, is somebody quoting code rather than addressing a person. And
// formatting comes off first, so a name made bold still reaches its person.
func MentionsIn(body string) []string {
	matches := mentionPattern.FindAllStringSubmatch(markup.PlainText(markup.WithoutCode(body)), -1)
	if len(matches) == 0 {
		return nil
	}

	// Deduplicated, so naming somebody twice in one message notifies once.
	seen := make(map[string]struct{}, len(matches))
	names := make([]string, 0, len(matches))

	for _, match := range matches {
		name := strings.ToLower(match[1])
		if _, already := seen[name]; already {
			continue
		}
		seen[name] = struct{}{}
		names = append(names, name)
	}

	return names
}

/*
ForMessage raises notifications for a message that has just been sent.

Never notifies the sender about their own message, whatever their settings say.
Somebody who has just typed something knows about it, and a notification for it
is pure noise — this is checked here rather than left to a preference, because
no preference should be able to turn it on.

Failures are logged rather than returned. A message that did not send because a
notification could not be written would be a much worse outcome than a
notification that was missed.
*/
func (s *Service) ForMessage(
	ctx context.Context,
	event dbgen.Event,
	body string,
	recipients []dbgen.ListRoomMembersRow,
	directRoom bool,
) {
	s.forMessage(ctx, event, body, recipients, directRoom, Delivery{}, nil)
}

/*
ForMessageIn is ForMessage for a caller that knows what the conversation is
called.

The names are what a notification says — "Amina in general" — and this package
has only identifiers. Kept as a second entry point rather than a wider one so
that a caller with nothing to add is unchanged.
*/
func (s *Service) ForMessageIn(
	ctx context.Context,
	event dbgen.Event,
	body string,
	recipients []dbgen.ListRoomMembersRow,
	directRoom bool,
	about Delivery,
) {
	s.forMessage(ctx, event, body, recipients, directRoom, about, nil)
}

/*
ForReplyIn is ForMessageIn for a reply in a thread.

A reply reaches the people it names, everybody in a direct conversation, and
the thread's followers — and nobody else. Somebody set to hear everything in a
channel asked for its conversation, not for every aside in every thread of it;
a busy thread would otherwise bury them.
*/
func (s *Service) ForReplyIn(
	ctx context.Context,
	event dbgen.Event,
	body string,
	recipients []dbgen.ListRoomMembersRow,
	directRoom bool,
	about Delivery,
	followers []uuid.UUID,
) {
	following := make(map[uuid.UUID]bool, len(followers))
	for _, id := range followers {
		following[id] = true
	}
	s.forMessage(ctx, event, body, recipients, directRoom, about, following)
}

// forMessage notifies about a message; following is nil for a message in the
// channel, and the thread's followers for a reply.
func (s *Service) forMessage(
	ctx context.Context,
	event dbgen.Event,
	body string,
	recipients []dbgen.ListRoomMembersRow,
	directRoom bool,
	about Delivery,
	following map[uuid.UUID]bool,
) {
	mentioned := MentionsIn(body)

	about.Body = body
	// A message that is only its files says which files, rather than arriving
	// as a blank notification.
	if strings.TrimSpace(body) == "" {
		about.Body = previewOf(event.Content)
	}
	about.RoomID = event.RoomID
	about.EventID = event.ID
	if event.ThreadRootID != nil {
		about.ThreadRoot = *event.ThreadRootID
	}
	about.Private = about.Private || directRoom

	/*
		Pushed once everybody has been told. A push service can be slow, and this
		has only so long: nobody's notification is to wait for somebody else's
		phone.
	*/
	var pushed []uuid.UUID
	for _, member := range recipients {
		// The sender is never told about their own message.
		if event.SenderID != nil && member.ID == *event.SenderID {
			continue
		}

		reason, wanted := s.reasonFor(
			ctx, member.ID, member.Username, event.RoomID, mentioned, directRoom, following)
		if !wanted {
			continue
		}

		// Wanted, but not now: they are looking at the conversation, or their
		// status says not to interrupt. Unread state is untouched either way.
		if s.watched(member.ID, event.RoomID) {
			/*
				A channel on screen does not show what is said in its threads.
				Nothing is raised or pushed for a reply there, but an open
				application knows whether the thread is on screen too.
			*/
			if s.telling != nil && event.ThreadRootID != nil &&
				!s.silenced(ctx, member.ID) && !s.summarised(ctx, member.ID) {
				s.telling.Tell(ctx, member.ID, about, reason)
			}
			continue
		}
		if s.silenced(ctx, member.ID) {
			continue
		}

		raised, err := s.queries.CreateNotification(ctx, dbgen.CreateNotificationParams{
			ID:      uuid.New(),
			UserID:  member.ID,
			RoomID:  event.RoomID,
			EventID: event.ID,
			Reason:  string(reason),
		})
		if err != nil {
			s.log.Error("cannot raise a notification",
				"userId", member.ID, "eventId", event.ID, "error", err)
			// No push either. A device told about a message the application
			// has no record of would open onto nothing.
			continue
		}
		// Told already: a message sent again with its token, or a delivery
		// repeated. It is not news twice.
		if raised == 0 {
			continue
		}

		/*
			Reached only by a notification that survived every check above:
			the sender is somebody else, the preference wanted it, and they
			are neither watching the conversation nor silenced.

			Push follows that decision rather than making its own. Somebody
			looking at a channel should not have their phone light up about
			the message they are reading, and that rule lives here.
		*/
		if s.summarised(ctx, member.ID) {
			continue
		}
		if s.telling != nil {
			s.telling.Tell(ctx, member.ID, about, reason)
		}
		// Asked now and not as the push goes out. Another message may have come by
		// then, and each would be held back for the other.
		if s.pushing != nil && !s.inBurst(ctx, member.ID, event.RoomID, event.ID, reason) {
			pushed = append(pushed, member.ID)
		}
	}
	for _, userID := range pushed {
		s.pushing.Deliver(ctx, userID, about)
	}
}

/*
reasonFor decides whether one person hears about a message, and why.

Muting is checked before the level, because the two answer different questions:
a level says what is interesting, and muting says not to interrupt regardless.
Somebody who mutes a channel they are set to "all" on wants silence, not an
argument between two settings.
*/
func (s *Service) reasonFor(
	ctx context.Context,
	userID uuid.UUID,
	username string,
	roomID uuid.UUID,
	mentioned []string,
	directRoom bool,
	following map[uuid.UUID]bool,
) (Reason, bool) {
	preference := s.preferenceFor(ctx, userID, roomID)

	if preference.Muted {
		return "", false
	}

	// A direct message is a message to one person. Treating it as an ordinary
	// channel post would mean somebody on "mentions" never heard from anyone
	// speaking to them privately.
	if directRoom {
		return ReasonDirect, preference.Level != LevelNone
	}

	if namedIn(username, mentioned) {
		return ReasonMention, preference.Level != LevelNone
	}

	// A reply: its thread's followers, and nobody the rules above did not
	// already reach.
	if following != nil {
		return ReasonReply, following[userID] && preference.Level != LevelNone
	}

	if preference.Level == LevelAll {
		return ReasonThread, true
	}

	return "", false
}

// preferenceFor reads the setting that applies, falling back to the default.
func (s *Service) preferenceFor(ctx context.Context, userID, roomID uuid.UUID) Preference {
	row, err := s.queries.GetNotificationPreference(ctx,
		dbgen.GetNotificationPreferenceParams{UserID: userID, RoomID: roomID})

	if err != nil {
		// errors.Is rather than ==: a wrapped ErrNoRows would otherwise be
		// logged as a failure on every read of a preference nobody has set,
		// which is most of them.
		if !errors.Is(err, pgx.ErrNoRows) {
			s.log.Debug("cannot read a notification preference", "error", err)
		}
		// Nothing configured: mentions only, which is the setting that annoys
		// the fewest people while still reaching somebody who is addressed.
		return Preference{Level: LevelMentions}
	}

	return Preference{Level: Level(row.Level), Muted: row.Muted}
}

// namedIn reports whether a person is among those a message named.
func namedIn(username string, mentioned []string) bool {
	lowered := strings.ToLower(username)
	for _, name := range mentioned {
		if name == lowered {
			return true
		}
	}
	return false
}

// Unread returns what somebody has not yet seen.
func (s *Service) Unread(ctx context.Context, userID uuid.UUID, limit int32) ([]Notification, error) {
	if limit <= 0 || limit > 100 {
		limit = 50
	}

	rows, err := s.queries.ListUnreadNotifications(ctx,
		dbgen.ListUnreadNotificationsParams{UserID: userID, Limit: limit})
	if err != nil {
		return nil, fmt.Errorf("notify: reading notifications: %w", err)
	}

	notifications := make([]Notification, 0, len(rows))
	for _, row := range rows {
		notification := Notification{
			ID:      row.ID,
			RoomID:  row.RoomID,
			EventID: row.EventID,
			Reason:  Reason(row.Reason),
			Sender:  row.SenderAddress,
			Preview: previewOf(row.Content),
			Actor:   row.ActorAddress,
			Detail:  row.Detail,
		}
		// Older notifications predate the actor column, and for a message the
		// sender is the actor anyway.
		if notification.Actor == "" {
			notification.Actor = row.SenderAddress
		}
		notifications = append(notifications, notification)
	}

	return notifications, nil
}

/*
Grouped returns one entry per conversation rather than one per message.

What a notification list should show: a burst in a busy channel is one thing to
know about. Each underlying notification stays individually dismissible, so
reading one message withdraws its own — the grouping is how they are presented,
not how they are stored.
*/
func (s *Service) Grouped(ctx context.Context, userID uuid.UUID) ([]Notification, error) {
	rows, err := s.queries.ListUnreadNotificationsGrouped(ctx, userID)
	if err != nil {
		return nil, fmt.Errorf("notify: reading grouped notifications: %w", err)
	}

	// Newest first across conversations. The query orders by room so that
	// DISTINCT ON can pick each room's newest, which is not the order to show;
	// the rows are sorted themselves, before anything is built from them.
	slices.SortStableFunc(rows, func(a, b dbgen.ListUnreadNotificationsGroupedRow) int {
		return b.CreatedAt.Compare(a.CreatedAt)
	})

	notifications := make([]Notification, 0, len(rows))
	for _, row := range rows {
		notification := Notification{
			ID:      row.ID,
			RoomID:  row.RoomID,
			EventID: row.EventID,
			Reason:  Reason(row.Reason),
			Sender:  row.SenderAddress,
			Preview: previewOf(row.Content),
			Actor:   row.ActorAddress,
			Detail:  row.Detail,
			Count:   row.GroupCount,
			Actors:  row.ActorCount,
		}
		if notification.Actor == "" {
			notification.Actor = row.SenderAddress
		}
		notifications = append(notifications, notification)
	}

	return notifications, nil
}

/*
DismissRoom withdraws everything unread in one conversation.

What dismissing a grouped entry means: the summary stands for several
notifications, and clearing it has to clear what it stood for or the group
reappears the moment the list is redrawn.
*/
func (s *Service) DismissRoom(ctx context.Context, userID, roomID uuid.UUID) error {
	err := s.queries.MarkRoomNotificationsReadForUser(ctx,
		dbgen.MarkRoomNotificationsReadForUserParams{UserID: userID, RoomID: roomID})
	if err != nil {
		return fmt.Errorf("notify: dismissing a conversation's notifications: %w", err)
	}
	return nil
}

/*
MarkReadUpTo withdraws somebody's notifications about a conversation as far as
one message, or about a thread if the message is in one.

For somebody who has read that far without opening it. What came later stays,
and what is said next reaches their devices rather than counting as more of a
burst they have not looked at.
*/
func (s *Service) MarkReadUpTo(ctx context.Context, userID uuid.UUID, eventID string) error {
	err := s.queries.MarkNotificationsReadUpTo(ctx,
		dbgen.MarkNotificationsReadUpToParams{UserID: userID, EventID: eventID})
	if err != nil {
		return fmt.Errorf("notify: marking read up to a message: %w", err)
	}
	return nil
}

// UnreadCount is the number for a badge.
func (s *Service) UnreadCount(ctx context.Context, userID uuid.UUID) (int64, error) {
	count, err := s.queries.CountUnreadNotifications(ctx, userID)
	if err != nil {
		return 0, fmt.Errorf("notify: counting notifications: %w", err)
	}
	return count, nil
}

// MarkRead withdraws one notification.
func (s *Service) MarkRead(ctx context.Context, userID, id uuid.UUID) error {
	err := s.queries.MarkNotificationRead(ctx,
		dbgen.MarkNotificationReadParams{ID: id, UserID: userID})
	if err != nil {
		return fmt.Errorf("notify: marking read: %w", err)
	}
	return nil
}

/*
MarkRoomRead withdraws every notification for a conversation.

Called when somebody reads a room, which is what makes notifications behave
across devices: opening a channel on a phone clears the badge on a laptop.
Without it, a notification would have to be dismissed once per device, which
nobody does.
*/
func (s *Service) MarkRoomRead(ctx context.Context, userID, roomID uuid.UUID) error {
	err := s.queries.MarkRoomNotificationsRead(ctx,
		dbgen.MarkRoomNotificationsReadParams{UserID: userID, RoomID: roomID})
	if err != nil {
		return fmt.Errorf("notify: clearing a room's notifications: %w", err)
	}
	return nil
}

// SetPreference records what somebody wants to hear about.
//
// A nil room sets their global default; a room sets that conversation, and
// overrides the default for it.
func (s *Service) SetPreference(
	ctx context.Context,
	userID uuid.UUID,
	room *uuid.UUID,
	preference Preference,
) error {
	if room == nil {
		return s.queries.SetGlobalNotificationPreference(ctx,
			dbgen.SetGlobalNotificationPreferenceParams{
				UserID: userID,
				Level:  string(preference.Level),
				Muted:  preference.Muted,
			})
	}

	return s.queries.SetRoomNotificationPreference(ctx,
		dbgen.SetRoomNotificationPreferenceParams{
			UserID: userID,
			RoomID: room,
			Level:  string(preference.Level),
			Muted:  preference.Muted,
		})
}

/*
Preferences returns everything somebody has set: their default, and each
conversation they have set apart from it.

The default is the server's — mentions only — when they have never chosen one,
so a client is told what actually applies rather than left to guess.
*/
func (s *Service) Preferences(
	ctx context.Context,
	userID uuid.UUID,
) (Preference, map[uuid.UUID]Preference, error) {
	rows, err := s.queries.ListNotificationPreferences(ctx, userID)
	if err != nil {
		return Preference{}, nil, fmt.Errorf("read notification preferences: %w", err)
	}

	global := Preference{Level: LevelMentions}
	rooms := make(map[uuid.UUID]Preference, len(rows))
	for _, row := range rows {
		preference := Preference{Level: Level(row.Level), Muted: row.Muted}
		if row.RoomID == nil {
			global = preference
			continue
		}
		rooms[*row.RoomID] = preference
	}
	return global, rooms, nil
}

// previewOf pulls the readable part out of a message's content.
//
// Short, because a notification is a summary. Sending the whole message would
// also put its full text into whatever displays the notification, which on some
// platforms is a lock screen.
func previewOf(content []byte) string {
	body, files := readable(content)
	body = strings.Join(strings.Fields(body), " ")
	if body == "" {
		body = files
	}
	if len([]rune(body)) > 140 {
		return string([]rune(body)[:140]) + "…"
	}
	return body
}

// Words is all of what a message says, or what an edit or an update of one
// makes it say, as a notification shows it.
func Words(content []byte) string {
	body, files := readable(content)
	if body = strings.TrimSpace(body); body == "" {
		return files
	}
	return body
}

// Source is Words before its Markdown is read, for whoever reads that itself:
// read twice, the markers somebody wrote about would go as well.
func Source(content []byte) string {
	body, files := written(content)
	if strings.TrimSpace(body) == "" {
		return files
	}
	return body
}

// readable is a message's text and its files' names, as somebody reads them.
func readable(content []byte) (body, files string) {
	body, files = written(content)
	// The body is Markdown source; what is shown is the words, not the markers.
	return markup.PlainText(body), files
}

// written is a message's text as it was written, and its files' names.
func written(content []byte) (body, files string) {
	var parsed struct {
		Body        string `json:"body"`
		Attachments []struct {
			Filename string `json:"filename"`
		} `json:"attachments"`
	}
	if events.ReadContent(content, &parsed) != nil {
		return "", ""
	}

	// Names are what there is to show of files. They are not translated, so
	// they say the same thing in every language.
	if len(parsed.Attachments) > 0 {
		names := make([]string, 0, len(parsed.Attachments))
		for _, file := range parsed.Attachments {
			names = append(names, file.Filename)
		}
		files = "📎 " + strings.Join(names, ", ")
	}
	return parsed.Body, files
}

/*
About tells one person that something happened to something of theirs.

Separate from ForMessage because the two answer different questions. ForMessage
asks who in a room should hear about a message that arrived, and consults each
person's level and mute. This is about a single person's own thing being acted
on — their message reacted to, their thread replied in, their post pinned — and
the only questions are whether they did it themselves and whether they have
muted that conversation.

Never notifies somebody about their own action. Reacting to your own message,
replying in your own thread and pinning your own post are all ordinary, and a
notification for any of them is noise.

Failures are logged rather than returned: whatever caused this has already
happened, and undoing a reaction because its notification could not be written
would be a much worse outcome than a missed notification.
*/
func (s *Service) About(
	ctx context.Context,
	recipientID uuid.UUID,
	actorID uuid.UUID,
	actorAddress string,
	roomID uuid.UUID,
	eventID string,
	reason Reason,
	detail string,
) {
	if recipientID == actorID {
		return
	}

	// Muting silences these too. Somebody who has muted a channel is asking
	// not to be interrupted by it, and a reaction is an interruption.
	if s.preferenceFor(ctx, recipientID, roomID).Muted {
		return
	}

	if s.suppressed(ctx, recipientID, roomID) {
		return
	}

	_, err := s.queries.CreateNotification(ctx, dbgen.CreateNotificationParams{
		ID:           uuid.New(),
		UserID:       recipientID,
		RoomID:       roomID,
		EventID:      eventID,
		Reason:       string(reason),
		ActorAddress: actorAddress,
		Detail:       detail,
	})
	if err != nil {
		s.log.Error("cannot raise a notification",
			"userId", recipientID, "eventId", eventID, "reason", reason, "error", err)
	}
}

/*
AboutRoom tells everybody in a conversation that something happened in it.

Used for joining, which is about the room rather than about any one message.
Whoever did it is skipped, and so is anybody who has the conversation muted or
set to hear nothing — a busy channel where people come and go would otherwise
be a stream of notifications about nothing anybody said.
*/
func (s *Service) AboutRoom(
	ctx context.Context,
	members []dbgen.ListRoomMembersRow,
	actorID uuid.UUID,
	actorAddress string,
	roomID uuid.UUID,
	eventID string,
	reason Reason,
) {
	for _, member := range members {
		if member.ID == actorID {
			continue
		}

		// Only for people who asked to hear everything. Somebody on the
		// default of mentions-only does not want to know that a person they
		// have never spoken to joined a channel.
		preference := s.preferenceFor(ctx, member.ID, roomID)
		if preference.Muted || preference.Level != LevelAll {
			continue
		}

		if s.suppressed(ctx, member.ID, roomID) {
			continue
		}

		_, err := s.queries.CreateNotification(ctx, dbgen.CreateNotificationParams{
			ID:           uuid.New(),
			UserID:       member.ID,
			RoomID:       roomID,
			EventID:      eventID,
			Reason:       string(reason),
			ActorAddress: actorAddress,
		})
		if err != nil {
			s.log.Error("cannot raise a notification",
				"userId", member.ID, "eventId", eventID, "reason", reason, "error", err)
		}
	}
}

// SuppressedForTest exposes the suppression decision to this package's tests.
//
// Exported for testing only. The decision is worth testing on its own: it is
// the difference between a notification somebody wanted and one that arrives
// while they are already reading the message.
func SuppressedForTest(s *Service, ctx context.Context, userID, roomID uuid.UUID) bool {
	return s.suppressed(ctx, userID, roomID)
}

/*
Muted reports whether somebody has silenced a conversation.

Exported for the summary, which asks at send time rather than relying on what
was true when each notification was raised: muting a channel on Tuesday should
keep it out of Wednesday's summary, including what arrived on Monday.
*/
func (s *Service) Muted(ctx context.Context, userID, roomID uuid.UUID) bool {
	return s.preferenceFor(ctx, userID, roomID).Muted
}
