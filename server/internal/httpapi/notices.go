package httpapi

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"strconv"
	"strings"
	"time"
	"uuid"

	"github.com/jackc/pgx/v5"

	"github.com/AnoRebel/baraza/server/internal/authz"
	"github.com/AnoRebel/baraza/server/internal/db/dbgen"
	"github.com/AnoRebel/baraza/server/internal/events"
	"github.com/AnoRebel/baraza/server/internal/notify"
	"github.com/AnoRebel/baraza/server/internal/push"
	"github.com/AnoRebel/baraza/server/internal/realtime"
)

/*
Telling a person's desktop application what they are to hear of.

It holds a live connection while its window is closed, and raises notifications
from what arrives on it. A message itself arrives only for a conversation the
application has open, so it asks for notices instead: one for each message its
person is to be told of, by the choices the server keeps, in every conversation.

Asked for as the connection is made, with noticesQuery, and answered with
noticesHeader, so that both sides know from the start which of the two raises
the notifications.
*/
const (
	noticesQuery  = "notices"
	noticesHeader = "Baraza-Notices"
)

/*
It may ask as well for what came while it was not connected, with sinceQuery: the
moment it was last known to be, in milliseconds. By this server's clock and not
its own, which may be wrong, so the answer to each connection says in timeHeader
what time it is here.
*/
const (
	sinceQuery = "since"
	timeHeader = "Baraza-Time"
	// How long ago that may be, and from how many conversations it is told.
	missedWithin   = 7 * 24 * time.Hour
	maxMissedRooms = 20
)

// maxNoticeWords and maxNoticeName bound a notice, which may have to reach
// another node. A notification shows far less than this of either.
const (
	maxNoticeWords = 1000
	maxNoticeName  = 80
)

// notice is a message somebody is to be told of.
type notice struct {
	Message string `json:"message"`
	Room    string `json:"room"`
	// Name is the conversation's, and empty where it has none.
	Name            string `json:"name"`
	Direct          bool   `json:"direct"`
	HostedElsewhere bool   `json:"hostedElsewhere"`
	NoReply         bool   `json:"noReply"`
	// Thread is the root of the thread it is in, and empty outside one.
	Thread     string `json:"thread"`
	SenderName string `json:"senderName"`
	// Body is what it says, as text rather than Markdown.
	Body   string        `json:"body"`
	Reason notify.Reason `json:"reason"`
	// Sequence is the place in the conversation of what gave the message these
	// words: the message itself, or the last change of it. Of two frames about
	// one message, the higher has the later words.
	Sequence int64 `json:"sequence"`
	// Missed is how many messages of the conversation this stands for, being the
	// newest of what was missed while not connected. Left out of any other.
	Missed int64 `json:"missed,omitempty"`
}

// noticeChange is what became of a message somebody was told of: what it says
// now, or that it is gone.
type noticeChange struct {
	Message string `json:"message"`
	Room    string `json:"room"`
	Body    string `json:"body,omitempty"`
	// Sequence is as in a notice. One that is gone has none, and needs none:
	// nothing comes after it.
	Sequence int64 `json:"sequence,omitempty"`
	Gone     bool  `json:"gone"`
}

// desktops is this server's live connections, as notify reaches them.
type desktops struct{ server *Server }

// Tell sends a notice to the desktops one person has connected.
func (d desktops) Tell(ctx context.Context, userID uuid.UUID, about notify.Delivery, reason notify.Reason) {
	if !d.server.connected(ctx, userID) {
		return
	}
	now, may := d.server.messageFor(ctx, userID, about)
	if !may {
		return
	}
	d.server.sendNotice(ctx, userID, realtime.FrameNotice, about.RoomID, noticeOf(about, reason, now))
}

// noticeOf is the notice of a message, as it stands now.
func noticeOf(about notify.Delivery, reason notify.Reason, now dbgen.MessageAsItStandsRow) notice {
	return notice{
		Message:         about.EventID,
		Room:            about.RoomID.String(),
		Name:            about.Room,
		Direct:          reason == notify.ReasonDirect,
		HostedElsewhere: about.HostedElsewhere,
		NoReply:         about.NoReply,
		Thread:          about.ThreadRoot,
		SenderName:      shortened(about.Sender, maxNoticeName),
		Body:            noticeWords(now),
		Reason:          reason,
		Sequence:        now.Sequence,
	}
}

// devices is the phones and browsers people have subscribed, as notify reaches
// them.
type devices struct {
	server *Server
	pushes *push.Delivering
}

// Deliver pushes to the devices one person has subscribed, if there are any.
func (d devices) Deliver(ctx context.Context, userID uuid.UUID, about notify.Delivery) {
	if !d.server.push.Reaches(ctx, userID) {
		return
	}
	now, may := d.server.messageFor(ctx, userID, about)
	if !may {
		return
	}
	about.Body = notify.Source(now.Content)
	d.pushes.Deliver(ctx, userID, about)
}

/*
messageFor is a message somebody is to be told of, as it stands now, and whether
there is still one that they may read.

What it says is read rather than taken from the delivery. It may have been
edited or deleted since it was sent, and whoever did that looked for the people
told of it perhaps before this one was; and the delivery carries what the sender
wrote, before the operator's filter. Whether they may read it is asked again for
the same reason.
*/
func (s *Server) messageFor(ctx context.Context, userID uuid.UUID, about notify.Delivery) (dbgen.MessageAsItStandsRow, bool) {
	if _, err := s.rooms.RequireMembership(ctx, about.RoomID, userID); err != nil {
		return dbgen.MessageAsItStandsRow{}, false
	}
	return s.messageForMember(ctx, userID, about)
}

// messageForMember is messageFor for somebody known to be in the conversation.
func (s *Server) messageForMember(ctx context.Context, userID uuid.UUID, about notify.Delivery) (dbgen.MessageAsItStandsRow, bool) {
	said := dbgen.Event{ID: about.EventID, RoomID: about.RoomID, Type: string(events.TypeMessageSent)}
	if !s.mayReadNow(ctx, userID, said, s.blockersOf(ctx, said)) {
		return dbgen.MessageAsItStandsRow{}, false
	}
	return s.messageNow(ctx, about.EventID)
}

// connected is whether somebody has a live connection, to this node or another.
func (s *Server) connected(ctx context.Context, userID uuid.UUID) bool {
	return s.hub.Holds(userID) || s.connectedElsewhere(ctx, userID, 0) > 0
}

/*
mayReadNow is whether a member of a conversation may be sent the words of an
event in it: they may read the channel, as a subscription to it asks, and are
not kept from the event by a block, as hiddenFrom has it.

Not being able to read their permissions is no. Blocks that could not be read
are none, and the words go through, as they do in the conversation itself.
*/
func (s *Server) mayReadNow(ctx context.Context, userID uuid.UUID, event dbgen.Event, blockers []uuid.UUID) bool {
	permissions, err := s.authz.PermissionsFor(ctx, userID)
	if err != nil {
		if !calledOff(ctx) {
			s.log.Error("cannot tell whether somebody may be told of a message",
				"userId", userID, "eventId", event.ID, "error", err)
		}
		return false
	}
	return permissions.AllowsChannel(authz.PermChannelRead, event.RoomID).Allowed &&
		(!slices.Contains(blockers, userID) || s.moderates(event, userID, permissions, nil))
}

// messageNow is what a message says now, with the sequence of what gave it these
// words, and whether there is still a message to speak of.
func (s *Server) messageNow(ctx context.Context, eventID string) (dbgen.MessageAsItStandsRow, bool) {
	now, err := s.queries.MessageAsItStands(ctx, eventID)
	if err != nil && !errors.Is(err, pgx.ErrNoRows) && !calledOff(ctx) {
		s.log.Error("cannot read a message to tell somebody of it", "eventId", eventID, "error", err)
	}
	return now, err == nil
}

// calledOff is whether work was ended because nobody waits for it any more, as
// when a connection closes. What it could not read then is no error to log; what
// took too long still is.
func calledOff(ctx context.Context) bool { return errors.Is(ctx.Err(), context.Canceled) }

// noticeWords is what a message says, cut to what a notice carries.
func noticeWords(now dbgen.MessageAsItStandsRow) string {
	return shortened(notify.Words(now.Content), maxNoticeWords)
}

// changedMessage is the message an edit or an update changed, and empty for any
// other event.
func changedMessage(change dbgen.Event) string {
	var content struct {
		Replaces string `json:"replaces"`
		Updates  string `json:"updates"`
	}
	if events.ReadContent(change.Content, &content) != nil {
		return ""
	}
	switch events.Type(change.Type) {
	case events.TypeMessageEdited:
		return content.Replaces
	case events.TypeMessageUpdated:
		return content.Updates
	}
	return ""
}

// noticeEdited tells the desktops of whoever was notified of a message what it
// says now, given the edit or the update that changed it.
func (s *Server) noticeEdited(ctx context.Context, change dbgen.Event) {
	message := changedMessage(change)
	if message == "" {
		return
	}

	s.inBackground(ctx, "notice of an edit", func(ctx context.Context) {
		told := s.notifiedAbout(ctx, message)
		if len(told) == 0 {
			return
		}
		now, there := s.messageNow(ctx, message)
		if !there {
			return
		}
		// New words are for whoever could read them in the conversation, which
		// some of those told of the message may no longer do.
		members, err := s.rooms.MemberIDs(ctx, change.RoomID)
		if err != nil {
			s.log.Error("cannot read who may be told of an edit", "eventId", change.ID, "error", err)
			return
		}
		present := make(map[uuid.UUID]bool, len(members))
		for _, id := range members {
			present[id] = true
		}
		// Asked of the message and not of the edit, which a deletion empties: it
		// would not say any more whose message it changed.
		said := dbgen.Event{ID: message, RoomID: change.RoomID, Type: string(events.TypeMessageSent)}
		blockers := s.blockersOf(ctx, said)
		for _, userID := range told {
			if present[userID] && s.connected(ctx, userID) && s.mayReadNow(ctx, userID, said, blockers) {
				s.sendNotice(ctx, userID, realtime.FrameNoticeChanged, change.RoomID, noticeChange{
					Message: message, Room: change.RoomID.String(), Body: noticeWords(now), Sequence: now.Sequence,
				})
			}
		}
	})
}

// noticeGone tells the desktops of whoever was notified of a message that it
// was deleted, those who have left the conversation since included.
func (s *Server) noticeGone(ctx context.Context, message string) {
	s.inBackground(ctx, "notice of a deletion", func(ctx context.Context) {
		told := s.notifiedAbout(ctx, message)
		if len(told) == 0 {
			return
		}
		event, err := s.rooms.Event(ctx, message)
		if err != nil {
			s.log.Error("cannot read where a deleted message was", "eventId", message, "error", err)
			return
		}
		for _, userID := range told {
			s.sendNotice(ctx, userID, realtime.FrameNoticeChanged, event.RoomID, noticeChange{
				Message: message, Room: event.RoomID.String(), Gone: true,
			})
		}
	})
}

// notifiedAbout is who holds a notification about a message.
func (s *Server) notifiedAbout(ctx context.Context, message string) []uuid.UUID {
	if s.hub == nil {
		return nil
	}
	told, err := s.queries.ListNotifiedAbout(ctx, message)
	if err != nil {
		s.log.Error("cannot read who was told of a message", "eventId", message, "error", err)
	}
	return told
}

/*
sendNotice sends one person's desktops a frame, here and on the other nodes.

Nobody waits to hear how many had it. Only the connections that asked for
notices answer, so somebody with nothing but a web page open on another node
would otherwise be waited for with every message, and whoever is told after them
as well. For the same reason, what is subtracted from the connections they hold
is all of those here, not the ones this was sent to.
*/
func (s *Server) sendNotice(ctx context.Context, userID uuid.UUID, kind string, roomID uuid.UUID, body any) {
	frame, ok := s.noticeFrame(userID, kind, roomID, body)
	if !ok {
		return
	}
	s.hub.SendToUser(userID, frame)
	s.whisperWithin(ctx, userID, frame, s.hub.Connections(userID), 0)
}

func (s *Server) noticeFrame(userID uuid.UUID, kind string, roomID uuid.UUID, body any) (realtime.Frame, bool) {
	payload, err := json.Marshal(body)
	if err != nil {
		s.log.Error("cannot render a notice", "userId", userID, "error", err)
	}
	return realtime.Frame{Type: kind, RoomID: roomID.String(), Payload: payload}, err == nil
}

// shortened cuts text to a number of characters, the last of them an ellipsis
// where anything was left out.
func shortened(text string, limit int) string {
	runes := []rune(text)
	if len(runes) <= limit {
		return text
	}
	return strings.TrimSpace(string(runes[:limit-1])) + "…"
}

/*
missedFrom is when somebody's connection was last known to be alive, by this
server's clock as timeHeader gave it to them, and whether they said. No further
back than missedWithin, and nothing where it is no moment there has been.
*/
func missedFrom(since string, now time.Time) (time.Time, bool) {
	millis, err := strconv.ParseInt(since, 10, 64)
	if err != nil || millis > now.UnixMilli() {
		return time.Time{}, false
	}
	return time.UnixMilli(max(millis, now.Add(-missedWithin).UnixMilli())), true
}

/*
tellMissed tells one connection what its person was notified of since a moment
and has not read: one notice for each conversation, of the newest message that
may still be shown, with how many there were.

To that connection and to no other: each knows for itself what it missed. Worked
out in the background, and no longer than the connection lasts. A message sent
just now may be told of here and by itself as well, and the application leaves out
the second.
*/
func (s *Server) tellMissed(ctx context.Context, conn *realtime.Connection, since time.Time) {
	s.inBackground(ctx, "notice of what was missed", func(ctx context.Context) {
		ctx, cancel := context.WithCancel(ctx)
		defer cancel()
		go func() {
			select {
			case <-conn.Closed():
				cancel()
			case <-ctx.Done():
			}
		}()

		missed, err := s.notify.MissedSince(ctx, conn.UserID, since)
		if err != nil {
			if !calledOff(ctx) {
				s.log.Error("cannot tell somebody what they missed", "userId", conn.UserID, "error", err)
			}
			return
		}
		told := 0
		for _, in := range missed {
			if told == maxMissedRooms || ctx.Err() != nil {
				return
			}
			if s.tellMissedIn(ctx, conn, in) {
				told++
			}
		}
	})
}

// tellMissedIn is tellMissed for one conversation, and whether there was anything
// to tell of it. Whether they are to hear of it at all is asked here, and not of
// every conversation before the limit.
func (s *Server) tellMissedIn(ctx context.Context, conn *realtime.Connection, in notify.Missed) bool {
	if !s.notify.WantsAny(ctx, conn.UserID, in.RoomID) {
		return false
	}
	if _, err := s.rooms.RequireMembership(ctx, in.RoomID, conn.UserID); err != nil {
		return false
	}
	for _, message := range in.Messages {
		now, may := s.messageForMember(ctx, conn.UserID, notify.Delivery{RoomID: in.RoomID, EventID: message.EventID})
		if !may {
			continue
		}
		event, err := s.rooms.Event(ctx, message.EventID)
		if err != nil {
			if !calledOff(ctx) {
				s.log.Error("cannot read a message somebody missed", "eventId", message.EventID, "error", err)
			}
			continue
		}
		about, _, err := s.deliveryOf(ctx, event)
		if err != nil {
			if !calledOff(ctx) {
				s.log.Error("cannot read where a message somebody missed was", "eventId", message.EventID, "error", err)
			}
			return false
		}
		about.RoomID, about.EventID = in.RoomID, message.EventID
		if event.ThreadRootID != nil {
			about.ThreadRoot = *event.ThreadRootID
		}
		told := noticeOf(about, message.Reason, now)
		told.Missed = in.Count
		frame, ok := s.noticeFrame(conn.UserID, realtime.FrameNotice, in.RoomID, told)
		// A program may read less than its person.
		if !ok || conn.Permits != nil && !conn.Permits(frame) {
			return false
		}
		s.hub.SendTo(conn, frame)
		return true
	}
	return false
}
