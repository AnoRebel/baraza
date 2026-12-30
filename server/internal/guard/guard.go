/*
Package guard keeps a panic in background work from ending the server.

A request that panics is recovered by the HTTP layer. Nothing recovers a
goroutine of the server's own, where one row or one answer from elsewhere that
cannot be handled would take down everybody's server.
*/
package guard

import (
	"fmt"
	"log/slog"
	"runtime"
	"runtime/debug"
)

/*
Run does some work and reports whether it ended by itself, rather than by a
panic, which is logged under the work's name and goes no further.

For one pass of a loop, or one item, never the loop itself: what comes after is
still done. Whoever calls it says what a failure means there, as for an error.

What a panic says is logged only where the runtime said it. Any other may hold
what was being worked on, a message or a token; its type, and the stack, still
say where to look.
*/
func Run(log *slog.Logger, work string, do func()) (done bool) {
	defer func() {
		recovered := recover()
		if recovered == nil {
			return
		}
		said := fmt.Sprintf("%T", recovered)
		if fault, ours := recovered.(runtime.Error); ours {
			said = fault.Error()
		}
		log.Error("background work panicked",
			"work", work, "panic", said, "stack", string(debug.Stack()))
	}()
	do()
	return true
}
