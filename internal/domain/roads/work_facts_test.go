package roads_test

import (
	"encoding/json"
	"slices"
	"testing"
	"time"

	"github.com/mavrovde/viafrei-api/internal/domain/roads"
	"github.com/mavrovde/viafrei-api/internal/testkit/req"
)

// Every fact of a roadwork is told as its publisher states it, and what is no
// such fact is left out: a width of 0, tonnes in the metres' place, a period
// that only repeats the dates, a half-side closure, a start page.
func TestAWorkStatesWhatItsPublisherDoes(t *testing.T) {
	req.Covers(t, "FR-ROAD-006", "SEC-030")
	type facts struct {
		Width, Weight                  *float64
		Speed, Length, Lanes, Shut     *int
		Hours, From, To, Because, Page *string
		Closed                         []roads.ClosedPath
	}
	for name, c := range map[string]struct {
		held string
		want facts
	}{
		"nothing":     {`{}`, facts{}},
		"null values": {`{"facts": {"remaining_width_m": null, "from": null, "closed_paths": null, "explanation": null}, "hours": null, "page": null}`, facts{}},
		"the measures": {`{"facts": {"remaining_width_m": 3.05, "max_weight_t": 3.5, "speed_limit_kmh": 30, "length_m": 909, "lanes_total": 1, "lanes_closed": 1}}`,
			facts{Width: new(3.05), Weight: new(3.5), Speed: new(30), Length: new(909), Lanes: new(1), Shut: new(1)}},
		"written as text":            {`{"facts": {"remaining_width_m": " 2,75 ", "speed_limit_kmh": "50"}}`, facts{Width: new(2.75), Speed: new(50)}},
		"a width of 0 is none":       {`{"facts": {"remaining_width_m": 0, "max_weight_t": 0, "speed_limit_kmh": 0, "length_m": 0, "lanes_total": 0}}`, facts{}},
		"metres and tonnes swapped":  {`{"facts": {"remaining_width_m": 40, "max_weight_t": 0.3}}`, facts{}},
		"no numbers":                 {`{"facts": {"remaining_width_m": "breit", "max_weight_t": true, "speed_limit_kmh": 30.5}}`, facts{}},
		"no lane is closed":          {`{"facts": {"lanes_total": 2, "lanes_closed": 0}}`, facts{Lanes: new(2), Shut: new(0)}},
		"more closed than there are": {`{"facts": {"lanes_total": 1, "lanes_closed": 2}}`, facts{}},
		"a night":                    {`{"hours": "8.1.  21:00-0:00; 9.1. 0:00-5:00"}`, facts{Hours: new("8.1. 21:00-0:00; 9.1. 0:00-5:00")}},
		"weekdays":                   {`{"hours": "03.05.27-14.08.27: Mo,Di,Mi,Do,Fr,Sa"}`, facts{Hours: new("03.05.27-14.08.27: Mo,Di,Mi,Do,Fr,Sa")}},
		"every day's hours":          {`{"hours": "täglich 22:00–23:59 Uhr"}`, facts{Hours: new("täglich 22:00–23:59 Uhr")}},
		"the whole day":              {`{"hours": "täglich 00:00–00:00 Uhr"}`, facts{}},
		"the dates again":            {`{"hours": "2027-01-07 23:00:00 bis 2027-02-26 22:59:00"}`, facts{}},
		"a word":                     {`{"hours": "durchgehend"}`, facts{}},
		"two streets":                {`{"facts": {"from": "Bei der Knochenmühle (01200)", "to": "Hinrichsdorfer Str. (02400)"}}`, facts{From: new("Bei der Knochenmühle"), To: new("Hinrichsdorfer Str.")}},
		"two house numbers":          {`{"facts": {"from": "22", "to": "24"}}`, facts{From: new("22"), To: new("24")}},
		"the word null":              {`{"facts": {"from": "null", "to": 7, "explanation": "null"}}`, facts{}},
		"no person":                  {`{"facts": {"from": " ", "to": "Bauherr: Erika Mustermann"}}`, facts{}},
		"the whole road and the footway": {`{"facts": {"closed_paths": "Gesamtsperrung des Verkehrs; Sperrung des Fußgängerverkehrs im Gehwegbereich; Sicherungsmaßnahmen entlang der Straße;"}}`,
			facts{Closed: []roads.ClosedPath{roads.PathCarriageway, roads.PathFootway}}},
		"the cycleway":           {`{"facts": {"closed_paths": "Verkehrssicherung(en), Sperrung für Fahrradverkehr"}}`, facts{Closed: []roads.ClosedPath{roads.PathCycleway}}},
		"half the road":          {`{"facts": {"closed_paths": "halbseitige Sperrung des Verkehrs; zeitweise Vollsperrung; Fahrbahneinengung"}}`, facts{}},
		"a closure of who knows": {`{"facts": {"closed_paths": "Sperrung"}}`, facts{}},
		"why":                    {`{"facts": {"explanation": " Zwei Brücken werden erneuert.\r\n\r\nDie alten tragen nicht mehr. "}}`, facts{Because: new("Zwei Brücken werden erneuert.\n\nDie alten tragen nicht mehr.")}},
		"why, and whom to call":  {`{"facts": {"explanation": "Neue Rohre. Ansprechpartner: Erika Mustermann, 0381 1234567"}}`, facts{Because: new("Neue Rohre.")}},
		"the description again":  {`{"facts": {"explanation": "Vollsperrung"}}`, facts{}},
		"its page":               {`{"page": "https://example.org/werke/7"}`, facts{Page: new("https://example.org/werke/7")}},
		"its page by a query":    {`{"page": "http://example.org/?id=7"}`, facts{Page: new("http://example.org/?id=7")}},
		"a start page":           {`{"page": "https://example.org/"}`, facts{}},
		"no page":                {`{"page": "javascript:alert(1)"}`, facts{}},
		"no address":             {`{"page": "https://%zz"}`, facts{}},
	} {
		var held roads.PublishedWork
		if err := json.Unmarshal([]byte(c.held), &held); err != nil {
			t.Fatal(err)
		}
		s := roads.Situation{Description: new("Vollsperrung")}
		s.StateWork(held)
		got := facts{Length: s.LengthM, Lanes: s.LanesTotal, Shut: s.LanesClosed}
		if f := s.WorkFacts; f != nil {
			got.Width, got.Weight, got.Speed, got.Hours, got.From, got.To, got.Because, got.Page, got.Closed = f.RemainingWidthM, f.MaxWeightT, f.SpeedLimitKmh, f.Hours, f.From, f.To, f.Explanation, f.Page, f.Closed
		}
		a, _ := json.Marshal(got)
		b, _ := json.Marshal(c.want)
		if string(a) != string(b) {
			t.Errorf("%s: %s, want %s", name, a, b)
		}
		if none := string(b) == `{"Width":null,"Weight":null,"Speed":null,"Length":null,"Lanes":null,"Shut":null,"Hours":null,"From":null,"To":null,"Because":null,"Page":null,"Closed":null}`; none && s.WorkFacts != nil {
			t.Errorf("%s: facts of nothing: %+v", name, s.WorkFacts)
		}
	}
	// What the row itself states stands.
	s := roads.Situation{LengthM: new(5), LanesClosed: new(2)}
	s.StateWork(roads.PublishedWork{Facts: map[roads.WorkFact]any{roads.WorkLength: 9.0, roads.WorkLanes: 3.0}})
	if *s.LengthM != 5 || *s.LanesClosed != 2 || s.LanesTotal != nil {
		t.Errorf("the row's own length and lanes: %v %v %v", *s.LengthM, *s.LanesClosed, s.LanesTotal)
	}
}

// The sections of a work stand beside it as they are stated, the work names
// every party of them once and is as new as the newest of them (#546).
func TestAWorkKeepsEverySection(t *testing.T) {
	req.Covers(t, "FR-ROAD-006")
	t0 := time.Date(2026, 12, 25, 8, 0, 0, 0, time.UTC)
	names := func(l ...string) map[string]*string {
		out := map[string]*string{}
		for i, n := range l {
			out[[]string{"responsible", "client"}[i]] = &n
		}
		return out
	}
	parties, _ := roads.WorksParties(names("DB Regio AG"))
	if len(parties) != 1 {
		t.Fatalf("parties %+v", parties)
	}
	section := func(id string, at time.Time, l ...string) roads.Situation {
		v := roads.Situation{ID: "roadworks:a:" + id, UpdatedAt: at}
		v.Works, v.WorksUnlisted = roads.WorksParties(names(l...))
		return v
	}
	s := roads.Situation{ID: "roadworks:a:1", UpdatedAt: t0, Works: slices.Clone(parties)}
	s.AddSection(section("1", t0, "DB Regio AG"))
	s.AddSection(section("2", t0.Add(time.Hour), "DB Regio AG", "A name on no list"))
	s.AddSection(section("3", t0.Add(-time.Hour)))
	if len(s.Sections) != 3 || s.Sections[1].ID != "roadworks:a:2" || !s.UpdatedAt.Equal(t0.Add(time.Hour)) || !slices.Equal(s.Works, parties) || s.WorksUnlisted != 1 {
		t.Errorf("%+v", s)
	}
	bare := roads.Situation{ID: "roadworks:a:1"}
	bare.AddSection(section("2", t0, "DB Regio AG"))
	if !slices.Equal(bare.Works, parties) {
		t.Errorf("a party another section names: %+v", bare.Works)
	}
}
