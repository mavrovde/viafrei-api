package store

import (
	"context"
	"log/slog"
	"math"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/mavrovde/viafrei-api/internal/domain/energy"
	"github.com/mavrovde/viafrei-api/internal/domain/national"
)

// The energy index is kept at its own cadence and never dropped as idle, read
// under its own bound; no keeper without WithKeeper or with a cadence of 0.
func TestTheEnergyIndexIsKeptAtItsOwnCadence(t *testing.T) {
	if s := (&Store{}).WithIndexKeeper(IndexKeeper{RefreshAt: 30 * time.Minute, StaleFor: 24 * time.Hour, Timeout: time.Minute}); s.indexKept != nil {
		t.Fatal("a store without a keeper keeps the index")
	}
	s := (&Store{nowFn: time.Now}).WithKeeper(time.Minute, 5*time.Minute, 10*time.Minute, 8*time.Second, 2)
	if s.WithIndexKeeper(IndexKeeper{StaleFor: time.Hour, Timeout: time.Minute}); s.indexKept != nil {
		t.Fatal("a cadence of 0 keeps the index")
	}
	for _, c := range []struct{ stale, want time.Duration }{{24 * time.Hour, 24 * time.Hour}, {time.Minute, 30 * time.Minute}} {
		set := s.WithIndexKeeper(IndexKeeper{RefreshAt: 30 * time.Minute, StaleFor: c.stale, Timeout: time.Minute, Spread: 5 * time.Minute, MaxBytes: 1000}).indexKept.set
		if set.refreshAt != 30*time.Minute || set.staleFor != c.want || set.idle != math.MaxInt64 || set.timeout != time.Minute || set.slots != s.nowKept.set.slots || set.spread != 5*time.Minute || set.room.room.maxBytes != 1000 || set.room.reservedBytes != 1000 || set.room.reservedEntries != 1 {
			t.Errorf("stale for %v: %+v", c.stale, set)
		}
	}
	if set := s.nowKept.set; set.refreshAt != time.Minute || set.timeout != 8*time.Second || set.spread != 0 {
		t.Errorf("another keeper's cadence moved: %+v", set)
	}
}

// The index has a room of its own: whatever the other keepers hold, the next
// index takes the place of the last, and one that does not fit leaves the last
// to answer and is not read again before the next is due.
func TestTheEnergyIndexKeepsItsPlaceWhateverTheOthersHold(t *testing.T) {
	c := &clock{t: time.Date(2026, 12, 30, 9, 0, 0, 0, time.UTC)}
	buf := &syncBuf{}
	s := (&Store{nowFn: c.now, log: slog.New(slog.NewTextHandler(buf, nil))}).WithKeeper(time.Minute, time.Hour, time.Hour, time.Second, 2).
		WithIndexKeeper(IndexKeeper{RefreshAt: 30 * time.Minute, StaleFor: 2 * time.Hour, Timeout: time.Minute, MaxBytes: 4000}).WithKeptRoom(100, 3000, 0)
	// The room of the others is full.
	s.nationalKept.lookup("all", func(context.Context) (v keptValue[[]national.Row], err error) { v.v = make([]national.Row, 2); return }, false)
	s.nowKept.lookup("big", func(context.Context) (v keptValue[any], err error) { v.v = make([]byte, 2800); return }, false)
	reads, sites := 0, 1
	read := func(context.Context) (keptValue[*energy.Index], error) {
		reads++
		return keptValue[*energy.Index]{at: c.now(), v: &energy.Index{Sites: make([]energy.IndexSite, sites)}}, nil
	}
	step := func() {
		s.nowKept.step(t.Context(), 10*time.Second)
		s.nationalKept.step(t.Context(), 10*time.Second)
		s.indexKept.step(t.Context(), 10*time.Second)
	}
	held := func(want, wantReads int, when string) {
		t.Helper()
		v, _, ok := s.indexKept.lookup("all", read, false)
		if !ok || len(v.v.Sites) != want || reads != wantReads {
			t.Fatalf("%s: held %v after %d reads, want %d sites after %d; %s", when, ok, reads, want, wantReads, buf.String())
		}
	}
	s.indexKept.lookup("all", read, false)
	step()
	held(1, 1, "at first")
	if _, b := s.nowKept.set.room.room.held(); b < 2800 {
		t.Fatalf("the others' room holds %d bytes", b)
	}
	// Larger than the last, beside a full room.
	sites = 15
	c.add(30 * time.Minute)
	step()
	held(15, 2, "a larger one")
	// One that does not fit: the last answers on, and no tick reads again
	// before the next is due.
	sites = 60
	c.add(30 * time.Minute)
	step()
	held(15, 3, "one too large")
	if n := strings.Count(buf.String(), "level=ERROR msg=\"kept: answer too large for the room\" read=energy_index"); n != 1 {
		t.Errorf("logged %d times: %s", n, buf.String())
	}
	c.add(29*time.Minute + 59*time.Second)
	step()
	held(15, 3, "before the next is due")
	sites = 20
	c.add(time.Second)
	step()
	held(20, 4, "one that fits again")
}

// A place is its page's record first, then the others there with their points;
// a day that is none is unknown, a name of no brand has no key.
func TestAPlaceOfTheIndexIsAllItsRecords(t *testing.T) {
	brand, none, city, blank := "Volt GmbH", "GmbH", "Köln", " "
	there := []recordKey{{"f", "1"}, {"f", "2"}, {"f", "3"}}
	records := map[recordKey]*indexRecord{
		there[0]: {operator: &none, city: &blank, points: []energy.IndexPoints{{N: 1, Kw: 50}}},
		there[1]: {operator: &brand, at: coordKey{"f", 51, 7}, points: []energy.IndexPoints{{N: 2, Kw: 11}}},
		there[2]: {city: &city, points: []energy.IndexPoints{{N: 1, Kw: 11}}},
	}
	day, bad := "2026-12-01", "gestern"
	v := indexSite(there[1], "seite", &day, records, there)
	if !slices.Equal(v.Records, []string{"f:2", "f:1", "f:3"}) || v.Slug != "seite" || v.Family != "f" || v.At.Lat != 51 || v.At.Lon != 7 || v.OperatorKey == energy.NoOperatorKey ||
		!v.Day.Equal(time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)) || len(v.Points) != 2 || v.Points[0].N != 3 || v.PointCount() != 4 {
		t.Errorf("place %+v", v)
	}
	if records[there[1]].points[0].N != 2 {
		t.Error("the record's own points were changed")
	}
	if v = indexSite(there[0], "s", &bad, records, there[:1]); !v.Day.IsZero() || v.OperatorKey != energy.NoOperatorKey || len(v.Points) != 1 {
		t.Errorf("place %+v", v)
	}
	if v = indexSite(there[2], "s", nil, records, nil); !v.Day.IsZero() || v.OperatorKey != energy.NoOperatorKey {
		t.Errorf("place %+v", v)
	}
	// The town of the page's record, else the first another names.
	if c := townNamed(records[there[2]], records, there); c == nil || *c != "Köln" {
		t.Errorf("its own town %v", c)
	}
	if c := townNamed(records[there[1]], records, there); c == nil || *c != "Köln" {
		t.Errorf("another's town %v", c)
	}
	if c := townNamed(records[there[1]], records, there[1:2]); c != nil {
		t.Errorf("no town %v", *c)
	}
}
