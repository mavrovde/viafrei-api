//go:build integration

package store_test

import (
	"context"
	"fmt"
	"slices"
	"testing"
	"time"

	"github.com/mavrovde/viafrei-api/internal/adapters/store"
	"github.com/mavrovde/viafrei-api/internal/app/features"
	"github.com/mavrovde/viafrei-api/internal/domain/access"
	"github.com/mavrovde/viafrei-api/internal/domain/geo"
	"github.com/mavrovde/viafrei-api/internal/domain/parking"
	"github.com/mavrovde/viafrei-api/internal/domain/provenance"
	"github.com/mavrovde/viafrei-api/internal/runtime/wire"
	"github.com/mavrovde/viafrei-api/internal/testkit/pgtest"
	"github.com/mavrovde/viafrei-api/internal/testkit/req"
)

// The SID family of the occupancy reports, and the planted site: a site of
// the national lorry-parking table (parking_facilities) filed under the A96,
// whose newest report is the SID's and an older one an open family's.
const (
	sidFamily = "truckpark_sid_dyn"
	sidSite   = "p:970001"
	sidFree   = 9
	openFree  = 4
	// The percentages the SID's reports state, synthetic, in its steps of
	// 5: the planted site's, and that of the site whose report states no
	// count (as the SID sends every report). The old report states
	// none.
	sidPercent        = 75
	sidNoCountPercent = 85
	// The planted site's static capacity, stated by its own family's static
	// data (the national table), not by any report.
	sidSiteCapacity = 40
)

var sidAt = geo.Point{Lat: 49.0, Lon: 10.0}

// sidPurpose is the purpose note planted for the SID's register entry, its
// German row (synthetic here). sidPurposeOther is planted under en and
// differs on purpose: the purpose note is read from the German row for
// every language, so no answer states it.
const (
	sidPurpose      = "Die Daten dienen nur als Hilfsmittel (synthetischer Zweckhinweis)."
	sidPurposeOther = "A row of another language, which no answer states (synthetic)."
)

// sidPurposeRows plants the purpose note of the SID's register entry: two
// rows that differ.
const sidPurposeRows = `insert into public.source_register_notes (source_id, note_kind, lang, body)
	 select distinct c.register_id, 'purpose', l.lang, l.body
	   from public.contract_sources c, (values ('de', '` + sidPurpose + `'), ('en', '` + sidPurposeOther + `')) l(lang, body)
	  where c.source_ref = '` + sidFamily + `'
	 on conflict (source_id, note_kind, lang) do update set body = excluded.body`

// sidPurposeGone removes the German purpose row again: the register then
// states no purpose for the SID, whatever its row of another language says.
const sidPurposeGone = `delete from public.source_register_notes n using public.contract_sources c
	  where c.source_ref = '` + sidFamily + `' and n.source_id = c.register_id and n.note_kind = 'purpose' and n.lang = 'de'`

// sidPlanted is the private database with the site and its two reports,
// and the A96's location-code points the road read draws its corridor from.
func sidPlanted(t *testing.T) (st *store.Store, cp *pgtest.DB, open string) {
	t.Helper()
	st, cp = private(t,
		`insert into public.autobahn_roads (road) values ('A96') on conflict do nothing`,
		`insert into public.tmc_locations (cid, tabcd, lcd, lcl_version, class, tcd, stcd, road_number, junction_no, name, pos_off_lcd, geom) values
	 (58, 1, 960010, '22.0', 'P', 1, 3, 'A96', '10', 'Nord', 960011, vf_test.point(st_setsrid(st_makepoint(10.00, 49.0), 4326))),
	 (58, 1, 960011, '22.0', 'P', 1, 3, 'A96', '11', 'Süd', null, vf_test.point(st_setsrid(st_makepoint(10.01369, 49.0), 4326)))`,
		`insert into public.parking_facilities (id, source_feed, external_id, kind, name, road, geom, attribution_id, capacity_truck, first_seen_at, updated_at)
	 overriding system value
	 select 970001, p.source_feed, 'sid-970001', 'truck', 'Rastplatz SID', 'A96', st_setsrid(st_makepoint(10.0, 49.0), 4326), p.attribution_id, 40, now(), now()
	   from public.parking_facilities p where p.id = 2`,
		`select vf_test.ensure_day('public.parking_occupancy'::regclass, now()), vf_test.ensure_day('public.parking_occupancy_sid'::regclass, now())`,
		`insert into public.parking_occupancy (facility_id, source_feed, observed_at, spaces_free, spaces_total, status, raw)
	 select 970001, p.source_feed, now() - interval '30 minutes', 4, 40, 'spacesAvailable', '{}' from public.parking_facilities p where p.id = 2`,
		`insert into public.parking_occupancy_sid (facility_id, source_feed, observed_at, spaces_free, spaces_total, occupancy_pct, status, raw)
	 values (970001, '`+sidFamily+`', now() - interval '5 minutes', 9, 40, 75, 'spacesAvailable', '{}')`,
		sidPurposeRows)
	ownerOf(t, cp, `select source_feed from public.parking_facilities where id = 2`, &open)
	return st, cp, open
}

// The lorry parks sidPlantedMore plants beside sidPlanted's site, each a
// site of the national table filed under the A96:
//
//	p:970002  its only report is the SID's and states no free count
//	p:970003  no report at all
//	p:970004  its only report is the SID's, six hours old, 12 free
const (
	sidNoCount  = "p:970002"
	sidNoReport = "p:970003"
	sidOld      = "p:970004"
	sidOldFree  = 12
	sidOldAge   = 6 * time.Hour
)

// sidPlantedMore plants the three further lorry parks in sidPlanted's
// database.
func sidPlantedMore(t *testing.T, cp *pgtest.DB) {
	t.Helper()
	ownerExec(t, cp,
		`insert into public.parking_facilities (id, source_feed, external_id, kind, name, road, geom, attribution_id, first_seen_at, updated_at)
	 overriding system value
	 select v.id, p.source_feed, 'sid-' || v.id, 'truck', v.name, 'A96', st_setsrid(st_makepoint(v.lon, 49.0), 4326), p.attribution_id, now(), now()
	   from public.parking_facilities p,
	        (values (970002, 'Rastplatz ohne Zahl', 10.003), (970003, 'Rastplatz ohne Meldung', 10.006), (970004, 'Rastplatz alte Meldung', 10.009)) v(id, name, lon)
	  where p.id = 2`,
		`select vf_test.ensure_day('public.parking_occupancy_sid'::regclass, now() - interval '6 hours')`,
		`insert into public.parking_occupancy_sid (facility_id, source_feed, observed_at, spaces_free, spaces_total, occupancy_pct, status, raw) values
	 (970002, '`+sidFamily+`', now() - interval '2 minutes', null, 40, 85, 'spacesAvailable', '{}'),
	 (970004, '`+sidFamily+`', now() - interval '6 hours', 12, 40, null, 'spacesAvailable', '{}')`,
		`select control.family_holdings_refresh(null)`)
}

// credited are the families an answer credits.
func credited(fams []provenance.Family) []string {
	out := make([]string, len(fams))
	for i, f := range fams {
		out[i] = f.Source.Family
	}
	return out
}

// TestASIDReportOfANationalSiteIsTheSitesReport: the SID's reports name
// the national table's sites (the loader matches its master there), so a
// site of parking_facilities reads its SID report, the newest of its
// reports whatever their family, around a position and along its road;
// read without the SID's family, the site has its open report.
func TestASIDReportOfANationalSiteIsTheSitesReport(t *testing.T) {
	req.Covers(t, "FR-PARK-002", "SEC-030")
	st, _, open := sidPlanted(t)
	listed := families(t, st, "parking")
	if !slices.Contains(listed, sidFamily) || !slices.Contains(listed, open) {
		t.Fatalf("parking families %v lack %s or %s", listed, sidFamily, open)
	}
	withoutSID := slices.DeleteFunc(slices.Clone(listed), func(f string) bool { return f == sidFamily })
	now := time.Now()
	report := func(q parking.Query, occupancy []string) *parking.Occupancy {
		t.Helper()
		sites, _, _, err := st.ParkingNear(bounded(t), q, listed, occupancy, now)
		if err != nil {
			t.Fatal(err)
		}
		for _, s := range sites {
			if s.ID == sidSite {
				if s.Family != open {
					t.Errorf("the site's family %s, want %s", s.Family, open)
				}
				return s.Occupancy
			}
		}
		t.Fatalf("%+v: site %s not read", q, sidSite)
		return nil
	}
	for _, q := range []parking.Query{
		{At: sidAt, RadiusM: 50, Limit: 10},
		{Road: "A96", Limit: 50},
		{Road: "A96", Nearest: true, Limit: 50},
	} {
		if o := report(q, listed); o == nil || o.Family != sidFamily || o.Free == nil || *o.Free != sidFree {
			t.Errorf("%+v: the SID's report is not the site's: %+v", q, o)
		}
		if o := report(q, withoutSID); o == nil || o.Family != open || o.Free == nil || *o.Free != openFree {
			t.Errorf("%+v: without the SID's family: %+v", q, o)
		}
	}
}

// TestASIDReportIsWithheldUntilItsTermsAreAccepted is viafrei-web#54
// AC8 over the database: along the motorway, the national site whose
// newest report is the SID's is listed without it and marked, the SID's
// terms offered and the SID not credited; once the request accepts them,
// the site carries the SID's report, credited with its notes.
func TestASIDReportIsWithheldUntilItsTermsAreAccepted(t *testing.T) {
	req.Covers(t, "FR-PARK-002", "FR-PARK-003", "SEC-030")
	st, _, open := sidPlanted(t)
	fams := append(families(t, st, "parking"), features.CorridorFamily)
	k := access.Record{Audience: access.AudienceOwn, Plan: access.Plan{Name: "t", UseClass: "consumer", Tier: "standard", Sources: fams, Scopes: []access.Scope{"parking"}}}
	svc := features.New(features.Repositories{Register: st, Parking: st}, wire.FeatureSettings(readerConfig(t)), time.Now)
	q := parking.Query{Road: "A96", Nearest: true, Limit: 50}
	site := func(a features.Answer[parking.Site]) parking.Site {
		t.Helper()
		for _, s := range a.Items {
			if s.ID == sidSite {
				return s
			}
		}
		t.Fatalf("site %s not listed: %+v", sidSite, a.Items)
		return parking.Site{}
	}

	a, err := svc.Parking(bounded(t), k, q)
	if err != nil {
		t.Fatal(err)
	}
	if s := site(a); !s.TermsRequired || s.Occupancy != nil || s.Family != open {
		t.Errorf("before acceptance: %+v, occupancy %+v", s, s.Occupancy)
	}
	if !a.Partial || len(a.Terms) == 0 || slices.Contains(credited(a.Families), sidFamily) || !slices.Contains(a.Withheld, sidFamily) {
		t.Errorf("before acceptance: partial %v, terms %+v, credited %v, withheld %v", a.Partial, a.Terms, credited(a.Families), a.Withheld)
	}
	var gates []string
	for _, x := range a.Terms {
		gates = append(gates, x.Gate)
	}

	accepted := access.WithAccepted(context.Background(), gates)
	ctx, cancel := context.WithTimeout(accepted, 30*time.Second)
	defer cancel()
	a, err = svc.Parking(ctx, k, q)
	if err != nil {
		t.Fatal(err)
	}
	s := site(a)
	if s.TermsRequired || s.Occupancy == nil || s.Occupancy.Family != sidFamily || s.Occupancy.Free == nil || *s.Occupancy.Free != sidFree {
		t.Fatalf("after acceptance: %+v, occupancy %+v", s, s.Occupancy)
	}
	if a.Terms != nil || slices.Contains(a.Withheld, sidFamily) || !slices.Contains(credited(a.Families), sidFamily) {
		t.Errorf("after acceptance: terms %+v, withheld %v, credited %v", a.Terms, a.Withheld, credited(a.Families))
	}
	for _, f := range a.Families {
		if f.Source.Family == sidFamily && len(provenance.Notes([]provenance.Family{f}, provenance.Condition))+len(provenance.Notes([]provenance.Family{f}, provenance.Purpose)) == 0 {
			t.Errorf("the SID is credited without its terms' note: %+v", f)
		}
	}
}

// TestARoadOfTheSIDsSitesAloneIsAnsweredOnceAccepted is #562: a site only
// the SID's static offer carries has a position and no road. Along a road
// that has no other site it is listed with its report once the request
// accepts the terms; before, the answer names no site and offers the terms.
// Beside other sites it is added to them. A road that has none offers none.
func TestARoadOfTheSIDsSitesAloneIsAnsweredOnceAccepted(t *testing.T) {
	req.Covers(t, "FR-PARK-002", "FR-PARK-003", "SEC-030")
	st, cp, _ := sidPlanted(t)
	road := func(ref string, lcd int, lat float64) []string {
		return []string{
			`insert into public.autobahn_roads (road) values ('` + ref + `') on conflict do nothing`,
			fmt.Sprintf(`insert into public.tmc_locations (cid, tabcd, lcd, lcl_version, class, tcd, stcd, road_number, junction_no, name, pos_off_lcd, geom) values
	 (58, 1, %[1]d, '22.0', 'P', 1, 3, '%[3]s', '10', 'Nord', %[2]d, vf_test.point(st_setsrid(st_makepoint(10.00, %[4]g), 4326))),
	 (58, 1, %[2]d, '22.0', 'P', 1, 3, '%[3]s', '11', 'Süd', null, vf_test.point(st_setsrid(st_makepoint(10.01369, %[4]g), 4326)))`, lcd, lcd+1, ref, lat),
		}
	}
	site := func(id int, lat float64) string {
		return fmt.Sprintf(`insert into public.parking_facilities_sid (id, source_feed, external_id, kind, name, geom, attribution_id, capacity_truck, first_seen_at, updated_at)
	 overriding system value
	 select %[1]d, 'truckpark_sid_static', 'only-%[1]d', 'truck', 'Nur SID %[1]d', st_setsrid(st_makepoint(10.0, %[2]g), 4326), 'toll_collect_sid', 50, now(), now()`, id, lat)
	}
	ownerExec(t, cp, append(append(road("A97", 970100, 49.5), road("A95", 950100, 49.8)...),
		site(970010, 49.5), site(970011, 49.0), site(970012, 49.0), site(970013, 49.0), site(970014, 49.5),
		`insert into public.parking_occupancy_sid (facility_id, source_feed, observed_at, spaces_free, spaces_total, occupancy_pct, status, raw) values
	 (970010, '`+sidFamily+`', now() - interval '5 minutes', null, 50, 75, 'spacesAvailable', '{}'),
	 (970011, '`+sidFamily+`', now() - interval '5 minutes', null, 50, 85, 'spacesAvailable', '{}')`,
		`select control.family_holdings_refresh(null)`)...)
	fams := append(families(t, st, "parking"), features.CorridorFamily)
	k := access.Record{Audience: access.AudienceOwn, Plan: access.Plan{Name: "t", UseClass: "consumer", Tier: "standard", Sources: fams, Scopes: []access.Scope{"parking"}}}
	svc := features.New(features.Repositories{Register: st, Parking: st}, wire.FeatureSettings(readerConfig(t)), time.Now)
	askOf := func(t *testing.T, q parking.Query, gates ...string) features.Answer[parking.Site] {
		t.Helper()
		a, err := svc.Parking(access.WithAccepted(bounded(t), gates), k, q)
		if err != nil {
			t.Fatal(err)
		}
		return a
	}
	at := func(a features.Answer[parking.Site], id string) *parking.Site {
		for i := range a.Items {
			if a.Items[i].ID == id {
				return &a.Items[i]
			}
		}
		return nil
	}
	for _, nearest := range []bool{false, true} {
		t.Run(fmt.Sprintf("nearest %v", nearest), func(t *testing.T) {
			ask := func(q parking.Query, gates ...string) features.Answer[parking.Site] {
				t.Helper()
				return askOf(t, q, gates...)
			}
			alone, both, none := parking.Query{Road: "A97", Nearest: nearest, Limit: 50}, parking.Query{Road: "A96", Nearest: nearest, Limit: 50}, parking.Query{Road: "A95", Nearest: nearest, Limit: 50}
			a := ask(alone)
			if len(a.Items) != 0 || *a.Scope != (parking.Scope{}) || len(a.Terms) == 0 || slices.Contains(credited(a.Families), sidFamily) {
				t.Fatalf("before the acceptance, nearest %v: %+v, scope %+v, terms %+v, credited %v", nearest, a.Items, a.Scope, a.Terms, credited(a.Families))
			}
			var gates []string
			for _, x := range a.Terms {
				gates = append(gates, x.Gate)
			}
			free := alone
			free.FreeMin = 1
			if a = ask(free); len(a.Items) != 0 || len(a.Terms) != len(gates) {
				t.Errorf("free spaces asked before the acceptance: %+v, terms %+v", a.Items, a.Terms)
			}
			a = ask(alone, gates...)
			if s := at(a, "sid:970010"); len(a.Items) != 2 || s == nil || s.Occupancy == nil || s.Occupancy.Percent == nil || *s.Occupancy.Percent != 75 || *a.Scope != (parking.Scope{Sites: 2, WithoutOccupancy: 2}) {
				t.Fatalf("after the acceptance, nearest %v: %+v, scope %+v", nearest, a.Items, a.Scope)
			}
			for _, f := range a.Families {
				if f.Source.Family == sidFamily && len(provenance.Notes([]provenance.Family{f}, provenance.Condition)) == 0 {
					t.Errorf("the figure has no condition note: %+v", f)
				}
			}
			if !slices.Contains(credited(a.Families), sidFamily) || a.Terms != nil {
				t.Errorf("after the acceptance: credited %v, terms %+v", credited(a.Families), a.Terms)
			}
			if a = ask(both); at(a, sidSite) == nil || at(a, "sid:970011") != nil {
				t.Errorf("a road of both kinds before the acceptance: %+v", a.Items)
			}
			if a = ask(both, gates...); at(a, sidSite) == nil || at(a, "sid:970011") == nil {
				t.Errorf("a road of both kinds after the acceptance: %+v", a.Items)
			}
			if a = ask(none); len(a.Items) != 0 || a.Terms != nil {
				t.Errorf("a road without a site offers terms: %+v %+v", a.Items, a.Terms)
			}
			// The sites behind the terms take no place of the page: with a
			// limit of 1 the open one, though it comes last, and no word of
			// more; none and no more where there is no open one.
			for _, x := range []struct {
				q    parking.Query
				open bool
			}{{both, true}, {alone, false}, {parking.Query{At: sidAt, RadiusM: 2000, Kind: "truck"}, true}, {parking.Query{At: geo.Point{Lat: 49.5, Lon: 10}, RadiusM: 2000, Kind: "truck"}, false}} {
				x.q.Limit = 1
				if a = ask(x.q); a.HasMore || (at(a, sidSite) != nil) != x.open || len(a.Terms) != len(gates) {
					t.Errorf("a page of one, %+v: %+v, more %v, terms %+v", x.q, a.Items, a.HasMore, a.Terms)
				}
			}
		})
	}
}

// TestAWithheldSIDReportTellsNothing: read with the SID's family withheld
// (its terms not accepted), a free-space filter keeps no site whose newest
// report is the SID's, whatever its count, so the page (its sites, whether
// there are more, the next report) is the same when only that count
// changes, above or below the filter; and the next report reads none of the
// SID's reports, so their schedule is not told either. Accepted, both are
// the SID's.
func TestAWithheldSIDReportTellsNothing(t *testing.T) {
	req.Covers(t, "FR-PARK-002", "SEC-030")
	st, cp, _ := sidPlanted(t)
	listed := families(t, st, "parking")
	type page struct {
		ids  []string
		more bool
		next *time.Time
	}
	now := time.Now()
	read := func(q parking.Query) page {
		t.Helper()
		sites, more, next, err := st.ParkingNear(bounded(t), q, listed, listed, now)
		if err != nil {
			t.Fatal(err)
		}
		p := page{more: more, next: next}
		for _, s := range sites {
			p.ids = append(p.ids, s.ID)
		}
		return p
	}
	has := func(p page) bool { return slices.Contains(p.ids, sidSite) }
	withheld := []string{sidFamily}
	queries := []parking.Query{
		{At: sidAt, RadiusM: 2000, Limit: 1, FreeMin: 5, Withheld: withheld},
		{Road: "A96", Limit: 1, FreeMin: 5, Withheld: withheld},
		{Road: "A96", Nearest: true, Limit: 1, FreeMin: 5, Withheld: withheld},
	}
	before := make([]page, len(queries))
	for i, q := range queries {
		before[i] = read(q)
		accepted := q
		accepted.Withheld = nil
		if has(before[i]) || !has(read(accepted)) {
			t.Errorf("%+v: the SID's count %d above the filter: withheld %+v, accepted %+v", q, sidFree, before[i], read(accepted))
		}
	}
	// A newer SID report, below the filter, and one dated after now.
	ownerExec(t, cp,
		`insert into public.parking_occupancy_sid (facility_id, source_feed, observed_at, spaces_free, spaces_total, status, raw)
		 values (970001, '`+sidFamily+`', now() - interval '1 minute', 1, 40, 'spacesAvailable', '{}')`,
		`select vf_test.ensure_day('public.parking_occupancy_sid'::regclass, now() + interval '20 minutes')`,
		`insert into public.parking_occupancy_sid (facility_id, source_feed, observed_at, spaces_free, spaces_total, status, raw)
		 values (970001, '`+sidFamily+`', now() + interval '20 minutes', 30, 40, 'spacesAvailable', '{}')`)
	for i, q := range queries {
		if got := read(q); !slices.Equal(got.ids, before[i].ids) || got.more != before[i].more || !equalInstants(got.next, before[i].next) {
			t.Errorf("%+v: the withheld count changed the page: %+v, before %+v", q, got, before[i])
		}
		accepted := q
		accepted.Withheld = nil
		a := read(accepted)
		if has(a) || a.next == nil || before[i].next != nil && !a.next.Before(*before[i].next) {
			t.Errorf("%+v: accepted, the SID's newer count and next report are not read: %+v", q, a)
		}
	}
}

// equalInstants are both none or the same instant.
func equalInstants(a, b *time.Time) bool {
	return a == nil && b == nil || a != nil && b != nil && a.Equal(*b)
}
