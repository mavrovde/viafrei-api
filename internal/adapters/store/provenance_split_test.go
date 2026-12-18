package store

import (
	"context"
	"fmt"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/mavrovde/viafrei-api/internal/testkit/req"
)

// The stale bound is three of the register's cadence, else of the data
// status's, and none without either, as sourceCTE states it.
func TestTheStaleBoundIsThreeOfTheFirstCadence(t *testing.T) {
	req.Covers(t, "ENV-003")
	sixty, ninety := int64(60), int64(90)
	for _, c := range []struct {
		register, status *int64
		want             int64
		none             bool
	}{
		{&sixty, &ninety, 180, false},
		{nil, &ninety, 270, false},
		{&sixty, nil, 180, false},
		{nil, nil, 0, true},
	} {
		got := staleAfter(c.register, c.status)
		if (got == nil) != c.none || got != nil && *got != c.want {
			t.Errorf("staleAfter(%v, %v) = %v, want %d (none %v)", c.register, c.status, got, c.want, c.none)
		}
	}
}

// A language's snapshot is made on its first ask and answers every later
// ask, with the store's renewal and bound; the languages asked are what the
// keeper renews.
func TestALanguagesSnapshotIsMadeOnce(t *testing.T) {
	req.Covers(t, "ENV-003")
	p := provenanceSnapshots{ttl: 3, staleFor: 5}
	de := p.of("de")
	if p.of("de") != de || p.of("en") == de || de.ttl != 3 || de.staleFor != 5 {
		t.Fatalf("snapshots %+v", p.byLang)
	}
	if asked := p.asked(); len(asked) != 2 || asked["de"] != de {
		t.Fatalf("asked %+v", asked)
	}
}

// With the one statement there is nothing to keep: KeepProvenance returns
// at once; with no language asked, a renewal reads nothing.
func TestKeepProvenanceWithoutTheSplitReturns(t *testing.T) {
	req.Covers(t, "ENV-003")
	done := make(chan struct{})
	go func() { (&Store{nowFn: time.Now}).KeepProvenance(context.Background()); close(done) }()
	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("KeepProvenance without a snapshot did not return")
	}
	if err := (&Store{nowFn: time.Now}).renewProvenance(context.Background()); err != nil {
		t.Fatal(err)
	}
}

// A renewal's probe is read once and taken by its later languages; no
// shared probe (a request's read) holds none and keeps none. The read that
// takes it is TestTheRegisterAndTheAttributionKeepTheirPlansOnTheStatusConnection
// (one probe a renewal of two languages, counted on the database); here
// the languages of one renewal, read side by side, take the one probe the
// first read kept, and a read with no shared probe always reads its own.
func TestARenewalsProbeIsSharedByItsLanguages(t *testing.T) {
	req.Covers(t, "ENV-003")
	var reads atomic.Int32
	probeOf := func(shared *staticProbe) string {
		v, ok := shared.get()
		if !ok {
			v = fmt.Sprintf("probe-%d", reads.Add(1))
			shared.set(v)
		}
		return v
	}
	renewal := &staticProbe{}
	got := make([]string, 6)
	var wg sync.WaitGroup
	first := probeOf(renewal)
	for i := range got {
		wg.Go(func() { got[i] = probeOf(renewal) })
	}
	wg.Wait()
	for _, v := range got {
		if v != first {
			t.Fatalf("a language of the renewal probed %q, want the renewal's %q", v, first)
		}
	}
	if a, b := probeOf(nil), probeOf(nil); a == b || reads.Load() != 3 {
		t.Fatalf("reads with no shared probe share one: %d probes read", reads.Load())
	}
}
