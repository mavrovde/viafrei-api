package transit

import (
	"slices"
	"strings"
	"testing"
	"time"
)

func TestPlatformKeyReadsTodaysKeys(t *testing.T) {
	for in, want := range map[string]string{
		"9 D–G": "9", "10a": "10a", "Gleis 4": "4", "7A-D": "7", "12A-B": "12", "6D-F": "6", "8 D-G": "8",
		"1234": "234", "5a1": "5", "Steig 12": "12", "B": "", "": "", "3 a-c": "3", "11B": "11b",
		"7A\u00a0-\u00a0D": "7", "7A\u2009–\u202fD": "7", "7A\u2028-D": "7",
	} {
		if got := PlatformKey(in); got != want {
			t.Errorf("%q: %q, want %q", in, got, want)
		}
	}
}

func ptr[T any](v T) *T { return &v }

func TestPlaceOfIsTodaysPlatformPlace(t *testing.T) {
	koeln := map[string]bool{}
	for _, k := range []string{"1", "2", "3", "4", "5", "6", "7", "8", "9", "10", "11"} {
		koeln[k] = true
	}
	for _, c := range []struct {
		platform *string
		mode     string
		tracks   map[string]bool
		want     Place
	}{
		{nil, TravelRegional, koeln, Place{Kind: PlacePlain}},
		{ptr("8 D-G"), TravelLong, koeln, Place{PlaceTrack, "8"}},
		{ptr("7A"), TravelLong, koeln, Place{PlaceTrack, "7"}},
		{ptr("85"), TravelRegional, koeln, Place{PlaceStand, "85"}},
		{ptr("10b"), TravelRegional, map[string]bool{"1": true, "12": true}, Place{PlacePlain, "10b"}},
		{ptr("12"), TravelTram, koeln, Place{PlaceStop, "12"}},
		{ptr("Mitte"), TravelTram, koeln, Place{Kind: PlacePlain}},
		{ptr("8"), TravelBus, koeln, Place{PlacePlain, "8"}},
		{ptr("85"), TravelBus, koeln, Place{PlaceStand, "85"}},
		{ptr("4"), TravelRegional, nil, Place{PlacePlain, "4"}},
		{ptr("Gleis"), TravelRegional, koeln, Place{Kind: PlacePlain}},
	} {
		if got := PlaceOf(c.platform, c.mode, c.tracks); got != c.want {
			t.Errorf("%v %s: %+v, want %+v", deref(c.platform), c.mode, got, c.want)
		}
	}
	if v := (Place{PlaceStop, "12"}).Value() + (Place{PlaceStand, "85"}).Value() + (Place{PlaceTrack, "8"}).Value() + (Place{Kind: PlacePlain}).Value(); v != "s12b858" {
		t.Errorf("values %q", v)
	}
}

func TestNameMatchesFoldsAsToday(t *testing.T) {
	for _, q := range []string{"muenchen", "munchen", "München", "MÜNCHEN hbf"} {
		if !NameMatches("München Hbf", q) {
			t.Errorf("%q does not find München Hbf", q)
		}
	}
	if NameMatches("Köln", "Bonn") || !NameMatches("Gießen", "giessen") || !NameMatches("Café", "cafe") {
		t.Error("fold")
	}
	if got := CleanTo("  Köln<>  Hbf!  "); got != "Köln Hbf" {
		t.Errorf("clean %q", got)
	}
}

func row(line, dest, platform string, rt int, at int) Departure {
	d := Departure{JourneyID: line + dest + platform, Line: ptr(line), RouteType: rt, Destination: ptr(dest),
		PlannedAt: time.Date(2026, 12, 2, 10, at, 0, 0, time.UTC)}
	if platform != "" {
		d.Platform, d.PlannedPlatform = ptr(platform), ptr(platform)
	}
	return d
}

func TestFilterAndChoicesAreTodaysBoard(t *testing.T) {
	tracks := map[string]bool{"1": true, "2": true, "3": true}
	moved := row("RE 5", "Koblenz", "2", 106, 3)
	moved.PlannedPlatform, moved.PlatformChanged = ptr("1"), true
	late := row("S 6", "Essen", "3", 109, 4)
	late.DelayMin = ptr(7)
	rows := []Departure{
		row("ICE 10", "Berlin", "1", 101, 1), row("RE 5", "Wesel", "2", 106, 2), moved, late,
		row("16", "Bonn", "12", 900, 5), row("RE 8", "Mönchengladbach", "85", 106, 6), row("132", "Bonn", "", 3, 7),
	}
	placed := make([]Placed, len(rows))
	for i, d := range rows {
		placed[i] = PlaceRow(d, tracks, false)
	}
	if placed[5].Travel != TravelSEV || placed[5].Place != (Place{PlaceStand, "85"}) || placed[4].Place != (Place{PlaceStop, "12"}) || placed[2].MovedFrom != "1" {
		t.Fatalf("placed %+v", placed)
	}
	step := map[string]bool{"1": true}
	c := ChoicesOf(placed, BoardFilter{}, tracks, step)
	travel := func(cs []Count) map[string]int {
		m := map[string]int{}
		for _, x := range cs {
			m[x.Value] = x.N
		}
		return m
	}
	if got := travel(c.Travel); got[TravelLong] != 1 || got[TravelRegional] != 2 || got[TravelSBahn] != 1 || got[TravelTram] != 1 || got[TravelSEV] != 1 || got[TravelBus] != 1 {
		t.Errorf("travel %v", got)
	}
	var values []string
	for _, p := range c.Places {
		values = append(values, p.Value)
	}
	// track 1 counts the train that left it (moved to 2), as the filter keeps it
	if !slices.Equal(values, []string{"1", "2", "3", "s12", "b85"}) || c.Places[0].N != 2 || c.Places[1].N != 2 {
		t.Errorf("places %+v", c.Places)
	}
	if c.Issues != 2 || c.StepFree == nil || *c.StepFree != 1 || c.Total != 7 {
		t.Errorf("issues %d stepFree %v total %d", c.Issues, c.StepFree, c.Total)
	}
	if len(c.Destinations) != 5 || c.Destinations[0] != (Count{"Bonn", 2}) || len(c.Names) != 6 || c.Names[0] != "Berlin" {
		t.Errorf("destinations %+v names %v", c.Destinations, c.Names)
	}
	// a place the chosen mode does not use is dropped; every row of the mode is kept
	c = ChoicesOf(placed, BoardFilter{Travel: TravelTram, Platform: "1"}, tracks, step)
	if c.Dropped == nil || c.Dropped.Kind != PlaceTrack || c.Applied.Platform != "" || len(FilterRows(placed, c.Applied, step)) != 1 {
		t.Errorf("dropped %+v applied %+v", c.Dropped, c.Applied)
	}
	c = ChoicesOf(placed, BoardFilter{Travel: TravelTram, Platform: "b9"}, tracks, step)
	if c.Dropped == nil || c.Dropped.Value != "b9" || c.Dropped.Kind != "" {
		t.Errorf("dropped unknown %+v", c.Dropped)
	}
	for _, f := range []struct {
		f    BoardFilter
		want int
	}{
		{BoardFilter{Platform: "1"}, 2}, {BoardFilter{To: "monchengladbach"}, 1}, {BoardFilter{Line: "re5"}, 2},
		{BoardFilter{Issues: true}, 2}, {BoardFilter{StepFree: true}, 1}, {BoardFilter{Travel: TravelRegional, Issues: true}, 1},
		{BoardFilter{Platform: "s12"}, 1}, {BoardFilter{To: "bonn", Travel: TravelBus}, 1},
	} {
		if got := len(FilterRows(placed, f.f, step)); got != f.want {
			t.Errorf("%+v: %d rows, want %d", f.f, got, f.want)
		}
	}
	if ChoicesOf(placed, BoardFilter{}, tracks, nil).StepFree != nil {
		t.Error("unknown step-free tracks are counted")
	}
	// on an arrivals row the name filter reads the origin
	a := row("RE 5", "Köln", "2", 106, 1)
	a.Origin = ptr("Emmerich")
	if p := PlaceRow(a, tracks, true); !p.keeps(BoardFilter{To: "emmerich"}, nil, "") || p.keeps(BoardFilter{To: "köln"}, nil, "") {
		t.Error("arrivals end")
	}
}

func TestRegistersOfPlatformsAndLifts(t *testing.T) {
	stops := []StationPlatforms{{Platforms: []Platform{
		{Tracks: []string{"1", "2"}, Facts: &PlatformFacts{StepFree: "yes"}},
		{Tracks: []string{"3"}, Facts: &PlatformFacts{StepFree: "yes"}},
		{Tracks: []string{"4"}, Facts: &PlatformFacts{StepFree: "no"}},
		{Tracks: []string{"5"}, Facts: &PlatformFacts{StepFree: "yes"}},
	}}}
	units := []Facility{
		{Kind: "elevator", Position: ptr("zu Gleis 3"), State: "inactive"},
		{Kind: "elevator", Position: ptr("zu Gleis 5"), State: "unknown"},
		{Kind: "elevator", Position: ptr("zu Gleis 1/2"), State: "active"},
	}
	if r := TrackRegister(stops); len(r) != 5 || TrackRegister(nil) != nil {
		t.Errorf("register %v", r)
	}
	sf := StepFreeTracks(stops, units)
	if !sf["1"] || !sf["2"] || sf["3"] || sf["4"] || sf["5"] || StepFreeTracks(nil, units) != nil {
		t.Errorf("step-free %v", sf)
	}
}

// TestALiveTrackOverAPlannedStandIsNoPlatformChange: a train planned at a
// stand (a number past the register's tracks) and placed live on a track is
// on its track, not moved; planned on another track, it moved.
func TestALiveTrackOverAPlannedStandIsNoPlatformChange(t *testing.T) {
	tracks := map[string]bool{"1": true, "2": true}
	d := row("RE 5", "Koblenz", "2", 106, 1)
	d.PlannedPlatform, d.PlatformChanged = ptr("50"), true
	if p := PlaceRow(d, tracks, false); p.MovedFrom != "" || p.Place != (Place{PlaceTrack, "2"}) {
		t.Errorf("stand to track %+v", p)
	}
	d.PlannedPlatform = ptr("1")
	if p := PlaceRow(d, tracks, false); p.MovedFrom != "1" {
		t.Errorf("track to track %+v", p)
	}
}

// TestCleanToKeepsFortyCharacters: a longer filter is cut to 40 characters,
// a space at the cut dropped.
func TestCleanToKeepsFortyCharacters(t *testing.T) {
	long := strings.Repeat("a", 39) + " bcd"
	if got := CleanTo(long); got != strings.Repeat("a", 39) {
		t.Errorf("%q", got)
	}
	if got := CleanTo(strings.Repeat("ä", 45)); got != strings.Repeat("ä", 40) {
		t.Errorf("runes %q", got)
	}
}

// TestThePlacesOfAModeAreItsKinds: a train mode chooses among tracks (and
// plain places), a stand mode among stands, a tram among its stops.
func TestThePlacesOfAModeAreItsKinds(t *testing.T) {
	tracks := map[string]bool{"1": true, "2": true}
	rows := []Departure{row("RE 5", "Wesel", "1", 106, 1), row("16", "Bonn", "12", 900, 2), row("RE 8", "Mönchengladbach", "85", 106, 3)}
	placed := make([]Placed, len(rows))
	for i, d := range rows {
		placed[i] = PlaceRow(d, tracks, false)
	}
	values := func(f BoardFilter) []string {
		var out []string
		for _, p := range ChoicesOf(placed, f, tracks, nil).Places {
			out = append(out, p.Value)
		}
		return out
	}
	for travel, want := range map[string][]string{TravelRegional: {"1"}, TravelSEV: {"b85"}, TravelTram: {"s12"}} {
		if got := values(BoardFilter{Travel: travel}); !slices.Equal(got, want) {
			t.Errorf("%s: %v, want %v", travel, got, want)
		}
	}
}

// TestAnArrivalIsOneLineFromOneOrigin: on the arrivals board, one line
// arriving at one instant from two origins is two arrivals, from one origin
// one.
func TestAnArrivalIsOneLineFromOneOrigin(t *testing.T) {
	a, b, c := row("RE 5", "Köln", "2", 106, 1), row("RE 5", "Köln", "2", 106, 1), row("RE 5", "Köln", "2", 106, 1)
	a.JourneyID, b.JourneyID, c.JourneyID = "j1", "j2", "j3"
	a.Origin, b.Origin, c.Origin = ptr("Emmerich"), ptr("Wesel"), ptr("Emmerich")
	if got := PlacedBoard([]Departure{a, b, c}, DepartureQuery{Arrivals: true, Limit: 10}, Placement{}); len(got.Rows) != 2 || got.MatchedAll != 2 {
		t.Errorf("arrivals %d of %d", len(got.Rows), got.MatchedAll)
	}
	if got := PlacedBoard([]Departure{a, b, c}, DepartureQuery{Limit: 10}, Placement{}); len(got.Rows) != 1 {
		t.Errorf("departures %d", len(got.Rows))
	}
}

func TestIsStationNumber(t *testing.T) {
	for id, want := range map[string]bool{"1": true, "8000207": true, "123456789": true, "1234567890": false, "1:de:05315:11201": false, "koeln-hbf": false, "": false} {
		if IsStationNumber(id) != want {
			t.Errorf("%q", id)
		}
	}
}

func TestABoardReadsItsPlacementForChoicesAndPlaceFilters(t *testing.T) {
	for _, c := range []struct {
		q    DepartureQuery
		want bool
	}{
		{DepartureQuery{}, false}, {DepartureQuery{Filter: BoardFilter{To: "x", Line: "re5"}}, false},
		{DepartureQuery{Choices: true}, true}, {DepartureQuery{Filter: BoardFilter{Travel: TravelSEV}}, true},
		{DepartureQuery{Filter: BoardFilter{Platform: "1"}}, true}, {DepartureQuery{Filter: BoardFilter{Issues: true}}, true},
		{DepartureQuery{Filter: BoardFilter{StepFree: true}}, true},
	} {
		if c.q.NeedsPlacement() != c.want {
			t.Errorf("%+v", c.q)
		}
	}
}
