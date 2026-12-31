package store

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/mavrovde/viafrei-api/internal/domain/provenance"
)

// rulingsOf holds what the source rules say of the families under probe.
func rulingsOf(s *Store, now time.Time, probe string, of map[string]string) {
	s.WithFamilyRulings(true)
	s.rulingsKept.entries["public"] = &keptEntry[keptValue[keptRulings]]{key: "public", asked: now, at: now, has: true,
		value: keptValue[keptRulings]{at: now, v: keptRulings{probe: probe, setting: "kept", of: of}}}
}

// The rows rest on what the source rules say of their own families: rules
// written again to the same end every request from what is held, a family
// ruled otherwise is read again, and one not decided rests on the probe.
func TestHeldRowsRestOnTheRulingsOfTheirFamilies(t *testing.T) {
	now := time.Unix(1797507500, 0)
	for name, c := range map[string]struct {
		before, after map[string]string
		same          bool
	}{
		"written again":            {map[string]string{"a": "r", "b": "h"}, map[string]string{"a": "r", "b": "h"}, true},
		"another family's changed": {map[string]string{"a": "r", "b": "h"}, map[string]string{"a": "r", "b": "c"}, true},
		"its own changed":          {map[string]string{"a": "r"}, map[string]string{"a": "h"}, false},
		"it is not decided":        {map[string]string{"b": "r"}, map[string]string{"b": "r"}, false},
	} {
		t.Run(name, func(t *testing.T) {
			s, _ := placeStore(&now, 10, 1<<20)
			ask, reads := asker(t, s)
			q := placeAsk{name: "q", families: []string{"a"}, now: now}
			rulingsOf(s, now, "probe", c.before)
			ask(placeVersions(nil), q)
			s.refs.see("moved", now.Add(time.Second), now.Add(time.Second))
			rulingsOf(s, now, "moved", c.after)
			ask(placeVersions(nil), q)
			if want := map[bool]int{true: 1, false: 2}[c.same]; *reads != want {
				t.Errorf("%d reads, want %d", *reads, want)
			}
		})
	}
}

// A read whose rows state when each of its families was last read ends with
// any check of one.
func TestACheckedReadEndsWithAnyCheckOfItsFamilies(t *testing.T) {
	now := time.Unix(1797507500, 0)
	s, _ := placeStore(&now, 10, 1<<20)
	ask, reads := asker(t, s)
	q := placeAsk{name: "q", families: []string{"a", "d"}, now: now, checked: true}
	ask(placeVersions(nil), q)
	ask(placeVersions(nil), q)
	ask(placeVersions(func(vs *provenance.Versions) { vs.Confirmations["d"] = "9@60@false" }), q)
	if *reads != 2 {
		t.Errorf("%d reads, want 2", *reads)
	}
}

// A read over sources that always move answers as of its read for its time,
// whatever their versions say, and tells whoever states and tags the answer.
func TestAReadOverMovingSourcesAnswersAsOfItsRead(t *testing.T) {
	start := time.Unix(1797507500, 0)
	now := start
	s, _ := placeStore(&now, 10, 1<<20)
	s.WithMovingPlaceReads(30 * time.Second)
	ask, reads := asker(t, s)
	q := placeAsk{name: "q", families: []string{"a", "b"}, now: now, lasts: s.movingFor()}
	asked := func(register string) (read, told time.Time) {
		ctx := provenance.WithHeldReads(provenance.WithKept(placeVersions(func(vs *provenance.Versions) {
			vs.Register, vs.Families["b"] = register, now.String()
		})), func(at time.Time) { told = at })
		ask(ctx, q)
		return provenance.KeptReadAt(ctx), told
	}
	if read, told := asked("r1"); !read.IsZero() || !told.IsZero() {
		t.Fatalf("a read of its own is noted as of %v, %v", read, told)
	}
	now = start.Add(30*time.Second - 1)
	if read, told := asked("r1"); *reads != 1 || !read.Equal(start) || !told.Equal(start) {
		t.Errorf("%d reads, as of %v, %v, want one of %v", *reads, read, told, start)
	}
	if asked("r2"); *reads != 2 {
		t.Errorf("another register: %d reads, want 2", *reads)
	}
	now = now.Add(30 * time.Second)
	if asked("r2"); *reads != 3 {
		t.Errorf("past its time: %d reads, want 3", *reads)
	}
}

// Rows whose time is over make room for others: those that last stay.
func TestPassedRowsAreDropped(t *testing.T) {
	now := time.Unix(1797507500, 0)
	s, _ := placeStore(&now, 10, 1<<20)
	ask, _ := asker(t, s)
	for i := range 4 {
		ask(placeVersions(nil), placeAsk{name: "passing", asked: i, families: []string{"a"}, now: now, lasts: 30 * time.Second})
		now = now.Add(10 * time.Second)
	}
	ask(placeVersions(nil), placeAsk{name: "lasting", families: []string{"a"}, now: now})
	if p := s.placesKept; len(p.entries) != 3 || p.passing.Len() != 2 || p.byAge.Len() != 3 || p.dropped != 0 {
		t.Errorf("%d held, %d of them passing, %d dropped", len(p.entries), p.passing.Len(), p.dropped)
	}
}

// Without the held reads there is no such time, and a failed read of one
// value is answered as it failed.
func TestAReadOfOneValueAnswersAsItRead(t *testing.T) {
	bare := (&Store{nowFn: time.Now}).WithMovingPlaceReads(time.Second)
	if bare.movingFor() != 0 {
		t.Error("a time without held reads")
	}
	failed := errors.New("failed")
	if got, err := heldOne(t.Context(), bare, placeAsk{}, func(context.Context) (int, error) { return 7, failed }); got != 0 || !errors.Is(err, failed) {
		t.Errorf("failed: %d, %v", got, err)
	}
	if got, err := heldOne(t.Context(), bare, placeAsk{}, func(context.Context) (int, error) { return 7, nil }); got != 7 || err != nil {
		t.Errorf("read: %d, %v", got, err)
	}
}

// A key wanted soon is read before the next tick, asked for once.
func TestAKeyWantedSoonIsReadBeforeTheNextTick(t *testing.T) {
	k, _, _ := newTestKept(t)
	reads := make(chan struct{}, 8)
	k.lookup("06", func(context.Context) (int, error) { reads <- struct{}{}; return 6, nil }, false)
	k.step(t.Context(), time.Hour)
	<-reads
	k.lookup("07", func(context.Context) (int, error) { return 7, nil }, false)
	k.step(t.Context(), time.Hour)
	for _, key := range []string{"06", "06", "07", "unknown"} { // the second and the third find a step asked for
		k.soon(key)
	}
	if len(k.woken) != 1 {
		t.Fatalf("%d steps asked for, want 1", len(k.woken))
	}
	ctx, stop := context.WithCancel(t.Context())
	done := make(chan struct{})
	go func() { k.keep(ctx, time.Hour); close(done) }()
	select {
	case <-reads:
	case <-time.After(time.Second):
		t.Error("not read before the tick")
	}
	stop()
	<-done
}
