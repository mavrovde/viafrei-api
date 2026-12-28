package roads

import (
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/mavrovde/viafrei-api/internal/domain/ampel"
	"github.com/mavrovde/viafrei-api/internal/domain/answers"
	"github.com/mavrovde/viafrei-api/internal/domain/now"
	"github.com/mavrovde/viafrei-api/internal/testkit/answerseed"
)

// msgRow is a message row of family at the point, of the event type, with
// its publication id.
func msgRow(family, id, eventType string, lat, lon float64, set ...func(*MessageRow)) MessageRow {
	seen := time.Date(2026, 12, 6, 8, 0, 0, 0, time.UTC)
	r := MessageRow{ReportRow: now.ReportRow{Origin: "road_event", Source: family, SourceID: "s", SourceKey: id, EventType: sp(eventType), Lat: &lat, Lon: &lon, LastSeen: seen}}
	for _, f := range set {
		f(&r)
	}
	return r
}

func withRoad(road string) func(*MessageRow)  { return func(r *MessageRow) { r.Road = sp(road) } }
func withTitle(t string) func(*MessageRow)    { return func(r *MessageRow) { r.Title = sp(t) } }
func withPlace(t string) func(*MessageRow)    { return func(r *MessageRow) { r.PlaceText = sp(t) } }
func withDetail(t string) func(*MessageRow)   { return func(r *MessageRow) { r.DetailText = sp(t) } }
func withSubtitle(t string) func(*MessageRow) { return func(r *MessageRow) { r.Subtitle = sp(t) } }
func withTwin(t string) func(*MessageRow)     { return func(r *MessageRow) { r.TwinOf = sp(t) } }

func eventsOf(rows ...MessageRow) []MessageEvent {
	e, _ := MessageEventsOf(rows)
	return e
}

// The read's rows ranked as the page ranks them (band, delay, start, key),
// cut at MessagesMax; the publisher's words cleaned, a signed detour only
// for a rerouting with a vehicle scope, a publication id only for a
// publisher's row.
func TestMessageEventsOf(t *testing.T) {
	d := 600
	rows := []MessageRow{
		msgRow("traffic_bw", "w", "roadworks", 48, 9, withPlace("  A8   Stuttgart \t"), withDetail(" ")),
		msgRow("traffic_bw", "a", "accident", 48, 9, func(r *MessageRow) { r.DelayS = &d }),
		msgRow("traffic_bw", "r", "reroutingManagement", 48, 9, func(r *MessageRow) { r.DetourVia = sp(" A7 ,  B10 "); r.DetourVehicles = new(true) }),
		msgRow("traffic_bw", "n", "reroutingManagement", 48, 9),
		{ReportRow: now.ReportRow{Origin: "autobahn", Source: "autobahn", SourceID: "x", SourceKey: "k", EventType: sp("closure")}},
	}
	e, cut := MessageEventsOf(rows)
	if cut || len(e) != 5 || e[0].Source != "autobahn" || e[0].PublicationID != nil || e[0].Rank != 1 || e[1].Kind != "accident" || e[4].Rank != 5 {
		t.Fatalf("ranked %+v %v", e, cut)
	}
	byID := map[string]MessageEvent{}
	for _, x := range e[1:] {
		byID[*x.PublicationID] = x
	}
	if w := byID["w"]; *w.PlaceText != "A8 Stuttgart" || w.DetailText != nil {
		t.Errorf("words %+v", w)
	}
	if r := byID["r"]; r.Detour == nil || *r.Detour.Via != "A7 , B10" || !r.Detour.VehiclesOnly || byID["n"].Detour != nil {
		t.Errorf("detour %+v %+v", r.Detour, byID["n"].Detour)
	}
	many := make([]MessageRow, MessagesMax+1)
	for i := range many {
		many[i] = msgRow("traffic_bw", "x", "roadworks", 48, 9)
	}
	if e, cut = MessageEventsOf(many); !cut || len(e) != MessagesMax {
		t.Errorf("cut %d %v", len(e), cut)
	}
	if cleanWords(nil) != nil {
		t.Error("nil words")
	}
}

// A row is the motorway's when filed under its number, or when its place
// words (else its title) start with it, never a longer number.
func TestNamesMotorway(t *testing.T) {
	for _, c := range []struct {
		road string
		row  MessageRow
		want bool
	}{
		{"A7", msgRow("nms_events", "1", "accident", 0, 0, withRoad("A 07")), true},
		{"A7", msgRow("nms_events", "1", "accident", 0, 0, withRoad("A70")), false},
		{"a 7", msgRow("nms_events", "1", "accident", 0, 0, withPlace("A7 Hamburg Richtung Hannover")), true},
		{"A7", msgRow("nms_events", "1", "accident", 0, 0, withPlace("BAB 7: Unfall")), true},
		{"A7", msgRow("nms_events", "1", "accident", 0, 0, withPlace("A 7")), true},
		{"A7", msgRow("nms_events", "1", "accident", 0, 0, withPlace("A70 Schweinfurt")), false},
		{"A7", msgRow("nms_events", "1", "accident", 0, 0, withPlace("Hamburg, A7")), false},
		{"A7", msgRow("nms_events", "1", "accident", 0, 0, withPlace("   "), withTitle(" A7 Unfall")), true},
		{"A7", msgRow("nms_events", "1", "accident", 0, 0, withTitle("Unfall")), false},
		{"B7", msgRow("nms_events", "1", "accident", 0, 0, withRoad("B7")), false},
	} {
		if got := namesMotorway(c.road, eventsOf(c.row)[0]); got != c.want {
			t.Errorf("%s %+v: %v", c.road, c.row, got)
		}
	}
}

// The relay rule: a copy folds into its origin's row; a relayed message
// folds into the Land row listing it, else is left to the Land answering
// where it lies (by its id's Land, else the nearest municipality, else
// nowhere known); a jam or another Land's message stays; a closure's
// signed detour is no row.
func TestApplyRelayRule(t *testing.T) {
	events := eventsOf(
		msgRow("traffic_lms_berlin", "B1", "accident", 52.5, 13.4),
		msgRow("traffic_berlin", "B1", "accident", 52.5, 13.4),
		msgRow("viz_berlin", "V1", "roadworks", 52.5, 13.4, withTwin("B1")),
		msgRow("nms_events", "B1", "accident", 52.5, 13.4),
		msgRow("nms_events", "LMS/r_LMS/1_LMS-TH/58", "accident", 53.5, 10.0),
		msgRow("nms_events", "x1", "accident", 52.4, 13.3),
		msgRow("nms_events", "x2", "accident", 50.0, 8.0),
		msgRow("nms_events", "x3", "abnormalTraffic", 52.4, 13.3),
		msgRow("nms_events", "x4", "accident", 0, 0, func(r *MessageRow) { r.Lat, r.Lon = nil, nil }),
		MessageRow{ReportRow: now.ReportRow{Origin: "autobahn", Source: "autobahn", SourceID: "a", SourceKey: "k", EventType: sp("closure")}},
		msgRow("sperrinfosys_sn", "S1/umleitung", "reroutingManagement", 51, 13, func(r *MessageRow) { r.DetourVehicles = new(false) }),
	)
	munis := []RelayMuni{{AGS: "11000000", X: 13.4, Y: 52.5}, {AGS: "06412000", X: 8.0, Y: 50.0}}
	out, told := applyRelayRule(events, munis)
	srcs := []string{}
	for _, e := range out {
		srcs = append(srcs, e.Source+":"+e.publication())
	}
	// x1 (Berlin by municipality), the Hamburg relay (by its id… Hamburg is no answering Land: kept), x4 (no point) told
	want := []string{"autobahn:", "nms_events:LMS/r_LMS/1_LMS-TH/58", "nms_events:x2", "traffic_lms_berlin:B1", "nms_events:x3"}
	if !slices.Equal(srcs, want) || told != 2 {
		t.Fatalf("rows %v told %d", srcs, told)
	}
	lms := out[3]
	// the twin's copy folds into the Senate row, itself folded: the platform credits it nowhere
	if !slices.Equal(lms.Also, []string{"nms_events", "traffic_berlin"}) {
		t.Errorf("carried %v", lms.Also)
	}
	if hh := out[1]; !slices.Equal(hh.Origins, []string{"polizei_hamburg_lms"}) {
		t.Errorf("origin %v", hh.Origins)
	}
	// a relayed message whose Land's own row lists it, with its origin
	ev := eventsOf(msgRow("traffic_sh", "LMS/r_LMS/2_LMS-TH/58", "accident", 54, 10), msgRow("nms_events", "LMS/r_LMS/2_LMS-TH/58", "accident", 54, 10))
	if out, told = applyRelayRule(ev, nil); len(out) != 1 || told != 0 || !slices.Equal(out[0].Origins, []string{"polizei_hamburg_lms"}) || !slices.Equal(out[0].Also, []string{"nms_events"}) {
		t.Errorf("listed %+v %d", out, told)
	}
	// with no Land answering every relayed message stays
	if out, told = applyRelayRule(eventsOf(msgRow("nms_events", "y", "accident", 52, 13)), nil); len(out) != 1 || told != 0 {
		t.Errorf("no land %+v %d", out, told)
	}
	// an id naming its Land is told without a municipality
	ev = eventsOf(msgRow("traffic_bw", "b", "accident", 48, 9), msgRow("nms_events", "z BW LMS-BW", "accident", 48, 9))
	if out, told = applyRelayRule(ev, nil); len(out) != 1 || told != 1 {
		t.Errorf("by id %+v %d", out, told)
	}
	// a relay copy whose own id a Land row lists, the copy's origin present: the lister becomes the origin
	ev = eventsOf(msgRow("traffic_lms_berlin", "C", "accident", 52.5, 13.4), msgRow("traffic_berlin", "C", "accident", 52.5, 13.4), msgRow("nms_events", "C", "accident", 52.5, 13.4))
	if out, _ = applyRelayRule(ev, nil); len(out) != 1 || out[0].Source != "traffic_lms_berlin" || !slices.Equal(out[0].Also, []string{"nms_events", "traffic_berlin"}) {
		t.Errorf("lister moved %+v", out)
	}
}

// A relay that repeats several Länder's messages by their id (#599) folds each
// into the row of whichever it repeats, not the first named alone, and keeps
// the author it names; a message whose Land's row is not in the answer, a jam
// too, stays the relay's.
func TestARelayMayRepeatSeveralSources(t *testing.T) {
	before := answers.Use(answerseed.Set(answers.Registered{Source: "invented_relay", Answers: []byte(`{"police": "relay", "scope": "national", "reads": ["motorway_messages"],
		"copies": [{"by": "id", "source": "invented_a"}, {"by": "id", "source": "invented_b"}], "relayed": [{"id_pattern": "^b-", "credit": "invented_author", "land": "07"}]}`)}))
	defer answers.Use(before)
	out, told := applyRelayRule(eventsOf(
		msgRow("invented_a", "a-1", "accident", 52, 13), msgRow("invented_b", "b-1", "accident", 48, 9),
		msgRow("invented_relay", "a-1", "accident", 52, 13), msgRow("invented_relay", "b-1", "accident", 48, 9),
		msgRow("invented_relay", "b-2", "accident", 48, 9), msgRow("invented_relay", "a-3", "abnormalTraffic", 52, 13)), nil)
	got := map[string]MessageEvent{}
	for _, e := range out {
		got[e.Source+":"+e.publication()] = e
	}
	if len(out) != 4 || told != 0 {
		t.Fatalf("%d rows, %d told: %v", len(out), told, got)
	}
	for _, k := range []string{"invented_a:a-1", "invented_b:b-1"} {
		if !slices.Equal(got[k].Also, []string{"invented_relay"}) {
			t.Errorf("%s is also of %v", k, got[k].Also)
		}
	}
	if !slices.Equal(got["invented_b:b-1"].Origins, []string{"invented_author"}) || got["invented_a:a-1"].Origins != nil {
		t.Errorf("authors %v and %v", got["invented_b:b-1"].Origins, got["invented_a:a-1"].Origins)
	}
	for _, k := range []string{"invented_relay:b-2", "invented_relay:a-3"} {
		if _, kept := got[k]; !kept {
			t.Errorf("%s is gone: %v", k, got)
		}
	}
}

// What the relay rule asks of the gazetteer: the relayed messages' points
// when a Land answers and one relayed message names no Land.
func TestRelayMuniAsk(t *testing.T) {
	if _, _, ok := RelayMuniAsk(eventsOf(msgRow("nms_events", "x", "accident", 52, 13))); ok {
		t.Error("no land answers")
	}
	if _, _, ok := RelayMuniAsk(eventsOf(msgRow("traffic_bw", "b", "accident", 48, 9), msgRow("nms_events", "z BW LMS-BW", "accident", 48, 9))); ok {
		t.Error("every relayed message names its Land")
	}
	lons, lats, ok := RelayMuniAsk(eventsOf(
		msgRow("traffic_bw", "b", "accident", 48, 9), msgRow("viz_berlin", "v", "accident", 52, 13),
		msgRow("nms_events", "x", "accident", 48.5, 9.5), msgRow("nms_events", "j", "abnormalTraffic", 48.6, 9.6),
		msgRow("traffic_nrw", "n", "accident", 51, 7),
		msgRow("nms_events", "q", "accident", 0, 0, func(r *MessageRow) { r.Lat = nil })))
	if !ok || !slices.Equal(lons, []float64{9.5}) || !slices.Equal(lats, []float64{48.5}) {
		t.Errorf("ask %v %v %v", lons, lats, ok)
	}
}

// The nearest municipality by the scaled degrees, a tie to the smaller key.
func TestNearestMuniAGS(t *testing.T) {
	if nearestMuniAGS(nil, 50, 8) != "" {
		t.Error("none")
	}
	m := []RelayMuni{{AGS: "09", X: 8.1, Y: 50}, {AGS: "06", X: 7.9, Y: 50}, {AGS: "05", X: 9, Y: 51}}
	if got := nearestMuniAGS(m, 50, 8); got != "06" {
		t.Errorf("tie %s", got)
	}
}

func TestRelayKeysAndClosures(t *testing.T) {
	if relayKeysOf("sperrinfosys_sn", sp("a"), nil) != nil || !slices.Equal(relayKeysOf("sperrinfosys_sn", sp("a"), sp("o")), []string{"o"}) {
		t.Error("place twin")
	}
	if !slices.Equal(relayKeysOf("viz_berlin", sp("a"), sp("o")), []string{"a", "o"}) || !slices.Equal(relayKeysOf("viz_berlin", sp("a"), sp("a")), []string{"a"}) ||
		relayKeysOf("traffic_bw", nil, nil) != nil || !slices.Equal(relayKeysOf("viz_berlin", nil, sp("o")), []string{"o"}) {
		t.Error("node twin")
	}
	if detourClosureID("traffic_bw", sp("x/umleitung")) != nil || detourClosureID("sperrinfosys_sn", nil) != nil || detourClosureID("sperrinfosys_sn", sp("x")) != nil ||
		*detourClosureID("sperrinfosys_sn", sp("x/umleitung")) != "x" {
		t.Error("closure id")
	}
	if relayOriginLandOf("traffic_bw", "a_LMS-TH/58") != "" || relayOriginLandOf("traffic_hamburg", "a_LMS-HB/64") != "04" || relayOriginLandOf("nms_events", "plain") != "" {
		t.Error("origin land")
	}
	// A relay whose source states whose messages it carries, and their Land.
	before := answers.Use(answerseed.Set(answers.Registered{Source: "invented_relay", Answers: []byte(`{"police": "relay", "relayed": [{"id_pattern": "^x-", "credit": "x", "land": "07"}, {"id_pattern": "^y-", "credit": "y"}]}`)}))
	defer answers.Use(before)
	if a, b := relayOriginLandOf("invented_relay", "x-1"), relayOriginLandOf("invented_relay", "y-1"); a != "07" || b != "" {
		t.Errorf("a stated Land %q, none stated %q", a, b)
	}
}

// The site fold's words, keys and directions.
func TestSiteFold(t *testing.T) {
	if siteWords(nil) != "" || siteWords(sp("Sperrung der A7 zwischen Größe-Brücke und Süd, Richtung Nord")) != "brucke grosse nord sperrung sud" &&
		siteWords(sp("Sperrung der A7 zwischen Größe-Brücke und Süd, Richtung Nord")) != "brucke große nord sperrung sud" {
		t.Errorf("words %q", siteWords(sp("Sperrung der A7 zwischen Größe-Brücke und Süd, Richtung Nord")))
	}
	e := eventsOf(msgRow("traffic_bw", "1", "roadworks", 48, 9, withRoad("A8"), withTitle("Baustelle Leonberg")))[0]
	if k := roadSiteKey(e); k == nil || *k != "works|A8|baustelle leonberg" {
		t.Errorf("key %v", k)
	}
	e = eventsOf(msgRow("traffic_bw", "1", "roadworks", 48, 9, withPlace("Hauptstraße")))[0]
	if k := roadSiteKey(e); k == nil || *k != "works||hauptstraße" {
		t.Errorf("street key %v", k)
	}
	if roadSiteKey(eventsOf(msgRow("traffic_bw", "1", "accident", 48, 9))[0]) != nil || roadSiteKey(eventsOf(msgRow("traffic_bw", "1", "roadworks", 48, 9))[0]) != nil {
		t.Error("no key")
	}
	for in, want := range map[string]string{"Hamburg  --> Hannover": "Hamburg → Hannover", "a->b": "a → b", "nichts": "", strings.Repeat("x", 99) + "->b": ""} {
		if got := subtitleDirection(sp(in)); got != want {
			t.Errorf("direction %q: %q", in, got)
		}
	}
	if subtitleDirection(nil) != "" {
		t.Error("nil direction")
	}
}

func TestEndsSwapped(t *testing.T) {
	a := "Straße zwischen Wörth am Rhein und B9, Kieswerk Baustelle, gesperrt"
	b := "Straße zwischen B9, Kieswerk und Wörth am Rhein Baustelle, gesperrt"
	for _, c := range []struct {
		a, b string
		want bool
	}{
		{a, b, true},
		{a, a, false},
		{a, b + "!", false},
		{"Straße  zw. X u. Y gesperrt", "Straße zw. Y u. X gesperrt", true},
		{"Straße ZWISCHEN X und Y", "Straße ZWISCHEN Y und X", true},
		{"Xzwischen A und B", "Xzwischen B und A", false},
		{"Weg zwischen A und B", "Pfad zwischen B und A", false},
		{"Weg zwischen A und B", "Ort zwischen B und A", false},
		{"zwischen A und BC", "zwischen B und AC", true},
		{"zwischen A und BC", "zwischen C und AB", false},
	} {
		if got := endsSwapped(c.a, c.b); got != c.want {
			t.Errorf("%q %q: %v", c.a, c.b, got)
		}
	}
}

// Members of one site: near by 3 km on a road, 250 m on a street; the
// severest shown when it is of another kind; both directions by two
// subtitles' directions or two swapped texts.
func TestFoldRoadSites(t *testing.T) {
	at := time.Date(2026, 12, 6, 0, 0, 0, 0, time.UTC)
	ev := eventsOf(
		msgRow("traffic_bw", "1", "roadworks", 48.000, 9, withRoad("A8"), withTitle("Baustelle Leonberg"), withSubtitle("Stuttgart -> Karlsruhe")),
		msgRow("traffic_bw", "2", "roadworks", 48.010, 9, withRoad("A8"), withTitle("Baustelle Leonberg"), withSubtitle("Karlsruhe -> Stuttgart")),
		msgRow("traffic_bw", "3", "roadworks", 48.100, 9, withRoad("A8"), withTitle("Baustelle Leonberg")),
		msgRow("traffic_bw", "4", "accident", 48, 9),
		msgRow("traffic_bw", "5", "roadworks", 48, 9, withPlace("Hauptstraße")),
		msgRow("traffic_bw", "6", "roadworks", 48.003, 9, withPlace("Hauptstraße")),
		msgRow("traffic_bw", "7", "roadworks", 0, 0, withPlace("Hauptstraße"), func(r *MessageRow) { r.Lat = nil }),
	)
	sites := foldRoadSites(ev)
	// ranked: the accident, then the works by key
	if len(sites) != 6 || sites[0].first.Kind != "accident" || len(sites[1].members) != 2 || !sites[1].bothDirections || sites[1].shown.Key != sites[1].first.Key {
		t.Fatalf("sites %d %+v", len(sites), sites[1])
	}
	if sites[2].bothDirections || len(sites[3].members) != 1 || len(sites[4].members) != 1 {
		t.Errorf("street reach %+v", sites[3])
	}
	// a closure in a works site is shown
	ev = eventsOf(
		msgRow("traffic_sh", "1", "constructionWorks", 54, 10, withRoad("A7"), withTitle("Sperrung Rader Hochbrücke")),
		msgRow("traffic_sh", "2", "roadOrCarriagewayOrLaneManagement", 54.001, 10, withRoad("A7"), withTitle("Sperrung Rader Hochbrücke")),
	)
	ev[1].Kind = "closure"
	if s := foldRoadSites(ev); len(s) != 1 || s[0].shown.Kind != "closure" {
		t.Errorf("severest %+v", s)
	}
	// two swapped texts of one source, one period
	sw := func(id, text string) MessageRow {
		return msgRow("traffic_bw", id, "roadworks", 48, 9, withRoad("L1"), withTitle("Baustelle"), withDetail(text), func(r *MessageRow) { r.Since = &at })
	}
	if s := foldRoadSites(eventsOf(sw("a", "Straße zwischen X und Y"), sw("b", "Straße zwischen Y und X"))); len(s) != 1 || !s[0].bothDirections {
		t.Errorf("swapped %+v", s)
	}
	other := eventsOf(sw("a", "Straße zwischen X und Y"), sw("b", "Straße zwischen Y und X"))
	other[1].Until = &at
	if swappedPair(other) {
		t.Error("another period")
	}
	if !swappedPair(eventsOf(msgRow("x", "a", "roadworks", 0, 0, withPlace("zwischen A und B")), msgRow("x", "b", "roadworks", 0, 0, withPlace("zwischen B und A")))) ||
		!swappedPair(eventsOf(msgRow("x", "a", "roadworks", 0, 0, withTitle("zwischen A und B")), msgRow("x", "b", "roadworks", 0, 0, withTitle("zwischen B und A")))) {
		t.Error("place and title words")
	}
}

// The police sight of each Land along the road: its own police source or
// the relay, capped by a source answered only while current; none without
// a Land.
func TestPoliceSight(t *testing.T) {
	at := time.Date(2026, 12, 6, 12, 0, 0, 0, time.UTC)
	fresh, old, iv := at.Add(-time.Minute), at.Add(-3*time.Hour), 300.0
	checks := map[string]ampel.Confirmation{"nms_events": {At: &fresh, IntervalS: &iv}, "traffic_bw": {At: &old, IntervalS: &iv}}
	if s := policeSight(nil, checks, at); len(s) != 0 || s == nil {
		t.Errorf("none %v", s)
	}
	s := policeSight([]string{"09", "08", "09"}, checks, at)
	if len(s) != 2 || s[0] != (PoliceSight{Land: "09", Sight: ampel.SightFresh}) || s[1].Land != "08" || s[1].Sight == ampel.SightFresh {
		t.Errorf("sight %v", s)
	}
	if s = policeSight([]string{"11"}, map[string]ampel.Confirmation{}, at); s[0].Sight != ampel.SightMissing {
		t.Errorf("missing %v", s)
	}
}

// The page's lists: the motorway's messages folded by site in the road's
// order, credited with their sources, the relay's origin and the location
// register; bridges by their state; signed detours of the road; the
// outcomes.
func TestMessagesAlong(t *testing.T) {
	at := time.Date(2026, 12, 6, 12, 0, 0, 0, time.UTC)
	one, two := 1, 2
	exits := []Junction{{ID: "j2", Name: "Süd", Lat: 54.0, Lon: 10.0, Order: &two}, {ID: "j1", Name: "Nord", Lat: 54.5, Lon: 10.0, Order: &one}, {ID: "jx", Name: "fern", Lat: 54.2, Lon: 10.0}}
	read := MessagesRead{
		Rows: []MessageRow{
			msgRow("bab_messages", "m1", "accident", 54.0, 10.0, withRoad("A7")),
			msgRow("nms_events", "LMS/r_LMS/3_LMS-TH/58", "accident", 54.5, 10.0, withPlace("A7 Hamburg")),
			msgRow("nms_events", "m3", "accident", 50.0, 8.0, withPlace("A7 fern")),
			msgRow("nms_events", "m4", "accident", 54.2, 10.0, withRoad("A1")),
			msgRow("traffic_sh", "m5", "roadworks", 0, 0, withRoad("A7"), func(r *MessageRow) { r.Lat, r.Lon = nil, nil }),
			msgRow("nms_events", "m5", "roadworks", 0, 0, withRoad("A7"), func(r *MessageRow) { r.Lat, r.Lon = nil, nil }),
			msgRow("bridges_sh", "b1", "roadOrCarriagewayOrLaneManagement", 54.3, 9.7, withPlace("Rader  Hochbrücke"), withDetail("Windwarnung:  nur für PKW")),
			msgRow("bridges_sh", "b2", "roadOrCarriagewayOrLaneManagement", 54.3, 9.7, withDetail("undefiniert")),
			msgRow("bridges_sh", "b3", "roadOrCarriagewayOrLaneManagement", 54.3, 9.7, withTitle("Kanalbrücke"), withDetail("gesperrt")),
			msgRow("detours_nrw", "d1", "reroutingManagement", 51, 7, withPlace("A7 Umleitung U12")),
			msgRow("detours_nrw", "d2", "reroutingManagement", 48, 9, withRoad("B10"), func(r *MessageRow) { r.DetourVia = sp("B10, A7"); r.DetourVehicles = new(true) }),
			msgRow("detours_nrw", "d3", "reroutingManagement", 48, 9, withRoad("B10"), func(r *MessageRow) { r.DetourVehicles = new(false) }),
			msgRow("traffic_bw", "d5", "reroutingManagement", 48, 9, withRoad("B10"), func(r *MessageRow) { r.DetourVia = sp("A7"); r.DetourVehicles = new(true) }),
			msgRow("detours_nrw", "d4", "reroutingManagement", 51, 7, withPlace("A1 Umleitung")),
		},
		Lands: []string{"01", "02"},
		Exits: exits,
	}
	m, b := MessagesAlong(read, "A7", at)
	// "A7 fern" is a relayed message no Land names, left to Schleswig-Holstein's source answering
	if m.Outcome != OutcomeOK || b.Outcome != OutcomeOK || m.Truncated || m.ToldByLand != 1 || len(m.Sight) != 2 {
		t.Fatalf("outcomes %+v %+v", m, b)
	}
	if len(m.Items) != 3 || m.Items[0].Junction.Name != "Nord" || m.Items[1].Junction.Name != "Süd" || m.Items[2].Junction != nil || m.Items[2].At != nil {
		t.Fatalf("items %+v", m.Items)
	}
	hh, bab := m.Items[0], m.Items[1]
	if hh.Author != "polizei_hamburg_lms" || !slices.Equal(hh.Credits, []string{"nms_events", "polizei_hamburg_lms"}) || *hh.Place != "A7 Hamburg" || hh.Copies != 1 {
		t.Errorf("relay %+v", hh)
	}
	if bab.Author != "bab_messages" || !slices.Equal(bab.Credits, []string{"bab_messages", TMCRegisterFamily}) || bab.Title != "" || bab.Kind != "accident" {
		t.Errorf("tmc %+v", bab)
	}
	if len(b.Items) != 2 || b.Items[0].Name != "Rader Hochbrücke" || b.Items[0].State != "restricted" || b.Items[0].Text != "Windwarnung: nur für PKW" ||
		b.Items[1].Name != "Kanalbrücke" || b.Items[1].State != "closed" || !slices.Equal(b.Credits, []string{"bridges_sh"}) {
		t.Errorf("bridges %+v", b)
	}
	// ranked by key: d1, then d2 (its roads run over the motorway); d3 and d4 are another road's, d5 not the motorway's
	if len(m.Detours) != 2 || m.Detours[0].Family != "detours_nrw" || m.Detours[0].Via != nil || *m.Detours[0].Place != "A7 Umleitung U12" ||
		*m.Detours[1].Via != "B10, A7" || !m.Detours[1].VehiclesOnly || m.Detours[1].Junction != nil {
		t.Errorf("detours %+v", m.Detours)
	}
	if sh := m.Items[2]; !slices.Equal(sh.Credits, []string{"traffic_sh", "nms_events"}) || sh.Copies != 1 || !slices.Equal(sh.Origins, []string{"nms_events"}) {
		t.Errorf("carried %+v", sh)
	}
	for _, f := range []string{"bab_messages", TMCRegisterFamily, "nms_events", "polizei_hamburg_lms", "traffic_sh", "detours_nrw"} {
		if !slices.Contains(m.Credits, f) {
			t.Errorf("credits %v lack %s", m.Credits, f)
		}
	}
	// nothing along
	m, b = MessagesAlong(MessagesRead{}, "A7", at)
	if m.Outcome != OutcomeEmpty || b.Outcome != OutcomeEmpty || m.Items == nil || b.Items == nil || m.Detours == nil || m.Sight == nil || m.Credits == nil {
		t.Errorf("empty %+v %+v", m, b)
	}
	// a detour only is ok
	if m, _ = MessagesAlong(MessagesRead{Rows: read.Rows[9:10]}, "A7", at); m.Outcome != OutcomeOK || len(m.Items) != 0 {
		t.Errorf("detour only %+v", m)
	}
}
