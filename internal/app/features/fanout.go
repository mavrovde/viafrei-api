package features

import (
	"fmt"
	"log/slog"
	"runtime/debug"
	"sync"
)

// partPanics carries the panic of an answer's part read on a goroutine of
// its own back to the request's goroutine (ERR-008): left on the part's
// goroutine, outside the handler's recovery, a panic ends the process. Each
// part's panic is logged at error with its stack as it is taken; one of
// them is raised again.
type partPanics struct {
	log      *slog.Logger
	answer   string
	mu       sync.Mutex
	panicked any
}

// PartPanic is a part's panic that does not carry its stack (a read's
// panic does: store.ReadPanic), with the stack of the part's goroutine.
type PartPanic struct {
	Value any
	Stack []byte
}

func (p *PartPanic) Error() string { return fmt.Sprintf("%v\n\n%s", p.Value, p.Stack) }

// PanicValue is the value the part panicked with.
func (p *PartPanic) PanicValue() any { return p.Value }

// StackOf is the stack of the part's goroutine.
func (p *PartPanic) StackOf() []byte { return p.Stack }

// stacked is a panic that carries its value and the stack it was raised
// with (store.ReadPanic, PartPanic).
type stacked interface {
	PanicValue() any
	StackOf() []byte
}

// do runs fn on a goroutine of wg, taking its panic.
func (p *partPanics) do(wg *sync.WaitGroup, part string, fn func()) {
	wg.Go(func() {
		defer func() {
			if v := recover(); v != nil {
				s, ok := v.(stacked)
				if !ok {
					s = &PartPanic{Value: v, Stack: debug.Stack()}
				}
				p.log.Error("panic in a part read", "answer", p.answer, "part", part, "panic", s.PanicValue(), "stack", string(s.StackOf()))
				p.mu.Lock()
				p.panicked = s
				p.mu.Unlock()
			}
		}()
		fn()
	})
}

// raise panics again, on the caller's goroutine, with a part's panic (the
// last taken, when several panicked: each is logged); it is called once
// every part has ended (after wg.Wait).
func (p *partPanics) raise() {
	if p.panicked != nil {
		panic(p.panicked)
	}
}
