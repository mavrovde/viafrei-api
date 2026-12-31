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
	"github.com/mavrovde/viafrei-api/internal/domain/answers"
	"github.com/mavrovde/viafrei-api/internal/domain/catalogue"
	"github.com/mavrovde/viafrei-api/internal/domain/geo"
	"github.com/mavrovde/viafrei-api/internal/domain/now"
	"github.com/mavrovde/viafrei-api/internal/domain/provenance"
	"github.com/mavrovde/viafrei-api/internal/domain/roads"
	"github.com/mavrovde/viafrei-api/internal/testkit/answerseed"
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
		place("99000011", "50000"), strings.Replace(place("99000012", "2000000"), "'x'", "'Groß (Ort)'", 1), place("99000013", "9000"), place("99000014", "300"), place("99000015", "null"),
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
		var ags, name string
		ownerOf(t, cp, `select ags from public.place_slugs where slug = '`+e.Slug+`'`, &ags)
		ownerOf(t, cp, `select name from public.gazetteer_places where closed_at is null and kind = 'city' and source_id = 'bkg_gvisys' and admin_code = '`+ags+`'`, &name)
		if e.Name == nil || *e.Name != name {
			t.Errorf("%s: name %v, the gazetteer's is %s", e.Slug, e.Name, name)
		}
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

// restrictable is a publisher the platform never knew, whose messages the
// reads of road_events are asked for.
const restrictable = "invented_messages"

// restrictableSeed is a message of restrictable at the A101's junction
// Sausneskamp, a jam near Berlin and a message on a federal road, and a
// sweep of the road operator's over the A101, without which the read of a
// motorway stops before its plans.
func restrictableSeed() []string {
	jam := jamPayload("queuingTraffic", "active", "2 km Stau")
	return append(publisherFeed(restrictable, "1 minute"),
		`select vf_test.ensure_day('public.autobahn_events', now())`,
		`insert into public.autobahn_events (observed_at, road, kind, ext_id, title, subtitle, source)
		 values (now() - interval '1 minute', 'A101', 'roadworks', 'swept', 'A101 | Baustelle', 'Nord -> Süd', 'autobahn')`,
		publisherEvent(restrictable, "at-a101", "accident", jam, "geom = st_setsrid(st_makepoint(12.273215, 50.840925), 4326)", "road_number = 'A101'"),
		publisherEvent(restrictable, "berlin", "abnormalTraffic", jam, "geom = st_setsrid(st_makepoint(13.41, 52.51767), 4326)", "road_number = 'A100'"),
		publisherEvent(restrictable, "at-b9901", "accident", `'{}'::jsonb`, "road_number = 'B9901'"))
}

// messageRead is a read of road_events: whether it gives a message of
// restrictable.
type messageRead struct {
	name  string
	gives func(ctx context.Context, st *store.Store) (bool, error)
}

// having is whether one of rows is restrictable's by family.
func having[T any](rows []T, err error, family func(T) string) (bool, error) {
	return slices.ContainsFunc(rows, func(r T) bool { return family(r) == restrictable }), err
}

func situationFamily(s roads.Situation) string { return s.Family }

// messageReadsOf are the reads, asked at at with the family as a key's gate
// would let it through; id is the situation of the message on the A101.
func messageReadsOf(at time.Time, id string) []messageRead {
	fams := []string{restrictable}
	near := roads.AreaQuery{At: geo.Point{Lat: 50.840925, Lon: 12.273215}, RadiusM: 2000, Limit: 50}
	list := func(q roads.AreaQuery) func(context.Context, *store.Store) (bool, error) {
		return func(ctx context.Context, st *store.Store) (bool, error) {
			p, err := st.SituationsNear(ctx, q, onRoads(fams), at)
			some, err := having(p.Items, err, situationFamily)
			return some || len(p.Messages) > 0, err
		}
	}
	corridor := func(q roads.CorridorQuery) func(context.Context, *store.Store) (bool, error) {
		q.Limit = 50
		return func(ctx context.Context, st *store.Store) (bool, error) {
			p, err := st.SituationsOnRoad(ctx, q, onRoads(fams), at)
			some, err := having(p.Items, err, situationFamily)
			return some || len(p.Messages) > 0 || len(p.Covering) > 0, err
		}
	}
	return []messageRead{
		{"the messages along a motorway", func(ctx context.Context, st *store.Store) (bool, error) {
			r, err := st.MotorwayMessages(ctx, "A101", fams, at)
			return having(r.Rows, err, func(v roads.MessageRow) string { return v.Source })
		}},
		{"the road pages listed", func(ctx context.Context, st *store.Store) (bool, error) {
			p, err := st.Catalogue(ctx, catalogue.Query{Kind: catalogue.Roads, Limit: 50000}, fams, at)
			return slices.ContainsFunc(p.Items, func(e catalogue.Entry) bool { return strings.Contains(e.Slug, "b9901") }), err
		}},
		{"a road's page", func(ctx context.Context, st *store.Store) (bool, error) {
			rows, err := st.RoadSituations(ctx, catalogue.RoadPage{Key: "B9901"}, fams, at, 50)
			return having(rows, err, func(v catalogue.RoadSituationRow) string { return v.Family })
		}},
		{"a motorway's plan in force", func(ctx context.Context, st *store.Store) (bool, error) {
			r, err := st.Motorway(ctx, roads.MotorwayQuery{Road: "A101", Limit: 10, Now: at, Plans: fams})
			return having(r.Plans, err, func(v roads.PlanNow) string { return v.Family })
		}},
		{"a road's status", func(ctx context.Context, st *store.Store) (bool, error) {
			r, err := st.RoadStatus(ctx, roads.RoadStatusQuery{Road: "A101", Now: at, WindowEnd: at.Add(time.Hour), Open: fams, Limit: 10})
			return having(r.Planned, err, func(v roads.RoadStatusPlannedRow) string { return v.Family })
		}},
		{"a road's strategies", func(ctx context.Context, st *store.Store) (bool, error) {
			r, err := st.RoadStatus(ctx, roads.RoadStatusQuery{Road: "A101", Now: at, WindowEnd: at.Add(time.Hour), Strategies: fams, Limit: 10})
			return having(r.Strategies, err, func(v roads.StrategyRow) string { return v.Family })
		}},
		{"a motorway's plans", func(ctx context.Context, st *store.Store) (bool, error) {
			r, err := st.MotorwayPlans(ctx, "A101", fams, at, false)
			return having(r.Rows, err, func(v roads.StrategyRow) string { return v.Family })
		}},
		{"the jams around the cities", func(ctx context.Context, st *store.Store) (bool, error) {
			rows, err := st.NowJamsPolice(ctx, fams, nil, at)
			return having(rows, err, func(v now.PoliceJamRow) string {
				if v.Family == nil {
					return ""
				}
				return *v.Family
			})
		}},
		{"the reports in force", func(ctx context.Context, st *store.Store) (bool, error) {
			rows, err := st.NowReports(ctx, fams, at)
			return having(rows, err, func(v now.ReportRow) string { return v.Source })
		}},
		{"the national counts", func(ctx context.Context, st *store.Store) (bool, error) {
			r, err := st.National(ctx, "roads", fams, at, time.Hour)
			return len(r.Rows) > 0, err
		}},
		{"the motorways listed", func(ctx context.Context, st *store.Store) (bool, error) {
			ms, _, _, err := st.Motorways(ctx, roads.CatalogueQuery{Limit: roads.CatalogueDefaultLimit}, fams, at)
			return slices.ContainsFunc(ms, func(m roads.Motorway) bool { return m.Situations > 0 }), err
		}},
		{"the motorways' lamps", func(ctx context.Context, st *store.Store) (bool, error) {
			lamps, err := st.RoadLamps(ctx, []string{"A101"}, onRoads(fams), at)
			return len(lamps["A101"].Messages) > 0, err
		}},
		{"the situations near a point", list(near)},
		{"the situations of the country", list(roads.AreaQuery{State: "de", Limit: 50})},
		{"the situations on a motorway", corridor(roads.CorridorQuery{Road: "A101"})},
		{"the situations on another road", corridor(roads.CorridorQuery{Road: "B9901", Unregistered: true, Class: "federal"})},
		{"a situation", func(ctx context.Context, st *store.Store) (bool, error) {
			s, err := st.Situation(ctx, id, fams, time.Time{})
			if s.ID == "" { // none is an error of its own
				return false, ctx.Err()
			}
			return s.Family == restrictable, err
		}},
		{"situations by id", func(ctx context.Context, st *store.Store) (bool, error) {
			rows, err := st.Situations(ctx, []string{id}, fams, time.Time{})
			return having(rows, err, situationFamily)
		}},
		{"the new messages", func(ctx context.Context, st *store.Store) (bool, error) {
			rows, err := st.NewMessages(ctx, fams, at, at.Add(-30*time.Minute), 50)
			return having(rows, err, situationFamily)
		}},
	}
}

// restrictions are the ways a message is restricted, one after the other on
// the same rows, with whom it still reaches.
var restrictions = []struct {
	name        string
	plant       func(t *testing.T, cp *pgtest.DB)
	public, own bool
}{
	{"open", func(*testing.T, *pgtest.DB) {}, true, true},
	{"for own keys by its source's rule", func(t *testing.T, cp *pgtest.DB) { plantRule(t, cp, 3, "^"+restrictable+"$", "own", "open") }, false, true},
	{"withheld by its source's rule", func(t *testing.T, cp *pgtest.DB) { plantRule(t, cp, 2, "^"+restrictable+"$", "public", "withhold") }, false, false},
	{"open again", func(t *testing.T, cp *pgtest.DB) { plantRule(t, cp, 1, "^"+restrictable+"$", "public", "open") }, true, true},
	{"restricted by its publisher", func(t *testing.T, cp *pgtest.DB) {
		ownerExec(t, cp, `update public.road_events set confidentiality = 'internalUse' where feed_key = '`+restrictable+`'`)
	}, false, false},
}

// TestNoReadGivesARestrictedMessage: each read of the traffic messages, asked
// with a family the key's gate let through, gives its messages to the keys
// its source's rule and its publisher name, and to no other.
func TestNoReadGivesARestrictedMessage(t *testing.T) {
	store.UnknownToThePlatform(t)
	before := answers.Use(answerseed.Set(answers.Registered{Source: restrictable, Answers: []byte(`{"reads": ["road_pages"]}`)}))
	t.Cleanup(func() { answers.Use(before) })
	st, cp := private(t, restrictableSeed()...)
	at := time.Now()
	p, err := st.SituationsNear(bounded(t), roads.AreaQuery{State: "de", Limit: 50}, onRoads([]string{restrictable}), at)
	i := slices.IndexFunc(p.Items, func(s roads.Situation) bool { return s.OriginKey == "at-a101" })
	if err != nil || i < 0 {
		t.Fatalf("the message is not listed: %+v %v", ids(p.Items), err)
	}
	reads := messageReadsOf(at, p.Items[i].ID)
	for _, c := range restrictions {
		c.plant(t, cp)
		for _, r := range reads {
			t.Run(c.name+"/"+r.name, func(t *testing.T) {
				for aud, want := range map[access.Audience]bool{access.AudiencePublic: c.public, access.AudienceOwn: c.own} {
					if got, err := r.gives(access.WithAudience(bounded(t), aud), st); err != nil || got != want {
						t.Errorf("%s key: given %v, %v", aud, got, err)
					}
				}
			})
		}
	}
}

// TestTheLampOfACrossingCountsNoRestrictedMessage: the page of a crossing
// motorway's point counts a message there while its source's rule gives it.
func TestTheLampOfACrossingCountsNoRestrictedMessage(t *testing.T) {
	store.UnknownToThePlatform(t)
	st, cp := private(t, append(slices.Clone(crossingsSeed), publisherEvent(restrictable, "x-msg", "accident", `'{}'::jsonb`,
		"geom = st_setsrid(st_makepoint(9.111, 48.7), 4326)", "road_number = 'A96'"))...)
	count := func() int {
		t.Helper()
		read, err := st.MotorwayCrossings(bounded(t), "A97", onRoads([]string{restrictable}), crossingsNow)
		if err != nil {
			t.Fatal(err)
		}
		n := 0
		for _, p := range read.Pages {
			n += len(p.Messages)
		}
		return n
	}
	if n := count(); n == 0 {
		t.Fatal("the message is not counted while it is open")
	}
	plantRule(t, cp, 0, "^"+restrictable+"$", "own", "open")
	if n := count(); n != 0 {
		t.Errorf("%d messages of a source for own keys, counted for another", n)
	}
}

// TestACopyNamesNoRestrictedOriginal: a message linked to its original names
// the original's id only while the key may read the original's source.
func TestACopyNamesNoRestrictedOriginal(t *testing.T) {
	store.UnknownToThePlatform(t)
	linked := answers.Current().Copies().Linked
	if len(linked) == 0 {
		t.Fatal("no source is linked to its originals")
	}
	rows := append(restrictableSeed(), publisherFeed(linked[0], "1 minute")...)
	st, cp := private(t, append(rows,
		publisherEvent(linked[0], "copy", "accident", `'{}'::jsonb`, "geom = st_setsrid(st_makepoint(12.273215, 50.840925), 4326)", "road_number = 'A101'"),
		`insert into public.road_event_twins (twin_id, origin_id, rule, score)
		 select c.id, o.id, 'asb_node', 3 from public.road_events c, public.road_events o where c.publication_id = 'copy' and o.publication_id = 'at-a101'`)...)
	named := func(aud access.Audience, fams ...string) string {
		t.Helper()
		r, err := st.MotorwayMessages(access.WithAudience(bounded(t), aud), "A101", append(fams, linked[0]), time.Now())
		if err != nil {
			t.Fatal(err)
		}
		for _, row := range r.Rows {
			if row.SourceKey == "copy" {
				if row.TwinOf == nil {
					return ""
				}
				return *row.TwinOf
			}
		}
		t.Fatalf("the copy is not read: %+v", r.Rows)
		return ""
	}
	if got := named(access.AudiencePublic, restrictable); got != "at-a101" {
		t.Errorf("an open original: %q", got)
	}
	if got := named(access.AudiencePublic); got != "" {
		t.Errorf("an original of a family the key may not read: %q", got)
	}
	plantRule(t, cp, 0, "^"+restrictable+"$", "own", "open")
	if got := named(access.AudiencePublic, restrictable); got != "" {
		t.Errorf("an original for own keys, asked by another: %q", got)
	}
	if got := named(access.AudienceOwn, restrictable); got != "at-a101" {
		t.Errorf("an original for own keys, asked by one: %q", got)
	}
}

// TestAConsumerSourceIsNoFamilyOfAnotherUse: the class of a source's rule
// (kept to consumers, or not to be passed on) is read by the gate, so the
// reads of its messages are never asked for it by a key of another use; and
// the families that have messages, named without their terms, pass that gate.
func TestAConsumerSourceIsNoFamilyOfAnotherUse(t *testing.T) {
	store.UnknownToThePlatform(t)
	st, cp := private(t, append(restrictableSeed(), factsOf(restrictable, "{licence,share_alike}", "false")...)...)
	st.WithRegisterSnapshot(0, 0).WithReferenceVersions(0)
	refused := func(use access.UseClass) access.Refusal {
		t.Helper()
		reg, err := st.Register(bounded(t))
		if err != nil {
			t.Fatal(err)
		}
		return access.NewGate(reg, access.Plan{Name: "named", UseClass: use, Sources: []string{restrictable}}, access.AudiencePublic, nil, nil).Refused(restrictable)
	}
	if got := refused("commercial"); got != access.Allowed {
		t.Fatalf("an open source: %q", got)
	}
	for i, class := range []string{"consumer_only", "no_redistribution"} {
		plantRule(t, cp, 1-i, "^"+restrictable+"$", "public", class)
		if got := refused("commercial"); got != access.UseClassForbidden {
			t.Errorf("%s, a commercial key: %q", class, got)
		}
		if got := refused("consumer"); got != access.Allowed {
			t.Errorf("%s, a consumer key: %q", class, got)
		}
	}
	if fams, err := st.Feeding(bounded(t), provenance.DatasetRoadEvents, []string{"other"}); err != nil || slices.Contains(fams, restrictable) {
		t.Errorf("a family the gate left out is named for the answer: %v %v", fams, err)
	}
}

// TestARoadsPlansAskTheirSourcesRule: a motorway's plans in force, its status
// and its strategies give a source kept to own keys to an own key alone. The
// sources are the platform's, so the parity replays both keys' reads beside
// the frozen statements.
func TestARoadsPlansAskTheirSourcesRule(t *testing.T) {
	const kept = "routing_bab"
	plans := []string{kept, "roadworks_akd"}
	st, cp := private(t, append(slices.Clone(plansSeed),
		`select vf_test.ensure_day('public.autobahn_events', now())`,
		`insert into public.autobahn_events (observed_at, road, kind, ext_id, title, subtitle, source)
		 values (now() - interval '1 minute', 'A101', 'roadworks', 'swept', 'A101 | Baustelle', 'Nord -> Süd', 'autobahn')`)...)
	plantRule(t, cp, 3, "^"+kept+"$", "own", "open")
	at := time.Now()
	given := func(aud access.Audience) map[string][]string {
		t.Helper()
		ctx := access.WithAudience(bounded(t), aud)
		m, err := st.Motorway(ctx, roads.MotorwayQuery{Road: "A101", Limit: 10, Now: at, Plans: plans})
		s, serr := st.RoadStatus(ctx, roads.RoadStatusQuery{Road: "A101", Now: at, WindowEnd: at.Add(72 * time.Hour), Open: plans, Strategies: plans, Limit: 10})
		p, perr := st.MotorwayPlans(ctx, "A101", plans, at, false)
		if err != nil || serr != nil || perr != nil {
			t.Fatalf("%s: %v %v %v", aud, err, serr, perr)
		}
		out := map[string][]string{}
		for _, v := range m.Plans {
			out["in force"] = append(out["in force"], v.Family)
		}
		for _, v := range s.Planned {
			out["status"] = append(out["status"], v.Family)
		}
		for _, v := range s.Strategies {
			out["strategies"] = append(out["strategies"], v.Family)
		}
		for _, v := range p.Rows {
			out["plans"] = append(out["plans"], v.Family)
		}
		return out
	}
	public, own := given(access.AudiencePublic), given(access.AudienceOwn)
	for _, read := range []string{"in force", "status", "strategies", "plans"} {
		if slices.Contains(public[read], kept) || !slices.Contains(public[read], "roadworks_akd") {
			t.Errorf("%s: a public key is given %v", read, public[read])
		}
		if !slices.Contains(own[read], kept) || !slices.Contains(own[read], "roadworks_akd") {
			t.Errorf("%s: an own key is given %v", read, own[read])
		}
	}
}
