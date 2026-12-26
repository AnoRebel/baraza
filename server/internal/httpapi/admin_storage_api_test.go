package httpapi_test

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"slices"
	"strings"
	"testing"
	"uuid"

	"github.com/AnoRebel/baraza/server/internal/events"
)

type storageRow struct {
	ID     string   `json:"id"`
	Name   string   `json:"name"`
	Kind   string   `json:"kind"`
	People []string `json:"people"`
	Bytes  int64    `json:"bytes"`
	Files  int64    `json:"files"`
}

type storagePage struct {
	Used  int64        `json:"used"`
	Limit int64        `json:"limit"`
	Rows  []storageRow `json:"rows"`
	More  bool         `json:"more"`
}

func readStorage(t *testing.T, handler http.Handler, token, query string) storagePage {
	t.Helper()

	var page storagePage
	decodeInto(t, mustCall(t, handler, http.MethodGet, "/api/admin/storage?"+query, nil, token, http.StatusOK), &page)
	return page
}

type storedFile struct {
	listedFile
	Size         int64 `json:"size"`
	Hidden       bool  `json:"hidden"`
	Unsent       bool  `json:"unsent"`
	Conversation struct {
		ID     string   `json:"id"`
		Name   string   `json:"name"`
		Kind   string   `json:"kind"`
		People []string `json:"people"`
		Member bool     `json:"member"`
		Shared bool     `json:"shared"`
	} `json:"conversation"`
}

func readStoredFiles(t *testing.T, handler http.Handler, token, query string) []storedFile {
	t.Helper()

	var page struct {
		Files []storedFile `json:"files"`
	}
	decodeInto(t, mustCall(t, handler, http.MethodGet, "/api/admin/storage/files?"+query, nil, token, http.StatusOK), &page)
	return page.Files
}

type removal struct {
	FreedBytes int64 `json:"freedBytes"`
	Refused    []struct {
		ID   string `json:"id"`
		Code string `json:"code"`
	} `json:"refused"`
}

func removeStored(t *testing.T, handler http.Handler, token, reason string, ids ...string) removal {
	t.Helper()

	var answer removal
	decodeInto(t, mustCall(t, handler, http.MethodPost, "/api/admin/storage/remove",
		map[string]any{"ids": ids, "reason": reason}, token, http.StatusOK), &answer)
	return answer
}

/*
What an admin is told of a file they may not see, named field by field, so that
anything added to a listed file later has to be decided about here.
*/
func TestAnAdminDoesNotSeeNamesOutsideTheirConversations(t *testing.T) {
	b := newBlockingChannel(t)
	privateID := makeRoom(t, b.handler, b.asha, "plans", "private")
	directID := openDirectWith(t, b.handler, b.asha, "juma")
	data := realPNG(t)

	captioned := func(roomID, name string) string {
		id := uploadedIDOf(t, b.handler, b.asha, roomID, name, data)
		mustCall(t, b.handler, http.MethodPut, "/api/attachments/"+id+"/caption",
			map[string]any{"caption": "caption of " + name}, b.asha, http.StatusNoContent)
		mustCall(t, b.handler, http.MethodPut, "/api/attachments/"+id+"/sensitive",
			map[string]any{"sensitive": true}, b.asha, http.StatusOK)
		return id
	}
	private := captioned(privateID, "secret-private.png")
	sendFiles(t, b.handler, b.asha, privateID, "", private)
	unsent := captioned(privateID, "secret-unsent.png")
	direct := captioned(directID, "secret-direct.png")
	sendFiles(t, b.handler, b.asha, directID, "", direct)
	brief := captioned(b.roomID, "secret-brief.png")
	briefID := sendFiles(t, b.handler, b.asha, b.roomID, "", brief).ID
	setLifetime(t, b.handler, b.asha, b.roomID, briefID, "once_seen", 0)
	// Seen by the admin, without which it would have no id.
	b.shown(t, b.admin, b.roomID, briefID)
	open := captioned(b.roomID, "open.png")
	sendFiles(t, b.handler, b.asha, b.roomID, "", open)

	// Nobody else is shown a file before it is sent, a member no more than others.
	draft := captioned(b.roomID, "secret-draft.png")
	later := captioned(b.roomID, "secret-later.png")
	mustCall(t, b.handler, http.MethodPost, "/api/rooms/"+b.roomID+"/scheduled",
		map[string]any{"body": "later", "sendAt": whenSoon(), "attachments": []string{later}}, b.asha, http.StatusCreated)

	hidden := map[string]string{
		private: privateID, unsent: privateID, direct: directID, brief: b.roomID, draft: b.roomID, later: b.roomID,
	}
	seen := map[string]bool{}
	for _, scope := range []string{
		"conversation=" + privateID, "conversation=" + directID, "conversation=" + b.roomID,
		"person=" + accountID(t, b.handler, b.asha),
	} {
		for _, query := range []string{scope, scope + "&sort=newest", scope + "&type=photos"} {
			recorder := mustCall(t, b.handler, http.MethodGet, "/api/admin/storage/files?"+query, nil, b.admin, http.StatusOK)
			if strings.Contains(recorder.Body.String(), "secret") {
				t.Errorf("%s gives a name or a caption: %s", query, recorder.Body)
			}
			var page struct {
				Files []map[string]any `json:"files"`
			}
			decodeInto(t, recorder, &page)
			for _, file := range page.Files {
				id, _ := file["id"].(string)
				seen[id] = true
				room, _ := file["conversation"].(map[string]any)
				if id == open {
					if file["filename"] != "open.png" || file["caption"] != "caption of open.png" || file["hidden"] == true ||
						file["previewUrl"] == nil || file["eventId"] == "" {
						t.Errorf("a file in the admin's own conversation is %v, want all of it", file)
					}
					continue
				}
				sender, _ := file["sender"].(string)
				if file["hidden"] != true || file["size"] != float64(len(data)) || file["kind"] != "image" ||
					file["senderName"] != "asha" || !strings.HasPrefix(sender, "asha@") || file["mayDelete"] != (id != later) ||
					file["createdAt"] == nil || room["id"] != hidden[id] {
					t.Errorf("a hidden file is %v, want its size, type, date, uploader and conversation", file)
				}
				// Which of the reasons it is, where the reader is in the conversation.
				if waits := id == draft || id == later; (file["unsent"] == true) != waits {
					t.Errorf("unsent is %v of a file for which it is %v", file["unsent"], waits)
				}
				for field, value := range file {
					switch field {
					case "id", "size", "contentType", "kind", "createdAt", "sender", "senderName",
						"conversation", "hidden", "unsent", "mayDelete":
					default:
						if value != "" && value != false {
							t.Errorf("a hidden file says that its %s is %v", field, value)
						}
					}
				}
			}
		}
	}
	if len(seen) != 7 {
		t.Errorf("%d files were listed, want all seven", len(seen))
	}

	// The admin's own are theirs to know, sent or not.
	uploadedIDOf(t, b.handler, b.admin, b.roomID, "own-draft.png", fileOf(t, 700))
	ownLater := uploadedIDOf(t, b.handler, b.admin, b.roomID, "own-later.png", fileOf(t, 800))
	mustCall(t, b.handler, http.MethodPost, "/api/rooms/"+b.roomID+"/scheduled",
		map[string]any{"body": "later", "sendAt": whenSoon(), "attachments": []string{ownLater}}, b.admin, http.StatusCreated)
	own := []string{}
	for _, file := range readStoredFiles(t, b.handler, b.admin, "person="+accountID(t, b.handler, b.admin)) {
		if file.Hidden || file.Unsent {
			t.Errorf("one of the admin's own files is %+v, want it shown", file)
		}
		own = append(own, file.Filename)
	}
	if !slices.Equal(own, []string{"own-later.png", "own-draft.png"}) {
		t.Errorf("the admin's own files are %v, want both by name", own)
	}

	room := readStoredFiles(t, b.handler, b.admin, "conversation="+directID)[0].Conversation
	if room.Name != "" || !slices.Equal(room.People, []string{"asha", "juma"}) || room.Kind != "direct" || room.Member {
		t.Errorf("a direct conversation is %+v, want the people in it", room)
	}
	if room := readStoredFiles(t, b.handler, b.admin, "conversation="+privateID)[0].Conversation; room.Name != "plans" || room.Member {
		t.Errorf("the private channel is %+v, want its name and that the admin is not in it", room)
	}
	for _, id := range []string{private, unsent, direct} {
		if got := call(t, b.handler, http.MethodGet, "/api/attachments/"+id, nil, b.admin).Code; got == http.StatusOK {
			t.Errorf("a hidden file downloads for an admin")
		}
	}
	// Nor does removing one, or being refused, say what it was called.
	recorder := mustCall(t, b.handler, http.MethodPost, "/api/admin/storage/remove",
		map[string]any{"ids": []string{private, "nonsense"}, "reason": "room is short"}, b.admin, http.StatusOK)
	if strings.Contains(recorder.Body.String(), "secret") {
		t.Errorf("a removal gives a name: %s", recorder.Body)
	}
}

func TestStorageIsLargestFirst(t *testing.T) {
	b := newBlockingChannel(t)
	setSetting(t, b.handler, b.admin, "limits.max_storage_bytes", "1000000")
	privateID := makeRoom(t, b.handler, b.asha, "plans", "private")
	directID := openDirectWith(t, b.handler, b.juma, "asha")

	twice := fileOf(t, 5000)
	sendFile(t, b.handler, b.asha, privateID, "one.png", twice)
	sendFile(t, b.handler, b.asha, privateID, "two.png", twice)
	sendFile(t, b.handler, b.asha, privateID, "small.png", fileOf(t, 1000))
	sendFile(t, b.handler, b.juma, directID, "direct.png", fileOf(t, 4000))
	sendFile(t, b.handler, b.juma, b.roomID, "again.png", twice)
	sendFile(t, b.handler, b.juma, b.roomID, "more.png", fileOf(t, 3000))
	beginUpload(t, b.handler, b.neema, b.roomID, "on-its-way.png", 700, http.StatusCreated)

	page := readStorage(t, b.handler, b.admin, "by=conversation")
	want := []storageRow{
		{ID: b.roomID, Name: "general", Kind: "channel", Bytes: 8000, Files: 2},
		{ID: privateID, Name: "plans", Kind: "channel", Bytes: 6000, Files: 2},
		{ID: directID, Kind: "direct", People: []string{"asha", "juma"}, Bytes: 4000, Files: 1},
	}
	same := func(a, b storageRow) bool {
		return a.ID == b.ID && a.Name == b.Name && a.Kind == b.Kind && slices.Equal(a.People, b.People) &&
			a.Bytes == b.Bytes && a.Files == b.Files
	}
	if !slices.EqualFunc(page.Rows, want, same) || page.More {
		t.Errorf("by conversation there is %+v, want %+v", page.Rows, want)
	}
	// Stored once, wherever it was sent, and with what is still arriving.
	if page.Used != 13700 || page.Limit != 1000000 {
		t.Errorf("%d of %d is used, want 13700 of 1000000", page.Used, page.Limit)
	}
	usage := decode(t, mustCall(t, b.handler, http.MethodGet, "/api/admin/usage", nil, b.admin, http.StatusOK))
	if storage, _ := usage["storage"].(map[string]any); storage["used"] != float64(page.Used) {
		t.Errorf("the figure that leads here says %v, and this %d", storage["used"], page.Used)
	}

	people := []storageRow{
		{ID: accountID(t, b.handler, b.juma), Name: "juma", Bytes: 12000, Files: 3},
		{ID: accountID(t, b.handler, b.asha), Name: "asha", Bytes: 6000, Files: 2},
	}
	if page := readStorage(t, b.handler, b.admin, "by=person"); !slices.EqualFunc(page.Rows, people, same) {
		t.Errorf("by person there is %+v, want %+v", page.Rows, people)
	}

	first, second := readStorage(t, b.handler, b.admin, "limit=2"), readStorage(t, b.handler, b.admin, "limit=2&offset=2")
	if len(first.Rows) != 2 || !first.More || len(second.Rows) != 1 || second.More || second.Rows[0].ID != directID {
		t.Errorf("two at a time there is %+v and then %+v", first, second)
	}

	sizes := func(query string) (sizes []int64) {
		for _, file := range readStoredFiles(t, b.handler, b.admin, query) {
			sizes = append(sizes, file.Size)
		}
		return sizes
	}
	if got := sizes("person=" + accountID(t, b.handler, b.juma)); !slices.Equal(got, []int64{5000, 4000, 3000}) {
		t.Errorf("one person's files are of %v bytes, want the largest first", got)
	}
	if got := sizes("sort=newest&conversation=" + privateID); !slices.Equal(got, []int64{1000, 5000, 5000}) {
		t.Errorf("by date one conversation's files are of %v bytes, want the newest first", got)
	}

	for _, query := range []string{
		"?by=channel", "?limit=0", "?limit=101", "?limit=x", "?offset=-1", "?offset=x",
		"/files", "/files?conversation=" + b.roomID + "&person=" + people[0].ID, "/files?conversation=nonsense",
		"/files?person=nonsense", "/files?conversation=" + b.roomID + "&sort=oldest",
		"/files?conversation=" + b.roomID + "&type=pictures", "/files?conversation=" + b.roomID + "&after=nonsense",
	} {
		mustCall(t, b.handler, http.MethodGet, "/api/admin/storage"+query, nil, b.admin, http.StatusBadRequest)
	}
}

// A copy of a file from another server takes room here, whoever sent it, and
// one nobody has opened yet takes none.
func TestStorageHoldsFilesFromElsewhereOnceCopied(t *testing.T) {
	handler := newTestAPIWithAddress(t, thisServer)
	peer := newFakePeer(t, "peer-key")
	room, founder := sharedRoom(t, handler, peer)
	address := "amina@" + peer.host(t)
	data := fileOf(t, 2000)
	peer.serve(digestOf(data), data)
	nonce, _ := events.NewNonce()
	event := events.Event{
		Room: "shared@baraza.test", Sender: address, Origin: peer.host(t),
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

	if page := readStorage(t, handler, founder, ""); len(page.Rows) != 0 || page.Used != 0 {
		t.Errorf("before it is copied there is %+v, want nothing", page)
	}
	if files := readStoredFiles(t, handler, founder, "conversation="+room); len(files) != 0 {
		t.Errorf("before it is copied %+v is listed, want nothing", files)
	}
	id := readFiles(t, handler, founder, room, "").Files[0].ID
	mustCall(t, handler, http.MethodGet, "/api/attachments/"+id, nil, founder, http.StatusOK)

	people := readStorage(t, handler, founder, "by=person").Rows
	if len(people) != 1 || people[0].ID != address || people[0].Name != address || people[0].Bytes != 2000 {
		t.Fatalf("by person there is %+v, want the peer's member by address", people)
	}
	files := readStoredFiles(t, handler, founder, "person="+url.QueryEscape(address))
	if len(files) != 1 || files[0].ID != id || files[0].Hidden || !files[0].Conversation.Shared {
		t.Fatalf("their files are %+v, want the one, in a shared channel", files)
	}
	if answer := removeStored(t, handler, founder, "too large", id); answer.FreedBytes != 2000 || len(answer.Refused) != 0 {
		t.Errorf("removing it answered %+v, want 2000 bytes freed", answer)
	}
}

func TestRemovingFilesNeedsBothPermissions(t *testing.T) {
	b := newBlockingChannel(t)
	id := uploadedIDOf(t, b.handler, b.asha, b.roomID, "kept.png", testPNG)
	sendFiles(t, b.handler, b.asha, b.roomID, "", id)
	role := makeRoleWith(t, b.handler, b.admin, "Storage")
	mustCall(t, b.handler, http.MethodPost, "/api/admin/roles/"+role+"/members",
		map[string]string{"user": accountID(t, b.handler, b.neema)}, b.admin, http.StatusNoContent)
	remove := func(want int) {
		t.Helper()
		mustCall(t, b.handler, http.MethodPost, "/api/admin/storage/remove",
			map[string]any{"ids": []string{id}, "reason": "too large"}, b.neema, want)
	}
	look := func(want int) {
		t.Helper()
		for _, path := range []string{"", "/files?conversation=" + b.roomID} {
			mustCall(t, b.handler, http.MethodGet, "/api/admin/storage"+path, nil, b.neema, want)
		}
	}

	// She may delete any message in this channel, and nothing more.
	look(http.StatusForbidden)
	remove(http.StatusForbidden)
	setEntry(t, b.handler, b.admin, role, "server.configure", "", true)
	look(http.StatusOK)
	remove(http.StatusForbidden)
	if file := readStoredFiles(t, b.handler, b.neema, "conversation="+b.roomID)[0]; file.MayDelete {
		t.Error("removing is offered to somebody who may not")
	}
	setEntry(t, b.handler, b.admin, role, "server.configure", "", false)
	setEntry(t, b.handler, b.admin, role, "message.delete.any", "", true)
	look(http.StatusForbidden)
	remove(http.StatusForbidden)
	mustCall(t, b.handler, http.MethodGet, "/api/attachments/"+id, nil, b.asha, http.StatusOK)

	// A channel she was kept from moderating stays that way.
	setEntry(t, b.handler, b.admin, role, "server.configure", "", true)
	other := makeRoom(t, b.handler, b.asha, "other", "public")
	setEntry(t, b.handler, b.admin, role, "message.delete.any", other, false)
	exempt := uploadedIDOf(t, b.handler, b.asha, other, "exempt.png", testPNG)
	if file := readStoredFiles(t, b.handler, b.neema, "conversation="+other)[0]; file.MayDelete {
		t.Error("removing is offered where it was withdrawn")
	}
	if answer := removeStored(t, b.handler, b.neema, "too large", exempt); len(answer.Refused) != 1 || answer.Refused[0].Code != "forbidden" {
		t.Errorf("removing where it was withdrawn answered %+v, want a refusal", answer)
	}
	remove(http.StatusOK)
	mustCall(t, b.handler, http.MethodGet, "/api/attachments/"+id, nil, b.asha, http.StatusNotFound)
}

func TestRemovingFilesNeedsAReason(t *testing.T) {
	handler := newTestAPI(t)
	token := completeSetup(t, handler)
	roomID := makeRoom(t, handler, token, "general", "public")
	id := uploadedIDOf(t, handler, token, roomID, "kept.png", testPNG)

	many := slices.Repeat([]string{id}, 101)
	for name, body := range map[string]map[string]any{
		"no reason":      {"ids": []string{id}},
		"spaces":         {"ids": []string{id}, "reason": " \n "},
		"too long":       {"ids": []string{id}, "reason": strings.Repeat("ü", 501)},
		"too many files": {"ids": many, "reason": "too large"},
	} {
		if got := call(t, handler, http.MethodPost, "/api/admin/storage/remove", body, token); got.Code != http.StatusBadRequest {
			t.Errorf("with %s removing returned %d, want 400", name, got.Code)
		}
	}
	mustCall(t, handler, http.MethodGet, "/api/attachments/"+id, nil, token, http.StatusOK)
	// Counted in letters, and one file named again is one file.
	if answer := removeStored(t, handler, token, strings.Repeat("ü", 500), id, id); len(answer.Refused) != 0 || answer.FreedBytes == 0 {
		t.Errorf("removing answered %+v, want it done once", answer)
	}
}

func TestARemovalIsRecorded(t *testing.T) {
	b := newBlockingChannel(t)
	privateID := makeRoom(t, b.handler, b.asha, "plans", "private")
	hidden := uploadedIDOf(t, b.handler, b.asha, privateID, "secret-plans.png", fileOf(t, 700))
	sendFiles(t, b.handler, b.asha, privateID, "", hidden)
	seen := uploadedIDOf(t, b.handler, b.juma, b.roomID, "secret-party.png", fileOf(t, 800))
	sendFiles(t, b.handler, b.juma, b.roomID, "", seen)
	own := uploadedIDOf(t, b.handler, b.admin, b.roomID, "secret-own.png", fileOf(t, 900))

	if answer := removeStored(t, b.handler, b.admin, "  the disk is full  ", hidden, seen, own); answer.FreedBytes != 2400 || len(answer.Refused) != 0 {
		t.Errorf("removing answered %+v, want all three gone and 2400 bytes freed", answer)
	}
	log := mustCall(t, b.handler, http.MethodGet, "/api/admin/audit?limit=100", nil, b.admin, http.StatusOK)
	if strings.Contains(log.Body.String(), "secret") {
		t.Error("the audit log names a file")
	}
	recorded := 0
	for _, entry := range decodeAudit(t, log) {
		if entry.Action == "file.removed" {
			recorded++
			if !strings.Contains(log.Body.String(), `"actor":"founder"`) {
				t.Error("the audit log does not say who removed it")
			}
		}
	}
	if recorded != 3 {
		t.Errorf("%d removals are recorded, want one for each file", recorded)
	}
	for id, want := range map[string]struct {
		uploader, room string
		size           float64
	}{hidden: {"asha@", privateID, 700}, seen: {"juma@", b.roomID, 800}, own: {"founder@", b.roomID, 900}} {
		detail := auditDetail(t, b.handler, b.admin, "file.removed", id)
		uploader, _ := detail["uploader"].(string)
		if !strings.HasPrefix(uploader, want.uploader) || detail["size"] != want.size ||
			detail["room"] != want.room || detail["reason"] != "the disk is full" || len(detail) != 4 {
			t.Errorf("a removal is recorded as %v, want %+v and the reason", detail, want)
		}
	}
}

// One that cannot go does not keep the others.
func TestRemovingFilesRefusesOnlyThoseThatCannotGo(t *testing.T) {
	b := newBlockingChannel(t)
	server := httptest.NewServer(b.handler)
	defer server.Close()

	later := uploadedIDOf(t, b.handler, b.asha, b.roomID, "later.png", fileOf(t, 700))
	mustCall(t, b.handler, http.MethodPost, "/api/rooms/"+b.roomID+"/scheduled",
		map[string]any{"body": "later", "sendAt": whenSoon(), "attachments": []string{later}}, b.asha, http.StatusCreated)
	event, _ := makeEvent(t, b.handler, b.asha, nil)["id"].(string)
	cover := uploadedIDOf(t, b.handler, b.asha, event, "cover.png", testPNG)
	mustCall(t, b.handler, http.MethodPut, "/api/events/"+event+"/cover",
		map[string]any{"attachmentId": cover}, b.asha, http.StatusOK)
	gone := uuid.New().String()
	picture := uploadedIDOf(t, b.handler, b.asha, b.roomID, "picture.png", fileOf(t, 600))
	sent := sendFiles(t, b.handler, b.asha, b.roomID, "look", picture)

	for _, scope := range []string{b.roomID, event} {
		for _, file := range readStoredFiles(t, b.handler, b.admin, "conversation="+scope) {
			if want := file.ID == picture; file.MayDelete != want {
				t.Errorf("mayDelete of %+v is %v, want %v", file, file.MayDelete, want)
			}
		}
	}

	watching := listen(t, server.URL, b.neema, b.roomID, -1)
	answer := removeStored(t, b.handler, b.admin, "too large", later, cover, gone, "nonsense", picture)
	codes := map[string]string{}
	for _, refused := range answer.Refused {
		codes[refused.ID] = refused.Code
	}
	if answer.FreedBytes != 600 || len(codes) != 4 || codes[later] != "file_scheduled" || codes[cover] != "file_is_cover" ||
		codes[gone] != "file_gone" || codes["nonsense"] != "file_gone" {
		t.Errorf("removing answered %+v, want the picture gone and a reason for each of the others", answer)
	}

	// The people there are told as of any other deletion.
	frame := watching.next(t)
	payload, _ := frame["payload"].(map[string]any)
	if frame["type"] != "file.removed" || payload["attachmentId"] != picture || payload["group"] != "photos" {
		t.Errorf("an open page received %v, want the photo's removal", frame)
	}
	if message := messageIn(t, b.handler, b.neema, b.roomID, sent.ID); !slices.Equal(message.RemovedFiles, []string{"photos"}) {
		t.Errorf("the message says %v was removed, want a photo", message.RemovedFiles)
	}
	if again := removeStored(t, b.handler, b.admin, "too large", picture); len(again.Refused) != 1 || again.Refused[0].Code != "file_gone" {
		t.Errorf("removing it again answered %+v, want that it has gone", again)
	}
}

// Not knowing what is still arriving is no reason to let everything in.
func TestTheStorageLimitHoldsWithoutTheUploadsInProgress(t *testing.T) {
	handler := newTestAPI(t)
	token := completeSetup(t, handler)
	roomID := makeRoom(t, handler, token, "general", "public")
	uploadedIDOf(t, handler, token, roomID, "stored.png", fileOf(t, 900))
	setSetting(t, handler, token, "limits.max_storage_bytes", "1000")

	pool := scheduledDatabase(t)
	rename := func(from, to string) {
		if _, err := pool.Exec(context.Background(), "ALTER TABLE "+from+" RENAME TO "+to); err != nil {
			t.Fatal(err)
		}
	}
	rename("file_uploads", "file_uploads_away")
	defer rename("file_uploads_away", "file_uploads")

	if got := uploadFile(t, handler, token, roomID, "more.png", fileOf(t, 200)).Code; got != http.StatusInsufficientStorage {
		t.Errorf("a file past the limit answered %d, want 507", got)
	}
}
