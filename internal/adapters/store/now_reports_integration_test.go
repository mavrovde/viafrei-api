//go:build integration

package store_test

import (
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/mavrovde/viafrei-api/internal/domain/access"
	"github.com/mavrovde/viafrei-api/internal/domain/now"
)

// reportEvent is a road operator's row on the A97, observed ago before now.
func reportEvent(ago, kind, id, lon string) string {
	return `insert into public.autobahn_events (observed_at, road, kind, ext_id, title, subtitle, geom, source)
	 values (now() - interval '` + ago + `', 'A97', '` + kind + `', '` + id + `', 'A97 | AS Eins - AS Zwei', 'Nord -> Süd',
	         st_setsrid(st_makepoint(` + lon + `, 47.6), 4326)::geography, 'autobahn')`
}

// nowReportsSeed are the reports and junctions TestNowReadsTheReportsInForce plants.
var nowReportsSeed = []string{
	reportEvent("1 minute", "closure", "r1", "9.001"),
	reportEvent("2 minutes", "roadworks", "r2", "9.101"),
	reportEvent("2 hours", "closure", "r3", "9.201"),
	// an item of the newest sweep whose stated start is an hour ahead,
	// with no description to bound its validity: only its start keeps it out
	`insert into public.autobahn_events (observed_at, road, kind, ext_id, title, subtitle, geom, source, raw)
	 values (now() - interval '1 minute', 'A97', 'roadworks', 'r4', 'A97 | AS Drei - AS Vier', 'Nord -> Süd',
	         st_setsrid(st_makepoint(9.301, 47.6), 4326)::geography, 'autobahn',
	         jsonb_build_object('startTimestamp', to_char((now() + interval '1 hour') at time zone 'UTC', 'YYYY-MM-DD"T"HH24:MI:SS"Z"')))`,
	`insert into public.gazetteer_places (kind, name, name_norm, source_id, external_id, road, geom) values
	   ('junction', 'AS Eins', 'as eins', 'autobahn', 'j-970001', 'A97', st_setsrid(st_makepoint(9.0, 47.6), 4326)::geography),
	   ('junction', 'AS Fremd', 'as fremd', 'autobahn', 'j-970002', 'A96', st_setsrid(st_makepoint(9.1, 47.6), 4326)::geography)`,
	`insert into public.tmc_locations (cid, tabcd, lcd, lcl_version, class, tcd, stcd, road_number, junction_no, name, geom) values
	   (58, 1, 970002, '22.0', 'P', 1, 3, 'A97', '2', 'Zwei', vf_test.point(st_setsrid(st_makepoint(9.1, 47.6), 4326))),
	   (58, 1, 970001, '22.0', 'P', 1, 1, 'A97', '1', ' Eins ', vf_test.point(st_setsrid(st_makepoint(9.0, 47.6), 4326))),
	   (58, 1, 970003, '22.0', 'P', 1, 3, 'A97', null, '', vf_test.point(st_setsrid(st_makepoint(9.2, 47.6), 4326)))`,
}

// TestNowReadsTheReportsInForce: the road operator's items of its sweep at
// most half an hour old are in force, an older one is not, nor one whose
// stated start is an hour ahead; a family not asked reads nothing; the
// nearest named junction of the road is found within its radius, never
// one of another road or farther; the location-code list names the road's
// junctions in code order.
func TestNowReadsTheReportsInForce(t *testing.T) {
	st, _ := private(t, nowReportsSeed...)
	ctx := access.WithAudience(bounded(t), access.AudienceOwn)
	rows, err := st.NowReports(ctx, []string{"autobahn"}, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	var keys []string
	for _, r := range rows {
		if r.Road != nil && *r.Road == "A97" {
			keys = append(keys, r.SourceKey)
		}
	}
	slices.Sort(keys)
	if !slices.Equal(keys, []string{"r1", "r2"}) {
		t.Fatalf("in force %v of %+v", keys, rows)
	}
	if none, err := st.NowReports(ctx, []string{"nms_events"}, time.Now()); err != nil || slices.ContainsFunc(none, func(r now.ReportRow) bool { return r.Origin == "autobahn" }) {
		t.Errorf("of another family: %+v %v", none, err)
	}
	road, far := "A97", "A96"
	lon, lat, lon2 := 9.001, 47.6, 9.5
	near, err := st.NowReportPlaces(ctx, []now.Event{{Road: &road, Lon: &lon, Lat: &lat}, {Road: &far, Lon: &lon2, Lat: &lat}, {Road: &road, Lon: &lon2, Lat: &lat}})
	if err != nil || len(near) != 3 || near[0].Ord != 1 || near[0].Name == nil || *near[0].Name != "AS Eins" || *near[0].Source != "autobahn" ||
		*near[0].Metres < 50 || *near[0].Metres > 100 || !near[0].Loaded || near[1].Name != nil || near[2].Name != nil {
		t.Errorf("places %+v %v", near, err)
	}
	js, err := st.NowJunctions(ctx, []string{"A97"}, []string{"bast_lcl"})
	if err != nil || len(js) != 2 || js[0] != (now.Junction{Road: "A97", No: "1", Name: "Eins", Subtype: 1}) || js[1] != (now.Junction{Road: "A97", No: "2", Name: "Zwei", Subtype: 3}) {
		t.Errorf("junctions %+v %v", js, err)
	}
}

// publisherFeed is a message publisher family with a five-minute cadence,
// its newest check ago before now.
func publisherFeed(family, ago string) []string {
	return []string{`insert into public.feed_catalog (feed_key, provider, display_name, licence_id, cadence_s)
		 select '` + family + `', 'p', '` + family + `', (select licence_id from public.feed_catalog limit 1), 300
		 on conflict (feed_key) do update set cadence_s = 300, closed_at = null`,
		`insert into control.feed_state (ledger, key, last_success_at, last_changed_at, updated_at)
		 values ('feed', '` + family + `', now() - interval '` + ago + `', now(), now())
		 on conflict (ledger, key) do update set last_success_at = excluded.last_success_at`}
}

// publisherEvent is a message of the family with id on the A97, of the
// event type and the payload, with the columns set (column = value pairs
// over the in-force default).
func publisherEvent(family, id, eventType, payload string, set ...string) string {
	row := `insert into public.road_events (feed_key, source_id, publication_id, version, payload, event_type, road_number, geom,
	    overall_start, overall_end, source_feed, feed_ts, first_seen_at, updated_at, last_seen_at)
	  values ('` + family + `', '` + family + `', '` + id + `', 1, ` + payload + `, '` + eventType + `', 'A97',
	    st_setsrid(st_makepoint(9.05, 47.6), 4326), now() - interval '1 hour', null, '` + family + `', now(), now(), now(), now())`
	if len(set) == 0 {
		return row
	}
	return row + `; update public.road_events set ` + strings.Join(set, ", ") + ` where feed_key = '` + family + `' and publication_id = '` + id + `'`
}

// reportKeys are the source keys of the rows of the family.
func reportKeys(rows []now.ReportRow, family string) []string {
	var keys []string
	for _, r := range rows {
		if r.Source == family {
			keys = append(keys, r.SourceKey)
		}
	}
	slices.Sort(keys)
	return keys
}

// TestNowReadsThePublishersMessagesInForce: a publisher's message is read
// while it is open, unrestricted, in force at the read's time, begun and
// its publisher checked within its cadences; each condition's other side
// is not read, and a publisher whose newest check is stale reads nothing.
// A jam message is one while active, not cleared in its own words and its
// version at most six hours old; works words mark one as works.
func TestNowReadsThePublishersMessagesInForce(t *testing.T) {
	jam := func(text, age string) string {
		return strings.Replace(jamPayload("queuingTraffic", "active", text), "now() - interval '5 minutes'", "now() - interval '"+age+"'", 1)
	}
	rows := append(publisherFeed("vfr_pub", "1 minute"), publisherFeed("vfr_stale", "2 hours")...)
	rows = append(rows,
		publisherEvent("vfr_pub", "ok", "roadworks", `'{}'::jsonb`),
		publisherEvent("vfr_pub", "closed", "roadworks", `'{}'::jsonb`, "closed_at = now() - interval '1 minute'"),
		publisherEvent("vfr_pub", "restricted", "roadworks", `'{}'::jsonb`, "confidentiality = 'internalUse'"),
		publisherEvent("vfr_pub", "ended", "roadworks", `'{}'::jsonb`, "overall_end = now() - interval '1 minute'"),
		publisherEvent("vfr_pub", "later", "roadworks", `'{}'::jsonb`, "overall_start = now() + interval '1 hour'"),
		publisherEvent("vfr_pub", "jam", "abnormalTraffic", jam("A97 2 km Stau", "5 minutes")),
		publisherEvent("vfr_pub", "cleared", "abnormalTraffic", jam("A97 Verkehr wieder frei", "5 minutes")),
		publisherEvent("vfr_pub", "aged", "abnormalTraffic", jam("A97 2 km Stau", "7 hours")),
		publisherEvent("vfr_pub", "works", "abnormalTraffic", jam("A97 Baustelle, Stau", "5 minutes")),
		publisherEvent("vfr_stale", "silent", "roadworks", `'{}'::jsonb`))
	st, _ := private(t, rows...)
	ctx := access.WithAudience(bounded(t), access.AudienceOwn)
	got, err := st.NowReports(ctx, []string{"vfr_pub", "vfr_stale"}, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	if keys := reportKeys(got, "vfr_pub"); !slices.Equal(keys, []string{"aged", "cleared", "jam", "ok", "works"}) {
		t.Fatalf("in force %v", keys)
	}
	if keys := reportKeys(got, "vfr_stale"); len(keys) != 0 {
		t.Errorf("of a stale publisher %v", keys)
	}
	flags := map[string][2]*bool{}
	for _, r := range got {
		flags[r.SourceKey] = [2]*bool{r.JamRecord, r.WorksText}
	}
	is := func(v *bool, want bool) bool { return v != nil && *v == want }
	if f := flags["jam"]; !is(f[0], true) || !is(f[1], false) {
		t.Errorf("a jam %v %v", f[0], f[1])
	}
	if f := flags["cleared"]; !is(f[0], false) {
		t.Errorf("an all-clear is a jam: %v", f[0])
	}
	if f := flags["aged"]; !is(f[0], false) {
		t.Errorf("a jam of seven hours ago: %v", f[0])
	}
	if f := flags["works"]; !is(f[1], true) {
		t.Errorf("works words: %v", f[1])
	}
	if f := flags["ok"]; f[0] != nil || f[1] != nil {
		t.Errorf("not a traffic message: %v %v", f[0], f[1])
	}
	later, err := st.NowReports(ctx, []string{"vfr_pub"}, time.Now().Add(2*time.Hour))
	if err != nil || len(reportKeys(later, "vfr_pub")) != 0 {
		t.Errorf("read two hours on, its publisher's check out of its cadences: %v %v", reportKeys(later, "vfr_pub"), err)
	}
}

// TestReportsKeepTheSourceRules: the publishers', the road operator's and
// the location-code list's families each answer the reports tile while
// their source rule gives them to the key: an own-audience family to its
// own audience only, a withheld one to nobody.
func TestReportsKeepTheSourceRules(t *testing.T) {
	rows := append(publisherFeed("vfr_pub", "1 minute"),
		publisherEvent("vfr_pub", "ok", "roadworks", `'{}'::jsonb`),
		reportEvent("1 minute", "closure", "r1", "9.001"),
		`insert into public.tmc_locations (cid, tabcd, lcd, lcl_version, class, tcd, stcd, road_number, junction_no, name, geom) values
		   (58, 1, 970001, '22.0', 'P', 1, 1, 'A97', '1', 'Eins', vf_test.point(st_setsrid(st_makepoint(9.0, 47.6), 4326)))`)
	st, cp := private(t, rows...)
	read := func(aud access.Audience) (pub, road []string, junctions int) {
		t.Helper()
		ctx := access.WithAudience(bounded(t), aud)
		got, err := st.NowReports(ctx, []string{"vfr_pub", "autobahn"}, time.Now())
		if err != nil {
			t.Fatal(err)
		}
		js, err := st.NowJunctions(ctx, []string{"A97"}, []string{"bast_lcl"})
		if err != nil {
			t.Fatal(err)
		}
		return reportKeys(got, "vfr_pub"), reportKeys(got, "autobahn"), len(js)
	}
	full := func(p, r []string, j int) bool {
		return slices.Equal(p, []string{"ok"}) && slices.Equal(r, []string{"r1"}) && j == 1
	}
	if p, r, j := read(access.AudiencePublic); !full(p, r, j) {
		t.Fatalf("before any rule %v %v %d", p, r, j)
	}
	if js, err := st.NowJunctions(access.WithAudience(bounded(t), access.AudienceOwn), []string{"A97"}, []string{"autobahn"}); err != nil || len(js) != 0 {
		t.Errorf("junctions without the list's family %+v %v", js, err)
	}
	plantRule(t, cp, -2, "^(vfr_pub|autobahn|bast_lcl)$", "own", "open")
	if p, r, j := read(access.AudiencePublic); len(p)+len(r)+j != 0 {
		t.Errorf("own-audience families read by the public %v %v %d", p, r, j)
	}
	if p, r, j := read(access.AudienceOwn); !full(p, r, j) {
		t.Errorf("own-audience families read by their audience %v %v %d", p, r, j)
	}
	plantRule(t, cp, -3, "^(vfr_pub|autobahn|bast_lcl)$", "public", "withhold")
	if p, r, j := read(access.AudienceOwn); len(p)+len(r)+j != 0 {
		t.Errorf("withheld families %v %v %d", p, r, j)
	}
}
