package attachments_test

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"image"
	"image/color"
	"image/png"
	"io"
	"strings"
	"testing"
	"time"

	"github.com/AnoRebel/baraza/server/internal/attachments"
	"github.com/AnoRebel/baraza/server/internal/dbtest"
	"github.com/AnoRebel/baraza/server/internal/storage"
)

// watchedStore lets a test act at the moment something is stored or removed.
type watchedStore struct {
	storage.Store
	stored   func(key string)
	removing func(key string)
}

func (w *watchedStore) Put(ctx context.Context, key string, r io.Reader, size int64, contentType string) error {
	err := w.Store.Put(ctx, key, r, size, contentType)
	if w.stored != nil {
		w.stored(key)
	}
	return err
}

func (w *watchedStore) Delete(ctx context.Context, key string) error {
	if w.removing != nil {
		w.removing(key)
	}
	return w.Store.Delete(ctx, key)
}

// withStore gives the shelf somewhere to keep bytes.
func (s *shelf) withStore() *watchedStore {
	s.t.Helper()
	local, err := storage.NewLocal(s.t.TempDir())
	if err != nil {
		s.t.Fatal(err)
	}
	s.t.Cleanup(func() { local.Close() })
	store := &watchedStore{Store: local}
	s.files = attachments.NewService(s.pool, store, attachments.DefaultLimits(), dbtest.Logger())
	return store
}

func (s *shelf) upload(ctx context.Context, data []byte) (*attachments.Attachment, error) {
	return s.files.Upload(ctx, s.room, s.asha, "asha@here", "beach.png", bytes.NewReader(data))
}

// downloads checks that a file and its preview can both be read.
func (s *shelf) downloads(file *attachments.Attachment, want []byte) {
	s.t.Helper()
	reader, err := s.files.Open(s.t.Context(), file)
	if err != nil {
		s.t.Fatalf("the file cannot be read: %v", err)
	}
	defer reader.Close()
	if got, _ := io.ReadAll(reader); !bytes.Equal(got, want) {
		s.t.Error("the file read is not the file uploaded")
	}
	preview, err := s.files.OpenPreview(s.t.Context(), file)
	if err != nil {
		s.t.Fatalf("the preview cannot be read: %v", err)
	}
	preview.Close()
}

func photo(t *testing.T, shade uint8) []byte {
	t.Helper()
	picture := image.NewRGBA(image.Rect(0, 0, 32, 32))
	for i := range 32 {
		picture.Set(i, i, color.RGBA{R: shade, A: 255})
	}
	var out bytes.Buffer
	if err := png.Encode(&out, picture); err != nil {
		t.Fatal(err)
	}
	return out.Bytes()
}

// An upload stores the bytes well before it records them, and the last other
// file using them may be deleted in between.
func TestAnUploadSurvivesADeletionBeforeItIsRecorded(t *testing.T) {
	s := newShelf(t)
	store := s.withStore()
	data := photo(t, 90)
	first, err := s.upload(t.Context(), data)
	if err != nil {
		t.Fatal(err)
	}

	store.stored = func(key string) {
		if !strings.HasPrefix(key, "preview/") {
			return
		}
		store.stored = nil
		if freed, err := s.files.Delete(t.Context(), first.ID); err != nil || freed != first.Size {
			t.Errorf("deleting the other copy freed %d: %v", freed, err)
		}
	}
	second, err := s.upload(t.Context(), data)
	if err != nil {
		t.Fatal(err)
	}
	if store.stored != nil {
		t.Fatal("no preview was stored, so nothing was tried")
	}
	s.downloads(second, data)
}

// And an upload that is recorded while the bytes are being removed.
func TestAnUploadSurvivesADeletionRemovingItsBytes(t *testing.T) {
	s := newShelf(t)
	store := s.withStore()
	data := photo(t, 120)
	first, err := s.upload(t.Context(), data)
	if err != nil {
		t.Fatal(err)
	}

	type result struct {
		file *attachments.Attachment
		err  error
	}
	uploaded := make(chan result, 1)
	store.removing = func(string) {
		store.removing = nil
		done := make(chan struct{})
		go func() {
			defer close(done)
			file, err := s.upload(context.WithoutCancel(t.Context()), data)
			uploaded <- result{file, err}
		}()
		// Either it finishes, or it waits for this deletion to.
		for {
			select {
			case <-done:
				return
			case <-t.Context().Done():
				return
			case <-time.After(10 * time.Millisecond):
			}
			var waiting bool
			if err := s.pool.QueryRow(t.Context(), `SELECT EXISTS (SELECT 1 FROM pg_locks
				WHERE locktype = 'advisory' AND NOT granted
				  AND database = (SELECT oid FROM pg_database WHERE datname = current_database()))`).Scan(&waiting); err != nil || waiting {
				return
			}
		}
	}
	if _, err := s.files.Delete(t.Context(), first.ID); err != nil {
		t.Fatal(err)
	}
	second := <-uploaded
	if second.err != nil {
		t.Fatal(second.err)
	}
	s.downloads(second.file, data)
}

// A file from elsewhere deleted while it is being copied leaves nothing behind.
func TestACopyOfAFileDeletedMeanwhileIsNotKept(t *testing.T) {
	s := newShelf(t)
	store := s.withStore()
	data := photo(t, 150)
	digest := digestOf(data)
	message := s.message(s.room, s.asha)
	if err := s.files.RecordRemote(t.Context(), s.room, message, "amina@there", "there", []attachments.RemoteFile{
		{Filename: "far.png", ContentType: "image/png", Size: int64(len(data)), SHA256: digest},
	}); err != nil {
		t.Fatal(err)
	}
	files, err := s.files.ForEvent(t.Context(), message)
	if err != nil || len(files) != 1 {
		t.Fatalf("the message has %d files: %v", len(files), err)
	}

	var previews []string
	store.stored = func(key string) {
		if strings.HasPrefix(key, "preview/") {
			previews = append(previews, key)
			return
		}
		if _, err := s.files.Delete(t.Context(), files[0].ID); err != nil && !errors.Is(err, attachments.ErrNotFound) {
			t.Error(err)
		}
		// As though the bytes had arrived a moment later.
		_ = store.Store.Put(t.Context(), key, bytes.NewReader(data), int64(len(data)), "image/png")
	}
	if err := s.files.CopyRemote(t.Context(), files[0], 0, func(context.Context) (io.ReadCloser, error) {
		return io.NopCloser(bytes.NewReader(data)), nil
	}); err != nil {
		t.Fatal(err)
	}
	for _, key := range append(previews, digest) {
		if _, err := store.Stat(t.Context(), key); !errors.Is(err, storage.ErrNotFound) {
			t.Errorf("%s was left behind with nothing using it", key)
		}
	}
}

// The files of one message are recorded together or not at all, since one that
// has some of them is taken to have all of them.
func TestRemoteFilesAreRecordedTogether(t *testing.T) {
	s := newShelf(t)
	s.withStore()
	s.exec("ALTER TABLE attachments ADD CONSTRAINT refused_by_a_test CHECK (filename <> 'second.png') NOT VALID")
	allow := func() {
		if _, err := s.pool.Exec(context.Background(), "ALTER TABLE attachments DROP CONSTRAINT IF EXISTS refused_by_a_test"); err != nil {
			t.Error(err)
		}
	}
	defer allow()

	message := s.message(s.room, s.asha)
	described := []attachments.RemoteFile{
		{Filename: "first.png", ContentType: "image/png", Size: 5, SHA256: digestOf([]byte("first"))},
		{Filename: "second.png", ContentType: "image/png", Size: 6, SHA256: digestOf([]byte("second"))},
	}
	record := func() (int, error) {
		err := s.files.RecordRemote(t.Context(), s.room, message, "amina@there", "there", described)
		files, listErr := s.files.ForEvent(t.Context(), message)
		if listErr != nil {
			t.Fatal(listErr)
		}
		return len(files), err
	}
	if held, err := record(); err == nil || held != 0 {
		t.Errorf("a failure half way left %d files recorded (%v), want none and an error", held, err)
	}
	allow()
	if held, err := record(); err != nil || held != 2 {
		t.Errorf("recording them again left %d files (%v), want both", held, err)
	}
}

func digestOf(data []byte) string {
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}
