package httpapi_test

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/binary"
	"hash/crc32"
	"image"
	"image/color"
	"image/gif"
	"image/jpeg"
	"image/png"
	"io/fs"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
)

const (
	chatLookPath       = "/api/me/preferences/chats"
	chatBackgroundPath = "/api/me/chat-background"
)

func putBackground(t *testing.T, handler http.Handler, token string, body []byte) *httptest.ResponseRecorder {
	t.Helper()
	request := httptest.NewRequest(http.MethodPut, chatBackgroundPath, bytes.NewReader(body))
	request.Header.Set("Content-Type", "application/octet-stream")
	request.Header.Set("Authorization", "Bearer "+token)
	recorder := httptest.NewRecorder()
	handler.ServeHTTP(recorder, request)
	return recorder
}

// chooseBackground stores a picture that is accepted, and gives its address.
func chooseBackground(t *testing.T, handler http.Handler, token string, body []byte) string {
	t.Helper()
	recorder := putBackground(t, handler, token, body)
	if recorder.Code != http.StatusOK {
		t.Fatalf("choosing a background: status %d, body %s", recorder.Code, recorder.Body)
	}
	url, _ := decode(t, recorder)["url"].(string)
	if !strings.HasPrefix(url, chatBackgroundPath+"/") {
		t.Fatalf("the background is at %q", url)
	}
	return url
}

func readChatLook(t *testing.T, handler http.Handler, token string) map[string]any {
	t.Helper()
	return decode(t, mustCall(t, handler, http.MethodGet, chatLookPath, nil, token, http.StatusOK))
}

func sameLook(got, want map[string]any) bool {
	if len(got) != len(want) {
		return false
	}
	for field, value := range want {
		if got[field] != value {
			return false
		}
	}
	return true
}

// pngChunk is one chunk of a PNG, with the checksum a reader insists on.
func pngChunk(kind string, data []byte) []byte {
	chunk := binary.BigEndian.AppendUint32(nil, uint32(len(data)))
	chunk = append(append(chunk, kind...), data...)
	return binary.BigEndian.AppendUint32(chunk, crc32.ChecksumIEEE(chunk[4:]))
}

// Where a PNG's header chunk ends: the signature, then 25 bytes.
const afterPNGHeader = 8 + 25

func TestAChatLookIsKeptOnTheAccount(t *testing.T) {
	handler, services := newTestAPIWithServices(t)
	token := completeSetup(t, handler)
	other := registerAndSignIn(t, handler, "amani")

	unset := map[string]any{
		"mine": "", "others": "", "background": "", "colour": "", "pattern": "", "strength": 40.0, "picture": "",
	}
	if got := readChatLook(t, handler, token); !sameLook(got, unset) {
		t.Errorf("an account that chose nothing has %v, want %v", got, unset)
	}

	chosen := map[string]any{
		"mine": "#4f46e5", "others": "oklch(0.7 0.1 200)", "background": "pattern",
		"colour": "#fafafa", "pattern": "waves", "strength": 75.0, "picture": "https://elsewhere.example/a.png",
	}
	answered := decode(t, mustCall(t, handler, http.MethodPut, chatLookPath, chosen, token, http.StatusOK))
	// Where the picture is, is the server's to say.
	chosen["picture"] = ""
	if !sameLook(answered, chosen) {
		t.Errorf("saving answered %v, want %v", answered, chosen)
	}
	if got := readChatLook(t, handler, token); !sameLook(got, chosen) {
		t.Errorf("what was saved came back as %v, want %v", got, chosen)
	}
	if got := readChatLook(t, handler, other); !sameLook(got, unset) {
		t.Errorf("somebody else has %v, want nothing chosen", got)
	}

	// Replaced whole: what is left out is no longer chosen.
	mustCall(t, handler, http.MethodPut, chatLookPath, map[string]any{}, token, http.StatusOK)
	if got := readChatLook(t, handler, token); !sameLook(got, unset) {
		t.Errorf("after choosing nothing there is %v", got)
	}

	// Kept by a version that has more to choose from.
	if _, err := services.pool.Exec(context.Background(),
		`UPDATE users SET chat_look = '{"mine":"#123456","strength":"strong","corners":"round"}' WHERE username = 'founder'`); err != nil {
		t.Fatal(err)
	}
	unset["mine"] = "#123456"
	if got := readChatLook(t, handler, token); !sameLook(got, unset) {
		t.Errorf("a look with something unknown in it reads as %v, want %v", got, unset)
	}

	mustCall(t, handler, http.MethodGet, chatLookPath, nil, "", http.StatusUnauthorized)
	mustCall(t, handler, http.MethodPut, chatLookPath, map[string]any{}, "", http.StatusUnauthorized)
}

func TestAnUnknownChatLookIsRefusedByName(t *testing.T) {
	handler := newTestAPI(t)
	token := completeSetup(t, handler)
	mustCall(t, handler, http.MethodPut, chatLookPath, map[string]any{"mine": "#4f46e5"}, token, http.StatusOK)

	for _, wrong := range []struct {
		field string
		value any
	}{
		{"mine", "mauve"}, {"others", "url(x)"}, {"colour", "#12"},
		{"background", "video"}, {"background", "picture"}, {"pattern", "stars"},
		{"strength", 9}, {"strength", 101}, {"strength", 0},
	} {
		refused := mustCall(t, handler, http.MethodPut, chatLookPath,
			map[string]any{wrong.field: wrong.value}, token, http.StatusBadRequest)
		if !strings.Contains(refused.Body.String(), wrong.field) {
			t.Errorf("%s %v is refused without naming it: %s", wrong.field, wrong.value, refused.Body)
		}
	}
	mustCall(t, handler, http.MethodPut, chatLookPath,
		map[string]any{"mine": "oklch(0.5 0.1 20)" + strings.Repeat(" ", 1<<16)}, token, http.StatusRequestEntityTooLarge)

	if got := readChatLook(t, handler, token)["mine"]; got != "#4f46e5" {
		t.Errorf("a refused look replaced the one before: %v", got)
	}
}

// A phone's photograph is drawn again smaller, without where it was taken.
func TestAChatBackgroundIsDrawnAgain(t *testing.T) {
	handler := newTestAPI(t)
	token := completeSetup(t, handler)

	var photograph bytes.Buffer
	if err := jpeg.Encode(&photograph, image.NewRGBA(image.Rect(0, 0, 3000, 1500)), nil); err != nil {
		t.Fatal(err)
	}
	place := []byte("Exif\x00\x00taken in Bagamoyo")
	segment := append([]byte{0xFF, 0xE1, 0, byte(len(place) + 2)}, place...)
	sent := slices.Insert(photograph.Bytes(), 2, segment...)

	url := chooseBackground(t, handler, token, sent)
	served := mustCall(t, handler, http.MethodGet, url, nil, token, http.StatusOK)
	header := served.Header()
	if header.Get("Content-Type") != "image/jpeg" || header.Get("X-Content-Type-Options") != "nosniff" {
		t.Errorf("served with %v", header)
	}
	if bytes.Contains(served.Body.Bytes(), []byte("Exif")) || bytes.Contains(served.Body.Bytes(), []byte("Bagamoyo")) {
		t.Error("the picture still says where it was taken")
	}
	config, _, err := image.DecodeConfig(served.Body)
	if err != nil || config.Width != 2560 || config.Height != 1280 {
		t.Errorf("drawn at %dx%d (%v), want 2560x1280", config.Width, config.Height, err)
	}

	// One with nothing to see through takes a photograph's room, whatever it
	// was sent as; one that can be seen through stays so.
	opaque := chooseBackground(t, handler, token, aPicture(t, 20))
	if kind := mustCall(t, handler, http.MethodGet, opaque, nil, token, http.StatusOK).Header().Get("Content-Type"); kind != "image/jpeg" {
		t.Errorf("an opaque PNG is kept as %s", kind)
	}
	var seeThrough bytes.Buffer
	if err := png.Encode(&seeThrough, image.NewRGBA(image.Rect(0, 0, 8, 8))); err != nil {
		t.Fatal(err)
	}
	through := chooseBackground(t, handler, token, seeThrough.Bytes())
	if kind := mustCall(t, handler, http.MethodGet, through, nil, token, http.StatusOK).Header().Get("Content-Type"); kind != "image/png" {
		t.Errorf("a PNG that can be seen through is kept as %s", kind)
	}
}

/*
A background is its owner's alone: to anybody else its address does not exist,
and nothing between the server and its owner may keep it for another.
*/
func TestAChatBackgroundIsPrivateReplacedAndRemoved(t *testing.T) {
	handler, services := newTestAPIWithServices(t)
	token := completeSetup(t, handler)
	other := registerAndSignIn(t, handler, "amani")

	mustCall(t, handler, http.MethodPut, chatBackgroundPath, map[string]string{"image": ""}, "", http.StatusUnauthorized)
	first := chooseBackground(t, handler, token, aPicture(t, 20))

	served := mustCall(t, handler, http.MethodGet, first, nil, token, http.StatusOK)
	cache, vary := served.Header().Get("Cache-Control"), strings.Join(served.Header().Values("Vary"), ", ")
	if !strings.Contains(cache, "private") || !strings.Contains(cache, "immutable") ||
		!strings.Contains(vary, "Cookie") || !strings.Contains(vary, "Authorization") {
		t.Errorf("kept as %q, and for whoever has the same %q", cache, vary)
	}

	nobodys := mustCall(t, handler, http.MethodGet, chatBackgroundPath+"/0a1b2c", nil, token, http.StatusNotFound)
	for name, asker := range map[string]string{"somebody else": other, "nobody signed in": ""} {
		refused := mustCall(t, handler, http.MethodGet, first, nil, asker, http.StatusNotFound)
		if refused.Body.String() != nobodys.Body.String() {
			t.Errorf("%s is told %s, not what an address of nothing answers: %s", name, refused.Body, nobodys.Body)
		}
	}
	// Somebody with a picture of their own is still not given another's.
	chooseBackground(t, handler, other, aPicture(t, 30))
	mustCall(t, handler, http.MethodGet, first, nil, other, http.StatusNotFound)

	mustCall(t, handler, http.MethodPut, chatLookPath,
		map[string]any{"mine": "#4f46e5", "background": "picture"}, token, http.StatusOK)
	if got := readChatLook(t, handler, token); got["picture"] != first || got["background"] != "picture" {
		t.Errorf("the look is %v, want the picture at %s", got, first)
	}

	// The desktop client sends the picture as base64 in JSON, through Go.
	replaced := mustCall(t, handler, http.MethodPut, chatBackgroundPath,
		map[string]string{"image": base64.StdEncoding.EncodeToString(aPicture(t, 200))}, token, http.StatusOK)
	second, _ := decode(t, replaced)["url"].(string)
	if second == first {
		t.Fatal("a new picture kept the old address")
	}
	mustCall(t, handler, http.MethodGet, first, nil, token, http.StatusNotFound)
	mustCall(t, handler, http.MethodGet, second, nil, token, http.StatusOK)

	queued := func() (n int) {
		if err := services.pool.QueryRow(context.Background(),
			"SELECT count(*) FROM storage_deletions WHERE key LIKE 'backgrounds/%'").Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}
	if n := queued(); n != 1 {
		t.Errorf("%d files queued for deletion after one was replaced, want 1", n)
	}

	mustCall(t, handler, http.MethodDelete, chatBackgroundPath, nil, token, http.StatusNoContent)
	mustCall(t, handler, http.MethodGet, second, nil, token, http.StatusNotFound)
	if n := queued(); n != 2 {
		t.Errorf("%d files queued for deletion after one was removed, want 2", n)
	}
	got := readChatLook(t, handler, token)
	if got["picture"] != "" || got["background"] != "" || got["mine"] != "#4f46e5" {
		t.Errorf("after removing the picture the look is %v, want it plain and the colour kept", got)
	}
	mustCall(t, handler, http.MethodPut, chatLookPath, map[string]any{"background": "picture"}, token, http.StatusBadRequest)

	// Removing a picture that is not in use leaves the background as it is.
	chooseBackground(t, handler, token, aPicture(t, 20))
	mustCall(t, handler, http.MethodPut, chatLookPath, map[string]any{"background": "colour", "colour": "#fff"}, token, http.StatusOK)
	mustCall(t, handler, http.MethodDelete, chatBackgroundPath, nil, token, http.StatusNoContent)
	if got := readChatLook(t, handler, token)["background"]; got != "colour" {
		t.Errorf("removing a picture not in use made the background %q", got)
	}
}

func TestAWrongChatBackgroundLeavesTheOneBefore(t *testing.T) {
	handler := newTestAPI(t)
	token := completeSetup(t, handler)
	picture := aPicture(t, 20)
	kept := chooseBackground(t, handler, token, picture)

	var still bytes.Buffer
	if err := gif.Encode(&still, image.NewPaletted(image.Rect(0, 0, 4, 4), color.Palette{color.Black, color.White}), nil); err != nil {
		t.Fatal(err)
	}
	var photograph bytes.Buffer
	if err := jpeg.Encode(&photograph, image.NewRGBA(image.Rect(0, 0, 64, 64)), nil); err != nil {
		t.Fatal(err)
	}
	size := binary.BigEndian.AppendUint32(binary.BigEndian.AppendUint32(nil, 50_000), 50_000)
	huge := slices.Concat(picture[:8], pngChunk("IHDR", append(size, 8, 6, 0, 0, 0)), picture[afterPNGHeader:])
	moving := slices.Concat(picture[:afterPNGHeader], pngChunk("acTL", []byte{0, 0, 0, 2, 0, 0, 0, 0}), picture[afterPNGHeader:])
	tooLarge := bytes.Repeat([]byte{0x89}, 8<<20+1)

	for _, wrong := range []struct {
		name string
		body []byte
		want int
	}{
		{"not a picture", []byte("<svg onload=alert(1)>"), http.StatusUnsupportedMediaType},
		{"a GIF", still.Bytes(), http.StatusUnsupportedMediaType},
		{"one that moves", moving, http.StatusUnsupportedMediaType},
		{"one cut short", picture[:len(picture)/2], http.StatusUnsupportedMediaType},
		{"a JPEG cut short", photograph.Bytes()[:photograph.Len()/2], http.StatusUnsupportedMediaType},
		{"a WebP cut short", stillWebP(t)[:30], http.StatusUnsupportedMediaType},
		{"one claiming an impossible size", huge, http.StatusRequestEntityTooLarge},
		{"one of too many bytes", tooLarge, http.StatusRequestEntityTooLarge},
	} {
		if refused := putBackground(t, handler, token, wrong.body); refused.Code != wrong.want ||
			!strings.Contains(refused.Body.String(), "the picture") {
			t.Errorf("%s: status %d, want %d, body %s", wrong.name, refused.Code, wrong.want, refused.Body)
		}
	}
	mustCall(t, handler, http.MethodPut, chatBackgroundPath,
		map[string]string{"image": base64.StdEncoding.EncodeToString(append(tooLarge, make([]byte, 4096)...))},
		token, http.StatusRequestEntityTooLarge)
	mustCall(t, handler, http.MethodPut, chatBackgroundPath, map[string]string{"image": "%"}, token, http.StatusBadRequest)

	// The server's own limit for a file holds for what is sent, and for what is
	// kept, which drawing again can make larger.
	drawn := mustCall(t, handler, http.MethodGet, kept, nil, token, http.StatusOK).Body.Len()
	if drawn <= len(picture) {
		t.Fatalf("a picture of %d bytes is kept in %d, which shows nothing here", len(picture), drawn)
	}
	for _, limit := range []int{len(picture) - 1, len(picture)} {
		setSetting(t, handler, token, "files.max_file_bytes", strconv.Itoa(limit))
		if refused := putBackground(t, handler, token, picture); refused.Code != http.StatusRequestEntityTooLarge {
			t.Errorf("%d bytes kept in %d, where a file may have %d: status %d", len(picture), drawn, limit, refused.Code)
		}
	}

	mustCall(t, handler, http.MethodGet, kept, nil, token, http.StatusOK)
	if got := readChatLook(t, handler, token)["picture"]; got != kept {
		t.Errorf("after the refusals the picture is at %q, want %q", got, kept)
	}
}

// A background takes room like a file its owner sent, and is not listed as one.
func TestAChatBackgroundCountsAsStored(t *testing.T) {
	handler := newTestAPI(t)
	token := completeSetup(t, handler)
	url := chooseBackground(t, handler, token, aPicture(t, 20))
	size := int64(mustCall(t, handler, http.MethodGet, url, nil, token, http.StatusOK).Body.Len())

	page := readStorage(t, handler, token, "by=person")
	if len(page.Rows) != 1 || page.Rows[0].Bytes != size || page.Rows[0].Files != 0 || page.Used != size {
		t.Errorf("storage is %+v, want one person with %d bytes and no files", page, size)
	}
	if files := readStoredFiles(t, handler, token, "person="+accountID(t, handler, token)); len(files) != 0 {
		t.Errorf("the background is among the files: %+v", files)
	}

	roomID := makeRoom(t, handler, token, "general", "public")
	uploadedIDOf(t, handler, token, roomID, "notes.png", fileOf(t, 900))
	page = readStorage(t, handler, token, "by=person")
	if len(page.Rows) != 1 || page.Rows[0].Bytes != size+900 || page.Rows[0].Files != 1 || page.Used != size+900 {
		t.Errorf("with a file of 900 bytes storage is %+v", page)
	}

	busy := image.NewRGBA(image.Rect(0, 0, 200, 200))
	for i := range busy.Pix {
		busy.Pix[i] = uint8(i * i >> 3)
	}
	var noisy bytes.Buffer
	if err := jpeg.Encode(&noisy, busy, nil); err != nil {
		t.Fatal(err)
	}
	for _, limit := range []string{"files.quota_per_person_bytes", "limits.max_storage_bytes"} {
		setSetting(t, handler, token, limit, "1000")
		if got := uploadFile(t, handler, token, roomID, "more.png", fileOf(t, 100)).Code; got != http.StatusInsufficientStorage {
			t.Errorf("%s: a file past it, with the background, answered %d, want 507", limit, got)
		}
		// One of the same size takes the place of the last, so no more room.
		url = chooseBackground(t, handler, token, aPicture(t, 20))
		if got := putBackground(t, handler, token, noisy.Bytes()).Code; got != http.StatusInsufficientStorage {
			t.Errorf("%s: a larger background answered %d, want 507", limit, got)
		}
		mustCall(t, handler, http.MethodGet, url, nil, token, http.StatusOK)
		setSetting(t, handler, token, limit, "0")
	}
}

// stillWebP is a WebP image of one pixel, which nothing here can write.
func stillWebP(t *testing.T) []byte {
	t.Helper()
	data, err := base64.StdEncoding.DecodeString("UklGRhoAAABXRUJQVlA4TA0AAAAvAAAAEAcQERGIiP4HAA==")
	if err != nil {
		t.Fatal(err)
	}
	return data
}

func TestAChatBackgroundWithinTheLimitsIsAccepted(t *testing.T) {
	handler := newTestAPI(t)
	token := completeSetup(t, handler)
	chooseBackground(t, handler, token, stillWebP(t))

	// A picture still reads with something after its end.
	largest := append(aPicture(t, 20), make([]byte, 8<<20)...)[:8<<20]
	chooseBackground(t, handler, token, largest)
	mustCall(t, handler, http.MethodPut, chatBackgroundPath,
		map[string]string{"image": base64.StdEncoding.EncodeToString(largest)}, token, http.StatusOK)
}

// storedUnder counts the files a test's store holds under a prefix.
func storedUnder(t *testing.T, prefix string) (n int) {
	t.Helper()
	err := filepath.WalkDir(filepath.Dir(t.TempDir()), func(path string, entry fs.DirEntry, err error) error {
		if err == nil && !entry.IsDir() && filepath.Ext(path) != ".meta" &&
			strings.Contains(filepath.ToSlash(path), "/"+prefix+"/") {
			n++
		}
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	return n
}

// A picture that was stored and could not be recorded is not left behind.
func TestAPictureThatIsNotRecordedIsRemoved(t *testing.T) {
	handler, services := newTestAPIWithServices(t)
	token := completeSetup(t, handler)
	run := func(statement string) {
		if _, err := services.pool.Exec(context.Background(), statement); err != nil {
			t.Fatal(err)
		}
	}
	chooseBackground(t, handler, token, aPicture(t, 20))
	putAvatar(t, handler, token, aPicture(t, 20))
	if storedUnder(t, "backgrounds") != 1 || storedUnder(t, "avatars") != 1 {
		t.Fatal("the pictures are not where this test looks for them")
	}

	run("ALTER TABLE users ADD CONSTRAINT no_new_pictures CHECK (avatar_key = '' AND chat_background_key IS NULL) NOT VALID")
	defer run("ALTER TABLE users DROP CONSTRAINT no_new_pictures")
	for name, refused := range map[string]*httptest.ResponseRecorder{
		"backgrounds": putBackground(t, handler, token, aPicture(t, 90)),
		"avatars":     putAvatar(t, handler, token, aPicture(t, 90)),
	} {
		if refused.Code != http.StatusInternalServerError {
			t.Errorf("%s: a picture that was not recorded answered %d", name, refused.Code)
		}
		if n := storedUnder(t, name); n != 1 {
			t.Errorf("%s: %d files are stored, want only the one recorded", name, n)
		}
	}
}

// Of two sent at once one is kept, whole, and the other goes.
func TestTwoChatBackgroundsAtOnce(t *testing.T) {
	handler, services := newTestAPIWithServices(t)
	token := completeSetup(t, handler)

	pictures := [][]byte{aPicture(t, 20), aPicture(t, 200)}
	answers := make([]*httptest.ResponseRecorder, len(pictures))
	var sending sync.WaitGroup
	for i, picture := range pictures {
		sending.Go(func() { answers[i] = putBackground(t, handler, token, picture) })
	}
	sending.Wait()

	kept, _ := readChatLook(t, handler, token)["picture"].(string)
	served := 0
	for _, answer := range answers {
		if answer.Code != http.StatusOK {
			t.Fatalf("one of two sent at once answered %d: %s", answer.Code, answer.Body)
		}
		url, _ := decode(t, answer)["url"].(string)
		if call(t, handler, http.MethodGet, url, nil, token).Code == http.StatusOK && url == kept {
			served++
		}
	}
	var queued int
	if err := services.pool.QueryRow(context.Background(),
		"SELECT count(*) FROM storage_deletions WHERE key LIKE 'backgrounds/%'").Scan(&queued); err != nil {
		t.Fatal(err)
	}
	if served != 1 || queued != 1 {
		t.Errorf("%d are served and %d queued for removal, want one of each", served, queued)
	}
}
