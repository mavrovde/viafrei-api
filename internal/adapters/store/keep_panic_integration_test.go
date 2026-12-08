//go:build integration

package store_test

import (
	"context"
	"log/slog"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

// A read that panics in the background road read (KeepRoads) fails that
// step, logged at error with its stack: the loop's goroutine is no
// request's, and the panic would end the process there. The next step
// reads again and holds the road Länder.
func TestARoadReadThatPanicsInTheBackgroundIsLoggedAndReadAgain(t *testing.T) {
	logs := &lockedBuffer{}
	st := openStore(t, bounded(t)).WithLogger(slog.New(slog.NewJSONHandler(logs, nil))).WithRoadSnapshot(200*time.Millisecond, time.Minute)
	var calls atomic.Int32
	st.HoldJunctionRead(func() {
		if calls.Add(1) == 1 {
			panic("index out of range [2] with length 0")
		}
	})
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { st.KeepRoads(ctx); close(done) }()
	defer func() { cancel(); <-done }()
	deadline := time.Now().Add(20 * time.Second)
	for !st.RoadLandsHeld() {
		if time.Now().After(deadline) {
			t.Fatalf("the road Länder not held after the panic; log %s", logs.String())
		}
		time.Sleep(50 * time.Millisecond)
	}
	l := logs.String()
	if !strings.Contains(l, `"level":"ERROR","msg":"store: the background road shape read failed`) || !strings.Contains(l, `"panic":"index out of range [2] with length 0"`) || !strings.Contains(l, `"stack":"goroutine`) {
		t.Fatalf("the panic is not logged at error with its stack: %s", l)
	}
}
