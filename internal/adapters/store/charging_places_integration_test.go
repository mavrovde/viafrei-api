//go:build integration

package store_test

import (
	"context"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/mavrovde/viafrei-api/internal/adapters/store"
	"github.com/mavrovde/viafrei-api/internal/app/features"
	"github.com/mavrovde/viafrei-api/internal/domain/access"
	"github.com/mavrovde/viafrei-api/internal/domain/energy"
	"github.com/mavrovde/viafrei-api/internal/domain/geo"
	"github.com/mavrovde/viafrei-api/internal/testkit/req"
)

// placesAt is a point far from every fixture site; the plants lie north of
// it, at the metres their names say.
var placesAt = geo.Point{Lat: 70, Lon: -30}

func placeSite(feed, id, name, operator, street, house, postcode, city, version string, lat string) string {
	q := func(s string) string {
		if s == "" {
			return "null"
		}
		return "'" + s + "'"
	}
	return `insert into public.charging_sites (source_feed, site_id, name, operator, street, house_number, postcode, city, source_version, geom)
values ('` + feed + `', '` + id + `', ` + q(name) + `, ` + q(operator) + `, ` + q(street) + `, ` + q(house) + `, ` + q(postcode) + `, ` + q(city) + `, ` +
		q(version) + `, st_setsrid(st_makepoint(-30, ` + lat + `), 4326)::geography)`
}

func placePoint(feed, site, key, evse, connector, kw, price, taxIncluded, rate string) string {
	q := func(s string) string {
		if s == "" {
			return "null"
		}
		return "'" + s + "'"
	}
	return `insert into public.charging_points (source_feed, site_id, point_key, evse_id, connector_types, max_power_kw, price_per_kwh,
  price_tax_included, price_tax_rate, price_currency, geom)
select '` + feed + `', '` + site + `', '` + key + `', ` + q(evse) + `, array['` + connector + `'], ` + kw + `, ` + q(price) + `::numeric, ` +
		q(taxIncluded) + `::boolean, ` + q(rate) + `::numeric, case when ` + q(price) + ` is null then null else 'EUR' end, s.geom
  from public.charging_sites s where s.source_feed = '` + feed + `' and s.site_id = '` + site + `'`
}

func placeStatus(evse, status, age string) string {
	return `insert into public.charging_point_status (observed_at, evse_id, source_feed, raw, status)
values (now() - interval '` + age + `', '` + evse + `', 'charge_zeta', '{}', '` + status + `')`
}

// placesSeed: an operator's site with a free and an occupied point and a
// net price (100 m); three register rows of one operator's place (1000 to
// 1040 m) at the town's point; a site of a stale status and a gross price
// (2000 m); one wholly out of order (3000 m); one priced net, its rate a fraction
// (4000 m); a register row filed under a town 30 km off (5000 m); and a
// register row at the town's point whose address lies at 7000 m.
var placesSeed = []string{
	`select vf_test.ensure_day('public.charging_point_status', now()), vf_test.ensure_day('public.charging_point_status', now() - interval '2 hours')`,
	`insert into public.charging_feed_register (feed_key, source_id, role, site_rank, twin_radius_m, stale_after_s, statement_max_age_s) values
	   ('charge_alpha', 'a', 'site', 1, null, null, null), ('charge_beta', 'b', 'site', 90, 50, null, null),
	   ('charge_zeta', 'z', 'status', null, null, 900, 3600), ('charge_alpha_stale', 's', 'status', null, null, 900, 3600)`,
	`update public.charging_feed_register set frozen_after_s = 7200, points_from = 'charge_alpha' where feed_key = 'charge_alpha_stale'`,
	`insert into public.gazetteer_places (kind, name, name_norm, source_id, external_id, geom) values
	   ('city', 'Nordhafen', 'nordhafen', 'bkg_gvisys', 'g1', st_setsrid(st_makepoint(-30, 70.008993), 4326)::geography),
	   ('city', 'Fernstadt', 'fernstadt', 'bkg_gvisys', 'g2', st_setsrid(st_makepoint(-30, 70.269796), 4326)::geography)`,
	`insert into public.osm_addresses (osm_type, osm_id, street, house_number, street_norm, house_number_norm, postcode, place, place_norm, geom, extract_date)
	   values ('node', 7001, 'Kaiweg', '7', 'kaiweg', '7', '99999', 'Nordhafen', 'nordhafen', st_setsrid(st_makepoint(-30, 70.062952), 4326)::geography, '2026-11-01')`,
	placeSite("charge_alpha", "a1", "Q-Park Nord", "Q-Park", "Hafenstraße", "1", "99999", "Nordhafen", "", "70.000899"),
	placePoint("charge_alpha", "a1", "a1k1", "XX*QPK*E1", "iec62196T2COMBO", "150", "0.57", "false", ""),
	placePoint("charge_alpha", "a1", "a1k2", "XX*QPK*E2", "iec62196T2", "22", "", "", ""),
	placeStatus("XX*QPK*E1", "AVAILABLE", "1 minute"),
	placeStatus("XX*QPK*E2", "CHARGING", "1 minute"),
	placeSite("charge_beta", "r1", "bnetza_lsr_70.00899_-30", "Ladewerk GmbH", "Bergweg", "5", "99999", "Nordhafen", "2026-09-01", "70.008993"),
	placeSite("charge_beta", "r2", "bnetza_lsr_70.00917_-30", "Ladewerk GmbH", "Bergweg", "5", "99999", "Nordhafen", "2026-09-01", "70.009173"),
	placeSite("charge_beta", "r3", "bnetza_lsr_70.00935_-30", "Ladewerk GmbH", "Bergweg", "5", "99999", "Nordhafen", "2026-09-01", "70.009353"),
	placePoint("charge_beta", "r1", "r1k1", "", "iec62196T2COMBO", "50", "", "", ""),
	placePoint("charge_beta", "r2", "r2k1", "", "iec62196T2COMBO", "50", "", "", ""),
	placePoint("charge_beta", "r3", "r3k1", "", "iec62196T2COMBO", "50", "", "", ""),
	placeSite("charge_alpha", "a5", "Altmarkt", "", "", "", "", "", "", "70.017986"),
	placePoint("charge_alpha", "a5", "a5k1", "XX*ALT*E1", "iec62196T2", "11", "0.49", "true", ""),
	placeStatus("XX*ALT*E1", "AVAILABLE", "2 hours"),
	placeSite("charge_alpha", "a6", "Nullplatz", "", "", "", "", "", "", "70.026979"),
	placePoint("charge_alpha", "a6", "a6k1", "XX*NUL*E1", "iec62196T2", "11", "", "", ""),
	placeStatus("XX*NUL*E1", "FAULTED", "1 minute"),
	placeSite("charge_alpha", "a7", "Südkai", "", "", "", "", "", "", "70.035973"),
	placePoint("charge_alpha", "a7", "a7k1", "", "iec62196T2", "11", "0.40", "false", "0.19"),
	placeSite("charge_beta", "r9", "bnetza_lsr_70.04497_-30", "", "Ringstraße", "2", "11111", "Fernstadt", "2026-10-01", "70.044966"),
	placePoint("charge_beta", "r9", "r9k1", "", "iec62196T2", "22", "", "", ""),
	placeSite("charge_beta", "r10", "bnetza_lsr_70.00989_-30", "", "Kaiweg", "7", "99999", "Nordhafen", "2026-09-01", "70.009892"),
	placePoint("charge_beta", "r10", "r10k1", "", "iec62196T2", "22", "", "", ""),
	// Rows the platform's live charging views drop, so a read that loses
	// their filters lists them and the places and the parity replay turn
	// red: a site whose name marks it private (600 m), a deleted site
	// (700 m) and a deleted point on the operator's site.
	placeSite("charge_alpha", "x1", "Privatparkplatz Hafen", "", "", "", "", "", "", "70.005396"),
	placePoint("charge_alpha", "x1", "x1k1", "", "iec62196T2", "11", "", "", ""),
	placeSite("charge_alpha", "x2", "Abgerissen", "", "", "", "", "", "", "70.006295"),
	placePoint("charge_alpha", "x2", "x2k1", "", "iec62196T2", "11", "", "", ""),
	`update public.charging_sites set deleted_at = now() - interval '1 day' where site_id = 'x2'`,
	placePoint("charge_alpha", "a1", "a1k9", "XX*QPK*E9", "iec62196T2", "300", "", "", ""),
	`update public.charging_points set deleted_at = now() - interval '1 day' where point_key = 'a1k9'`,
}

func placesService(st *store.Store) *features.Service {
	return features.New(features.Repositories{Register: st, Charging: st, ChargingPlaces: st}, features.Settings{Language: "de"}, time.Now)
}

var placesKey = access.Record{Plan: access.Plan{Name: "t", UseClass: "commercial", Tier: "standard", Sources: []string{"charge_alpha", "charge_beta", "charge_zeta"}}}

func TestChargingPlacesOnTheStore(t *testing.T) {
	req.Covers(t, "FR-ENERGY-001", "FR-ENERGY-004")
	st, _ := private(t, placesSeed...)
	// Each read has a bound of its own, as a request has: the six reads
	// under one 2 s bound took 0.81 to 1.07 s on an idle machine (on main
	// and on this branch alike), and the last ran out of it in a loaded
	// parity shard.
	a, err := placesService(st).ChargingPlaces(bounded(t), placesKey, features.PlaceQuery{At: placesAt, RadiusM: 10000, Limit: 10})
	if err != nil {
		t.Fatal(err)
	}
	var lines []string
	for _, p := range a.Items {
		var ids []string
		for _, m := range p.Members {
			ids = append(ids, m.Record.SiteID)
		}
		lines = append(lines, strings.Join(ids, "+")+" "+p.Label)
	}
	want := []string{
		"a1 Q-Park Nord, Hafenstraße 1, 99999 Nordhafen",
		"r1+r2+r3 Bergweg 5, 99999 Nordhafen",
		"a5 Altmarkt",
		"a7 Südkai",
		"r9 Standort bei Nordhafen (im Register mit der Adresse 11111 Fernstadt gemeldet, die nicht am Standort liegt — vermutlich die Anschrift des Betreibers)",
		"r10 Kaiweg 7, 99999 Nordhafen",
		"a6 Nullplatz",
	}
	if !slices.Equal(lines, want) {
		t.Fatalf("places:\n%s", strings.Join(lines, "\n"))
	}
	byID := map[string]energy.Place{}
	for _, p := range a.Items {
		byID[p.Members[0].Record.SiteID] = p
	}
	// The operator's site: one free, one occupied, its net price.
	q := byID["a1"].Members[0]
	if tl := energy.TallyOf(q.States); tl.Available != 1 || tl.Occupied != 1 || q.StatusAsOf == nil || *q.Price != (energy.Price{Eur: 0.57, Basis: energy.PriceNet}) {
		t.Errorf("a1: %+v %v %+v", tl, q.StatusAsOf, q.Price)
	}
	// Three register rows of one place: one line, no status, no price, the
	// register's release.
	for _, m := range byID["r1"].Members {
		if m.Price != nil || slices.ContainsFunc(m.States, func(v energy.Verdict) bool { return v != energy.VerdictUnknown }) {
			t.Errorf("a register row with a status or a price: %+v", m)
		}
	}
	if r := energy.RegisterReleaseOf([]energy.PlaceRecord{byID["r1"].Members[0].Record}, a.Register); r == nil || *r != "2026-09-01" {
		t.Errorf("r1's release %v", r)
	}
	if a.RegisterReleasedOn == nil || *a.RegisterReleasedOn != "2026-10-01" {
		t.Errorf("the answer's release %v", a.RegisterReleasedOn)
	}
	// Stale: the last state kept, as of its pull.
	if s := byID["a5"].Members[0]; s.States[0] != energy.VerdictStale || s.StaleStates.Available != 1 || s.StaleAsOf == nil || s.Price.Basis != energy.PriceGross {
		t.Errorf("a5: %+v", s)
	}
	// Wholly out of order: last; zero free and zero occupied, a status.
	if s := byID["a6"].Members[0]; energy.TallyOf(s.States) != (energy.Tally{OutOfOrder: 1, Total: 1}) || s.StatusAsOf == nil {
		t.Errorf("a6: %+v", s)
	}
	if p := byID["a7"].Members[0].Price; p == nil || p.Eur < 0.4759 || p.Eur > 0.4761 || p.Basis != energy.PriceGross {
		t.Errorf("a7's gross price %+v", p)
	}
	// Filed under a town 30 km off; placed at its address.
	if e := byID["r9"].Elsewhere; e == nil || e.LocatedNear == nil || *e.LocatedNear != "Nordhafen" {
		t.Errorf("r9 elsewhere %+v", e)
	}
	if r := byID["r10"].Members[0].Record; r.Reported == nil || r.DistanceM < 6999 || r.DistanceM > 7001 {
		t.Errorf("r10 not placed at its address: %+v", r)
	}

	// Three of the first five places publish a price.
	five, err := placesService(st).ChargingPlaces(bounded(t), placesKey, features.PlaceQuery{At: placesAt, RadiusM: 10000, Limit: 5})
	if err != nil || len(five.Items) != 5 || !five.HasMore {
		t.Fatalf("five: %d %v", len(five.Items), err)
	}
	priced := 0
	for _, p := range five.Items {
		if slices.ContainsFunc(p.Members, func(j energy.Judged) bool { return j.Price != nil }) {
			priced++
		}
	}
	if priced != 3 {
		t.Errorf("priced %d of 5", priced)
	}

	// Only available: the free site alone; the rest counted.
	free, err := placesService(st).ChargingPlaces(bounded(t), placesKey, features.PlaceQuery{At: placesAt, RadiusM: 10000, Limit: 5, OnlyAvailable: true})
	if err != nil || len(free.Items) != 1 || free.Items[0].Members[0].Record.SiteID != "a1" || *free.Dropped != (energy.Dropped{NotFree: 1, Stale: 1, NoStatus: 6}) {
		t.Errorf("only available: %+v %+v %v", free.Items, free.Dropped, err)
	}
	// A plug and a power: CCS from 100 kW.
	fast, err := placesService(st).ChargingPlaces(bounded(t), placesKey, features.PlaceQuery{At: placesAt, RadiusM: 10000, Limit: 5, MinKw: 100, Connector: "ccs2"})
	if err != nil || len(fast.Items) != 1 || fast.Items[0].Members[0].Record.SiteID != "a1" || len(fast.Items[0].Members[0].Record.Points) != 1 {
		t.Errorf("ccs from 100 kW: %+v %v", fast.Items, err)
	}

	// The site id is the key a charger watch takes back: the site by id.
	site, err := placesService(st).ChargingSite(bounded(t), placesKey, "charge_alpha:"+byID["a1"].Members[0].Record.SiteID, time.Hour)
	if err != nil || len(site.Items) != 1 || site.Items[0].ID != "charge_alpha:a1" {
		t.Errorf("the site by its id: %+v %v", site.Items, err)
	}

	// So is the record each point names: the one it is read under alone, which
	// of a place of several records is not always the first's.
	for _, p := range a.Items {
		for _, m := range p.Members {
			for _, pt := range m.Record.Points {
				if pt.SiteID == nil {
					t.Fatalf("a point of %s names no record", m.Record.SiteID)
				}
				site, err := placesService(st).ChargingSite(bounded(t), placesKey, m.Record.Source+":"+*pt.SiteID, time.Hour)
				if err != nil || len(site.Items) != 1 || len(site.Items[0].Points) == 0 {
					t.Errorf("the record %s of the point %s: %+v, %v", *pt.SiteID, pt.PointKey, site.Items, err)
				}
			}
		}
	}

	// No site within the radius: none, and the circle's count, 0.
	none, err := placesService(st).ChargingPlaces(bounded(t), placesKey, features.PlaceQuery{At: geo.Point{Lat: 60, Lon: -40}, RadiusM: 1000, Limit: 5})
	if err != nil || len(none.Items) != 0 || none.InRadius == nil || *none.InRadius != 0 {
		t.Errorf("none: %+v %v", none, err)
	}
}

// An operator, a highest power and the terms of use are asked of the points
// before they are folded: the place two sources hold is one place under each,
// with the points that meet it alone.
func TestAPlaceIsOneUnderEveryCondition(t *testing.T) {
	req.Covers(t, "FR-ENERGY-001")
	store.UnknownToThePlatform(t)
	st, _ := private(t, append(slices.Clone(placesSeed),
		// the register's row of the operator's site, 5 m away under the same name
		placeSite("charge_beta", "r0", "bnetza_lsr_70.00094_-30", "Q-Park GmbH", "Hafenstraße", "1", "99999", "Nordhafen", "2026-09-01", "70.000944"),
		placePoint("charge_beta", "r0", "r0k1", "", "iec62196T2COMBO", "150", "", "", ""),
		// and its row of a point the operator lists under the same EVSE id, far
		// from any site of the operator's name
		placeSite("charge_beta", "r8", "bnetza_lsr_70.01830_-30", "", "", "", "", "", "2026-09-01", "70.018800"),
		placePoint("charge_beta", "r8", "r8k1", "XX*ALT*E1", "iec62196T2", "11", "", "", ""),
		// the register alone says how one pays
		`update public.charging_points set extras = coalesce(extras, '{}'::jsonb) || '{"device": {"payment": "Kreditkarte"}}'::jsonb where point_key in ('r0k1', 'r1k1', 'r8k1')`,
		`update public.charging_points set extras = coalesce(extras, '{}'::jsonb) || '{"device": {"openingHours": "247"}}'::jsonb where point_key = 'a1k2'`,
		// an operator's two sites, one with a price, that the register calls free
		placeSite("charge_alpha", "a11", "Gratis Ost", "Freistrom", "Ostweg", "1", "99999", "Nordhafen", "", "70.050000"),
		placePoint("charge_alpha", "a11", "a11k1", "", "iec62196T2", "7", "0.45", "true", ""),
		placeSite("charge_beta", "r11", "bnetza_lsr_70.05004_-30", "Freistrom GmbH", "Ostweg", "1", "99999", "Nordhafen", "2026-09-01", "70.050040"),
		placePoint("charge_beta", "r11", "r11k1", "", "iec62196T2", "7", "", "", ""),
		placeSite("charge_alpha", "a12", "Gratis West", "Freistrom", "Westweg", "1", "99999", "Nordhafen", "", "70.055000"),
		placePoint("charge_alpha", "a12", "a12k1", "XX*FRE*E2", "iec62196T2", "7", "", "", ""),
		placeSite("charge_beta", "r12", "bnetza_lsr_70.05504_-30", "Freistrom GmbH", "Westweg", "1", "99999", "Nordhafen", "2026-09-01", "70.055040"),
		placePoint("charge_beta", "r12", "r12k1", "", "iec62196T2", "7", "", "", ""),
		// the same of one point under its EVSE id alone
		placeSite("charge_alpha", "a13", "Gratis Nord", "", "", "", "", "", "", "70.060000"),
		placePoint("charge_alpha", "a13", "a13k1", "XX*FRE*E3", "iec62196T2", "7", "0.45", "true", ""),
		placeSite("charge_beta", "r13", "bnetza_lsr_70.06100_-30", "", "", "", "", "", "2026-09-01", "70.061000"),
		placePoint("charge_beta", "r13", "r13k1", "XX*FRE*E3", "iec62196T2", "7", "", "", ""),
		`update public.charging_points set extras = '{"device": {"payment": "Kostenlos"}}'::jsonb where point_key in ('r11k1', 'r12k1', 'r13k1')`)...)
	ask := func(q features.PlaceQuery) []string {
		t.Helper()
		q.At, q.RadiusM, q.Limit = placesAt, 10000, 20
		a, err := placesService(st).ChargingPlaces(bounded(t), placesKey, q)
		if err != nil {
			t.Fatal(err)
		}
		out := []string{}
		for _, p := range a.Items {
			var points []string
			for _, m := range p.Members {
				for _, pt := range m.Record.Points {
					points = append(points, pt.PointKey)
				}
			}
			slices.Sort(points)
			out = append(out, p.Members[0].Record.SiteID+":"+strings.Join(append(points, p.Members[0].Record.TermsBy...), ","))
		}
		return out
	}
	key, _ := energy.OperatorKey("Ladewerk")
	park, _ := energy.OperatorKey("Q-Park")
	for name, c := range map[string]struct {
		q    features.PlaceQuery
		want []string
	}{
		"operator of two sources":  {features.PlaceQuery{OperatorKey: park}, []string{"a1:a1k1,a1k2"}},
		"operator of the register": {features.PlaceQuery{OperatorKey: key}, []string{"r1:r1k1,r2k1,r3k1"}},
		"no such operator":         {features.PlaceQuery{OperatorKey: "nobody"}, []string{}},
		"operator and power":       {features.PlaceQuery{OperatorKey: park, MaxKw: 22}, []string{"a1:a1k2"}},
		"operator and terms":       {features.PlaceQuery{OperatorKey: park, Terms: []string{"open247"}}, []string{"a1:a1k2"}},
		"terms nobody states":      {features.PlaceQuery{OperatorKey: park, Terms: []string{"free"}}, []string{}},
		"free but for a price":     {features.PlaceQuery{Terms: []string{"free"}}, []string{"a12:a12k1,charge_beta"}},
		"terms of the twin":        {features.PlaceQuery{OperatorKey: park, Terms: []string{"card"}}, []string{"a1:a1k1,a1k2,charge_beta"}},
		"terms in two records":     {features.PlaceQuery{OperatorKey: park, Terms: []string{"card", "open247"}}, []string{}},
		"terms of every source":    {features.PlaceQuery{Terms: []string{"card"}}, []string{"a1:a1k1,a1k2,charge_beta", "r1:r1k1", "a5:a5k1,charge_beta"}},
	} {
		if got := ask(c.q); !slices.Equal(got, c.want) {
			t.Errorf("%s: %v, want %v", name, got, c.want)
		}
	}
	for _, p := range ask(features.PlaceQuery{MaxKw: 11}) {
		if strings.Contains(p, "k1,") || strings.HasPrefix(p, "r") {
			t.Errorf("up to 11 kW: %s", p)
		}
	}
}

func TestChargingPlacesRegisterAndEmptyMasters(t *testing.T) {
	req.Covers(t, "FR-ENERGY-001")
	st, _ := private(t, placesSeed...)
	ctx := bounded(t)
	reg, err := st.ChargingRegister(ctx, []string{"charge_alpha_stale"})
	if err != nil || len(reg.Status) != 1 || reg.Status[0].FrozenAfter == nil || *reg.Status[0].FrozenAfter != 2*time.Hour ||
		reg.Status[0].PointsFrom == nil || *reg.Status[0].PointsFrom != "charge_alpha" {
		t.Fatalf("a frozen-after feed: %+v %v", reg, err)
	}
	// No site feed: no master, an empty array, not a null one; no record.
	recs, err := st.ChargingPlaceRecords(ctx, energy.PlaceRead{At: placesAt, RadiusM: 10000, Scan: 5}, reg, time.Now())
	if err != nil || len(recs) != 0 {
		t.Errorf("no masters: %+v %v", recs, err)
	}
}

func TestChargingPlacesReadsFailEach(t *testing.T) {
	req.Covers(t, "FR-ENERGY-001")
	_, pdb := private(t, placesSeed...)
	fst, f := faultyOn(t, pdb.ReaderURL)
	now := time.Now()
	reg := energy.SourceRegister{Sites: []energy.SiteSource{{Key: "charge_beta", Rank: 90}}, Status: []energy.StatusSource{{Key: "charge_zeta", StaleAfter: time.Hour}}}
	ten := 10
	reg.Sites[0].TwinRadiusM = &ten
	rec := energy.PlaceRecord{Source: "charge_beta", SiteID: "r10", Street: ptr("Kaiweg"), HouseNumber: ptr("7"), City: ptr("Nordhafen"), Postcode: ptr("99999")}
	failEach(t, fst, f, "ChargingRegister", func(ctx context.Context, s *store.Store) error {
		_, err := s.ChargingRegister(ctx, []string{"charge_beta"})
		return err
	})
	failEach(t, fst, f, "ChargingPlaceRecords", func(ctx context.Context, s *store.Store) error {
		_, err := s.ChargingPlaceRecords(ctx, energy.PlaceRead{At: placesAt, RadiusM: 10000, Scan: 5}, reg, now)
		return err
	})
	failEach(t, fst, f, "ChargingLiveness", func(ctx context.Context, s *store.Store) error {
		_, err := s.ChargingLiveness(ctx, reg, now)
		return err
	})
	failEach(t, fst, f, "ChargingAtTownPoint", func(ctx context.Context, s *store.Store) error {
		_, err := s.ChargingAtTownPoint(ctx, []energy.PlaceRecord{rec})
		return err
	})
	failEach(t, fst, f, "ChargingAddresses", func(ctx context.Context, s *store.Store) error {
		_, err := s.ChargingAddresses(ctx, []energy.PlaceRecord{rec})
		return err
	})
	failEach(t, fst, f, "ChargingRegisterElsewhere", func(ctx context.Context, s *store.Store) error {
		_, err := s.ChargingRegisterElsewhere(ctx, []energy.PlaceRecord{rec}, reg, now)
		return err
	})
}

func ptr(s string) *string { return &s }

// #402: several records' addresses come in one read, each record's hits at
// its own index, as the platform reads each record's: by postcode, by town
// alone (no postcode), and none for an address the extract does not hold.
func TestChargingAddressesOfSeveralRecordsInOneRead(t *testing.T) {
	req.Covers(t, "FR-ENERGY-001")
	st, _ := private(t, placesSeed...)
	recs := []energy.PlaceRecord{
		{Source: "charge_beta", SiteID: "n1", Street: ptr("Nirgendweg"), HouseNumber: ptr("1"), City: ptr("Nordhafen"), Postcode: ptr("99999")},
		{Source: "charge_beta", SiteID: "r10", Street: ptr("Kaiweg"), HouseNumber: ptr("7"), City: ptr("Nordhafen"), Postcode: ptr("99999")},
		{Source: "charge_beta", SiteID: "r11", Street: ptr("Kaiweg"), HouseNumber: ptr("7"), City: ptr("Nordhafen"), Postcode: ptr("")},
	}
	hits, err := st.ChargingAddresses(bounded(t), recs)
	if err != nil || len(hits) != 3 {
		t.Fatalf("%d answers: %v", len(hits), err)
	}
	if len(hits[0]) != 0 {
		t.Errorf("an address the extract lacks: %+v", hits[0])
	}
	if len(hits[1]) != 2 || !hits[1][0].ByPostcode || hits[1][1].ByPostcode || hits[1][0].Street != "Kaiweg" || hits[1][0].Location.Lat < 70.06 {
		t.Errorf("by postcode and by town: %+v", hits[1])
	}
	if len(hits[2]) != 1 || hits[2][0].ByPostcode || hits[2][0].Street != "Kaiweg" {
		t.Errorf("no postcode, by town alone: %+v", hits[2])
	}
	if none, err := st.ChargingAddresses(bounded(t), nil); err != nil || none != nil {
		t.Errorf("no record: %v %v", none, err)
	}
}

// A point with a fee above zero beside its price per kWh (a minute, a session
// or for the time it is taken) says so in both charging reads and is never free
// of charge, whatever its ad-hoc price says; a fee of zero is none.
func TestAPointWithAFurtherFeeIsNeverFree(t *testing.T) {
	req.Covers(t, "FR-ENERGY-004")
	free := `update public.charging_points set price_adhoc_zero = true, price_last_updated = now()`
	st, _ := private(t, append(slices.Clone(placesSeed),
		placeSite("charge_alpha", "fee", "Gebührenplatz", "", "", "", "", "", "", "70.05"),
		placePoint("charge_alpha", "fee", "f0", "XX*FEE*E0", "iec62196T2", "11", "0", "", ""),
		placePoint("charge_alpha", "fee", "f1", "XX*FEE*E1", "iec62196T2", "11", "0", "", ""),
		placePoint("charge_alpha", "fee", "f2", "XX*FEE*E2", "iec62196T2", "11", "0", "", ""),
		placePoint("charge_alpha", "fee", "f3", "XX*FEE*E3", "iec62196T2", "11", "0", "", ""),
		free+`, price_per_session = 0, extras = '{"windowed_fees": [{"value": 0}]}' where point_key = 'f0'`,
		free+`, price_per_minute = 0.1 where point_key = 'f1'`,
		free+`, price_per_session = 1.99 where point_key = 'f2'`,
		free+`, extras = '{"windowed_fees": [{"value": 0}, {"value": 0.1, "priceCap": 12, "timeBasedApplicability": {"fromMinute": 240}}]}', price_tax_included = true, price_tax_rate = 0.19 where point_key = 'f3'`)...)
	at := geo.Point{Lat: 70.05, Lon: -30}
	q := energy.Query{At: at, RadiusM: 500, Access: energy.FilterAll, Limit: 5}
	// The fee is told whole by either read: 12 EUR at most, from minute 240.
	told := func(p *energy.Prices) {
		t.Helper()
		if p == nil || p.UpdatedAt == nil || p.PerKwh == nil || *p.PerKwh.TaxRate != 19 || !*p.PerKwh.TaxIncluded || p.PerMinute != nil || len(p.Fees) != 1 ||
			p.Fees[0].PerMinute.Value != 0.1 || *p.Fees[0].Cap != 12 || *p.Fees[0].FromMin != 240 {
			t.Errorf("prices %+v", p)
		}
	}
	near := func() map[string]bool {
		t.Helper()
		sites, _, _, _, err := st.ChargingNear(bounded(t), q, families(t, st, "energy"), time.Now())
		if err != nil {
			t.Fatal(err)
		}
		out := map[string]bool{}
		for _, s := range sites {
			for _, p := range s.Points {
				if p.ID == "XX*FEE*E3" {
					told(p.Prices)
				}
				if out[p.ID] = p.FurtherFee; slices.Contains(p.Terms, "free") == p.FurtherFee || !slices.Contains(p.TermsSaid, "free") {
					t.Errorf("%s: fee %v, terms %v of %v", p.ID, p.FurtherFee, p.Terms, p.TermsSaid)
				}
			}
		}
		return out
	}
	if got := near(); len(got) != 4 || got["XX*FEE*E0"] || !got["XX*FEE*E1"] || !got["XX*FEE*E2"] || !got["XX*FEE*E3"] {
		t.Errorf("fees %v", got)
	}
	q.Filter.Terms = []string{"free"}
	if got := near(); len(got) != 1 || got["XX*FEE*E0"] {
		t.Errorf("free of charge: %v", got)
	}
	a, err := placesService(st).ChargingPlaces(bounded(t), placesKey, features.PlaceQuery{At: at, RadiusM: 500, Limit: 5})
	if err != nil || len(a.Items) != 1 {
		t.Fatalf("%+v %v", a.Items, err)
	}
	points := a.Items[0].Members[0].Record.Points
	for _, p := range points {
		if fee := p.PointKey != "f0"; p.FurtherFee != fee || slices.Contains(p.Terms, "free") == fee {
			t.Errorf("%s: fee %v, terms %v", p.PointKey, p.FurtherFee, p.Terms)
		}
	}
	if len(points) != 4 {
		t.Errorf("%d points", len(points))
	}
}
