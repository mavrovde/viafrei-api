package store

import (
	"math"
	"slices"
	"testing"
	"time"

	"github.com/mavrovde/viafrei-api/internal/domain/energy"
)

// The energy index is kept at its own cadence and never dropped as idle, read
// under its own bound; no keeper without WithKeeper or with a cadence of 0.
func TestTheEnergyIndexIsKeptAtItsOwnCadence(t *testing.T) {
	if s := (&Store{}).WithIndexKeeper(30*time.Minute, 24*time.Hour, time.Minute); s.indexKept != nil {
		t.Fatal("a store without a keeper keeps the index")
	}
	s := (&Store{nowFn: time.Now}).WithKeeper(time.Minute, 5*time.Minute, 10*time.Minute, 8*time.Second, 2)
	if s.WithIndexKeeper(0, time.Hour, time.Minute); s.indexKept != nil {
		t.Fatal("a cadence of 0 keeps the index")
	}
	for _, c := range []struct{ stale, want time.Duration }{{24 * time.Hour, 24 * time.Hour}, {time.Minute, 30 * time.Minute}} {
		set := s.WithIndexKeeper(30*time.Minute, c.stale, time.Minute).indexKept.set
		if set.refreshAt != 30*time.Minute || set.staleFor != c.want || set.idle != math.MaxInt64 || set.timeout != time.Minute || set.slots != s.nowKept.set.slots {
			t.Errorf("stale for %v: %+v", c.stale, set)
		}
	}
	if set := s.nowKept.set; set.refreshAt != time.Minute || set.timeout != 8*time.Second {
		t.Errorf("another keeper's cadence moved: %+v", set)
	}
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
