package httpapi_test

import (
	"context"
	"encoding/json"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/AnoRebel/baraza/server/internal/events"
)

type listedFile struct {
	ID         string    `json:"id"`
	Filename   string    `json:"filename"`
	Kind       string    `json:"kind"`
	Held       bool      `json:"held"`
	Origin     string    `json:"origin"`
	EventID    string    `json:"eventId"`
	ThreadRoot string    `json:"threadRoot"`
	Sender     string    `json:"sender"`
	SenderName string    `json:"senderName"`
	CreatedAt  time.Time `json:"createdAt"`
	MayDelete  bool      `json:"mayDelete"`
	Copies     int64     `json:"copies"`
}

type filePage struct {
	Files []listedFile `json:"files"`
	Next  string       `json:"next"`
}

func (p filePage) names() []string {
	names := make([]string, len(p.Files))
	for i, file := range p.Files {
		names[i] = file.Filename
	}
	return names
}

func readFiles(t *testing.T, handler http.Handler, token, roomID, query string) filePage {
	t.Helper()

	var page filePage
	decodeInto(t, mustCall(t, handler, http.MethodGet,
		"/api/rooms/"+roomID+"/files?"+query, nil, token, http.StatusOK), &page)
	return page
}

// sendFile uploads a file and sends it, returning the message that carries it.
func sendFile(t *testing.T, handler http.Handler, token, roomID, name string, data []byte) string {
	t.Helper()

	id := uploadedIDOf(t, handler, token, roomID, name, data)
	sent := decode(t, mustCall(t, handler, http.MethodPost, "/api/rooms/"+roomID+"/messages",
		map[string]any{"attachmentIds": []string{id}}, token, http.StatusCreated))
	eventID, _ := sent["id"].(string)
	return eventID
}

// Every file is given one moment, so only the identifier separates them: a page
// that resumed from the moment alone would repeat files or skip them.
func TestAConversationsFilesNewestFirst(t *testing.T) {
	handler := newTestAPI(t)
	token := completeSetup(t, handler)
	roomID := makeRoom(t, handler, token, "general", "public")
	otherID := makeRoom(t, handler, token, "elsewhere", "public")
	pool := scheduledDatabase(t)

	for _, name := range []string{"a.png", "b.png", "c.png", "d.png", "e.png", "f.png", "g.png"} {
		sendFile(t, handler, token, roomID, name, fileOf(t, 600))
	}
	sendFile(t, handler, token, otherID, "elsewhere.png", testPNG)
	if _, err := pool.Exec(context.Background(),
		"UPDATE attachments SET created_at = '2026-12-01 10:00:00.123456+00'"); err != nil {
		t.Fatal(err)
	}

	seen := map[string]bool{}
	var sizes []int
	query := "limit=3"
	for {
		page := readFiles(t, handler, token, roomID, query)
		sizes = append(sizes, len(page.Files))
		for _, file := range page.Files {
			if seen[file.Filename] {
				t.Errorf("%s is listed twice", file.Filename)
			}
			seen[file.Filename] = true
		}
		if page.Next == "" || len(sizes) > 5 {
			break
		}
		query = "limit=3&after=" + url.QueryEscape(page.Next)
	}
	if !slices.Equal(sizes, []int{3, 3, 1}) || len(seen) != 7 || seen["elsewhere.png"] {
		t.Errorf("pages of %v holding %v, want 3, 3 and 1 holding the channel's seven", sizes, seen)
	}

	// With moments of their own, the newest is first.
	if _, err := pool.Exec(context.Background(),
		"UPDATE attachments SET created_at = created_at + (ascii(filename) || ' minutes')::interval"); err != nil {
		t.Fatal(err)
	}
	page := readFiles(t, handler, token, roomID, "")
	if got := strings.Join(page.names(), " "); got != "g.png f.png e.png d.png c.png b.png a.png" {
		t.Errorf("the files are in the order %s, want newest first", got)
	}
	if page.Next != "" {
		t.Error("the only page says there is another")
	}
}

func TestFilesByType(t *testing.T) {
	handler := newTestAPI(t)
	token := completeSetup(t, handler)
	roomID := makeRoom(t, handler, token, "general", "public")

	video := append([]byte{0, 0, 0, 0x18}, []byte("ftypmp42\x00\x00\x00\x00mp42isom")...)
	for name, data := range map[string][]byte{
		"photo.png": testPNG, "clip.mp4": video, "voice.wav": testWAV(),
		"notes.md": []byte("# Notes\n\nText.\n"), "drawing.svg": testSVG,
	} {
		sendFile(t, handler, token, roomID, name, data)
	}

	for group, want := range map[string]string{
		"photos": "photo.png", "videos": "clip.mp4", "audio": "voice.wav",
		"documents": "notes.md", "other": "drawing.svg",
	} {
		if got := readFiles(t, handler, token, roomID, "type="+group).names(); !slices.Equal(got, []string{want}) {
			t.Errorf("%s lists %v, want %s alone", group, got, want)
		}
	}
	if got := readFiles(t, handler, token, roomID, "").names(); len(got) != 5 {
		t.Errorf("without a type the list is %v, want all five", got)
	}
}

func TestWhatTheConversationHidesTheListHides(t *testing.T) {
	b := newBlockingChannel(t)
	send := func(token, name string) string {
		return sendFile(t, b.handler, token, b.roomID, name, fileOf(t, 600))
	}
	timed := func(name, kind string, seconds int) string {
		t.Helper()
		eventID := send(b.neema, name)
		if got := setLifetime(t, b.handler, b.neema, b.roomID, eventID, kind, seconds); got.Code != http.StatusOK {
			t.Fatalf("setting a lifetime returned %d: %s", got.Code, got.Body)
		}
		return eventID
	}

	send(b.neema, "ordinary.png")
	send(b.juma, "blocked.png")
	uploadedIDOf(t, b.handler, b.asha, b.roomID, "unsent.png", testPNG)
	timed("once-seen.png", "once_seen", 0)
	timed("after-seeing.png", "after_seeing", 60)
	timed("after-sending.png", "after_sending", 3600)
	expired := timed("expired.png", "after_sending", 3600)
	deleted := send(b.neema, "deleted.png")
	// In a thread Juma started, which nobody who has blocked him can open,
	// whoever posted the file. And in one he only answered.
	theirs := sendMessage(t, b.handler, b.juma, b.roomID, "photos here, please")
	reply := func(token, rootID, name string) {
		t.Helper()
		replyIn(t, b.handler, token, b.roomID, rootID, map[string]any{
			"attachmentIds": []string{uploadedID(t, b.handler, token, b.roomID, name)},
		})
	}
	reply(b.neema, theirs, "their-thread.png")
	reply(b.asha, theirs, "their-thread-mine.png")
	reply(b.neema, sendMessage(t, b.handler, b.neema, b.roomID, "or here"), "thread.png")
	block(t, b.handler, b.asha, b.juma)

	// Both as they stand between the message going and its files following: a
	// lifetime run out that no sweep has reached, and a deletion whose file is
	// still here.
	pool := scheduledDatabase(t)
	for _, change := range []struct{ statement, eventID string }{
		{"UPDATE message_lifetimes SET expires_at = now() - interval '1 second' WHERE event_id = $1", expired},
		{"UPDATE events SET content = '{}', redacted_at = now() WHERE id = $1", deleted},
	} {
		if _, err := pool.Exec(context.Background(), change.statement, change.eventID); err != nil {
			t.Fatal(err)
		}
	}

	names := func(token string) string {
		got := readFiles(t, b.handler, token, b.roomID, "").names()
		slices.Sort(got)
		return strings.Join(got, " ")
	}
	if got := names(b.asha); got != "after-sending.png ordinary.png thread.png" {
		t.Errorf("the reader's list is %q, want only what they can open", got)
	}
	everything := "after-sending.png blocked.png ordinary.png their-thread-mine.png their-thread.png thread.png"
	if got := names(b.juma); got != everything {
		t.Errorf("the list of somebody who blocked nobody is %q, want %q", got, everything)
	}

	// Somebody who moderates the channel sees blocked people's messages, and so
	// their files.
	block(t, b.handler, b.neema, b.juma)
	if got := names(b.neema); got != everything {
		t.Errorf("a moderator's list is %q, want %q", got, everything)
	}
}

/*
One file is answered as the list has it, and is not found where the list leaves
it out: every way there is of leaving one out, asked of both.
*/
func TestOneFileIsAnsweredAsTheListWould(t *testing.T) {
	b := newBlockingChannel(t)
	pool := scheduledDatabase(t)
	otherID := makeRoom(t, b.handler, b.admin, "elsewhere", "public")

	files := map[string]string{}
	send := func(token, roomID, name string) string {
		t.Helper()
		files[name] = uploadedIDOf(t, b.handler, token, roomID, name, fileOf(t, 600))
		sent := decode(t, mustCall(t, b.handler, http.MethodPost, "/api/rooms/"+roomID+"/messages",
			map[string]any{"attachmentIds": []string{files[name]}}, token, http.StatusCreated))
		return sent["id"].(string)
	}
	timed := func(name, kind string, seconds int) string {
		t.Helper()
		eventID := send(b.neema, b.roomID, name)
		if got := setLifetime(t, b.handler, b.neema, b.roomID, eventID, kind, seconds); got.Code != http.StatusOK {
			t.Fatalf("setting a lifetime returned %d: %s", got.Code, got.Body)
		}
		return eventID
	}

	send(b.neema, b.roomID, "ordinary.png")
	timed("after-sending.png", "after_sending", 3600)
	timed("once-seen.png", "once_seen", 0)
	timed("after-seeing.png", "after_seeing", 60)
	expired := timed("expired.png", "after_sending", 3600)
	deleted := send(b.neema, b.roomID, "deleted.png")
	send(b.juma, b.roomID, "blocked.png")
	send(b.admin, otherID, "elsewhere.png")
	files["unsent.png"] = uploadedIDOf(t, b.handler, b.asha, b.roomID, "unsent.png", testPNG)
	files["blocked-thread.png"] = uploadedIDOf(t, b.handler, b.neema, b.roomID, "blocked-thread.png", testPNG)
	replyIn(t, b.handler, b.neema, b.roomID, sendMessage(t, b.handler, b.juma, b.roomID, "photos here"),
		map[string]any{"attachmentIds": []string{files["blocked-thread.png"]}})
	block(t, b.handler, b.asha, b.juma)
	for _, change := range []struct{ statement, eventID string }{
		{"UPDATE message_lifetimes SET expires_at = now() - interval '1 second' WHERE event_id = $1", expired},
		{"UPDATE events SET content = '{}', redacted_at = now() WHERE id = $1", deleted},
	} {
		if _, err := pool.Exec(context.Background(), change.statement, change.eventID); err != nil {
			t.Fatal(err)
		}
	}

	listed := map[string]listedFile{}
	for _, file := range readFiles(t, b.handler, b.asha, b.roomID, "").Files {
		listed[file.Filename] = file
	}
	if len(listed) != 2 {
		t.Fatalf("the list holds %d files, want the ordinary one and the one with time left", len(listed))
	}
	for name, id := range files {
		got := call(t, b.handler, http.MethodGet, "/api/rooms/"+b.roomID+"/files/"+id, nil, b.asha)
		want, shown := listed[name]
		if !shown {
			if got.Code != http.StatusNotFound {
				t.Errorf("%s is left out of the list, and asking for it gives %d", name, got.Code)
			}
			continue
		}
		if got.Code != http.StatusOK {
			t.Errorf("%s is in the list, and asking for it gives %d", name, got.Code)
			continue
		}
		var file listedFile
		decodeInto(t, got, &file)
		if file != want {
			t.Errorf("%s is %+v by itself and %+v in the list", name, file, want)
		}
	}

	for _, id := range []string{"nonsense", "00000000-0000-4000-8000-000000000000"} {
		mustCall(t, b.handler, http.MethodGet, "/api/rooms/"+b.roomID+"/files/"+id, nil, b.asha, http.StatusNotFound)
	}
	// A stranger is refused as the list refuses them.
	stranger := registerAndSignIn(t, b.handler, "stranger")
	want := call(t, b.handler, http.MethodGet, "/api/rooms/"+b.roomID+"/files", nil, stranger).Code
	if got := call(t, b.handler, http.MethodGet, "/api/rooms/"+b.roomID+"/files/"+files["ordinary.png"], nil, stranger).Code; got != want || got == http.StatusOK {
		t.Errorf("a stranger is given %d for one file and %d for the list", got, want)
	}
}

// Asking whether a file is there is not reading what was said around it: a
// reply that goes once it is seen has not been seen.
func TestAskingForAFileReadsNothing(t *testing.T) {
	b := newBlockingChannel(t)
	pool := scheduledDatabase(t)
	fileID := uploadedID(t, b.handler, b.neema, b.roomID, "photo.png")
	rootID, _ := decode(t, mustCall(t, b.handler, http.MethodPost, "/api/rooms/"+b.roomID+"/messages",
		map[string]any{"attachmentIds": []string{fileID}}, b.neema, http.StatusCreated))["id"].(string)
	replyID, _ := replyIn(t, b.handler, b.neema, b.roomID, rootID, map[string]any{"body": "not for long"})["id"].(string)
	if got := setLifetime(t, b.handler, b.neema, b.roomID, replyID, "after_seeing", 60); got.Code != http.StatusOK {
		t.Fatalf("setting a lifetime returned %d: %s", got.Code, got.Body)
	}

	// What the server holds of what anybody has read.
	marks := func() string {
		t.Helper()
		var held string
		if err := pool.QueryRow(context.Background(), `
			SELECT concat_ws(' / ',
				(SELECT string_agg(event_id || ' ' || viewer_id, ',' ORDER BY event_id, viewer_id) FROM message_views),
				(SELECT string_agg(user_id || ' ' || coalesce(read_sequence, 0), ',' ORDER BY user_id, room_id) FROM room_members),
				(SELECT string_agg(root_event_id || ' ' || user_id || ' ' || read_sequence, ',' ORDER BY root_event_id, user_id) FROM thread_reads),
				(SELECT string_agg(event_id || ' ' || coalesce(expires_at::text, 'none'), ',') FROM message_lifetimes))`).Scan(&held); err != nil {
			t.Fatal(err)
		}
		return held
	}
	before := marks()
	b.read(t, b.asha, "/api/rooms/"+b.roomID+"/files/"+fileID)
	if after := marks(); after != before {
		t.Errorf("asking for a file changed what has been read from\n%s\nto\n%s", before, after)
	}

	// The thread itself does count, so what is compared is what would change.
	b.read(t, b.asha, "/api/rooms/"+b.roomID+"/threads/"+rootID)
	if marks() == before {
		t.Error("opening the thread changed nothing, so this would not notice a view")
	}
}

func TestAFileInAThreadNamesItsThread(t *testing.T) {
	handler := newTestAPI(t)
	token := completeSetup(t, handler)
	roomID := makeRoom(t, handler, token, "general", "public")

	rootID := sendMessage(t, handler, token, roomID, "which poster?")
	replyID, _ := replyIn(t, handler, token, roomID, rootID, map[string]any{
		"attachmentIds": []string{uploadedID(t, handler, token, roomID, "in-thread.png")},
	})["id"].(string)
	topID := sendFile(t, handler, token, roomID, "in-channel.png", testPNG)

	page := readFiles(t, handler, token, roomID, "")
	if len(page.Files) != 2 {
		t.Fatalf("the list is %v, want both files", page.names())
	}
	if got := page.Files[0]; got.EventID != topID || got.ThreadRoot != "" {
		t.Errorf("the channel's file is on %q in thread %q, want %q and none", got.EventID, got.ThreadRoot, topID)
	}
	if got := page.Files[1]; got.EventID != replyID || got.ThreadRoot != rootID {
		t.Errorf("the thread's file is on %q in thread %q, want %q and %q", got.EventID, got.ThreadRoot, replyID, rootID)
	}
}

func TestFilesNeedMembership(t *testing.T) {
	handler := newTestAPI(t)
	owner := completeSetup(t, handler)
	stranger := registerAndSignIn(t, handler, "stranger")

	for _, visibility := range []string{"public", "private"} {
		roomID := makeRoom(t, handler, owner, "a-"+visibility, visibility)
		fileID := uploadedID(t, handler, owner, roomID, "plan.png")
		mustCall(t, handler, http.MethodPost, "/api/rooms/"+roomID+"/messages",
			map[string]any{"attachmentIds": []string{fileID}}, owner, http.StatusCreated)

		want := call(t, handler, http.MethodGet, "/api/attachments/"+fileID, nil, stranger).Code
		if want == http.StatusOK {
			t.Fatalf("a stranger downloaded a file from a %s channel", visibility)
		}
		if got := call(t, handler, http.MethodGet, "/api/rooms/"+roomID+"/files", nil, stranger).Code; got != want {
			t.Errorf("listing a %s channel's files gives a stranger %d, downloading one gives %d", visibility, got, want)
		}
	}
}

func TestWhoMayDeleteAListedFile(t *testing.T) {
	b := newBlockingChannel(t)
	sendFile(t, b.handler, b.asha, b.roomID, "ashas.png", testPNG)

	for who, reader := range map[string]struct {
		token string
		may   bool
	}{
		"the uploader": {b.asha, true}, "another member": {b.juma, false}, "a moderator": {b.neema, true},
	} {
		page := readFiles(t, b.handler, reader.token, b.roomID, "")
		if len(page.Files) != 1 {
			t.Fatalf("%s sees %v, want the one file", who, page.names())
		}
		file := page.Files[0]
		if file.MayDelete != reader.may {
			t.Errorf("mayDelete is %v for %s, want %v", file.MayDelete, who, reader.may)
		}
		// How often somebody sent a file is for whoever may delete it.
		if (file.Copies == 1) != reader.may {
			t.Errorf("%s is told of %d copies", who, file.Copies)
		}
		if !strings.HasPrefix(file.Sender, "asha@") || file.SenderName == "" || file.CreatedAt.IsZero() {
			t.Errorf("the file is from %q called %q at %v, want Asha and a date", file.Sender, file.SenderName, file.CreatedAt)
		}
	}
}

func TestAFileListAskedForWrongly(t *testing.T) {
	handler := newTestAPI(t)
	token := completeSetup(t, handler)
	roomID := makeRoom(t, handler, token, "general", "public")

	for _, query := range []string{
		"type=pictures", "limit=0", "limit=101", "limit=many",
		"after=nonsense", "after=!!!", "after=" + strings.Repeat("A", 40),
	} {
		mustCall(t, handler, http.MethodGet,
			"/api/rooms/"+roomID+"/files?"+query, nil, token, http.StatusBadRequest)
	}
	// An empty list is a list, not null.
	if body := mustCall(t, handler, http.MethodGet, "/api/rooms/"+roomID+"/files", nil, token, http.StatusOK).Body.String(); !strings.Contains(body, `"files":[]`) {
		t.Errorf("a channel without files answers %s", body)
	}
}

func TestAFileFromElsewhereIsListedBeforeItIsCopied(t *testing.T) {
	handler := newTestAPIWithAddress(t, thisServer)
	peer := newFakePeer(t, "peer-key")
	room, founder := sharedRoom(t, handler, peer)

	data := fileOf(t, 2000)
	peer.serve(digestOf(data), data)
	nonce, _ := events.NewNonce()
	event := events.Event{
		Room: "shared@baraza.test", Sender: "amina@" + peer.host(t), Origin: peer.host(t),
		Type: events.TypeMessageSent, CreatedAt: events.Now(), Nonce: nonce,
	}
	event.Content, _ = json.Marshal(map[string]any{"body": "", "attachments": []map[string]any{{
		"id": "0b6f6f3e-6a4e-4a39-9d87-58c1c0a2a5a1", "filename": "far.png", "contentType": "image/png",
		"size": len(data), "sha256": digestOf(data),
	}}})
	if err := peer.keyring.Sign(&event); err != nil {
		t.Fatal(err)
	}
	if posted := peer.signed(t, handler, http.MethodPost, "/api/federation/rooms/shared/post",
		map[string]any{"event": event}); posted.Code != http.StatusCreated {
		t.Fatalf("posting from the peer returned %d: %s", posted.Code, posted.Body)
	}
	peer.mu.Lock()
	peer.asked = 0
	peer.mu.Unlock()

	page := readFiles(t, handler, founder, room, "type=photos")
	if len(page.Files) != 1 || page.Files[0].Held || page.Files[0].Origin == "" {
		t.Fatalf("the list is %+v, want one file from elsewhere not yet copied", page.Files)
	}
	if file := page.Files[0]; file.Sender != "amina@"+peer.host(t) || file.SenderName != "" {
		t.Errorf("the file is from %q called %q, want the peer's member by address", file.Sender, file.SenderName)
	}
	mustCall(t, handler, http.MethodGet, "/api/rooms/"+room+"/files/"+page.Files[0].ID, nil, founder, http.StatusOK)
	peer.mu.Lock()
	defer peer.mu.Unlock()
	if peer.asked != 0 {
		t.Errorf("listing and asking for the one file asked the peer %d times, want never", peer.asked)
	}
}
