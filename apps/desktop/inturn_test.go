package main

import (
	"testing"
	"time"

	"github.com/AnoRebel/baraza/apps/desktop/internal/api"
	"github.com/AnoRebel/baraza/apps/desktop/internal/notify"
	"github.com/wailsapp/wails/v3/pkg/services/notifications"
)

// A desktop whose notification service has stopped answering.
type stuckPlatform struct {
	noPlatform
	let  chan struct{}
	done chan string
}

func (stuckPlatform) CheckNotificationAuthorization() (bool, error) { return true, nil }

func (p stuckPlatform) SendNotification(options notifications.NotificationOptions) error {
	<-p.let
	p.done <- "shown " + options.Title
	return nil
}

func (p stuckPlatform) RemoveDeliveredNotification(string) error {
	<-p.let
	p.done <- "taken down"
	return nil
}

/*
What a server sends is read one thing after another, so showing any of it must
not wait for the desktop. It is still done in the order it came: a call that has
ended is not left ringing.
*/
func TestNotificationsHoldNothingUp(t *testing.T) {
	platform := stuckPlatform{let: make(chan struct{}), done: make(chan string, 9)}
	banners := bannersFor(notify.New(platform))
	target := api.Target{Server: "s", Room: "r", Call: "c"}

	asked := make(chan struct{})
	go func() {
		defer close(asked)
		_ = banners.Show("one", "", api.KindPlain, target)
		_ = banners.Withdraw(target)
		_ = banners.Show("two", "", api.KindPlain, target)
		banners.takeDown("s", "")
	}()
	select {
	case <-asked:
	case <-time.After(5 * time.Second):
		t.Fatal("whoever asked is kept waiting")
	}

	close(platform.let)
	for _, want := range []string{"shown one", "taken down", "shown two", "taken down"} {
		select {
		case got := <-platform.done:
			if got != want {
				t.Errorf("it was %q, want %q", got, want)
			}
		case <-time.After(5 * time.Second):
			t.Fatalf("%q was not done", want)
		}
	}
}
