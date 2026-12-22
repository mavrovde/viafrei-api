package features

import (
	"cmp"
	"context"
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

// SideRead is one of the reads SideBySide runs: its name, for the log of its
// panic, and the read, which keeps what it answers itself.
type SideRead struct {
	Name string
	Read func(ctx context.Context) error
}

// SideBySide runs reads that ask nothing of each other's answers at the same
// time, at most atOnce of them (Settings.ReadsAtOnce; 0 all), so an answer
// waits for its slowest read and none queues for its admission permit behind
// the one before it. The error is the first in the reads' order, the one they
// gave read one after another. A read that fails cancels the reads after it,
// whose answers nobody needs then, but none before it: a failure of those
// would be the answer's, so they run to their end. A read whose request has
// ended begins nothing. A read's panic is raised
// again on the caller's goroutine once every read has ended (partPanics).
func SideBySide(ctx context.Context, log *slog.Logger, answer string, atOnce int, reads ...SideRead) error {
	if atOnce <= 0 || atOnce > len(reads) {
		atOnce = len(reads)
	}
	slots, errs := make(chan struct{}, atOnce), make([]error, len(reads))
	cancels, runs := make([]context.CancelFunc, len(reads)), make([]func(), len(reads))
	for i, r := range reads {
		rctx, cancel := context.WithCancel(ctx)
		defer cancel()
		cancels[i] = cancel
		runs[i] = func() {
			read := false
			defer func() {
				if !read {
					for _, cancel := range cancels[i+1:] {
						cancel()
					}
				}
			}()
			select {
			case slots <- struct{}{}:
			case <-rctx.Done():
				errs[i] = rctx.Err()
				return
			}
			defer func() { <-slots }()
			// The turn and the end may come together: select picks either.
			if errs[i] = rctx.Err(); errs[i] != nil {
				return
			}
			errs[i] = r.Read(rctx)
			read = errs[i] == nil
		}
	}
	panics := partPanics{log: log, answer: answer}
	var wg sync.WaitGroup
	for i, r := range reads {
		panics.do(&wg, r.Name, runs[i])
	}
	wg.Wait()
	panics.raise()
	return cmp.Or(errs...)
}
