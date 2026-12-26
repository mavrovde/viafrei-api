package store

import (
	"context"
	"fmt"
	"slices"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/mavrovde/viafrei-api/internal/domain/ampel"
	"github.com/mavrovde/viafrei-api/internal/domain/provenance"
	"github.com/mavrovde/viafrei-api/internal/domain/roads"
)

// crossingsSelect is the platform's interchange read for the road $1: each
// interchange or triangle point of the road with a name, with the first
// point (by location code) of each other motorway that is the same
// interchange: an interchange or triangle point of that motorway with the
// same name within $2 metres, or any within $3; each point with its id,
// name (empty when the list names it not), kind, number, Land (the
// platform's, contract_junction_land) and position. By point, then road.
var crossingsSelect = named("api_motorway_crossings", `
select distinct on (a.lcd, b.road_number)
       a.lcd, a.cid || ':' || a.tabcd || ':' || a.lcd, a.name, case a.stcd when 1 then 'interchange' else 'triangle' end,
       a.junction_no, contract_junction_land(a.geom), st_y(a.geom::geometry(Point,4326)), st_x(a.geom::geometry(Point,4326)),
       b.road_number, b.lcd, b.cid || ':' || b.tabcd || ':' || b.lcd, coalesce(b.name, ''), case b.stcd when 1 then 'interchange' else 'triangle' end,
       b.junction_no, contract_junction_land(b.geom), st_y(b.geom::geometry(Point,4326)), st_x(b.geom::geometry(Point,4326))
from tmc_locations a
join tmc_locations b on b.cid = 58 and b.tabcd = 1 and b.tcd = 1 and b.stcd in (1, 2) and b.road_number <> a.road_number
  and b.road_number ~ '^A[1-9][0-9]{0,2}$' and b.geom is not null
  and st_dwithin(b.geom, a.geom, (select $2::float8)) and (b.name = a.name or st_dwithin(b.geom, a.geom, (select $3::float8)))
where a.cid = 58 and a.tabcd = 1 and a.tcd = 1 and a.stcd in (1, 2) and a.geom is not null and a.name is not null
  and a.road_number = (select $1::text)
order by a.lcd, b.road_number, b.lcd`, "text", "float8", "float8")

// interchangePoints is the interchange of the point $2 of the road $1 as
// the platform's national interchange read joins it (MOTORWAY_INTERCHANGES_SQL,
// grouped by interchangesOfRows): every AK or AD point of a motorway
// reached from it over pairs of such points of two motorways with the same
// name within $3 metres, or any within $4; each with its number and name
// (empty when the list names it not). The point itself is in it.
var interchangePoints = named("api_motorway_interchange", `
with recursive c(road, lcd) as (
  select (select $1::text), (select $2::int)
  union
  select b.road_number, b.lcd
  from c
  join tmc_locations a on a.cid = 58 and a.tabcd = 1 and a.tcd = 1 and a.stcd in (1, 2) and a.geom is not null
    and a.road_number = c.road and a.lcd = c.lcd
  join tmc_locations b on b.cid = 58 and b.tabcd = 1 and b.tcd = 1 and b.stcd in (1, 2) and b.road_number <> a.road_number
    and b.road_number ~ '^A[1-9][0-9]{0,2}$' and b.geom is not null
    and st_dwithin(b.geom, a.geom, (select $3::float8)) and (b.name = a.name or st_dwithin(b.geom, a.geom, (select $4::float8)))
)
select c.road, c.lcd, t.junction_no, coalesce(t.name, '')
from c
join tmc_locations t on t.cid = 58 and t.tabcd = 1 and t.road_number = c.road and t.lcd = c.lcd
order by c.road, c.lcd`, "text", "int", "float8", "float8")

// MotorwayInterchange reads the points of the interchange the point code
// of road is, as the platform's national interchange read joins them.
func (s *Store) MotorwayInterchange(ctx context.Context, road string, code int) ([]roads.InterchangePoint, error) {
	return ReadValue(ctx, s, func(ctx context.Context, tx pgx.Tx) ([]roads.InterchangePoint, error) {
		rows, _ := run(ctx, tx, interchangePoints, road, code, float64(roads.InterchangeNameM), float64(roads.InterchangeSameM))
		return pgx.CollectRows(rows, func(r pgx.CollectableRow) (roads.InterchangePoint, error) {
			var p roads.InterchangePoint
			return p, r.Scan(&p.Road, &p.Code, &p.No, &p.Name)
		})
	})
}

// motorwayMeets are the motorways each road of $1 meets at an interchange,
// as the platform's catalogue reads them (MOTORWAY_INTERCHANGES_SQL, the
// connections of its motorway index): an interchange or triangle point of
// the road and one of another motorway with the same name within $2
// metres, or any within $3; one row per pair of roads.
var motorwayMeets = named("api_motorway_meets", `
select distinct a.road_number, b.road_number
from tmc_locations a
join tmc_locations b on b.cid = 58 and b.tabcd = 1 and b.tcd = 1 and b.stcd in (1, 2) and b.road_number <> a.road_number
  and b.road_number ~ '^A[1-9][0-9]{0,2}$' and b.geom is not null
  and st_dwithin(b.geom, a.geom, (select $2::float8)) and (b.name = a.name or st_dwithin(b.geom, a.geom, (select $3::float8)))
where a.cid = 58 and a.tabcd = 1 and a.tcd = 1 and a.stcd in (1, 2) and a.geom is not null
  and a.road_number = any((select $1::text[])::text[])
order by 1, 2`, "text[]", "float8", "float8")

// readMeets sets each of ms' Meets (motorwayMeets), in road order.
func readMeets(ctx context.Context, tx pgx.Tx, ms []roads.Motorway) error {
	refs := make([]string, len(ms))
	for i, m := range ms {
		refs[i] = m.Road
	}
	res, _ := run(ctx, tx, motorwayMeets, refs, float64(roads.InterchangeNameM), float64(roads.InterchangeSameM))
	meets := map[string][]string{}
	var road, other string
	if _, err := pgx.ForEachRow(res, []any{&road, &other}, func() error {
		meets[road] = append(meets[road], other)
		return nil
	}); err != nil {
		return err
	}
	for i, m := range ms {
		ms[i].Meets = append([]string{}, meets[m.Road]...)
		slices.SortFunc(ms[i].Meets, roads.CompareRoads)
	}
	return nil
}

// atJunction is the location code of the junction of the road ref (a
// canonical reference) nearest the geography g within $reach metres, as the
// platform's page places a point (junctionOf: its named junction points);
// null when none is within reach.
func atJunction(ref, g, reach string) string {
	return `(select t.lcd from tmc_locations t
   where ` + motorwayJunctions + ` and t.road_number = ` + ref + `
     and st_dwithin(t.geom, ` + g + `, ` + reach + `)
   order by t.geom <-> ` + g + ` limit 1)`
}

// crossingMessages are, for each junction ($3 roads, $4 location codes, in
// pairs) the lamp's view of the situations of the families $1 in force at
// $2 on that junction's road whose point is placed at that junction (the
// nearest within $5 metres), as the road lamp reads a road's
// (api_road_lamp_messages); a junction with none is absent. The lamp's own
// filter (in force at $2) is applied before the placing, so only the
// messages the lamp reads are placed. Each branch keeps only the rows within
// $5 metres of one of the junctions $4 before it builds a situation
// (trafficEventsNearJunctions), so the validity of a situation far from
// every junction asked is never worked out. Each situation is placed once
// (at, kept a read of its own by offset 0), then its junction is looked for
// among those asked: the nearest-junction search ran for each pair of a
// situation and an asked junction near it, ten times a situation around a
// city.
var crossingMessages = opaqueNamed("api_crossing_lamp_messages", `select q.ref, q.lcd, `+messagesAgg+`
from `+trafficEventsNearJunctions("$3::text[]", "$2::timestamptz", "$4::int4[]", "$5::float8")+` e
cross join lateral (select `+atJunction(fmt.Sprintf(canonicalRef, "e.road_ref"), "e.location::geography", "$5::float8")+` lcd offset 0) at
join unnest($3::text[], $4::int4[]) q(ref, lcd) on q.ref = `+fmt.Sprintf(canonicalRef, "e.road_ref")+` and q.lcd = at.lcd
where e.withdrawn_at is null
  and e.source_ref = any($1::text[])
  and `+eventPermitted+`
  and (e.valid_to is null or e.valid_to > $2::timestamptz)
  and e.location is not null
  and e.valid_from <= $2 and e.in_force and (e.valid_windows is null or e.valid_windows @> $2::timestamptz)
group by 1, 2`, "text[]", "timestamptz", "text[]", "int4[]", "float8")

// crossingWarnings are, for each junction ($3 roads, $4 location codes, in
// pairs), the weather warnings of the families $1 in force at $2 whose area
// holds a point of that junction's road placed at it (its nearest junction
// within $5 metres), as the platform's page judges a one-junction view, each
// warning once, with its family and level. The road's points near the
// junctions asked are found first, each once (pts: near their collection, by
// its box first; the reach is widened by one in a hundred, as
// trafficEventsNearJunctions widens it, and the nearest junction decides),
// and only those a warning holds are placed, each once (placed): the
// nearest-junction search ran for each pair of a point and an asked junction
// near it, 420 searches for 31 junctions, most often with no warning in
// force there.
//
//nolint:misspell // materialized is the SQL keyword
var crossingWarnings = named("api_crossing_lamp_warnings", `
with q as materialized (select q.ref, q.lcd from unnest((select $3::text[])::text[], (select $4::int4[])::int4[]) q(ref, lcd)),
near as materialized (
  select q.ref, st_collect(j.geom::geometry)::geography at
  from q
  join tmc_locations j on j.cid = 58 and j.tabcd = 1 and j.lcd = q.lcd and j.geom is not null
  group by q.ref),
pts as materialized (
  select n.ref, p.lcd, p.geom
  from near n
  join tmc_locations p on p.cid = 58 and p.tabcd = 1 and p.road_number = n.ref and p.geom is not null
    and p.geom && _st_expand(n.at, 1.01 * (select $5::float8))
    and st_dwithin(p.geom, n.at, 1.01 * (select $5::float8))),
held as materialized (
  select pts.ref, pts.lcd, pts.geom, w.id, `+warningFamily("w", "$6")+` family, w.level::int level
  from pts
  join domains.weather_warnings w on st_intersects(w.geom, pts.geom::geometry(Point,4326))
    and w.valid_from is not null and w.closed_at is null
    and coalesce(w.closed_reason, '') <> 'withdrawn'
    and `+warningOfFamilies("w", "$1", "$6")+`
    and (w.valid_to is null or w.valid_to > (select $2::timestamptz)) and w.valid_from <= (select $2::timestamptz)),
placed as materialized (
  select h.ref, h.lcd, `+atJunction("h.ref", "h.geom", "(select $5::float8)")+` at
  from (select distinct on (h.ref, h.lcd) h.ref, h.lcd, h.geom from held h order by h.ref, h.lcd) h)
select distinct on (q.ref, q.lcd, h.id) q.ref, q.lcd, h.family, h.level
from q
join placed p on p.ref = q.ref and p.at = q.lcd
join held h on h.ref = p.ref and h.lcd = p.lcd
order by q.ref, q.lcd, h.id`, "text[]", "timestamptz", "text[]", "int4[]", "float8", "jsonb")

// MotorwayCrossings reads the crossings of the motorway road (a canonical
// reference) in its register's order, and the lamp page of every other
// motorway's named point of them, of the families fams at now.
//
// It is answered from its kept read while it holds one (motorwayKeptRead),
// as of that read: the instant is noted on ctx (provenance.NoteKeptRead).
func (s *Store) MotorwayCrossings(ctx context.Context, road string, fams roads.Families, now time.Time) (roads.CrossingsRead, error) {
	r, _, err := motorwayKeptRead(ctx, s, "motorway_crossings", []string{road, familiesOf(fams)}, now,
		func(ctx context.Context, at time.Time) (roads.CrossingsRead, error) {
			return s.motorwayCrossingsAt(ctx, road, fams, at)
		}, cloneCrossings)
	return r, err
}

// cloneCrossings copies what a caller may change of a kept read of a
// road's crossings: each crossing's motorways, whose lamps the answer sets.
func cloneCrossings(r roads.CrossingsRead) roads.CrossingsRead {
	r.Crossings = slices.Clone(r.Crossings)
	for i := range r.Crossings {
		r.Crossings[i].Roads = slices.Clone(r.Crossings[i].Roads)
	}
	r.Related = slices.Clone(r.Related)
	return r
}

// motorwayCrossingsAt reads the road's crossings at now (MotorwayCrossings).
func (s *Store) motorwayCrossingsAt(ctx context.Context, road string, fams roads.Families, now time.Time) (roads.CrossingsRead, error) {
	shapes, err := s.roadShapes(ctx)
	if err != nil {
		return roads.CrossingsRead{}, err
	}
	related, err := s.motorwayRelated(ctx, road)
	if err != nil {
		return roads.CrossingsRead{}, err
	}
	return ReadValue(ctx, s, func(ctx context.Context, tx pgx.Tx) (roads.CrossingsRead, error) {
		var rows []roads.CrossingRow
		res, _ := run(ctx, tx, crossingsSelect, road, float64(roads.InterchangeNameM), float64(roads.InterchangeSameM))
		var x roads.CrossingRow
		if _, err := pgx.ForEachRow(res, []any{&x.Code, &x.Junction.ID, &x.Junction.Name, &x.Junction.Kind, &x.Junction.Number, &x.Junction.State, &x.Junction.Lat, &x.Junction.Lon,
			&x.Meets.Road, &x.Meets.Code, &x.MeetsAt.ID, &x.MeetsAt.Name, &x.MeetsAt.Kind, &x.MeetsAt.Number, &x.MeetsAt.State, &x.MeetsAt.Lat, &x.MeetsAt.Lon}, func() error {
			rows = append(rows, x)
			x = roads.CrossingRow{}
			return nil
		}); err != nil {
			return roads.CrossingsRead{}, err
		}
		out := roads.CrossingsRead{Crossings: roads.CrossingsOf(shapes[road].register, rows), Related: related, Pages: map[roads.JunctionRef]roads.Page{}}
		var (
			refs  []string
			codes []int
			lands []string
		)
		page := func(k roads.JunctionRef, state *string) {
			// A point two interchanges of the road meet, or a related
			// motorway's contact too, is read once.
			if _, read := out.Pages[k]; read {
				return
			}
			refs, codes = append(refs, k.Road), append(codes, k.Code)
			p := roads.Page{States: []string{}, Coverage: map[string]ampel.Coverage{}}
			if state != nil {
				p.States = []string{*state}
				lands = append(lands, *state)
			}
			out.Pages[k] = p
		}
		for _, c := range out.Crossings {
			for _, o := range c.Roads {
				if o.Judged() {
					page(roads.JunctionRef{Road: o.Road, Code: o.Code}, o.At.State)
				}
			}
		}
		// A related motorway's lamp is its page's at its junction there, as
		// a crossing's is.
		for _, e := range related {
			if e.Judged() {
				page(roads.JunctionRef{Road: e.Road, Code: e.There.Code}, e.ThereLand)
			}
		}
		if len(refs) == 0 {
			return out, nil
		}
		return out, s.crossingPages(ctx, tx, out.Pages, refs, codes, lands, fams, now)
	})
}

// crossingPages fills the lamp page of each junction (refs, codes) in
// pages: its messages, its warnings when a weather family is read, the
// sources of every family read and the coverage of its Land.
func (s *Store) crossingPages(ctx context.Context, tx pgx.Tx, pages map[roads.JunctionRef]roads.Page, refs []string, codes []int, lands []string,
	fams roads.Families, now time.Time) error {
	reach := float64(roads.JunctionReachM)
	messages := map[roads.JunctionRef][]storedMessage{}
	warnings := map[roads.JunctionRef][]roads.Warning{}
	confirmations := map[string]ampel.Confirmation{}
	var (
		sources  []provenance.Family
		coverage map[string]ampel.Coverage
	)
	for _, step := range []func() error{
		func() error {
			res, _ := run(ctx, tx, crossingMessages, fams.Roads, now, refs, codes, reach)
			var (
				k      roads.JunctionRef
				stored []storedMessage
			)
			_, err := pgx.ForEachRow(res, []any{&k.Road, &k.Code, &stored}, func() error {
				messages[k], stored = stored, nil
				return nil
			})
			return err
		},
		func() error {
			if len(fams.Weather) == 0 {
				return nil
			}
			res, _ := run(ctx, tx, crossingWarnings, fams.Weather, now, refs, codes, reach, s.sourceNames())
			var (
				k roads.JunctionRef
				w roads.Warning
			)
			_, err := pgx.ForEachRow(res, []any{&k.Road, &k.Code, &w.Family, &w.Level}, func() error {
				warnings[k] = append(warnings[k], w)
				return nil
			})
			return err
		},
		func() (err error) {
			sources, err = s.readSources(ctx, tx, append(slices.Clone(fams.Roads), fams.Weather...), confirmations)
			return err
		},
		func() (err error) {
			slices.Sort(lands)
			res, _ := run(ctx, tx, coverageSelect, slices.Compact(lands), fams.Roads)
			coverage, err = coverageOf(res)
			return err
		},
	} {
		if err := step(); err != nil {
			return err
		}
	}
	for k, p := range pages {
		p.Messages, p.Sources, p.Confirmations = messagesOf(messages[k]), sources, confirmations
		if len(fams.Weather) > 0 {
			p.Warnings = append([]roads.Warning{}, warnings[k]...)
		}
		for _, st := range p.States {
			if c, ok := coverage[st]; ok {
				p.Coverage[st] = c
			}
		}
		pages[k] = p
	}
	return nil
}
