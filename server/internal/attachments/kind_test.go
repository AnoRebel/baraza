package attachments_test

import (
	"bytes"
	"os"
	"testing"

	"github.com/AnoRebel/baraza/server/internal/attachments"
)

// TestGroups checks that every kind lands in the group the panel files it
// under, and that a file's group follows the kind its message shows.
func TestGroups(t *testing.T) {
	for kind, group := range map[string]attachments.Group{
		"image":    "photos",
		"video":    "videos",
		"audio":    "audio",
		"pdf":      "documents",
		"document": "documents",
		"markdown": "documents",
		"text":     "documents",
		"code":     "documents",
		"archive":  "other",
		"file":     "other",
		"":         "other",
	} {
		if got := attachments.GroupOf(kind); got != group {
			t.Errorf("GroupOf(%q) = %q, want %q", kind, got, group)
		}
	}

	for _, tc := range []struct {
		contentType, filename string
		kind                  string
		group                 attachments.Group
	}{
		// Served as a download, so a file rather than a photo.
		{"image/svg+xml", "a.svg", "file", "other"},
		// A zip is tested for before an office document, so this is an archive.
		{"application/zip", "a.docx", "archive", "other"},
		{"image/png", "a.png", "image", "photos"},
		{"text/plain", "a.go", "code", "documents"},
	} {
		kind := attachments.Kind(tc.contentType, tc.filename)
		if kind != tc.kind {
			t.Errorf("Kind(%q, %q) = %q, want %q", tc.contentType, tc.filename, kind, tc.kind)
		}
		if got := attachments.GroupOf(kind); got != tc.group {
			t.Errorf("group of %q named %q = %q, want %q", tc.contentType, tc.filename, got, tc.group)
		}
	}
}

// TestAWebMWithoutAPictureIsAudio uses two files made with ffmpeg 7:
//
//	ffmpeg -f lavfi -i sine=frequency=440:duration=0.3 -c:a libopus -b:a 16k voice.webm
//	ffmpeg -f lavfi -i testsrc=size=64x64:rate=5:duration=0.3 \
//	  -f lavfi -i sine=frequency=440:duration=0.3 \
//	  -c:v libvpx -b:v 20k -c:a libopus -b:a 16k -shortest video.webm
func TestAWebMWithoutAPictureIsAudio(t *testing.T) {
	read := func(name string) []byte {
		data, err := os.ReadFile("testdata/" + name)
		if err != nil {
			t.Fatal(err)
		}
		return data
	}

	if got := attachments.DetectType(read("voice.webm")); got != "audio/webm" {
		t.Errorf("Opus only: %q, want audio/webm", got)
	}
	if got := attachments.DetectType(read("video.webm")); got != "video/webm" {
		t.Errorf("VP8 with Opus: %q, want video/webm", got)
	}

	// Text that merely contains a codec name is not a codec element, so a
	// video cannot be moved to audio, nor a picture hidden, by a title.
	voice := read("voice.webm")
	forged := append(append([]byte{}, voice...), []byte("V_VP8")...)
	if got := attachments.DetectType(forged); got != "audio/webm" {
		t.Errorf("stray text after the tracks changed the answer: %q", got)
	}
	// An audio codec named only in free text is not a codec element, so with
	// the element's own marker broken the file has no readable tracks.
	broken := bytes.Replace(voice, []byte{0x86, 0x86, 'A', '_'}, []byte{0x00, 0x86, 'A', '_'}, 1)
	if got := attachments.DetectType(broken); got != "video/webm" {
		t.Errorf("A_OPUS outside a codec element: %q, want video/webm", got)
	}
	// A track list that starts past the window cannot be read, so it stays video.
	padded := append(append([]byte{}, voice[:0x100]...), make([]byte, 4096)...)
	padded = append(padded, voice[0x100:]...)
	// Callers read only the first 3072 bytes.
	if got := attachments.DetectType(padded[:3072]); got != "video/webm" {
		t.Errorf("tracks past the window: %q, want video/webm", got)
	}
}
