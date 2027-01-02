package store

import (
	"cmp"
	"context"
	"maps"
	"math"
	"slices"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/mavrovde/viafrei-api/internal/domain/access"
	"github.com/mavrovde/viafrei-api/internal/domain/energy"
	"github.com/mavrovde/viafrei-api/internal/domain/geo"
	"github.com/mavrovde/viafrei-api/internal/domain/places"
)

// The reads the energy index (energy.Index) is made of, off the request path:
// the Gemeinden, the charging site list, the open records of its places and
// their points, a source at a time, and the open filling stations. They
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
	// each by the record its page stands for, with how many there are.
	indexPages = named("api_index_charging_pages", `
select k.source_feed, k.item_id, k.slug, k.day, h.total::bigint
from energy_page_key_heads h
join energy_page_keys k on k.kind = h.kind and k.generation = h.generation
where h.kind = 'charging'
order by k.ord`)

	// indexSites are the open public charging sites (chargingSiteRows) of the
	// source $1.
	indexSites = named("api_index_charging_sites", `
select c.origin_key, c.operator_name, c.city, st_y(c.geom::geometry), st_x(c.geom::geometry)
from `+chargingSiteRows+` c
where c.source_feed = $1::text and not st_isempty(c.geom::geometry)
order by c.origin_key`, "text")

	// indexPoints are the charge points of the source $2 a read may list, each with what it is
	// chosen, ordered and compared by, its terms at $1; its fees by time unless
	// each is a number of zero or less, which is no fee. The inner read is a fence (offset 0): what it makes
	// of a point's further facts is used more than once and made once.
	indexPoints = named("api_index_charging_points", `
select p.raw_site, p.current_kind, p.power_max_kw::float8, p.connector_types, `+strings.ReplaceAll(termsHeld, "$8::timestamptz", "(select $1::timestamptz)")+`,
       p.per_kwh, p.per_minute, p.per_session, p.tax_included, p.tax_rate, p.currency, p.price_updated_at, p.fees
from (
  select p.site_id raw_site, `+chargeCurrentKind+` current_kind, `+publishedNumber("p.max_power_kw")+`::numeric(7,2) power_max_kw, array_remove(p.connector_types, null) connector_types,
         charging_register_opening_hours(p.extras) opening_hours_kind, charging_register_payment_card(p.extras) payment_card,
         charging_register_free_of_charge(p.extras) free_of_charge, charging_register_parking(p.extras) parking_access,
         `+furtherFee+` further_fee, p.price_per_kwh, p.price_adhoc_zero, `+priceDated+` price_updated_at,
         `+publishedNumber("p.price_per_kwh")+`::float8 per_kwh, `+publishedNumber("p.price_per_minute")+`::float8 per_minute, `+publishedNumber("p.price_per_session")+`::float8 per_session,
         p.price_tax_included tax_included, `+publishedNumber("p.price_tax_rate")+`::float8 tax_rate, p.price_currency currency,
         case when jsonb_typeof(p.extras -> 'windowed_fees') <> 'array'
                or jsonb_path_exists(p.extras -> 'windowed_fees', 'strict $[*] ? ((@.value.type() == "number" && @.value <= 0) is unknown || !(@.value.type() == "number" && @.value <= 0))', '{}', true)
              then p.extras -> 'windowed_fees' end fees
  from charging_points p
  where p.source_feed = $2::text and p.deleted_at is null and p.site_id is not null and coalesce(p.confidentiality, 'noRestriction') = 'noRestriction' offset 0) p`, "timestamptz", "text")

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

// indexRecord is an open charging record of one source.
type indexRecord struct {
	id, operatorKey string
	city            *string
	at              geo.Point
	points          []energy.IndexPoints
}

// indexSource is the open records of one source, in the order of their ids,
// while the index is made of them.
type indexSource struct {
	records []indexRecord
	// byID is where a record is in records, byPlace the records in the order of
	// their coordinates.
	byID    map[string]int32
	byPlace []int32
}

// comparePlaces orders positions.
func comparePlaces(a, b geo.Point) int {
	return cmp.Or(cmp.Compare(a.Lat, b.Lat), cmp.Compare(a.Lon, b.Lon))
}

// newIndexSource is a source of the records given, in the order of their ids.
func newIndexSource(records []indexRecord) *indexSource {
	f := &indexSource{records: records, byID: make(map[string]int32, len(records)), byPlace: make([]int32, len(records))}
	for i := range records {
		n := int32(i)
		f.byID[records[i].id], f.byPlace[i] = n, n
	}
	slices.SortStableFunc(f.byPlace, func(a, b int32) int { return comparePlaces(records[a].at, records[b].at) })
	return f
}

// there are the records at the position at.
func (f *indexSource) there(at geo.Point) []int32 {
	from, _ := slices.BinarySearchFunc(f.byPlace, at, func(n int32, at geo.Point) int { return comparePlaces(f.records[n].at, at) })
	to := from
	for to < len(f.byPlace) && f.records[f.byPlace[to]].at == at {
		to++
	}
	return f.byPlace[from:to]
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
// coordinate, as its page folds them. The records and points are read and put
// together a source at a time, so that what is held beside the index is never
// more than one source's.
func (s *Store) indexCharging(ctx context.Context, tx pgx.Tx, b *energy.IndexBuilder, now time.Time) error {
	var (
		sites          []energy.IndexSite
		of             = map[string][]int32{}
		feed, id, slug string
		day            *string
		total, unread  int
		names          = texts{}
	)
	rows, _ := run(ctx, tx, indexPages)
	if _, err := pgx.ForEachRow(rows, []any{&feed, &id, &slug, &day, &total}, func() error {
		if sites == nil {
			sites = make([]energy.IndexSite, 0, min(total, 1<<20)) // as many as the list says it has, within reason
		}
		v := energy.IndexSite{Family: names.of(feed), Slug: slug, Records: []string{energy.SiteRef(feed, id)}}
		if day != nil {
			v.Day, _ = time.Parse(time.DateOnly, *day) // the zero time, unknown, for one that is no day
		}
		of[v.Family] = append(of[v.Family], int32(len(sites))) //nolint:gosec // some hundred thousand sites
		sites = append(sites, v)
		day = nil
		return nil
	}); err != nil {
		return err
	}
	cities := make([]*string, len(sites))
	for _, feed := range slices.Sorted(maps.Keys(of)) {
		f, n, err := s.indexSourceOf(ctx, tx, feed, names, now)
		if err != nil {
			return err
		}
		unread += n
		for _, i := range of[feed] {
			cities[i] = f.place(&sites[i])
		}
	}
	b.AddSites(sites, cities)
	if unread > 0 {
		s.log.WarnContext(ctx, "energy index: points with a fee by time that cannot be read, their prices are not compared", "points", unread)
	}
	return nil
}

// texts holds each text once: a source names an operator or a town for many of
// its records.
type texts map[string]*string

// of is text, held once.
func (t texts) of(text string) string { return *t.at(text) }

// at is where text is held once.
func (t texts) at(text string) *string {
	p := t[text]
	if p == nil {
		text = strings.Clone(text) // not the longer text it may be cut from
		p = &text
		t[text] = p
	}
	return p
}

// place completes v, whose first record its page stands for, by the records of
// its source at its position, and is the town its address names: that record's,
// else the first that another one names. A place whose record is no longer open
// has no records then.
func (f *indexSource) place(v *energy.IndexSite) *string {
	_, lead0, _ := strings.Cut(v.Records[0], ":")
	page, ok := f.byID[lead0]
	if !ok {
		v.Records = nil
		return nil
	}
	lead := &f.records[page]
	v.At, v.OperatorKey = lead.at, lead.operatorKey
	v.Points = slices.Clone(lead.points)
	city := lead.city
	for _, n := range f.there(lead.at) {
		if n == page {
			continue
		}
		r := &f.records[n]
		v.Records = append(v.Records, energy.SiteRef(v.Family, r.id))
		for _, p := range r.points {
			v.Points = energy.AddIndexPoints(v.Points, p)
		}
		if city == nil {
			city = r.city
		}
	}
	return city
}

// indexSourceOf reads the open records of the source feed with their points at
// now. A point with a fee that cannot be read is kept with that reason; unread
// is how many there are.
func (s *Store) indexSourceOf(ctx context.Context, tx pgx.Tx, feed string, names texts, now time.Time) (f *indexSource, unread int, err error) {
	var (
		records        []indexRecord
		rec            indexRecord
		operator, city *string
	)
	rows, _ := run(ctx, tx, indexSites, feed)
	if _, err := pgx.ForEachRow(rows, []any{&rec.id, &operator, &city, &rec.at.Lat, &rec.at.Lon}, func() error {
		rec.operatorKey = energy.NoOperatorKey
		if operator != nil {
			if k, ok := energy.OperatorKey(*operator); ok {
				rec.operatorKey = names.of(k)
			}
		}
		if city != nil && strings.TrimSpace(*city) != "" {
			rec.city = names.at(*city)
		}
		records = append(records, rec)
		operator, city, rec = nil, nil, indexRecord{}
		return nil
	}); err != nil {
		return nil, 0, err
	}
	f = newIndexSource(records)
	var (
		site    pgtype.DriverBytes
		current *string
		point   energy.ChargePoint
		prices  energy.PublishedPrices
		fees    []byte
	)
	rows, _ = run(ctx, tx, indexPoints, now, feed)
	_, err = pgx.ForEachRow(rows, []any{&site, &current, &point.MaxPowerKw, &point.ConnectorTypes, &point.Terms,
		&prices.PerKwh, &prices.PerMinute, &prices.PerSession, &prices.TaxIncluded, &prices.TaxRate, &prices.Currency, &prices.UpdatedAt, &fees}, func() error {
		if n, ok := f.byID[string(site)]; ok {
			if fees != nil {
				prices.Fees = energy.FeesOf(fees)
			}
			point.Current, point.Prices = energy.MapCurrent(current), energy.PricesOf(&prices)
			if point.Prices != nil && point.Prices.FeesUnread {
				unread++
			}
			r := &f.records[n]
			r.points = energy.AddIndexPoints(r.points, energy.IndexPointsOf(point, 1, s.reach.Compare, now))
		}
		current, point, prices, fees = nil, energy.ChargePoint{}, energy.PublishedPrices{}, nil
		return nil
	})
	return f, unread, err
}
