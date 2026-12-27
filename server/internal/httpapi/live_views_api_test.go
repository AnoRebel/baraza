package httpapi_test

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/AnoRebel/baraza/server/internal/moderation"
)

// readTo moves somebody's read mark to a message: the channel's mark, or that of
// the thread named. With it go the messages they say were on their screen.
func (b blockingChannel) readTo(t *testing.T, token, threadID, eventID string, shown ...string) {
	t.Helper()

	var sequence int64
	if err := poolForTest.QueryRow(t.Context(), "SELECT sequence FROM events WHERE id = $1", eventID).Scan(&sequence); err != nil {
		t.Fatal(err)
	}
	path := "/api/rooms/" + b.roomID
	if threadID != "" {
		path += "/threads/" + threadID
	}
	mustCall(t, b.handler, http.MethodPost, path+"/read", map[string]any{"sequence": sequence, "shown": shown}, token, http.StatusNoContent)
}

// shown reports messages that were on somebody's screen, as the application does:
// without moving any mark.
func (b blockingChannel) shown(t *testing.T, token, roomID string, eventIDs ...string) {
	t.Helper()
	mustCall(t, b.handler, http.MethodPost, "/api/rooms/"+roomID+"/read", map[string]any{"shown": eventIDs}, token, http.StatusNoContent)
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

/*
Opening a conversation gives its latest hundred messages and moves the mark to
the last. An older unread one waits until it has been on that reader's screen,
which being given the page it is on is not.
*/
func TestAnUnreadMessageFurtherBackIsNotSeen(t *testing.T) {
	b := newLiveChannel(t)
	old := sendMessage(t, b.handler, b.asha, b.roomID, "far back")
	b.afterSeeing(t, b.asha, old)
	b.shown(t, b.admin, b.roomID, old)
	var last string
	for range 101 {
		last = sendMessage(t, b.handler, b.asha, b.roomID, "said since")
	}

	page := b.read(t, b.juma, "/api/rooms/"+b.roomID+"/messages")
	if strings.Contains(page, "far back") {
		t.Fatal("the message is on the page, so this would not notice")
	}
	b.readTo(t, b.juma, "", last)
	// Nor does giving it the lifetime again go by the mark.
	b.afterSeeing(t, b.asha, old)
	if views := viewsOf(t, old); !views["juma"].IsZero() {
		t.Errorf("a message juma was never shown counts as seen: %v", views)
	}
	if at := goesAt(t, old); at != nil {
		t.Fatalf("the message goes at %s, unseen by juma", at)
	}
	if expireNow(t, b.roomID, old) {
		t.Fatal("the message went unseen by juma")
	}

	var first int64
	if err := poolForTest.QueryRow(t.Context(),
		"SELECT min(sequence) FROM events WHERE room_id = $1 AND content->>'body' = 'said since'", b.roomID).Scan(&first); err != nil {
		t.Fatal(err)
	}
	if page := b.read(t, b.juma, fmt.Sprintf("/api/rooms/%s/messages?before=%d", b.roomID, first+1)); !strings.Contains(page, "far back") {
		t.Fatalf("the page above is %s, want the message", truncate(page))
	}
	if at := goesAt(t, old); at != nil {
		t.Fatalf("the message goes at %s, given to juma and not seen", at)
	}
	from := time.Now()
	b.shown(t, b.juma, b.roomID, old)
	goesAfter(t, old, from, time.Now())
}

// Somebody with the conversation open is sent the message, reports it with
// their mark, and never asks for the conversation again.
func TestAMessageReadAsItArrivesGoesOnTime(t *testing.T) {
	b := newLiveChannel(t)
	server := httptest.NewServer(b.handler)
	defer server.Close()
	juma := listen(t, server.URL, b.juma, b.roomID, -1)
	admin := listen(t, server.URL, b.admin, b.roomID, -1)

	said := sendMessage(t, b.handler, b.asha, b.roomID, "read this")
	for _, live := range []liveChannel{juma, admin} {
		for live.next(t)["type"] != "event" {
		}
	}

	b.readTo(t, b.juma, "", said, said)
	b.afterSeeing(t, b.asha, said)
	if at := goesAt(t, said); at != nil {
		t.Fatalf("the message goes at %s, before the administrator has read it", at)
	}
	from := time.Now()
	b.readTo(t, b.admin, "", said, said)
	goesAfter(t, said, from, time.Now())
	if len(viewsOf(t, said)) != 2 {
		t.Errorf("the views are %v, want one from each of the two who read it", viewsOf(t, said))
	}
	if !expireNow(t, b.roomID, said) {
		t.Error("the message did not go once its time was up")
	}
}

func TestAReplyReadAsItArrivesGoesOnTime(t *testing.T) {
	b := newLiveChannel(t)
	root := sendMessage(t, b.handler, b.asha, b.roomID, "a question")
	reply, _ := replyIn(t, b.handler, b.asha, b.roomID, root, map[string]any{"body": "read this"})["id"].(string)

	// The thread may be named by a reply as well.
	b.readTo(t, b.juma, root, reply, reply)
	b.readTo(t, b.admin, reply, reply, reply)
	from := time.Now()
	b.afterSeeing(t, b.asha, reply)
	goesAfter(t, reply, from, time.Now())
}

// The time starts when the lifetime is set, if everybody has read the message
// long before, and is not started again by setting a shorter one.
func TestALifetimeSetLongAfterReadingGivesTheWholeTime(t *testing.T) {
	b := newLiveChannel(t)
	said := sendMessage(t, b.handler, b.asha, b.roomID, "read this")
	for _, token := range []string{b.juma, b.admin} {
		b.readTo(t, token, "", said, said)
	}
	if _, err := poolForTest.Exec(t.Context(), "UPDATE message_views SET seen_at = now() - interval '1 day'"); err != nil {
		t.Fatal(err)
	}
	from := time.Now()
	b.afterSeeing(t, b.asha, said)
	goesAfter(t, said, from, time.Now())

	if _, err := poolForTest.Exec(t.Context(),
		`UPDATE message_lifetimes SET created_at = created_at - interval '40 seconds',
			expires_at = expires_at - interval '40 seconds'`); err != nil {
		t.Fatal(err)
	}
	if got := setLifetime(t, b.handler, b.asha, b.roomID, said, "after_seeing", 50); got.Code != http.StatusOK {
		t.Fatalf("setting a shorter one answered %d: %s", got.Code, got.Body)
	}
	at := goesAt(t, said)
	if at == nil {
		t.Fatal("the message waits for somebody, though everybody has read it")
	}
	if left := at.Sub(from); left > 15*time.Second {
		t.Errorf("a shorter lifetime leaves it %s, want the ten seconds left of the first", left)
	}
}

// Whoever has not seen it is waited for, except where a block hides it.
func TestOnlyWhoeverMaySeeAMessageIsWaitedFor(t *testing.T) {
	b := newLiveChannel(t)
	said := sendMessage(t, b.handler, b.asha, b.roomID, "read this")
	b.afterSeeing(t, b.asha, said)
	b.readTo(t, b.admin, "", said, said)
	b.readTo(t, b.juma, "", said)
	if at := goesAt(t, said); at != nil {
		t.Fatalf("the message goes at %s, unseen by juma", at)
	}
	block(t, b.handler, b.juma, b.asha)
	if at := goesAt(t, said); at == nil {
		t.Error("the message waits for somebody it is hidden from")
	}
}

// The first look is what counts, however it was recorded.
func TestAnEarlierViewIsKept(t *testing.T) {
	b := newLiveChannel(t)
	said := sendMessage(t, b.handler, b.asha, b.roomID, "read this")
	b.readTo(t, b.juma, "", said, said)
	first := time.Now().Add(-time.Hour).Truncate(time.Second)
	if _, err := poolForTest.Exec(t.Context(), "UPDATE message_views SET seen_at = $1", first); err != nil {
		t.Fatal(err)
	}

	b.readTo(t, b.juma, "", said, said)
	b.read(t, b.juma, "/api/rooms/"+b.roomID+"/timeline")
	if views := viewsOf(t, said); len(views) != 1 || !views["juma"].Equal(first) {
		t.Errorf("the views are %v, want juma's of %s and no other", views, first)
	}
}

// A mark records views of what it names, there and nowhere else.
func TestAMarkRecordsOnlyWhatItNamesThere(t *testing.T) {
	b := newLiveChannel(t)
	root := sendMessage(t, b.handler, b.asha, b.roomID, "a question")
	reply, _ := replyIn(t, b.handler, b.asha, b.roomID, root, map[string]any{"body": "an answer"})["id"].(string)
	otherRoot := sendMessage(t, b.handler, b.asha, b.roomID, "another question")
	otherReply, _ := replyIn(t, b.handler, b.asha, b.roomID, otherRoot, map[string]any{"body": "another answer"})["id"].(string)
	elsewhere := sendMessage(t, b.handler, b.asha, makeRoom(t, b.handler, b.asha, "plans", "private"), "not for juma")
	nobodyHasSeen := func(ids ...string) {
		t.Helper()
		for _, id := range ids {
			if views := viewsOf(t, id); len(views) != 0 {
				t.Errorf("a message has views it should not: %v", views)
			}
		}
	}

	b.readTo(t, b.juma, "", otherReply)
	b.readTo(t, b.juma, root, otherReply)
	nobodyHasSeen(root, reply, otherRoot, otherReply)

	b.readTo(t, b.juma, root, reply, reply, otherReply, otherRoot, elsewhere, "$nothing")
	nobodyHasSeen(otherRoot, otherReply, elsewhere)
	if len(viewsOf(t, reply)) != 1 {
		t.Error("the reply was not seen beside ids that are not in its thread")
	}
	b.readTo(t, b.juma, "", root, root, elsewhere)
	nobodyHasSeen(elsewhere)
	if len(viewsOf(t, root)) != 1 {
		t.Error("the message was not seen beside one from another conversation")
	}

	// Somebody who is not in the conversation has not read it there.
	for _, path := range []string{"/read", "/threads/" + otherRoot + "/read"} {
		mustCall(t, b.handler, http.MethodPost, "/api/rooms/"+b.roomID+path,
			map[string]any{"sequence": 1, "shown": []string{otherRoot, otherReply}}, b.neema, http.StatusForbidden)
		mustCall(t, b.handler, http.MethodPost, "/api/rooms/"+b.roomID+path,
			map[string]any{"sequence": 1, "shown": make([]string, 501)}, b.juma, http.StatusBadRequest)
	}
	nobodyHasSeen(otherRoot, otherReply)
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

// Being given messages is not having seen them, whichever way they are asked for.
func TestReadingAPageRecordsNoView(t *testing.T) {
	b := newLiveChannel(t)
	root := sendMessage(t, b.handler, b.asha, b.roomID, "a question")
	reply, _ := replyIn(t, b.handler, b.asha, b.roomID, root, map[string]any{"body": "an answer"})["id"].(string)
	last := sendMessage(t, b.handler, b.asha, b.roomID, "said since")
	var sequence int64
	if err := poolForTest.QueryRow(t.Context(), "SELECT sequence FROM events WHERE id = $1", last).Scan(&sequence); err != nil {
		t.Fatal(err)
	}

	room := "/api/rooms/" + b.roomID
	for path, want := range map[string]string{
		room + "/timeline": "a question",
		room + "/messages": "said since",
		fmt.Sprintf("%s/messages?before=%d", room, sequence): "a question",
		room + "/messages?around=" + root:                    "a question",
		room + "/threads/" + root:                            "an answer",
		room + "/threads/" + reply:                           "a question",
	} {
		if page := b.read(t, b.juma, path); !strings.Contains(page, want) {
			t.Fatalf("%s is %s, want %q", path, truncate(page), want)
		}
		for _, id := range []string{root, reply, last} {
			if views := viewsOf(t, id); len(views) != 0 {
				t.Errorf("%s records views: %v", path, views)
			}
		}
	}
}

// Saying what was on the screen leaves what has been read as it was, in the
// channel and in a thread.
func TestAReportLeavesTheUnreadCountsAlone(t *testing.T) {
	b := newLiveChannel(t)
	root := sendMessage(t, b.handler, b.juma, b.roomID, "a question")
	reply, _ := replyIn(t, b.handler, b.asha, b.roomID, root, map[string]any{"body": "an answer"})["id"].(string)
	replyIn(t, b.handler, b.asha, b.roomID, root, map[string]any{"body": "another"})
	old := sendMessage(t, b.handler, b.asha, b.roomID, "further back")
	sendMessage(t, b.handler, b.asha, b.roomID, "not reached yet")
	b.readTo(t, b.juma, "", root)

	unread := func() string {
		t.Helper()
		return b.read(t, b.juma, "/api/me/unread") + b.read(t, b.juma, "/api/rooms/"+b.roomID+"/threads")
	}
	before := unread()
	if !strings.Contains(before, `"`+b.roomID+`":2`) || !strings.Contains(before, `"unread":2`) {
		t.Fatalf("the counts are %s, want two in the channel and two in the thread", before)
	}
	b.shown(t, b.juma, b.roomID, old, reply)
	for _, id := range []string{old, reply} {
		if views := viewsOf(t, id); views["juma"].IsZero() {
			t.Errorf("the report was not recorded: %v", views)
		}
	}
	if after := unread(); after != before {
		t.Errorf("a report changed the counts from %s to %s", before, after)
	}
}

// A report that cannot be stored is refused, so that it is made again.
func TestAReportThatIsNotStoredIsRefused(t *testing.T) {
	b := newLiveChannel(t)
	said := sendMessage(t, b.handler, b.asha, b.roomID, "read this")
	if _, err := poolForTest.Exec(t.Context(), "ALTER TABLE message_views RENAME TO message_views_away"); err != nil {
		t.Fatal(err)
	}
	defer func() {
		if _, err := poolForTest.Exec(context.Background(), "ALTER TABLE message_views_away RENAME TO message_views"); err != nil {
			t.Error(err)
		}
	}()
	mustCall(t, b.handler, http.MethodPost, "/api/rooms/"+b.roomID+"/read",
		map[string]any{"shown": []string{said}}, b.juma, http.StatusInternalServerError)
	if page := b.read(t, b.juma, "/api/rooms/"+b.roomID+"/timeline"); !strings.Contains(page, "read this") {
		t.Errorf("the page is %s, want the message", truncate(page))
	}
}

// While views cannot be written, a report is given up soon and a page is not
// held up at all.
func TestNobodyWaitsLongForViews(t *testing.T) {
	b := newLiveChannel(t)
	said := sendMessage(t, b.handler, b.asha, b.roomID, "read this")
	holding, err := poolForTest.Begin(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = holding.Rollback(context.Background()) }()
	if _, err := holding.Exec(t.Context(), "LOCK TABLE message_views IN EXCLUSIVE MODE"); err != nil {
		t.Fatal(err)
	}

	begun := time.Now()
	if page := b.read(t, b.juma, "/api/rooms/"+b.roomID+"/timeline"); !strings.Contains(page, "read this") {
		t.Errorf("the page is %s, want the message", truncate(page))
	}
	if took := time.Since(begun); took > time.Second {
		t.Errorf("the page took %s, held up by views", took)
	}
	begun = time.Now()
	mustCall(t, b.handler, http.MethodPost, "/api/rooms/"+b.roomID+"/read",
		map[string]any{"shown": []string{said}}, b.juma, http.StatusInternalServerError)
	if took := time.Since(begun); took > 8*time.Second {
		t.Errorf("the report took %s to be given up", took)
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
	setLifetime(t, b.handler, b.asha, b.roomID, other, "once_seen", 0)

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
	if files := readStoredFiles(t, b.handler, b.admin, "conversation="+b.roomID); files[0].ID != "" || files[1].ID != "" {
		t.Errorf("a mark alone gives a file on a message not seen: %+v", files)
	}
	b.readTo(t, b.admin, "", said, said)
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

// becomes replaces a message's lifetime, and is when it then goes.
func (b blockingChannel) becomes(t *testing.T, eventID, kind string, seconds int) *time.Time {
	t.Helper()
	if got := setLifetime(t, b.handler, b.asha, b.roomID, eventID, kind, seconds); got.Code != http.StatusOK {
		t.Fatalf("setting %s of %d s answered %d: %s", kind, seconds, got.Code, got.Body)
	}
	return goesAt(t, eventID)
}

// Once it is decided when a message goes, somebody joining does not hold it, nor
// does a shorter lifetime ask everybody again.
func TestADecidedTimeOnlyComesForward(t *testing.T) {
	b := newLiveChannel(t)
	said := sendMessage(t, b.handler, b.asha, b.roomID, "read this")
	b.afterSeeing(t, b.asha, said)
	for _, token := range []string{b.juma, b.admin} {
		b.readTo(t, token, "", said, said)
	}
	decided := goesAt(t, said)
	if decided == nil {
		t.Fatal("everybody has seen it and it has no time")
	}
	joinRoom(t, b.handler, registerAndSignIn(t, b.handler, "zuri"), b.roomID)

	if at := b.becomes(t, said, "after_seeing", 60); at == nil || !at.Equal(*decided) {
		t.Errorf("the same again makes it go at %v, want %s", at, decided)
	}
	shorter := decided.Add(-30 * time.Second)
	if at := b.becomes(t, said, "after_seeing", 30); at == nil || !at.Equal(shorter) {
		t.Errorf("thirty seconds less makes it go at %v, want %s", at, shorter)
	}
	if at := b.becomes(t, said, "once_seen", 0); at == nil || !at.Equal(shorter) {
		t.Errorf("once everybody has read it makes it go at %v, want %s at the latest", at, shorter)
	}
	if !expireNow(t, b.roomID, said) {
		t.Error("the message did not go once its time was up")
	}
}

// A message that was to go at a set time still does, and sooner once everybody
// has read it.
func TestOnceSeenKeepsTheTimeItHad(t *testing.T) {
	b := newLiveChannel(t)
	unread := sendMessage(t, b.handler, b.asha, b.roomID, "nobody opens this")
	fixed := b.becomes(t, unread, "after_sending", 600)
	if at := b.becomes(t, unread, "once_seen", 0); at == nil || !at.Equal(*fixed) {
		t.Errorf("it goes at %v, want %s at the latest", at, fixed)
	}
	if !expireNow(t, b.roomID, unread) {
		t.Error("the message did not go once its time was up")
	}

	read := sendMessage(t, b.handler, b.asha, b.roomID, "everybody opens this")
	b.becomes(t, read, "after_sending", 600)
	b.becomes(t, read, "once_seen", 0)
	b.readTo(t, b.juma, "", read)
	if at := goesAt(t, read); at == nil || !at.After(time.Now().Add(time.Minute)) {
		t.Errorf("it goes at %v, before the administrator has read it", at)
	}
	b.readTo(t, b.admin, "", read)
	at := goesAt(t, read)
	if at == nil || at.After(time.Now().Add(time.Second)) {
		t.Errorf("it goes at %v, want at once: everybody has read it", at)
	}
	if again := b.becomes(t, read, "once_seen", 0); again == nil || !again.Equal(*at) {
		t.Errorf("setting it again makes it go at %v, want %s", again, at)
	}
}

// The time may be decided while a lifetime is being replaced, after it was read
// and before it is written.
func TestATimeDecidedMeanwhileIsKept(t *testing.T) {
	b := newLiveChannel(t)
	for _, to := range []struct {
		kind    string
		seconds int
		sooner  time.Duration
	}{{"after_seeing", 30, 30 * time.Second}, {"once_seen", 0, 0}} {
		said := sendMessage(t, b.handler, b.asha, b.roomID, "read this")
		b.afterSeeing(t, b.asha, said)

		deciding, err := poolForTest.Begin(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = deciding.Rollback(context.Background()) }()
		var decided time.Time
		if err := deciding.QueryRow(t.Context(), `
			UPDATE message_lifetimes SET expires_at = now() + interval '1 minute'
			WHERE event_id = $1 RETURNING expires_at`, said).Scan(&decided); err != nil {
			t.Fatal(err)
		}
		set := make(chan int, 1)
		go func() { set <- setLifetime(t, b.handler, b.asha, b.roomID, said, to.kind, to.seconds).Code }()
		select {
		case code := <-set:
			t.Fatalf("the lifetime was replaced without waiting: %d", code)
		case <-time.After(300 * time.Millisecond):
		}
		if err := deciding.Commit(t.Context()); err != nil {
			t.Fatal(err)
		}
		if code := <-set; code != http.StatusOK {
			t.Fatalf("replacing it answered %d", code)
		}
		if at := goesAt(t, said); at == nil || !at.Equal(decided.Add(-to.sooner)) {
			t.Errorf("as %s it goes at %v, want %s", to.kind, at, decided.Add(-to.sooner))
		}
	}
}

// A file on a message that goes once everybody has read it, read as it arrives.
func TestAStoredFileReadOnceIsRemovedOnceSeen(t *testing.T) {
	b := newLiveChannel(t)
	fileID := uploadedIDOf(t, b.handler, b.asha, b.roomID, "brief.png", fileOf(t, 900))
	said := sendFiles(t, b.handler, b.asha, b.roomID, "", fileID).ID
	setLifetime(t, b.handler, b.asha, b.roomID, said, "once_seen", 0)
	for i, want := range []string{"", fileID} {
		if i > 0 {
			b.readTo(t, b.admin, "", said, said)
		}
		files := readStoredFiles(t, b.handler, b.admin, "conversation="+b.roomID)
		if len(files) != 1 || !files[0].Hidden || files[0].ID != want || files[0].MayDelete != (want != "") {
			t.Errorf("reported %d times the files are %+v, want one with the id %q", i, files, want)
		}
	}
}
