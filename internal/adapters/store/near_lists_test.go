package store

import (
	"context"
	"errors"
	"math"
	"testing"
	"time"

	"github.com/mavrovde/viafrei-api/internal/domain/geo"
	"github.com/mavrovde/viafrei-api/internal/domain/transit"
	"github.com/mavrovde/viafrei-api/internal/runtime/config"
)

// The box a kept place is looked for in holds every point within the radius,
// in every direction, at every latitude: it may hold more, never fewer. The
// distance is the ellipsoid's, by its radii of curvature at the middle
// latitude, a metre off at these lengths.
func TestTheBoxAroundAPlaceHoldsEveryPointWithinTheRadius(t *testing.T) {
	const a, e2 = 6378137.0, 0.00669437999014
	for _, lat := range []float64{0, 47.3, 51, 55.05, -33, 88.7, 89.9} {
		at := geo.Point{Lat: lat, Lon: 179.99}
		for _, radius := range []float64{0, 300, 15000, 100000} {
			in := boxAround(at, radius)
			for deg := range 360 {
				s, c := math.Sincos(float64(deg) * math.Pi / 180)
				w := 1 - e2*math.Pow(math.Sin(lat*math.Pi/180), 2)
				p := geo.Point{Lat: lat + c*radius/(a*(1-e2)/math.Pow(w, 1.5))*180/math.Pi}
				if p.Lat > 90 {
					continue
				}
				mid := (lat + p.Lat) / 2 * math.Pi / 180
				w = 1 - e2*math.Pow(math.Sin(mid), 2)
				p.Lon = at.Lon + s*radius/(a/math.Sqrt(w)*math.Cos(mid))*180/math.Pi
				if p.Lon > 180 {
					p.Lon -= 360
				}
				if !in(p) {
					t.Fatalf("%v is within %v m of %v at %d degrees, outside of its box", p, radius, at, deg)
				}
			}
		}
	}
	in := boxAround(geo.Point{Lat: 51, Lon: 7}, 15000)
	for _, far := range []geo.Point{{Lat: 51.2, Lon: 7}, {Lat: 50.8, Lon: 7}, {Lat: 51, Lon: 7.3}, {Lat: 51, Lon: 6.7}} {
		if in(far) {
			t.Errorf("%v is in the box of 15 km", far)
		}
	}
}

// No alert is read only where none names a stop asked, nor a line asked in
// a Kreis asked: both, of one alert.
func TestTheAlertNamesAnswerForAStopOrALineInItsKreis(t *testing.T) {
	n := alertNames{Stops: map[string]bool{"s1": true}, Lines: map[transit.KreisLine]bool{{Kreis: "k1", Line: "1"}: true, {Kreis: "k2", Line: "2"}: true}}
	for _, c := range []struct {
		stops, lines, kreise []string
		none                 bool
	}{
		{none: true},
		{stops: []string{"s0", "s1"}},
		{stops: []string{"s0"}, lines: []string{"0", "2"}, kreise: []string{"k0", "k2"}},
		{stops: []string{"s0"}, lines: []string{"1"}, kreise: []string{"k2"}, none: true},
		{lines: []string{"1"}, none: true},
		{kreise: []string{"k1"}, none: true},
	} {
		if got := n.none(transit.StationAlertsQuery{IDs: c.stops, Lines: c.lines, Kreis: c.kreise}); got != c.none {
			t.Errorf("%+v: none is %v", c, got)
		}
	}
}

// Off, and without the keeper they stand on, the store keeps neither list
// nor rulings, and every read is the one without them.
func TestTheNearListsAndTheRulingsCanBeOff(t *testing.T) {
	keeper := func() *Store {
		return (&Store{nowFn: time.Now}).WithKeeper(time.Minute, 5*time.Minute, time.Hour, 8*time.Second, 2)
	}
	for name, s := range map[string]*Store{
		"off":       keeper().WithFamilyRulings(false).WithNearLists(0),
		"no keeper": (&Store{nowFn: time.Now}).WithFamilyRulings(true).WithNearLists(time.Second),
	} {
		if s.rulingsKept != nil || s.sweepsKept != nil || s.alertNamesKept != nil {
			t.Errorf("%s: something is kept", name)
		}
		if _, ok := s.sweepRoadsNear(t.Context(), geo.Point{}, 1, time.Now()); ok || s.rulings(t.Context()) != noRulings {
			t.Errorf("%s: something is answered", name)
		}
	}
}

// The kept rulings are used only while the newest versions read found the
// rows they were decided from, and began at most db.register_stale_for ago,
// whether or not its fingerprints were read; an older read that ends late
// does not take its place.
func TestTheKeptRulingsNeedAConfirmedRegister(t *testing.T) {
	now := time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC)
	start := now
	s := (&Store{nowFn: func() time.Time { return now }, reg: registerSnapshot{staleFor: 5 * time.Second}}).
		WithKeeper(time.Minute, 5*time.Minute, time.Hour, 8*time.Second, 2).WithFamilyRulings(true)
	kept := func(probe string) {
		s.rulingsKept.entries["public"] = &keptEntry[keptValue[keptRulings]]{key: "public", asked: now, at: now, has: true,
			value: keptValue[keptRulings]{at: now, v: keptRulings{probe: probe, setting: "kept"}}}
	}
	kept("a")
	for _, c := range []struct {
		name  string
		see   string
		at    time.Duration
		after time.Duration
		want  string
	}{
		{"before the first versions read", "", 0, 0, noRulings},
		{"found by the newest read", "a", 0, 0, "kept"},
		{"read to its bound ago", "", 0, 5 * time.Second, "kept"},
		{"past its bound", "", 0, 5*time.Second + 1, noRulings},
		{"found again", "a", 6 * time.Second, 6 * time.Second, "kept"},
		{"changed", "b", 7 * time.Second, 7 * time.Second, noRulings},
		{"an older read ending late", "a", 6 * time.Second, 7 * time.Second, noRulings},
		{"the next read", "a", 8 * time.Second, 8 * time.Second, "kept"},
	} {
		if c.see != "" {
			s.refs.see(c.see, start.Add(c.at), start.Add(c.after))
		}
		now = start.Add(c.after)
		if got := s.rulings(t.Context()); got != c.want {
			t.Errorf("%s: %s, want %s", c.name, got, c.want)
		}
	}
	if !s.rulingsKept.entries["public"].due {
		t.Error("rulings of rows that changed are not due")
	}
}

// Of two versions reads at one time that found different rows neither is
// taken for the newer one, whichever began first and whichever ends first: a
// read may have waited before its snapshot, or after it. A read begun after
// both had answered is.
func TestTwoVersionsReadsAtOneTimeConfirmNothing(t *testing.T) {
	at := func(s int) time.Time { return time.Date(2026, 12, 1, 12, 0, s, 0, time.UTC) }
	type read struct {
		probe     string
		began, by int
	}
	for name, c := range map[string]struct {
		reads []read
		want  string
	}{
		"the first waited for its snapshot": {[]read{{"old", 1, 2}, {"new", 0, 3}}, ""},
		"the second ends first":             {[]read{{"new", 1, 2}, {"old", 0, 4}}, ""},
		"begun inside":                      {[]read{{"new", 0, 3}, {"old", 1, 4}}, ""},
		"a third that overlaps":             {[]read{{"old", 0, 3}, {"new", 1, 4}, {"new", 2, 5}}, ""},
		"they agree":                        {[]read{{"new", 0, 3}, {"new", 1, 4}}, "new"},
		"the next one":                      {[]read{{"old", 0, 3}, {"new", 1, 4}, {"new", 5, 6}}, "new"},
	} {
		var r references
		for _, v := range c.reads {
			r.see(v.probe, at(v.began), at(v.by))
		}
		if got := r.confirmed(at(6), time.Minute); got != c.want {
			t.Errorf("%s: %q, want %q", name, got, c.want)
		}
	}
}

// Before the first versions read a list answers nothing, and rulings that
// cannot be read are an error, never a kept setting: both leave the reader to
// ask as without them.
func TestNothingIsKeptBeforeTheStorageAnswered(t *testing.T) {
	// Nothing listens on port 1, so the read is refused at once.
	cfg, err := config.Load(config.Options{Environ: []string{"VFAPI_DB_URL=postgres://reader:pw@127.0.0.1:1/contract?sslmode=disable"}})
	if err != nil {
		t.Fatal(err)
	}
	s, err := Open(context.Background(), cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	read := func(context.Context) (alertNames, error) {
		t.Error("a list was read without the versions it is held at")
		return alertNames{}, nil
	}
	if _, ok := nearListOf(context.Background(), s, &kept[keptValue[nearList[alertNames]]]{}, []string{"delfi_rt"}, read); ok {
		t.Error("a list answers without a versions read")
	}
	if got, err := s.readRulings(context.Background()); !errors.Is(err, ErrUnavailable) || got.v.setting != "" {
		t.Errorf("rulings of an unreachable storage = %q, %v; want none and ErrUnavailable", got.v.setting, err)
	}
}
