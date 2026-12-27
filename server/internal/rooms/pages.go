package rooms

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"uuid"

	"github.com/jackc/pgx/v5"

	"github.com/AnoRebel/baraza/server/internal/db/dbgen"
	"github.com/AnoRebel/baraza/server/internal/events"
)

// MaxPage is the most messages one page holds, and what a page holds when the
// reader does not say.
const MaxPage = 100

// PageRequest asks for a page of a channel's messages. At most one of Before,
// After and Around is set; none means the latest.
type PageRequest struct {
	Before, After int64  // sequences
	Around        string // an event ID
	Limit         int32  // 1 to MaxPage, MaxPage when unset
	// HideBlocked leaves out the messages of people the reader has blocked.
	HideBlocked bool
}

// Page is some of a channel's messages, and what has happened to them since.
type Page struct {
	// Oldest first. Edits, updates and deletions are not in it: they are
	// Changes, so they do not use up the room a page has for messages.
	Messages []dbgen.Event
	// The message.edited, message.updated and message.deleted that apply to
	// Messages, by sequence, however late they came.
	Changes            []dbgen.Event
	HasOlder, HasNewer bool
	// The channel's last sequence, where live delivery resumes from.
	Latest int64
}

/*
Messages reads a page of a channel's messages.

One row more than asked is fetched in each direction, which is how a page learns
whether there is more without a second query to count.
*/
func (s *Service) Messages(ctx context.Context, roomID, readerID uuid.UUID, ask PageRequest) (Page, error) {
	if _, err := s.Visible(ctx, roomID, readerID); err != nil {
		return Page{}, err
	}

	limit := ask.Limit
	if limit <= 0 || limit > MaxPage {
		limit = MaxPage
	}

	// Read before the page, so what it says is the latest is never ahead of
	// what it holds: a message arriving between the two is then in Messages
	// or after Latest, and live delivery picks up the second.
	latest, err := s.store.LatestRoomSequence(ctx, roomID)
	if err != nil {
		return Page{}, fmt.Errorf("read latest sequence: %w", err)
	}
	page := Page{Latest: latest}

	switch {
	case ask.After > 0:
		rows, err := s.store.ListRoomMessagesAfter(ctx, dbgen.ListRoomMessagesAfterParams{
			RoomID: roomID, After: ask.After, MaxRows: limit + 1,
			HideBlocked: ask.HideBlocked, ReaderID: readerID,
		})
		if err != nil {
			return Page{}, fmt.Errorf("read messages: %w", err)
		}
		page.HasOlder = true
		if page.HasNewer = len(rows) > int(limit); page.HasNewer {
			rows = rows[:limit]
		}
		page.Messages = rows

	case ask.Around != "":
		anchor, err := s.store.GetEventByID(ctx, ask.Around)
		if errors.Is(err, pgx.ErrNoRows) {
			return Page{}, ErrRoomNotFound
		}
		if err != nil {
			return Page{}, fmt.Errorf("read message: %w", err)
		}
		// Not a message of this channel — another's, a reply, or an edit —
		// reported as missing, as everywhere an identifier comes from a client.
		if anchor.RoomID != roomID || anchor.ThreadRootID != nil || isChange(anchor.Type) {
			return Page{}, ErrRoomNotFound
		}

		// The anchor and half the rest before it, the other half after.
		older := limit / 2
		newer := limit - 1 - older
		before, err := s.store.ListRoomMessagesUpTo(ctx, dbgen.ListRoomMessagesUpToParams{
			RoomID: roomID, UpTo: anchor.Sequence, MaxRows: older + 2,
			HideBlocked: ask.HideBlocked, ReaderID: readerID,
		})
		if err != nil {
			return Page{}, fmt.Errorf("read messages: %w", err)
		}
		// The anchor is the first of them unless it is hidden from this
		// reader, for whom there is then no such message.
		if len(before) == 0 || before[0].ID != anchor.ID {
			return Page{}, ErrRoomNotFound
		}
		after, err := s.store.ListRoomMessagesAfter(ctx, dbgen.ListRoomMessagesAfterParams{
			RoomID: roomID, After: anchor.Sequence, MaxRows: newer + 1,
			HideBlocked: ask.HideBlocked, ReaderID: readerID,
		})
		if err != nil {
			return Page{}, fmt.Errorf("read messages: %w", err)
		}
		if page.HasOlder = len(before) > int(older)+1; page.HasOlder {
			before = before[:older+1]
		}
		if page.HasNewer = len(after) > int(newer); page.HasNewer {
			after = after[:newer]
		}
		slices.Reverse(before)
		page.Messages = append(before, after...)

	default:
		upTo := latest
		if ask.Before > 0 {
			upTo = ask.Before - 1
		}
		rows, err := s.store.ListRoomMessagesUpTo(ctx, dbgen.ListRoomMessagesUpToParams{
			RoomID: roomID, UpTo: upTo, MaxRows: limit + 1,
			HideBlocked: ask.HideBlocked, ReaderID: readerID,
		})
		if err != nil {
			return Page{}, fmt.Errorf("read messages: %w", err)
		}
		if page.HasOlder = len(rows) > int(limit); page.HasOlder {
			rows = rows[:limit]
		}
		slices.Reverse(rows)
		page.Messages = rows
		// Reading back from a position, there is always something after it;
		// the latest page is the end.
		page.HasNewer = ask.Before > 0
	}

	if len(page.Messages) > 0 {
		ids := make([]string, len(page.Messages))
		for i, message := range page.Messages {
			ids[i] = message.ID
		}
		page.Changes, err = s.store.ListChangesToMessages(ctx, dbgen.ListChangesToMessagesParams{
			RoomID: roomID, MessageIds: ids,
		})
		if err != nil {
			return Page{}, fmt.Errorf("read changes: %w", err)
		}
	}
	return page, nil
}

// isChange is whether an event type alters an earlier message rather than
// being one.
func isChange(eventType string) bool {
	switch events.Type(eventType) {
	case events.TypeMessageEdited, events.TypeMessageUpdated, events.TypeMessageDeleted:
		return true
	}
	return false
}
