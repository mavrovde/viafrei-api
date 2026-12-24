package store

import (
	"context"
	"errors"
	"log/slog"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

// A snapshot read that panics ends as its failure: the panic as a
// ReadPanic (itself when a read raised one, else with the stack where it
// was taken), the flight cleared, and the next refresh reads and holds.
func TestASnapshotReadThatPanicsFailsAndTheNextReads(t *testing.T) {
	raised := &ReadPanic{Value: "read", Stack: []byte("store.go:1")}
	for name, p := range map[string]any{"a bare value": "index out of range [2] with length 0", "a read's": raised} {
		r := &snapshot[int]{ttl: time.Minute, staleFor: time.Minute}
		err := r.refresh(context.Background(), time.Now, func(context.Context) ([]int, error) { panic(p) })
		rp, ok := errors.AsType[*ReadPanic](err)
		if !ok || len(rp.Stack) == 0 || (p == raised) != (rp == raised) || r.flight != nil {
			t.Fatalf("%s: %v, flight %v", name, err, r.flight)
		}
		if err := r.refresh(context.Background(), time.Now, func(context.Context) ([]int, error) { return []int{7}, nil }); err != nil || len(r.items) != 1 {
			t.Fatalf("%s: the next refresh %v %v", name, r.items, err)
		}
	}
}

// On a request's goroutine the panic is raised again, where the handler's
// recovery answers it (ERR-008), and the flight is cleared.
func TestASnapshotReadThatPanicsOnARequestPanicsThere(t *testing.T) {
	r := &snapshot[int]{ttl: time.Minute, staleFor: time.Minute}
	func() {
		defer func() {
			if rp, ok := recover().(*ReadPanic); !ok || rp.Value != "read" {
				t.Fatalf("raised %v, want the read's panic", rp)
			}
		}()
		_, _ = r.get(context.Background(), time.Now, func(context.Context) ([]int, error) { panic("read") })
		t.Fatal("no panic raised")
	}()
	if got, err := r.get(context.Background(), time.Now, func(context.Context) ([]int, error) { return []int{7}, nil }); err != nil || len(got) != 1 {
		t.Fatalf("after the panic: %v %v", got, err)
	}
}

// A background loop's step that panics (KeepRegister, KeepRoads,
// KeepFeeding) fails that step, logged at error with its stack; the loop
// goes on and steps again.
func TestABackgroundStepThatPanicsIsLoggedAndTheLoopGoesOn(t *testing.T) {
	var buf syncBuffer
	r := &snapshot[int]{ttl: 5 * time.Millisecond, staleFor: time.Second}
	ctx, cancel := context.WithCancel(context.Background())
	var steps atomic.Int32
	done := make(chan struct{})
	go func() {
		r.keep(ctx, func(context.Context) error {
			if steps.Add(1) == 1 {
				panic("index out of range [2] with length 0")
			}
			cancel()
			return nil
		}, slog.New(slog.NewTextHandler(&buf, nil)), "the background read failed")
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("the loop did not step again after the panic")
	}
	l := buf.String()
	if steps.Load() != 2 || !strings.Contains(l, `level=ERROR msg="the background read failed" panic="index out of range [2] with length 0" stack="goroutine`) {
		t.Fatalf("%d steps, log %q", steps.Load(), l)
	}
}

// A background loop whose context ends during a step takes no other step,
// also when the next tick is due by then.
func TestABackgroundLoopThatIsEndedStepsNoMore(t *testing.T) {
	const ttl = time.Millisecond
	r := &snapshot[int]{ttl: ttl, staleFor: time.Second}
	for range 20 {
		ctx, cancel := context.WithCancel(context.Background())
		steps := 0
		r.keep(ctx, func(context.Context) error {
			steps++
			cancel()
			time.Sleep(2 * ttl)
			return nil
		}, slog.New(slog.DiscardHandler), "the background read failed")
		if steps != 1 {
			t.Fatalf("%d steps, want the one the end came in", steps)
		}
	}
}

// A read's panic tells its value and the stack of the read's goroutine:
// how the features' part reads log it and raise it again unchanged, as a
// panic that carries its stack (features.partPanics).
func TestAReadPanicTellsItsValueAndStack(t *testing.T) {
	var p interface {
		PanicValue() any
		StackOf() []byte
	} = &ReadPanic{Value: "read", Stack: []byte("store.go:1")}
	if p.PanicValue() != "read" || string(p.StackOf()) != "store.go:1" {
		t.Fatalf("%v %s", p.PanicValue(), p.StackOf())
	}
}
