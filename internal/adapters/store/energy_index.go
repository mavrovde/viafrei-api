package store

import (
	"context"
	"math"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/mavrovde/viafrei-api/internal/domain/access"
	"github.com/mavrovde/viafrei-api/internal/domain/energy"
	"github.com/mavrovde/viafrei-api/internal/domain/places"
)

// The reads the energy index (energy.Index) is made of, each of whole tables,
// off the request path: the Gemeinden, the charging site list with the open
// records of its places and their points, and the open filling stations. They
// take the rows of every source; an answer is filtered by the sources of its own
// key (IndexFamilies). No row can fail them: a place without a position is left
// out, and a value that is no number or no time is not published.
var (
	// indexTowns are the open Gemeinden with a key, at their points.
	indexTowns = named("api_index_towns", `
select g.admin_code, g.name, st_y(g.geom::geometry), st_x(g.geom::geometry)
from gazetteer_places g
where `+keyedGemeinde+` and not st_isempty(g.geom::geometry) and g.source_id = '`+places.KreisFamily+`'
order by g.admin_code`)

	// indexPages are the places of the newest charging site list, in its order,
	// each by the record its page stands for.
	indexPages = named("api_index_charging_pages", `
select k.source_feed, k.item_id, k.slug, k.day
from energy_page_key_heads h
join energy_page_keys k on k.kind = h.kind and k.generation = h.generation
where h.kind = 'charging'
order by k.ord`)

	// indexSites are the open public charging sites (chargingSiteRows).
	indexSites = named("api_index_charging_sites", `
select c.source_feed, c.origin_key, c.operator_name, c.city, st_y(c.geom::geometry), st_x(c.geom::geometry)
from `+chargingSiteRows+` c
where not st_isempty(c.geom::geometry)
order by c.source_feed, c.origin_key`)

	// indexPoints are the charge points a read may list, each with what it is
	// chosen, ordered and compared by, its terms at $1; its fees by time unless
	// each is a number of zero or less, which is no fee. The inner read is a fence (offset 0): what it makes
	// of a point's further facts is used more than once and made once.
	indexPoints = named("api_index_charging_points", `
select p.source_feed, p.raw_site, p.current_kind, p.power_max_kw::float8, p.connector_types, `+strings.ReplaceAll(termsHeld, "$8::timestamptz", "(select $1::timestamptz)")+`,
       p.per_kwh, p.per_minute, p.per_session, p.tax_included, p.tax_rate, p.currency, p.price_updated_at, p.fees
from (
  select p.source_feed, p.site_id raw_site, `+chargeCurrentKind+` current_kind, `+publishedNumber("p.max_power_kw")+`::numeric(7,2) power_max_kw, array_remove(p.connector_types, null) connector_types,
         charging_register_opening_hours(p.extras) opening_hours_kind, charging_register_payment_card(p.extras) payment_card,
         charging_register_free_of_charge(p.extras) free_of_charge, charging_register_parking(p.extras) parking_access,
         `+furtherFee+` further_fee, p.price_per_kwh, p.price_adhoc_zero, `+priceDated+` price_updated_at,
         `+publishedNumber("p.price_per_kwh")+`::float8 per_kwh, `+publishedNumber("p.price_per_minute")+`::float8 per_minute, `+publishedNumber("p.price_per_session")+`::float8 per_session,
         p.price_tax_included tax_included, `+publishedNumber("p.price_tax_rate")+`::float8 tax_rate, p.price_currency currency,
         case when jsonb_typeof(p.extras -> 'windowed_fees') <> 'array'
                or jsonb_path_exists(p.extras -> 'windowed_fees', 'strict $[*] ? ((@.value.type() == "number" && @.value <= 0) is unknown || !(@.value.type() == "number" && @.value <= 0))', '{}', true)
              then p.extras -> 'windowed_fees' end fees
  from charging_points p
  where p.deleted_at is null and p.site_id is not null and coalesce(p.confidentiality, 'noRestriction') = 'noRestriction' offset 0) p`, "timestamptz")

	// indexStations are the open filling stations.
	indexStations = named("api_index_fuel_stations", `
select f.id, coalesce(f.source_feed, f.source), f.city, st_y(f.geom::geometry), st_x(f.geom::geometry)
from fuel_stations f
where f.deleted_at is null and not st_isempty(f.geom::geometry)
order by f.id`)

	// indexFamilies are the families of $1 whose source rule gives their rows
	// to the key.
	indexFamilies = named("api_index_families", ruledFamilies("$1::text[]"), "text[]")
)

// IndexKeeper is how the energy index is kept (db.kept_index_*): read again every
// RefreshAt, up to Spread before it, bound by Timeout, answered until StaleFor
// (at least RefreshAt), and held within MaxBytes.
type IndexKeeper struct {
	RefreshAt, StaleFor, Timeout, Spread time.Duration
	MaxBytes                             int64
}

// WithIndexKeeper keeps the energy index (EnergyIndex): the sites, stations and
// prices in it change with the sources' own reads, while whether a point is free
// is never in it. It is never dropped as idle, since without it a town cannot be
// answered, and its room is its own: what the other keepers hold never takes the
// place of its next read, nor it theirs. It shares WithKeeper's slots; call it
// after WithKeeper. A no-op without WithKeeper or with RefreshAt 0: the index is
// then read on the request.
func (s *Store) WithIndexKeeper(k IndexKeeper) *Store {
	if s.nowKept == nil || k.RefreshAt <= 0 {
		return s
	}
	set := s.nowKept.set
	set.refreshAt, set.staleFor, set.idle, set.timeout, set.spread = k.RefreshAt, max(k.StaleFor, k.RefreshAt), math.MaxInt64, k.Timeout, k.Spread
	set.room = newKeptRoom(1, k.MaxBytes, 100, 1).share()
	s.indexKept = newKept[keptValue[*energy.Index]]("energy_index", set, s.nowFn, s.log)
	return s
}

// EnergyIndex is every charging place and open filling station with its town,
// and when it was read: with WithIndexKeeper the kept read's, and
// energy.ErrIndexNotComputed until there was one; without it read now. It holds
// the rows of every source: what of it a key may be answered from is
// IndexFamilies'.
func (s *Store) EnergyIndex(ctx context.Context) (*energy.Index, time.Time, error) {
	read := func(ctx context.Context) (keptValue[*energy.Index], error) {
		now := s.nowFn()
		x, err := s.readEnergyIndex(access.WithAudience(ctx, access.AudienceOwn), now)
		return keptValue[*energy.Index]{at: now, v: x}, err
	}
	if s.indexKept == nil {
		r, err := read(ctx)
		return r.v, r.at, err
	}
	r, at, ok := s.indexKept.lookup("all", read, false)
	if !ok {
		return nil, time.Time{}, energy.ErrIndexNotComputed
	}
	return r.v, at, nil
}

// IndexFamilies are those of families whose rows of the index the key of ctx
// may be answered from.
func (s *Store) IndexFamilies(ctx context.Context, families []string) ([]string, error) {
	return ReadValue(ctx, s, func(ctx context.Context, tx pgx.Tx) (out []string, err error) {
		return out, runRow(ctx, tx, indexFamilies, families).Scan(&out)
	})
}

// recordKey names a charging record: its source and the source's own id.
type recordKey struct{ feed, id string }

// coordKey is where a source has its records of one place.
type coordKey struct {
	feed     string
	lat, lon float64
}

// indexRecord is an open charging record of the index.
type indexRecord struct {
	operator, city *string
	at             coordKey
	points         []energy.IndexPoints
}

// readEnergyIndex reads the index at now, in one snapshot.
func (s *Store) readEnergyIndex(ctx context.Context, now time.Time) (*energy.Index, error) {
	return ReadValue(ctx, s, func(ctx context.Context, tx pgx.Tx) (*energy.Index, error) {
		var towns []energy.IndexTown
		var t energy.IndexTown
		rows, _ := run(ctx, tx, indexTowns)
		if _, err := pgx.ForEachRow(rows, []any{&t.AGS, &t.Name, &t.At.Lat, &t.At.Lon}, func() error {
			towns = append(towns, t)
			return nil
		}); err != nil {
			return nil, err
		}
		b := energy.NewIndex(towns, s.reach.Compare)
		if err := s.indexCharging(ctx, tx, b, now); err != nil {
			return nil, err
		}
		var (
			v    energy.IndexStation
			city *string
		)
		rows, _ = run(ctx, tx, indexStations)
		_, err := pgx.ForEachRow(rows, []any{&v.ID, &v.Family, &city, &v.At.Lat, &v.At.Lon}, func() error {
			b.AddStation(v, city)
			city = nil
			return nil
		})
		return b.Index(), err
	})
}

// indexCharging adds the charging places to b: those of the site list whose
// record is still open, each with every open record of its source at its
// coordinate, as its page folds them.
func (s *Store) indexCharging(ctx context.Context, tx pgx.Tx, b *energy.IndexBuilder, now time.Time) error {
	records := map[recordKey]*indexRecord{}
	at := map[coordKey][]recordKey{}
	var (
		key recordKey
		rec indexRecord
	)
	rows, _ := run(ctx, tx, indexSites)
	if _, err := pgx.ForEachRow(rows, []any{&key.feed, &key.id, &rec.operator, &rec.city, &rec.at.lat, &rec.at.lon}, func() error {
		rec.at.feed = key.feed
		r := rec
		records[key] = &r
		at[r.at] = append(at[r.at], key)
		rec = indexRecord{}
		return nil
	}); err != nil {
		return err
	}
	if err := s.indexPointsInto(ctx, tx, records, now); err != nil {
		return err
	}
	var (
		page recordKey
		slug string
		day  *string
	)
	rows, _ = run(ctx, tx, indexPages)
	_, err := pgx.ForEachRow(rows, []any{&page.feed, &page.id, &slug, &day}, func() error {
		if lead := records[page]; lead != nil {
			b.AddSite(indexSite(page, slug, day, records, at[lead.at]), townNamed(lead, records, at[lead.at]))
		}
		day = nil
		return nil
	})
	return err
}

// indexSite is the place page stands for, of the records there.
func indexSite(page recordKey, slug string, day *string, records map[recordKey]*indexRecord, there []recordKey) energy.IndexSite {
	lead := records[page]
	v := energy.IndexSite{Family: page.feed, Slug: slug, OperatorKey: energy.NoOperatorKey, Records: []string{page.feed + ":" + page.id}}
	v.At.Lat, v.At.Lon = lead.at.lat, lead.at.lon
	if day != nil {
		v.Day, _ = time.Parse(time.DateOnly, *day) // the zero time, unknown, for one that is no day
	}
	if lead.operator != nil {
		if k, ok := energy.OperatorKey(*lead.operator); ok {
			v.OperatorKey = k
		}
	}
	v.Points = append(v.Points, lead.points...)
	for _, k := range there {
		if k == page {
			continue
		}
		v.Records = append(v.Records, k.feed+":"+k.id)
		for _, p := range records[k].points {
			v.Points = energy.AddIndexPoints(v.Points, p)
		}
	}
	return v
}

// townNamed is the town the address of a place names: its page's record's, else
// the first that one of its other records names.
func townNamed(lead *indexRecord, records map[recordKey]*indexRecord, there []recordKey) *string {
	city := lead.city
	for _, k := range there {
		if city != nil && strings.TrimSpace(*city) != "" {
			break
		}
		city = records[k].city
	}
	return city
}

// indexPointsInto adds the points read at now to their records. A point with a
// fee that cannot be read is kept with that reason; how many there are is
// logged.
func (s *Store) indexPointsInto(ctx context.Context, tx pgx.Tx, records map[recordKey]*indexRecord, now time.Time) error {
	var (
		key     recordKey
		current *string
		point   energy.ChargePoint
		prices  energy.PublishedPrices
		fees    []byte
		unread  int
	)
	rows, _ := run(ctx, tx, indexPoints, now)
	_, err := pgx.ForEachRow(rows, []any{&key.feed, &key.id, &current, &point.MaxPowerKw, &point.ConnectorTypes, &point.Terms,
		&prices.PerKwh, &prices.PerMinute, &prices.PerSession, &prices.TaxIncluded, &prices.TaxRate, &prices.Currency, &prices.UpdatedAt, &fees}, func() error {
		if r := records[key]; r != nil {
			if fees != nil {
				prices.Fees = energy.FeesOf(fees)
			}
			point.Current, point.Prices = energy.MapCurrent(current), energy.PricesOf(&prices)
			if point.Prices != nil && point.Prices.FeesUnread {
				unread++
			}
			r.points = energy.AddIndexPoints(r.points, energy.IndexPointsOf(point, 1, s.reach.Compare, now))
		}
		current, point, prices, fees = nil, energy.ChargePoint{}, energy.PublishedPrices{}, nil
		return nil
	})
	if unread > 0 {
		s.log.WarnContext(ctx, "energy index: points with a fee by time that cannot be read, their prices are not compared", "points", unread)
	}
	return err
}
