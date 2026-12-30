package httpapi

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"uuid"

	"github.com/jackc/pgx/v5"

	"github.com/AnoRebel/baraza/server/internal/db/dbgen"
	"github.com/AnoRebel/baraza/server/internal/events"
	"github.com/AnoRebel/baraza/server/internal/notify"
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
}

// noticeChange is what became of a message somebody was told of: what it says
// now, or that it is gone.
type noticeChange struct {
	Message string `json:"message"`
	Room    string `json:"room"`
	Body    string `json:"body,omitempty"`
	Gone    bool   `json:"gone"`
}

// desktops is this server's live connections, as notify reaches them.
type desktops struct{ server *Server }

/*
Tell sends a notice to the desktops one person has connected.

What the message says is read as it stands now rather than taken from the
delivery. It may have been edited or deleted since it was sent, and whoever did
that looked for the people told of it perhaps before this one was; and the
delivery carries what the sender wrote, before the operator's filter.
*/
func (d desktops) Tell(ctx context.Context, userID uuid.UUID, about notify.Delivery, reason notify.Reason) {
	words, there := d.server.wordsNow(ctx, about.EventID)
	if !there {
		return
	}
	d.server.sendNotice(ctx, userID, realtime.FrameNotice, about.RoomID, notice{
		Message:         about.EventID,
		Room:            about.RoomID.String(),
		Name:            about.Room,
		Direct:          reason == notify.ReasonDirect,
		HostedElsewhere: about.HostedElsewhere,
		NoReply:         about.NoReply,
		Thread:          about.ThreadRoot,
		SenderName:      shortened(about.Sender, maxNoticeName),
		Body:            words,
		Reason:          reason,
	})
}

// wordsNow is what a message says now, cut to what a notice carries, and
// whether there is still a message to speak of.
func (s *Server) wordsNow(ctx context.Context, eventID string) (string, bool) {
	content, err := s.queries.MessageAsItStands(ctx, eventID)
	if err != nil {
		if !errors.Is(err, pgx.ErrNoRows) {
			s.log.Error("cannot read a message to tell a desktop of it", "eventId", eventID, "error", err)
		}
		return "", false
	}
	return shortened(notify.Words(content), maxNoticeWords), true
}

// noticeEdited tells the desktops of whoever was notified of a message what it
// says now, given the edit or the update that changed it.
func (s *Server) noticeEdited(ctx context.Context, change dbgen.Event) {
	var content struct {
		Replaces string `json:"replaces"`
		Updates  string `json:"updates"`
	}
	if events.ReadContent(change.Content, &content) != nil {
		return
	}
	var message string
	switch events.Type(change.Type) {
	case events.TypeMessageEdited:
		message = content.Replaces
	case events.TypeMessageUpdated:
		message = content.Updates
	default:
		return
	}

	s.inBackground(ctx, "notice of an edit", func(ctx context.Context) {
		told := s.notifiedAbout(ctx, message)
		if len(told) == 0 {
			return
		}
		words, there := s.wordsNow(ctx, message)
		if !there {
			return
		}
		// New words are for whoever could read them in the conversation: not
		// somebody who has left it, nor who has blocked the sender since.
		members, err := s.rooms.MemberIDs(ctx, change.RoomID)
		if err != nil {
			s.log.Error("cannot read who may be told of an edit", "eventId", change.ID, "error", err)
			return
		}
		hidden := s.hiddenFrom(ctx, change)
		for _, userID := range told {
			if slices.Contains(members, userID) && !slices.Contains(hidden, userID) {
				s.sendNotice(ctx, userID, realtime.FrameNoticeChanged, change.RoomID, noticeChange{
					Message: message, Room: change.RoomID.String(), Body: words,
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
	payload, err := json.Marshal(body)
	if err != nil {
		s.log.Error("cannot render a notice", "userId", userID, "error", err)
		return
	}
	frame := realtime.Frame{Type: kind, RoomID: roomID.String(), Payload: payload}
	s.hub.SendToUser(userID, frame)
	s.whisperWithin(ctx, userID, frame, s.hub.Connections(userID), 0)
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
