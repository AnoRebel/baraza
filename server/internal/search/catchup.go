package search

import (
	"context"
	"fmt"
	"log/slog"
	"math"
	"time"

	"github.com/AnoRebel/baraza/server/internal/db/dbgen"
	"github.com/AnoRebel/baraza/server/internal/guard"
)

// catchUpBatch is how many messages are looked up at a time, and catchUpPause
// the least time between two batches.
const (
	catchUpBatch = 100
	catchUpPause = 100 * time.Millisecond
)

/*
CatchUp corrects the messages whose words search holds without knowing that they
are the ones their conversation shows, and returns how many it went through.

Those are the messages held from before that was recorded, and since then the few
that a node of an earlier release stored or changed, or that could not be indexed
when they changed. Each is marked in its row, so a pass that was stopped is gone
on with by the next one, and one with nothing to do is a single look at an index.

One node at a time, holding a lock for as long as its connection lasts; a node
that finds it taken leaves the work to the other. The pass uses that one
connection and no other, and is left out where the pool has only one. Every
message is a transaction of its own, so nobody waits here for longer than one
message takes, and after each batch it rests for as long as the batch took: a
database with much to do is asked less of.

mayGoOn is asked before each batch. A message that cannot be corrected is logged
and left for the next pass.
*/
func (s *Service) CatchUp(ctx context.Context, log *slog.Logger, mayGoOn func() bool) (int, error) {
	if s.pool.Config().MaxConns < 2 {
		s.oneConnection.Do(func() {
			log.Warn("search does not bring older messages up to date, which needs a second database connection: " +
				"set database.max_connections to 2 or more")
		})
		return 0, nil
	}
	conn, err := s.pool.Acquire(ctx)
	if err != nil {
		return 0, fmt.Errorf("search: catching up: %w", err)
	}
	// Closed and not given back, which releases the lock and what is set below
	// whatever state the pass ended in: a connection that kept the lock would
	// keep every node out.
	defer func() {
		_ = conn.Conn().Close(context.WithoutCancel(ctx))
		conn.Release()
	}()

	queries := dbgen.New(conn)
	if mine, err := queries.LockSearchCatchUp(ctx); err != nil {
		return 0, fmt.Errorf("search: catching up: %w", err)
	} else if !mine {
		return 0, nil
	}

	// Not waiting for the disk after every message, which is most of what one
	// costs. A correction lost in a crash is made again: its row says so still.
	if _, err := conn.Exec(ctx, "SET synchronous_commit = off"); err != nil {
		return 0, fmt.Errorf("search: catching up: %w", err)
	}

	corrected := 0
	after := dbgen.ListUncheckedForSearchParams{SentAt: math.MaxInt64, Batch: catchUpBatch}
	for mayGoOn() {
		started := time.Now()
		batch, err := queries.ListUncheckedForSearch(ctx, after)
		if err != nil {
			return corrected, fmt.Errorf("search: catching up: %w", err)
		}
		for _, message := range batch {
			var err error
			guard.Run(log, "correcting what search holds", func() {
				if err = index(ctx, conn, message.EventID); err == nil {
					corrected++
				}
			})
			if err != nil {
				if ctx.Err() != nil || conn.Conn().IsClosed() {
					return corrected, err
				}
				log.Error("cannot correct what search holds of a message", "eventId", message.EventID, "error", err)
			}
			after.SentAt, after.EventID = message.SentAt, message.EventID
		}
		if len(batch) < catchUpBatch {
			break
		}

		select {
		case <-ctx.Done():
			return corrected, ctx.Err()
		case <-time.After(max(time.Since(started), catchUpPause)):
		}
	}
	return corrected, nil
}
