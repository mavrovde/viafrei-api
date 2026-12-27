package store

import (
	"context"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/mavrovde/viafrei-api/internal/domain/roads"
)

// roadShape is what the read contract derives for one road from the BASt
// location code list: its length, the Länder of its named junctions in road
// order, and its line as hex EWKB (nil when the list holds no chain of the
// road), and its two end junctions in the order of the road (nil when it has
// none). The read contract computes them per road and per read (a chain walk
// over the list, milliseconds a road), so a read that selects them for every
// road, or once per row it filters, pays that walk each time; they change
// only when the list or the road register is reloaded.
type roadShape struct {
	ref      string
	lengthKm *float64
	states   []string
	// statesNull is set when the platform names no Land of the road (its
	// states null, read as an empty list into states).
	statesNull bool
	line       *string
	ends       *roads.Ends
	// register is the road's junction register, its towns not read.
	register roads.Register
	// segments are the road's line as the corridor reads take it.
	segments roads.Segments
	// corridor is the road's points as the per-point corridor reads take them.
	corridor roads.Line
}

// roadSnapshot is the last read of every road's shape and when it was read.
type roadSnapshot = snapshot[roadShape]

// WithRoadSnapshot answers road shapes from a read no older than staleFor,
// which KeepRoads renews every ttl; ttl 0 reads storage every time
// (db.road_snapshot_ttl and db.road_stale_for).
func (s *Store) WithRoadSnapshot(ttl, staleFor time.Duration) *Store {
	s.roads.ttl, s.roads.staleFor = ttl, max(ttl, staleFor)
	s.mapLines.staleFor = s.roads.staleFor
	s.related.staleFor = s.roads.staleFor
	s.codes.staleFor = s.roads.staleFor
	return s
}

// RoadSnapshot reports how often the road shapes are read again and how long
// a read answers at most: the bound on a reloaded location code list or road
// register reaching answers.
func (s *Store) RoadSnapshot() (ttl, staleFor time.Duration) {
	return s.roads.ttl, s.roads.staleFor
}

// KeepRoads reads the road shapes and every road's junction Länder at once
// and again every ttl until ctx ends, so no request walks the location code
// list or derives a junction's Land itself. A failed read is
// logged at warn and tried again at the next tick. A no-op without
// WithRoadSnapshot.
func (s *Store) KeepRoads(ctx context.Context) {
	if s.roads.ttl <= 0 {
		return
	}
	s.roads.keep(ctx, s.readRoadsAndLands, s.log, "store: the background road shape read failed; the snapshot answers until it is db.road_stale_for old")
}

// roadShapes answers every road's shape by its reference, from the snapshot
// when it is on.
func (s *Store) roadShapes(ctx context.Context) (map[string]roadShape, error) {
	var (
		items []roadShape
		err   error
	)
	if s.roads.ttl <= 0 {
		items, err = s.readRoadShapes(ctx)
	} else {
		items, err = s.roads.get(ctx, s.nowFn, s.readRoadShapes)
	}
	if err != nil {
		return nil, err
	}
	out := make(map[string]roadShape, len(items))
	for _, r := range items {
		out[r.ref] = r
	}
	return out, nil
}

// roadShapes reads every motorway of the Autobahn register with the shape
// the platform draws from the LCL's points of it (contract_road_shape): its
// line, its length and its Länder.
var roadShapes = named("api_road_shapes", `
select r.road, l.length_km::numeric(6,1)::float8, coalesce(l.states, '{}'), l.line::geometry(MultiLineString,4326)::text,
       l.states is null
from autobahn_roads r
left join lateral contract_road_shape(r.road) l(line, length_km, states) on true
order by r.road`)

// roadPoints reads every point of the LCL's German motorways, by road and
// code, with its junction number: what the order of each road is walked
// from (roads.RoadOrder) and its register built from (roads.RegisterOf).
var roadPoints = named("api_road_points", `
select t.road_number, t.lcd, t.tcd, t.stcd, coalesce(t.name, ''), coalesce(t.pos_off_lcd, 0),
       st_y(t.geom::geometry), st_x(t.geom::geometry), t.junction_no
from tmc_locations t
where t.cid = 58 and t.tabcd = 1 and t.road_number ~ '^A[1-9][0-9]{0,2}$' and t.geom is not null
order by 1, 2`)

// roadJunctionLands reads the LCL's German motorway points with a name of
// the road $1, each with its Land, the platform's (contract_junction_land:
// the Land of the nearest municipality), by id.
var roadJunctionLands = named("api_road_junction_lands", `
select t.cid || ':' || t.tabcd || ':' || t.lcd, contract_junction_land(t.geom)
from tmc_locations t
where t.cid = 58 and t.tabcd = 1 and t.tcd = 1 and t.road_number ~ '^A[1-9][0-9]{0,2}$'
  and t.geom is not null and t.name is not null and t.road_number = (select $1::text)
order by 1`, "text")

// roadJunctionTowns reads the town of each of the LCL's German motorway
// points with a name of the road $1 that has one, as the platform's
// motorway register names it: the nearest open, keyed BKG Gemeinde of $3
// people or more within $2 metres, with its id, key, name and place slug
// (null when it has none); by location code.
var roadJunctionTowns = named("api_road_junction_towns", `
select t.lcd, w.id::text, w.admin_code, w.name, (select s.slug from place_slugs s where s.ags = w.admin_code)
from tmc_locations t
join lateral (
  select g.id, g.admin_code, g.name from gazetteer_places g
  where `+keyedGemeinde+` and g.geom is not null and g.population >= (select $3::int4)
    and st_dwithin(g.geom, t.geom, (select $2::float8))
  order by g.geom <-> t.geom
  limit 1) w on true
where t.cid = 58 and t.tabcd = 1 and t.tcd = 1 and t.road_number ~ '^A[1-9][0-9]{0,2}$'
  and t.geom is not null and t.name is not null and t.road_number = (select $1::text)
order by 1`, "text", "float8", "int4")

// readRoadShapes reads every road's shape, whatever a key may read: each
// read that uses a shape applies its own row rule to the road.
//
// With the snapshot on, the live map's lines are drawn from the same
// points and kept beside the shapes (MotorwayLines): the map draws every
// road of the location code list, the register's or not. So are the
// list's points (codes).
func (s *Store) readRoadShapes(ctx context.Context) ([]roadShape, error) {
	var (
		lines  []roads.MapLine
		listed codePointSet
	)
	shapes, err := ReadValue(ctx, s, func(ctx context.Context, tx pgx.Tx) ([]roadShape, error) {
		// A failed query surfaces through CollectRows (pgx returns it from
		// rows.Err as well).
		rows, _ := run(ctx, tx, roadShapes)
		shapes, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (roadShape, error) {
			var v roadShape
			err := r.Scan(&v.ref, &v.lengthKm, &v.states, &v.line, &v.statesNull)
			return v, err
		})
		if err != nil {
			return nil, err
		}
		// Each road's ends, from its points in the order of the road.
		points, err := roadPointsIn(ctx, tx)
		if err != nil {
			return nil, err
		}
		if s.roads.ttl > 0 {
			lines = roads.MapLinesOf(points)
			if listed, err = readCodePoints(ctx, tx); err != nil {
				return nil, err
			}
		}
		for i := range shapes {
			shapes[i].ends = roads.EndsOf(points[shapes[i].ref])
			shapes[i].register = roads.RegisterOf(points[shapes[i].ref])
			shapes[i].segments = roads.SegmentsOf(points[shapes[i].ref])
			shapes[i].corridor = roads.LineOf(points[shapes[i].ref])
		}
		return shapes, nil
	})
	if err != nil || s.roads.ttl <= 0 {
		return shapes, err
	}
	// A read of the lines in flight (a request's) is not stacked beside:
	// refresh is a no-op then, and the read from storage cannot fail.
	_ = s.mapLines.refresh(ctx, s.nowFn, func(context.Context) ([]roads.MapLine, error) { return lines, nil })
	s.keepCodePoints(ctx, listed)
	return shapes, nil
}

// roadOfShapes is the road of the register whose reference, upper case
// without spaces, is ref, the first by reference, as roadByRef reads it,
// from the road shapes read in the register's order (roadShapes).
func roadOfShapes(shapes []roadShape, ref string) (roads.Road, bool) {
	for _, r := range shapes {
		if strings.ToUpper(strings.ReplaceAll(r.ref, " ", "")) != ref {
			continue
		}
		v := roads.Road{Ref: roads.Canonical(r.ref), Class: roads.MapClass("motorway")}
		if r.lengthKm != nil {
			km := *r.lengthKm
			v.LengthKm = &km
		}
		if !r.statesNull {
			v.States = slices.Clone(r.states)
		}
		return v, true
	}
	return roads.Road{}, false
}

// roadPointsIn reads every point of the LCL's German motorways in tx, by
// road (roadPoints).
func roadPointsIn(ctx context.Context, tx pgx.Tx) (map[string][]roads.LCLPoint, error) {
	points := map[string][]roads.LCLPoint{}
	rows, _ := run(ctx, tx, roadPoints)
	var (
		road string
		p    roads.LCLPoint
	)
	_, err := pgx.ForEachRow(rows, []any{&road, &p.Code, &p.Type, &p.Subtype, &p.Name, &p.Next, &p.Lat, &p.Lon, &p.No}, func() error {
		points[road] = append(points[road], p)
		p.No = nil
		return nil
	})
	return points, err
}

// roadLands are the Länder of one road's junctions: each junction's Land by
// its id (nil when it has none), and the set of them.
type roadLands struct {
	byJunction map[string]*string
	states     []string
	// towns are the towns of the junctions by location code; a junction
	// near none has none.
	towns map[int]*roads.Town
}

// junctionLands is the last background read of every road's junction Länder
// and when it was read. The junction view derives a junction's Land per read
// from the nearest municipality (milliseconds a junction), so one road's
// exits and the Land filter of the list (a junction test per road) paid it
// on every request. It is read road by road, one bounded read a road, off
// the request path only (KeepRoads, WarmRoads); while it is empty or older
// than db.road_stale_for a request reads the Länder live, inside its own
// read. It holds one entry per road of the road register.
type junctionLands struct {
	mu    sync.Mutex
	roads map[string]roadLands
	at    time.Time
}

// current answers the read while it is younger than staleFor, else nil.
func (j *junctionLands) current(now time.Time, staleFor time.Duration) map[string]roadLands {
	j.mu.Lock()
	defer j.mu.Unlock()
	if j.roads == nil || now.Sub(j.at) >= staleFor {
		return nil
	}
	return j.roads
}

// set replaces the read.
func (j *junctionLands) set(roads map[string]roadLands, at time.Time) {
	j.mu.Lock()
	defer j.mu.Unlock()
	j.roads, j.at = roads, at
}

// WarmRoads reads the road shapes and then every road's junction Länder
// once, off the request path: KeepRoads' read, every ttl.
func (s *Store) WarmRoads(ctx context.Context) error {
	return s.readRoadsAndLands(ctx)
}

// readRoadsAndLands reads the road shapes, then the junction Länder of every
// road, one read a road, then every road's related motorways; a failed read
// of any is the read's failure, and the last read answers until
// db.road_stale_for.
//
// Only the shape read is the snapshot's flight, which a request without a
// current snapshot waits for: one read, the one it would make itself. The
// junction read, road by road, comes after it, outside the flight, so a
// request on a cold pod is answered from the shapes and reads the Länder live
// inside its own read while the junction read fills, never waiting for it.
func (s *Store) readRoadsAndLands(ctx context.Context) error {
	// The shapes read now, or a request's read in flight.
	shapes, err := s.roads.renew(ctx, s.nowFn, s.readRoadShapes)
	if err != nil {
		return err
	}
	at := s.nowFn()
	out := make(map[string]roadLands, len(shapes))
	for _, r := range shapes {
		if s.landsRead != nil {
			s.landsRead()
		}
		l, err := s.readRoadLands(ctx, r.ref)
		if err != nil {
			return err
		}
		out[r.ref] = l
	}
	s.lands.set(out, at)
	_, err = s.related.renew(ctx, s.nowFn, s.readRelated)
	return err
}

// readRoadLands reads the Land of every junction of road, whatever a key
// may read: the reads that use them apply their own row rule.
func (s *Store) readRoadLands(ctx context.Context, road string) (roadLands, error) {
	return ReadValue(ctx, s, func(ctx context.Context, tx pgx.Tx) (roadLands, error) {
		return roadLandsIn(ctx, tx, road)
	})
}

// roadLandsIn reads the Land and the town of every junction of road in tx.
func roadLandsIn(ctx context.Context, tx pgx.Tx, road string) (roadLands, error) {
	type land struct {
		id    string
		state *string
	}
	rows, _ := run(ctx, tx, roadJunctionLands, road)
	ls, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (land, error) {
		var v land
		err := r.Scan(&v.id, &v.state)
		return v, err
	})
	if err != nil {
		return roadLands{}, err
	}
	out := roadLands{byJunction: make(map[string]*string, len(ls)), states: []string{}, towns: map[int]*roads.Town{}}
	for _, l := range ls {
		out.byJunction[l.id] = l.state
		if l.state != nil && !slices.Contains(out.states, *l.state) {
			out.states = append(out.states, *l.state)
		}
	}
	var (
		code int
		t    roads.Town
	)
	rows, _ = run(ctx, tx, roadJunctionTowns, road, float64(roads.JunctionTownM), roads.JunctionTownMinPopulation)
	_, err = pgx.ForEachRow(rows, []any{&code, &t.ID, &t.AGS, &t.Name, &t.Slug}, func() error {
		town := t
		out.towns[code] = &town
		t.Slug = nil
		return nil
	})
	return out, err
}
