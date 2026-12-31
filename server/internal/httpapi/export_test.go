package httpapi

import (
	"context"
	"log/slog"
	"time"
	"uuid"

	"github.com/AnoRebel/baraza/server/internal/db/dbgen"
	"github.com/AnoRebel/baraza/server/internal/notify"
	"github.com/AnoRebel/baraza/server/internal/push"
	"github.com/AnoRebel/baraza/server/internal/realtime"
	"github.com/AnoRebel/baraza/server/internal/rooms"
)

// SetRingTimeout shortens how long a ring lasts, so a test of a missed call
// does not wait out the real one. It returns the previous value to restore.
func SetRingTimeout(timeout time.Duration) time.Duration {
	previous := ringTimeout
	ringTimeout = timeout
	return previous
}

// SetDeletionLimit shortens how long deleting one message may take, so a test
// of one that is stuck does not wait out the real limit. It returns the
// previous value to restore.
func SetDeletionLimit(limit time.Duration) time.Duration {
	previous := deletionLimit
	deletionLimit = limit
	return previous
}

// DeliverAnnounced delivers an event as though another node had stored it, so
// a test of what two nodes do needs only one.
func (s *Server) DeliverAnnounced(ctx context.Context, eventID, roomID string) {
	s.deliverAnnounced(ctx, realtime.Announcement{EventID: eventID, RoomID: roomID})
}

// TellForTest tells somebody's desktops of a message, for a test of what is
// said when the message has changed since that was decided.
func (s *Server) TellForTest(ctx context.Context, userID uuid.UUID, about notify.Delivery, reason notify.Reason) {
	desktops{s}.Tell(ctx, userID, about, reason)
}

// NoticeEditedForTest tells desktops of an edit, for a test of one that was
// emptied since it was made.
func (s *Server) NoticeEditedForTest(ctx context.Context, change dbgen.Event) {
	s.noticeEdited(ctx, change)
	s.WaitForBackground()
}

// PushForTest delivers to somebody's devices, as TellForTest does to their
// desktops.
func (s *Server) PushForTest(ctx context.Context, userID uuid.UUID, about notify.Delivery) {
	devices{s, push.Deliveries(s.push)}.Deliver(ctx, userID, about)
}

// LogForTest has a server write its log somewhere a test can read it.
func LogForTest(s *Server, log *slog.Logger) { s.log = log }

// RoomsForTest is a server's own rooms service, which tells the server of what
// it empties.
func RoomsForTest(s *Server) *rooms.Service { return s.rooms }
