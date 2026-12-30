package projects

import (
	"bytes"
	"context"
	"log/slog"
	"strings"
	"testing"
	"testing/synctest"
	"time"
)

// Neither half of the upkeep keeps the other, or the next pass, from being done.
func TestUpkeepThatPanicsIsTriedAgain(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var out bytes.Buffer
		// Without a database, everything panics.
		service := &Service{log: slog.New(slog.NewTextHandler(&out, nil))}
		ctx, cancel := context.WithTimeout(t.Context(), maintenanceInterval+time.Second)
		defer cancel()
		service.MaintainPeriodically(ctx)
		if panics := strings.Count(out.String(), "background work panicked"); panics != 4 {
			t.Errorf("%d of four pieces of work were tried: %s", panics, out.String())
		}
	})
}
