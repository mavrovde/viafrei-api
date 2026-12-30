package parking

import (
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/mavrovde/viafrei-api/internal/domain/access"
	"github.com/mavrovde/viafrei-api/internal/domain/answers"
	"github.com/mavrovde/viafrei-api/internal/domain/geo"
	"github.com/mavrovde/viafrei-api/internal/testkit/answerseed"
)

var twinNow = time.Date(2026, 3, 30, 12, 0, 0, 0, time.UTC)

func sp(s string) *string { return &s }

// east is a point m metres east of the reference point.
func east(m float64) geo.Point { return geo.Point{Lat: 50.0, Lon: 7.0 + m/71_700} }

func reading(fam string, age time.Duration, stale bool) *Occupancy {
	n := 5
	return &Occupancy{Free: &n, State: StateFree, ObservedAt: twinNow.Add(-age), Family: fam, Stale: stale}
}

func TestTwinNameKeyFoldsAsThePlatformFolds(t *testing.T) {
	for in, want := range map[string]string{
		"P+R Schönauer Ring":       "schonauer ring",
		"P & R Völkerschlacht-2":   "volkerschlacht 2",
		"Parkplatz Große Straße":   "grosse strasse",
		"  ":                       "",
		"Parkhaus am Dom (Nord)":   "parkhaus am dom nord",
		"Völkerschlachtdenkmal 2":  "volkerschlachtdenkmal 2",
		"parkplatzring":            "parkplatzring",
		"P+R":                      "",
		"Ärztehaus":                "arztehaus",
		"Straße der Einheit, P&R ": "strasse der einheit p r",
	} {
		if got := twinNameKey(&in); got != want {
			t.Errorf("%q: %q, want %q", in, got, want)
		}
	}
	if twinNameKey(nil) != "" {
		t.Error("no name folds to nothing")
	}
}

func TestCanonicalSiteIDFoldsARoadInTheID(t *testing.T) {
	for in, want := range map[string]string{"DE-ST-A14_091": "DE-ST-014091", "DE-ST-A2_005": "DE-ST-002005", " DE-NI-311503 ": "DE-NI-311503", "x": "x"} {
		if got := canonicalSiteID(in); got != want {
			t.Errorf("%q: %q, want %q", in, got, want)
		}
	}
}

// The registry's edge: the operator's row hides the broader table's row of
// the same lot, the same id within 500 m; a neighbour (another id, or too
// far, or no id) is never hidden; the kind must agree without anyKind.
func TestFoldTwinsFollowsTheEdges(t *testing.T) {
	row := func(fam, kind string, m float64, id *string) TwinRow {
		return TwinRow{Family: fam, StoredKind: kind, At: east(m), ExternalID: id}
	}
	rows := []TwinRow{
		row("park_nrw_parken", "car_park", 0, sp("K1")),   // 0: hidden by 1
		row("park_koeln_static", "car_park", 0, sp("K1")), // 1
		row("park_nrw_parken", "car_park", 10, sp("K2")),  // 2: another id
		row("park_nrw_parken", "car_park", 600, sp("K1")), // 3: too far
		row("park_nrw_parken", "car_park", 5, nil),        // 4: no id
		row("park_nrw_parken", "car_park", 5, sp("")),     // 5: an empty id
		row("truckpark_static", "truck", 0, nil),          // 6: hidden by 8
		row("truckpark_static", "car_park", 0, nil),       // 7: another kind
		row("park_bosch_static", "truck", 200, nil),       // 8
	}
	got := FoldTwins(rows, twinNow)
	if want := map[int]int{0: 1, 6: 8}; !reflect.DeepEqual(got, want) {
		t.Errorf("stand-ins %v, want %v", got, want)
	}
	// An operator row with no id hides nothing under a sameExternalId edge.
	if got := FoldTwins([]TwinRow{row("park_nrw_parken", "car_park", 0, sp("K1")), row("park_koeln_static", "car_park", 0, nil)}, twinNow); len(got) != 0 {
		t.Errorf("an operator with no id: %v", got)
	}
}

// anyKind lets the kinds differ; a same-named pair is a twin within the
// wider radius; a chain is followed to the row that stays; the canonical
// lorry id matches the other spelling.
func TestFoldTwinsKindsNamesChains(t *testing.T) {
	rows := []TwinRow{
		{Family: "hh_parkhaeuser", StoredKind: "car_park", At: east(0)},
		{Family: "hh_park_ride", StoredKind: "park_and_ride", At: east(40)},
		{Family: "park_leipzig_pr_static", StoredKind: "park_and_ride", Name: sp("P+R Schönauer Ring"), At: east(1000)},
		{Family: "leipzig_pr", StoredKind: "park_and_ride", Name: sp("Schönauer Ring"), At: east(1355)},
		{Family: "park_leipzig_pr_static", StoredKind: "park_and_ride", Name: sp("Völkerschlachtdenkmal"), At: east(2000)},
		{Family: "leipzig_pr", StoredKind: "park_and_ride", Name: sp("Völkerschlachtdenkmal 2"), At: east(2249)},
		{Family: "autobahn", StoredKind: "truck", ExternalID: sp("DE-ST-014091"), At: east(5000)},
		{Family: "truckpark_static", StoredKind: "truck", ExternalID: sp("DE-ST-A14_091"), At: east(5000)},
		{Family: "park_christophorus_static", StoredKind: "truck", At: east(5100)},
	}
	got := FoldTwins(rows, twinNow)
	want := map[int]int{0: 1, 2: 3, 6: 8, 7: 8}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("stand-ins %v, want %v", got, want)
	}
}

// A yielding family's row yields to any other family's row near it, of any
// kind; between two yielding families the row with a shown reading stays, else
// the first; two rows of one yielding family are never compared.
func TestFoldTwinsYields(t *testing.T) {
	rows := []TwinRow{
		{Family: "vrr_park_ride", StoredKind: "park_and_ride", At: east(0)},
		{Family: "park_dortmund", StoredKind: "car_park", At: east(30)},
		{Family: "parkapi_bw_vrs", StoredKind: "car_park", At: east(1000)},
		{Family: "parkapi_bw_stuttgart", StoredKind: "car_park", At: east(1010), Occupancy: reading("parkapi_bw_stuttgart", time.Minute, false)},
		{Family: "parkapi_bw_vrs", StoredKind: "car_park", At: east(2000)},
		{Family: "parkapi_bw_stuttgart", StoredKind: "car_park", At: east(2010)},
		{Family: "parkapi_bw_vrs", StoredKind: "car_park", At: east(3000), Occupancy: reading("parkapi_bw_vrs", time.Hour, false)},
		{Family: "parkapi_bw_stuttgart", StoredKind: "car_park", At: east(3010)},
		{Family: "parkapi_bw_ulm", StoredKind: "car_park", At: east(4000)},
		{Family: "parkapi_bw_ulm", StoredKind: "car_park", At: east(4001)},
		{Family: "vrr_park_ride", StoredKind: "park_and_ride", At: east(6000)},
	}
	got := FoldTwins(rows, twinNow)
	// 2 yields to 3 (3 shows a reading); 5 to 4 (neither shows one, so the
	// first stays); 6's reading is past ParkAPI's maximum age, so neither 6
	// nor 7 shows one and 7 yields to the first, 6; the two ulm rows are one
	// family; the lone VRR row stays.
	want := map[int]int{0: 1, 2: 3, 5: 4, 7: 6}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("stand-ins %v, want %v", got, want)
	}
}

// Two rules that meet head-on: the walk stops at a row already met, and
// that row stays.
func TestFinalStandInEndsALoop(t *testing.T) {
	by := map[int]int{0: 1, 1: 0, 2: 0}
	if finalStandIn(by, 0) != 1 || finalStandIn(by, 1) != 0 || finalStandIn(by, 2) != 1 || finalStandIn(by, 3) != 3 {
		t.Errorf("walks %d %d %d %d", finalStandIn(by, 0), finalStandIn(by, 1), finalStandIn(by, 2), finalStandIn(by, 3))
	}
}

func TestChooseReadingFailsOver(t *testing.T) {
	fresh := func(f string) *Occupancy { return reading(f, time.Minute, false) }
	stale := func(f string) *Occupancy { return reading(f, time.Hour, true) }
	rows := func(kept, twin *Occupancy) []TwinRow {
		return []TwinRow{{Family: "k", Occupancy: kept}, {Family: "t", Occupancy: twin}}
	}
	standIn := map[int]int{1: 0}
	for name, c := range map[string]struct {
		rows   []TwinRow
		in     map[int]int
		choice ReadingChoice
		from   int
	}{
		"own fresh":           {rows(fresh("k"), fresh("t")), standIn, ReadingOwn, 0},
		"no twin":             {rows(stale("k"), fresh("t")), map[int]int{}, ReadingOwn, 0},
		"twin lends":          {rows(stale("k"), fresh("t")), standIn, ReadingLend, 1},
		"none fresh, both":    {rows(stale("k"), stale("t")), standIn, ReadingWithhold, 0},
		"only the twin stale": {rows(nil, stale("t")), standIn, ReadingLend, 1},
		"only own stale":      {rows(stale("k"), nil), standIn, ReadingOwn, 0},
		"nobody":              {rows(nil, nil), standIn, ReadingOwn, 0},
		"expired is no fresh": {rows(nil, &Occupancy{Family: "parkapi_bw_x", ObservedAt: twinNow.Add(-time.Hour)}), standIn, ReadingLend, 1},
	} {
		if choice, from := ChooseReading(c.rows, 0, c.in, twinNow); choice != c.choice || from != c.from {
			t.Errorf("%s: %v from %d, want %v from %d", name, choice, from, c.choice, c.from)
		}
	}
}

// The site's lines: each lot at the place of its first row, the site
// standing for a hidden twin credits it and its reading fails over; a
// share-alike site is never compared and stays where it is.
func TestFoldSitesAsTheSiteLinesThem(t *testing.T) {
	sites := []Site{
		{ID: "p:1", Family: "park_nrw_parken", StoredKind: "car_park", ExternalID: sp("K1"), Location: east(0), Occupancy: reading("park_nrw_dyn", time.Minute, false)},
		{ID: "bysa:1", Family: "park_nrw_pr", StoredKind: "car_park", ExternalID: sp("K1"), Location: east(0), ShareAlike: true},
		{ID: "p:2", Family: "park_koeln_static", StoredKind: "car_park", ExternalID: sp("K1"), Location: east(0), Occupancy: reading("park_koeln_dyn", time.Hour, true)},
		{ID: "p:3", Family: "park_other", StoredKind: "car_park", Location: east(100)},
		{ID: "p:4", Family: "park_wuppertal_static", StoredKind: "car_park", ExternalID: sp("W1"), Location: east(3000), Occupancy: reading("w", time.Hour, true)},
		{ID: "p:5", Family: "park_nrw_parken", StoredKind: "car_park", ExternalID: sp("W1"), Location: east(3000), Occupancy: reading("n", time.Hour, true)},
	}
	got := FoldSites(sites, twinNow)
	var ids []string
	for _, s := range got {
		ids = append(ids, s.ID)
	}
	if !slices.Equal(ids, []string{"p:2", "bysa:1", "p:3", "p:5"}) {
		t.Fatalf("lines %v", ids)
	}
	if !slices.Equal(got[0].Also, []string{"park_nrw_parken"}) || got[0].Occupancy.Family != "park_nrw_dyn" {
		t.Errorf("the kept Köln line: %+v", got[0])
	}
	if got[1].Also != nil || got[2].Also != nil || got[2].Occupancy != nil {
		t.Errorf("untouched lines: %+v %+v", got[1], got[2])
	}
	// Wuppertal's copy hidden behind NRW's bundle row; both stale: no count.
	if !slices.Equal(got[3].Also, []string{"park_wuppertal_static"}) || got[3].Occupancy != nil {
		t.Errorf("the withheld line: %+v", got[3])
	}
	if got := FoldSites(nil, twinNow); len(got) != 0 {
		t.Errorf("none: %v", got)
	}
}

func TestShareAlikeBlocksGroupByFamily(t *testing.T) {
	sites := []Site{{ID: "1", Family: "b"}, {ID: "2", Family: "a"}, {ID: "3", Family: "b"}, {ID: "4", Family: "b"}}
	got := ShareAlikeBlocks(sites, 2)
	if len(got) != 2 || got[0].Family != "b" || len(got[0].Sites) != 2 || !got[0].HasMore || got[1].Family != "a" || got[1].HasMore {
		t.Errorf("blocks %+v", got)
	}
	if got := ShareAlikeBlocks(nil, 2); got == nil || len(got) != 0 {
		t.Errorf("none: %#v", got)
	}
}

// Every share-alike source is named and offered by its own facts: a second
// database beside another of the same licence carries its own name and
// licence, never the other's.
func TestEveryShareAlikeDatabaseIsNamedByItsOwnSource(t *testing.T) {
	before := answers.Use(answerseed.Set(answers.Registered{Source: "park_second_static", Answers: []byte(`{"database_name": "Second Park"}`)}))
	t.Cleanup(func() { answers.Use(before) })
	for _, c := range []struct {
		src       access.Source
		key, name string
		offers    bool
	}{
		{access.Source{Family: "park_second_static", Publisher: "Second Ltd", Licence: "ODbL 9.9"}, "other", "Second Park", true},
		{access.Source{Family: "park_third_dyn", Publisher: "Third Ltd", Licence: "Open Database License 1.0"}, "other", "", true},
		{access.Source{Family: "park_nrw_pr", Publisher: "Fourth Ltd", Licence: "CC BY-SA", ShareAlikeOffer: sp("https://example.org/copy")}, "nrw_pr", "P+R NRW", false},
		{access.Source{Family: "park_trucklounge_dyn", Publisher: "Fifth Ltd", Licence: "ODbL 1.0"}, "trucklounge", "Trucklounge Ecopark", true},
		{access.Source{Family: "lots"}, "other", "", false},
	} {
		key, name := ShareAlikeDatabaseOf(c.src)
		if key != c.key || name != c.name {
			t.Errorf("%s: %q %q", c.src.Family, key, name)
		}
		de, en := ShareAlikeOffer(c.src, "de"), ShareAlikeOffer(c.src, "en")
		if !c.offers {
			if de != "" || en != "" {
				t.Errorf("%s owes no offer: %q %q", c.src.Family, de, en)
			}
			continue
		}
		// The clause of the entries a publisher marks confidential stands only
		// where its source's facts say it does; no publisher's name is printed
		// as a database's.
		withholds := strings.HasPrefix(c.src.Family, "park_trucklounge")
		if strings.Contains(de, "vertraulich") != withholds || strings.Contains(en, "confidential") != withholds || strings.Contains(de+en, c.src.Publisher) ||
			(c.name == "") != strings.Contains(de, "aus einer abgeleiteten Datenbank.") || (c.name == "") != strings.Contains(en, "from a derived database of ours.") {
			t.Errorf("%s: offers %q %q", c.src.Family, de, en)
		}
		if c.name != "" && (!strings.Contains(de, "„"+c.name+"“") || !strings.Contains(en, "“"+c.name+"”")) || !strings.Contains(de, "unter der "+c.src.Licence+" ") || !strings.HasSuffix(de, "Kontakt im Impressum.") ||
			!strings.Contains(en, "under the "+c.src.Licence+",") || !strings.HasSuffix(en, "contact details in the imprint.") {
			t.Errorf("%s: offers %q %q", c.src.Family, de, en)
		}
	}
}

// A twin inside the limit and the site standing for it beyond it: the lot
// takes the twin's place, so cutting the folded list to the limit keeps it.
func TestFoldSitesPlacesALotAtItsFirstRow(t *testing.T) {
	sites := []Site{
		{ID: "p:1", Family: "park_nrw_parken", StoredKind: "car_park", ExternalID: sp("K1"), Location: east(0)},
		{ID: "p:2", Family: "park_other", StoredKind: "car_park", Location: east(500)},
		{ID: "p:3", Family: "park_koeln_static", StoredKind: "car_park", ExternalID: sp("K1"), Location: east(0)},
	}
	got := FoldSites(sites, twinNow)
	if len(got) != 2 || got[0].ID != "p:3" || !slices.Equal(got[0].Also, []string{"park_nrw_parken"}) || got[1].ID != "p:2" {
		t.Fatalf("lines %+v", got)
	}
	if cut := got[:1]; cut[0].ID != "p:3" {
		t.Errorf("cut to one: %+v", cut)
	}
}
