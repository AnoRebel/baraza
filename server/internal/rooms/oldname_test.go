package rooms_test

import (
	"context"
	"errors"
	"testing"

	"github.com/AnoRebel/baraza/server/internal/rooms"
)

func TestOldCallLinkPrefixUnknown(t *testing.T) {
	// The prefix is checked before the store is touched, so no store is needed.
	service := rooms.NewService(nil, nil, "", nil)
	if _, err := service.CallLink(context.Background(), "tdcl_abcdefghijklmnopqrstuvwxyz"); !errors.Is(err, rooms.ErrLinkUnusable) {
		t.Fatalf("err = %v, want ErrLinkUnusable", err)
	}
	if rooms.LinkSecretPrefix != "baraza_link_" {
		t.Errorf("LinkSecretPrefix = %q", rooms.LinkSecretPrefix)
	}
}
