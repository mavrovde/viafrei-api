package energy

import (
	"slices"
	"testing"
	"time"

	"github.com/mavrovde/viafrei-api/internal/domain/openinghours"
	"github.com/mavrovde/viafrei-api/internal/testkit/req"
)

func TestRankFuelIsThePlatformsSearch(t *testing.T) {
	req.Covers(t, "FR-ENERGY-001")
	now := time.Date(2026, 3, 30, 12, 0, 0, 0, time.UTC)
	s := func(v string) *string { return &v }
	cur, old := now.Add(-time.Hour), now.Add(-25*time.Hour)
	// The open state is the published hours' (now is a Monday, 14:00 in
	// Berlin), never the reported one: b reports open but its hours have it
	// shut, c reports open and has no hours.
	yes := true
	allDay, saturday := openinghours.Hours{WholeDay: &yes}, openinghours.Hours{Times: []openinghours.OpeningTime{{Text: "Sa", Start: "08:00", End: "12:00"}}}
	stations := []FuelStation{
		{ID: "a", Name: s("ARAL Nord"), Brand: s("ARAL"), DistanceM: 100, Open: "open", Hours: allDay, Prices: []FuelPrice{{"e5", 1.9, cur, nil}, {"diesel", 1.7, cur, nil}}},
		{ID: "b", Name: s("Shell Mitte"), Brand: s("Shell"), DistanceM: 200, Open: "open", Hours: saturday, Prices: []FuelPrice{{"e5", 1.8, cur, nil}}},
		{ID: "c", Brand: s("Jet"), DistanceM: 300, Open: "open", Prices: []FuelPrice{{"e5", 1.5, old, nil}}},
		{ID: "d", Name: s("Aral Süd"), Brand: s("ARAL"), DistanceM: 400, Open: "open", Hours: allDay, Prices: []FuelPrice{{"e5", 1.8, cur, nil}}},
		{ID: "e", DistanceM: 500, Open: "closed", Hours: allDay, Prices: []FuelPrice{{"e5", 1.4, old, nil}}},
		{ID: "f", Name: s(""), DistanceM: 600, Hours: allDay},
	}
	ids := func(a FuelAnswer) []string {
		out := []string{}
		for _, s := range a.Stations {
			out = append(out, s.ID)
		}
		return out
	}
	for _, c := range []struct {
		name string
		q    FuelQuery
		want []string
		n    int
	}{
		{"nearest first", FuelQuery{Limit: 10}, []string{"a", "b", "c", "d", "e", "f"}, 6},
		{"the limit", FuelQuery{Limit: 2}, []string{"a", "b"}, 6},
		{"a grade", FuelQuery{Fuel: "diesel", Limit: 10}, []string{"a"}, 1},
		{"a brand, any case", FuelQuery{Brand: "aral", Limit: 10}, []string{"a", "d"}, 2},
		{"a name or brand", FuelQuery{Name: "jet", Limit: 10}, []string{"c"}, 1},
		{"a name", FuelQuery{Name: "mitte", Limit: 10}, []string{"b"}, 1},
		{"by price: current cheapest first, last known after by distance", FuelQuery{Fuel: "e5", Sort: "price", Limit: 10, Window: 24 * time.Hour}, []string{"b", "d", "a", "c", "e"}, 5},
		{"by name", FuelQuery{Sort: "name", Limit: 10}, []string{"a", "d", "e", "f", "c", "b"}, 6},
	} {
		if got := RankFuel(stations, c.q, now); !slices.Equal(ids(got), c.want) || got.Matched != c.n {
			t.Errorf("%s: %v (%d), want %v (%d)", c.name, ids(got), got.Matched, c.want, c.n)
		}
	}
	got := RankFuel(stations, FuelQuery{OpenNow: true, Limit: 10}, now)
	if !slices.Equal(ids(got), []string{"a", "d", "e", "f"}) || got.DroppedClosed != 1 || got.DroppedUnknown != 1 {
		t.Errorf("open now: %v closed %d unknown %d", ids(got), got.DroppedClosed, got.DroppedUnknown)
	}
	for id, want := range map[int]string{0: "open", 1: "closed", 2: "unknown"} {
		if got := stations[id].OpenStateAt(now); got != want {
			t.Errorf("%s: %s, want %s", stations[id].ID, got, want)
		}
	}
	if p := stations[0].Price("e10"); p != nil {
		t.Errorf("no e10: %v", p)
	}
}

// By price, the site's list (HideClosed) leaves out a station whose asked
// grade's newest price came with a closed report, however cheap, and counts
// it closed; every other key's list ranks it by its price, as the MCP
// capability does, and a list by distance lists it either way (api#345).
func TestRankFuelLeavesAClosedStationOutOfTheSitesPriceList(t *testing.T) {
	req.Covers(t, "FR-ENERGY-001")
	now := time.Date(2026, 3, 30, 12, 0, 0, 0, time.UTC)
	cur := now.Add(-time.Hour)
	yes, no := true, false
	stations := []FuelStation{
		{ID: "a", DistanceM: 100, Prices: []FuelPrice{{"e5", 1.9, cur, &yes}, {"diesel", 1.7, cur, &no}}},
		{ID: "b", DistanceM: 200, Prices: []FuelPrice{{"e5", 1.1, cur, &no}}},
		{ID: "d", DistanceM: 400, Prices: []FuelPrice{{"e5", 1.8, cur, nil}}},
	}
	ids := func(a FuelAnswer) []string {
		out := []string{}
		for _, s := range a.Stations {
			out = append(out, s.ID)
		}
		return out
	}
	for _, c := range []struct {
		name    string
		q       FuelQuery
		want    []string
		matched int
		closed  int
	}{
		{"the site by price", FuelQuery{Fuel: "e5", Sort: "price", Limit: 2, Window: 24 * time.Hour, HideClosed: true}, []string{"d", "a"}, 2, 1},
		{"another key by price", FuelQuery{Fuel: "e5", Sort: "price", Limit: 2, Window: 24 * time.Hour}, []string{"b", "d"}, 3, 0},
		{"the site by distance", FuelQuery{Fuel: "e5", Limit: 10, HideClosed: true}, []string{"a", "b", "d"}, 3, 0},
	} {
		if got := RankFuel(stations, c.q, now); !slices.Equal(ids(got), c.want) || got.Matched != c.matched || got.DroppedClosed != c.closed {
			t.Errorf("%s: %v (%d), closed %d; want %v (%d), closed %d", c.name, ids(got), got.Matched, got.DroppedClosed, c.want, c.matched, c.closed)
		}
	}
}

// A price reported inside the fresh window is ranked before every older one,
// however cheap: with a limit, last night's prices took every place of the
// list and no current price was shown though eight were held (2026-12-25).
// Past the fresh window the order stays: by price inside the ranked window,
// then the last known ones by distance.
func TestRankFuelRanksCurrentPricesBeforeOlderOnes(t *testing.T) {
	req.Covers(t, "FR-ENERGY-001")
	now := time.Date(2026, 12, 25, 17, 26, 0, 0, time.UTC)
	fresh, night, days := now.Add(-2*time.Minute), now.Add(-17*time.Hour), now.Add(-60*time.Hour)
	at := func(id string, m int, eur float64, seen time.Time) FuelStation {
		return FuelStation{ID: id, DistanceM: m, Prices: []FuelPrice{{"diesel", eur, seen, nil}}}
	}
	stations := []FuelStation{at("dear", 799, 2.129, fresh), at("last-near", 900, 1.5, days), at("fair", 1165, 1.979, fresh), at("night-dear", 2352, 1.939, night),
		at("night-cheap", 3105, 1.929, night), at("last-far", 4000, 1.4, days)}
	q := FuelQuery{Fuel: "diesel", Sort: "price", Limit: 10, Window: 24 * time.Hour, Fresh: 30 * time.Minute}
	order := func(q FuelQuery) (out []string) {
		for _, s := range RankFuel(stations, q, now).Stations {
			out = append(out, s.ID)
		}
		return out
	}
	if got := order(q); !slices.Equal(got, []string{"fair", "dear", "night-cheap", "night-dear", "last-near", "last-far"}) {
		t.Errorf("all: %v", got)
	}
	q.Limit = 2
	if got := order(q); !slices.Equal(got, []string{"fair", "dear"}) {
		t.Errorf("the two cheapest: %v, want the current ones", got)
	}
}

// The coverage state is the platform's one classification: a held station
// wins, then a priced one beyond the radius, else nothing is known.
func TestFuelCoverageState(t *testing.T) {
	m := 6000.0
	for _, c := range []struct {
		c    FuelCoverage
		want string
	}{
		{FuelCoverage{StationsInRadius: 2, NearestPricedM: &m}, CoverageHeld},
		{FuelCoverage{StationsInRadius: 1}, CoverageHeld},
		{FuelCoverage{NearestPricedM: &m}, CoveragePricedBeyond},
		{FuelCoverage{}, CoverageUnknown},
	} {
		if got := c.c.State(); got != c.want {
			t.Errorf("%+v: %s, want %s", c.c, got, c.want)
		}
	}
}

// The reported state is the newest observation's that stated one.
func TestReportedIsTheNewestObservationsState(t *testing.T) {
	yes, no := true, false
	t0 := time.Date(2026, 3, 29, 1, 0, 0, 0, time.UTC)
	for _, c := range []struct {
		prices []FuelPrice
		state  string
		at     *time.Time
	}{
		{nil, "unknown", nil},
		{[]FuelPrice{{ObservedAt: t0}}, "unknown", nil},
		{[]FuelPrice{{ObservedAt: t0, Open: &yes}, {ObservedAt: t0.Add(time.Minute), Open: &no}}, "closed", ptr(t0.Add(time.Minute))},
		{[]FuelPrice{{ObservedAt: t0.Add(time.Minute), Open: &yes}, {ObservedAt: t0, Open: &no}, {ObservedAt: t0.Add(time.Hour)}}, "open", ptr(t0.Add(time.Minute))},
	} {
		s, at := Reported(c.prices)
		if s != c.state || (at == nil) != (c.at == nil) || (at != nil && !at.Equal(*c.at)) {
			t.Errorf("%v: %s %v, want %s %v", c.prices, s, at, c.state, c.at)
		}
	}
}

func ptr[T any](v T) *T { return &v }
