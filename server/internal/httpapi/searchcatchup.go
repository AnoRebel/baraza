package httpapi

import (
	"context"
	"time"

	"github.com/AnoRebel/baraza/server/internal/guard"
)

// searchCatchUpInterval is how often a node looks for messages whose words
// search should read again. Once is enough after an update of the server, but for
// what a node not yet updated still stores, and what could not be indexed.
const searchCatchUpInterval = time.Hour

/*
RunSearchCatchUp has search hold what conversations show, at start and then once
in a while, until ctx ends. Every node runs it, and one at a time does the work.
*/
func (s *Server) RunSearchCatchUp(ctx context.Context) {
	ticker := time.NewTicker(searchCatchUpInterval)
	defer ticker.Stop()
	for {
		guard.Run(s.log, "search catching up", func() { s.CatchUpSearch(ctx) })
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}

// CatchUpSearch makes one pass. Exported so a test can make one when it chooses.
func (s *Server) CatchUpSearch(ctx context.Context) {
	if s.search == nil {
		return
	}
	corrected, err := s.search.CatchUp(ctx, s.log, func() bool {
		// A backup being put back replaces what this reads and writes.
		return s.backups == nil || !s.backups.Maintenance(ctx).Active
	})
	if err != nil && ctx.Err() == nil {
		s.log.Error("correcting what search holds failed", "messages", corrected, "error", err)
		return
	}
	if corrected > 0 && err == nil {
		s.log.Info("corrected what search holds", "messages", corrected)
	}
}
