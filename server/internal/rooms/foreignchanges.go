package rooms

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"
	"uuid"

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

// changeKeys are where an edit, an update and a deletion name their message.
var changeKeys = map[events.Type]string{
	events.TypeMessageEdited:  "replaces",
	events.TypeMessageUpdated: "updates",
	events.TypeMessageDeleted: "redacts",
}

/*
messageNamedBy is the message an edit, an update or a deletion names, or
nothing for one that names none that every reader would agree on.

Read as the database and the clients read it: text, under the exact key of the
event's own type. One naming a message under another type's key as well is not
one any server of this kind writes.
*/
func messageNamedBy(event events.Event) string {
	var content map[string]any
	if json.Unmarshal(event.Content, &content) != nil {
		return ""
	}
	for kind, key := range changeKeys {
		if _, there := content[key]; there && kind != event.Type {
			return ""
		}
	}
	named, _ := content[changeKeys[event.Type]].(string)
	return named
}

// verdict is what becomes of an event that changes a message.
type verdict int

const (
	follow verdict = iota
	// refuse is an event with no message it may change.
	refuse
	// undecided is one naming a message not held here: a deletion may arrive
	// before what it deletes. It is judged when the message arrives.
	undecided
)

/*
judge decides whether an event a room's home delivered may have the effect it
asks for: whether the message it names is in that room, and is the home's to
change or its own sender's.

The second matters where the home passes on what a member's server signed: that
server speaks for its member, who may change what they said themselves.
*/
func (s *Service) judge(ctx context.Context, room dbgen.Room, event events.Event) (verdict, string, error) {
	if _, changes := changeKeys[event.Type]; !changes {
		return follow, "", nil
	}
	named := messageNamedBy(event)
	if named == "" {
		return refuse, "", nil
	}
	target, err := s.store.GetEventByID(ctx, named)
	if errors.Is(err, pgx.ErrNoRows) {
		return undecided, named, nil
	}
	if err != nil {
		return refuse, named, fmt.Errorf("read the message %s names: %w", event.ID, err)
	}
	if target.RoomID == room.ID &&
		(strings.EqualFold(event.Origin, room.HomeServer) || strings.EqualFold(event.Sender, target.SenderAddress)) {
		return follow, named, nil
	}
	return refuse, named, nil
}

/*
mayFollow judges an event as it arrives, and says in the log what was not
followed. One whose content its home had already removed is stored empty like
the rest, and is nothing to report.
*/
func (s *Service) mayFollow(ctx context.Context, room dbgen.Room, peer string, event events.Event) (bool, error) {
	decided, named, err := s.judge(ctx, room, event)
	if err != nil {
		return false, err
	}
	switch {
	case decided == undecided:
		s.log.Info("another server changed a message that has not arrived here",
			"peer", peer, "room", room.ID, "type", event.Type, "event", event.ID, "named", named)
	case decided == refuse && !event.Redacted():
		s.logRefused(peer, room.ID, event, named)
	}
	return decided != refuse, nil
}

func (s *Service) logRefused(peer string, room uuid.UUID, event events.Event, named string) {
	s.log.Warn("another server named a message that is not its to change",
		"peer", peer, "room", room, "type", event.Type, "event", event.ID, "named", named)
}

/*
settleChanges makes what a batch brought agree with what was held, once all of
it is stored, and returns the messages its deletions emptied.

An edit, an update or a deletion that came before its message is judged now, by
the rule it would have met had it come after. Both sides are asked about, the
changes in the batch and those naming its messages, so two deliveries at the
same moment cannot each miss the other.

Then every message that a deletion names is emptied, with its changes. Those
emptied before are returned too: whatever else goes with a message can have
failed the last time, and a delivery that arrives again repairs it.
*/
func (s *Service) settleChanges(
	ctx context.Context,
	room dbgen.Room,
	peer string,
	batch []events.Event,
	stored []dbgen.Event,
) ([]string, error) {
	ids := make([]string, len(batch))
	for i, event := range batch {
		ids[i] = event.ID
	}

	changes, err := s.store.ListChangesArrived(ctx, ids)
	if err != nil {
		return nil, fmt.Errorf("read what changes the messages of %s: %w", room.ID, err)
	}
	var emptying []string
	for _, change := range changes {
		event := events.Event{
			ID: change.ID, Type: events.Type(change.Type), Sender: change.SenderAddress,
			Origin: change.OriginServer, Content: change.Content,
		}
		// In another room, it names a message of this one, which is refused
		// before that room's home matters.
		in := room
		in.ID = change.RoomID
		decided, named, err := s.judge(ctx, in, event)
		if err != nil {
			return nil, err
		}
		if decided != refuse {
			if decided == follow && event.Type == events.TypeMessageDeleted {
				emptying = append(emptying, named)
			}
			continue
		}
		s.logRefused(peer, change.RoomID, event, named)
		if err := s.emptying(ctx, []string{change.ID}, func(q *dbgen.Queries) error {
			return q.RedactEvent(ctx, dbgen.RedactEventParams{ID: change.ID})
		}); err != nil {
			return nil, fmt.Errorf("empty %s: %w", change.ID, err)
		}
	}

	var deleted []string
	err = s.emptying(ctx, emptying, func(q *dbgen.Queries) (err error) {
		deleted, err = q.FollowForeignDeletions(ctx, dbgen.FollowForeignDeletionsParams{RoomID: room.ID, Arrived: ids})
		return err
	})
	if err != nil {
		return nil, fmt.Errorf("follow deletions in %s: %w", room.ID, err)
	}

	// What was stored a moment ago is about to be shown, as it now is.
	gone, err := s.store.ListEmptiedAmong(ctx, ids)
	if err != nil {
		return nil, fmt.Errorf("read what was emptied in %s: %w", room.ID, err)
	}
	now := time.Now()
	for i := range stored {
		if stored[i].RedactedAt == nil && slices.Contains(gone, stored[i].ID) {
			stored[i].Content, stored[i].RedactedAt = emptied, &now
		}
	}
	return deleted, nil
}
