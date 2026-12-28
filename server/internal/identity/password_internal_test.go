package identity

import (
	"testing"
	"time"
)

// Only so many passwords are checked together, each of them needing memory of
// its own: the next waits for one to finish.
func TestAPasswordWaitsItsTurnToBeChecked(t *testing.T) {
	for range cap(checking) {
		checking <- struct{}{}
	}
	done := make(chan bool, 1)
	go func() {
		match, _ := VerifyPassword("anything", dummyPasswordHash)
		done <- match
	}()
	select {
	case <-done:
		t.Error("one more was checked while all the places were taken")
	case <-time.After(200 * time.Millisecond):
	}
	for range cap(checking) {
		<-checking
	}
	select {
	case <-done:
	case <-time.After(10 * time.Second):
		t.Error("it was never checked")
	}
}
