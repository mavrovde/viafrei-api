//go:build integration

package store_test

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/mavrovde/viafrei-api/internal/domain/access"
	"github.com/mavrovde/viafrei-api/internal/domain/energy"
	"github.com/mavrovde/viafrei-api/internal/domain/geo"
	"github.com/mavrovde/viafrei-api/internal/domain/national"
)

func TestFuelStationIsReadByIDWithItsHeldPrices(t *testing.T) {
	st := seeded(t)
	var (
		id, fam string
		newest  time.Time
		grades  int
	)
	owner(t, `select s.station_id, s.source_ref, max(o.observed_at), count(distinct o.product_code)::int
from contract.fuel_station s join contract.fuel_price_observation o using (station_id)
where s.withdrawn_at is null and o.price is not null and s.display_class <> 'withhold' and o.display_class <> 'withhold'
group by 1, 2 order by 4 desc, 1 limit 1`, &id, &fam, &newest, &grades)
	now := newest.Add(time.Minute)
	ctx := access.WithAudience(bounded(t), access.AudienceOwn)
	got, err := st.FuelStation(ctx, id, []string{fam}, now, 72*time.Hour)
	if err != nil || got.ID != id || got.Family != fam {
		t.Fatalf("station %s: %+v %v", id, got, err)
	}
	if len(got.Prices) == 0 || len(got.Prices) > grades {
		t.Errorf("prices: %d of %d grades", len(got.Prices), grades)
	}
	for _, p := range got.Prices {
		if p.ObservedAt.After(now) || p.ObservedAt.Before(now.Add(-72*time.Hour)) {
			t.Errorf("a price outside the held window: %+v", p)
		}
	}
	// A window that ends before every report holds no price; the station is
	// still answered.
	early, err := st.FuelStation(ctx, id, []string{fam}, newest.Add(-1000*time.Hour), time.Hour)
	if err != nil || len(early.Prices) != 0 {
		t.Errorf("before every report: %+v %v", early.Prices, err)
	}
	for _, c := range []struct {
		name, id string
		fams     []string
	}{{"unknown id", "no-such-station", []string{fam}}, {"another family", id, []string{"park_alpha"}}} {
		if _, err := st.FuelStation(ctx, c.id, c.fams, now, time.Hour); !errors.Is(err, energy.ErrNotFound) {
			t.Errorf("%s: %v", c.name, err)
		}
	}
}

func TestChargingSiteIsReadByID(t *testing.T) {
	st := seeded(t)
	var (
		id, fam string
		points  int
	)
	owner(t, `select c.site_id, c.source_ref, count(p.point_id)::int
from contract.charging_site c join contract.charge_point p using (site_id)
where c.withdrawn_at is null and c.display_class <> 'withhold' and c.audience = 'public'
  and p.display_class <> 'withhold' and p.audience = 'public'
group by 1, 2 order by 3 desc, 1 limit 1`, &id, &fam, &points)
	sites, more, _, _, err := st.ChargingNear(bounded(t), energy.Query{SiteID: id, Access: energy.FilterAll, Limit: 1}, []string{fam}, time.Now())
	if err != nil || more || len(sites) != 1 || sites[0].ID != id || len(sites[0].Points) != points {
		t.Fatalf("site %s with %d points: %+v more=%v %v", id, points, sites, more, err)
	}
	none, _, _, _, err := st.ChargingNear(bounded(t), energy.Query{SiteID: "no-such-site", Access: energy.FilterAll, Limit: 1}, []string{fam}, time.Now())
	if err != nil || len(none) != 0 {
		t.Errorf("unknown id: %+v %v", none, err)
	}
}

// Every domain's part is read, each from rows the fixture fills: the
// punctuality from delays planted now and removed after, as the seed's own
// are older than the live view's half hour (a part read only when another
// test had planted fresher delays in the shared database before it).
func TestNationalReadsEveryDomainsPart(t *testing.T) {
	st := seeded(t)
	if n := change(t, freshDelays); n != 3 {
		t.Fatalf("planted %d delays, want 3", n)
	}
	t.Cleanup(func() { change(t, freshDelaysGone) })
	plantParkingCapacities(t)
	// Each read has a bound of its own.
	own := func() context.Context { return access.WithAudience(bounded(t), access.AudienceOwn) }
	var fams []string
	owner(t, `select array_agg(distinct source_ref order by source_ref) from contract.source`, &fams)
	// The Trip Updates' figures are read under their source's key, the family
	// the platform's register publishes them as (tripUpdatesOwnTheirLicence).
	fams = append(fams, "tripupdates")
	var newest time.Time
	owner(t, `select max(observed_at) from contract.fuel_price_observation`, &newest)
	at := newest.Add(time.Minute)
	seen := map[string]bool{}
	var parked, motorways, situations, spaces int
	for _, d := range national.Domains {
		read, err := st.National(own(), d, fams, at, 72*time.Hour)
		rows := read.Rows
		if err != nil {
			t.Fatalf("%s: %v", d, err)
		}
		for _, r := range rows {
			seen[r.Section] = true
			switch {
			case r.Section == national.SectionParking:
				parked += r.N
				if r.M != nil {
					spaces += *r.M
				}
			case r.Section == national.SectionSituations && r.M != nil && *r.M <= r.N:
				situations += r.N
				motorways += *r.M
			case r.Section == national.SectionSituations:
				t.Errorf("situations without their motorway count: %+v", r)
			}
			if r.N < 0 || r.Family == "" {
				t.Errorf("%s: %+v", d, r)
			}
			if r.Section == national.SectionFuel && (r.Low == nil || r.Mid == nil || *r.Low > *r.Mid) {
				t.Errorf("fuel: %+v", r)
			}
		}
	}
	// The parking sites are the platform's parking facilities the key may
	// read from its own parking table, counted on the table itself; their
	// spaces are what it holds, lorry spaces for lorry parking. The
	// share-alike databases and the SID-only sites are never counted.
	var wantParked, wantSpaces int
	owner(t, `select count(*)::int from contract.parking_facility f
where f.withdrawn_at is null and f.display_class <> 'withhold' and f.location is not null
  and f.source_ref = any(array['`+strings.Join(ownParkingFamilies(t), "', '")+`'])`, &wantParked)
	wantSpaces = parkingSpaces(t)
	if parked != wantParked || spaces != wantSpaces || wantSpaces == 0 {
		t.Errorf("parking: %d sites with %d spaces, the table holds %d with %d", parked, spaces, wantParked, wantSpaces)
	}
	// The situations on a motorway are those of the motorway class on a
	// stated road, of the motorway reports' families, an Autobahn GmbH
	// situation's section copies once: by their site key.
	var ids []string
	owner(t, `select coalesce(array_agg(e.event_id), '{}')
from contract.traffic_event e where e.road_class = 'motorway' and e.road_ref is not null and e.withdrawn_at is null
and e.source_ref = any(array['autobahn', 'roadworks_bast', 'ald_14d', 'nms_events', 'bab_messages'])
and e.display_class <> 'withhold' and e.valid_from <= '`+at.Format(time.RFC3339Nano)+`'::timestamptz
and (e.valid_to is null or e.valid_to > '`+at.Format(time.RFC3339Nano)+`'::timestamptz)`, &ids)
	keys, sites := autobahnSiteKeys(t), map[string]bool{}
	for _, id := range ids {
		if k, ok := keys[id]; ok {
			id = k
		}
		sites[id] = true
	}
	wantMotorways := len(sites)
	if motorways != wantMotorways || situations == 0 || wantMotorways == 0 {
		t.Errorf("%d of %d situations on motorways, the events hold %d", motorways, situations, wantMotorways)
	}
	for _, s := range []string{national.SectionFuel, national.SectionCharging, national.SectionParking, national.SectionPunctuality} {
		if !seen[s] {
			t.Errorf("the fixture fills %s, the read gave none (%v)", s, seen)
		}
	}
	if read, err := st.National(own(), "places", fams, at, time.Hour); err != nil || read.Rows != nil {
		t.Errorf("a domain with no part: %v %v", read.Rows, err)
	}
	if read, err := st.National(own(), "roads", []string{"no-such-family"}, at, time.Hour); err != nil || len(read.Rows) != 0 {
		t.Errorf("no family: %v %v", read.Rows, err)
	}
}

func TestAffectedStationsAreRankedByWhatAffectsThem(t *testing.T) {
	st := seeded(t)
	var fams []string
	owner(t, `select array_agg(distinct source_ref order by source_ref) from contract.source`, &fams)
	// The departures of the stations the fixture's lifts name, read station by
	// station (the view is built for that): the hour from the first one.
	var at time.Time
	owner(t, `select coalesce(min(d.planned_departure_at), now()) - interval '1 minute'
from (select distinct stop_place_id from contract.station_facility where facility_status = 'inactive') f
cross join lateral (select planned_departure_at from contract.departure d where d.stop_place_id = f.stop_place_id order by 1 limit 1) d`, &at)
	ctx := access.WithAudience(bounded(t), access.AudienceOwn)
	got, err := stationsOf(st.AffectedStations(ctx, fams, at, 50, ""))
	if err != nil {
		t.Fatal(err)
	}
	for i, a := range got {
		if a.Cancelled+a.Late+a.Alerts+a.LiftsOut == 0 || len(a.Families) == 0 || a.Families[0] != a.Station.Family {
			t.Errorf("listed with nothing, or uncredited: %+v", a)
		}
		if i > 0 && got[i-1].Cancelled < a.Cancelled {
			t.Errorf("not ranked by cancellations: %+v before %+v", got[i-1], a)
		}
	}
	if len(got) == 0 {
		t.Error("the fixture holds out-of-service lifts and cancellations; none was listed")
	}
	// Each station is named by DB's register where it holds the station:
	// the fixture's one register station is moved onto the first listed.
	registerAt(t, got[0].Station.ID)
	if got, err = stationsOf(st.AffectedStations(ctx, fams, at, 50, "")); err != nil {
		t.Fatal(err)
	}
	named := 0
	for _, a := range got {
		slug, name := registerName(t, a.Station.ID)
		switch {
		case slug == "" && (a.Slug != nil || a.DisplayName != nil):
			t.Errorf("%s: named %v %v, the register holds none", a.Station.ID, a.Slug, a.DisplayName)
		case slug != "" && (a.Slug == nil || *a.Slug != slug || a.DisplayName == nil || *a.DisplayName != name):
			t.Errorf("%s: named %v %v, the register holds %s %s", a.Station.ID, a.Slug, a.DisplayName, slug, name)
		case slug != "":
			named++
		}
	}
	if named == 0 {
		t.Error("no listed station is named by the register")
	}
	none, err := st.AffectedStations(ctx, []string{"no-such-family"}, at, 5, "")
	if err != nil || len(none.Stations) != 0 || len(none.Realtime) != 0 {
		t.Errorf("no family: %v %v", none, err)
	}
}

func TestPlacesCoverageCountsKindsLandsAndAddresses(t *testing.T) {
	st := seeded(t)
	var fams []string
	owner(t, `select array_agg(distinct source_ref order by source_ref) from contract.source`, &fams)
	var places, lands int
	owner(t, `select (select count(*) from contract.place where withdrawn_at is null and display_class <> 'withhold' and audience = 'public')::int,
       (select count(*) from contract.place where place_kind = 'state' and official_key is not null and withdrawn_at is null and display_class <> 'withhold' and audience = 'public')::int`, &places, &lands)
	c, err := st.PlacesCoverage(bounded(t), fams)
	if err != nil {
		t.Fatal(err)
	}
	sum := 0
	for _, k := range c.Kinds {
		sum += k.Rows
		var newest time.Time
		owner(t, `select max(changed_at) from contract.place where withdrawn_at is null and display_class <> 'withhold' and audience = 'public'
  and source_ref = '`+k.Family+`' and place_kind = '`+k.Kind+`'`, &newest)
		if k.EnglishNames > k.Rows || k.Family == "" || k.NewestLoad == nil || !k.NewestLoad.Equal(newest) {
			t.Errorf("kind %+v, newest load %v", k, newest)
		}
	}
	if sum != places || len(c.Lands) != lands {
		t.Errorf("places %d of %d, lands %d of %d", sum, places, len(c.Lands), lands)
	}
	if len(c.Addresses) == 0 {
		t.Error("the fixture holds addresses; none was covered")
	}
	for i, a := range c.Addresses {
		if a.Family == "" || (i > 0 && (c.Addresses[i-1].Land == nil || (a.Land != nil && *c.Addresses[i-1].Land >= *a.Land))) {
			t.Errorf("addresses not one per Land, by name, the unplaced last: %+v", c.Addresses)
		}
	}
	none, err := st.PlacesCoverage(bounded(t), []string{"no-such-family"})
	if err != nil || len(none.Kinds)+len(none.Lands)+len(none.Addresses) != 0 {
		t.Errorf("no family: %+v %v", none, err)
	}
}

func TestFuelCoverageIsReadByNoFilterButTheGrade(t *testing.T) {
	st := seeded(t)
	var (
		fam      string
		lat, lon float64
		newest   time.Time
	)
	owner(t, `select s.source_ref, st_y(s.location), st_x(s.location), max(o.observed_at)
from contract.fuel_station s join contract.fuel_price_observation o using (station_id)
where s.withdrawn_at is null and o.price is not null and o.product_code = 'e5' and s.display_class <> 'withhold' and o.display_class <> 'withhold'
group by 1, 2, 3 order by 4 desc limit 1`, &fam, &lat, &lon, &newest)
	// Each read under its own bound.
	ctx := func() context.Context { return access.WithAudience(bounded(t), access.AudienceOwn) }
	q := energy.FuelQuery{At: geo.Point{Lat: lat, Lon: lon}, RadiusM: 1000, Fuel: "e5", Fresh: 30 * time.Minute}
	got, err := st.FuelCoverage(ctx(), q, []string{fam}, newest.Add(time.Minute))
	if err != nil || got.StationsInRadius < 1 || got.NearestPricedM == nil || *got.NearestPricedM > 1 || got.State() != energy.CoverageHeld {
		t.Fatalf("at a priced station: %+v %v", got, err)
	}
	if got.WithoutCurrent >= got.StationsInRadius {
		t.Errorf("the priced station counted without a current price: %+v", got)
	}
	// Long after every report, every station in the radius has no current
	// price; with no grade asked, none is counted.
	late, err := st.FuelCoverage(ctx(), q, []string{fam}, newest.Add(1000*time.Hour))
	if err != nil || late.WithoutCurrent != late.StationsInRadius {
		t.Errorf("long after: %+v %v", late, err)
	}
	q.Fuel = ""
	if anyGrade, err := st.FuelCoverage(ctx(), q, []string{fam}, newest.Add(1000*time.Hour)); err != nil || anyGrade.WithoutCurrent != 0 || anyGrade.NearestPricedM == nil {
		t.Errorf("any grade: %+v %v", anyGrade, err)
	}
	// Far from every station, and for no family, nothing is known.
	q.At = geo.Point{Lat: 0, Lon: 0}
	if none, err := st.FuelCoverage(ctx(), q, []string{fam}, newest); err != nil || none.State() != energy.CoverageUnknown {
		t.Errorf("nowhere: %+v %v", none, err)
	}
}
