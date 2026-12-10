//go:build integration

package store_test

import (
	"context"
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

// plantRule puts a source rule (pattern, audience, display class) in front
// of the rules the database ships, at priority prio (a lower one wins).
func plantRule(t *testing.T, cp *pgtest.DB, prio int, pattern, audience, display string) {
	t.Helper()
	ctx := bounded(t)
	conn, err := cp.Owner(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = conn.Close(context.Background()) }()
	var def string
	if err := conn.QueryRow(ctx, `select pg_get_viewdef('public.contract_source_rules'::regclass)`).Scan(&def); err != nil {
		t.Fatal(err)
	}
	def = strings.TrimSuffix(strings.TrimSpace(def), ";")
	if _, err := conn.Exec(ctx, `create or replace view public.contract_source_rules as
select * from (values (`+strconv.Itoa(prio)+`, '`+pattern+`', false, '`+audience+`', '`+display+`', null::text, null::text, null::text))
  t(priority, pattern, excluded, audience, display_class, terms_gate, hold_reason, origin_restriction)
union all `+def); err != nil {
		t.Fatal(err)
	}
}

// ownerExec runs statements as the owner of the private database cp.
func ownerExec(t *testing.T, cp *pgtest.DB, sqls ...string) {
	t.Helper()
	ctx := bounded(t)
	conn, err := cp.Owner(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = conn.Close(context.Background()) }()
	for _, q := range sqls {
		if _, err := conn.Exec(ctx, q); err != nil {
			t.Fatalf("%s: %v", q, err)
		}
	}
}

// readAs reads one catalogue page as audience; it fails the test on an
// error.
// placesLargest is the default of pagination.places_largest, the cap the
// service asks above a floor.
const placesLargest = 3000

func readAs(t *testing.T, st *store.Store, aud access.Audience, kind catalogue.Kind, families []string, at time.Time) catalogue.Page {
	t.Helper()
	p, err := st.Catalogue(access.WithAudience(bounded(t), aud), catalogue.Query{Kind: kind, Limit: 50000, MinPopulation: catalogue.PlacesMinPopulation, PlacesLargest: placesLargest}, families, at)
	if err != nil {
		t.Fatal(err)
	}
	return p
}

// slugsWith are the page's slugs that start with prefix.
func slugsWith(p catalogue.Page, prefix string) []string {
	out := []string{}
	for _, e := range p.Items {
		if strings.HasPrefix(e.Slug, prefix) {
			out = append(out, e.Slug)
		}
	}
	return out
}

// regStation is a register row of family at ifopt, with slug when set.
func regStation(no, family, ifopt, slug string, closed bool) []string {
	closedAt := "null"
	if closed {
		closedAt = "now()"
	}
	out := []string{`insert into public.db_stations (station_no, name, content_hash, first_seen_at, last_seen_at, updated_at, ifopt, source_id, closed_at)
	 values ('` + no + `', 'x', 'h', now(), now(), now(), '` + ifopt + `', '` + family + `', ` + closedAt + `)`}
	if slug != "" {
		out = append(out, `insert into public.station_slugs (slug, station_no, name, assigned_at) values ('`+slug+`', '`+no+`', 'x', now())`)
	}
	return out
}

// metroMatch is an underground OpenStreetMap station matched to dhid,
// decisive or not.
func metroMatch(dhid string, id int, decisive bool) string {
	return `insert into public.station_metro_osm (dhid, osm_type, osm_id, kind, metres, extract_date, source_id, matched_at, decisive)
	 values ('` + dhid + `', 'node', ` + strconv.Itoa(id) + `, 'subway', 10, current_date, 'osm', now(), ` + strconv.FormatBool(decisive) + `)`
}

// TestStationsKeepTheSourceRules: an open register station with a slug is
// listed, a closed one is not; a timetable station that exists only by a
// decisive underground match is listed only with that match's family, one
// whose match is not decisive without it. A rule giving the register's
// family to its own audience only hides its stations from the public and
// not from its own audience; a withhold rule hides them from both; a
// withhold rule on the match's family hides the stations it decided. The
// main stations' tile and the affected stations' names follow the same
// rules.
func TestStationsKeepTheSourceRules(t *testing.T) {
	var rows []string
	rows = append(rows, regStation("0000001", "db_stada", "de:11000:900003201", "vfr-a", false)...)
	rows = append(rows, regStation("0000002", "db_stada", "de:99999:2", "vfr-b", true)...)
	rows = append(rows, regStation("de:99999:3", "delfi_static", "de:99999:3", "vfr-c", false)...)
	rows = append(rows, regStation("de:99999:4", "delfi_static", "de:99999:4", "vfr-d", false)...)
	rows = append(rows, metroMatch("de:99999:3", 1, true), metroMatch("de:99999:4", 2, false))
	st, cp := private(t, rows...)
	at := time.Now()
	fams := []string{"db_stada", "delfi_static", "osm_underground_stations"}
	stations := func(aud access.Audience, fams ...string) []string {
		return slugsWith(readAs(t, st, aud, catalogue.Stations, fams, at), "vfr-")
	}
	slugOf := func(aud access.Audience) (now, affected string) {
		t.Helper()
		ctx := access.WithAudience(bounded(t), aud)
		rows, err := st.NowStations(ctx, fams, at)
		if err != nil || len(rows) != 8 {
			t.Fatalf("%+v %v", rows, err)
		}
		if rows[0].Slug != nil {
			now = *rows[0].Slug
			if *rows[0].Slug == "vfr-a" && (rows[0].SlugFamily == nil || *rows[0].SlugFamily != "db_stada") {
				t.Errorf("vfr-a credited to %v", rows[0].SlugFamily)
			}
		}
		named, err := store.NameAffected(ctx, st, fams, []string{"de:11000:900003201"})
		if err != nil {
			t.Fatal(err)
		}
		if named[0].Slug != nil {
			affected = *named[0].Slug
		}
		return now, affected
	}
	if got := stations(access.AudiencePublic, fams...); !slices.Equal(got, []string{"vfr-a", "vfr-c", "vfr-d"}) {
		t.Errorf("listed %v", got)
	}
	if got := stations(access.AudiencePublic, "db_stada", "delfi_static"); !slices.Equal(got, []string{"vfr-a", "vfr-d"}) {
		t.Errorf("without the underground match: %v", got)
	}
	if n, a := slugOf(access.AudiencePublic); n != "vfr-a" || a != "vfr-a" {
		t.Errorf("before any rule: tile %q affected %q", n, a)
	}
	plantRule(t, cp, 2, "^db_stada$", "own", "open")
	if got := stations(access.AudiencePublic, fams...); !slices.Equal(got, []string{"vfr-c", "vfr-d"}) {
		t.Errorf("an own-audience family, read by the public: %v", got)
	}
	if n, a := slugOf(access.AudiencePublic); n == "vfr-a" || a == "vfr-a" {
		t.Errorf("an own-audience family named for the public: tile %q affected %q", n, a)
	}
	if got := stations(access.AudienceOwn, fams...); !slices.Equal(got, []string{"vfr-a", "vfr-c", "vfr-d"}) {
		t.Errorf("an own-audience family, read by its audience: %v", got)
	}
	if n, a := slugOf(access.AudienceOwn); n != "vfr-a" || a != "vfr-a" {
		t.Errorf("an own-audience family for its audience: tile %q affected %q", n, a)
	}
	plantRule(t, cp, 1, "^db_stada$", "public", "withhold")
	if got := stations(access.AudienceOwn, fams...); !slices.Equal(got, []string{"vfr-c", "vfr-d"}) {
		t.Errorf("a withheld family: %v", got)
	}
	if n, a := slugOf(access.AudienceOwn); n == "vfr-a" || a == "vfr-a" {
		t.Errorf("a withheld family named: tile %q affected %q", n, a)
	}
	plantRule(t, cp, 1, "^osm_underground_stations$", "public", "withhold")
	if got := stations(access.AudienceOwn, fams...); !slices.Equal(got, []string{"vfr-d"}) {
		t.Errorf("a withheld underground match: %v", got)
	}
}

// TestPlacesComeLargestFirstAboveTheirFloor: the places are listed by
// population, the largest first, down to the floor asked: 10,000 people by
// default, every size at 0, a Gemeinde of unknown population last and only
// at 0; each with the municipality key its page stands for; capped at the
// largest asked, and uncapped when no cap is asked.
func TestPlacesComeLargestFirstAboveTheirFloor(t *testing.T) {
	st, cp := private(t)
	place := func(ags, pop string) string {
		return `insert into public.gazetteer_places (kind, name, name_norm, source_id, external_id, admin_code, population, geom)
		 values ('city', 'x', 'x', 'bkg_gvisys', 'vfr-` + ags + `', '` + ags + `', ` + pop + `, vf_test.point(null))`
	}
	ownerExec(t, cp,
		place("99000011", "50000"), place("99000012", "2000000"), place("99000013", "9000"), place("99000014", "300"), place("99000015", "null"),
		`insert into public.place_slugs (ags, slug, name, assigned_at) values
		 ('99000011', 'vfr-a-mittel', 'x', now()), ('99000012', 'vfr-b-gross', 'x', now()), ('99000013', 'vfr-c-klein', 'x', now()), ('99000014', 'vfr-d-dorf', 'x', now()),
		 ('99000015', 'vfr-e-ungezaehlt', 'x', now())`)
	read := func(floor, largest int) catalogue.Page {
		p, err := st.Catalogue(access.WithAudience(bounded(t), access.AudiencePublic), catalogue.Query{Kind: catalogue.Places, Limit: 50000, MinPopulation: floor, PlacesLargest: largest}, []string{"bkg_gvisys"}, time.Now())
		if err != nil {
			t.Fatal(err)
		}
		return p
	}
	for _, c := range []struct {
		floor, largest int
		want           []string
	}{
		{catalogue.PlacesMinPopulation, 0, []string{"vfr-b-gross", "vfr-a-mittel"}},
		{5000, 0, []string{"vfr-b-gross", "vfr-a-mittel", "vfr-c-klein"}},
		{0, 0, []string{"vfr-b-gross", "vfr-a-mittel", "vfr-c-klein", "vfr-d-dorf", "vfr-e-ungezaehlt"}},
		{1000000, 0, []string{"vfr-b-gross"}},
		{catalogue.PlacesMinPopulation, placesLargest, []string{"vfr-b-gross", "vfr-a-mittel"}},
	} {
		if got := slugsWith(read(c.floor, c.largest), "vfr-"); !slices.Equal(got, c.want) {
			t.Errorf("floor %d cap %d: %v, want %v", c.floor, c.largest, got, c.want)
		}
	}
	every := read(0, 0)
	for _, e := range every.Items {
		var ags string
		ownerOf(t, cp, `select ags from public.place_slugs where slug = '`+e.Slug+`'`, &ags)
		if e.Municipality == nil || *e.Municipality != ags {
			t.Errorf("%s: municipality %v, its page stands for %s", e.Slug, e.Municipality, ags)
		}
	}
	// a cap lists the largest: the uncapped list's head, counted as listed
	top := read(5000, 0)
	capped := read(5000, 1)
	if capped.Total != 1 || len(capped.Items) != 1 || len(top.Items) == 0 || !reflect.DeepEqual(capped.Items[0], top.Items[0]) {
		t.Errorf("capped at one: %+v, the head %+v", capped, top.Items)
	}
}

// TestPlacesKeepTheirRuleAndTheSourceRules: an open Gemeinde of at least
// 10,000 people with a slug is listed and counted; one of 9,999, a closed
// one and one without a slug are not; once 3,000 larger ones hold slugs it
// falls out of the 3,000 largest. The gazetteer's family under an
// own-audience rule lists nothing for the public, and under a withhold rule
// nothing for anyone.
func TestPlacesKeepTheirRuleAndTheSourceRules(t *testing.T) {
	st, cp := private(t)
	at := time.Now()
	fams := []string{"bkg_gvisys"}
	before := readAs(t, st, access.AudiencePublic, catalogue.Places, fams, at).Total
	place := func(ags, pop, closed string) string {
		return `insert into public.gazetteer_places (kind, name, name_norm, source_id, external_id, admin_code, population, geom, closed_at)
		 values ('city', 'x', 'x', 'bkg_gvisys', 'vfr-` + ags + `', '` + ags + `', ` + pop + `, vf_test.point(null), ` + closed + `)`
	}
	ownerExec(t, cp,
		place("99000001", "10000", "null"), place("99000002", "9999", "null"),
		place("99000003", "20000", "now()"), place("99000004", "20000", "null"),
		`insert into public.place_slugs (ags, slug, name, assigned_at) values
		 ('99000001', 'vfr-gross', 'x', now()), ('99000002', 'vfr-klein', 'x', now()), ('99000003', 'vfr-zu', 'x', now())`)
	p := readAs(t, st, access.AudiencePublic, catalogue.Places, fams, at)
	if got := slugsWith(p, "vfr-"); !slices.Equal(got, []string{"vfr-gross"}) || p.Total != before+1 {
		t.Errorf("listed %v, total %d (before %d)", got, p.Total, before)
	}
	plantRule(t, cp, 2, "^bkg_gvisys$", "own", "open")
	if p := readAs(t, st, access.AudiencePublic, catalogue.Places, fams, at); p.Total != 0 || len(p.Items) != 0 {
		t.Errorf("an own-audience gazetteer, read by the public: %+v", p)
	}
	if got := slugsWith(readAs(t, st, access.AudienceOwn, catalogue.Places, fams, at), "vfr-"); !slices.Equal(got, []string{"vfr-gross"}) {
		t.Errorf("an own-audience gazetteer, read by its audience: %v", got)
	}
	ownerExec(t, cp,
		`insert into public.gazetteer_places (kind, name, name_norm, source_id, external_id, admin_code, population, geom)
		 select 'city', 'x', 'x', 'bkg_gvisys', 'vfr-big-' || n, '98' || lpad(n::text, 6, '0'), 5000000, vf_test.point(null) from generate_series(1, 3000) n`,
		`insert into public.place_slugs (ags, slug, name, assigned_at)
		 select '98' || lpad(n::text, 6, '0'), 'vfrbig-' || n, 'x', now() from generate_series(1, 3000) n`)
	p = readAs(t, st, access.AudienceOwn, catalogue.Places, fams, at)
	if p.Total != 3000 || len(slugsWith(p, "vfrbig-")) != 3000 || len(slugsWith(p, "vfr-")) != 0 {
		t.Errorf("past the 3,000 largest: total %d, %d large, %v", p.Total, len(slugsWith(p, "vfrbig-")), slugsWith(p, "vfr-"))
	}
	// a floor of 0 is the full catalogue: no cap, the smaller ones after the 3,000
	full, err := st.Catalogue(access.WithAudience(bounded(t), access.AudienceOwn), catalogue.Query{Kind: catalogue.Places, Limit: 50000}, fams, at)
	if err != nil || full.Total != len(full.Items) || len(slugsWith(full, "vfrbig-")) != 3000 || !slices.Equal(slugsWith(full, "vfr-"), []string{"vfr-gross", "vfr-klein"}) {
		t.Errorf("the full catalogue: total %d, %d large, %v, %v", full.Total, len(slugsWith(full, "vfrbig-")), slugsWith(full, "vfr-"), err)
	}

	plantRule(t, cp, 1, "^bkg_gvisys$", "public", "withhold")
	if p := readAs(t, st, access.AudienceOwn, catalogue.Places, fams, at); p.Total != 0 || len(p.Items) != 0 {
		t.Errorf("a withheld gazetteer: total %d", p.Total)
	}
}

// TestChargingKeepsTheSourceRules: the newest generation's charging rows of
// the families are listed and counted; an older generation's are not, nor
// are the fuel list's rows and counts, even with the fuel family asked
// (they are no charging page). A charging family under an own-audience
// rule lists nothing for the public, and under a withhold rule nothing for
// anyone.
func TestChargingKeepsTheSourceRules(t *testing.T) {
	head := func(kind, counts string) string {
		return `insert into public.energy_page_key_heads (kind, generation, total, feed_counts, content_md5, built_at, checked_at, build_ms)
		 values ('` + kind + `', 900, 5, '` + counts + `', 'x', now(), now(), 0)
		 on conflict (kind) do update set generation = 900, total = 5, feed_counts = excluded.feed_counts`
	}
	key := func(kind string, gen, ord int, family, slug string) string {
		fam := "null"
		if family != "" {
			fam = "'" + family + "'"
		}
		return `insert into public.energy_page_keys (kind, generation, ord, source_feed, item_id, slug, day)
		 values ('` + kind + `', ` + strconv.Itoa(gen) + `, ` + strconv.Itoa(ord) + `, ` + fam + `, '` + slug + `', '` + slug + `', '2026-11-30')`
	}
	st, cp := private(t,
		head("charging", `{"vfr_charge": 2, "vfr_other": 1}`), head("fuel", `{"tankerkoenig": 5}`),
		key("charging", 900, 1, "vfr_charge", "vfr-c1"), key("charging", 900, 2, "vfr_charge", "vfr-c2"),
		key("charging", 900, 3, "vfr_other", "vfr-c3"), key("charging", 899, 1, "vfr_charge", "vfr-old"),
		key("fuel", 900, 1, "", "vfr-f1"), key("fuel", 900, 2, "", "vfr-f2"))
	at := time.Now()
	fams := []string{"tankerkoenig", "vfr_charge"}
	p := readAs(t, st, access.AudienceOwn, catalogue.Charging, fams, at)
	if got := slugsWith(p, "vfr-"); !slices.Equal(got, []string{"vfr-c1", "vfr-c2"}) || p.Total != 2 || !slices.Equal(p.Families, []string{"vfr_charge"}) {
		t.Errorf("listed %v total %d families %v", got, p.Total, p.Families)
	}
	if p := readAs(t, st, access.AudienceOwn, catalogue.Charging, []string{"tankerkoenig"}, at); p.Total != 0 || len(p.Items) != 0 {
		t.Errorf("the fuel list read as charging: %+v", p)
	}
	plantRule(t, cp, 2, "^vfr_charge$", "own", "open")
	if p := readAs(t, st, access.AudiencePublic, catalogue.Charging, fams, at); p.Total != 0 || len(p.Items) != 0 {
		t.Errorf("an own-audience family, read by the public: %+v", p)
	}
	if p := readAs(t, st, access.AudienceOwn, catalogue.Charging, fams, at); p.Total != 2 {
		t.Errorf("an own-audience family, read by its audience: %+v", p)
	}
	plantRule(t, cp, 1, "^vfr_charge$", "public", "withhold")
	if p := readAs(t, st, access.AudienceOwn, catalogue.Charging, fams, at); p.Total != 0 || len(p.Items) != 0 {
		t.Errorf("a withheld family: %+v", p)
	}
}

// TestRoadsKeepTheirRuleAndTheSourceRules: a Land road with a situation in
// force of a family checked within its cadences is listed; one whose
// situation ended three days ago is listed, eight days ago not; one whose
// situation has not begun is not, nor one in force of a family unchecked
// for a day. The family under an own-audience rule lists nothing for the
// public, under a withhold rule nothing for anyone. The Land pages' stamp
// follows the road operator's family the same way.
func TestRoadsKeepTheirRuleAndTheSourceRules(t *testing.T) {
	feed := func(key, checked string) []string {
		return []string{`insert into public.feed_catalog (feed_key, provider, display_name, licence_id, cadence_s)
		 select '` + key + `', 'p', '` + key + `', (select licence_id from public.feed_catalog limit 1), 300
		 on conflict (feed_key) do update set cadence_s = 300, closed_at = null`,
			`insert into control.feed_state (ledger, key, last_success_at, last_changed_at, updated_at) values ('feed', '` + key + `', ` + checked + `, now(), now())
		 on conflict (ledger, key) do update set last_success_at = excluded.last_success_at`}
	}
	event := func(family, id, road, start, end, closed string) string {
		return `insert into public.road_events (feed_key, source_id, publication_id, version, payload, event_type, road_number, overall_start, overall_end, source_feed, first_seen_at, updated_at, last_seen_at, closed_at)
		 values ('` + family + `', 'vfr', '` + id + `', 1, '{}', 'roadworks', '` + road + `', ` + start + `, ` + end + `, '` + family + `', now() - interval '20 days', now(), now(), ` + closed + `)`
	}
	rows := append(feed("roadworks_bayern", "now()"), feed("roadworks_mv", "now() - interval '1 day'")...)
	rows = append(rows,
		event("roadworks_bayern", "r1", "L9001", "now() - interval '1 hour'", "now() + interval '1 day'", "null"),
		event("roadworks_bayern", "r2", "L9002", "now() - interval '10 days'", "null", "now() - interval '3 days'"),
		event("roadworks_bayern", "r3", "L9003", "now() - interval '10 days'", "null", "now() - interval '8 days'"),
		event("roadworks_bayern", "r4", "L9004", "now() + interval '1 day'", "now() + interval '2 days'", "null"),
		event("roadworks_mv", "r5", "L9005", "now() - interval '1 hour'", "now() + interval '1 day'", "null"),
		// A motorway's situation in a road family: a key no road page is.
		event("roadworks_bayern", "r6", "A9", "now() - interval '1 hour'", "now() + interval '1 day'", "null"),
		`insert into public.motorway_summary (road, refreshed_at, tick, closures, jams, warnings, roadworks) values ('A999', now(), now() + interval '1 minute', 0, 0, 0, 0)`)
	st, cp := private(t, rows...)
	at := time.Now()
	fams := []string{"autobahn", "roadworks_bayern", "roadworks_mv"}
	roads := func(aud access.Audience) []string {
		p := readAs(t, st, aud, catalogue.Roads, fams, at)
		return append(slugsWith(p, "by/l900"), slugsWith(p, "mv/l900")...)
	}
	stamped := func(aud access.Audience) bool {
		return readAs(t, st, aud, catalogue.States, fams, at).Items[0].LastModified != nil
	}
	if got := roads(access.AudiencePublic); !slices.Equal(got, []string{"by/l9001", "by/l9002"}) || !stamped(access.AudiencePublic) {
		t.Errorf("listed %v, Länder stamped %v", got, stamped(access.AudiencePublic))
	}
	for _, e := range readAs(t, st, access.AudiencePublic, catalogue.Roads, fams, at).Items {
		if e.Slug == "" || strings.Contains(e.Slug, "a9") {
			t.Errorf("the motorway's key is listed as a road page: %q", e.Slug)
		}
	}
	plantRule(t, cp, 2, "^(roadworks_bayern|autobahn)$", "own", "open")
	if got := roads(access.AudiencePublic); len(got) != 0 || stamped(access.AudiencePublic) {
		t.Errorf("own-audience families, read by the public: %v, stamped %v", got, stamped(access.AudiencePublic))
	}
	if got := roads(access.AudienceOwn); !slices.Equal(got, []string{"by/l9001", "by/l9002"}) || !stamped(access.AudienceOwn) {
		t.Errorf("own-audience families, read by their audience: %v", got)
	}
	plantRule(t, cp, 1, "^(roadworks_bayern|autobahn)$", "public", "withhold")
	if got := roads(access.AudienceOwn); len(got) != 0 || stamped(access.AudienceOwn) {
		t.Errorf("withheld families: %v, stamped %v", got, stamped(access.AudienceOwn))
	}
}

// TestTheRoadListChangesWithTheClockAlone reads, one family at a time, the
// instant each clock-only change of the road rule falls: an ended situation
// turning too old, a validity window closing and the next one opening, a
// stated start or end arriving, and a family's check turning stale. Each family but
// the last is checked once a day, so its freshness ends three days on.
func TestTheRoadListChangesWithTheClockAlone(t *testing.T) {
	feed := func(key, checked string, cadence int) []string {
		return []string{`insert into public.feed_catalog (feed_key, provider, display_name, licence_id, cadence_s)
		 select '` + key + `', 'p', '` + key + `', (select licence_id from public.feed_catalog limit 1), ` + strconv.Itoa(cadence) + `
		 on conflict (feed_key) do update set cadence_s = excluded.cadence_s, closed_at = null`,
			`insert into control.feed_state (ledger, key, last_success_at, last_changed_at, updated_at) values ('feed', '` + key + `', ` + checked + `, now(), now())
		 on conflict (ledger, key) do update set last_success_at = excluded.last_success_at`}
	}
	event := func(family, id, road, start, end, closed, windows string) string {
		return `insert into public.road_events (feed_key, source_id, publication_id, version, payload, event_type, road_number, overall_start, overall_end, valid_windows, source_feed, first_seen_at, updated_at, last_seen_at, closed_at)
		 values ('` + family + `', 'vfr', '` + id + `', 1, '{}', 'roadworks', '` + road + `', ` + start + `, ` + end + `, ` + windows + `, '` + family + `', now() - interval '20 days', now(), now(), ` + closed + `)`
	}
	const day = 24 * 60 * 60
	var rows []string
	for _, f := range []string{"roadworks_ald_ni", "roadworks_ald_sn", "roadworks_ald_th", "roadworks_nlstbv", "roadworks_bayern"} {
		rows = append(rows, feed(f, "now()", day)...)
	}
	rows = append(rows, feed("roadworks_mv", "now() - interval '10 minutes'", 300)...)
	rows = append(rows,
		event("roadworks_ald_ni", "c1", "L9101", "now() - interval '10 days'", "null", "now() - interval '3 days'", "null"),
		event("roadworks_ald_sn", "c2", "S9102", "now() - interval '1 day'", "null", "null",
			`tstzmultirange(tstzrange(now() - interval '1 hour', now() + interval '2 hours'), tstzrange(now() + interval '5 hours', now() + interval '6 hours'))`),
		event("roadworks_ald_th", "c3", "L9103", "now() - interval '1 day'", "null", "null",
			`tstzmultirange(tstzrange(now() - interval '3 hours', now() - interval '1 hour'), tstzrange(now() + interval '5 hours', now() + interval '6 hours'))`),
		event("roadworks_nlstbv", "c4", "L9104", "now() + interval '3 hours'", "null", "null", "null"),
		event("roadworks_bayern", "c6", "L9106", "now() - interval '1 day'", "now() + interval '4 hours'", "null", "null"),
		event("roadworks_mv", "c5", "L9105", "now() - interval '1 day'", "null", "null", "null"))
	st, _ := private(t, rows...)
	at := time.Now()
	for _, c := range []struct {
		family, why string
		listed      bool
		in          time.Duration
	}{
		{"roadworks_ald_ni", "its one situation ended three days ago and leaves the rule at seven", true, 4 * 24 * time.Hour},
		{"roadworks_ald_sn", "its window in force closes", true, 2 * time.Hour},
		{"roadworks_ald_th", "its next window opens", false, 5 * time.Hour},
		{"roadworks_nlstbv", "its stated start arrives", false, 3 * time.Hour},
		{"roadworks_bayern", "its stated end arrives and it turns from active to ended", true, 4 * time.Hour},
		{"roadworks_mv", "its check, ten minutes old, turns older than three cadences of five minutes", true, 5 * time.Minute},
	} {
		p := readAs(t, st, access.AudiencePublic, catalogue.Roads, []string{c.family}, at)
		if listed := len(p.Items) == 1; listed != c.listed {
			t.Errorf("%s: listed %v (%v), want %v", c.family, listed, p.Items, c.listed)
		}
		if want := at.Add(c.in); p.ChangesAt.Before(want.Add(-time.Minute)) || p.ChangesAt.After(want.Add(time.Minute)) {
			t.Errorf("%s: the list changes at %v, want %v on, when %s", c.family, p.ChangesAt, c.in, c.why)
		}
	}
}

// The slugs are read per Gemeinde key from place_slugs: a key with none is
// absent, and no key reads none.
func TestTownSlugsReadEachKeysSlug(t *testing.T) {
	st, cp := private(t)
	ownerExec(t, cp, `insert into public.place_slugs (ags, slug, name, assigned_at) values ('99000021', 'vfr-fuel-town', 'x', now())`)
	got, err := st.TownSlugs(bounded(t), []string{"99000021", "99000022"})
	if err != nil || len(got) != 1 || got["99000021"] != "vfr-fuel-town" {
		t.Errorf("slugs %v %v", got, err)
	}
	if got, err := st.TownSlugs(bounded(t), nil); err != nil || len(got) != 0 {
		t.Errorf("no key: %v %v", got, err)
	}
}
