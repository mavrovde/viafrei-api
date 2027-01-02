package store

import (
	"context"
	"math"
	"slices"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/mavrovde/viafrei-api/internal/domain/geo"
	"github.com/mavrovde/viafrei-api/internal/domain/transit"
)

// The near lists say where there is anything at all for the reads around a
// place whose statements passed every row of the country to keep the few near,
// commonly none: where the rows of the newest Autobahn sweeps lie, and which
// stops and lines the open service alerts name. Each is one small list for
// every place, page and language, kept by a keeper of its own, and only
// narrows what a statement looks at, or tells that it would find nothing: the
// distance, the rules, the order and the words stay the statement's.

// nearList is a near list and the versions the sources had when it was read.
type nearList[T any] struct {
	versions map[string]string
	list     T
}

// WithNearLists keeps the near lists, read again every refreshAt
// (db.kept_near_refresh_at) and at once when the version of a source of
// theirs moved, and answered from for at most twice that. A no-op without
// WithKeeper or with refreshAt 0; call it before WithKeptRoom.
func (s *Store) WithNearLists(refreshAt time.Duration) *Store {
	if s.landKept == nil || refreshAt <= 0 {
		return s
	}
	set := s.nowKept.set
	set.refreshAt, set.staleFor = refreshAt, 2*refreshAt
	s.sweepsKept = newKept[keptValue[nearList[[]sweepPlace]]]("autobahn_sweeps", set, s.nowFn, s.log)
	s.alertNamesKept = newKept[keptValue[nearList[alertNames]]]("alert_names", set, s.nowFn, s.log)
	return s
}

// nearListOf is k's list, read by read, for the answer of ctx: held, and at the
// versions of sources that the answer is tagged with (versionsFor), so an
// answer never lacks what the versions it states already had. Otherwise it is
// marked for the keeper's next step and answers false, and the caller reads as
// without a list; no read waits for it.
func nearListOf[T any](ctx context.Context, s *Store, k *kept[keptValue[nearList[T]]], sources []string, read func(context.Context) (T, error)) (T, bool) {
	var none T
	if k == nil {
		return none, false
	}
	vs, ok := s.versionsFor(ctx)
	if !ok {
		return none, false
	}
	reread := func(ctx context.Context) (keptValue[nearList[T]], error) {
		// The versions are the ones last read before the list, so it is never
		// older than they are.
		vs, _ := s.freshHeld.lastRead()
		at := s.nowFn()
		list, err := read(ctx)
		return keptValue[nearList[T]]{at: at, v: nearList[T]{versions: vs.Families, list: list}}, err
	}
	const key = "all"
	held, _, ok := k.lookup(key, reread, false)
	if !ok {
		return none, false
	}
	for _, f := range sources {
		if vs.Families[f] != held.v.versions[f] {
			k.lookup(key, reread, true)
			return none, false
		}
	}
	return held.v.list, true
}

// sweepPlaces reads where the rows of each road's sweeps of the 30 minutes
// before $1, and of $2 seconds more, lie, whatever their kind: the road and
// the point. They are the rows an area read looks for its own among
// (trafficEvents' newest), and more, never fewer, at every instant the list is
// asked for (nearAskedNow).
var sweepPlaces = named("api_sweep_places", `
select distinct e.road, st_y(e.geom::geometry), st_x(e.geom::geometry)
from `+operatorMessages(operatorAsked{now: "$1::timestamptz", window: "(select " + operatorWindow + " + make_interval(secs => $2::float8))", from: `autobahn_events a
      join (select distinct s.road, s.observed_at at from autobahn_sweeps s
             where s.observed_at > (select $1::timestamptz - interval '30 minutes' - make_interval(secs => $2::float8))) n on n.road = a.road and n.at = a.observed_at`,
	where: "true", state: "true"})+` e
where e.geom is not null`, "timestamptz", "float8")

// nearAskedNow is whether what is near at now may be answered from a near
// list: now is within one refresh of the clock, and a list is answered from
// for two, so it is asked for no instant farther than three from its read
// (nearMargin).
func (s *Store) nearAskedNow(now time.Time) bool {
	return s.nowFn().Sub(now).Abs() <= s.sweepsKept.set.refreshAt
}

// nearMargin is how far from its read's instant a near list may be asked for,
// in seconds.
func (s *Store) nearMargin() float64 { return (3 * s.sweepsKept.set.refreshAt).Seconds() }

// sweepPlace is a road and a point a row of its sweeps lies at.
type sweepPlace struct {
	Road string
	At   geo.Point
}

// readSweeps reads the places of the sweeps.
func (s *Store) readSweeps(ctx context.Context) ([]sweepPlace, error) {
	return ReadValue(ctx, s, func(ctx context.Context, tx pgx.Tx) ([]sweepPlace, error) {
		rows, _ := run(ctx, tx, sweepPlaces, s.nowFn(), s.nearMargin())
		return pgx.CollectRows(rows, func(r pgx.CollectableRow) (sweepPlace, error) {
			var p sweepPlace
			err := r.Scan(&p.Road, &p.At.Lat, &p.At.Lon)
			return p, err
		})
	})
}

// sweepRoadsNear are the roads with a row of the kept sweeps that may lie
// within radiusM metres of at, sorted, commonly none; false without a list to
// say so at now (nearListOf, nearAskedNow), and the caller reads the sweeps of
// every road.
func (s *Store) sweepRoadsNear(ctx context.Context, at geo.Point, radiusM float64, now time.Time) ([]string, bool) {
	places, ok := nearListOf(ctx, s, s.sweepsKept, []string{autobahnFamily}, s.readSweeps)
	if !ok || !s.nearAskedNow(now) {
		return nil, false
	}
	roads := []string{}
	in := boxAround(at, radiusM)
	for _, p := range places {
		if in(p.At) {
			roads = append(roads, p.Road)
		}
	}
	slices.Sort(roads)
	return slices.Compact(roads), true
}

// boxAround is whether a point may lie within radiusM metres of at: a box
// of degrees no point so near lies outside of. A degree of latitude is never
// shorter than 110 574 m on the ellipsoid, and one of longitude never shorter
// than 111 319 m times the cosine of the latitude; the box takes 110 000 for
// both, at its own edge farthest from the equator, and every longitude where
// that edge comes near a pole.
func boxAround(at geo.Point, radiusM float64) func(geo.Point) bool {
	const metresADegree = 110_000
	dLat, dLon := radiusM/metresADegree, 360.0
	if edge := math.Abs(at.Lat) + dLat; edge < 89 {
		dLon = dLat / math.Cos(edge*math.Pi/180)
	}
	return func(p geo.Point) bool {
		lon := math.Abs(p.Lon - at.Lon)
		return math.Abs(p.Lat-at.Lat) <= dLat && min(lon, 360-lon) <= dLon
	}
}

// ofSweepRoads is the situations q (trafficEventsOf) with the Autobahn rows of
// the roads in (text[]) alone, their sweeps not looked at when it names none.
func ofSweepRoads(q, in string) string {
	return onOperatorRoads(q, func(road string) string {
		return `(select cardinality(` + in + `)) > 0 and ` + road + ` = any(` + in + `)`
	})
}

// openAlertNames reads what each open service alert names that is in force at
// some instant within $2 seconds of $1, whatever its source and its
// publisher's limits: the rows stationAlerts looks for its own among, and more,
// never fewer, at every instant the list is asked for (nearAskedNow). Of
// the alerts open at one time few are in force: most are announced ahead or
// over.
var openAlertNames = named("api_open_alert_names", `
select coalesce(a.stop_ids, '{}'), coalesce(a.line_names, '{}'), coalesce(a.kreise, '{}')
from delfi_service_alerts a
where a.closed_at is null
  and (a.source_id = 'delfi_rt_sa' or a.last_seen_at > (select $1::timestamptz - interval '1 day' - make_interval(secs => $2::float8)))
  and (jsonb_array_length(a.active_periods) = 0
       or exists (select 1 from jsonb_array_elements(a.active_periods) p
                  where (p->>'start' is null or (p->>'start')::timestamptz <= (select $1::timestamptz + make_interval(secs => $2::float8)))
                    and (p->>'end' is null or (p->>'end')::timestamptz > (select $1::timestamptz - make_interval(secs => $2::float8)))))`, "timestamptz", "float8")

// alertNames are the stops the alerts read name, and the lines with each
// Kreis one of a line's alerts is placed in.
type alertNames struct {
	Stops map[string]bool
	Lines map[transit.KreisLine]bool
}

// readAlertNames reads the names of the open alerts.
func (s *Store) readAlertNames(ctx context.Context) (alertNames, error) {
	out := alertNames{Stops: map[string]bool{}, Lines: map[transit.KreisLine]bool{}}
	type row struct{ stops, lines, kreise []string }
	read, err := ReadValue(ctx, s, func(ctx context.Context, tx pgx.Tx) ([]row, error) {
		rows, _ := run(ctx, tx, openAlertNames, s.nowFn(), s.nearMargin())
		return pgx.CollectRows(rows, func(r pgx.CollectableRow) (row, error) {
			var v row
			err := r.Scan(&v.stops, &v.lines, &v.kreise)
			return v, err
		})
	})
	for _, v := range read {
		for _, id := range v.stops {
			out.Stops[id] = true
		}
		for _, l := range v.lines {
			for _, k := range v.kreise {
				out.Lines[transit.KreisLine{Kreis: k, Line: l}] = true
			}
		}
	}
	return out, err
}

// none is whether no open alert names a stop of q, nor a line of q in a
// Kreis of q: stationAlerts' own condition (matched), which then finds no row.
func (n alertNames) none(q transit.StationAlertsQuery) bool {
	if slices.ContainsFunc(q.IDs, func(id string) bool { return n.Stops[id] }) {
		return false
	}
	return !slices.ContainsFunc(q.Kreis, func(k string) bool {
		return slices.ContainsFunc(q.Lines, func(l string) bool { return n.Lines[transit.KreisLine{Kreis: k, Line: l}] })
	})
}
