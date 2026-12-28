package notify

import (
	"encoding/base64"
	"encoding/json"
	"encoding/xml"
	"sort"
	"strings"

	"github.com/wailsapp/wails/v3/pkg/services/notifications"
)

/*
sizeLimit is how much a whole notification may take, in bytes.

Windows' own: "the entire XML notification content cannot exceed 5 KB", which
its push service counts as 5000 bytes. The other systems have none so small, and
show less of a long message than fits in this.
https://learn.microsoft.com/en-us/windows/apps/develop/notifications/app-notifications/app-notifications-headers
*/
const sizeLimit = 5000

// What Wails writes around the words of a notification, and of a button, with
// a little to spare.
const (
	frameSize  = 700
	buttonSize = 130
)

/*
sizeOf is what a notification takes on Windows, where Wails writes the whole of
it once for being pressed, and again for every button.
*/
func sizeOf(options notifications.NotificationOptions, words []string) int {
	raw, _ := json.Marshal(options)
	// Beside it is the name of the action, none of them longer than this.
	carried := base64.StdEncoding.EncodedLen(len(raw) + len(`{"action":"DEFAULT_ACTION","payload":}`))

	size := frameSize + carried + escapedSize(options.Title) + escapedSize(options.Body) + 2*escapedSize(options.ThreadID)
	for _, word := range words {
		size += buttonSize + carried + escapedSize(word)
	}
	return size
}

func escapedSize(text string) int {
	var size counter
	_ = xml.EscapeText(&size, []byte(text))
	return int(size)
}

type counter int

func (c *counter) Write(p []byte) (int, error) {
	*c += counter(len(p))
	return len(p), nil
}

// fit cuts the message, and then the title, to what there is room for.
func fit(options *notifications.NotificationOptions, words []string) {
	for _, text := range []*string{&options.Body, &options.Title} {
		if sizeOf(*options, words) <= sizeLimit {
			return
		}
		whole := []rune(*text)
		// The first length that is too long.
		over := sort.Search(len(whole), func(length int) bool {
			*text = cut(whole, length)
			return sizeOf(*options, words) > sizeLimit
		})
		*text = cut(whole, max(over-1, 0))
	}
}

// cut shortens a message, saying that it did.
func cut(whole []rune, length int) string {
	return strings.TrimSpace(string(whole[:length])) + "…"
}
