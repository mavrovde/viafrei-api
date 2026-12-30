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
	"github.com/mavrovde/viafrei-api/internal/domain/geo"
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
// its town is the page's record's, else the first that another names.
func TestAPlaceOfTheIndexIsAllItsRecords(t *testing.T) {
	köln, bonn, at, near := "Köln", "Bonn", geo.Point{Lat: 51, Lon: 7}, geo.Point{Lat: 51, Lon: 7.1}
	f := newIndexSource([]indexRecord{
		{id: "1", operatorKey: "eins", at: at, points: []energy.IndexPoints{{N: 1, Kw: 50}}},
		{id: "2", operatorKey: "volt", at: at, points: []energy.IndexPoints{{N: 2, Kw: 11}}},
		{id: "3", city: &köln, at: near, points: []energy.IndexPoints{{N: 9, Kw: 9}}},
		{id: "4", city: &köln, at: at, points: []energy.IndexPoints{{N: 1, Kw: 11}}},
		{id: "5", city: &bonn, at: at},
	})
	site := func(id string) energy.IndexSite { return energy.IndexSite{Family: "f", Records: []string{"f:" + id}} }
	v := site("2")
	if c := f.place(&v); c == nil || *c != köln || !slices.Equal(v.Records, []string{"f:2", "f:1", "f:4", "f:5"}) || v.At != at || v.OperatorKey != "volt" ||
		len(v.Points) != 2 || v.Points[0].N != 3 || v.PointCount() != 4 {
		t.Errorf("place %+v in %v", v, c)
	}
	if f.records[1].points[0].N != 2 {
		t.Error("the record's own points were changed")
	}
	if v = site("5"); *f.place(&v) != bonn {
		t.Error("the town of the page's own record is not its town")
	}
	if v = site("3"); *f.place(&v) != köln || !slices.Equal(v.Records, []string{"f:3"}) || v.PointCount() != 9 {
		t.Errorf("a place alone %+v", v)
	}
	if v = site("9"); f.place(&v) != nil || v.Records != nil {
		t.Errorf("a place whose record is gone %+v", v)
	}
	if got := f.there(geo.Point{Lat: 50, Lon: 7}); len(got) != 0 {
		t.Errorf("nowhere: %v", got)
	}
	names := texts{}
	if a, b := names.at("Köln"), names.at("Kö"+"ln"); a != b || names.of("Köln") != "Köln" || len(names) != 1 {
		t.Error("a text is held twice")
	}
}
