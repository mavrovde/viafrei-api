package store

import (
	"cmp"
	"context"
	"slices"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/mavrovde/viafrei-api/internal/domain/catalogue"
	"github.com/mavrovde/viafrei-api/internal/domain/geo"
	"github.com/mavrovde/viafrei-api/internal/domain/germany"
	"github.com/mavrovde/viafrei-api/internal/domain/transit"
)

// The catalogue's reads: the pages of one kind, as the site's sitemaps and
// its counts list them, each statement on the platform's tables.

// catalogueStations are the station pages (the platform's station index):
// every open register row ($1 its families) with a page slug, by its
// current slug (the newest assigned), with the instant its record last
// changed, the register's name, town and category the site's search
// finds it by, and its Land and municipality key the station index groups
// it by. A timetable station whose page exists only because an
// underground OpenStreetMap station decided it is listed only when $1
// holds that match's family. One row with the total and no page when the
// page $2, $3 asks lies past the end.
//
//nolint:misspell // materialized is the SQL keyword
var catalogueStations = namedOpaque("api_catalogue_stations", `
with s as materialized (
  select g.slug, s.updated_at, s.source_id, s.name, s.city, s.category::int category, s.federal_state, s.municipality_code,
         (s.source_id = 'delfi_static' and s.ifopt is not null
          and exists (select 1 from station_metro_osm m where m.dhid = s.ifopt and m.decisive)) osm
  from db_stations s
  join lateral (select g.slug from station_slugs g where g.station_no = s.station_no order by g.assigned_at desc, g.slug limit 1) g on true
  where s.closed_at is null and s.source_id = any((`+ruledFamilies("$1::text[]")+`)::text[])),
k as materialized (select s.slug, s.updated_at, s.source_id, s.osm, s.name, s.city, s.category, s.federal_state, s.municipality_code from s where not s.osm or 'osm_underground_stations' = any((`+ruledFamilies("$1::text[]")+`)::text[])),
p as (select k.slug, k.updated_at, k.source_id, k.osm, k.name, k.city, k.category, k.federal_state, k.municipality_code from k order by k.slug collate "C" limit $2::int4 offset $3::int4)
select t.n, p.slug, p.updated_at, p.source_id, coalesce(p.osm, false), p.name, p.city, p.category, p.federal_state, p.municipality_code
from (select count(*)::int n from k) t
left join p on true
order by p.slug collate "C"`, "text[]", "integer", "integer")

// cataloguePlaces are the place pages: the open Gemeinden of the BKG
// gazetteer with at least $4 people (one of unknown population counts as 0),
// the $5 largest (the site's place index: the 3,000 largest of 10,000 people;
// null lists every one), each by its stored page slug with its municipality
// key and the gazetteer's name, which the place's own page shows (placeByID),
// the largest first, when $1 holds the gazetteer's family. A Gemeinde
// without a stored slug has no page.
//
//nolint:misspell // materialized is the SQL keyword
var cataloguePlaces = namedOpaque("api_catalogue_places", `
with g as materialized (
  select g.admin_code, g.name, g.population
  from gazetteer_places g
  where `+keyedGemeinde+` and g.geom is not null and coalesce(g.population, 0) >= $4::int4 and 'bkg_gvisys' = any((`+ruledFamilies("$1::text[]")+`)::text[])
  order by g.population desc nulls last, g.admin_code
  limit $5::int4),
k as materialized (select s.slug, g.admin_code, g.name, row_number() over (order by g.population desc nulls last, g.admin_code) o from g join place_slugs s on s.ags = g.admin_code),
p as (select k.slug, k.admin_code, k.name, k.o from k order by k.o limit $2::int4 offset $3::int4)
select t.n, p.slug, p.admin_code, p.name
from (select count(*)::int n from k) t
left join p on true
order by p.o`, "text[]", "integer", "integer", "integer", "integer")

// catalogueCharging are the charging pages: the newest generation of the
// platform's charging page list (a place once, in its key order), of the
// families $1, with the day each site's data last changed; the total is the
// list's count of those families. Only the list's charging rows are read.
//
//nolint:misspell // materialized is the SQL keyword
var catalogueCharging = namedOpaque("api_catalogue_charging", `
with h as materialized (select h.generation, h.feed_counts from energy_page_key_heads h where h.kind = 'charging')
select (select coalesce(sum(x.value::int), 0)::int from h cross join jsonb_each_text(h.feed_counts) x where x.key = any((`+ruledFamilies("$1::text[]")+`)::text[])),
       p.slug, p.day, p.source_feed
from (select 1) one
left join lateral (
  select k.slug, k.day, k.source_feed, k.ord
  from h join energy_page_keys k on k.kind = 'charging' and k.generation = h.generation
  where k.source_feed = any((`+ruledFamilies("$1::text[]")+`)::text[])
  order by k.ord
  limit $2::int4 offset $3::int4) p on true
order by p.ord`, "text[]", "integer", "integer")

// catalogueFuel are the fuel pages: every open filling station with a
// point, of the families $1, that holds a page slug (a station's slug is
// keyed by its id alone, of no source: the fuel page's own read), by slug,
// with the instant its record last changed and its family. One row with
// the total and no page when the page $2, $3 asks lies past the end.
//
//nolint:misspell // materialized is the SQL keyword
var catalogueFuel = namedOpaque("api_catalogue_fuel", `
with k as materialized (
  select e.slug, f.updated_at, coalesce(f.source_feed, f.source) family
  from fuel_stations f
  join energy_page_slugs e on e.kind = 'fuel' and e.source_feed = '' and e.item_id = f.id
  where f.deleted_at is null and f.geom is not null
    and coalesce(f.source_feed, f.source) = any((`+ruledFamilies("$1::text[]")+`)::text[])),
p as (select k.slug, k.updated_at, k.family from k order by k.slug collate "C" limit $2::int4 offset $3::int4)
select t.n, p.slug, p.updated_at, p.family
from (select count(*)::int n from k) t
left join p on true
order by p.slug collate "C"`, "text[]", "integer", "integer")

// catalogueStopStations are the stops around every station page: each
// open station of the families $1 with a page slug and a point (the
// station catalogue's; one whose page exists only because an underground
// OpenStreetMap station decided it only when $1 holds that match's
// family), by slug, with its name and point, its record's instant and family,
// its own DHID and, for each mode of $3 in order, the $4
// nearest stop families of the families $1 serving it within $2 metres of
// its point, each with its family: stopStations' read of one station's
// stops around, asked of every station page at once. A station with no
// stop family around it has no row.
//
// It is set-based (review, prod 2026-12-21: a lateral nearest read per
// station and mode took 15.4 s for 46,240 rows, past db.kept_timeout): the
// stations are read once in s, the stops around come from one
// spatial join ranked per station and mode (nearest first, then the
// family's key, gtfs_feed_key and root_id: the stops near's rule, #338, so
// an exact tie, two timetables' copies of a stop too, is taken as the
// station page takes it), and the timetables of the families are one key
// array, so the join probes each station once (prod, 2026-12-21: 46,240
// rows in 5.5 to 6.9 s, kept off the request path, db.kept_stops_*).
//
//nolint:misspell // materialized is the SQL keyword
var catalogueStopStations = namedOpaque("api_catalogue_stop_stations", `
with fam as materialized (select (`+ruledFamilies("$1::text[]")+`)::text[] f),
fk as materialized (select array(select f.gtfs_feed_key from feeds f cross join fam where f.source_feed = any(fam.f)) k),
s as materialized (
  select s.station_no, g.slug, s.name, s.geom, s.source_id, s.updated_at,
         case when s.ifopt is not null then array[s.ifopt] else '{}' end own
  from db_stations s
  cross join fam
  join lateral (select g.slug from station_slugs g where g.station_no = s.station_no order by g.assigned_at desc, g.slug limit 1) g on true
  where s.closed_at is null and s.geom is not null and s.source_id = any(fam.f)
    and (not (s.source_id = 'delfi_static' and s.ifopt is not null
              and exists (select 1 from station_metro_osm m where m.dhid = s.ifopt and m.decisive))
         or 'osm_underground_stations' = any(fam.f))),
near as materialized (
  select n.station_no, m.mord, t.root_id, t.name, t.modes, t.stop_ids, t.geom, st_distance(t.geom, n.geom) metres, t.gtfs_feed_key,
         row_number() over (partition by n.station_no, m.mord order by t.geom <-> n.geom, t.gtfs_feed_key, t.root_id) rn
  from s n
  cross join fk
  join transit_stop_modes t on st_dwithin(t.geom, n.geom, (select $2::float8)) and t.gtfs_feed_key = any(fk.k)
  join unnest((select $3::text[])) with ordinality m(mode, mord) on t.modes @> array[m.mode])
select n.slug, n.name, st_y(n.geom::geometry), st_x(n.geom::geometry), n.updated_at, n.source_id, n.own,
       r.root_id, r.name, coalesce(r.modes, '{}'), coalesce(r.stop_ids, '{}'), r.metres, st_y(r.geom::geometry), st_x(r.geom::geometry), f.source_feed
from s n
join near r on r.station_no = n.station_no and r.rn <= (select $4::int)
join feeds f on f.gtfs_feed_key = r.gtfs_feed_key
order by n.slug collate "C", r.mord, r.metres, r.gtfs_feed_key, r.root_id`, "text[]", "float8", "text[]", "int")

// catalogueRoads are, per road key and family of $1, whether a situation is
// active at $2 (open, in force, and its family checked within $4 of its
// cadences), the newest end of an ended one and the newest first sighting
// up to $2, over the publishable situations open or ended in the last $3
// days: the inputs of the road page rule (catalogue.RoadIndexable). The last
// column is the next instant after $2 at which the clock alone changes one
// of those inputs: an open situation's next valid_windows boundary, its
// stated start or end still ahead, or its family's check turning older than
// $4 of its cadences (a paused family's never turns).
//
//nolint:misspell // materialized is the SQL keyword
var catalogueRoads = named("api_catalogue_roads", `
with fresh as materialized (
  select f.feed_key, f.checked_at + make_interval(secs => $4::float8 * f.cadence_s) until
  from feed_checks f
  where f.feed_key = any((`+ruledFamilies("$1::text[]")+`)::text[]) and not coalesce(f.paused, false))
select road_ref_key(e.road_number), e.feed_key,
       coalesce(bool_or(e.closed_at is null
               and e.feed_key = any(array(
                 select f.feed_key from feed_checks f
                 where f.feed_key = any((`+ruledFamilies("$1::text[]")+`)::text[])
                   and (f.checked_at >= $2::timestamptz - make_interval(secs => $4::float8 * f.cadence_s) or (f.paused and f.checked_at is not null))))
               and `+roadPageInForce+`), false),
       max(case when e.closed_at is not null then least(e.closed_at, coalesce(e.overall_end, e.closed_at))
                when e.overall_end is not null and e.overall_end <= $2::timestamptz then e.overall_end end),
       max(e.first_seen_at) filter (where e.first_seen_at <= $2::timestamptz),
       least(min(least(case when e.overall_start > $2::timestamptz then e.overall_start end,
                       case when e.overall_end > $2::timestamptz then e.overall_end end,
                       (select min(b.at) from unnest(e.valid_windows) w(r), lateral (values (lower(w.r)), (upper(w.r))) b(at)
                        where b.at > $2::timestamptz)))
               filter (where e.closed_at is null),
             min(r.until) filter (where e.closed_at is null and r.until > $2::timestamptz))
from road_events e
left join fresh r on r.feed_key = e.feed_key
where e.deleted_at is null and e.road_number is not null
  and `+messagesGiven("e", "$1::text[]")+`
  and (e.closed_at is null or e.closed_at >= $2::timestamptz - make_interval(days => $3::int4))
  and (e.overall_end is null or e.overall_end >= $2::timestamptz - make_interval(days => $3::int4))
group by 1, 2`, "text[]", "timestamptz", "int4", "float8")

// roadPageInForce is the platform's rule of a situation in force at $2,
// which reads the payload's validity to decide it; it never answers it.
const roadPageInForce = `road_event_in_force(e.overall_start, e.overall_end, e.payload, e.valid_windows, $2::timestamptz)`

// catalogueStatesTick is the newest motorway summary's tick, when $1 holds
// the road operator's family: the instant the Land pages' traffic last
// changed. Once the operator's messages are kept as they stand, the last sight
// of one counts too: the summary may be written no more.
var catalogueStatesTick = namedOpaque("api_catalogue_states_tick", `
select case when `+autobahnRuled+` then greatest((select max(s.tick) from motorway_summary s),
                (select max(r.last_seen_at) from road_events r
                  where `+operatorMoved+` and r.feed_key = 'autobahn' and r.closed_at is null and r.deleted_at is null)) end`, "text[]")

// roadFreshCadences is how many of its cadences a family may be unchecked
// and its situations still be active (the platform's freshness factor).
const roadFreshCadences = 3.0

// Catalogue reads one page of q.Kind's records of the families at now
// (features.Pages).
//
// With WithKeeper, the exits are answered from the kept read of the families
// while it holds one (keptExits, #357: the statement took 3.4 s cold against
// the request deadline), cut at now as a live read is.
func (s *Store) Catalogue(ctx context.Context, q catalogue.Query, families []string, now time.Time) (catalogue.Page, error) {
	if q.Kind == catalogue.Stops {
		read := func(ctx context.Context) ([]stopPage, error) {
			return ReadValue(ctx, s, func(ctx context.Context, tx pgx.Tx) ([]stopPage, error) {
				return catalogueStopPages(ctx, tx, families, s.stopCandidates)
			})
		}
		if all, ok := s.keptStops(ctx, families, read); ok {
			return catalogueStopsPage(all, q), nil
		}
		all, err := liveOnce(ctx, s, "catalogue_stops", familiesKey(families), read)
		if err != nil {
			return catalogue.Page{}, err
		}
		return catalogueStopsPage(all, q), nil
	}
	if q.Kind == catalogue.Exits {
		read := func(ctx context.Context, now time.Time) ([]catalogue.ExitRow, error) {
			return ReadValue(ctx, s, func(ctx context.Context, tx pgx.Tx) ([]catalogue.ExitRow, error) {
				return catalogueExitRows(ctx, tx, families, now)
			})
		}
		if rows, _, ok := s.keptExits(ctx, families, now, read); ok {
			return catalogueExitsPage(rows, q, now), nil
		}
		rows, err := liveOnce(ctx, s, "catalogue_exits", familiesKey(families), func(ctx context.Context) ([]catalogue.ExitRow, error) { return read(ctx, now) })
		if err != nil {
			return catalogue.Page{}, err
		}
		return catalogueExitsPage(rows, q, now), nil
	}
	return ReadValue(ctx, s, func(ctx context.Context, tx pgx.Tx) (catalogue.Page, error) {
		switch q.Kind {
		case catalogue.Stations:
			return catalogueStationsPage(ctx, tx, q, families)
		case catalogue.Places:
			return cataloguePlacesPage(ctx, tx, q, families)
		case catalogue.Charging:
			return catalogueChargingPage(ctx, tx, q, families)
		case catalogue.Roads:
			return catalogueRoadsPage(ctx, tx, q, families, now)
		case catalogue.States:
			return catalogueStatesPage(ctx, tx, q, families)
		case catalogue.Fuel:
			return catalogueFuelPage(ctx, tx, q, families)
		}
		return catalogue.Page{}, catalogue.ErrUnknownKind
	})
}

func catalogueStationsPage(ctx context.Context, tx pgx.Tx, q catalogue.Query, families []string) (catalogue.Page, error) {
	var (
		p      catalogue.Page
		slug   *string
		at     *time.Time
		family *string
		osm    bool
		name   *string
		town   *string
		cat    *int
		land   *string
		muni   *string
	)
	rows, _ := run(ctx, tx, catalogueStations, families, q.Limit, q.Offset)
	_, err := pgx.ForEachRow(rows, []any{&p.Total, &slug, &at, &family, &osm, &name, &town, &cat, &land, &muni}, func() error {
		if slug == nil {
			return nil
		}
		p.Items = append(p.Items, catalogue.Entry{Slug: *slug, LastModified: at, Name: name, Town: town, Category: cat, Land: land, Municipality: muni, Family: family, OSMDecided: osm})
		p.Families = append(p.Families, *family)
		if osm {
			p.Families = append(p.Families, transit.OSMStationsFamily)
		}
		return nil
	})
	return paged(p, q), err
}

func cataloguePlacesPage(ctx context.Context, tx pgx.Tx, q catalogue.Query, families []string) (catalogue.Page, error) {
	var (
		p                catalogue.Page
		slug, muni, name *string
		largest          *int
	)
	if q.PlacesLargest > 0 {
		largest = &q.PlacesLargest
	}
	rows, _ := run(ctx, tx, cataloguePlaces, families, q.Limit, q.Offset, q.MinPopulation, largest)
	_, err := pgx.ForEachRow(rows, []any{&p.Total, &slug, &muni, &name}, func() error {
		if slug != nil {
			p.Items = append(p.Items, catalogue.Entry{Slug: *slug, Name: name, Municipality: muni})
			p.Families = append(p.Families, "bkg_gvisys")
		}
		return nil
	})
	return paged(p, q), err
}

func catalogueChargingPage(ctx context.Context, tx pgx.Tx, q catalogue.Query, families []string) (catalogue.Page, error) {
	var (
		p                  catalogue.Page
		slug, day, feedKey *string
	)
	rows, _ := run(ctx, tx, catalogueCharging, families, q.Limit, q.Offset)
	_, err := pgx.ForEachRow(rows, []any{&p.Total, &slug, &day, &feedKey}, func() error {
		if slug == nil || feedKey == nil {
			return nil
		}
		e := catalogue.Entry{Slug: *slug}
		if day != nil {
			if d, err := time.Parse(time.DateOnly, *day); err == nil {
				e.LastModified = &d
			}
		}
		p.Items = append(p.Items, e)
		p.Families = append(p.Families, *feedKey)
		return nil
	})
	return paged(p, q), err
}

func catalogueRoadsPage(ctx context.Context, tx pgx.Tx, q catalogue.Query, families []string, now time.Time) (catalogue.Page, error) {
	var read []string
	for _, f := range families {
		if _, ok := catalogue.RoadPageLand(f); ok {
			read = append(read, f)
		}
	}
	type road struct {
		indexable, active bool
		lasting           bool
		ended             *time.Time
		stamp             time.Time
		families          []string
	}
	floor := now.AddDate(0, 0, -catalogue.RoadRecentDays)
	byID := map[string]*road{}
	var (
		key, family       string
		active            bool
		ended, seen, next *time.Time
		changes           time.Time
	)
	if len(read) == 0 && q.Lasting == nil {
		return catalogue.Page{Items: []catalogue.Entry{}}, nil
	}
	rows, _ := run(ctx, tx, catalogueRoads, read, now, catalogue.RoadRecentDays, roadFreshCadences)
	_, err := pgx.ForEachRow(rows, []any{&key, &family, &active, &ended, &seen, &next}, func() error {
		// Any road's next clock-only change may add or drop a page, listed
		// or not, so every row's counts.
		if next != nil && next.After(now) && (changes.IsZero() || next.Before(changes)) {
			changes = *next
		}
		land, _ := catalogue.RoadPageLand(family)
		id, ok := catalogue.RoadPageID(key, land)
		if !ok {
			return nil
		}
		r := byID[id]
		if r == nil {
			r = &road{}
			byID[id] = r
		}
		r.indexable = r.indexable || catalogue.RoadIndexable(active, ended, floor)
		r.active = r.active || active
		if ended != nil && (r.ended == nil || ended.After(*r.ended)) {
			e := *ended
			r.ended = &e
		}
		for _, t := range []*time.Time{seen, ended} {
			if t != nil && !t.After(now) && t.After(r.stamp) {
				r.stamp = *t
			}
		}
		r.families = append(r.families, family)
		key, family, ended, seen, next = "", "", nil, nil, nil
		return nil
	})
	if err != nil {
		return catalogue.Page{}, err
	}
	if q.Lasting != nil {
		for _, l := range *q.Lasting {
			r := byID[l.Slug]
			if r == nil {
				r = &road{}
				byID[l.Slug] = r
			}
			r.lasting = true
			r.families = append(r.families, l.Credits()...)
		}
	}
	var ids []string
	for id, r := range byID {
		if r.indexable || r.lasting {
			ids = append(ids, id)
		}
		// A page listed by an ended situation alone leaves the list when
		// that end is RoadRecentDays old.
		if r.indexable && !r.lasting && !r.active && r.ended != nil {
			if t := catalogue.RoadLeavesAt(*r.ended); changes.IsZero() || t.Before(changes) {
				changes = t
			}
		}
	}
	slices.Sort(ids)
	p := catalogue.Page{Total: len(ids), ChangesAt: changes}
	for _, id := range ids[min(q.Offset, len(ids)):min(q.Offset+q.Limit, len(ids))] {
		r := byID[id]
		e := catalogue.Entry{Slug: id}
		if q.Lasting != nil {
			e.Permanent = &r.lasting
		}
		if !r.stamp.IsZero() {
			at := r.stamp
			e.LastModified = &at
		}
		p.Items = append(p.Items, e)
		for _, f := range r.families {
			if slices.Contains(families, f) {
				p.Families = append(p.Families, f)
			}
		}
	}
	return paged(p, q), nil
}

func catalogueStatesPage(ctx context.Context, tx pgx.Tx, q catalogue.Query, families []string) (catalogue.Page, error) {
	var tick *time.Time
	if err := runRow(ctx, tx, catalogueStatesTick, families).Scan(&tick); err != nil {
		return catalogue.Page{}, err
	}
	all := germany.Laender
	p := catalogue.Page{Total: len(all)}
	for _, l := range all[min(q.Offset, len(all)):min(q.Offset+q.Limit, len(all))] {
		p.Items = append(p.Items, catalogue.Entry{Slug: l.Slug, Name: &l.Name, LastModified: tick})
	}
	if tick != nil {
		p.Families = []string{"autobahn"}
	}
	return paged(p, q), nil
}

func catalogueFuelPage(ctx context.Context, tx pgx.Tx, q catalogue.Query, families []string) (catalogue.Page, error) {
	var (
		p            catalogue.Page
		slug, family *string
		at           *time.Time
	)
	rows, _ := run(ctx, tx, catalogueFuel, families, q.Limit, q.Offset)
	_, err := pgx.ForEachRow(rows, []any{&p.Total, &slug, &at, &family}, func() error {
		if slug == nil || family == nil {
			return nil
		}
		p.Items = append(p.Items, catalogue.Entry{Slug: *slug, LastModified: at})
		p.Families = append(p.Families, *family)
		return nil
	})
	return paged(p, q), err
}

// stopStation is one station page's stops around it as catalogueStopStations
// reads them, with its record's instant and family (each stop family's
// own is its row's Family).
type stopStation struct {
	around transit.StationAround
	at     *time.Time
	family string
}

// stopPage is one stop page of the catalogue: its slug (<station>/<key>),
// its station record's instant, and the families its station and its stop
// family are read from.
type stopPage struct {
	slug     string
	at       *time.Time
	families []string
}

// catalogueStopPages reads the stop pages under every station page of the
// families (catalogueStopStations, candidates families a mode, picked by
// stopPages).
func catalogueStopPages(ctx context.Context, tx pgx.Tx, families []string, candidates int) ([]stopPage, error) {
	var (
		list                  []*stopStation
		slug, station, family string
		root, name            string
		rootFam               string // the stop family's family
		at                    *time.Time
		own, modes, stopIDs   []string
		metres, lat, lon      float64
		point                 geo.Point // the station's
	)
	rows, _ := run(ctx, tx, catalogueStopStations, families, float64(transit.StationAroundM), transit.StopModes, candidates)
	_, err := pgx.ForEachRow(rows, []any{&slug, &station, &point.Lat, &point.Lon, &at, &family, &own, &root, &name, &modes, &stopIDs, &metres, &lat, &lon, &rootFam}, func() error {
		if len(list) == 0 || list[len(list)-1].around.Slug != slug {
			list = append(list, &stopStation{around: transit.StationAround{Slug: slug, Name: station, At: point, Own: own}, at: at, family: family})
		}
		st := list[len(list)-1]
		st.around.Near = append(st.around.Near, transit.StopNear{Root: root, Name: name, Modes: modes, Metres: metres, At: geo.Point{Lat: lat, Lon: lon}, Family: rootFam, StopIDs: stopIDs})
		return nil
	})
	return stopPages(list), err
}

// catalogueStopsPage is the page q asks of the stop pages all.
func catalogueStopsPage(all []stopPage, q catalogue.Query) catalogue.Page {
	p := catalogue.Page{Total: len(all)}
	for _, e := range all[min(q.Offset, len(all)):min(q.Offset+q.Limit, len(all))] {
		p.Items = append(p.Items, catalogue.Entry{Slug: e.slug, LastModified: e.at})
		p.Families = append(p.Families, e.families...)
	}
	return paged(p, q)
}

// stationsBeside finds the stations of list that a stop around the station at
// a point may be nearer to: those at most besideLat degrees north or south.
func stationsBeside(list []*stopStation) func(geo.Point) []transit.StationAround {
	// a stop lies within StationAroundM of its station and a station names a
	// stop within StationLinkRadiusM; a degree of latitude is over 111 km
	const besideLat = float64(transit.StationAroundM+transit.StationLinkRadiusM) / 111_000
	all := make([]transit.StationAround, len(list))
	for i, st := range list {
		all[i] = st.around
	}
	slices.SortStableFunc(all, func(a, b transit.StationAround) int { return cmp.Compare(a.At.Lat, b.At.Lat) })
	from := func(lat float64) int {
		i, _ := slices.BinarySearchFunc(all, lat, func(s transit.StationAround, lat float64) int { return cmp.Compare(s.At.Lat, lat) })
		return i
	}
	return func(at geo.Point) []transit.StationAround {
		lo := from(at.Lat - besideLat)
		return all[lo:max(lo, from(at.Lat+besideLat))]
	}
}

// stopPages are the stop pages under the station pages list: each station's
// stops (transit.StationStops) whose key the site answers
// (transit.StopPageKey), by slug, each once, which owes the families of all
// its platforms.
func stopPages(list []*stopStation) []stopPage {
	var all []stopPage
	beside := stationsBeside(list)
	for _, st := range list {
		for _, f := range transit.StationStops(st.around, beside(st.around.At)) {
			key, ok := transit.StopPageKey(f.Root)
			if !ok {
				continue
			}
			fams := append([]string{st.family}, f.Families...)
			all = append(all, stopPage{slug: st.around.Slug + "/" + key, at: st.at, families: fams})
		}
	}
	slices.SortFunc(all, func(a, b stopPage) int { return strings.Compare(a.slug, b.slug) })
	once := all[:0]
	for _, p := range all {
		if n := len(once); n > 0 && once[n-1].slug == p.slug {
			once[n-1].families = append(once[n-1].families, p.families...)
			continue
		}
		once = append(once, p)
	}
	return once
}

// paged sets whether a page follows, the items never nil, and each family
// once, sorted.
func paged(p catalogue.Page, q catalogue.Query) catalogue.Page {
	if p.Items == nil {
		p.Items = []catalogue.Entry{}
	}
	p.HasMore = q.Offset+len(p.Items) < p.Total
	slices.Sort(p.Families)
	p.Families = slices.Compact(p.Families)
	return p
}
