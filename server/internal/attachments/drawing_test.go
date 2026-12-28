package attachments

import (
	"bytes"
	"context"
	"errors"
	"image"
	"image/png"
	"testing"
	"time"
	"uuid"

	"github.com/AnoRebel/baraza/server/internal/storage"
)

func blankPNG(t *testing.T, width, height int) []byte {
	t.Helper()
	var out bytes.Buffer
	if err := png.Encode(&out, image.NewGray(image.Rect(0, 0, width, height))); err != nil {
		t.Fatal(err)
	}
	return out.Bytes()
}

// Profile pictures and backgrounds wait for the same few places, and somebody
// who gives up while waiting takes none.
func TestChosenPicturesWaitForAPlace(t *testing.T) {
	store, err := storage.NewLocal(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { store.Close() })
	s := NewService(nil, store, DefaultLimits(), nil)
	picture := blankPNG(t, 8, 8)
	ways := map[string]func(context.Context) error{
		"a profile picture": func(ctx context.Context) error {
			_, err := s.PutAvatar(ctx, uuid.New(), bytes.NewReader(picture))
			return err
		},
		"a background": func(ctx context.Context) error {
			_, err := s.DrawBackground(ctx, bytes.NewReader(picture))
			return err
		},
	}

	for range cap(s.drawing) {
		s.drawing <- struct{}{}
	}
	for name, draw := range ways {
		ctx, cancel := context.WithTimeout(t.Context(), 50*time.Millisecond)
		if err := draw(ctx); !errors.Is(err, context.DeadlineExceeded) {
			t.Errorf("%s with no place free ended with %v, want it to wait until given up", name, err)
		}
		cancel()
	}

	// With one place, each has to leave it for the next.
	<-s.drawing
	for range 2 {
		for name, draw := range ways {
			ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
			if err := draw(ctx); err != nil {
				t.Errorf("%s with a place free: %v", name, err)
			}
			cancel()
		}
	}
	if len(s.drawing) != cap(s.drawing)-1 {
		t.Errorf("%d places are taken with nothing being drawn", len(s.drawing)-cap(s.drawing)+1)
	}
}

func TestABackgroundHasFewerPixelsThanAPreviewMay(t *testing.T) {
	s := NewService(nil, nil, DefaultLimits(), nil)
	if _, err := s.DrawBackground(t.Context(), bytes.NewReader(blankPNG(t, 4001, 4000))); !errors.Is(err, ErrSourceTooLarge) {
		t.Errorf("one past 16 million pixels: %v, want it refused as too large", err)
	}
	if _, err := s.DrawBackground(t.Context(), bytes.NewReader(blankPNG(t, 4000, 4000))); err != nil {
		t.Errorf("one of 16 million pixels: %v", err)
	}
}
