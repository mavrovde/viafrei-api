package now

import (
	"slices"
	"testing"
	"time"

	"github.com/mavrovde/viafrei-api/internal/domain/answers"
)

// TestJamWordsReadThePoliceMessage: the roads it opens with, the direction
// of its first line, the queue it states or the record's length.
func TestJamWordsReadThePoliceMessage(t *testing.T) {
	for text, want := range map[string][]string{
		"A100 Stadtring Berlin": {"A100"},
		"B1, A40 Rheinlanddamm": {"B1", "A40"},
		"A1,B2foo":              {"A1"},
		"A3":                    {"A3"},
		"Stadtring A100":        {},
		"A1000 zu lang":         {},
	} {
		if got := jamRoads(text); !slices.Equal(got, want) {
			t.Errorf("roads of %q: %v", text, got)
		}
	}
	if d := jamDirection("A100 Stadtring, Wilmersdorf Richtung Wedding \nzweite Richtung X"); d == nil || *d != "Wedding" {
		t.Errorf("direction %v", d)
	}
	if jamDirection("A100 Stadtring") != nil {
		t.Error("a direction of none")
	}
	cases := []struct {
		text   string
		length *string
		want   float64
	}{
		{"0,7 km Stau", nil, 0.7},
		{"2 KM stockender Verkehr", nil, 2},
		{"Stau", s("1250"), 1.3},
	}
	for _, c := range cases {
		if q := jamQueueKm(c.text, c.length); q == nil || *q != c.want {
			t.Errorf("queue of %q: %v", c.text, q)
		}
	}
	for _, l := range []*string{nil, s("x"), s("0")} {
		if jamQueueKm("Stau", l) != nil {
			t.Errorf("a queue of %v", str(l))
		}
	}
}

// TestFoldJamsTellsEachJamOnce: the relay's copy of an originating
// source's message credited on its line, two relay copies without one
// both kept; a road operator warning near a police message of its road
// is its twin and gives it the longer delay; another stays its own line.
func TestFoldJamsTellsEachJamOnce(t *testing.T) {
	nms, bw, ab := "nms_events", "traffic_bw", "autobahn"
	police := []PoliceJamRow{
		{Family: &bw, ID: "m1", Text: s("A8 Stuttgart Richtung München\n 3 km Stau "), Lat: 48.7, Lon: 9.1, DistanceM: 100, VersionAt: t0},
		{Family: &nms, ID: "m1", Lat: 48.7, Lon: 9.1, DistanceM: 100, VersionAt: t0},
		{Family: &nms, ID: "m2", Lat: 48.9, Lon: 9.1, DistanceM: 900, Start: at(-5), VersionAt: t0},
		{Family: &nms, ID: "m2", Lat: 48.9, Lon: 9.1, DistanceM: 900, VersionAt: t0},
	}
	motorway := []MotorwayJamRow{
		{Family: &ab, Road: "A8", ID: "w1", Lat: 48.701, Lon: 9.1, DistanceM: 50, DelayS: n(300), Start: s("2026-12-01T11:00:00Z")},
		{Family: &ab, Road: "A8", ID: "w2", Lat: 48.702, Lon: 9.1, DistanceM: 60, DelayS: n(120)},
		{Family: &ab, Road: "A8", ID: "w3", Lat: 48.702, Lon: 9.1, DistanceM: 70},
		{Family: &ab, Road: "A81", ID: "w4", Title: s("A81 | Zuffenhausen"), Subtitle: s(" "), Lat: 48.8, Lon: 9.1, DistanceM: 500, Start: s("bald")},
		{Family: &ab, Road: "A81", ID: "w5", Lat: 48.8, Lon: 9.1, DistanceM: 500, Start: s("2026-12-01T11:00:00Z")},
	}
	lines, twins, relayed := foldJams(police, motorway)
	if twins != 3 || relayed != 1 || len(lines) != 5 {
		t.Fatalf("%d twins %d relayed %+v", twins, relayed, lines)
	}
	bwLine := lines[0]
	if bwLine.ID != "traffic_bw:m1" || !slices.Equal(bwLine.Also, []string{"nms_events"}) || *bwLine.DelayS != 300 || *bwLine.QueueKm != 3 ||
		bwLine.Where != "A8 Stuttgart Richtung München, 3 km Stau " || *bwLine.Direction != "München" || !bwLine.Since.Equal(t0) {
		t.Errorf("bw %+v", bwLine)
	}
	if lines[1].ID != "autobahn:w4" || lines[1].Where != "A81 | Zuffenhausen" || lines[1].Since != nil || lines[2].ID != "autobahn:w5" ||
		lines[2].Where != "A81" || lines[2].Since == nil {
		t.Errorf("own %+v %+v", lines[1], lines[2])
	}
	if lines[3].Where != "—" || !lines[3].Since.Equal(*at(-5)) || len(lines[3].Roads) != 0 {
		t.Errorf("relay %+v", lines[3])
	}
}

// TestBuildJamsCountsAndRanks: each city's count of its folded set, the
// longest jams each once under its nearest city, the sources credited;
// nothing without the relay current.
func TestBuildJamsCountsAndRanks(t *testing.T) {
	nms, ab := "nms_events", "autobahn"
	berlin, hamburg := "1", "2"
	checked := t0.Add(-time.Minute)
	head := PoliceJamRow{City: 1, CurrentFeeds: []string{"traffic_sh", "nms_events"}, CheckedAt: &checked, PlaceID: &berlin}
	police := []PoliceJamRow{head, {City: 2, PlaceID: &hamburg}}
	jam := func(city int, id string, dist int, delay *int) MotorwayJamRow {
		return MotorwayJamRow{City: city, Family: &ab, Road: "A1", ID: id, DistanceM: dist, DelayS: delay, Total: 2}
	}
	pj := func(city int, id, text string, dist int) PoliceJamRow {
		r := head
		r.City, r.Family, r.ID, r.Text, r.DistanceM, r.Total, r.Lat = city, &nms, id, &text, dist, 2, float64(city)
		return r
	}
	police = append(police, pj(3, "q1", "5 km Stau", 10), pj(3, "q2", "Stau", 30))
	motorway := []MotorwayJamRow{jam(1, "w1", 100, n(600)), jam(1, "w2", 200, nil), jam(2, "w1", 50, n(600)), jam(2, "w3", 70, n(600))}
	f, seen := BuildJams(police, JamPoliceFamilies(), motorway, true, time.Hour)
	if !f.Current || len(f.Cities) != 10 || f.Cities[0].Count != 2 || *f.Cities[0].PlaceID != "1" || f.Cities[1].Count != 2 || f.Cities[2].Count != 2 ||
		f.Cities[3].Count != 0 || f.RVWD || !seen.At.Equal(checked) ||
		!slices.Equal(f.Families, []string{"nms_events", "traffic_sh", "autobahn", "bkg_gvisys"}) {
		t.Fatalf("%+v %+v", f, seen)
	}
	var order []string
	for _, l := range f.Longest {
		order = append(order, l.City+"/"+l.Line.ID)
	}
	want := []string{"muenchen/nms_events:q1", "hamburg/autobahn:w1", "hamburg/autobahn:w3", "muenchen/nms_events:q2", "berlin/autobahn:w2"}
	if !slices.Equal(order, want) {
		t.Errorf("longest %v", order)
	}
	var many []MotorwayJamRow
	for i := range 20 {
		many = append(many, jam(5, "x"+string(rune('a'+i)), i/2, nil))
	}
	if f, _ := BuildJams(police[:1], JamPoliceFamilies(), many, false, time.Hour); len(f.Longest) != JamCandidates || slices.Contains(f.Families, "autobahn") {
		t.Errorf("%d longest, %v", len(f.Longest), f.Families)
	}
	bw := head
	bw.CurrentFeeds = []string{"traffic_bw", "nms_events"}
	if f, _ := BuildJams([]PoliceJamRow{bw}, []string{"nms_events"}, nil, false, time.Hour); !f.Current || f.RVWD ||
		!slices.Equal(f.Families, []string{"nms_events", "bkg_gvisys"}) {
		t.Errorf("a current source not asked is credited: %+v", f)
	}
	if f, _ := BuildJams([]PoliceJamRow{bw}, JamPoliceFamilies(), nil, false, time.Hour); !f.RVWD {
		t.Errorf("the asked note source %+v", f)
	}
	if f, _ := BuildJams([]PoliceJamRow{bw}, []string{"traffic_bw"}, nil, false, time.Hour); f.Current {
		t.Errorf("the relay current but not asked %+v", f)
	}
	unplaced := bw
	unplaced.PlaceID = nil
	if f, _ := BuildJams([]PoliceJamRow{unplaced}, JamPoliceFamilies(), nil, false, time.Hour); slices.Contains(f.Families, "bkg_gvisys") || f.Cities[0].PlaceID != nil {
		t.Errorf("the gazetteer credited without a place %+v", f)
	}
	head.CurrentFeeds = []string{"traffic_bw"}
	if f, seen := BuildJams([]PoliceJamRow{head}, JamPoliceFamilies(), nil, true, time.Hour); f.Current || len(f.Cities) != 0 || !seen.At.IsZero() {
		t.Errorf("not current %+v", f)
	}
	if f, _ := BuildJams(nil, nil, nil, true, time.Hour); f.Current {
		t.Error("current without a read")
	}
}

// TestWithoutARelayNoFamilyIsTheNationwideOne: no source a police relay, none
// is named.
func TestWithoutARelayNoFamilyIsTheNationwideOne(t *testing.T) {
	none, _ := answers.NewSet(nil)
	before := answers.Use(none)
	defer answers.Use(before)
	if got := NationwideJamFamily(); got != "" {
		t.Errorf("%q", got)
	}
}
