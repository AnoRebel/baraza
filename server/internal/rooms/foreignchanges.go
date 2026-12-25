package rooms

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/AnoRebel/baraza/server/internal/db/dbgen"
	"github.com/AnoRebel/baraza/server/internal/events"
)

/*
What an event from another server may change of what is already held here.

An edit, an update or a deletion names a message by its identifier, and an
identifier says nothing about which conversation the message is in. So it is
looked up: the home of a room decides about that room's messages, and about
nothing else held here.
*/

// ErrNotSentHere refuses an event of a kind a member's server does not send to
// a room's home. It says nothing about whatever the event names.
var ErrNotSentHere = errors.New("only messages are taken from a member's server")

// emptied is the content of an event whose own has been removed.
var emptied = json.RawMessage(`{}`)

// messageNamedBy is the message an event edits, updates or deletes, or nothing
// for an event that does none of these.
func messageNamedBy(event events.Event) string {
	var content struct {
		Replaces string `json:"replaces"`
		Updates  string `json:"updates"`
		Redacts  string `json:"redacts"`
	}
	_ = json.Unmarshal(event.Content, &content)
	switch event.Type {
	case events.TypeMessageEdited:
		return content.Replaces
	case events.TypeMessageUpdated:
		return content.Updates
	case events.TypeMessageDeleted:
		return content.Redacts
	}
	return ""
}

/*
mayChange decides whether an event a room's home delivered may have the effect
it asks for: whether the message it names is in that room, and is the home's
to change or its own sender's.

The second matters where the home passes on what a member's server signed: that
server speaks for its member, who may change what they said themselves.

A message not held here is nobody's to protect, so such an event is stored as
it came: a deletion may arrive before what it deletes.
*/
func (s *Service) mayChange(ctx context.Context, room dbgen.Room, peer string, event events.Event) (bool, error) {
	named := messageNamedBy(event)
	if named == "" {
		return true, nil
	}
	target, err := s.store.GetEventByID(ctx, named)
	held := !errors.Is(err, pgx.ErrNoRows)
	if held && err != nil {
		return false, fmt.Errorf("read the message %s names: %w", event.ID, err)
	}
	if held && target.RoomID == room.ID &&
		(strings.EqualFold(event.Origin, room.HomeServer) || strings.EqualFold(event.Sender, target.SenderAddress)) {
		return true, nil
	}
	s.log.Warn("another server named a message it may not change, or that is not held here",
		"peer", peer, "room", room.ID, "type", event.Type, "event", event.ID, "named", named)
	return !held, nil
}

/*
followDeletions empties every message of a room that a deletion in it names,
where either of the two is in the batch, and returns those messages.

Those emptied before are returned too: whatever else goes with a message can
have failed the last time, and a delivery that arrives again repairs it.
*/
func (s *Service) followDeletions(
	ctx context.Context,
	room dbgen.Room,
	batch []events.Event,
	stored []dbgen.Event,
) ([]string, error) {
	ids := make([]string, len(batch))
	for i, event := range batch {
		ids[i] = event.ID
	}
	deleted, err := s.store.FollowForeignDeletions(ctx, dbgen.FollowForeignDeletionsParams{RoomID: room.ID, Arrived: ids})
	if err != nil {
		return nil, fmt.Errorf("follow deletions in %s: %w", room.ID, err)
	}
	// What was stored a moment ago is about to be shown, as it now is.
	now := time.Now()
	for i := range stored {
		if stored[i].RedactedAt == nil && slices.Contains(deleted, stored[i].ID) {
			stored[i].Content, stored[i].RedactedAt = emptied, &now
		}
	}
	return deleted, nil
}
