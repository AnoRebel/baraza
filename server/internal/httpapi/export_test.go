package httpapi

import (
	"context"
	"time"

	"github.com/AnoRebel/baraza/server/internal/realtime"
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
