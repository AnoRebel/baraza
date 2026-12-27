package httpapi_test

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"slices"
	"testing"

	"github.com/AnoRebel/baraza/server/internal/attachments"
	"github.com/AnoRebel/baraza/server/internal/events"
	"github.com/AnoRebel/baraza/server/internal/storage"
)

// replicaOf is a channel whose home is the peer, with somebody here in it.
func replicaOf(t *testing.T, handler http.Handler, peer *fakePeer) (room, token string) {
	t.Helper()
	room, token = sharedRoom(t, handler, peer)
	if _, err := poolForTest.Exec(t.Context(), "UPDATE rooms SET home_server = $1 WHERE id = $2", peer.host(t), room); err != nil {
		t.Fatal(err)
	}
	return room, token
}

// messageFrom is a message a member of the peer's sent with files on it.
func messageFrom(t *testing.T, peer *fakePeer, sequence int64, names ...string) events.Event {
	t.Helper()
	nonce, _ := events.NewNonce()
	event := events.Event{
		Room: "shared@" + peer.host(t), Sender: "amina@" + peer.host(t), Origin: peer.host(t),
		Type: events.TypeMessageSent, Sequence: sequence, CreatedAt: events.Now(), Nonce: nonce,
	}
	var files []map[string]any
	for _, name := range names {
		files = append(files, map[string]any{
			"id": "0b6f6f3e-6a4e-4a39-9d87-58c1c0a2a5a1", "filename": name, "contentType": "image/png",
			"size": 2000, "sha256": digestOf([]byte(name)),
		})
	}
	event.Content, _ = json.Marshal(map[string]any{"body": "from afar", "attachments": files})
	if err := peer.keyring.Sign(&event); err != nil {
		t.Fatal(err)
	}
	return event
}

func deliver(t *testing.T, handler http.Handler, peer *fakePeer, batch ...events.Event) {
	t.Helper()
	if delivered := peer.signed(t, handler, http.MethodPost, "/api/federation/rooms/shared/events",
		map[string]any{"events": batch}); delivered.Code != http.StatusOK {
		t.Fatalf("the delivery was answered %d: %s", delivered.Code, delivered.Body)
	}
}

func TestFilesOfAMessageFetchedByCatchUpAreHeld(t *testing.T) {
	handler := newTestAPIWithAddress(t, thisServer)
	peer := newFakePeer(t, "home-key")
	room, token := replicaOf(t, handler, peer)
	server := httptest.NewServer(handler)
	defer server.Close()
	watching := listen(t, server.URL, token, room, -1)

	event := messageFrom(t, peer, 100, "far.png")
	peer.stream = []events.Event{event}
	mustCall(t, handler, http.MethodPost, "/api/admin/rooms/"+room+"/federation/catchup", nil, token, http.StatusOK)

	message := messageIn(t, handler, token, room, event.ID)
	if len(message.files()) != 1 || len(message.RemovedFiles) != 0 {
		t.Errorf("the message has files %v and says %v were removed, want its photo and nothing removed",
			message.files(), message.RemovedFiles)
	}
	frame := watching.next(t)
	payload, _ := frame["payload"].(map[string]any)
	if files, _ := payload["attachments"].([]any); payload["id"] != event.ID || len(files) != 1 || payload["removedFiles"] != nil {
		t.Errorf("an open page received %v, want the message with its photo", payload)
	}
}

func TestADeletedFileStaysDeletedWhenItsMessageIsDeliveredAgain(t *testing.T) {
	handler := newTestAPIWithAddress(t, thisServer)
	peer := newFakePeer(t, "home-key")
	room, token := replicaOf(t, handler, peer)
	event := messageFrom(t, peer, 100, "far.png")
	deliver(t, handler, peer, event)

	held := messageIn(t, handler, token, room, event.ID).files()
	if len(held) != 1 {
		t.Fatalf("the message has files %v, want one", held)
	}
	deleteFile(t, handler, token, held[0])
	deliver(t, handler, peer, event)

	message := messageIn(t, handler, token, room, event.ID)
	if len(message.files()) != 0 || !slices.Equal(message.RemovedFiles, []string{"photos"}) {
		t.Errorf("delivered again, the message has files %v and says %v were removed, want none and a photo",
			message.files(), message.RemovedFiles)
	}
}

func TestFilesNeverRecordedAreRepairedByAnotherDelivery(t *testing.T) {
	handler := newTestAPIWithAddress(t, thisServer)
	peer := newFakePeer(t, "home-key")
	room, token := replicaOf(t, handler, peer)

	refuse := func(statement string) {
		t.Helper()
		if _, err := poolForTest.Exec(context.Background(), statement); err != nil {
			t.Fatal(err)
		}
	}
	allow := "ALTER TABLE attachments DROP CONSTRAINT IF EXISTS refused_by_a_test"
	refuse("ALTER TABLE attachments ADD CONSTRAINT refused_by_a_test CHECK (filename <> 'second.png') NOT VALID")
	defer refuse(allow)

	event := messageFrom(t, peer, 100, "first.png", "second.png")
	deliver(t, handler, peer, event)
	if message := messageIn(t, handler, token, room, event.ID); len(message.files()) != 0 || len(message.RemovedFiles) != 0 {
		t.Errorf("a message whose files could not be recorded has files %v and says %v were removed, want neither",
			message.files(), message.RemovedFiles)
	}

	refuse(allow)
	deliver(t, handler, peer, event)
	if message := messageIn(t, handler, token, room, event.ID); len(message.files()) != 2 || len(message.RemovedFiles) != 0 {
		t.Errorf("delivered again, the message has files %v and says %v were removed, want both files",
			message.files(), message.RemovedFiles)
	}
}

// disconnecting is a store whose reader goes away once bytes are being removed,
// which is after the file's deletion was settled.
type disconnecting struct {
	storage.Store
	leave func()
}

func (d *disconnecting) Delete(ctx context.Context, key string) error {
	if d.leave != nil {
		d.leave()
	}
	return d.Store.Delete(ctx, key)
}

func TestARemovalIsRecordedThoughTheConnectionDropped(t *testing.T) {
	store := &disconnecting{Store: testStore(t)}
	handler := newTestAPIConfigured(t, nil, func(*attachments.Service) *attachments.Service {
		return attachments.NewService(poolForTest, store, attachments.DefaultLimits(), slog.New(slog.NewTextHandler(io.Discard, nil)))
	})
	admin := completeSetup(t, handler)
	room := makeRoom(t, handler, admin, "general", "public")
	member := registerAndSignIn(t, handler, "asha")
	mustCall(t, handler, http.MethodPost, "/api/rooms/"+room+"/join", nil, member, http.StatusOK)
	id := uploadedIDOf(t, handler, member, room, "gone.png", fileOf(t, 900))
	sendFiles(t, handler, member, room, "", id)

	ctx, leave := context.WithCancel(t.Context())
	defer leave()
	store.leave = leave
	request := httptest.NewRequest(http.MethodDelete, "/api/attachments/"+id, nil).WithContext(ctx)
	request.Header.Set("Authorization", "Bearer "+admin)
	handler.ServeHTTP(httptest.NewRecorder(), request)
	if ctx.Err() == nil {
		t.Fatal("nothing was removed from the store, so nothing was tried")
	}

	if entries := decodeAudit(t, mustCall(t, handler, http.MethodGet,
		"/api/admin/audit?limit=100&action=file.removed", nil, admin, http.StatusOK)); len(entries) != 1 {
		t.Errorf("the audit log has %d removals, want the one that happened", len(entries))
	}
}

// A page told a file does not exist says it is already gone, which must not be
// said because the database did not answer.
func TestFileDeletionDoesNotCallAFailureAbsence(t *testing.T) {
	b := newBlockingChannel(t)
	id := uploadedIDOf(t, b.handler, b.asha, b.roomID, "here.png", fileOf(t, 800))
	sendFiles(t, b.handler, b.asha, b.roomID, "", id)

	if _, err := poolForTest.Exec(t.Context(), "ALTER TABLE room_members RENAME TO room_members_away"); err != nil {
		t.Fatal(err)
	}
	defer func() {
		if _, err := poolForTest.Exec(context.Background(), "ALTER TABLE room_members_away RENAME TO room_members"); err != nil {
			t.Fatal(err)
		}
	}()
	if got := call(t, b.handler, http.MethodDelete, "/api/attachments/"+id, nil, b.neema); got.Code != http.StatusInternalServerError {
		t.Errorf("deleting a file while the database fails returned %d, want 500", got.Code)
	}
}
