package httpapi_test

import (
	"context"
	"net/http"
	"strings"
	"sync"
	"testing"
	"time"
	"uuid"

	"github.com/AnoRebel/baraza/server/internal/db/dbgen"
	"github.com/AnoRebel/baraza/server/internal/markup"
	"github.com/AnoRebel/baraza/server/internal/notify"
	"github.com/AnoRebel/baraza/server/internal/push"
)

// collectPushes has the handler built next push to a test, and returns what
// has been pushed to somebody since it was last asked.
func collectPushes(t *testing.T) func(handler http.Handler, token string) []push.Payload {
	t.Helper()
	var mu sync.Mutex
	pushed := map[string][]push.Payload{}
	pushForTest = func(_ context.Context, userID uuid.UUID, payload push.Payload) error {
		mu.Lock()
		defer mu.Unlock()
		pushed[userID.String()] = append(pushed[userID.String()], payload)
		return nil
	}
	t.Cleanup(func() { pushForTest = nil })
	return func(handler http.Handler, token string) []push.Payload {
		t.Helper()
		serverOf(handler).WaitForBackground()
		id := accountID(t, handler, token)
		mu.Lock()
		defer mu.Unlock()
		got := pushed[id]
		delete(pushed, id)
		return got
	}
}

// push raises a push by hand, as though deciding to had come before whatever
// the test has done since.
func (b blockingChannel) push(t *testing.T, ctx context.Context, token, message string) {
	t.Helper()
	serverOf(b.handler).PushForTest(ctx, uuid.MustParse(accountID(t, b.handler, token)),
		notify.Delivery{EventID: message, RoomID: uuid.MustParse(b.roomID), Sender: "juma", Body: "before"})
}

// A push says what the conversation shows, and whom a message names is still
// worked out from what its sender wrote.
func TestAPushSaysWhatTheConversationShows(t *testing.T) {
	pushedTo := collectPushes(t)
	b := newBlockingChannel(t)
	setSetting(t, b.handler, b.admin, "notifications.batch_seconds", "0")
	configureFilter(t, b.handler, b.admin, "matusi,asha", "mask")
	direct := openDirectWith(t, b.handler, b.juma, "asha")
	one := func(roomID string, body map[string]any) push.Payload {
		t.Helper()
		mustCall(t, b.handler, http.MethodPost, "/api/rooms/"+roomID+"/messages", body, b.juma, http.StatusCreated)
		got := pushedTo(b.handler, b.asha)
		if len(got) != 1 {
			t.Fatalf("%v pushed %+v, want one push", body, got)
		}
		return got[0]
	}

	// In a channel only somebody named is told, so a push is the mention found.
	for said, want := range map[string]string{
		"@asha matusi kabisa": "@**** ****** kabisa",
		"kabisa matusi @asha": "kabisa ****** @****",
	} {
		// As any plain text of it reads, which takes some of the mask for Markdown.
		want = markup.PlainText(want)
		if got := one(b.roomID, map[string]any{"body": said}); got.Body != want {
			t.Errorf("%q is pushed as %q, want %q", said, got.Body, want)
		}
	}
	if got := one(direct, map[string]any{"body": "ni matusi kabisa"}); got.Body != markup.PlainText("ni ****** kabisa") || got.Title != "juma" {
		t.Errorf("a filtered direct message is pushed as %+v", got)
	}

	// Markers come off once: what is written about them keeps them.
	if got := one(direct, map[string]any{"body": "type `**hii**` **sasa**"}); got.Body != "type **hii** sasa" {
		t.Errorf("Markdown is pushed as %q", got.Body)
	}
	if got := one(direct, map[string]any{"body": strings.Repeat("ñ", 4000)}); got.Body != strings.Repeat("ñ", 139)+"…" {
		t.Errorf("a long message is pushed as %q", got.Body)
	}
	files := []string{uploadedID(t, b.handler, b.juma, direct, "beach.png"), uploadedID(t, b.handler, b.juma, direct, "sea.png")}
	if got := one(direct, map[string]any{"attachmentIds": files}); got.Body != "📎 beach.png, sea.png" {
		t.Errorf("a message of files is pushed as %q", got.Body)
	}
}

// Edited or deleted before its push is sent.
func TestAPushSaysWhatTheMessageSaysByThen(t *testing.T) {
	pushedTo := collectPushes(t)
	b := newBlockingChannel(t)

	// Not named, so nothing is pushed until it is raised by hand below.
	edited := sendMessage(t, b.handler, b.juma, b.roomID, "before")
	deleted := sendMessage(t, b.handler, b.juma, b.roomID, "before")
	mustCall(t, b.handler, http.MethodPatch, messagePath(b.roomID, edited), map[string]any{"body": "after"}, b.juma, http.StatusCreated)
	mustCall(t, b.handler, http.MethodDelete, messagePath(b.roomID, deleted), nil, b.juma, http.StatusCreated)

	b.push(t, t.Context(), b.asha, edited)
	b.push(t, t.Context(), b.asha, deleted)
	if got := pushedTo(b.handler, b.asha); len(got) != 1 || got[0].Event != edited || got[0].Body != "after" {
		t.Errorf("pushed %+v, want only the edited message as it now is", got)
	}
}

// A push is for whoever may read the conversation as it is sent.
func TestAPushGoesOnlyToWhoeverMayReadItNow(t *testing.T) {
	for name, each := range map[string]struct {
		until func(t *testing.T, b blockingChannel)
		who   func(b blockingChannel) string
		want  int
	}{
		"nothing changed": {until: func(*testing.T, blockingChannel) {}, want: 1},
		"may no longer read the channel": {until: func(t *testing.T, b blockingChannel) {
			withdraw(t, b.handler, b.admin, "channel.read", b.roomID)
		}},
		"has left": {until: func(t *testing.T, b blockingChannel) {
			mustCall(t, b.handler, http.MethodPost, "/api/rooms/"+b.roomID+"/leave", nil, b.asha, http.StatusNoContent)
		}},
		"has blocked the sender": {until: func(t *testing.T, b blockingChannel) {
			block(t, b.handler, b.asha, b.juma)
		}},
		"moderates, and has blocked the sender": {until: func(t *testing.T, b blockingChannel) {
			block(t, b.handler, b.neema, b.juma)
		}, who: func(b blockingChannel) string { return b.neema }, want: 1},
	} {
		t.Run(name, func(t *testing.T) {
			pushedTo := collectPushes(t)
			b := newBlockingChannel(t)
			who := b.asha
			if each.who != nil {
				who = each.who(b)
			}
			message := sendMessage(t, b.handler, b.juma, b.roomID, "habari")
			each.until(t, b)
			b.push(t, t.Context(), who, message)
			if got := pushedTo(b.handler, who); len(got) != each.want {
				t.Errorf("pushed %+v, want %d", got, each.want)
			}
		})
	}
}

func TestNothingIsPushedWhenPermissionsCannotBeRead(t *testing.T) {
	pushedTo := collectPushes(t)
	b := newBlockingChannel(t)
	message := sendMessage(t, b.handler, b.juma, b.roomID, "habari")
	asha := uuid.MustParse(accountID(t, b.handler, b.asha))
	about := notify.Delivery{EventID: message, RoomID: uuid.MustParse(b.roomID), Sender: "juma", Body: "habari"}
	func() {
		if _, err := poolForTest.Exec(t.Context(), "ALTER TABLE role_permissions RENAME TO role_permissions_away"); err != nil {
			t.Fatal(err)
		}
		// Whatever happens in between, or every test after this has none.
		defer func() {
			if _, err := poolForTest.Exec(context.Background(), "ALTER TABLE role_permissions_away RENAME TO role_permissions"); err != nil {
				t.Error(err)
			}
		}()
		serverOf(b.handler).PushForTest(t.Context(), asha, about)
	}()
	if got := pushedTo(b.handler, b.asha); len(got) != 0 {
		t.Errorf("pushed %+v with no permissions to go by", got)
	}
}

/*
Nothing is read for somebody with no device to push to. The messages are locked
while it is asked: whoever reads one waits, until the time is up.
*/
func TestNothingIsReadForSomebodyWithNoDevice(t *testing.T) {
	pushOnlyToDevicesForTest = true
	defer func() { pushOnlyToDevicesForTest = false }()
	b := newBlockingChannel(t)
	message := sendMessage(t, b.handler, b.juma, b.roomID, "habari")
	asha := uuid.MustParse(accountID(t, b.handler, b.asha))

	tx, err := poolForTest.Begin(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = tx.Rollback(context.Background()) }()
	if _, err := tx.Exec(t.Context(), "LOCK TABLE events IN ACCESS EXCLUSIVE MODE"); err != nil {
		t.Fatal(err)
	}
	waits := func() bool {
		ctx, cancel := context.WithTimeout(t.Context(), time.Second)
		defer cancel()
		b.push(t, ctx, b.asha, message)
		return ctx.Err() != nil
	}
	if waits() {
		t.Error("a message was read for somebody with no device")
	}
	// One that cannot be reached: nothing is sent, since the time is up first.
	sessions, err := dbgen.New(poolForTest).ListSessionsForUser(t.Context(), asha)
	if err != nil || len(sessions) == 0 {
		t.Fatalf("%d sessions, %v", len(sessions), err)
	}
	if _, err := dbgen.New(poolForTest).SavePushSubscription(t.Context(), dbgen.SavePushSubscriptionParams{
		ID: uuid.New(), UserID: asha, Endpoint: "https://127.0.0.1:1/push", P256dhKey: "key", AuthKey: "secret",
		SessionID: &sessions[0].ID,
	}); err != nil {
		t.Fatal(err)
	}
	if !waits() {
		t.Error("no message was read for somebody with a device")
	}
}
