package notify

import (
	"slices"
	"testing"
)

// Linux has no box to type in through this service, and has the button instead.
func TestLinuxHasAButtonInPlaceOfTheBox(t *testing.T) {
	fake := &fakePlatform{allowed: true}
	notifier := New(replyAsButton{fake})
	_ = notifier.Show("amina", "Karibu", KindMessage, about)
	var titles []string
	for _, action := range fake.categories[string(KindMessage)].Actions {
		titles = append(titles, action.Title)
	}
	if !slices.Equal(titles, []string{"Reply", "Mark as read"}) {
		t.Errorf("a message offers %q", titles)
	}
}
