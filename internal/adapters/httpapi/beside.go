package httpapi

import (
	"runtime/debug"

	"github.com/mavrovde/viafrei-api/internal/app/features"
)

// beside runs fn on a goroutine of its own, beside what its caller reads
// next, and returns what waits for its end. A panic of fn would end the
// process there, outside the request's recovery (recoverPanics): it is
// raised again by the wait, on the caller's goroutine, with the stack it
// was raised with (features.PartPanic; a read's panic carries its own).
func beside(fn func()) (wait func()) {
	done := make(chan any, 1)
	go func() {
		defer func() {
			v := recover()
			if v != nil {
				if _, stacked := v.(interface{ StackOf() []byte }); !stacked {
					v = &features.PartPanic{Value: v, Stack: debug.Stack()}
				}
			}
			done <- v
		}()
		fn()
	}()
	return func() {
		if v := <-done; v != nil {
			panic(v)
		}
	}
}
