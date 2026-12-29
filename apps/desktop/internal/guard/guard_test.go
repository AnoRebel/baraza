package guard

import (
	"bytes"
	"log"
	"strings"
	"testing"
)

// A panic is logged with where it was, and without what it said: that may be a
// message or a session.
func TestAPanicIsLoggedAndGoesNoFurther(t *testing.T) {
	var out bytes.Buffer
	before := log.Writer()
	log.SetOutput(&out)
	defer log.SetOutput(before)

	if !Run("good work", func() {}) || out.Len() > 0 {
		t.Fatalf("work that went well was reported otherwise: %q", out.String())
	}
	var none []int
	if Run("counting", func() { _ = none[out.Len()] }) || Run("reading", func() { panic("habari za siri") }) {
		t.Fatal("work that panicked was reported as done")
	}
	for _, want := range []string{"counting", "index out of range", "reading panicked: string", "guard_test.go"} {
		if !strings.Contains(out.String(), want) {
			t.Errorf("the log does not say %q: %s", want, out.String())
		}
	}
	if strings.Contains(out.String(), "siri") {
		t.Errorf("the log holds what the panic said: %s", out.String())
	}
}
