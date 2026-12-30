package guard

import (
	"bytes"
	"log/slog"
	"strings"
	"testing"
)

func TestAPanicIsLoggedAndGoesNoFurther(t *testing.T) {
	var out bytes.Buffer
	log := slog.New(slog.NewTextHandler(&out, nil))

	if !Run(log, "good work", func() {}) || out.Len() > 0 {
		t.Fatalf("work that went well was reported otherwise: %q", out.String())
	}

	var none []int
	if Run(log, "counting", func() { _ = none[len(out.String())] }) {
		t.Fatal("work that panicked was reported as done")
	}
	for _, want := range []string{"counting", "index out of range", "guard_test.go"} {
		if !strings.Contains(out.String(), want) {
			t.Errorf("the log does not say %q: %s", want, out.String())
		}
	}
}

// What somebody wrote can be in the value of a panic, and a log is no place for it.
func TestAPanicsOwnWordsAreNotLogged(t *testing.T) {
	var out bytes.Buffer
	log := slog.New(slog.NewTextHandler(&out, nil))

	Run(log, "reading a message", func() { panic("cannot read: habari za siri") })
	if strings.Contains(out.String(), "siri") {
		t.Errorf("the log holds what was in the message: %s", out.String())
	}
	if !strings.Contains(out.String(), "string") || !strings.Contains(out.String(), "guard_test.go") {
		t.Errorf("the log says too little to find the fault: %s", out.String())
	}
}
