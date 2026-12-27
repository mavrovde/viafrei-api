package now

import (
	"slices"
	"testing"
	"time"

	"github.com/mavrovde/viafrei-api/internal/domain/answers"
	"github.com/mavrovde/viafrei-api/internal/testkit/answerseed"
)

func s(v string) *string { return &v }

func n(v int) *int { return &v }

func f(v float64) *float64 { return &v }

func b(v bool) *bool { return &v }

var t0 = time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC)

func at(min int) *time.Time { v := t0.Add(time.Duration(min) * time.Minute); return &v }

func str(p *string) string {
	if p == nil {
		return "<nil>"
	}
	return *p
}

// TestKindOfReadsEachPublisher: the road operator's list by its kind, a
// warning of a jam type a jam; a message by its record type, a police jam
// message that is no jam now works or a restriction.
func TestKindOfReadsEachPublisher(t *testing.T) {
	cases := []struct {
		r    ReportRow
		want string
	}{
		{ReportRow{Origin: "autobahn", EventType: s("closure")}, "closure"},
		{ReportRow{Origin: "autobahn", EventType: s("webcam")}, "other"},
		{ReportRow{Origin: "autobahn"}, "other"},
		{ReportRow{Origin: "autobahn", EventType: s("warning"), AbnormalTrafficType: s("STATIONARY_TRAFFIC")}, "jam"},
		{ReportRow{Origin: "autobahn", EventType: s("warning"), AbnormalTrafficType: s("OTHER")}, "warning"},
		{ReportRow{Origin: "road_event", EventType: s("constructionWorks")}, "roadworks"},
		{ReportRow{Origin: "road_event", EventType: s("somethingElse")}, "other"},
		{ReportRow{Origin: "road_event"}, "other"},
		{ReportRow{Origin: "road_event", EventType: s("abnormalTraffic")}, "jam"},
		{ReportRow{Origin: "road_event", EventType: s("abnormalTraffic"), JamRecord: b(true)}, "jam"},
		{ReportRow{Origin: "road_event", EventType: s("abnormalTraffic"), JamRecord: b(false), WorksText: b(true)}, "roadworks"},
		{ReportRow{Origin: "road_event", EventType: s("abnormalTraffic"), JamRecord: b(false)}, "restriction"},
	}
	for _, c := range cases {
		if got := kindOf(c.r); got != c.want {
			t.Errorf("%+v: %s, want %s", c.r, got, c.want)
		}
	}
}

// TestAStrategyIsARecommendation: the record type of a strategy is one
// of a source of strategies alone; another source restricts by it, and another
// type of that source keeps its kind.
func TestAStrategyIsARecommendation(t *testing.T) {
	was := answers.Use(answerseed.Set(answers.Registered{Source: "centre", Answers: []byte(`{"strategy": true}`)}, answers.Registered{Source: "works"}))
	t.Cleanup(func() { answers.Use(was) })
	for _, c := range []struct {
		source string
		record *string
		want   string
	}{{"centre", s("generalNetworkManagement"), "recommendation"}, {"works", s("generalNetworkManagement"), "restriction"}, {"centre", s("accident"), "accident"}, {"centre", nil, EventTypeKind(nil)}} {
		if e := EventOf(ReportRow{Origin: "road_event", Source: c.source, EventType: c.record}); e.Kind != c.want || c.want == "recommendation" && e.Band <= bands["restriction"] {
			t.Errorf("%s %v: %+v, want %s", c.source, str(c.record), e, c.want)
		}
	}
}

// TestEventOfSaysWhat: the title, else the record type, else the kind.
func TestEventOfSaysWhat(t *testing.T) {
	if e := EventOf(ReportRow{Origin: "road_event", EventType: s("accident")}); e.What != "accident" || e.Kind != "accident" {
		t.Errorf("%+v", e)
	}
	if e := EventOf(ReportRow{Origin: "autobahn"}); e.What != "other" {
		t.Errorf("%+v", e)
	}
}

// TestNormalRoadWritesOneForm: upper case, no spaces, dots or hyphens, no
// leading zeros; nothing for no road.
func TestNormalRoadWritesOneForm(t *testing.T) {
	for in, want := range map[string]string{"a 007": "A7", "B.27-a": "B27A", "A1": "A1", "Ring": "RING"} {
		if got := normalRoad(&in); got == nil || *got != want {
			t.Errorf("%q: %v, want %s", in, str(got), want)
		}
	}
	if normalRoad(nil) != nil || normalRoad(s(" .-")) != nil {
		t.Error("no road is a road")
	}
}

// TestTopReportsRanksCollapsesAndCaps: the bands in order, a long jam
// before roadworks, the longer delay then the newer start; one event
// published twice kept once from the source of precedence with the other
// credited; at most two a road and ten in all.
func TestTopReportsRanksCollapsesAndCaps(t *testing.T) {
	row := func(src, key, kind, road string, since *time.Time, delay *int) ReportRow {
		return ReportRow{Origin: "road_event", Source: src, SourceID: src, SourceKey: key, EventType: s(kind), Road: s(road), Since: since, DelayS: delay,
			Title: s(key), Lon: f(9), Lat: f(50), LastSeen: t0}
	}
	rows := []ReportRow{
		row("x", "warn", "vehicleObstruction", "A1", at(0), nil),
		row("x", "works", "constructionWorks", "A2", at(0), nil),
		row("x", "longjam", "abnormalTraffic", "A3", at(0), n(900)),
		row("x", "jam", "abnormalTraffic", "A4", at(0), n(60)),
		row("x", "acc", "accident", "A5", at(0), nil),
		row("x", "jam-old", "abnormalTraffic", "A4", at(-30), n(60)),
		row("x", "jam-nodelay", "abnormalTraffic", "A6", at(0), nil),
		row("x", "jam-nostart", "abnormalTraffic", "A7", nil, n(60)),
	}
	var keys []string
	for _, e := range TopReports(rows) {
		keys = append(keys, e.What)
	}
	want := []string{"acc", "longjam", "works", "jam", "jam-old", "jam-nostart", "jam-nodelay", "warn"}
	if !slices.Equal(keys, want) {
		t.Errorf("ranked %v, want %v", keys, want)
	}
	// Two sources of one event near each other: the road operator is kept and the message credited; a
	// message of precedence takes the place of the federal works list's copy, which it credits; a
	// third copy on the road is past its two.
	closure := func(src, key, title string, lon float64, since *time.Time) ReportRow {
		return ReportRow{Origin: "autobahn", Source: src, SourceID: src, SourceKey: key, EventType: s("closure"), Road: s("A9"), Since: since,
			Title: s(title), Lon: f(lon), Lat: f(50), LastSeen: t0}
	}
	top := TopReports([]ReportRow{
		closure("nms_events", "n1", "Sperrung", 9.0, at(0)),
		closure("autobahn", "a1", "A9 Vollsperrung", 9.001, at(5)),
		closure("roadworks_bast", "b1", "sperrung", 9.5, at(1)),
		closure("nms_events", "n2", "anders", 9.5, at(2)),
		closure("bab_messages", "m1", "anders", 9.5, at(-60)),
	})
	if len(top) != 2 || top[0].Source != "autobahn" || !slices.Equal(top[0].Also, []string{"nms_events"}) ||
		top[1].Source != "nms_events" || !slices.Equal(top[1].Also, []string{"roadworks_bast"}) {
		t.Errorf("collapsed %+v", top)
	}
	// A later copy of precedence takes the kept copy's place and credits it.
	top = TopReports([]ReportRow{
		closure("roadworks_bast", "b1", "Sperrung", 9.0, at(5)),
		closure("autobahn", "a1", "Sperrung", 9.0, at(0)),
		closure("bab_messages", "m1", "Sperrung", 9.0, at(1)),
	})
	if len(top) != 1 || top[0].Source != "autobahn" || !slices.Equal(top[0].Also, []string{"bab_messages", "roadworks_bast"}) {
		t.Errorf("replaced %+v", top)
	}
	var many []ReportRow
	for i := range 30 {
		many = append(many, row("x", "k"+string(rune('a'+i)), "accident", "A"+string(rune('a'+i%15)), at(-i), nil))
	}
	if top := TopReports(many); len(top) != ReportCount {
		t.Errorf("%d reports", len(top))
	}
	noRoad := row("x", "free", "accident", "", at(0), nil)
	noRoad.Road = nil
	if top := TopReports([]ReportRow{noRoad, noRoad}); len(top) != 2 {
		t.Errorf("roadless %+v", top)
	}
}

// TestSameEventNeedsOneRoadBandAndStart: the same words, or two sources'
// points within a kilometre; never without starts, points or a road.
func TestSameEventNeedsOneRoadBandAndStart(t *testing.T) {
	a := Event{Road: s("A1"), Band: 0, Since: at(0), What: "x", Source: "s1", Lat: f(50), Lon: f(9)}
	cases := []struct {
		name string
		edit func(*Event)
		want bool
	}{
		{"same words", func(*Event) {}, true},
		{"other road", func(e *Event) { e.Road = s("A2") }, false},
		{"no road", func(e *Event) { e.Road = nil }, false},
		{"other band", func(e *Event) { e.Band = 1 }, false},
		{"no start", func(e *Event) { e.Since = nil }, false},
		{"started later", func(e *Event) { e.Since = at(11) }, false},
		{"other words, one source", func(e *Event) { e.What = "y" }, false},
		{"other words, no point", func(e *Event) { e.What, e.Source, e.Lat = "y", "s2", nil }, false},
		{"other words, near", func(e *Event) { e.What, e.Source = "y", "s2" }, true},
		{"other words, far", func(e *Event) { e.What, e.Source, e.Lon = "y", "s2", f(9.1) }, false},
	}
	for _, c := range cases {
		e := a
		c.edit(&e)
		if got := sameEvent(a, e); got != c.want {
			t.Errorf("%s: %v", c.name, got)
		}
	}
}

// TestTitlePartsTakeOutTheRoadAndReferences: a stretch after a pipe, the
// words without the road number, work orders and trailing references.
func TestTitlePartsTakeOutTheRoadAndReferences(t *testing.T) {
	cases := []struct {
		road, title, section, what string
	}{
		{"A97", "A97 | Musterau-Nord - Musterau-Süd", "Musterau-Nord - Musterau-Süd", "<nil>"},
		{"A97", "Sperrung | Musterau - Südheim", "Musterau - Südheim", "Sperrung"},
		{"A1", "x | null", "<nil>", "x | null"},
		{"A97", "A97 - Fahrbahnverbreiterung - AlD 9004", "<nil>", "Fahrbahnverbreiterung"},
		{"A97", "A97 -- Bauarbeiten -- 2099-000001_x", "<nil>", "Bauarbeiten"},
		{"Ring", "  n/a ", "<nil>", "<nil>"},
		{"A1", "", "<nil>", "<nil>"},
	}
	for _, c := range cases {
		p := titlePartsOf(&c.road, c.title)
		if str(p.Section) != c.section || str(p.What) != c.what {
			t.Errorf("%q: section %s what %s", c.title, str(p.Section), str(p.What))
		}
	}
	if p := titlePartsOf(nil, "A1 Stau"); str(p.What) != "A1 Stau" {
		t.Errorf("no road: %s", str(p.What))
	}
}

// TestEventTitleIsEmptyForARecordType: a title that is only the record
// type, the kind or a camel-case type says nothing.
func TestEventTitleIsEmptyForARecordType(t *testing.T) {
	for _, e := range []Event{{What: "accident", EventType: s("accident")}, {What: "jam", Kind: "jam"}, {What: "roadOrCarriagewayOrLaneManagement"}} {
		if eventTitle(e) != "" {
			t.Errorf("%+v has a title", e)
		}
	}
	if eventTitle(Event{What: "Stau"}) != "Stau" {
		t.Error("a title lost")
	}
}

// TestDirectionAndWhereReadThePublisher: from and to of an arrow; the
// extent, else the referents.
func TestDirectionAndWhereReadThePublisher(t *testing.T) {
	if d := directionOf(s("Bonn -> Köln")); d == nil || d.From != "Bonn" || d.To != "Köln" {
		t.Errorf("%+v", d)
	}
	if directionOf(nil) != nil || directionOf(s("Bonn")) != nil || directionOf(s("  -> Köln")) != nil {
		t.Error("a direction of nothing")
	}
	cases := []struct {
		e    Event
		want string
	}{
		{Event{Extent: s("3 km")}, "3 km"},
		{Event{Extent: s(" "), ReferentFrom: s("a"), ReferentTo: s("b")}, "a → b"},
		{Event{ReferentFrom: s("a"), ReferentTo: s(" a")}, "a"},
		{Event{ReferentFrom: s("a")}, "a"},
		{Event{ReferentTo: s("b")}, "b"},
		{Event{}, "<nil>"},
	}
	for _, c := range cases {
		if got := str(whereText(c.e)); got != c.want {
			t.Errorf("%+v: %s", c.e, got)
		}
	}
}

// TestPlaceOfSaysWhereOrWhyNot: the stretch, the second line, the nearest
// junction, or none and why.
func TestPlaceOfSaysWhereOrWhyNot(t *testing.T) {
	located := Event{Key: "k", Source: "autobahn", Road: s("A1"), Lon: f(9), Lat: f(50), What: "Sperrung"}
	read := PlacesNear{Read: true, Loaded: true, Asked: map[string]bool{"k": true}, Found: map[string]Near{}}
	found := PlacesNear{Read: true, Asked: map[string]bool{"k": true}, Found: map[string]Near{"k": {Name: "AS Holz", Metres: 300}}}
	cases := []struct {
		name string
		e    Event
		near PlacesNear
		kind string
		why  string
	}{
		{"section", Event{What: "A1 | Holz - Kamp"}, read, PlaceSection, ""},
		{"note", Event{What: "x", Subtitle: s("AS Holz (aus Richtung Kamp)")}, read, PlaceNote, ""},
		{"no coordinates", Event{What: "x", Subtitle: s("Bonn -> Köln")}, read, PlaceNone, WhyNoCoordinates},
		{"not attributable", func() Event { e := located; e.Source = "nms_events"; return e }(), read, PlaceNone, WhyGazetteerNotAllowed},
		{"unread", located, PlacesNear{}, PlaceNone, WhyLookupUnavailable},
		{"unasked", located, PlacesNear{Read: true}, PlaceNone, WhyLookupUnavailable},
		{"found", located, found, PlaceJunction, ""},
		{"none near", located, read, PlaceNone, WhyNoPlaceNearby},
		{"not loaded", located, PlacesNear{Read: true, Asked: map[string]bool{"k": true}}, PlaceNone, WhyGazetteerNotLoaded},
	}
	for _, c := range cases {
		p := placeOf(c.e, c.near)
		if p.Kind != c.kind || c.why != "" && str(p.Why) != c.why {
			t.Errorf("%s: %+v why %s", c.name, p, str(p.Why))
		}
	}
}

// TestExitSlugsFollowTheNamedJunctions: each named end of a stretch, the
// junction of a second line or the nearest junction by name, the kind
// telling two of one name apart, a name two share none, a sentence none.
func TestExitSlugsFollowTheNamedJunctions(t *testing.T) {
	seg := func(no, name string) string { return "exit-" + no + "-" + name }
	x := ExitIndexOf([]Junction{
		{Road: "A1", No: "1", Name: "Holz", Subtype: 3},
		{Road: "A1", No: "2", Name: "Kamp", Subtype: 3},
		{Road: "A1", No: "3", Name: "Kamp", Subtype: 1},
		{Road: "A1", No: "4", Name: "Kamp", Subtype: 1},
		{Road: "A1", No: "5", Name: "Holz", Subtype: 3},
		{Road: "A1", No: "6", Name: "Dorf", Subtype: 0},
		{Road: "A1", No: "6", Name: "Dorf", Subtype: 0},
		{Road: "A1", No: "", Name: " "},
	}, seg)
	slugs := func(road *string, p Place) []string {
		var out []string
		for _, v := range x.slugsOf(road, p) {
			out = append(out, str(v))
		}
		return out
	}
	cases := []struct {
		p    Place
		want []string
	}{
		{Place{Kind: PlaceSection, Text: s("AS Holz - Dorf (A1)")}, []string{"exit-1-Holz", "exit-6-Dorf"}},
		{Place{Kind: PlaceSection, Text: s("Holz - Kamp")}, []string{"<nil>", "<nil>"}},
		{Place{Kind: PlaceSection, Text: s("AK Kamp – Sperrung")}, nil},
		{Place{Kind: PlaceSection, Text: s("Holz bis Kamp")}, nil},
		{Place{Kind: PlaceNote, Text: s("AK Kamp (aus Richtung Holz)")}, []string{"exit-3-Kamp"}},
		{Place{Kind: PlaceNote, Text: s("Dorf (in Richtung Holz) nach A2")}, []string{"exit-6-Dorf"}},
		{Place{Kind: PlaceNote, Text: s("Fahrbahn erneuert")}, nil},
		{Place{Kind: PlaceJunction, Name: s("AS Kamp")}, []string{"exit-2-Kamp"}},
		{Place{Kind: PlaceNone}, nil},
	}
	for _, c := range cases {
		if got := slugs(s("A1"), c.p); !slices.Equal(got, c.want) {
			t.Errorf("%s: %v, want %v", str(c.p.Text)+str(c.p.Name), got, c.want)
		}
	}
	if got := slugs(nil, Place{Kind: PlaceJunction, Name: s("Holz")}); !slices.Equal(got, []string{"<nil>"}) {
		t.Errorf("no road: %v", got)
	}
	if _, ok := noteJunction(" (aus Richtung Holz)"); ok {
		t.Error("a note without a junction")
	}
}

// TestBuildReportsMakesTheTile: each ranked event with its words, place,
// direction and exit pages, credited once per family, seen at the newest.
func TestBuildReportsMakesTheTile(t *testing.T) {
	top := []Event{
		{Key: "a", Source: "autobahn", Kind: "closure", What: "A1 | Holz - Kamp", Road: s("A1"), Subtitle: s("Nord -> Süd"),
			Lon: f(9), Lat: f(50), ByCode: true, LastSeen: t0.Add(-time.Minute), Also: []string{"nms_events"}},
		{Key: "b", Source: "nms_events", Kind: "jam", What: "Stau", Road: s("A2"), LastSeen: t0},
	}
	x := ExitIndexOf([]Junction{{Road: "A1", No: "1", Name: "Holz", Subtype: 3}}, func(no, name string) string { return no + name })
	fig, seen := BuildReports(top, PlacesNear{Read: true}, &x, time.Hour)
	if len(fig.Items) != 2 || !fig.Items[0].ByCode || fig.Items[1].ByCode || fig.Items[0].Rank != 1 || fig.Items[0].Direction == nil || fig.Items[0].Lat == nil || fig.Items[1].Lat != nil ||
		len(fig.Items[0].Place.ExitSlugs) != 2 || str(fig.Items[0].Place.ExitSlugs[0]) != "1Holz" || fig.Items[1].Also == nil ||
		!seen.At.Equal(t0) || seen.StaleAfter != time.Hour || !fig.ExitSlugsShown() ||
		!slices.Equal(fig.ReportFamiliesShown(), []string{"autobahn", "nms_events"}) || str(fig.Items[1].What) != "Stau" {
		t.Errorf("%+v %+v", fig, seen)
	}
	fig, _ = BuildReports(top, PlacesNear{Read: true}, nil, time.Hour)
	if len(fig.Items[0].Place.ExitSlugs) != 0 || fig.ExitSlugsShown() {
		t.Errorf("without exits %+v", fig.Items[0].Place)
	}
}

// TestNearOfKeepsTheNamersJunctions: a junction of a source that may name
// it, found for the asked event of its place; a row out of the list, of
// another source or without a name found nothing.
func TestNearOfKeepsTheNamersJunctions(t *testing.T) {
	asked := []Event{{Key: "a"}, {Key: "b"}, {Key: "c"}}
	p := NearOf(asked, []NearRow{
		{Ord: 1, Name: s("AS Holz"), Source: s("autobahn"), Metres: n(10), Loaded: true},
		{Ord: 2, Name: s("AS Kamp"), Source: s("osm"), Metres: n(10)},
		{Ord: 3},
		{Ord: 4, Name: s("x"), Source: s("autobahn"), Metres: n(1)},
	})
	if !p.Read || !p.Loaded || len(p.Asked) != 3 || len(p.Found) != 1 || p.Found["a"].Name != "AS Holz" {
		t.Errorf("%+v", p)
	}
}

func TestTitlePartsOfIsTheSplitItself(t *testing.T) {
	road := "A1"
	if p, q := TitlePartsOf(&road, "A1 | Nord - Süd"), titlePartsOf(&road, "A1 | Nord - Süd"); str(p.Section) != str(q.Section) || str(p.Section) != "Nord - Süd" || p.What != q.What {
		t.Errorf("%+v %+v", p, q)
	}
}

// TestAReportWithoutATitleStatesNoVerbatimWords: a report whose publisher
// gives no title has its record type as What, a key and never words, so
// the report states nothing verbatim; one with a title states the title.
func TestAReportWithoutATitleStatesNoVerbatimWords(t *testing.T) {
	top := []Event{{Key: "a", Source: "x", Kind: "closure", What: "CLOSURE", Untitled: true}, {Key: "b", Source: "x", Kind: "closure", What: "Sperrung"}}
	fig, _ := BuildReports(top, PlacesNear{Read: true}, nil, time.Hour)
	if len(fig.Items) != 2 || fig.Items[0].WhatVerbatim != "" || fig.Items[1].WhatVerbatim != "Sperrung" {
		t.Errorf("verbatim: %+v", fig.Items)
	}
}
