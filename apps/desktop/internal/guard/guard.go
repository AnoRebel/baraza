/*
Package guard keeps a panic in background work from closing the application.

Wails recovers what the interface calls. Nothing recovers a goroutine of our
own, where one thing the server or the desktop sent that cannot be handled would
take every window with it.
*/
package guard

import (
	"fmt"
	"log"
	"runtime"
	"runtime/debug"
)

/*
Run does some work and reports whether it ended by itself, rather than by a
panic, which is logged under the work's name and goes no further.

For one item or one pass, never a loop itself: what comes after is still done.

What a panic says is logged only where the runtime said it. Any other may hold
what was being worked on, a message or a session; its type, and the stack, still
say where to look.
*/
func Run(work string, do func()) (done bool) {
	defer func() {
		recovered := recover()
		if recovered == nil {
			return
		}
		said := fmt.Sprintf("%T", recovered)
		if fault, ours := recovered.(runtime.Error); ours {
			said = fault.Error()
		}
		log.Printf("baraza: %s panicked: %s\n%s", work, said, debug.Stack())
	}()
	do()
	return true
}
