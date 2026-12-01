//go:build integration

package store_test

import (
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/mavrovde/viafrei-api/internal/domain/access"
	"github.com/mavrovde/viafrei-api/internal/domain/catalogue"
)

// exitEvent is a road operator's row on the A98 at Berlin midnight today
// plus at (negative: before it), at longitude lon.
func exitEvent(at, kind, id, lon, future string) string {
	return `insert into public.autobahn_events (observed_at, road, kind, ext_id, title, subtitle, geom, source, derived_future)
	 values ((date_trunc('day', now() at time zone 'Europe/Berlin') at time zone 'Europe/Berlin') + interval '` + at + `', 'A98', '` + kind + `', '` + id + `',
	         't', 's', st_setsrid(st_makepoint(` + lon + `, 47.5), 4326)::geography, 'autobahn', ` + future + `)`
}

// exitJunction is a location-code point of the A98 at longitude lon.
func exitJunction(lcd, no, name, lon string) string {
	return `(58, 1, ` + lcd + `, '22.0', 'P', 1, 3, 'A98', ` + no + `, '` + name + `', vf_test.point(st_setsrid(st_makepoint(` + lon + `, 47.5), 4326)))`
}

// TestExitsAreListedByTheirLastSeenDay: on one motorway, a junction with a
// begun closure in today's reading, one with a roadworks site seen only in
// yesterday's closing reading, one with a lorry park filed under the
// motorway, are listed; one with only a site announced for later, one with
// a site last seen the day before yesterday, one with only a jam, and an
// unnamed junction are not. Without the location-code list nothing is
// named; without the road operator's families its rows list nothing.
func TestExitsAreListedByTheirLastSeenDay(t *testing.T) {
	st, _ := private(t,
		`insert into public.tmc_locations (cid, tabcd, lcd, lcl_version, class, tcd, stcd, road_number, junction_no, name, geom) values `+
			strings.Join([]string{
				exitJunction("980001", "'1'", "Weil am Rhein", "7.60"), exitJunction("980002", "'2'", "Lörrach-Süd", "7.70"),
				exitJunction("980003", "'3'", "Rheinfelden", "7.80"), exitJunction("980004", "'4'", "Schwörstadt", "7.90"),
				exitJunction("980005", "'5'", "Bad Säckingen", "8.00"), exitJunction("980006", "'6'", "Murg", "8.10"),
				exitJunction("980007", "null", "", "8.20"),
			}, ", "),
		// today: a begun closure at 1, a site announced for later at 4, a jam at 6
		exitEvent("1 minute", "closure", "x1", "7.601", "false"),
		exitEvent("1 minute", "roadworks", "x4", "7.901", "true"),
		exitEvent("1 minute", "warning", "x6", "8.101", "false"),
		// yesterday's closing reading: roadworks at 2
		exitEvent("-1 minute", "roadworks", "x2", "7.701", "false"),
		// the day before yesterday's: roadworks at 5
		exitEvent("-1 day -1 minute", "roadworks", "x5", "8.001", "false"),
		`insert into public.parking_facilities (id, source_feed, external_id, kind, name, road, geom, attribution_id, first_seen_at, updated_at)
		 overriding system value values (980003, 'autobahn', 'p-980003', 'truck', 'Rastplatz Rheinfelden', 'A98',
		 st_setsrid(st_makepoint(7.801, 47.5), 4326), 'autobahn', now(), now())`)
	ctx := access.WithAudience(bounded(t), access.AudienceOwn)
	read := func(q catalogue.Query, families ...string) catalogue.Page {
		t.Helper()
		q.Kind = catalogue.Exits
		p, err := st.Catalogue(ctx, q, families, time.Now())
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
	p := read(catalogue.Query{Limit: 500}, "autobahn", "bast_lcl")
	if got, want := onA98(p), []string{"a98/exit-1-weil-am-rhein", "a98/exit-2-loerrach-sued", "a98/exit-3-rheinfelden"}; !slices.Equal(got, want) {
		t.Errorf("listed %v, want %v", got, want)
	}
	if !slices.Equal(p.Families, []string{"autobahn", "bast_lcl"}) || p.Total != len(p.Items) {
		t.Errorf("families %v total %d of %d", p.Families, p.Total, len(p.Items))
	}
	if p := read(catalogue.Query{Limit: 500}, "autobahn"); p.Total != 0 || len(p.Families) != 0 {
		t.Errorf("without the location-code list: %+v", p)
	}
	if got := onA98(read(catalogue.Query{Limit: 500}, "truckpark_static", "bast_lcl")); len(got) != 0 {
		t.Errorf("without the road operator's families: %v", got)
	}
	second := read(catalogue.Query{Limit: 1, Offset: 1}, "autobahn", "bast_lcl")
	if len(second.Items) != 1 || second.Items[0].Slug != p.Items[1].Slug || second.HasMore != (p.Total > 2) {
		t.Errorf("second page %+v", second)
	}
}
