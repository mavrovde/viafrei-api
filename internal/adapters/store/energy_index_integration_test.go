//go:build integration

package store_test

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/mavrovde/viafrei-api/internal/adapters/store"
	"github.com/mavrovde/viafrei-api/internal/app/features"
	"github.com/mavrovde/viafrei-api/internal/domain/access"
	"github.com/mavrovde/viafrei-api/internal/domain/catalogue"
	"github.com/mavrovde/viafrei-api/internal/domain/energy"
	"github.com/mavrovde/viafrei-api/internal/domain/geo"
	"github.com/mavrovde/viafrei-api/internal/testkit/req"
)

const (
	indexTown  = "99801001"
	indexOther = "99801002"
)

// indexSeed: two Gemeinden 10 km apart, far from every fixture row; in the first
// a place of two records (the second naming no town, its point the cheaper), a
// free one and one whose tax is not stated; in the second a place; one whose
// address names no town here; a closed, a withheld and an unlisted one; and
// three stations, one of them gone.
func indexSeed() []string {
	site := func(id, city, lat, more string) string {
		if city != "null" {
			city = "'" + city + "'"
		}
		return `insert into public.charging_sites (source_feed, site_id, name, operator, city, geom) values ('charge_alpha', '` + id + `', 'Laden ` + id + `', 'Volt GmbH', ` + city + `,
 st_setsrid(st_makepoint(-25, ` + lat + `), 4326)::geography)` + more
	}
	point := func(site, key, current, kw, price, tax, extras string) string {
		return `insert into public.charging_points (source_feed, site_id, point_key, connector_types, max_power_kw, current_type, price_per_kwh, price_tax_included, price_currency, price_last_updated, extras, geom)
select s.source_feed, s.site_id, '` + key + `', array['iec62196T2COMBO'], ` + kw + `, '` + current + `', ` + price + `, ` + tax + `, 'EUR', now() - interval '1 day', '` + extras + `'::jsonb, s.geom
  from public.charging_sites s where s.source_feed = 'charge_alpha' and s.site_id = '` + site + `'`
	}
	return []string{
		`insert into public.gazetteer_places (kind, name, name_norm, source_id, external_id, admin_code, population, geom) values
		 ('city', 'Ladestadt', 'ladestadt', 'bkg_gvisys', 'vfr-99801001', '` + indexTown + `', 900, st_setsrid(st_makepoint(-25, 71), 4326)::geography),
		 ('city', 'Ladestadt am Eis', 'ladestadt am eis', 'bkg_gvisys', 'vfr-99801002', '` + indexOther + `', 900, st_setsrid(st_makepoint(-25, 71.09), 4326)::geography)`,
		site("i1", "Ladestadt", "71.001", ""), site("i1b", "null", "71.001", ""), site("i2", "Ladestadt-Nord", "71.002", ""), site("i3", "Ladestadt", "71.003", ""),
		site("i4", "Ladestadt am Eis", "71.091", ""), site("i5", "Anderswo", "71.004", ""), site("i6", "Ladestadt", "71.005", ""),
		site("i7", "Ladestadt", "71.006", ""), site("i8", "Ladestadt", "71.007", ""),
		`update public.charging_sites set deleted_at = now() where site_id = 'i6'`,
		`update public.charging_sites set confidentiality = 'internalUse' where site_id = 'i7'`,
		point("i1", "i1p1", "dc", "150", "0.60", "true", `{}`),
		point("i1", "i1p2", "ac", "11", "0.40", "false", `{}`),
		point("i1b", "i1p3", "dc", "150", "0.40", "false", `{}`),
		point("i2", "i2p1", "dc", "300", "0.55", "true", `{"windowed_fees": [{"value": 0.1, "priceType": {"value": "pricePerMinute"}, "timeBasedApplicability": {"fromMinute": 5}}]}`),
		point("i3", "i3p1", "dc", "200", "0.30", "null", `{"windowed_fees": [{"value": 0}]}`),
		point("i4", "i4p1", "dc", "50", "0.50", "true", `{}`),
		point("i5", "i5p1", "dc", "50", "0.50", "true", `{}`),
		`insert into public.energy_page_key_heads (kind, generation, total, feed_counts, content_md5, built_at, checked_at, build_ms)
		 values ('charging', 981, 8, '{"charge_alpha": 8}', 'x', now(), now(), 0)
		 on conflict (kind) do update set generation = 981, total = 8, feed_counts = excluded.feed_counts`,
		`insert into public.energy_page_keys (kind, generation, ord, source_feed, item_id, slug, day)
		 select 'charging', 981, n, 'charge_alpha', id, 'lade-' || id, '2026-12-01' from (values (1, 'i1'), (2, 'i2'), (3, 'i3'), (4, 'i4'), (5, 'i5'), (6, 'i6'), (7, 'i7')) v(n, id)`,
		`insert into public.fuel_stations (id, name, city, geom, source, source_feed, deleted_at) values
		 ('ix-1', 'Eins', 'Ladestadt', st_setsrid(st_makepoint(-25, 71.002), 4326)::geography, 'tankerkoenig', 'tankerkoenig', null),
		 ('ix-2', 'Zwei', 'Ladestadt', st_setsrid(st_makepoint(-25, 71.001), 4326)::geography, 'tankerkoenig', 'tankerkoenig', null),
		 ('ix-3', 'Drei', 'Ladestadt', st_setsrid(st_makepoint(-25, 71.001), 4326)::geography, 'tankerkoenig', 'tankerkoenig', now())`,
		`insert into public.fuel_price_latest (station_id, product, price, is_open, observed_at, source_feed) values
		 ('ix-1', 'e5', 1.799, true, now() - interval '5 minutes', 'tankerkoenig')`,
	}
}

func indexService(st *store.Store) *features.Service {
	return features.New(features.Repositories{Register: st, Charging: st, ChargingPlaces: st, Fuel: st, Pages: st, EnergyIndex: st},
		features.Settings{Language: "de", PriceBlock: 50, FuelTownMax: 500}, time.Now)
}

var indexSources = []string{"charge_alpha", "tankerkoenig", "bkg_gvisys"}

func indexKey() access.Record {
	return access.Record{Audience: access.AudienceOwn, Plan: access.Plan{Name: "t", UseClass: "consumer", Tier: "standard", Scopes: []access.Scope{"energy", "places"}, Sources: indexSources}}
}

func indexIDs(sites []energy.Site) (out []string) {
	for _, s := range sites {
		out = append(out, strings.TrimPrefix(s.ID, "charge_alpha:"))
	}
	return out
}

// The energy index holds each place of the site list once, in the town its
// address names, with the points of all its records; what is read of it agrees
// with what it was chosen by.
func TestATownIsAnsweredFromTheEnergyIndex(t *testing.T) {
	req.Covers(t, "FR-ENERGY-004", "FR-ENERGY-002")
	st, pdb := private(t, indexSeed()...)
	svc, k, ctx := indexService(st), indexKey(), own(t)
	a, err := svc.Charging(ctx, k, energy.Query{AGS: indexTown, Access: energy.FilterPublic, Limit: 20, PageSlugs: true})
	if err != nil {
		t.Fatal(err)
	}
	if got := indexIDs(a.Items); !slices.Equal(got, []string{"i1", "i2", "i3"}) || len(a.Items[0].Points) != 3 || a.Items[0].Slug == nil || *a.Items[0].Slug != "lade-i1" || a.Items[0].DistanceM < 100 || a.Items[0].DistanceM > 120 {
		t.Fatalf("the town has %v: %+v", got, a.Items)
	}
	if z := a.Area; z.Sites != 3 || z.Points != 5 || *z.MaxPowerKw != 300 || !z.Town.Unplaced || z.Town.Name != "Ladestadt" || !slices.Equal(z.Families, []string{"charge_alpha"}) {
		t.Errorf("the town %+v %+v", z, z.Town)
	}
	// By price: net prices with VAT, a fee within the charge and a tax not
	// stated shown and not compared; the index and the sites read agree.
	a, err = svc.Charging(ctx, k, energy.Query{AGS: indexTown, Access: energy.FilterPublic, Sort: energy.SortPrice, Class: energy.ClassFrom150, Limit: 20})
	if err != nil {
		t.Fatal(err)
	}
	if got := indexIDs(a.Items); !slices.Equal(got, []string{"i1", "i2", "i3"}) || a.Items[0].Best == nil || a.Items[0].Best.PerKwh != 0.476 || !a.Items[0].Best.VATAdded || a.Items[0].Best.PointID == "" || len(a.Items[0].Points) != 2 {
		t.Fatalf("by price %v: %+v", got, a.Items)
	}
	for i, want := range []energy.UnrankedReason{"", energy.FeeByTime, energy.TaxNotStated} {
		if got := a.Items[i].Points[0].Ranking; got == nil || got.Reason != want {
			t.Errorf("%s: %+v, want %q", a.Items[i].ID, got, want)
		}
	}
	if p := a.Area.Prices[2]; p.Points != 4 || p.Priced != 4 || p.Ranked != 2 || p.Lowest == nil || p.Lowest.PerKwh != 0.476 {
		t.Errorf("the prices %+v", p)
	}
	other, err := svc.Charging(ctx, k, energy.Query{AGS: indexOther, Access: energy.FilterPublic, Limit: 20})
	if err != nil || !slices.Equal(indexIDs(other.Items), []string{"i4"}) {
		t.Errorf("the other town has %v, %v", indexIDs(other.Items), err)
	}
	// The stations of the town, nearest its point first, those gone left out.
	f, err := svc.FuelStations(ctx, k, energy.FuelQuery{AGS: indexTown, Limit: 10, Sort: "distance", Window: 24 * time.Hour, Fresh: time.Hour})
	if err != nil || len(f.Items) != 2 || f.Items[0].ID != "ix-2" || len(f.Items[1].Prices) != 1 || f.Town.Stations != 2 {
		t.Errorf("stations %+v, %v", f.Items, err)
	}
	// The catalogue: the strong sites of the list, and a town's counts.
	p, _, err := svc.CataloguePage(ctx, k, catalogue.Query{Kind: catalogue.Charging, MinKw: 200, MinPoints: 3, Limit: 10})
	if err != nil || p.Total != 3 || p.Items[0].Slug != "lade-i1" || p.Items[0].LastModified == nil || p.Items[2].Slug != "lade-i3" {
		t.Errorf("strong %+v, %v", p, err)
	}
	// A key of another audience is given no row its source rule withholds.
	if fams, err := st.IndexFamilies(ctx, []string{"charge_alpha", "none"}); err != nil || !slices.Contains(fams, "charge_alpha") {
		t.Errorf("families %v, %v", fams, err)
	}

	// Kept: not computed until the first read, then answered from it.
	st.WithKeeper(time.Minute, 5*time.Minute, time.Hour, 8*time.Second, 2).WithIndexKeeper(store.IndexKeeper{RefreshAt: 30 * time.Minute, StaleFor: 24 * time.Hour, Timeout: time.Minute, Spread: 10 * time.Minute, MaxBytes: 48 << 20}).WithKeptRoom(4000, 128<<20, 50)
	if _, _, err := st.EnergyIndex(ctx); !errors.Is(err, energy.ErrIndexNotComputed) {
		t.Fatalf("before the first read: %v", err)
	}
	if cold := st.WarmKept(lapped(t)); len(cold) > 0 {
		t.Fatalf("not read: %v", cold)
	}
	x, at, err := st.EnergyIndex(ctx)
	if err != nil || at.IsZero() || len(x.Sites) != 5 {
		t.Fatalf("kept %d sites of %v: %v", len(x.Sites), at, err)
	}

	// Every statement of the read failing fails it.
	fst, flt := faultyOn(t, pdb.ReaderURL)
	failEach(t, fst, flt, "EnergyIndex", func(ctx context.Context, s *store.Store) error {
		_, _, err := s.EnergyIndex(ctx)
		return err
	})
	failEach(t, fst, flt, "IndexFamilies", func(ctx context.Context, s *store.Store) error {
		_, err := s.IndexFamilies(ctx, indexSources)
		return err
	})
	failEach(t, fst, flt, "ChargingOf", func(ctx context.Context, s *store.Store) error {
		_, _, err := s.ChargingOf(ctx, []string{"charge_alpha:i1"}, energy.Query{At: geo.Point{Lat: 71, Lon: -25}, Access: energy.FilterPublic}, indexSources, time.Now())
		return err
	})
	failEach(t, fst, flt, "FuelOf", func(ctx context.Context, s *store.Store) error {
		_, err := s.FuelOf(ctx, []string{"ix-1"}, energy.FuelQuery{}, indexSources)
		return err
	})
}

// The index and the answer give a point the same verdict whatever the form of
// its fees by time, and no row of an odd form spoils the read of the others.
func TestEveryFormOfARowIsJudgedAlikeAndSpoilsNoOther(t *testing.T) {
	req.Covers(t, "FR-ENERGY-004")
	const price = "price_per_kwh = 0.5"
	cases := []struct {
		fees, set string
		want      energy.UnrankedReason
	}{
		{`{}`, price, ""},
		{`{"windowed_fees": null}`, price, ""},
		{`{"windowed_fees": []}`, price, ""},
		{`{"windowed_fees": [{"value": 0}]}`, price, ""},
		{`{"windowed_fees": [{"value": 0}, {"value": -1}]}`, price, ""},
		{`{"windowed_fees": [{"value": 0, "priceType": 5}]}`, price, ""},
		{`{"windowed_fees": [{"value": 0.1, "timeBasedApplicability": {"fromMinute": 240}}]}`, price, ""},
		{`{"windowed_fees": [{"value": 0}, {"value": 0.1}]}`, price, energy.FeeByTime},
		{`{"windowed_fees": [{"value": null}]}`, price, energy.FeeNotReadable},
		{`{"windowed_fees": [{}]}`, price, energy.FeeNotReadable},
		{`{"windowed_fees": [{"value": "0.1"}]}`, price, energy.FeeNotReadable},
		{`{"windowed_fees": [{"value": "0"}]}`, price, energy.FeeNotReadable},
		{`{"windowed_fees": [{"value": [0]}]}`, price, energy.FeeNotReadable},
		{`{"windowed_fees": [{"value": 0}, {"value": true}]}`, price, energy.FeeNotReadable},
		{`{"windowed_fees": [{"value": 0.1, "priceType": {"value": "other"}}]}`, price, energy.FeeNotReadable},
		{`{"windowed_fees": [{"value": 0.1, "timeBasedApplicability": {"fromMinute": "early"}}]}`, price, energy.FeeNotReadable},
		{`{"windowed_fees": [0]}`, price, energy.FeeNotReadable},
		{`{"windowed_fees": [null]}`, price, energy.FeeNotReadable},
		{`{"windowed_fees": [[{"value": 0}]]}`, price, energy.FeeNotReadable},
		{`{"windowed_fees": {"value": 1}}`, price, energy.FeeNotReadable},
		{`{"windowed_fees": {"value": 0}}`, price, energy.FeeNotReadable},
		{`{"windowed_fees": "none"}`, price, energy.FeeNotReadable},
		{`{"windowed_fees": 0}`, price, energy.FeeNotReadable},
		{`[]`, price, ""},
		{`"text"`, price, ""},
		{`{"device": 7}`, price, ""},
		// The other columns: no number, no time, a list with a gap.
		{`{}`, "price_per_kwh = 'NaN'", energy.NoPricePerKwh},
		{`{}`, "price_per_minute = 'NaN', price_per_session = 'NaN', price_tax_rate = 'NaN'", ""},
		{`{}`, "price_last_updated = 'infinity'", energy.PriceDateNotStated},
		{`{}`, "price_last_updated = '-infinity'", energy.PriceDateNotStated},
		{`{}`, "max_power_kw = 'NaN'", energy.ClassNotStated},
		{`{}`, "connector_types = array['iec62196T2COMBO', null]", ""},
		{`{}`, "price_currency = ''", energy.OtherCurrency},
		// Below zero, dated after now, and zero with and without its tax.
		{`{}`, "price_per_kwh = -0.1", energy.PriceNotPlausible},
		{`{}`, "price_last_updated = now() + interval '2 hours'", energy.PriceNotPlausible},
		{`{"windowed_fees": [{"value": 0}]}`, "price_per_kwh = 0, price_adhoc_zero = true, price_per_session = 0, price_tax_included = null", ""},
		{`{}`, "price_per_kwh = 0, price_adhoc_zero = true, price_tax_included = null", ""},
		{`{}`, "price_per_kwh = 0, price_adhoc_zero = true", ""},
		{`{"device": {"payment": "Kostenlos"}}`, "price_per_kwh = 0, price_tax_included = null", ""},
		{`{}`, "price_per_kwh = 0", energy.ZeroNotConfirmed},
		{`{}`, "price_per_kwh = 0, price_tax_included = null", energy.ZeroNotConfirmed},
		{`{}`, "price_per_kwh = 0, price_adhoc_zero = false", energy.ZeroNotConfirmed},
		{`{}`, "price_per_kwh = 0, price_adhoc_zero = false, price_tax_included = null", energy.ZeroNotConfirmed},
		{`{"device": {"payment": "Kreditkarte"}}`, "price_per_kwh = 0, price_adhoc_zero = true", energy.ZeroNotConfirmed},
		{`{}`, "price_per_kwh = 0, price_adhoc_zero = true, price_per_session = 1", energy.ZeroNotConfirmed},
		{`{}`, "price_per_kwh = 0, price_adhoc_zero = true, price_last_updated = null", energy.ZeroNotConfirmed},
		{`{}`, "price_per_kwh = 0, price_adhoc_zero = true, price_last_updated = 'infinity'", energy.ZeroNotConfirmed},
		{`{"windowed_fees": [{"value": "0"}]}`, "price_per_kwh = 0, price_adhoc_zero = true", energy.FeeNotReadable},
	}
	rows := indexSeed()
	for i, c := range cases {
		id := fmt.Sprintf("odd%02d", i)
		rows = append(rows, fmt.Sprintf(`insert into public.charging_sites (source_feed, site_id, name, operator, city, geom) values ('charge_alpha', '%[1]s', 'x', 'Volt GmbH', 'Ladestadt', st_setsrid(st_makepoint(-25, 71.02 + %[2]d * 0.0001), 4326)::geography)`, id, i),
			fmt.Sprintf(`insert into public.charging_points (source_feed, site_id, point_key, connector_types, max_power_kw, current_type, price_per_kwh, price_tax_included, price_currency, price_last_updated, extras, geom)
values ('charge_alpha', '%[1]s', '%[1]s', array['iec62196T2COMBO'], 50, 'dc', 0.5, true, 'EUR', now() - interval '1 day', '%[2]s'::jsonb, st_setsrid(st_makepoint(-25, 71.02), 4326)::geography)`, id, c.fees),
			fmt.Sprintf(`update public.charging_points set %s where point_key = '%s'`, c.set, id),
			fmt.Sprintf(`insert into public.energy_page_keys (kind, generation, ord, source_feed, item_id, slug, day) values ('charging', 981, %d, 'charge_alpha', '%s', 'lade-%s', 'gestern')`, 100+i, id, id))
	}
	// Places without a position are in no town and spoil none.
	rows = append(rows, `update public.charging_sites set geom = 'SRID=4326;POINT EMPTY'::geography where site_id = 'i4'`,
		`update public.fuel_stations set geom = 'SRID=4326;POINT EMPTY'::geography where id = 'ix-1'`,
		`update public.gazetteer_places set geom = 'SRID=4326;POINT EMPTY'::geography where admin_code = '`+indexOther+`'`)
	st, _ := private(t, rows...)
	var log bytes.Buffer
	st.WithLogger(slog.New(slog.NewTextHandler(&log, nil)))
	ctx, now := own(t), time.Now()
	x, _, err := st.EnergyIndex(ctx)
	if err != nil {
		t.Fatal(err)
	}
	town, err := x.Town(indexTown)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := x.Town(indexOther); !errors.Is(err, energy.ErrUnknownTown) {
		t.Errorf("a town without a position: %v", err)
	}
	in := energy.IndexArea{AGS: indexTown, At: town.At, Allows: func(string) bool { return true }}
	inIndex := map[string]energy.UnrankedReason{}
	for _, s := range x.Find(in, energy.Query{}, now) {
		inIndex[s.Records[0]] = s.Points[0].ReasonAt(x.Compare, now)
	}
	if len(x.StationsIn(in)) != 1 {
		t.Errorf("stations %+v", x.StationsIn(in))
	}
	var ids []string
	unread := 0
	for i, c := range cases {
		ids = append(ids, fmt.Sprintf("charge_alpha:odd%02d", i))
		if c.want == energy.FeeNotReadable {
			unread++
		}
	}
	sites, _, err := st.ChargingOf(ctx, ids, energy.Query{At: town.At, Access: energy.FilterPublic}, indexSources, now)
	if err != nil || len(sites) != len(cases) {
		t.Fatalf("answered %d of %d: %v", len(sites), len(cases), err)
	}
	inAnswer := map[string]energy.UnrankedReason{}
	for _, s := range sites {
		inAnswer[s.ID] = x.Compare.Rank(s.Points[0], now).Reason
	}
	for i, c := range cases {
		if a, b := inIndex[ids[i]], inAnswer[ids[i]]; a != c.want || b != c.want {
			t.Errorf("%s with %s: the index says %q, the answer %q, want %q", c.fees, c.set, a, b, c.want)
		}
	}
	if n := strings.Count(log.String(), "points="+strconv.Itoa(unread)); n != 1 || strings.Count(log.String(), "cannot be read") != 1 {
		t.Errorf("%d unread fees logged as: %s", unread, log.String())
	}
}
