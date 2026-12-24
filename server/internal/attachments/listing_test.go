package attachments_test

import (
	"context"
	"encoding/base64"
	"errors"
	"slices"
	"strings"
	"testing"
	"time"
	"uuid"

	"github.com/AnoRebel/baraza/server/internal/attachments"
	"github.com/AnoRebel/baraza/server/internal/db"
	"github.com/AnoRebel/baraza/server/internal/dbtest"
)

// shelf is a database holding two people, two conversations, and the files a
// test puts there. Rows are written directly: what is tested is how they are
// read back, and some states last only a moment in a running server.
type shelf struct {
	t           *testing.T
	pool        *db.Pool
	files       *attachments.Service
	asha, juma  uuid.UUID
	room, other uuid.UUID
	sequence    int
}

func newShelf(t *testing.T) *shelf {
	t.Helper()

	ctx := t.Context()
	pool, err := db.Open(ctx, db.Config{URL: dbtest.URL(t, "attachments")}, dbtest.Logger())
	if err != nil {
		t.Fatal(err)
	}
	s := &shelf{
		t: t, pool: pool,
		files: attachments.NewService(pool, nil, attachments.DefaultLimits(), dbtest.Logger()),
		asha:  uuid.New(), juma: uuid.New(), room: uuid.New(), other: uuid.New(),
	}
	clean := func() {
		for _, statement := range []string{"DELETE FROM rooms", "DELETE FROM users"} {
			if _, err := pool.Exec(context.Background(), statement); err != nil {
				t.Errorf("clean: %v", err)
			}
		}
	}
	clean()
	t.Cleanup(func() { clean(); pool.Close() })

	for name, id := range map[string]uuid.UUID{"asha": s.asha, "juma": s.juma} {
		s.exec("INSERT INTO users (id, username, username_folded, display_name) VALUES ($1, $2, $2, $2)", id, name)
	}
	for name, id := range map[string]uuid.UUID{"general": s.room, "other": s.other} {
		s.exec("INSERT INTO rooms (id, slug, name, visibility, kind, home_server) VALUES ($1, $2, $2, 'public', 'channel', 'here')", id, name)
	}
	return s
}

func (s *shelf) exec(statement string, args ...any) {
	s.t.Helper()
	if _, err := s.pool.Exec(s.t.Context(), statement, args...); err != nil {
		s.t.Fatalf("%s: %v", statement, err)
	}
}

// message writes a message and returns its identifier.
func (s *shelf) message(room, sender uuid.UUID) string {
	s.t.Helper()
	s.sequence++
	id := "$" + uuid.New().String()
	s.exec(`INSERT INTO events (id, room_id, sequence, sender_id, sender_address, room_address,
			origin_server, type, content, created_at, signature, key_id)
		VALUES ($1, $2, $3, $4, 'them@here', 'room@here', 'here', 'message.sent', '{}', 1, '', '')`,
		id, room, s.sequence, sender)
	return id
}

// file writes a file whose bytes are named by key, on a message unless eventID
// is empty.
func (s *shelf) file(name, key string, room, uploader uuid.UUID, eventID string, size int64) uuid.UUID {
	s.t.Helper()
	id := uuid.New()
	s.exec(`INSERT INTO attachments (id, storage_key, uploader_id, uploader_address, room_id,
			event_id, filename, content_type, size_bytes)
		VALUES ($1, $2, $3, 'them@here', $4, NULLIF($5, ''), $6, 'image/png', $7)`,
		id, key, uploader, room, eventID, name, size)
	return id
}

func (s *shelf) list(ask attachments.Listing) []attachments.Listed {
	s.t.Helper()
	files, next, err := s.files.List(s.t.Context(), ask)
	if err != nil {
		s.t.Fatal(err)
	}
	if next != "" {
		s.t.Fatal("a list expected on one page has another")
	}
	return files
}

func namesOf(files []attachments.Listed) []string {
	names := make([]string, len(files))
	for i, file := range files {
		names[i] = file.Filename
	}
	return names
}

// Every content type beside every name: the list files each where its own
// message's kind belongs, whichever rule decides it.
func TestTheListAndTheKindAgree(t *testing.T) {
	s := newShelf(t)

	types := []string{
		"image/png", "IMAGE/PNG", "image/svg+xml", "image/svg+xml; charset=utf-8", "imageXpng", "image",
		"video/mp4", "video/webm", "audio/webm", "audio/", "application/pdf", "application/pdfx",
		"text/plain", "text/markdown", "text/csv", "text/tab-separated-values", "application/json",
		"application/x-ndjson", "application/toml", "application/yaml", "text/x-yaml", "text/x-log", "text/html",
		"application/zip", "application/x-zip-compressed", "application/x-tar", "application/gzip",
		"application/x-gzip", "application/x-bzip2", "application/x-7z-compressed", "application/vnd.rar",
		"application/x-rar-compressed", "application/x-xz", "application/zstd",
		"application/msword", "application/vnd.ms-excel", "application/vnd.ms-powerpoint",
		"application/vnd.oasis.opendocument.text", "application/vnd.oasis.opendocument.spreadsheet",
		"application/vnd.oasis.opendocument.presentation", "application/rtf", "application/epub+zip",
		"application/vnd.openxmlformats-officedocument.wordprocessingml.document",
		"application/vndXopenxmlformats-officedocument.x",
		"application/octet-stream", "", "\u0130mage/png", "application/vnd.ms-powerpo\u0130nt",
	}
	names := []string{
		"file", "a.png", "a.svg", "a.md", "a.MARKDOWN", "a.go", "a.txt",
		"a.zip", "A.ZIP", "a.z\u0130p", "a.tar", "a.tar.gz", "a.tgz", "a.bz2", "a.7z", "a.rar", "a.xz", "a.zst",
		"a.doc", "a.DOCX", "a.xls", "a.xlsx", "a.ppt", "a.pptx", "a.odt", "a.ods", "a.odp", "a.rtf", "a.epub",
		"zip", "azip", "docx", "a.docx.exe", "a.zip.docx", "a.docx.zip", "line\nbreak.docx", ".doc", "ä.DOC", "100%.doc_",
	}
	s.exec(`INSERT INTO attachments (id, storage_key, uploader_id, uploader_address, room_id, filename, content_type, size_bytes)
		SELECT gen_random_uuid(), 'k', $1, 'asha@here', $2, name, type, 1
		FROM unnest($3::text[]) type, unnest($4::text[]) name`, s.asha, s.room, types, names)

	listed := map[[2]string]attachments.Group{}
	for _, group := range attachments.Groups {
		ask := attachments.Listing{RoomID: &s.room, Group: group, Limit: attachments.MaxListed}
		for {
			files, next, err := s.files.List(t.Context(), ask)
			if err != nil {
				t.Fatal(err)
			}
			for _, file := range files {
				key := [2]string{file.ContentType, file.Filename}
				if earlier, again := listed[key]; again {
					t.Errorf("%q is listed under %s and %s", key, earlier, group)
				}
				listed[key] = group
			}
			if ask.After = next; next == "" {
				break
			}
		}
	}

	if len(listed) != len(types)*len(names) {
		t.Errorf("the groups hold %d files between them, want %d", len(listed), len(types)*len(names))
	}
	for key, group := range listed {
		if want := attachments.GroupOf(attachments.Kind(key[0], key[1])); group != want {
			t.Errorf("%q named %q is listed under %s, its message says %s", key[0], key[1], group, want)
		}
	}
}

func TestEachStateAFileCanBeIn(t *testing.T) {
	s := newShelf(t)

	schedule := func(file uuid.UUID, sent *string, failed string) {
		s.exec(`INSERT INTO scheduled_messages (id, room_id, sender_id, sender_address, body, attachment_ids, send_at, sent_event_id, failed_reason)
			VALUES (gen_random_uuid(), $1, $2, 'asha@here', '', ARRAY[$3::uuid], now() + interval '1 day', $4, $5)`,
			s.room, s.asha, file, sent, failed)
	}
	timer := func(eventID, kind string, seconds *int, expires *time.Time) {
		s.exec(`INSERT INTO message_lifetimes (event_id, room_id, sender_id, kind, seconds, expires_at)
			VALUES ($1, $2, $3, $4, $5, $6)`, eventID, s.room, s.asha, kind, seconds, expires)
	}
	// An event is identified by its own conversation.
	cover := func(conversation, file uuid.UUID) {
		s.exec(`INSERT INTO calendar_events (id, kind, title, starts_at, ends_at, time_zone, visibility, uid, cover_attachment_id)
			VALUES ($1, 'meetup', 'Mkutano', now(), now(), 'UTC', 'public', $2, $3)`, conversation, conversation.String(), file)
	}

	want := map[string]string{}
	on := func(name, state string) string {
		eventID := s.message(s.room, s.asha)
		s.file(name, name, s.room, s.asha, eventID, 1)
		want[name] = state
		return eventID
	}
	loose := func(name, state string) uuid.UUID {
		want[name] = state
		return s.file(name, name, s.room, s.asha, "", 1)
	}
	hour, past := 3600, time.Now().Add(-time.Minute)

	on("sent", attachments.FileSent)
	timer(on("after sending", attachments.FileSent), "after_sending", &hour, nil)
	timer(on("run out", attachments.FileSent), "after_sending", &hour, &past)
	timer(on("once seen", attachments.FileDisappearing), "once_seen", nil, nil)
	timer(on("after seeing", attachments.FileDisappearing), "after_seeing", &hour, nil)
	timer(on("seen by all", attachments.FileDisappearing), "once_seen", nil, &past)
	s.exec("UPDATE events SET redacted_at = now() WHERE id = $1", on("deleted", attachments.FileSent))
	loose("unsent", attachments.FileUnsent)
	schedule(loose("scheduled", attachments.FileScheduled), nil, "")
	schedule(loose("could not be sent", attachments.FileUnsent), nil, "you are banned from this channel")
	cover(s.room, loose("cover", attachments.FileCover))
	both := s.file("sent and a cover", "both", s.room, s.asha, s.message(s.room, s.asha), 1)
	want["sent and a cover"] = attachments.FileCover
	cover(s.other, both)

	for scope, ask := range map[string]attachments.Listing{
		"a conversation": {RoomID: &s.room}, "a person": {UploaderID: &s.asha}, "everything": {},
	} {
		files := s.list(ask)
		if len(files) != len(want) {
			t.Errorf("%s lists %d files, want all %d", scope, len(files), len(want))
		}
		for _, file := range files {
			if file.State != want[file.Filename] {
				t.Errorf("in %s, %q is %q, want %q", scope, file.Filename, file.State, want[file.Filename])
			}
		}
	}

	got := namesOf(s.list(attachments.Listing{RoomID: &s.room, Panel: true}))
	slices.Sort(got)
	if shown := []string{"after sending", "sent", "sent and a cover"}; !slices.Equal(got, shown) {
		t.Errorf("a panel shows %q, want %q", got, shown)
	}
}

func TestTheScopeOfAList(t *testing.T) {
	s := newShelf(t)

	mine := s.message(s.room, s.asha)
	s.file("asha-here", "a", s.room, s.asha, mine, 4)
	s.file("juma-here", "b", s.room, s.juma, s.message(s.room, s.juma), 3)
	s.file("asha-there", "c", s.other, s.asha, "", 2)
	s.exec("INSERT INTO user_blocks (blocker_id, blocked_id) VALUES ($1, $2)", s.asha, s.juma)

	for _, tc := range []struct {
		name string
		ask  attachments.Listing
		want string
	}{
		{"a conversation", attachments.Listing{RoomID: &s.room}, "asha-here juma-here"},
		{"a person", attachments.Listing{UploaderID: &s.asha}, "asha-here asha-there"},
		{"a person in a conversation", attachments.Listing{RoomID: &s.other, UploaderID: &s.asha}, "asha-there"},
		{"everything", attachments.Listing{}, "asha-here juma-here asha-there"},
		{"without blocked people", attachments.Listing{ReaderID: s.asha, HideBlocked: true}, "asha-here asha-there"},
		{"for somebody who blocked nobody", attachments.Listing{ReaderID: s.juma, HideBlocked: true}, "asha-here juma-here asha-there"},
	} {
		tc.ask.BySize = true
		if got := strings.Join(namesOf(s.list(tc.ask)), " "); got != tc.want {
			t.Errorf("%s lists %q, want %q", tc.name, got, tc.want)
		}
	}
	if file := s.list(attachments.Listing{RoomID: &s.room, BySize: true})[0]; file.EventID != mine || file.Attachment.EventID != mine {
		t.Errorf("the file is on %q, want %q", file.EventID, mine)
	}
}

// Largest first, with sizes shared across the ends of pages.
func TestTheLargestFilesFirst(t *testing.T) {
	s := newShelf(t)
	for i, size := range []int64{5, 9, 5, 5, 0, 7, 5, 0} {
		s.file(string(rune('a'+i)), "k", s.room, s.asha, "", size)
	}

	for _, scope := range []attachments.Listing{{RoomID: &s.room}, {UploaderID: &s.asha}, {}} {
		ask := scope
		ask.BySize, ask.Limit = true, 3
		seen := map[uuid.UUID]bool{}
		var sizes []int64
		for {
			files, next, err := s.files.List(t.Context(), ask)
			if err != nil {
				t.Fatal(err)
			}
			for _, file := range files {
				seen[file.ID] = true
				sizes = append(sizes, file.Size)
			}
			if ask.After = next; next == "" || len(sizes) > 8 {
				break
			}
		}
		if !slices.Equal(sizes, []int64{9, 7, 5, 5, 5, 5, 0, 0}) || len(seen) != 8 {
			t.Errorf("the sizes are %v over %d files, want each of the eight once, largest first", sizes, len(seen))
		}
	}
}

func TestCopiesCountsTheUploadersOwn(t *testing.T) {
	s := newShelf(t)
	s.file("asha-twice", "same", s.room, s.asha, "", 1)
	s.file("asha-twice", "same", s.other, s.asha, "", 1)
	s.file("asha-once", "alone", s.room, s.asha, "", 1)
	s.file("juma-once", "same", s.room, s.juma, "", 1)
	// Two people elsewhere, neither with an account here.
	for name, address := range map[string]string{"far-amina": "amina@far", "far-bakari": "bakari@far"} {
		s.exec(`INSERT INTO attachments (id, storage_key, uploader_address, room_id, filename, content_type, size_bytes, origin_server)
			VALUES (gen_random_uuid(), 'same', $1, $2, $3, 'image/png', 1, 'far')`, address, s.room, name)
	}

	for _, file := range s.list(attachments.Listing{}) {
		want := int64(1)
		if file.Filename == "asha-twice" {
			want = 2
		}
		if file.Copies != want {
			t.Errorf("%s has %d copies, want %d", file.Filename, file.Copies, want)
		}
	}
}

func TestACursorThisServerDidNotGive(t *testing.T) {
	s := newShelf(t)
	encoded := func(text string) string { return base64.RawURLEncoding.EncodeToString([]byte(text)) }
	id := uuid.New().String()

	for _, cursor := range []string{
		"!", "nonsense", encoded("12"), encoded("12 not-an-id"), encoded("many " + id),
		encoded("-1 " + id), encoded("9223372036854775807 " + id), encoded("99999999999999999999 " + id),
	} {
		if _, _, err := s.files.List(t.Context(), attachments.Listing{After: cursor}); !errors.Is(err, attachments.ErrBadCursor) {
			t.Errorf("the cursor %q answered %v, want ErrBadCursor", cursor, err)
		}
	}
}

func TestHowManyFilesAPageHolds(t *testing.T) {
	s := newShelf(t)
	s.exec(`INSERT INTO attachments (id, storage_key, uploader_id, uploader_address, room_id, filename, content_type, size_bytes)
		SELECT gen_random_uuid(), 'k', $1, 'asha@here', $2, 'a', 'image/png', 1 FROM generate_series(1, 120)`, s.asha, s.room)

	for limit, want := range map[int32]int{0: 50, 7: 7, 100: 100, 500: 100} {
		files, next, err := s.files.List(t.Context(), attachments.Listing{Limit: limit})
		if err != nil {
			t.Fatal(err)
		}
		if len(files) != want || next == "" {
			t.Errorf("a limit of %d gives %d files and next %q, want %d and more", limit, len(files), next, want)
		}
	}
}
