//go:build integration

package store_test

import (
	"reflect"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/mavrovde/viafrei-api/internal/adapters/store"
	"github.com/mavrovde/viafrei-api/internal/domain/access"
	"github.com/mavrovde/viafrei-api/internal/domain/catalogue"
	"github.com/mavrovde/viafrei-api/internal/testkit/pgtest"
)

// exitNow is the instant the exits test reads at: noon in Berlin, so the
// day it falls on never turns during the test.
var exitNow = func() time.Time {
	berlin, _ := time.LoadLocation("Europe/Berlin")
	y, m, d := time.Now().In(berlin).Date()
	return time.Date(y, m, d, 12, 0, 0, 0, berlin)
}()

// exitEvent is a road operator's row on road at Berlin midnight of exitNow
// plus at (negative: before it), at longitude lon.
func exitEvent(at, kind, id, lon, future string) string {
	return exitEventOn("A98", at, kind, id, lon, future)
}

func exitEventOn(road, at, kind, id, lon, future string) string {
	midnight := exitNow.Add(-12 * time.Hour).UTC().Format(time.RFC3339)
	return `insert into public.autobahn_events (observed_at, road, kind, ext_id, title, subtitle, geom, source, derived_future)
	 values ('` + midnight + `'::timestamptz + interval '` + at + `', '` + road + `', '` + kind + `', '` + id + `',
	         't', 's', st_setsrid(st_makepoint(` + lon + `, 47.5), 4326)::geography, 'autobahn', ` + future + `)`
}

// exitJunction is a location-code point of the A98 at longitude lon.
func exitJunction(lcd, no, name, lon string) string {
	return exitPoint("A98", "3", lcd, no, name, lon)
}

// exitPoint is a location-code point of road, of subtype stcd (1 a
// motorway crossing, 2 a motorway fork, 3 an exit), at longitude lon.
func exitPoint(road, stcd, lcd, no, name, lon string) string {
	return `(58, 1, ` + lcd + `, '22.0', 'P', 1, ` + stcd + `, '` + road + `', ` + no + `, '` + name + `', vf_test.point(st_setsrid(st_makepoint(` + lon + `, 47.5), 4326)))`
}

// exitPark is a parking facility id of family at longitude lon, named name.
func exitPark(id, family, name, lon string) string {
	return `insert into public.parking_facilities (id, source_feed, external_id, kind, name, road, geom, attribution_id, first_seen_at, updated_at)
	 overriding system value values (` + id + `, '` + family + `', 'p-` + id + `', 'park_and_ride', '` + name + `', null,
	 st_setsrid(st_makepoint(` + lon + `, 47.501), 4326), '` + family + `', now(), now())`
}

// exitsSeed are the junctions, reports and parking TestExitsAreListedForTheWindowAfterTheirSweep plants, read at exitNow.
var exitsSeed = []string{
	`insert into public.tmc_locations (cid, tabcd, lcd, lcl_version, class, tcd, stcd, road_number, junction_no, name, geom) values ` +
		strings.Join([]string{
			exitJunction("980001", "'1'", "Weil am Rhein", "7.60"), exitJunction("980002", "'2'", "Lörrach-Süd", "7.70"),
			exitJunction("980003", "'3'", "Rheinfelden", "7.80"), exitJunction("980004", "'4'", "Schwörstadt", "7.90"),
			exitJunction("980005", "'5'", "Bad Säckingen", "8.00"), exitJunction("980006", "'6'", "Murg", "8.10"),
			exitJunction("980007", "null", "", "8.20"),
			exitPoint("A98", "1", "980008", "'8'", "Hochrhein", "8.30"), exitPoint("A99", "1", "990008", "'9'", "Hochrhein", "8.301"),
		}, ", "),
	// a begun closure at the crossing's A99 point, half an hour before exitNow
	exitEventOn("A99", "11 hours 30 minutes", "closure", "y8", "8.302", "false"),
	// a city's park and ride near 4, a bicycle park near 6
	exitPark("980004", "vrr_park_ride", "P+R Schwörstadt", "7.902"),
	exitPark("980006", "vrr_park_ride", "Fahrradparkhaus Murg", "8.102"),
	// half an hour before exitNow: a begun closure at 1, a site announced
	// for later at 4, a jam at 6
	exitEvent("11 hours 30 minutes", "closure", "x1", "7.601", "false"),
	exitEvent("11 hours 30 minutes", "roadworks", "x4", "7.901", "true"),
	exitEvent("11 hours 30 minutes", "warning", "x6", "8.101", "false"),
	// an hour and three quarters before: the closure at 1, then placed at 6;
	// a site is placed once, at its newest sweep
	exitEvent("10 hours 15 minutes", "closure", "x1", "8.101", "false"),
	// an hour and a half before: roadworks at 2, gone from the sweeps since
	exitEvent("10 hours 30 minutes", "roadworks", "x2", "7.701", "false"),
	// two and a half hours before, outside the window: roadworks at 5
	exitEvent("9 hours 30 minutes", "roadworks", "x5", "8.001", "false"),
	// the window's edges at 5: a site seen exactly two hours before exitNow
	// (the window is open at its start) and one seen a second after exitNow
	// (a read at now never sees a later sweep); neither lists 5
	exitEvent("10 hours", "roadworks", "x5e", "8.001", "false"),
	exitEvent("12 hours 1 second", "closure", "x5f", "8.001", "false"),
	`insert into public.parking_facilities (id, source_feed, external_id, kind, name, road, geom, attribution_id, first_seen_at, updated_at)
	 overriding system value values (980003, 'autobahn', 'p-980003', 'truck', 'Rastplatz Rheinfelden', 'A98',
	 st_setsrid(st_makepoint(7.801, 47.5), 4326), 'autobahn', now(), now())`,
}

// TestExitsAreListedForTheWindowAfterTheirSweep: on one motorway, a junction
// with a begun closure in a sweep half an hour ago, one with a roadworks site
// last seen an hour and a half ago, one with a lorry park filed under the
// motorway, one with a city's park and ride near the road, are listed; one
// with only a site announced for later, one with a site last seen two and a
// half hours ago (outside catalogue.ExitListWindow), one with only a jam or a
// bicycle park, one where a site seen at another junction since stood
// earlier in the window, and an unnamed junction are not. A motorway crossing joining two motorways is listed
// once, at the lower-numbered motorway's point, with or without a reason
// there; the other motorway's point is not, even with a begun closure.
// Without the location-code list nothing is named; without the road
// operator's families its rows list nothing. A facility family under an
// own-audience rule lists nothing for the public and its junction for its
// own audience; the location-code list under a withhold rule lists
// nothing for anyone.
func TestExitsAreListedForTheWindowAfterTheirSweep(t *testing.T) {
	inEitherTable(t, exitsSeed, exitsListed)
}

func exitsListed(t *testing.T, st *store.Store, cp *pgtest.DB) {
	ctx := access.WithAudience(bounded(t), access.AudienceOwn)
	read := func(q catalogue.Query, families ...string) catalogue.Page {
		t.Helper()
		q.Kind = catalogue.Exits
		p, err := st.Catalogue(ctx, q, families, exitNow)
		if err != nil {
			t.Fatal(err)
		}
		return p
	}
	onA98 := func(p catalogue.Page) []string {
		var out []string
		for _, e := range p.Items {
			if strings.HasPrefix(e.Slug, "a98/") {
				out = append(out, e.Slug)
			}
		}
		return out
	}
	p := read(catalogue.Query{Limit: 500}, "autobahn", "bast_lcl", "vrr_park_ride")
	if got, want := onA98(p), []string{"a98/exit-1-weil-am-rhein", "a98/exit-2-loerrach-sued", "a98/exit-3-rheinfelden",
		"a98/exit-4-schwoerstadt", "a98/exit-8-hochrhein"}; !slices.Equal(got, want) {
		t.Errorf("listed %v, want %v", got, want)
	}
	if slices.ContainsFunc(p.Items, func(e catalogue.Entry) bool { return strings.HasPrefix(e.Slug, "a99/") }) {
		t.Errorf("the crossing's other point is listed: %v", p.Items)
	}
	if got := onA98(read(catalogue.Query{Limit: 500}, "autobahn", "bast_lcl")); slices.Contains(got, "a98/exit-4-schwoerstadt") {
		t.Errorf("a park and ride of a family not permitted: %v", got)
	}
	// The window after the roadworks' sweep at 2, half an hour after
	// exitNow, the list changes with the clock alone: 2 leaves it then.
	if want := exitNow.Add(-90 * time.Minute).Add(catalogue.ExitListWindow); !p.ChangesAt.Equal(want) {
		t.Errorf("the list changes at %v, want %v", p.ChangesAt, want)
	}
	later, err := st.Catalogue(ctx, catalogue.Query{Kind: catalogue.Exits, Limit: 500}, []string{"autobahn", "bast_lcl", "vrr_park_ride"}, p.ChangesAt)
	if got := onA98(later); err != nil || slices.Contains(got, "a98/exit-2-loerrach-sued") || !slices.Contains(got, "a98/exit-1-weil-am-rhein") {
		t.Errorf("read at %v: %v (%v)", p.ChangesAt, got, err)
	}
	if !slices.Equal(p.Families, []string{"autobahn", "bast_lcl", "vrr_park_ride"}) || p.Total != len(p.Items) {
		t.Errorf("families %v total %d of %d", p.Families, p.Total, len(p.Items))
	}
	if p := read(catalogue.Query{Limit: 500}, "autobahn"); p.Total != 0 || len(p.Families) != 0 {
		t.Errorf("without the location-code list: %+v", p)
	}
	if got := onA98(read(catalogue.Query{Limit: 500}, "truckpark_static", "bast_lcl")); !slices.Equal(got, []string{"a98/exit-8-hochrhein"}) {
		t.Errorf("without the road operator's families: %v", got)
	}
	second := read(catalogue.Query{Limit: 1, Offset: 1}, "autobahn", "bast_lcl")
	if len(second.Items) != 1 || second.Items[0].Slug != p.Items[1].Slug || second.HasMore != (p.Total > 2) {
		t.Errorf("second page %+v", second)
	}
	// A page credits the families of its own entries only.
	at4 := slices.IndexFunc(p.Items, func(e catalogue.Entry) bool { return e.Slug == "a98/exit-4-schwoerstadt" })
	if one := read(catalogue.Query{Limit: 1, Offset: at4}, "autobahn", "bast_lcl", "vrr_park_ride"); !slices.Equal(one.Families, []string{"bast_lcl", "vrr_park_ride"}) {
		t.Errorf("the park and ride's page credits %v", one.Families)
	}
	fams := []string{"autobahn", "bast_lcl", "vrr_park_ride"}
	plantRule(t, cp, 2, "^vrr_park_ride$", "own", "open")
	if got := onA98(readAs(t, st, access.AudiencePublic, catalogue.Exits, fams, exitNow)); slices.Contains(got, "a98/exit-4-schwoerstadt") {
		t.Errorf("an own-audience facility family, read by the public: %v", got)
	}
	if got := onA98(readAs(t, st, access.AudienceOwn, catalogue.Exits, fams, exitNow)); !slices.Contains(got, "a98/exit-4-schwoerstadt") {
		t.Errorf("an own-audience facility family, read by its audience: %v", got)
	}
	plantRule(t, cp, 1, "^bast_lcl$", "public", "withhold")
	if p := readAs(t, st, access.AudienceOwn, catalogue.Exits, fams, exitNow); p.Total != 0 || len(p.Families) != 0 {
		t.Errorf("a withheld location-code list: %+v", p)
	}
}

// exitValidity is a roadworks row id on the A98 half an hour before exitNow
// at longitude lon, written with the stored validity verdict valid (null:
// none stored, the payload decides) until an hour after exitNow.
func exitValidity(id, lon, valid string) string {
	return `insert into public.autobahn_events (observed_at, road, kind, ext_id, title, subtitle, geom, source, derived_future,
	   states_validity, validity_at_write, validity_next_change)
	 values ('` + exitNow.Add(-30*time.Minute).UTC().Format(time.RFC3339) + `', 'A98', 'roadworks', '` + id + `', 't', 's',
	         st_setsrid(st_makepoint(` + lon + `, 47.5), 4326)::geography, 'autobahn', false,
	         true, ` + valid + `, '` + exitNow.Add(time.Hour).UTC().Format(time.RFC3339) + `')`
}

// TestAnExitSiteCountsOnlyInForceAtItsSweep: a begun roadworks site whose
// stated validity has it out of force at its sweep (a weekly window
// between its stated start and end, the site's live lists leave it out)
// lists no junction; one in force by its stored verdict, or with none
// stored and no payload to decide against it, lists its junction.
func TestAnExitSiteCountsOnlyInForceAtItsSweep(t *testing.T) {
	st, _ := private(t, exitsSeed[0],
		exitValidity("v5", "8.001", "false"), exitValidity("v6", "8.101", "true"), exitValidity("v2", "7.701", "null"))
	p, err := st.Catalogue(access.WithAudience(bounded(t), access.AudienceOwn), catalogue.Query{Kind: catalogue.Exits, Limit: 500},
		[]string{"autobahn", "bast_lcl"}, exitNow)
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, e := range p.Items {
		if strings.HasPrefix(e.Slug, "a98/") {
			got = append(got, e.Slug)
		}
	}
	if want := []string{"a98/exit-2-loerrach-sued", "a98/exit-6-murg", "a98/exit-8-hochrhein"}; !slices.Equal(got, want) {
		t.Errorf("listed %v, want %v", got, want)
	}
}

// exitChained is a location-code point lcd of the A98 at longitude lon,
// named name (no number when no is null), its positive offset pos (null:
// none).
func exitChained(lcd, no, name, pos, lon string) string {
	return exitLinked("A98", "3", lcd, no, name, pos, lon)
}

// exitLinked is exitPoint with its positive-direction neighbour pos.
func exitLinked(road, stcd, lcd, no, name, pos, lon string) string {
	return `(58, 1, ` + lcd + `, '22.0', 'P', 1, ` + stcd + `, '` + road + `', ` + no + `, '` + name + `', ` + pos + `, vf_test.point(st_setsrid(st_makepoint(` + lon + `, 47.5), 4326)))`
}

// TestAnInterchangePointListsOnlyThePageItHeads: a motorway fork's point
// listed for its crossing (the lower-numbered motorway's point) lists its
// page only when it is the page's first junction along the road's chain, as
// the site's walk keys a page by its first junction: after the exit point
// of its page (on prod A27 Bremen-Industriehäfen, A44 Velbert-Nord) it is a
// junction like any other, unlisted without a reason; ahead of it, it lists
// the page with or without one. Two junctions of a page that each precede
// the other (a cycle of the chain) are in the order of their codes.
func TestAnInterchangePointListsOnlyThePageItHeads(t *testing.T) {
	st, _ := private(t,
		`insert into public.tmc_locations (cid, tabcd, lcd, lcl_version, class, tcd, stcd, road_number, junction_no, name, pos_off_lcd, geom) values `+
			strings.Join([]string{
				exitLinked("A98", "3", "980201", "'17'", "Industriehäfen", "980202", "7.60"),
				exitLinked("A98", "2", "980202", "'17'", "Industriehäfen", "980203", "7.606"),
				exitLinked("A98", "2", "980203", "'20'", "Nordkreuz", "980204", "7.70"),
				exitLinked("A98", "3", "980204", "'20'", "Nordkreuz", "null", "7.706"),
				exitLinked("A99", "2", "990202", "'1'", "Industriehäfen", "null", "7.6061"),
				exitLinked("A99", "2", "990203", "'2'", "Nordkreuz", "null", "7.7001"),
				exitLinked("A98", "3", "980205", "'30'", "Ringkreuz", "980206", "7.80"),
				exitLinked("A98", "2", "980206", "'30'", "Ringkreuz", "980205", "7.806"),
				exitLinked("A99", "2", "990206", "'3'", "Ringkreuz", "null", "7.8061"),
				exitLinked("A98", "2", "980207", "'31'", "Ringdreieck", "980208", "7.90"),
				exitLinked("A98", "3", "980208", "'31'", "Ringdreieck", "980207", "7.906"),
				exitLinked("A99", "2", "990207", "'4'", "Ringdreieck", "null", "7.9001"),
			}, ", "))
	p, err := st.Catalogue(access.WithAudience(bounded(t), access.AudienceOwn), catalogue.Query{Kind: catalogue.Exits, Limit: 500},
		[]string{"autobahn", "bast_lcl"}, exitNow)
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, e := range p.Items {
		got = append(got, e.Slug)
	}
	if want := []string{"a98/exit-20-nordkreuz", "a98/exit-31-ringdreieck"}; !slices.Equal(got, want) {
		t.Errorf("listed %v, want %v", got, want)
	}
}

// TestCoincidentJunctionsPlaceAtTheSpur: a site at two named junctions of
// one motorway at the same point, one on the road's chain and one on a
// spur off it (a chain of two points), is placed at the spur's, the later
// of the two in the site's road order, so its page has the site's address
// (on prod the A92 Flughafen München: the road's junction 6 and the
// airport connector's unnumbered point); the road's junction is not listed.
func TestCoincidentJunctionsPlaceAtTheSpur(t *testing.T) {
	st, _ := private(t,
		`insert into public.tmc_locations (cid, tabcd, lcd, lcl_version, class, tcd, stcd, road_number, junction_no, name, pos_off_lcd, geom) values `+
			strings.Join([]string{
				exitChained("980101", "'6'", "Flughafen", "980102", "7.60"), exitChained("980102", "'7'", "Freising", "980103", "7.70"),
				exitChained("980103", "'8'", "Moosburg", "null", "7.80"),
				exitChained("980050", "null", "Flughafen", "980051", "7.60"), exitChained("980051", "null", "", "null", "7.61"),
			}, ", "),
		exitEvent("11 hours 30 minutes", "roadworks", "t1", "7.602", "false"))
	p, err := st.Catalogue(access.WithAudience(bounded(t), access.AudienceOwn), catalogue.Query{Kind: catalogue.Exits, Limit: 500},
		[]string{"autobahn", "bast_lcl"}, exitNow)
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, e := range p.Items {
		if strings.HasPrefix(e.Slug, "a98/") {
			got = append(got, e.Slug)
		}
	}
	if want := []string{"a98/exit-flughafen"}; !slices.Equal(got, want) {
		t.Errorf("listed %v, want %v", got, want)
	}
}

// exitTitled is a begun roadworks row id listed under road half an hour
// before exitNow, titled title, at longitude lon.
func exitTitled(road, id, title, lon string) string {
	return `insert into public.autobahn_events (observed_at, road, kind, ext_id, title, subtitle, geom, source, derived_future)
	 values ('` + exitNow.Add(-30*time.Minute).UTC().Format(time.RFC3339) + `', '` + road + `', 'roadworks', '` + id + `', '` + title + `', 's',
	         st_setsrid(st_makepoint(` + lon + `, 47.5), 4326)::geography, 'autobahn', false)`
}

// TestAnExitSiteIsFiledUnderTheMotorwayItsTitleNames: a road operator's row
// whose title opens with motorway numbers is about those motorways, as the
// site files it, whatever list carries it: one listed under another road
// and titled for the A98 lists its A98 junction; one listed under the A98
// and titled for the A99 lists no A98 junction; one whose title names no
// motorway is the list's road's.
func TestAnExitSiteIsFiledUnderTheMotorwayItsTitleNames(t *testing.T) {
	st, _ := private(t, exitsSeed[0],
		exitTitled("A99", "f2", "A98 | Musterau - Testheim-Süd", "7.701"),
		exitTitled("A98", "f1", "A99, AS Musterhain bis AS Testburg, Brückenneubau", "7.601"),
		exitTitled("A98", "f5", "Fahrbahnerneuerung", "8.001"),
		exitTitled("A98", "f6", "A7/A98 und A99 Erneuerung", "8.101"))
	p, err := st.Catalogue(access.WithAudience(bounded(t), access.AudienceOwn), catalogue.Query{Kind: catalogue.Exits, Limit: 500},
		[]string{"autobahn", "bast_lcl"}, exitNow)
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, e := range p.Items {
		if strings.HasPrefix(e.Slug, "a98/") {
			got = append(got, e.Slug)
		}
	}
	if want := []string{"a98/exit-2-loerrach-sued", "a98/exit-5-bad-saeckingen", "a98/exit-6-murg", "a98/exit-8-hochrhein"}; !slices.Equal(got, want) {
		t.Errorf("listed %v, want %v", got, want)
	}
}

// exitRegister is a register row of the source id, of the licence label,
// share-alike by the register's own word when sa.
func exitRegister(id, label string, sa bool) string {
	return `insert into public.source_register (source_id, attribution_text, source_url, licence_label, share_alike, share_alike_database,
	                                    use_classes, consumer_answers_only, no_redistribution, register_version)
	 values ('` + id + `', 'Test', 'https://example.org/` + id + `', '` + label + `', ` + strconv.FormatBool(sa) + `, false,
	         array['consumer', 'non_commercial', 'commercial'], false, false, current_date)`
}

// exitParkOf is a parking facility id of family whose row names the
// attribution source, at longitude lon.
func exitParkOf(id, family, attribution, lon string) string {
	return `insert into public.parking_facilities (id, source_feed, external_id, kind, name, road, geom, attribution_id, first_seen_at, updated_at)
	 overriding system value values (` + id + `, '` + family + `', 'p-` + id + `', 'park_and_ride', 'P+R ` + id + `', null,
	 st_setsrid(st_makepoint(` + lon + `, 47.501), 4326), '` + attribution + `', now(), now())`
}

// TestExitFacilitiesKeepTheRegistersLicence: a facility lists its junction
// only when its family is registered, its licence not pending and not
// share-alike by the register's predicate (the register's own word or the
// licence code), and its row's attribution source, when registered, neither
// pending nor share-alike.
func TestExitFacilitiesKeepTheRegistersLicence(t *testing.T) {
	st, _ := private(t, append(factsOf("vfr_facts", "{display,shown}", "true"), // share-alike by its own facts
		exitRegister("vfr_open", "CC BY 4.0", false), exitRegister("vfr_sa", "CC BY-SA 4.0", false),
		exitRegister("vfr_odbl", "ODbL 1.0", false), exitRegister("vfr_regsa", "Custom terms", true),
		exitRegister("vfr_pend", "pending review", false), exitRegister("vfr_facts", "Custom terms", false),
		`insert into public.tmc_locations (cid, tabcd, lcd, lcl_version, class, tcd, stcd, road_number, junction_no, name, geom) values `+
			strings.Join([]string{
				exitPoint("A88", "3", "880001", "'1'", "Eins", "12.00"), exitPoint("A88", "3", "880002", "'2'", "Zwei", "12.10"),
				exitPoint("A88", "3", "880003", "'3'", "Drei", "12.20"), exitPoint("A88", "3", "880004", "'4'", "Vier", "12.30"),
				exitPoint("A88", "3", "880005", "'5'", "Fuenf", "12.40"), exitPoint("A88", "3", "880006", "'6'", "Sechs", "12.50"),
				exitPoint("A88", "3", "880007", "'7'", "Sieben", "12.60"), exitPoint("A88", "3", "880008", "'8'", "Acht", "12.70"),
				exitPoint("A88", "3", "880009", "'9'", "Neun", "12.80"), exitPoint("A88", "3", "880010", "'10'", "Zehn", "12.90"),
			}, ", "),
		exitParkOf("880001", "vfr_sa", "vfr_sa", "12.001"),
		exitParkOf("880002", "vfr_open", "vfr_sa", "12.101"),
		exitParkOf("880003", "vfr_regsa", "vfr_regsa", "12.201"),
		exitParkOf("880004", "vfr_pend", "vfr_pend", "12.301"),
		exitParkOf("880005", "vfr_unregistered", "vfr_unregistered", "12.401"),
		exitParkOf("880006", "vfr_odbl", "vfr_odbl", "12.501"),
		exitParkOf("880007", "vfr_open", "vfr_open", "12.601"),
		exitParkOf("880008", "vfr_open", "vfr_pend", "12.701"),
		exitParkOf("880009", "vfr_facts", "vfr_facts", "12.801"),
		exitParkOf("880010", "vfr_open", "vfr_facts", "12.901"))...)
	fams := []string{"bast_lcl", "vfr_open", "vfr_sa", "vfr_odbl", "vfr_regsa", "vfr_pend", "vfr_unregistered", "vfr_facts"}
	var got []string
	for _, e := range readAs(t, st, access.AudienceOwn, catalogue.Exits, fams, exitNow).Items {
		if strings.HasPrefix(e.Slug, "a88/") {
			got = append(got, e.Slug)
		}
	}
	if !slices.Equal(got, []string{"a88/exit-7-sieben"}) {
		t.Errorf("listed %v, want only the open facility's junction", got)
	}
}

// TestExitCrossingsPairByNameOrNearness: crossing points of three
// motorways, two paired by their same name within 3 km and two by being
// within 200 m whatever their names, are one junction at the lowest
// motorway's point; points without a name are never paired by their empty
// names, so two named crossings joined only through two unnamed points
// stay two junctions, each listed for its own reason (a facility near).
func TestExitCrossingsPairByNameOrNearness(t *testing.T) {
	st, _ := private(t,
		exitRegister("vfr_open", "CC BY 4.0", false),
		exitParkOf("810001", "vfr_open", "vfr_open", "11.000"),
		`insert into public.tmc_locations (cid, tabcd, lcd, lcl_version, class, tcd, stcd, road_number, junction_no, name, geom) values `+
			strings.Join([]string{
				// the chain: A84 and A85 by name (750 m), A85 and A86 by nearness (110 m)
				exitPoint("A84", "1", "840001", "'1'", "Kreuz Nord", "10.000"),
				exitPoint("A85", "1", "850001", "'1'", "Kreuz Nord", "10.010"),
				exitPoint("A86", "2", "860001", "'1'", "Dreieck Sued", "10.0115"),
				// two named crossings, each near an unnamed point; the unnamed points 1 km apart
				exitPoint("A81", "1", "810001", "'1'", "Alpha", "11.000"),
				exitPoint("A82", "1", "820001", "null", "", "11.001"),
				exitPoint("A83", "1", "830001", "null", "", "11.015"),
				exitPoint("A80", "1", "800001", "'1'", "Beta", "11.016"),
			}, ", "))
	var got []string
	for _, e := range readAs(t, st, access.AudienceOwn, catalogue.Exits, []string{"bast_lcl", "vfr_open"}, exitNow).Items {
		if r, _, _ := strings.Cut(e.Slug, "/"); slices.Contains([]string{"a80", "a81", "a82", "a83", "a84", "a85", "a86"}, r) {
			got = append(got, e.Slug)
		}
	}
	slices.Sort(got)
	if want := []string{"a80/exit-1-beta", "a81/exit-1-alpha", "a84/exit-1-kreuz-nord"}; !slices.Equal(got, want) {
		t.Errorf("listed %v, want %v", got, want)
	}
}

// #357: a kept exit catalogue answers, every page, what the live read
// answers (no seeded row leaves the window between the two reads, a moment
// apart), for the audience that asked; the first
// question reads live and registers its key for the start lap.
func TestAKeptExitCatalogueIsTheLiveCatalogueAtItsRead(t *testing.T) {
	inEitherTable(t, exitsSeed, keptExitsAreTheLive)
}

func keptExitsAreTheLive(t *testing.T, st *store.Store, cp *pgtest.DB) {
	kept := st.WithKeeper(time.Minute, 5*time.Minute, time.Hour, 8*time.Second, 2)
	live := storeOn(t, cp)
	fams := []string{"autobahn", "bast_lcl", "vrr_park_ride", "truckpark_static"}
	for _, aud := range []access.Audience{access.AudiencePublic, access.AudienceOwn} {
		for _, q := range []catalogue.Query{{Kind: catalogue.Exits, Limit: 500}, {Kind: catalogue.Exits, Limit: 2, Offset: 1}} {
			ctx := access.WithAudience(bounded(t), aud)
			if _, err := kept.Catalogue(ctx, q, fams, time.Now()); err != nil {
				t.Fatal(err)
			}
			if cold := kept.WarmKept(access.WithAudience(lapped(t), aud)); len(cold) != 0 {
				t.Fatalf("%s: cold after the lap: %v", aud, cold)
			}
			ctx = access.WithAudience(bounded(t), aud)
			got, err := kept.Catalogue(ctx, q, fams, time.Now())
			if err != nil {
				t.Fatal(err)
			}
			want, err := live.Catalogue(ctx, q, fams, time.Now())
			if err != nil {
				t.Fatal(err)
			}
			if !reflect.DeepEqual(got, want) || want.Total == 0 {
				t.Errorf("%s %+v: kept %+v\nlive %+v", aud, q, got, want)
			}
		}
	}
}
