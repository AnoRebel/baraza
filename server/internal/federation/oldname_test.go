package federation

import (
	"errors"
	"testing"
)

func TestOldProtocolRejected(t *testing.T) {
	if Version1 != "baraza/1" {
		t.Fatalf("Version1 = %q", Version1)
	}
	if _, err := Negotiate([]string{"baraza/1"}, []string{"tdc/1"}); !errors.Is(err, ErrNoCommonVersion) {
		t.Fatalf("err = %v, want ErrNoCommonVersion", err)
	}
}
