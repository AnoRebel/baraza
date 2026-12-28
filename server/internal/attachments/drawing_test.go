package attachments

import (
	"bytes"
	"context"
	"errors"
	"image"
	"image/png"
	"io"
	"os"
	"path/filepath"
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

// takePlaces leaves so many places free, and gives the rest back at the end.
func takePlaces(t *testing.T, free int) {
	t.Helper()
	taken := cap(unpacking) - free
	for range taken {
		unpacking <- struct{}{}
	}
	t.Cleanup(func() {
		for range taken {
			<-unpacking
		}
	})
}

// waysToUnpack are all the ways a picture somebody sent is unpacked.
func waysToUnpack(t *testing.T) map[string]func(context.Context) error {
	t.Helper()
	store, err := storage.NewLocal(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { store.Close() })
	s := NewService(nil, store, DefaultLimits(), nil)
	picture := blankPNG(t, 8, 8)
	return map[string]func(context.Context) error{
		"a preview": func(ctx context.Context) error {
			_, err := LocalProcessor{}.Process(ctx, bytes.NewReader(picture), "image/png")
			return err
		},
		"a cover": func(ctx context.Context) error {
			_, err := GenerateObscured(ctx, bytes.NewReader(picture))
			return err
		},
		"a profile picture": func(ctx context.Context) error {
			_, err := s.PutAvatar(ctx, uuid.New(), bytes.NewReader(picture))
			return err
		},
		"a background": func(ctx context.Context) error {
			_, err := s.DrawBackground(ctx, bytes.NewReader(picture))
			return err
		},
	}
}

// Every way waits for the same two places, and somebody who gives up while
// waiting takes none.
func TestPicturesWaitForAPlace(t *testing.T) {
	ways := waysToUnpack(t)
	if cap(unpacking) != 2 {
		t.Fatalf("%d pictures are unpacked at once, want 2", cap(unpacking))
	}
	takePlaces(t, 0)
	for name, draw := range ways {
		ctx, cancel := context.WithTimeout(t.Context(), 50*time.Millisecond)
		if err := draw(ctx); !errors.Is(err, context.DeadlineExceeded) {
			t.Errorf("%s with no place free ended with %v, want it to wait until given up", name, err)
		}
		cancel()
	}
	if len(unpacking) != cap(unpacking) {
		t.Errorf("%d places are taken after giving up, want the %d taken before", len(unpacking), cap(unpacking))
	}
}

// With one place, each has to leave it for the next, however it ends.
func TestAPlaceIsGivenBack(t *testing.T) {
	ways := waysToUnpack(t)
	takePlaces(t, 1)
	broken := blankPNG(t, 64, 64)
	broken = broken[:len(broken)-20]
	for range 2 {
		for name, draw := range ways {
			ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
			if err := draw(ctx); err != nil {
				t.Errorf("%s with a place free: %v", name, err)
			}
			cancel()
		}
		if _, err := GenerateThumbnail(t.Context(), bytes.NewReader(broken), "image/png", 32); err == nil {
			t.Error("a picture cut short was drawn")
		}
		func() {
			defer func() { _ = recover() }()
			_, _ = unpack(t.Context(), blankPNG(t, 8, 8), func(image.Rectangle) (int, int) { panic("a fault") })
			t.Error("the fault was not passed on")
		}()
		if len(unpacking) != cap(unpacking)-1 {
			t.Fatalf("%d places are taken with nothing being unpacked, want 1", len(unpacking))
		}
	}
}

// Somebody who has already gone has nothing unpacked for them, even with a
// place free.
func TestNothingIsUnpackedForSomebodyWhoLeft(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	for range 20 {
		_, err := unpack(ctx, blankPNG(t, 8, 8), func(image.Rectangle) (int, int) {
			t.Fatal("it was unpacked")
			return 1, 1
		})
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("ended with %v", err)
		}
	}
}

// placesWhenRead tells how many places are taken when it is read.
type placesWhenRead struct {
	io.Reader
	taken int
}

func (r *placesWhenRead) Read(p []byte) (int, error) {
	r.taken = max(r.taken, len(unpacking))
	return r.Reader.Read(p)
}

func TestReadingAPictureHoldsNoPlace(t *testing.T) {
	picture := blankPNG(t, 8, 8)
	for name, read := range map[string]func(io.Reader) error{
		"a preview": func(r io.Reader) error {
			_, err := GenerateThumbnail(t.Context(), r, "image/png", 32)
			return err
		},
		"a cover": func(r io.Reader) error {
			_, err := GenerateObscured(t.Context(), r)
			return err
		},
	} {
		source := &placesWhenRead{Reader: bytes.NewReader(picture)}
		if err := read(source); err != nil {
			t.Errorf("%s: %v", name, err)
		}
		if source.taken != 0 {
			t.Errorf("%s was read while holding a place", name)
		}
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

// processorSeen notes whether the time it was given has an end.
type processorSeen struct{ limited bool }

func (p *processorSeen) Process(ctx context.Context, _ io.Reader, _ string) (*Thumbnail, error) {
	_, p.limited = ctx.Deadline()
	return nil, ErrNotThumbnailable
}

// Making a preview may have to wait its turn, and is not given up on for that.
func TestAPreviewIsNotCutShortForWaiting(t *testing.T) {
	seen := &processorSeen{}
	s := NewService(nil, nil, DefaultLimits(), nil).WithProcessor(seen)
	spooled, err := os.Create(filepath.Join(t.TempDir(), "sent"))
	if err != nil {
		t.Fatal(err)
	}
	defer spooled.Close()
	s.makePreview(t.Context(), spooled, "image/png", false)
	if seen.limited {
		t.Error("the preview was given only so long, its wait included")
	}
}
