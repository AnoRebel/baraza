package attachments_test

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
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
	// losing, when set, fails a store after its bytes have landed.
	losing error
	// refusing, when set, may fail a removal.
	refusing func(key string) error
}

func (w *watchedStore) Put(ctx context.Context, key string, r io.Reader, size int64, contentType string) error {
	err := w.Store.Put(ctx, key, r, size, contentType)
	if w.stored != nil {
		w.stored(key)
	}
	if w.losing != nil {
		return w.losing
	}
	return err
}

func (w *watchedStore) Delete(ctx context.Context, key string) error {
	if w.removing != nil {
		w.removing(key)
	}
	if w.refusing != nil {
		if err := w.refusing(key); err != nil {
			return err
		}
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

// Bytes that could not be removed when their file was deleted are removed later,
// unless something has come to use them since.
func TestBytesThatCouldNotBeRemovedAreTriedAgain(t *testing.T) {
	s := newShelf(t)
	store := s.withStore()
	s.exec("DELETE FROM storage_deletions")
	data, other := photo(t, 60), photo(t, 61)
	gone, err := s.upload(t.Context(), data)
	if err != nil {
		t.Fatal(err)
	}
	again, err := s.upload(t.Context(), other)
	if err != nil {
		t.Fatal(err)
	}

	store.refusing = func(string) error { return errors.New("the store is having a bad moment") }
	for _, file := range []*attachments.Attachment{gone, again} {
		if _, err := s.files.Delete(t.Context(), file.ID); err != nil {
			t.Fatal(err)
		}
	}
	store.refusing = nil
	used, err := s.upload(t.Context(), other)
	if err != nil {
		t.Fatal(err)
	}

	if _, err := s.files.ReclaimQueued(t.Context(), 100); err != nil {
		t.Fatal(err)
	}
	for _, key := range []string{gone.StorageKey, gone.PreviewKey} {
		if _, err := store.Stat(t.Context(), key); !errors.Is(err, storage.ErrNotFound) {
			t.Errorf("%s is still stored: %v", key, err)
		}
	}
	s.downloads(used, other)
	s.nothingQueued()
}

// Bytes that cannot be removed go behind the rest, so they never fill every pass.
func TestBytesThatCannotBeRemovedDoNotHoldUpTheRest(t *testing.T) {
	s := newShelf(t)
	store := s.withStore()
	s.exec("DELETE FROM storage_deletions")
	s.exec(`INSERT INTO storage_deletions (key, queued_at) VALUES
		('stuck/1', now() - interval '3 hours'), ('stuck/2', now() - interval '2 hours'), ('free', now() - interval '1 hour')`)
	if err := store.Put(t.Context(), "free", strings.NewReader("x"), 1, "text/plain"); err != nil {
		t.Fatal(err)
	}
	for _, key := range []string{"stuck/1", "stuck/2"} {
		if err := store.Put(t.Context(), key, strings.NewReader("x"), 1, "text/plain"); err != nil {
			t.Fatal(err)
		}
	}
	store.refusing = func(key string) error {
		if strings.HasPrefix(key, "stuck/") {
			return errors.New("not allowed")
		}
		return nil
	}

	// A pass has room for only as many as cannot be removed.
	for range 2 {
		if _, err := s.files.ReclaimQueued(t.Context(), 2); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := store.Stat(t.Context(), "free"); !errors.Is(err, storage.ErrNotFound) {
		t.Errorf("what could be removed is still stored: %v", err)
	}
	store.refusing = nil
	if _, err := s.files.ReclaimQueued(t.Context(), 2); err != nil {
		t.Fatal(err)
	}
	s.nothingQueued()
}

// A store that refuses everything is asked a few times, not once for each file.
func TestAPassEndsWhenNothingCanBeRemoved(t *testing.T) {
	s := newShelf(t)
	store := s.withStore()
	s.exec("DELETE FROM storage_deletions")
	for i := range 20 {
		key := fmt.Sprintf("stuck/%d", i)
		s.exec("INSERT INTO storage_deletions (key, queued_at) VALUES ($1, now() - interval '1 hour')", key)
		if err := store.Put(t.Context(), key, strings.NewReader("x"), 1, "text/plain"); err != nil {
			t.Fatal(err)
		}
	}
	asked := map[string]int{}
	store.refusing = func(key string) error {
		asked[key]++
		return errors.New("the store is having a bad moment")
	}
	if _, err := s.files.ReclaimQueued(t.Context(), 100); err == nil {
		t.Error("the pass ended early and did not say so")
	}
	if len(asked) == 0 || len(asked) > 5 {
		t.Errorf("a store that refuses was asked for %d files", len(asked))
	}

	// The next pass begins with the ones not asked about yet.
	_, _ = s.files.ReclaimQueued(t.Context(), 100)
	for key, times := range asked {
		if times > 1 {
			t.Errorf("%s was asked for again before the rest", key)
		}
	}
	store.refusing = nil
	if removed, err := s.files.ReclaimQueued(t.Context(), 100); err != nil || removed != 20 {
		t.Errorf("once it could, it removed %d: %v", removed, err)
	}
	s.nothingQueued()
}

// The bytes of files that went with their conversation go too.
func TestTheBytesOfADeletedConversationAreRemoved(t *testing.T) {
	s := newShelf(t)
	store := s.withStore()
	s.exec("DELETE FROM storage_deletions")
	file, err := s.upload(t.Context(), photo(t, 70))
	if err != nil {
		t.Fatal(err)
	}
	s.exec("DELETE FROM rooms WHERE id = $1", s.room)
	if _, err := s.files.ReclaimQueued(t.Context(), 100); err != nil {
		t.Fatal(err)
	}
	if _, err := store.Stat(t.Context(), file.StorageKey); !errors.Is(err, storage.ErrNotFound) {
		t.Errorf("the file is still stored: %v", err)
	}
	s.nothingQueued()
}

// nothingQueued checks that no stored object is left waiting to be removed.
func (s *shelf) nothingQueued() {
	s.t.Helper()
	var queued int
	if err := s.pool.QueryRow(s.t.Context(), "SELECT count(*) FROM storage_deletions").Scan(&queued); err != nil || queued != 0 {
		s.t.Errorf("%d objects are still waiting to be removed (%v)", queued, err)
	}
}

// The files of deleted messages are removed a limited number at a time, and one
// that cannot be removed does not keep the others.
func TestTheFilesOfDeletedMessagesAreRemovedInBatches(t *testing.T) {
	s := newShelf(t)
	store := s.withStore()
	deleted, kept := s.message(s.room, s.asha), s.message(s.room, s.asha)
	var files []*attachments.Attachment
	for shade := range uint8(3) {
		file, err := s.upload(t.Context(), photo(t, 200+shade))
		if err != nil {
			t.Fatal(err)
		}
		s.exec("UPDATE attachments SET event_id = $1 WHERE id = $2", deleted, file.ID)
		files = append(files, file)
	}
	stays := s.file("stays.png", "stays", s.room, s.asha, kept, 5)
	s.exec("UPDATE events SET redacted_at = now() WHERE id = $1", deleted)
	store.refusing = func(key string) error {
		if key == files[0].StorageKey {
			return errors.New("the store is having a bad moment")
		}
		return nil
	}

	if removed, err := s.files.ReclaimDeleted(t.Context(), 2); err != nil || removed != 2 {
		t.Errorf("the first pass removed %d files (%v), want 2", removed, err)
	}
	if removed, err := s.files.ReclaimDeleted(t.Context(), 2); err != nil || removed != 1 {
		t.Errorf("the second pass removed %d files (%v), want the one left", removed, err)
	}
	for _, file := range files[1:] {
		if _, err := store.Stat(t.Context(), file.StorageKey); !errors.Is(err, storage.ErrNotFound) {
			t.Errorf("a file of a deleted message is still stored: %v", err)
		}
	}
	if _, err := s.files.Get(t.Context(), stays); err != nil {
		t.Errorf("a file on a message that stays was removed: %v", err)
	}
}

// Another server is refused a file once its message is gone, unless the same file
// is on another message there.
func TestAnotherServerIsRefusedTheFileOfADeletedMessage(t *testing.T) {
	s := newShelf(t)
	deleted, expired, there := s.message(s.room, s.asha), s.message(s.room, s.asha), s.message(s.room, s.asha)
	s.file("one.png", "shared", s.room, s.asha, deleted, 5)
	s.file("two.png", "shared", s.room, s.asha, expired, 5)
	if _, err := s.files.RoomFile(t.Context(), s.room, "shared"); err != nil {
		t.Fatal(err)
	}
	s.exec("UPDATE events SET redacted_at = now() WHERE id = $1", deleted)
	s.exec(`INSERT INTO message_lifetimes (event_id, room_id, kind, seconds, expires_at)
		VALUES ($1, $2, 'after_sending', 60, now())`, expired, s.room)
	if _, err := s.files.RoomFile(t.Context(), s.room, "shared"); !errors.Is(err, attachments.ErrNotFound) {
		t.Errorf("the file of messages that are gone: %v, want not found", err)
	}
	s.file("three.png", "shared", s.room, s.asha, there, 5)
	if file, err := s.files.RoomFile(t.Context(), s.room, "shared"); err != nil || file.EventID != there {
		t.Errorf("the file still on a message: %v, %v", file, err)
	}
}

// A file sent while the sweep of unsent files is running is not one of them.
func TestTheSweepKeepsAFileBeingSent(t *testing.T) {
	s := newShelf(t)
	s.withStore()
	file, err := s.upload(t.Context(), photo(t, 80))
	if err != nil {
		t.Fatal(err)
	}
	s.exec("UPDATE attachments SET created_at = now() - interval '2 days'")
	message := s.message(s.room, s.asha)

	sending, err := s.pool.Begin(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = sending.Rollback(context.Background()) }()
	if _, err := sending.Exec(t.Context(), "UPDATE attachments SET event_id = $1 WHERE id = $2", message, file.ID); err != nil {
		t.Fatal(err)
	}
	swept := make(chan error, 1)
	go func() {
		_, err := s.files.ReclaimOrphans(context.WithoutCancel(t.Context()), time.Hour, 100)
		swept <- err
	}()
	// Either it finishes, or it waits for the file to be sent.
	select {
	case err := <-swept:
		swept <- err
	case <-time.After(300 * time.Millisecond):
	}
	if err := sending.Commit(t.Context()); err != nil {
		t.Fatal(err)
	}
	if err := <-swept; err != nil {
		t.Fatal(err)
	}
	if _, err := s.files.Get(t.Context(), file.ID); err != nil {
		t.Errorf("a file that was being sent was removed: %v", err)
	}
}

// Nor is a file deleted while it is being made an event's cover.
func TestAFileBecomingACoverIsNotDeleted(t *testing.T) {
	s := newShelf(t)
	s.withStore()
	file, err := s.upload(t.Context(), photo(t, 81))
	if err != nil {
		t.Fatal(err)
	}
	s.exec(`INSERT INTO calendar_events (id, uid, kind, visibility, title, starts_at, ends_at, time_zone)
		VALUES ($1, 'one', 'meetup', 'public', 'A meeting', now(), now() + interval '1 hour', 'UTC')`, s.other)

	planning, err := s.pool.Begin(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = planning.Rollback(context.Background()) }()
	if _, err := planning.Exec(t.Context(), "UPDATE calendar_events SET cover_attachment_id = $1", file.ID); err != nil {
		t.Fatal(err)
	}
	deleted := make(chan error, 1)
	go func() {
		_, err := s.files.Remove(context.WithoutCancel(t.Context()), file.ID)
		deleted <- err
	}()
	time.Sleep(300 * time.Millisecond)
	if err := planning.Commit(t.Context()); err != nil {
		t.Fatal(err)
	}
	if err := <-deleted; !errors.Is(err, attachments.ErrHeld) {
		t.Errorf("deleting an event's cover: %v, want it refused", err)
	}
	if _, err := s.files.Get(t.Context(), file.ID); err != nil {
		t.Errorf("an event's cover was deleted: %v", err)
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

// A picture whose storing failed after its bytes landed is not left behind.
func TestAPictureThatFailedToStoreIsRemoved(t *testing.T) {
	s := newShelf(t)
	store := s.withStore()
	s.exec("DELETE FROM storage_deletions")
	var keys []string
	store.stored = func(key string) { keys = append(keys, key) }
	store.losing = errors.New("the answer never came")

	if _, err := s.files.PutAvatar(t.Context(), s.asha, bytes.NewReader(photo(t, 80))); !errors.Is(err, store.losing) {
		t.Errorf("a profile picture: %v", err)
	}
	drawn, err := s.files.DrawBackground(t.Context(), bytes.NewReader(photo(t, 81)))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.files.PutBackground(t.Context(), s.asha, drawn); !errors.Is(err, store.losing) {
		t.Errorf("a background: %v", err)
	}

	if len(keys) != 2 {
		t.Fatalf("%d pictures were stored, want 2", len(keys))
	}
	for _, key := range keys {
		if _, err := store.Stat(t.Context(), key); !errors.Is(err, storage.ErrNotFound) {
			t.Errorf("%s was left behind: %v", key, err)
		}
	}
	s.nothingQueued()
}

// A picture somebody has is kept, even when its file was queued for removal.
func TestAPictureInUseIsNotRemoved(t *testing.T) {
	s := newShelf(t)
	store := s.withStore()
	s.exec("DELETE FROM storage_deletions")
	s.exec("UPDATE users SET avatar_key = 'avatars/kept', chat_background_key = 'backgrounds/kept' WHERE id = $1", s.asha)
	for _, key := range []string{"avatars/kept", "backgrounds/kept", "backgrounds/gone"} {
		if err := store.Put(t.Context(), key, strings.NewReader("x"), 1, "image/jpeg"); err != nil {
			t.Fatal(err)
		}
		s.exec("INSERT INTO storage_deletions (key) VALUES ($1)", key)
	}
	if removed, err := s.files.ReclaimQueued(t.Context(), 100); err != nil || removed != 1 {
		t.Errorf("%d were removed (%v), want the one nobody has", removed, err)
	}
	for _, key := range []string{"avatars/kept", "backgrounds/kept"} {
		if _, err := store.Stat(t.Context(), key); err != nil {
			t.Errorf("%s was removed: %v", key, err)
		}
	}
}
