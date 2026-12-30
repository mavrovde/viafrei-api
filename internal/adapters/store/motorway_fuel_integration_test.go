//go:build integration

package store_test

import (
	"context"
	"errors"
	"fmt"
	"math"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/mavrovde/viafrei-api/internal/adapters/store"
	"github.com/mavrovde/viafrei-api/internal/domain/access"
	"github.com/mavrovde/viafrei-api/internal/domain/energy"
	"github.com/mavrovde/viafrei-api/internal/domain/geo"
	"github.com/mavrovde/viafrei-api/internal/domain/roads"
	"github.com/mavrovde/viafrei-api/internal/testkit/req"
)

// tileMotorwayFuel is the platform's motorway fuel read (MOTORWAY_FUEL_SQL),
// frozen.
//
//nolint:misspell // materialized is the SQL keyword
const tileMotorwayFuel = `
  with a as materialized (
    select a.lon, a.lat, a.radius, a.service, a.ord, a.lcd
      from unnest($1::float8[], $2::float8[], $3::float8[], $4::boolean[], $5::int[], $8::int[]) as a(lon, lat, radius, service, ord, lcd)
  ),
  near as materialized (
    select distinct on (s.id) s.id, s.brand, s.name, s.street, s.house_no, s.postcode, s.city, s.metres, s.ord, s.lcd, s.service
      from a
      cross join lateral (
        select s.id, s.brand, s.name, s.street, s.house_no, s.postcode, s.city,
               st_distance(s.geom, st_setsrid(st_makepoint(a.lon, a.lat), 4326)::geography) as metres,
               a.ord, a.lcd, a.service
          from fuel_stations_live s
         where st_dwithin(s.geom, st_setsrid(st_makepoint(a.lon, a.lat), 4326)::geography, a.radius)
         order by s.geom <-> st_setsrid(st_makepoint(a.lon, a.lat), 4326)::geography
         limit 2
      ) s
     order by s.id, s.ord, s.metres
  )
  select n.id as station_id, n.metres, n.ord, n.lcd, n.service,
         (select eps.slug from energy_page_slugs eps where eps.kind = 'fuel' and eps.source_feed = '' and eps.item_id = n.id) as page_slug,
         p.product, p.price, p.observed_at, p.is_open
    from near n
    left join lateral (
      select l.product, pr.label, pr.unit, l.price::float8 as price, l.observed_at, l.is_open
        from fuel_price_latest_live l
        join fuel_products pr on pr.code = l.product
       where l.station_id = n.id
         and l.price is not null
         and l.observed_at > $6::timestamptz - make_interval(secs => $7::int)
         and l.observed_at <= $6::timestamptz
    ) p on true
   order by n.service desc, n.ord, n.metres, n.id, p.product`

// motorwayFuelSeed is a motorway of the location code list far from every
// fixture: two junctions with a named service area between, and the
// filling stations around them.
var motorwayFuelSeed = []string{
	`insert into public.autobahn_roads (road) values ('A94') on conflict do nothing`,
	`insert into public.tmc_locations (cid, tabcd, lcd, lcl_version, class, tcd, stcd, road_number, junction_no, name, pos_off_lcd, geom) values
	 (58, 1, 940001, '22.0', 'P', 1, 3, 'A94', '1', 'Nordkap', 940002, vf_test.point(st_setsrid(st_makepoint(-31, 70.000), 4326))),
	 (58, 1, 940002, '22.0', 'P', 3, 3, 'A94', null, 'Rasthof Eis', 940003, vf_test.point(st_setsrid(st_makepoint(-31, 70.020), 4326))),
	 (58, 1, 940003, '22.0', 'P', 1, 3, 'A94', '2', 'Südkap', null, vf_test.point(st_setsrid(st_makepoint(-31, 70.040), 4326)))`,
	`insert into public.fuel_stations (id, name, brand, street, house_no, postcode, city, geom, source_feed) values
	 ('mf-1', 'Eins', 'Alpha', 'Eisweg', '1', '99999', 'Eisstadt', st_setsrid(st_makepoint(-31, 70.001), 4326)::geography, 'tankerkoenig'),
	 ('mf-2', 'Zwei', null, null, null, null, null, st_setsrid(st_makepoint(-31, 70.003), 4326)::geography, 'tankerkoenig'),
	 ('mf-3', 'Drei', null, null, null, null, null, st_setsrid(st_makepoint(-31, 70.005), 4326)::geography, 'tankerkoenig'),
	 ('mf-4', 'Vier', 'Beta', null, null, null, null, st_setsrid(st_makepoint(-31, 70.0202), 4326)::geography, 'tankerkoenig'),
	 ('mf-5', 'Fünf', null, null, null, null, null, st_setsrid(st_makepoint(-31, 70.0225), 4326)::geography, 'tankerkoenig'),
	 ('mf-6', 'Sechs', null, null, null, null, null, st_setsrid(st_makepoint(-31, 70.039), 4326)::geography, 'tankerkoenig'),
	 ('mf-7', 'Sieben', null, null, null, null, null, st_setsrid(st_makepoint(-31, 70.0395), 4326)::geography, 'tankerkoenig')`,
	`update public.fuel_stations set deleted_at = now() where id = 'mf-7'`,
	`insert into public.fuel_price_latest (station_id, product, price, is_open, observed_at, source_feed) values
	 ('mf-1', 'e5', 1.799, true, now() - interval '5 minutes', 'tankerkoenig'),
	 ('mf-1', 'e10', 1.739, true, now() - interval '2 days', 'tankerkoenig'),
	 ('mf-4', 'diesel', 1.659, false, now() - interval '1 hour', 'tankerkoenig'),
	 ('mf-6', 'e5', 1.899, true, now() - interval '4 days', 'tankerkoenig'),
	 ('mf-7', 'e5', 1.499, true, now() - interval '1 minute', 'tankerkoenig')`,
	`insert into public.energy_page_slugs (kind, source_feed, item_id, slug, assigned_at) values ('fuel', '', 'mf-1', 'alpha-eisstadt-eisweg', now())`,
}

// mfKey is a row as both reads state it: the station, its anchor and its
// prices.
func mfKey(id string, metres float64, ord, lcd int, service bool, slug *string, prices []string) string {
	s := "-"
	if slug != nil {
		s = *slug
	}
	return fmt.Sprintf("%s %.1f %d %d %t %s %s", id, metres, ord, lcd, service, s, strings.Join(prices, ","))
}

// The fuel along a motorway is the platform's read: around each junction
// (1.5 km) and service area (400 m) the two nearest stations, each once,
// with its stored slug and the prices held, in the platform's order; a
// withdrawn station and a price past the held window are not read, a
// stretch reads its anchors alone, and an unknown exit is refused.
func TestMotorwayFuelReadsAsThePlatformReads(t *testing.T) {
	req.Covers(t, "FR-ENERGY-008")
	st, cp := private(t, motorwayFuelSeed...)
	// The prices are the site's own: read for an own key alone.
	// Each read is held to its own bound (TST-012): one clock over every
	// read ran out under load and refused the later ones before they began.
	ctx := func() context.Context { return access.WithAudience(bounded(t), access.AudienceOwn) }
	at, held := time.Now(), 72*time.Hour
	along, rows, err := st.MotorwayFuel(ctx(), "A94", nil, []string{"tankerkoenig"}, at, held)
	if err != nil {
		t.Fatal(err)
	}
	if len(along.Junctions) != 2 || along.ServiceNames[940002] != "Rasthof Eis" {
		t.Fatalf("along %+v", along)
	}
	var got []string
	for _, r := range rows {
		var ps []string
		for _, p := range r.Prices {
			ps = append(ps, fmt.Sprintf("%s:%.3f:%t", p.Product, p.Price, p.Open != nil && *p.Open))
		}
		got = append(got, mfKey(r.ID, r.Metres, r.Ord, r.Code, r.Service, r.Slug, ps))
	}
	o, err := pgx.Connect(ctx(), cp.OwnerURL)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = o.Close(context.WithoutCancel(ctx())) }()
	prs, err := o.Query(ctx(), tileMotorwayFuel, []float64{-31, -31, -31}, []float64{70, 70.02, 70.04}, []float64{1500, 400, 1500},
		[]bool{false, true, false}, []int32{1, 2, 3}, at, int(held.Seconds()), []int32{940001, 940002, 940003})
	if err != nil {
		t.Fatal(err)
	}
	var (
		want  []string
		last  string
		cur   []string
		emit  func()
		state struct {
			metres   float64
			ord, lcd int32
			service  bool
			slug     *string
		}
	)
	emit = func() {
		if last != "" {
			want = append(want, mfKey(last, state.metres, int(state.ord), int(state.lcd), state.service, state.slug, cur))
		}
	}
	for prs.Next() {
		var (
			id, product *string
			price       *float64
			observed    *time.Time
			open        *bool
			s           = state
		)
		if err := prs.Scan(&id, &s.metres, &s.ord, &s.lcd, &s.service, &s.slug, &product, &price, &observed, &open); err != nil {
			t.Fatal(err)
		}
		if *id != last {
			emit()
			last, state, cur = *id, s, nil
		}
		if product != nil {
			cur = append(cur, fmt.Sprintf("%s:%.3f:%t", *product, *price, open != nil && *open))
		}
	}
	emit()
	if err := prs.Err(); err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(got, want) {
		t.Fatalf("the API reads\n%v\nthe platform\n%v", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
	ids := make([]string, len(rows))
	for i, r := range rows {
		ids[i] = r.ID
	}
	if !slices.Equal(ids, []string{"mf-4", "mf-5", "mf-1", "mf-2", "mf-6"}) || rows[4].Prices != nil || math.Abs(rows[2].Metres-111) > 2 {
		t.Errorf("read %v", ids)
	}
	// The answer is the platform's choice over them.
	if s := energy.MotorwayFuelStations(rows, at, 30*time.Minute, 10); len(s) != 5 || s[0].ID != "mf-1" || !s[0].Current || !s[2].Closed {
		t.Errorf("stations %+v", s)
	}
	// A stretch of the first junction alone reads its anchor and the
	// service area nearest it, not the second junction's.
	if _, rows, err = st.MotorwayFuel(ctx(), "A94", &roads.StretchQuery{To: "58:1:940001"}, []string{"tankerkoenig"}, at, held); err != nil || len(rows) != 4 ||
		slices.ContainsFunc(rows, func(r energy.MotorwayFuelRow) bool { return r.ID == "mf-6" }) {
		t.Errorf("stretch %+v %v", rows, err)
	}
	if _, _, err = st.MotorwayFuel(ctx(), "A94", &roads.StretchQuery{From: "58:1:1"}, []string{"tankerkoenig"}, at, held); !errors.Is(err, roads.ErrUnknownExit) {
		t.Errorf("unknown exit: %v", err)
	}
	// Another family, or a key not ViaFrei's own, reads none; a road with
	// no line reads no statement.
	if _, rows, err = st.MotorwayFuel(bounded(t), "A94", nil, []string{"tankerkoenig"}, at, held); err != nil || len(rows) != 0 {
		t.Errorf("not own %+v %v", rows, err)
	}
	if _, rows, err = st.MotorwayFuel(ctx(), "A94", nil, []string{"osm"}, at, held); err != nil || len(rows) != 0 {
		t.Errorf("another family %+v %v", rows, err)
	}
	if along, rows, err = st.MotorwayFuel(ctx(), "A1000", nil, []string{"tankerkoenig"}, at, held); err != nil || rows != nil || len(along.Junctions) != 0 {
		t.Errorf("no line %+v %v", rows, err)
	}
	// Every statement of the read failing fails it: the road's line and
	// the stations.
	fst, f := faultyOn(t, cp.ReaderURL)
	failEnds(t, fst, f, "MotorwayFuel", func(ctx context.Context, s *store.Store) error {
		_, _, err := s.MotorwayFuel(access.WithAudience(ctx, access.AudienceOwn), "A94", nil, []string{"tankerkoenig"}, at, held)
		return err
	})
}

// Each fuel read gives a station's hours with their exceptions and its Land,
// so the state is the day's: the exception of New Year's Eve, and a holiday
// of one Land. Hours never read from the provider carry no exception.
func TestTheFuelReadsGiveTheExceptionsAndTheLand(t *testing.T) {
	req.Covers(t, "FR-ENERGY-002")
	const usual = `[{"text": "Mo-Fr", "start": "06:00:00", "end": "22:00:00"}, {"text": "Sonntag, Feiertag", "start": "08:00:00", "end": "20:00:00"}]`
	st, _ := private(t, append(slices.Clone(motorwayFuelSeed),
		`update public.fuel_stations set opening_times = '`+usual+`', land = '09', detail_refreshed_at = now(),
		        overrides = '["31.12.2026, 06:00:00 - 31.12.2026, 18:00:00: geöffnet"]' where id = 'mf-1'`,
		`update public.fuel_stations set opening_times = '`+usual+`', overrides = '["31.12.2026, 06:00:00 - 31.12.2026, 18:00:00: geöffnet"]',
		        land = null, detail_refreshed_at = null where id = 'mf-2'`,
		`update public.fuel_stations set whole_day = true, overrides = '[7]', detail_refreshed_at = now() where id = 'mf-3'`)...)
	ctx := func() context.Context { return access.WithAudience(bounded(t), access.AudienceOwn) }
	families, at := []string{"tankerkoenig"}, time.Now()
	q := energy.FuelQuery{At: geo.Point{Lat: 70.001, Lon: -31}, RadiusM: 1000}
	near, err := st.FuelNear(ctx(), q, families)
	if err != nil {
		t.Fatal(err)
	}
	of, err := st.FuelOf(ctx(), []string{"mf-1", "mf-2"}, q, families)
	if err != nil {
		t.Fatal(err)
	}
	_, along, err := st.MotorwayFuel(ctx(), "A94", nil, families, at, time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	reads := map[string]map[string]energy.FuelStation{"near": {}, "of": {}, "motorway": {}, "page": {}}
	for _, s := range near {
		reads["near"][s.ID] = s
	}
	for _, s := range of {
		reads["of"][s.ID] = s
	}
	for _, r := range along {
		reads["motorway"][r.ID] = r.FuelStation
	}
	for _, id := range []string{"mf-1", "mf-2"} {
		page, err := st.FuelStation(ctx(), id, families, at, time.Hour)
		if err != nil {
			t.Fatal(err)
		}
		reads["page"][id] = page.FuelStation
	}
	// an exception that is no text makes its own station unknown and fails no list
	if s, held := reads["near"]["mf-3"]; !held || s.OpenStateAt(at) != "unknown" {
		t.Errorf("an exception that is no text: %v %+v", held, s.Hours)
	}
	berlin, _ := time.LoadLocation("Europe/Berlin")
	for name, read := range reads {
		for _, c := range []struct {
			at   time.Time
			want string
		}{
			{time.Date(2026, 12, 31, 17, 0, 0, 0, berlin), "open"}, {time.Date(2026, 12, 31, 19, 0, 0, 0, berlin), "closed"},
			{time.Date(2027, 1, 6, 7, 0, 0, 0, berlin), "closed"}, {time.Date(2027, 1, 7, 7, 0, 0, 0, berlin), "open"},
		} {
			if got := read["mf-1"].OpenStateAt(c.at); got != c.want {
				t.Errorf("%s, %v: %s, want %s (%+v)", name, c.at, got, c.want, read["mf-1"].Hours)
			}
		}
		if s, held := read["mf-2"]; !held || s.Hours.Land != "" || s.Hours.Exceptions != nil || s.OpenStateAt(at) != "unknown" {
			t.Errorf("%s, hours never read: %v %+v", name, held, s.Hours)
		}
	}
}
