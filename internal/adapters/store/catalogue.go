package store

import (
	"context"
	"fmt"
	"maps"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/mavrovde/viafrei-api/internal/domain/ampel"
	"github.com/mavrovde/viafrei-api/internal/domain/answers"
	"github.com/mavrovde/viafrei-api/internal/domain/provenance"
	"github.com/mavrovde/viafrei-api/internal/domain/roads"
)

// Motorways reads the motorway catalogue (reference rows of no family; the
// situations counted are the given families'; each road names the families of
// the situations it counts): each road
// (of one Land, or one road) with its length, Länder, junction count and the
// count of its situations in force at now, by road number. One road also
// carries its junctions. It also returns the families of the situations in
// force at now on any road of the register, whatever the query keeps: the
// families whose counts the catalogue states, zero included, which its answer
// credits as the site's motorway index does.
//
// A road's length and Länder come from the road snapshot (roadShapes), not
// from the read contract's road view, which derives them per road and per
// read: the list would walk the location code list for every road on every
// request.
//
// With WithKeeper, a list of every road or of one Land's (no Road) comes from
// its kept read (#402) while it holds one, as of that read (readAt; zero
// when read now). One road's row comes from the kept read of every road's
// (motorwayRow) while the motorways' keeper (WithMotorwayKeeper) holds it, as of
// that read.
func (s *Store) Motorways(ctx context.Context, q roads.CatalogueQuery, families []string, now time.Time) (ms []roads.Motorway, counted []string, readAt time.Time, err error) {
	if r, ok := s.keptMotorways(ctx, q, families, s.motorwaysAt); ok {
		return slices.Clone(r.v.ms), slices.Clone(r.v.counted), r.at, nil
	}
	if q.Road != "" && q.Near == nil {
		return s.motorwayRow(ctx, q, families, now)
	}
	l, err := liveOnce(ctx, s, "motorways", []any{q, familiesKey(families)}, func(ctx context.Context) (motorwayList, error) {
		ms, counted, err := s.motorwaysAt(ctx, q, families, now)
		return motorwayList{ms: ms, counted: counted}, err
	})
	return slices.Clone(l.ms), slices.Clone(l.counted), time.Time{}, err
}

// everyMotorway is more roads than the register can hold: a motorway's number
// has at most three digits (motorwaysOf).
const everyMotorway = 1000

// motorwayRow is the catalogue of the one road q asks: its row, and the
// families counted on every road, from the kept read of every road's row while
// the motorways' keeper holds it, as of that read. The families counted are of
// all roads, so a read of one road reads every road's situations, as the read
// of them all does: kept a road each, the country was read as often as there
// are roads. Until every road's is kept the one road is read on its request.
func (s *Store) motorwayRow(ctx context.Context, q roads.CatalogueQuery, families []string, now time.Time) ([]roads.Motorway, []string, time.Time, error) {
	every := roads.CatalogueQuery{State: q.State, Limit: everyMotorway, WithExits: true, SummaryFresh: q.SummaryFresh}
	inputs := []string{"state=" + q.State, "fresh=" + strconv.Itoa(int(q.SummaryFresh.Seconds())), familiesKey(families)}
	l, at, err := motorwayKeptOr(ctx, s, "motorway_list", inputs,
		func(ctx context.Context, at time.Time) (motorwayList, error) {
			ms, counted, err := s.motorwaysAt(ctx, every, families, at)
			return motorwayList{ms: ms, counted: counted}, err
		},
		func(ctx context.Context) (motorwayList, error) {
			return liveOnce(ctx, s, "motorway_row", []any{q, familiesKey(families)}, func(ctx context.Context) (motorwayList, error) {
				ms, counted, err := s.motorwaysAt(ctx, q, families, now)
				return motorwayList{ms: ms, counted: counted}, err
			})
		})
	ms := []roads.Motorway{}
	for _, m := range l.ms {
		if m.Road == q.Road {
			ms = append(ms, m)
		}
	}
	return ms, slices.Clone(l.counted), at, err
}

// motorwaysAt reads the catalogue q asks at now (Motorways).
func (s *Store) motorwaysAt(ctx context.Context, q roads.CatalogueQuery, families []string, now time.Time) ([]roads.Motorway, []string, error) {
	shapes, err := s.roadShapes(ctx)
	if err != nil {
		return nil, nil, err
	}
	// The junction Länder of every road, while the background read of them
	// is current; else the list derives them live, in its own read.
	lands := s.lands.current(s.nowFn(), s.roads.staleFor)
	// The roads in the asked Land: its Länder hold it, from the snapshot, or
	// a junction of it is in it, from the junction Länder or live.
	var inState []string
	for ref, sh := range shapes {
		if q.State != "" && (slices.Contains(sh.states, q.State) || slices.Contains(lands[ref].states, q.State)) {
			inState = append(inState, ref)
		}
	}
	list := motorwaysLiveLand
	if lands != nil {
		list = motorways
	}
	// One road's exits name each junction's Land: from the junction Länder,
	// else live.
	road, warm := lands[q.Road]
	exits := motorwayExits
	if warm {
		exits = motorwayExitsWarm
	}
	copies := answers.Current().Copies()
	var (
		counted []string
		summed  bool
	)
	ms, err := ReadValue(ctx, s, func(ctx context.Context, tx pgx.Tx) ([]roads.Motorway, error) {
		// The situations in force are read once, grouped by road, not twice
		// per road, and the families counted come from the same read
		// (motorwaysOf).
		res, _ := run(ctx, tx, list, families, q.State, q.Road, q.Limit, now, inState, copies.Source, copies.Of, copies.By, copies.Worded)
		ms, c, err := collectMotorways(res, shapes)
		counted = c
		if err != nil || len(ms) == 0 {
			return ms, err
		}
		if summed, err = summaryCounts(ctx, tx, ms, families, now, q.SummaryFresh); err != nil {
			return ms, err
		}
		if err := readMeets(ctx, tx, ms); err != nil || (q.Road == "" && !q.WithExits) {
			return ms, err
		}
		if q.Road == "" {
			err := allExits(ctx, tx, ms, lands)
			for i := range ms {
				roads.PlaceExits(shapes[ms[i].Road].register, ms[i].Exits)
			}
			return ms, err
		}
		res, _ = run(ctx, tx, exits, q.Road)
		ms[0].Exits, err = pgx.CollectRows(res, func(r pgx.CollectableRow) (roads.Junction, error) {
			var j roads.Junction
			err := r.Scan(&j.ID, &j.Name, &j.Kind, &j.Number, &j.State, &j.Lat, &j.Lon)
			if warm {
				j.State = road.byJunction[j.ID]
			}
			return j, err
		})
		roads.PlaceExits(shapes[q.Road].register, ms[0].Exits)
		return ms, err
	})
	if err != nil || summed || len(ms) == 0 || q.SummaryFresh <= 0 {
		return ms, counted, err
	}
	own, err := s.ownCounts(ctx, families, now)
	for i := range ms {
		if c, ok := own[ms[i].Road]; ok {
			ms[i].Counts, ms[i].WorstDelayS = &c.counts, c.worst
		}
	}
	return ms, counted, err
}

// collectMotorways reads the rows of motorwaysOf: the roads, each with its
// length and Länder from shapes, and the families counted, which every row
// carries and a row without a road (no road kept) carries alone.
func collectMotorways(res pgx.Rows, shapes map[string]roadShape) ([]roads.Motorway, []string, error) {
	var counted []string
	ms := []roads.Motorway{}
	for res.Next() {
		var (
			road, name, family    *string
			junctions, situations *int
			m                     roads.Motorway
		)
		if err := res.Scan(&road, &name, &junctions, &situations, &family, &m.Sources, &m.Registers, &counted); err != nil {
			res.Close()
			return nil, nil, err
		}
		if road == nil {
			continue
		}
		m.Road, m.Name, m.Junctions, m.Situations, m.Family = *road, *name, *junctions, *situations, *family
		sh := shapes[m.Road]
		// Never nil, as the view's coalesce(states, '{}') answered.
		m.LengthKm, m.States, m.Ends = sh.lengthKm, append([]string{}, sh.states...), sh.ends
		ms = append(ms, m)
	}
	if err := res.Err(); err != nil {
		return nil, nil, err
	}
	return ms, counted, nil
}

// motorwaySummary reads each motorway's summary row: its situations by kind
// and its worst item's delay, when the summary's newest reading is at most
// $3 seconds before $2, and Autobahn GmbH's family and the summary's
// sources are families of $1 whose source rule gives their rows to the key
// (ruledFamilies). The worker writes one row a motorway per sweep; a road
// without a row is not counted.
//
//nolint:misspell // materialized is the SQL keyword
var motorwaySummary = namedOpaque("api_motorway_summary", `
with ruled as materialized (`+ruledFamilies("$1::text[]")+`),
s as (select s.road, s.closures, s.jams, s.warnings, s.roadworks, s.worst, s.sources, max(s.read_at) over () newest
      from motorway_summary s)
select s.road, s.closures, s.jams, s.warnings, s.roadworks,
       case when jsonb_typeof(s.worst->'delay_s') = 'number' then round((s.worst->>'delay_s')::numeric)::int end
from s cross join ruled r
where s.newest >= $2::timestamptz - make_interval(secs => $3::int) and s.newest <= $2::timestamptz
  and 'autobahn' = any(r.f) and s.sources <@ r.f`, "text[]", "timestamp with time zone", "integer")

// summaryCounts sets the counts and the worst delay of each motorway of ms
// the motorway summary counts (motorwaySummary), while it is at most fresh
// old, and answers whether it counts any.
func summaryCounts(ctx context.Context, tx pgx.Tx, ms []roads.Motorway, families []string, now time.Time, fresh time.Duration) (bool, error) {
	at := map[string]int{}
	for i, m := range ms {
		at[m.Road] = i
	}
	res, _ := run(ctx, tx, motorwaySummary, families, now, int(fresh/time.Second))
	var (
		road  string
		c     roads.SituationCounts
		worst *int
	)
	tag, err := pgx.ForEachRow(res, []any{&road, &c.Closures, &c.Jams, &c.Warnings, &c.Roadworks, &worst}, func() error {
		if i, ok := at[road]; ok {
			counts := c
			ms[i].Counts, ms[i].WorstDelayS = &counts, nil
			if worst != nil {
				w := *worst
				ms[i].WorstDelayS = &w
			}
		}
		return nil
	})
	return tag.RowsAffected() > 0, err
}

// motorwaysOf reads the roads of the register, by length of reference then
// reference, at most $4: each with its number of junctions, its situations
// in force at $5 of the families $1 (counted and their families, read once
// and grouped by road), its family and the registers of its junctions. $2 a
// Land (” every road): the roads $6 in it, and with liveLand those with a
// junction in it; $3 one road (” every road). A road's family is Autobahn
// GmbH's when its road list holds the road, else the location-code list's
// (bast_lcl), which alone holds it: a road only the LCL holds never credits
// Autobahn GmbH (viafrei-api#357). Each row also carries the
// families of the situations in force on any road of the register, whatever
// the query keeps, from the same read of the situations: one row with no
// road carries them when no road is kept.
//
// The register is the platform's motorway register (motorway_register_live,
// read on its base tables): every motorway number of the LCL's German roads
// together with the Autobahn GmbH road list. The site's motorway index and
// sitemap list exactly these roads; Autobahn GmbH's list alone misses a road
// only the LCL holds (the A280, viafrei-api#357). It is read once (register),
// with the junctions of each of its roads, and the situations of its roads
// alone (es): the count of each road's junctions was a read of its own, and
// the situations of every other road of the country were read, matched to
// their rules and counted for no row.
//
//nolint:misspell // materialized is the SQL keyword
func motorwaysOf(name string, liveLand bool) stmt {
	inLand := ``
	if liveLand {
		inLand = `
       or exists (select 1 from tmc_locations t where t.road_number = r.road and ` + motorwayJunctions + `
                  and contract_junction_land(t.geom) = $2::text)`
	}
	return opaqueNamed(name, `
with register as materialized (
  select g.road, sum(g.junctions)::int junctions, bool_or(g.operated) operated
  from (select t.road_number as road, count(*) filter (where `+motorwayJunctions+`) junctions, false operated from tmc_locations t
        where t.cid = 58 and t.tabcd = 1 and t.road_number ~ '^A[1-9][0-9]{0,2}$' group by t.road_number
        union all
        select a.road, 0, true from autobahn_roads a where a.road ~ '^A[1-9][0-9]{0,2}$') g
  group by g.road),
kept as materialized (
  select `+copyRow+`
  from `+trafficEventsOf("", "$5::timestamptz")+` e
  where `+eventOfFamilies+` and `+eventPermitted+`
    and e.road_ref = any((array(select g.road from register g))::text[])
    and e.withdrawn_at is null and e.valid_from <= $5 and (e.valid_to is null or e.valid_to > $5) and e.in_force
    and `+fmt.Sprintf(windowHolds, 5, 5)+`),
`+strings.ReplaceAll(copiesIn("kept", "$1", "$7", "$8", "$9", "$10"), "$2::timestamptz", "$5::timestamptz")+`,
es as materialized (
  select e.road_ref, (count(*) filter (where `+notCopied+`))::int as n, array_agg(distinct e.source_ref order by e.source_ref) as sources
  from kept e
  group by e.road_ref),
counted as (
  select coalesce(array_agg(distinct f.f order by f.f), '{}') families
  from es cross join unnest(es.sources) f(f)),
m as (
  select r.road, r.junctions, coalesce(es.n, 0) situations, coalesce(es.sources, '{}') sources,
         case when r.junctions > 0 then array['bast_lcl'] else '{}'::text[] end registers,
         case when r.operated then 'autobahn' else 'bast_lcl' end family
  from register r
  left join es on es.road_ref = r.road
  where ($2::text = '' or r.road = any($6::text[])`+inLand+`)
    and ($3::text = '' or r.road = $3::text)
  order by length(r.road), r.road
  limit $4)
select m.road, m.road, m.junctions, m.situations, m.family, m.sources, m.registers, c.families
from counted c
left join m on true
order by length(m.road), m.road`, "text[]", "text", "text", "int8", "timestamptz", "text[]", "text[]", "text[]", "text[]", "text[]")
}

var (
	// motorways are the roads while the junction Länder are current: the
	// roads in a Land are those of $6.
	motorways = motorwaysOf("api_motorways", false)
	// motorwaysLiveLand are the roads when they are not: a road with a
	// junction in the Land is in it too.
	motorwaysLiveLand = motorwaysOf("api_motorways_live_land", true)
)

// roadLampMessages is the lamp's view of the situations on each road of $3
// (canonical references), of the families $1 at $2 (messagesSelect).
var roadLampMessages = opaqueNamed("api_road_lamp_messages", `select `+fmt.Sprintf(canonicalRef, "e.road_ref")+`, `+messagesAgg+`
`+messagesFrom("")+`
  and `+fmt.Sprintf(canonicalRef, "e.road_ref")+` = any($3) and `+roadKeyIn("e.road_ref", "$3")+`
group by 1`, "text[]", "timestamptz", "text[]")

// motorwayJunctions are the LCL's German motorway points with a name, the
// junctions of a motorway page, aliased t.
const motorwayJunctions = `t.cid = 58 and t.tabcd = 1 and t.tcd = 1 and t.road_number ~ '^A[1-9][0-9]{0,2}$'
  and t.geom is not null and t.name is not null`

// exitsOf reads the junctions of the road $1, each with its Land (state),
// by number (its leading digits, then as written) and id.
func exitsOf(name, state string) stmt {
	return named(name, `
select t.cid || ':' || t.tabcd || ':' || t.lcd, t.name,
       case t.stcd when 1 then 'interchange' when 2 then 'triangle' else 'junction' end, t.junction_no, `+state+`,
       st_y(t.geom::geometry(Point,4326)), st_x(t.geom::geometry(Point,4326))
from tmc_locations t
where `+motorwayJunctions+` and t.road_number = (select $1::text)
order by nullif(regexp_replace(coalesce(t.junction_no, ''), '[^0-9].*$', ''), '')::int nulls last, t.junction_no, 1`, "text")
}

var (
	// motorwayExits are the road's junctions with the Land of each, the
	// platform's (contract_junction_land: the Land of the nearest
	// municipality).
	motorwayExits = exitsOf("api_motorway_exits", `contract_junction_land(t.geom)`)
	// motorwayExitsWarm are the road's junctions without their Land, which
	// the junction Länder read answers.
	motorwayExitsWarm = exitsOf("api_motorway_exits_warm", `null::text`)
)

// everyExits reads the junctions of each road of $1, as exitsOf reads one
// road's, by road; each with its Land (state). everyExitsWarm reads them
// without it, which the junction Länder answer.
var (
	everyExits = named("api_motorway_exits_every", `
select t.road_number, t.cid || ':' || t.tabcd || ':' || t.lcd, t.name,
       case t.stcd when 1 then 'interchange' when 2 then 'triangle' else 'junction' end, t.junction_no, contract_junction_land(t.geom),
       st_y(t.geom::geometry(Point,4326)), st_x(t.geom::geometry(Point,4326))
from tmc_locations t
where `+motorwayJunctions+` and t.road_number = any((select $1::text[])::text[])
order by t.road_number, nullif(regexp_replace(coalesce(t.junction_no, ''), '[^0-9].*$', ''), '')::int nulls last, t.junction_no, 2`, "text[]")
	everyExitsWarm = named("api_motorway_exits_every_warm", `
select t.road_number, t.cid || ':' || t.tabcd || ':' || t.lcd, t.name,
       case t.stcd when 1 then 'interchange' when 2 then 'triangle' else 'junction' end, t.junction_no, null::text,
       st_y(t.geom::geometry(Point,4326)), st_x(t.geom::geometry(Point,4326))
from tmc_locations t
where `+motorwayJunctions+` and t.road_number = any((select $1::text[])::text[])
order by t.road_number, nullif(regexp_replace(coalesce(t.junction_no, ''), '[^0-9].*$', ''), '')::int nulls last, t.junction_no, 2`, "text[]")
)

// allExits sets the junctions of every motorway of ms (WithExits), each
// road's in number order, with the Land of each from the junction Länder
// lands when they are current, else live; a road with none has none.
func allExits(ctx context.Context, tx pgx.Tx, ms []roads.Motorway, lands map[string]roadLands) error {
	refs := make([]string, len(ms))
	at := make(map[string]int, len(ms))
	for i, m := range ms {
		refs[i], at[m.Road] = m.Road, i
		ms[i].Exits = []roads.Junction{}
	}
	stmt := everyExits
	if lands != nil {
		stmt = everyExitsWarm
	}
	res, _ := run(ctx, tx, stmt, refs)
	var (
		road string
		j    roads.Junction
	)
	_, err := pgx.ForEachRow(res, []any{&road, &j.ID, &j.Name, &j.Kind, &j.Number, &j.State, &j.Lat, &j.Lon}, func() error {
		if lands != nil {
			j.State = lands[road].byJunction[j.ID]
		}
		ms[at[road]].Exits = append(ms[at[road]].Exits, j)
		j = roads.Junction{}
		return nil
	})
	return err
}

// roadStates reads, for each road reference of $1 (upper case without
// spaces), the Länder its junctions lie in, sorted, of the roads with a
// junction. A motorway point's reference is A and digits, as written, so it
// is its canonical form, and the points are read by it.
var roadStates = named("api_road_states", `
select q.ref, coalesce(array_agg(distinct l.code order by l.code) filter (where l.code is not null), '{}')
from unnest((select $1::text[])::text[]) q(ref)
join tmc_locations t on t.road_number = q.ref and `+motorwayJunctions+`
cross join lateral (select contract_junction_land(t.geom) code) l
group by q.ref`, "text[]")

// roadLampWarnings reads, for each road reference of $3, the weather
// warnings of the families $1 in force at $2 whose own area holds one of the
// road's junction points, as SituationsOnRoad places them (lampWarnings),
// worst first, then by id.
var roadLampWarnings = named("api_road_lamp_warnings", `
select q.ref, `+warningFamily("w", "$4")+`, w.level::int
from unnest((select $3::text[])::text[]) q(ref)
cross join lateral (
  select w.source_id, w.level, w.id from domains.weather_warnings w
  where w.valid_from is not null and w.closed_at is null
    and coalesce(w.closed_reason, '') <> 'withdrawn'
    and `+warningOfFamilies("w", "$1", "$4")+`
    and (w.valid_to is null or w.valid_to > (select $2::timestamptz)) and w.valid_from <= (select $2::timestamptz)
    and w.id in (select o.id from tmc_locations t
                 join domains.weather_warnings o on st_intersects(o.geom, t.geom::geometry(Point,4326))
                   and o.closed_at is null
                 where t.road_number = q.ref and `+motorwayJunctions+`)) w
order by q.ref, w.level desc, 'dwd:' || w.id`, "text[]", "timestamptz", "text[]", "jsonb")

// landsOf is, for each road of refs with a junction in a Land, the Länder
// of its junctions, sorted, as roadStates reads them, from the junction
// Länder lands; false when lands is not current (nil) or lacks a road.
func landsOf(lands map[string]roadLands, refs []string) (map[string][]string, bool) {
	if lands == nil {
		return nil, false
	}
	out := make(map[string][]string, len(refs))
	for _, ref := range refs {
		l, ok := lands[ref]
		if !ok {
			return nil, false
		}
		if len(l.states) > 0 {
			out[ref] = slices.Sorted(slices.Values(l.states))
		}
	}
	return out, true
}

// RoadLamps reads, in one snapshot, what the lamp of each road (a stored
// road reference) states over the whole road in both directions, as
// SituationsOnRoad reads it for one road: the lamp's view of the
// situations on it, the weather warnings in force on its junctions, the
// freshness of every family read, the states of its junctions and their
// message coverage. A page carries no list of situations and no next
// change. The catalogue reads each road's lamp in a handful of statements,
// not a full conditions read per road.
//
// With WithKeeper, the lamps of the same roads and families come from their
// kept read (#402) while it holds one, each page as of that read (ReadAt).
func (s *Store) RoadLamps(ctx context.Context, refs []string, fams roads.Families, now time.Time) (map[string]roads.Page, error) {
	if r, ok := s.keptLamps(ctx, refs, fams, s.roadLampsAt); ok {
		out := make(map[string]roads.Page, len(r.v))
		for ref, p := range r.v {
			p.ReadAt = r.at
			out[ref] = p
		}
		return out, nil
	}
	pages, err := liveOnce(ctx, s, "motorway_lamps", []any{familiesKey(refs), familiesOf(fams)}, func(ctx context.Context) (map[string]roads.Page, error) {
		return s.roadLampsAt(ctx, refs, fams, now)
	})
	return maps.Clone(pages), err
}

// roadLampsAt reads the lamps of refs at now (RoadLamps).
func (s *Store) roadLampsAt(ctx context.Context, refs []string, fams roads.Families, now time.Time) (map[string]roads.Page, error) {
	// The Länder of the roads' junctions, from the junction Länder while
	// they are current and hold every road; else read live, in the snapshot.
	warmStates, warm := landsOf(s.lands.current(s.nowFn(), s.roads.staleFor), refs)
	return ReadValue(ctx, s, func(ctx context.Context, tx pgx.Tx) (map[string]roads.Page, error) {
		messages, warnings := map[string][]storedMessage{}, map[string][]roads.Warning{}
		states := map[string][]string{}
		confirmations := map[string]ampel.Confirmation{}
		var (
			sources  []provenance.Family
			coverage map[string]ampel.Coverage
		)
		// The reads in order; the first that fails ends the snapshot.
		for _, step := range []func() error{
			func() error {
				res, _ := run(ctx, tx, roadLampMessages, fams.Roads, now, refs)
				var (
					ref    string
					stored []storedMessage
				)
				_, err := pgx.ForEachRow(res, []any{&ref, &stored}, func() error {
					messages[ref], stored = stored, nil
					return nil
				})
				return err
			},
			func() error {
				if len(fams.Weather) == 0 {
					return nil
				}
				// A warning is on a road when its own area holds one of the
				// road's junction points, as SituationsOnRoad places it.
				res, _ := run(ctx, tx, roadLampWarnings, fams.Weather, now, refs, s.sourceNames())
				var (
					ref string
					w   roads.Warning
				)
				_, err := pgx.ForEachRow(res, []any{&ref, &w.Family, &w.Level}, func() error {
					warnings[ref] = append(warnings[ref], w)
					return nil
				})
				return err
			},
			func() (err error) {
				sources, err = s.readSources(ctx, tx, append(slices.Clone(fams.Roads), fams.Weather...), confirmations)
				return err
			},
			func() error {
				if warm {
					states = warmStates
					return nil
				}
				res, _ := run(ctx, tx, roadStates, refs)
				var (
					ref string
					in  []string
				)
				_, err := pgx.ForEachRow(res, []any{&ref, &in}, func() error {
					states[ref], in = in, nil
					return nil
				})
				return err
			},
			func() (err error) {
				var all []string
				for _, in := range states {
					all = append(all, in...)
				}
				slices.Sort(all)
				res, _ := run(ctx, tx, coverageSelect, slices.Compact(all), fams.Roads)
				coverage, err = coverageOf(res)
				return err
			},
		} {
			if err := step(); err != nil {
				return nil, err
			}
		}
		out := make(map[string]roads.Page, len(refs))
		for _, ref := range refs {
			p := roads.Page{Messages: messagesOf(messages[ref]), Sources: sources, Confirmations: confirmations,
				States: append([]string{}, states[ref]...), Coverage: map[string]ampel.Coverage{}}
			if len(fams.Weather) > 0 {
				p.Warnings = append([]roads.Warning{}, warnings[ref]...)
			}
			for _, st := range p.States {
				if c, ok := coverage[st]; ok {
					p.Coverage[st] = c
				}
			}
			out[ref] = p
		}
		return out, nil
	})
}
