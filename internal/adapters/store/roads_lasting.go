package store

import (
	"context"
	"encoding/json"
	"math"
	"slices"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/mavrovde/viafrei-api/internal/domain/access"
	"github.com/mavrovde/viafrei-api/internal/domain/catalogue"
)

// roadMotorwayNear is the condition of a named motorway junction m of the
// location-code list within metres of a point p.
func roadMotorwayNear(metres string) string { return roadMotorwayBy("m", "p", metres) }

// roadMotorwayBy is roadMotorwayNear for a junction j near a place at.
func roadMotorwayBy(j, at, metres string) string {
	return j + `.cid = 58 and ` + j + `.tabcd = 1 and ` + j + `.tcd = 1 and ` + j + `.stcd in (1, 2, 3) and ` + j + `.road_number ~ '^A[1-9][0-9]{0,2}$'
            and coalesce(btrim(` + j + `.name), '') <> '' and st_dwithin(` + j + `.geom, ` + at + `.geom, ` + metres + `::float8)`
}

// roadParkingAt is the condition of an open car park s of the families
// within metres of a point p, as the exit pages take one: no bicycle or
// sharing site, none its source keeps to itself.
func roadParkingAt(metres string) string {
	return `s.closed_at is null and s.deleted_at is null and coalesce(s.confidentiality, 'noRestriction') = 'noRestriction'
            and coalesce(s.name, '') !~* '(fahrrad|\mrad(park|station|garage|abstell)|\mbike|\mvelo\M|jelbi|sharing)'
            and s.source_feed = any(fam.f) and st_dwithin(s.geom, p.geom, ` + metres + `::float8)`
}

// roadChargingAt is the condition of an open public charging site s of the
// families within metres of a point p that is on the newest charging page
// list, where a place several sources name is once.
func roadChargingAt(metres string) string {
	return `s.closed_at is null and s.deleted_at is null and not s.access_private and coalesce(s.confidentiality, 'noRestriction') = 'noRestriction'
            and s.source_feed = any(fam.f) and st_dwithin(s.geom, p.geom, ` + metres + `::float8)
            and coalesce((select true from energy_page_keys k, energy_page_key_heads h
                           where h.kind = 'charging' and k.kind = 'charging' and k.generation = h.generation and k.source_feed = s.source_feed and k.item_id = s.site_id
                           limit 1), false)`
}

// roadPointsOf reads the points of the location-code list (junctions and
// landmarks with a position) on the roads the condition where keeps, of the
// families $1 the source rules leave: each with the Gemeinde whose centre is
// nearest within $3 metres and its page slug, and more: columns that read the
// point p, each after a comma.
//
//nolint:misspell // materialized is the SQL keyword
func roadPointsOf(where, more string) string {
	return `
with fam as materialized (select (` + ruledFamilies("$1::text[]") + `)::text[] f),
p as materialized (
  select t.lcd, coalesce(t.road_lcd, t.segment_lcd, 0) grp, t.pos_off_lcd nxt, upper(t.road_number) key, coalesce(btrim(t.name), '') name, t.tcd = 1 junction, t.geom
    from tmc_locations t
   where t.cid = 58 and t.tabcd = 1 and t.class = 'P' and t.tcd in (1, 3) and t.geom is not null and ` + where + `
     and (select '` + catalogue.ExitRegisterFamily + `' = any(fam.f) from fam))
select p.lcd, p.grp, p.nxt, p.key, p.name, p.junction, g.admin_code, g.name, (select s.slug from place_slugs s where s.ags = g.admin_code)` + more + `
  from p
  cross join fam
  left join lateral (
    select n.admin_code, n.name from gazetteer_places n
     where n.closed_at is null and n.source_id = '` + catalogue.GazetteerFamily + `' and n.kind = 'city' and n.geom is not null
       and '` + catalogue.GazetteerFamily + `' = any(fam.f) and st_dwithin(n.geom, p.geom, $3::float8)
     order by n.geom <-> p.geom limit 1) g on true
 order by p.grp, p.lcd`
}

// lastingRoadPoints are the points of every road of one kind ($2: the
// pattern of its numbers), by which its course decides whether it is lasting
// (catalogue.LastingRule).
var lastingRoadPoints = named("api_roads_lasting", roadPointsOf("t.road_number ~ $2::text", ""), "text[]", "text", "float8")

// roadFactPoints are the points of one road ($2: its number as the list
// writes it), each with the motorway junctions within $4 metres of it,
// nearest first. The number is read opaque, so a custom plan sees no more
// than the generic one and the statement keeps that.
var roadFactPoints = named("api_road_facts_points", roadPointsOf("t.road_number = any((select $2::text[])::text[])",
	`, (select jsonb_agg(jsonb_build_object('road', m.road_number, 'no', coalesce(m.junction_no, ''), 'name', btrim(m.name)) order by m.geom <-> p.geom, m.lcd)
           from tmc_locations m where `+roadMotorwayNear("$4")+`)`), "text[]", "text[]", "float8", "float8")

// roadMessagesOf reads the stored messages of the families $1 (the source
// rules' and the publishers' own say, as every read of them) on the roads the
// condition where keeps, open or ended, however long ago, by source, road,
// type and place: how many, the first and last sight, and the Gemeinde whose
// centre is nearest within $2 metres; more are columns that read the place m.
//
// The place is a point of the message's stored geometry, else the first point
// of the course its publication draws in ETRS89 / UTM metres (EPSG 25831 to
// 25833), which is not stored as a geometry.
//
//nolint:misspell // materialized is the SQL keyword
func roadMessagesOf(where, more string) string {
	return `
with e as materialized (
  select e.feed_key, road_ref_key(e.road_number) key, e.event_type, e.first_seen_at, e.last_seen_at,
         coalesce(st_pointonsurface(e.geom::geometry), (
           select st_transform(st_setsrid(st_makepoint(split_part(l.pos, ' ', 1)::float8, split_part(l.pos, ' ', 2)::float8), l.srid), 4326)
             from (select jsonb_path_query_first(e.payload, '$.**.gmlLineString[*].posList[*]."#text"') #>> '{}' pos,
                          substring(jsonb_path_query_first(e.payload, '$.**.gmlLineString[*].srsName[*]."#text"') #>> '{}' from '^EPSG:+(2583[1-3])$')::int srid) l
            where l.srid is not null and l.pos ~ '^[0-9]{1,7}([.][0-9]+)? [0-9]{1,8}([.][0-9]+)?( |$)')) at
    from road_events e
   where e.deleted_at is null and e.road_number is not null and ` + where + `
     and ` + messagesGiven("e", "$1::text[]") + `),
m as materialized (
  select e.feed_key, e.key, e.event_type, count(*) total, min(e.first_seen_at) first_at, max(e.last_seen_at) last_at,
         st_snaptogrid(e.at, 0.001)::geography geom
    from e group by e.feed_key, e.key, e.event_type, st_snaptogrid(e.at, 0.001))
select m.feed_key, m.key, m.event_type, m.total, m.first_at, m.last_at, g.admin_code, g.name, (select s.slug from place_slugs s where s.ags = g.admin_code), ` + more + `
  from m
  left join lateral (
    select n.admin_code, n.name from gazetteer_places n
     where n.closed_at is null and n.source_id = '` + catalogue.GazetteerFamily + `' and n.kind = 'city' and n.geom is not null
       and '` + catalogue.GazetteerFamily + `' = any((` + ruledFamilies("$1::text[]") + `)::text[]) and st_dwithin(n.geom, m.geom, $2::float8)
     order by n.geom <-> m.geom limit 1) g on true
 order by m.first_at, m.feed_key, m.event_type, g.admin_code, st_y(m.geom::geometry), st_x(m.geom::geometry)`
}

// roadMessagesAll are the messages of every road of one kind ($3: how its
// number starts), without what only a road's own read needs.
var roadMessagesAll = named("api_roads_messages", roadMessagesOf("e.road_number ~* $3::text", "null::jsonb, null::float8, null::float8"),
	"text[]", "float8", "text")

// roadMessagesOne are the messages of one road ($3, its road_ref_key), each
// with its place and the motorway junctions within $4 metres of that, nearest
// first.
var roadMessagesOne = named("api_road_facts_messages", roadMessagesOf("road_ref_key(e.road_number) = (select $3::text)",
	`(select jsonb_agg(jsonb_build_object('road', x.road_number, 'no', coalesce(x.junction_no, ''), 'name', btrim(x.name)) order by x.geom <-> m.geom, x.lcd)
           from tmc_locations x where '`+catalogue.ExitRegisterFamily+`' = any((`+ruledFamilies("$1::text[]")+`)::text[]) and `+roadMotorwayBy("x", "m", "$4")+`),
       st_y(m.geom::geometry), st_x(m.geom::geometry)`), "text[]", "float8", "text", "float8")

// roadFactObjects are the filling stations, charging sites and car parks of
// the families $1 within $3 metres of the points $2 of a road, or of the
// places ($5, $6: latitudes, longitudes) of the messages on it: of each kind
// how many there are, the families of all of them, and the $4 nearest, each
// with its page slug. Two sources' car parks of one name nearest the same
// point of the road are one, the nearer row of them. The arrays are read
// opaque, as roadFactPoints reads its numbers.
//
//nolint:misspell // materialized is the SQL keyword
var roadFactObjects = named("api_road_facts_objects", `
with fam as materialized (select (`+ruledFamilies("$1::text[]")+`)::text[] f),
p as materialized (select t.lcd, t.geom from tmc_locations t where t.cid = 58 and t.tabcd = 1 and t.lcd = any((select $2::int4[])::int4[]) and t.geom is not null
  union all
  select -n::int4, st_setsrid(st_makepoint(q.lon, q.lat), 4326)::geography from unnest((select $5::float8[]), (select $6::float8[])) with ordinality q(lat, lon, n)),
o as materialized (
  select 'fuel' kind, s.id::text id, coalesce(s.source_feed, s.source) family, min(st_distance(s.geom, p.geom)) metres
    from p cross join fam
    join fuel_stations s on s.deleted_at is null and coalesce(s.source_feed, s.source) = any(fam.f) and st_dwithin(s.geom, p.geom, $3::float8)
   group by 1, 2, 3
  union all
  select 'charging', s.site_id, s.source_feed, min(st_distance(s.geom, p.geom))
    from p cross join fam join charging_sites s on `+roadChargingAt("$3")+`
   group by 1, 2, 3
  union all
  (select distinct on (lower(btrim(coalesce(c.name, c.id))), c.at) 'parking', c.id, c.family, c.metres
     from (select s.id::text id, s.name, s.source_feed family, min(st_distance(s.geom, p.geom)) metres,
                  (array_agg(p.lcd order by st_distance(s.geom, p.geom), p.lcd))[1] at
             from p cross join fam join parking_facilities s on `+roadParkingAt("$3")+`
            group by s.id, s.name, s.source_feed) c
    order by lower(btrim(coalesce(c.name, c.id))), c.at, c.metres, c.family, c.id)),
n as materialized (
  select o.kind, o.id, o.family, o.metres, count(*) over (partition by o.kind) total, row_number() over (partition by o.kind order by o.metres, o.family, o.id) rn from o)
select n.kind, n.total, (select array_agg(distinct x.family order by x.family) from o x where x.kind = n.kind), n.family, n.metres,
       case n.kind when 'charging' then n.family || ':' || n.id when 'parking' then 'p:' || n.id else n.id end,
       coalesce(f.name, c.name, k.name), coalesce(f.brand, c.operator, k.operator), coalesce(f.city, c.city),
       (select e.slug from energy_page_slugs e where e.kind = n.kind and e.item_id = n.id and e.source_feed = case n.kind when 'charging' then n.family else '' end),
       st_y(g.g), st_x(g.g)
  from n
  left join fuel_stations f on n.kind = 'fuel' and f.id::text = n.id
  left join charging_sites c on n.kind = 'charging' and c.source_feed = n.family and c.site_id = n.id
  left join parking_facilities k on k.id = case n.kind when 'parking' then n.id::bigint end
 cross join lateral (select st_pointonsurface(coalesce(f.geom, c.geom, k.geom)::geometry) g) g
 where n.rn <= $4::int4
 order by n.kind, n.rn`, "text[]", "int4[]", "float8", "int4", "float8[]", "float8[]")

// roadFactKinds are whether any of the families $1 has filling stations, has
// charging sites and has car parks at all, wherever they are.
//
//nolint:misspell // materialized is the SQL keyword
var roadFactKinds = named("api_road_facts_kinds", `
with fam as materialized (select (`+ruledFamilies("$1::text[]")+`)::text[] f)
select exists (select from fuel_stations s cross join fam where coalesce(s.source_feed, s.source) = any(fam.f)),
       exists (select from charging_sites s cross join fam where s.source_feed = any(fam.f)),
       exists (select from parking_facilities s cross join fam where s.source_feed = any(fam.f))`, "text[]")

// lastingKinds are the kinds of road the list of the lasting roads is read
// in, each by the pattern of its numbers in the location-code list: a
// kind's read is bounded, where one of every road took longest.
var lastingKinds = []string{"B", "L", "S"}

// lastingPattern is the pattern of the numbers of a kind that name a road
// page (roadPageKey), in the list's own spelling (B96a).
func lastingPattern(kind string) string { return "^" + kind + "[1-9][0-9]{0,3}[A-Za-z]?$" }

// lastingPart is one kind's lasting roads and the families they were
// decided by.
type lastingPart struct {
	families string
	roads    []catalogue.LastingRoad
}

// WithRoadsKeeper reads the lasting roads (LastingRoads) again every
// refreshAt, each kind bound by timeout, and answers them until staleFor (at
// least refreshAt): they change with the road network and with the roads a
// message is first stored on. A read of fewer than leastPercent of the roads
// held does not replace them (lastingRead). They are never dropped as
// idle, since without them the road list cannot be answered. It shares
// WithKeeper's slots; call it after WithKeeper and before WithKeptRoom. A
// no-op without WithKeeper or with refreshAt 0.
func (s *Store) WithRoadsKeeper(refreshAt, staleFor, timeout time.Duration, leastPercent int) *Store {
	if s.nowKept == nil || refreshAt <= 0 {
		return s
	}
	set := s.nowKept.set
	set.refreshAt, set.staleFor, set.idle, set.timeout = refreshAt, max(staleFor, refreshAt), math.MaxInt64, timeout
	s.lastingLeast = leastPercent
	s.lastingKept = newKept[keptValue[lastingPart]]("lasting_roads", set, s.nowFn, s.log)
	return s
}

// LastingRoads are the road pages that hold something lasting
// (catalogue.LastingRule), by slug, decided by the families, whatever key
// asks: the rows any key may read. With WithRoadsKeeper they are the kept
// read's, and catalogue.ErrNotComputed until each kind was read once; without
// it they are read live. Other families than the kept read's are followed by
// the keeper's next step, and the kept roads answer until then.
func (s *Store) LastingRoads(ctx context.Context, families []string) ([]catalogue.LastingRoad, error) {
	if s.lastingKept == nil {
		out := []catalogue.LastingRoad{}
		for _, kind := range lastingKinds {
			part, err := s.lastingOf(ctx, kind, families)
			if err != nil {
				return nil, err
			}
			out = append(out, part.roads...)
		}
		return out, nil
	}
	families = slices.Clone(families)
	s.lastingBy.Store(&families)
	key, held, out := familiesKey(families), true, []catalogue.LastingRoad{}
	for _, kind := range lastingKinds {
		read := func(ctx context.Context) (keptValue[lastingPart], error) {
			at := s.nowFn()
			part, err := s.lastingOf(ctx, kind, *s.lastingBy.Load())
			return keptValue[lastingPart]{at: at, v: s.lastingRead(kind, part, err)}, err
		}
		r, _, ok := s.lastingKept.lookup(kind, read, false)
		if ok && r.v.families != key {
			s.lastingKept.lookup(kind, read, true)
		}
		held = held && ok
		out = append(out, r.v.roads...)
	}
	if !held {
		return nil, catalogue.ErrNotComputed
	}
	return out, nil
}

// lastingRead is the part a read of kind keeps: the one read, or the one held
// when the same families now give fewer than lastingLeast percent of its roads.
// A read can succeed and miss most of a table that is being replaced, and
// every road it misses would leave the sitemaps; the last good list goes on
// being served, and the error is logged at every read until the roads are back.
// Other families than the held ones may take any number of roads with them: a
// source's terms come before the list, and an error names the families that
// left. The first read after a start has nothing to be compared with: its
// number of roads is logged.
func (s *Store) lastingRead(kind string, part lastingPart, err error) lastingPart {
	if err != nil {
		return part
	}
	log := s.lastingKept.log.With("key", kind, "read", len(part.roads))
	held, ok := s.lastingKept.held(kind)
	if !ok {
		log.Info("kept: lasting roads read for the first time since the start")
		return part
	}
	if len(part.roads)*100 >= len(held.v.roads)*s.lastingLeast {
		return part
	}
	log = log.With("held", len(held.v.roads), "lost", len(held.v.roads)-len(part.roads), "least_percent", s.lastingLeast)
	if held.v.families != part.families {
		now := strings.Split(part.families, ",")
		left := slices.DeleteFunc(strings.Split(held.v.families, ","), func(f string) bool { return slices.Contains(now, f) })
		log.Error("kept: lasting roads lost with a change of the sources that decide them, the shorter list is served", "families_left", left)
		return part
	}
	log.Error("kept: lasting roads missing, the old list stays until a read gives enough roads; if the drop is real, restart or lower db.kept_roads_least_percent")
	return held.v
}

// lastingOf reads one kind's lasting roads as the public audience: the points
// and the stored messages of its roads.
func (s *Store) lastingOf(ctx context.Context, kind string, families []string) (lastingPart, error) {
	rule := s.reach.Lasting
	roads, err := ReadValue(access.WithAudience(ctx, access.AudiencePublic), s, func(ctx context.Context, tx pgx.Tx) ([]catalogue.LastingRoad, error) {
		rows, _ := run(ctx, tx, lastingRoadPoints, families, lastingPattern(kind), s.reach.PlaceMaxM)
		points, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (p catalogue.RoadPoint, err error) {
			return p, r.Scan(roadPointInto(&p)...)
		})
		if err != nil {
			return nil, err
		}
		rows, _ = run(ctx, tx, roadMessagesAll, roadPageFamilies(families), s.reach.PlaceMaxM, `^\s*`+kind)
		messages, err := roadMessages(rows)
		return rule.LastingRoads(points, messages), err
	})
	return lastingPart{families: familiesKey(families), roads: roads}, err
}

// roadPageFamilies are the sources of families whose messages the road pages
// read, and the gazetteer with them.
func roadPageFamilies(families []string) []string {
	return slices.DeleteFunc(slices.Clone(families), func(f string) bool {
		_, ok := catalogue.RoadPageLand(f)
		return !ok && f != catalogue.GazetteerFamily && f != catalogue.ExitRegisterFamily
	})
}

// roadMessages are the rows of roadMessagesOf.
func roadMessages(rows pgx.Rows) ([]catalogue.RoadMessage, error) {
	return pgx.CollectRows(rows, func(r pgx.CollectableRow) (m catalogue.RoadMessage, err error) {
		var motorways []byte
		if err := r.Scan(&m.Family, &m.Key, &m.EventType, &m.Total, &m.First, &m.Last, &m.AGS, &m.Town, &m.TownSlug, &motorways, &m.Lat, &m.Lon); err != nil || motorways == nil {
			return m, err
		}
		return m, json.Unmarshal(motorways, &m.Motorways)
	})
}

// roadPointInto are the places the first columns of roadPointsOf go to.
func roadPointInto(p *catalogue.RoadPoint) []any {
	return []any{&p.Code, &p.Group, &p.Next, &p.Key, &p.Name, &p.Junction, &p.AGS, &p.Town, &p.TownSlug}
}

// RoadFacts reads the lasting facts of the road page p of the families;
// false when the location-code list gives the road no point and no message on
// it is stored.
func (s *Store) RoadFacts(ctx context.Context, p catalogue.RoadPage, families []string) (catalogue.RoadFacts, bool, error) {
	rule, held := s.reach.Lasting, false
	facts, err := ReadValue(ctx, s, func(ctx context.Context, tx pgx.Tx) (catalogue.RoadFacts, error) {
		// The list writes a road's letter in either case (B96a, B96N).
		numbers := []string{p.Key, p.Key[:1] + strings.ToLower(p.Key[1:])}
		rows, _ := run(ctx, tx, roadFactPoints, families, numbers, s.reach.PlaceMaxM, rule.MotorwayM)
		all, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (v catalogue.RoadPoint, err error) {
			var motorways []byte
			if err := r.Scan(append(roadPointInto(&v), &motorways)...); err != nil || motorways == nil {
				return v, err
			}
			return v, json.Unmarshal(motorways, &v.Motorways)
		})
		if err != nil {
			return catalogue.RoadFacts{}, err
		}
		points := catalogue.RoadsOf(all)[p.Slug()]
		rows, _ = run(ctx, tx, roadMessagesOne, append(p.Families(families), catalogue.GazetteerFamily, catalogue.ExitRegisterFamily), s.reach.PlaceMaxM, p.Key, rule.MotorwayM)
		messages, err := roadMessages(rows)
		if err != nil {
			return catalogue.RoadFacts{}, err
		}
		held = len(points)+len(messages) > 0
		out := catalogue.RoadFactsOf(points, messages)
		var lats, lons []float64
		for _, m := range messages {
			if m.Lat != nil && m.Lon != nil {
				lats, lons = append(lats, *m.Lat), append(lons, *m.Lon)
			}
		}
		codes := make([]int32, len(points))
		for i, v := range points {
			codes[i] = int32(v.Code) //nolint:gosec // a location code is an int4 column's
		}
		var (
			kind   string
			total  int
			fams   []string
			object catalogue.RoadObject
		)
		rows, _ = run(ctx, tx, roadFactKinds, families)
		if _, err := pgx.ForEachRow(rows, []any{&out.Fuel.Known, &out.Charging.Known, &out.Parking.Known}, func() error { return nil }); err != nil {
			return out, err
		}
		of := map[string]*catalogue.RoadObjects{"fuel": &out.Fuel, "charging": &out.Charging, "parking": &out.Parking}
		rows, _ = run(ctx, tx, roadFactObjects, families, codes, rule.NearM, rule.Nearest, lats, lons)
		_, err = pgx.ForEachRow(rows, []any{&kind, &total, &fams, &object.Family, &object.Metres, &object.ID, &object.Name, &object.Operator, &object.Town, &object.Slug, &object.Lat, &object.Lon}, func() error {
			o := of[kind]
			o.Total, o.Families, o.Nearest = total, fams, append(o.Nearest, object)
			object, fams = catalogue.RoadObject{}, nil
			return nil
		})
		return out, err
	})
	return facts, held, err
}
