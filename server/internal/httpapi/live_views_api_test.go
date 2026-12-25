package httpapi_test

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/AnoRebel/baraza/server/internal/moderation"
)

// readTo moves somebody's read mark to a message, as a page does when it is
// shown one: the channel's mark, or that of the thread named.
func (b blockingChannel) readTo(t *testing.T, token, threadID, eventID string) {
	t.Helper()

	var sequence int64
	if err := poolForTest.QueryRow(t.Context(), "SELECT sequence FROM events WHERE id = $1", eventID).Scan(&sequence); err != nil {
		t.Fatal(err)
	}
	path := "/api/rooms/" + b.roomID
	if threadID != "" {
		path += "/threads/" + threadID
	}
	mustCall(t, b.handler, http.MethodPost, path+"/read", map[string]any{"sequence": sequence}, token, http.StatusNoContent)
}

// viewsOf is when each person first saw a message, by username.
func viewsOf(t *testing.T, eventID string) map[string]time.Time {
	t.Helper()

	rows, err := poolForTest.Query(t.Context(), `
		SELECT username, seen_at FROM message_views JOIN users ON users.id = viewer_id
		WHERE event_id = $1`, eventID)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	views := map[string]time.Time{}
	for rows.Next() {
		var name string
		var seen time.Time
		if err := rows.Scan(&name, &seen); err != nil {
			t.Fatal(err)
		}
		views[name] = seen
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	return views
}

// goesAt makes a pass over message lifetimes and is when a message is to go,
// nil while that waits for somebody.
func goesAt(t *testing.T, eventID string) *time.Time {
	t.Helper()

	service := moderation.NewService(poolForTest, slog.New(slog.DiscardHandler))
	if _, err := service.ExpireLifetimes(t.Context(), 100, nil); err != nil {
		t.Fatal(err)
	}
	var at *time.Time
	if err := poolForTest.QueryRow(t.Context(),
		"SELECT expires_at FROM message_lifetimes WHERE event_id = $1", eventID).Scan(&at); err != nil {
		t.Fatal(err)
	}
	return at
}

// goesAfter checks that a message goes a minute after a moment between two.
func goesAfter(t *testing.T, eventID string, from, to time.Time) {
	t.Helper()

	at := goesAt(t, eventID)
	if at == nil {
		t.Fatal("the message waits for somebody, though everybody has read it")
	}
	// The database keeps microseconds, and may be a moment apart from here.
	if seen := at.Add(-time.Minute); seen.Before(from.Add(-time.Second)) || seen.After(to.Add(time.Second)) {
		t.Errorf("its minute starts at %s, want between %s and %s", seen, from, to)
	}
}

func (b blockingChannel) afterSeeing(t *testing.T, token, eventID string) {
	t.Helper()
	if got := setLifetime(t, b.handler, token, b.roomID, eventID, "after_seeing", 60); got.Code != http.StatusOK {
		t.Fatalf("setting a lifetime returned %d: %s", got.Code, got.Body)
	}
}

// newLiveChannel is a channel of three with nobody blocked, where asha sends
// and juma and the administrator have it open.
func newLiveChannel(t *testing.T) blockingChannel {
	t.Helper()

	b := newBlockingChannel(t)
	mustCall(t, b.handler, http.MethodPost, "/api/rooms/"+b.roomID+"/leave", nil, b.neema, http.StatusNoContent)
	return b
}

// Somebody with the conversation open is sent the message and moves their mark
// past it, and never asks for the conversation again.
func TestAMessageReadAsItArrivesGoesOnTime(t *testing.T) {
	b := newLiveChannel(t)
	server := httptest.NewServer(b.handler)
	defer server.Close()
	juma := listen(t, server.URL, b.juma, b.roomID, -1)
	admin := listen(t, server.URL, b.admin, b.roomID, -1)

	said := sendMessage(t, b.handler, b.asha, b.roomID, "read this")
	b.afterSeeing(t, b.asha, said)
	for _, live := range []liveChannel{juma, admin} {
		for live.next(t)["type"] != "event" {
		}
	}

	b.readTo(t, b.juma, "", said)
	if at := goesAt(t, said); at != nil {
		t.Fatalf("the message goes at %s, before the administrator has read it", at)
	}
	from := time.Now()
	b.readTo(t, b.admin, "", said)
	goesAfter(t, said, from, time.Now())
	if len(viewsOf(t, said)) != 2 {
		t.Errorf("the views are %v, want one from each of the two who read it", viewsOf(t, said))
	}
	if !expireNow(t, b.roomID, said) {
		t.Error("the message did not go once its time was up")
	}
}

// A thread has a mark of its own, and the channel's says nothing of a reply,
// nor a thread's of the channel.
func TestAReplyReadAsItArrivesGoesOnTime(t *testing.T) {
	b := newLiveChannel(t)
	root := sendMessage(t, b.handler, b.asha, b.roomID, "a question")
	reply, _ := replyIn(t, b.handler, b.asha, b.roomID, root, map[string]any{"body": "read this"})["id"].(string)
	b.afterSeeing(t, b.asha, reply)
	between := sendMessage(t, b.handler, b.asha, b.roomID, "in the channel")
	b.afterSeeing(t, b.asha, between)
	last, _ := replyIn(t, b.handler, b.asha, b.roomID, root, map[string]any{"body": "and this"})["id"].(string)

	b.readTo(t, b.admin, "", last)
	b.readTo(t, b.juma, "", last)
	if views := viewsOf(t, reply); len(views) != 0 {
		t.Fatalf("the channel's mark counts as seeing a reply: %v", views)
	}
	if at := goesAt(t, reply); at != nil {
		t.Fatalf("the reply goes at %s, and nobody has opened the thread", at)
	}
	if views := viewsOf(t, between); len(views) != 2 {
		t.Errorf("the message between has views %v, want two", views)
	}

	later := sendMessage(t, b.handler, b.asha, b.roomID, "in the channel again")
	b.afterSeeing(t, b.asha, later)
	b.readTo(t, b.admin, root, later)
	from := time.Now()
	b.readTo(t, b.juma, root, later)
	goesAfter(t, reply, from, time.Now())
	if views := viewsOf(t, later); len(views) != 0 {
		t.Errorf("a thread's mark counts as seeing a message in the channel: %v", views)
	}
}

// Whoever has read it already starts their time when it is given one.
func TestALifetimeSetAfterReadingStartsThen(t *testing.T) {
	b := newLiveChannel(t)
	root := sendMessage(t, b.handler, b.asha, b.roomID, "read this")
	reply, _ := replyIn(t, b.handler, b.asha, b.roomID, root, map[string]any{"body": "and this"})["id"].(string)
	unread := sendMessage(t, b.handler, b.asha, b.roomID, "not read")
	for _, token := range []string{b.juma, b.admin} {
		b.readTo(t, token, "", reply)
	}
	b.readTo(t, b.juma, root, reply)

	from := time.Now()
	for _, id := range []string{root, reply, unread} {
		if views := viewsOf(t, id); len(views) != 0 {
			t.Fatalf("a message without a lifetime has views from the marks: %v", views)
		}
		b.afterSeeing(t, b.asha, id)
	}
	goesAfter(t, root, from, time.Now())
	if views := viewsOf(t, reply); len(views) != 1 || views["juma"].IsZero() {
		t.Errorf("the reply's views are %v, want juma's, who alone read the thread", views)
	}
	if views := viewsOf(t, unread); len(views) != 0 {
		t.Errorf("a message nobody has read has views %v", views)
	}
	if at := goesAt(t, unread); at != nil {
		t.Errorf("a message nobody has read goes at %s", at)
	}
}

// A mark being moved while the lifetime is set is waited for, whichever of the
// two is first.
func TestALifetimeSetWhileAMarkMovesCountsIt(t *testing.T) {
	b := newLiveChannel(t)
	said := sendMessage(t, b.handler, b.asha, b.roomID, "read this")

	moving, err := poolForTest.Begin(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = moving.Rollback(context.Background()) }()
	if _, err := moving.Exec(t.Context(), `
		UPDATE room_members SET read_sequence = (SELECT sequence FROM events WHERE id = $1)
		WHERE room_id = $2 AND user_id = (SELECT id FROM users WHERE username = 'juma')`, said, b.roomID); err != nil {
		t.Fatal(err)
	}
	set := make(chan int, 1)
	go func() {
		set <- setLifetime(t, b.handler, b.asha, b.roomID, said, "after_seeing", 60).Code
	}()
	select {
	case <-set:
	case <-time.After(300 * time.Millisecond):
		if err := moving.Commit(t.Context()); err != nil {
			t.Fatal(err)
		}
		if code := <-set; code != http.StatusOK {
			t.Fatalf("setting the lifetime answered %d", code)
		}
	}
	if views := viewsOf(t, said); len(views) != 1 || views["juma"].IsZero() {
		t.Errorf("the views are %v, want juma's, whose mark was moving", views)
	}
}

// What a block hides is not seen by a mark that goes past it, and counts for
// nothing once the block is lifted.
func TestAMarkPastAHiddenMessageIsNoView(t *testing.T) {
	b := newLiveChannel(t)
	block(t, b.handler, b.juma, b.asha)
	early := sendMessage(t, b.handler, b.asha, b.roomID, "given its lifetime before")
	b.afterSeeing(t, b.asha, early)
	late := sendMessage(t, b.handler, b.asha, b.roomID, "given its lifetime after")

	b.readTo(t, b.juma, "", late)
	b.afterSeeing(t, b.asha, late)
	from := time.Now()
	b.readTo(t, b.admin, "", late)
	for _, id := range []string{early, late} {
		if views := viewsOf(t, id); len(views) != 1 || views["founder"].IsZero() {
			t.Errorf("the views are %v, want the administrator's alone", views)
		}
	}
	goesAfter(t, late, from, time.Now())

	second := sendMessage(t, b.handler, b.asha, b.roomID, "another")
	b.afterSeeing(t, b.asha, second)
	b.readTo(t, b.juma, "", second)
	b.readTo(t, b.admin, "", second)
	mustCall(t, b.handler, http.MethodDelete, "/api/me/blocks/"+accountID(t, b.handler, b.asha), nil, b.juma, http.StatusNoContent)
	third := sendMessage(t, b.handler, b.admin, b.roomID, "somebody else")
	b.readTo(t, b.juma, "", third)
	if at := goesAt(t, second); at != nil {
		t.Errorf("the message goes at %s, unread by somebody it was hidden from and is not now", at)
	}
}

// The first look is what counts, however it was recorded, and one's own message
// is not something one sees.
func TestAMarkKeepsAnEarlierView(t *testing.T) {
	b := newLiveChannel(t)
	said := sendMessage(t, b.handler, b.asha, b.roomID, "read this")
	b.read(t, b.juma, "/api/rooms/"+b.roomID+"/timeline")
	first := time.Now().Add(-time.Hour).Truncate(time.Second)
	if _, err := poolForTest.Exec(t.Context(), "UPDATE message_views SET seen_at = $1", first); err != nil {
		t.Fatal(err)
	}

	b.afterSeeing(t, b.asha, said)
	b.readTo(t, b.juma, "", said)
	b.afterSeeing(t, b.asha, said)
	b.readTo(t, b.asha, "", said)
	if views := viewsOf(t, said); len(views) != 1 || !views["juma"].Equal(first) {
		t.Errorf("the views are %v, want juma's of %s and no other", views, first)
	}
}

// A mark that does not move changes nothing at all.
func TestAMarkThatDoesNotMoveWritesNothing(t *testing.T) {
	b := newLiveChannel(t)
	root := sendMessage(t, b.handler, b.asha, b.roomID, "a question")
	reply, _ := replyIn(t, b.handler, b.asha, b.roomID, root, map[string]any{"body": "an answer"})["id"].(string)
	rows := func() string {
		t.Helper()
		var written string
		if err := poolForTest.QueryRow(t.Context(), `
			SELECT concat_ws(' / ',
				(SELECT string_agg(ctid::text || xmin::text, ',' ORDER BY ctid) FROM room_members),
				(SELECT string_agg(ctid::text || xmin::text, ',' ORDER BY ctid) FROM thread_reads))`).Scan(&written); err != nil {
			t.Fatal(err)
		}
		return written
	}
	for _, thread := range []string{"", root} {
		before := rows()
		b.readTo(t, b.juma, thread, reply)
		moved := rows()
		if moved == before {
			t.Fatal("moving a mark wrote nothing, so this would not notice")
		}
		b.readTo(t, b.juma, thread, reply)
		b.readTo(t, b.juma, thread, root)
		if rows() != moved {
			t.Errorf("a mark that stays where it is was written again (thread %q)", thread)
		}
	}
}

// By the time somebody has a page of messages, it is stored that they saw them.
func TestAPagesViewsAreStoredBeforeItIsAnswered(t *testing.T) {
	b := newLiveChannel(t)
	said := sendMessage(t, b.handler, b.asha, b.roomID, "read this")

	// Held up from outside, which only something waited for would notice.
	holding, err := poolForTest.Begin(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = holding.Rollback(context.Background()) }()
	if _, err := holding.Exec(t.Context(), "LOCK TABLE message_views IN EXCLUSIVE MODE"); err != nil {
		t.Fatal(err)
	}
	request := httptest.NewRequest(http.MethodGet, "/api/rooms/"+b.roomID+"/timeline", nil)
	request.Header.Set("Authorization", "Bearer "+b.juma)
	page := &announcedAnswer{ResponseRecorder: httptest.NewRecorder(), begun: make(chan struct{})}
	finished := make(chan struct{})
	go func() {
		defer close(finished)
		b.handler.ServeHTTP(page, request)
	}()
	select {
	case <-page.begun:
		t.Error("the page was answered before its views were stored")
	case <-time.After(500 * time.Millisecond):
	}
	if err := holding.Commit(t.Context()); err != nil {
		t.Fatal(err)
	}
	<-finished
	if page.Code != http.StatusOK {
		t.Errorf("the page answered %d", page.Code)
	}
	if views := viewsOf(t, said); views["juma"].IsZero() {
		t.Errorf("the views are %v, want juma's", views)
	}
}

// announcedAnswer says when an answer begins. The harness waits for work left
// in the background before a request returns, which would hide that some was.
type announcedAnswer struct {
	*httptest.ResponseRecorder
	begun chan struct{}
	once  sync.Once
}

func (a *announcedAnswer) WriteHeader(status int) {
	a.once.Do(func() { close(a.begun) })
	a.ResponseRecorder.WriteHeader(status)
}

func (a *announcedAnswer) Write(data []byte) (int, error) {
	a.once.Do(func() { close(a.begun) })
	return a.ResponseRecorder.Write(data)
}

// Not being able to store a view keeps nobody from reading.
func TestAPageIsAnsweredThoughItsViewsAreNotStored(t *testing.T) {
	b := newLiveChannel(t)
	sendMessage(t, b.handler, b.asha, b.roomID, "read this")
	if _, err := poolForTest.Exec(t.Context(), "ALTER TABLE message_views RENAME TO message_views_away"); err != nil {
		t.Fatal(err)
	}
	defer func() {
		if _, err := poolForTest.Exec(context.Background(), "ALTER TABLE message_views_away RENAME TO message_views"); err != nil {
			t.Error(err)
		}
	}()
	if page := b.read(t, b.juma, "/api/rooms/"+b.roomID+"/timeline"); !strings.Contains(page, "read this") {
		t.Errorf("the page is %s, want the message", truncate(page))
	}
}

/*
A file on a message that disappears is not given its id until whoever asks has
seen the message, where they are in its conversation. Elsewhere nothing changes.
*/
func TestAStoredFileOnADisappearingMessageIsRemovedOnceSeen(t *testing.T) {
	b := newLiveChannel(t)
	send := func(roomID, name string, size int) (fileID, eventID string) {
		fileID = uploadedIDOf(t, b.handler, b.asha, roomID, name, fileOf(t, size))
		return fileID, sendFiles(t, b.handler, b.asha, roomID, "", fileID).ID
	}
	fileID, said := send(b.roomID, "brief.png", 900)
	b.afterSeeing(t, b.asha, said)
	// One as large, so that the page ends between two alike.
	otherID, other := send(b.roomID, "other.png", 900)
	b.afterSeeing(t, b.asha, other)

	query := "/api/admin/storage/files?conversation=" + b.roomID
	for _, page := range []string{query, query + "&limit=1", query + "&sort=newest&limit=1"} {
		answer := b.read(t, b.admin, page)
		if strings.Contains(answer, fileID) || strings.Contains(answer, otherID) || strings.Contains(answer, `"mayDelete":true`) {
			t.Errorf("%s gives a file on a message not seen yet: %s", page, answer)
		}
		var next struct{ Next string }
		if err := json.Unmarshal([]byte(answer), &next); err != nil {
			t.Fatal(err)
		}
		place, _ := base64.RawURLEncoding.DecodeString(next.Next)
		if strings.Contains(string(place), fileID) || strings.Contains(string(place), otherID) {
			t.Errorf("%s has such a file's id in the place it ends at: %s", page, place)
		}
	}
	files := readStoredFiles(t, b.handler, b.admin, "conversation="+b.roomID)
	if len(files) != 2 || !files[0].Hidden || files[0].Size == 0 {
		t.Fatalf("the files are %+v, want both, hidden", files)
	}

	b.readTo(t, b.admin, "", said)
	withID := 0
	for _, file := range readStoredFiles(t, b.handler, b.admin, "conversation="+b.roomID) {
		if file.ID == "" {
			continue
		}
		withID++
		if file.ID != fileID || !file.Hidden || !file.MayDelete || file.Filename != "" {
			t.Errorf("once seen a file is %+v, want the first, still hidden and removable", file)
		}
	}
	if withID != 1 {
		t.Errorf("%d files have an id, want the one the admin has seen", withID)
	}
	if got := removeStored(t, b.handler, b.admin, "room is short", fileID); len(got.Refused) != 0 {
		t.Errorf("removing it was refused: %+v", got)
	}

	// Where the admin is not a member, they can neither see nor download it.
	privateID := makeRoom(t, b.handler, b.asha, "plans", "private")
	outside, brief := send(privateID, "outside.png", 900)
	setLifetime(t, b.handler, b.asha, privateID, brief, "after_seeing", 60)
	if files := readStoredFiles(t, b.handler, b.admin, "conversation="+privateID); len(files) != 1 ||
		files[0].ID != outside || !files[0].MayDelete {
		t.Errorf("in a conversation the admin is not in the files are %+v, want one that can be removed", files)
	}

	// Whoever sent it has nothing to wait for.
	mineID := uploadedIDOf(t, b.handler, b.admin, b.roomID, "mine.png", fileOf(t, 700))
	b.afterSeeing(t, b.admin, sendFiles(t, b.handler, b.admin, b.roomID, "", mineID).ID)
	if files := readStoredFiles(t, b.handler, b.admin, "person="+accountID(t, b.handler, b.admin)); len(files) != 1 || files[0].ID != mineID {
		t.Errorf("the admin's own file is %+v, want its id", files)
	}
}
