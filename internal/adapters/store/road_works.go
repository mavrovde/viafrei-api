package store

import (
	"context"
	"slices"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/mavrovde/viafrei-api/internal/domain/catalogue"
	"github.com/mavrovde/viafrei-api/internal/domain/roads"
)

// roadWorkKind is the kind of a portal's row o, as a place's list tells it
// (cityWorksNear). A closure is told beside it, as of a message.
const roadWorkKind = `case o.kind when 'roadworks' then 'roadworks' when 'event' then 'restriction' else 'other' end`

// roadWorkSpotM is how far apart, in metres, two rows of one source that say
// the same in every word and date may lie and be one work: a publisher that
// states each direction of a road apart draws both at one spot.
const roadWorkSpotM = `150`

// roadWorksOnce are the city roadworks on a numbered road of a road page, of
// the families $1 the source rules leave, that where (over o) keeps, each work
// once: rows of one source on one road that agree in every word, date and
// effect, by a chain of such rows at most roadWorkSpotM apart, are the first
// of them by its publisher's id, seen from the first sight of any to the last.
// A road's list and its counts both read it, so the two agree. One its writer
// holds back (answerable) is none; domains.road_works names no road by number.
//
// The table has no index a road is found by, and reading it for one road takes
// 11 to 77 ms on prod (49,486 rows, 1,720 of them with a road, 2026-12-28):
// the works of every road are read at once off the request path (nowKeptRead).
func roadWorksOnce(where string) string {
	return `
  select distinct on (o.said, o.spot) o.key, o.source_feed, o.site_id, o.kind, o.title, o.detail_text, o.place_text, o.starts_at, o.ends_at,
         o.closure, o.closure_starts_at, o.closure_ends_at, o.affects_traffic, o.anchor, o.geom,
         min(o.first_seen_at) over (partition by o.said, o.spot) first_seen_at, max(o.last_seen_at) over (partition by o.said, o.spot) last_seen_at
    from (select o.key, o.source_feed, o.site_id, o.kind, o.title, o.detail_text, o.place_text, o.starts_at, o.ends_at,
                 o.closure, o.closure_starts_at, o.closure_ends_at, o.affects_traffic, o.anchor, o.geom, o.first_seen_at, o.last_seen_at, o.said,
                 st_clusterdbscan(st_transform(o.anchor, 25832), ` + roadWorkSpotM + `, 1) over (partition by o.said) spot
            from (select road_ref_key(o.road_number) key, o.source_feed, o.site_id, ` + roadWorkKind + ` kind, o.title, o.detail_text, o.place_text, o.starts_at, o.ends_at,
                         o.closure, o.closure_starts_at, o.closure_ends_at, o.affects_traffic, o.anchor, o.geom, o.first_seen_at, o.last_seen_at,
                         md5(row(o.source_feed, road_ref_key(o.road_number), o.kind, o.title, o.detail_text, o.place_text, o.starts_at, o.ends_at,
                                 o.closure, o.closure_starts_at, o.closure_ends_at, o.affects_traffic, o.closed_at is null)::text) said
                    from opendata_roadworks o
                   where o.road_number is not null and o.answerable and road_ref_key(o.road_number) ~ '^[BLS][1-9]'
                     and o.source_feed = any((` + ruledFamilies("$1::text[]") + `)::text[])` + where + `) o) o
   order by o.said, o.spot, o.site_id`
}

// roadWorks are the open works of roadWorksOnce at $2: those the list around a
// place reads (cityWorksNear: open, answerable, affecting traffic, not ended),
// each with its kind, whether it closes the road, whether its source was
// checked within $3 of its cadences, and the Gemeinde nearest it within $4
// metres, whose Land is a Land's road's. A closure its own words date closes
// the road while it runs; of a work still to come, when it runs on the work's
// first day.
//
// Last is the open message of the families $5 that tells the same work, by the
// rule of a place's list (twinsBy: one of its kinds, near, in an overlapping
// period, the same by its words, and no other work's), the road standing for
// the street. The messages are as that list has them (trafficEvents): their
// kind, their type as their title, and one point.
//
//nolint:misspell // materialized is the SQL keyword
var roadWorks = named("api_road_works", `
with once as materialized (`+roadWorksOnce(` and o.closed_at is null and o.affects_traffic and (o.ends_at is null or o.ends_at > $2::timestamptz)`)+`),
works as materialized (
  select o.source_feed || ':' || o.site_id event_id, o.source_feed source_ref, o.site_id, o.key, o.kind,
         (o.closure and (o.closure_ends_at is null or o.closure_ends_at > $2::timestamptz)
          and (o.closure_starts_at is null or o.closure_starts_at < case when o.starts_at > $2::timestamptz then o.starts_at + interval '1 day' else $2::timestamptz end)) closes,
         o.title headline, o.detail_text, o.place_text, o.starts_at, o.ends_at, o.first_seen_at, o.last_seen_at,
         coalesce(o.starts_at, o.first_seen_at) valid_from, o.ends_at valid_to, o.anchor, o.geom reach
    from once o),
listed as materialized (
  select e.id event_id, e.feed_key source_ref, e.publication_id, road_ref_key(e.road_number) key, `+messageKind+` event_kind,
         coalesce(e.event_type, 'situation') headline, null::text description, null::text place_text, e.id note_ref,
         st_pointonsurface(e.geom::geometry) location, coalesce(e.overall_start, e.first_seen_at) valid_from, e.overall_end valid_to
    from road_events e
   where e.road_number is not null and road_ref_key(e.road_number) = any(array(select w.key from works w)) and e.closed_at is null and e.deleted_at is null
     and e.geom is not null and (e.overall_end is null or e.overall_end > $2::timestamptz) and `+messagesGiven("e", "$5::text[]")+`),
twins as materialized (`+twinsBy(`w.closes`, `l.key = w.key`)+`),
f as materialized (
  select f.feed_key from feed_checks f
   where f.feed_key = any($1::text[]) and (f.checked_at >= $2::timestamptz - make_interval(secs => $3::float8 * f.cadence_s) or (f.paused and f.checked_at is not null)))
select w.key, w.source_ref, w.site_id, w.kind, w.closes, w.headline, w.detail_text, w.place_text, w.starts_at, w.ends_at, w.first_seen_at, w.last_seen_at,
       st_y(w.anchor), st_x(w.anchor), exists (select from f where f.feed_key = w.source_ref),
       g.admin_code, g.name, (select s.slug from place_slugs s where s.ags = g.admin_code), l.source_ref, l.publication_id
  from works w
  left join lateral (
    select n.admin_code, n.name from gazetteer_places n
     where n.closed_at is null and n.source_id = '`+catalogue.GazetteerFamily+`' and n.kind = 'city' and n.geom is not null and st_dwithin(n.geom, w.anchor::geography, $4::float8)
     order by n.geom <-> w.anchor::geography limit 1) g on true
  left join twins t on t.work = w.event_id
  left join listed l on l.event_id = t.twin
 order by w.starts_at desc nulls last, w.site_id, w.source_ref`, "text[]", "timestamptz", "float8", "float8", "text[]")

// roadWork is a city roadwork and its road's road_ref_key.
type roadWork struct {
	key string
	row catalogue.RoadSituationRow
}

// RoadWorks are the open city roadworks of the families on the road page p at
// at, the latest start first, each with the message of the families messages
// that tells it too.
func (s *Store) RoadWorks(ctx context.Context, p catalogue.RoadPage, families, messages []string, at time.Time) ([]catalogue.RoadSituationRow, error) {
	all, err := nowKeptRead(ctx, s, "road_works", [][]string{families, messages}, at, func(ctx context.Context, at time.Time) ([]roadWork, error) {
		return ReadValue(ctx, s, func(ctx context.Context, tx pgx.Tx) ([]roadWork, error) {
			rows, _ := run(ctx, tx, roadWorks, families, at, roadFreshCadences, s.reach.PlaceMaxM, messages)
			return pgx.CollectRows(rows, scanRoadWork)
		})
	})
	var out []catalogue.RoadSituationRow
	for _, w := range all {
		r := w.row
		// A Land's road is that of the Land its Gemeinde is of.
		if w.key != p.Key || (p.Land != "" && (r.GemAGS == nil || !strings.HasPrefix(*r.GemAGS, p.Land))) {
			continue
		}
		// A kept read is up to some minutes old: what ended or began since
		// is told as of now.
		if r.End == nil || r.End.After(at) {
			r.InForce = r.Start == nil || !r.Start.After(at)
			out = append(out, r)
		}
	}
	return out, err
}

// scanRoadWork reads a row of roadWorks.
func scanRoadWork(r pgx.CollectableRow) (w roadWork, err error) {
	var (
		v                   = &w.row
		title               string
		description, place  *string
		family, publication *string
	)
	err = r.Scan(&w.key, &v.Family, &v.PublicationID, &v.WorkKind, &v.Closes, &title, &description, &place, &v.Start, &v.End, &v.FirstSeen, &v.LastSeen,
		&v.Lat, &v.Lon, &v.Fresh, &v.GemAGS, &v.GemName, &v.GemSlug, &family, &publication)
	v.SourceID = v.Family
	v.PlaceText, v.DetailText = roads.WorkWords(title, description, place)
	if family != nil && publication != nil {
		v.Twin = &catalogue.RoadTwin{Family: *family, PublicationID: *publication}
	}
	return w, err
}

// cityWorkRoads are the roads of the road pages the works of roadWorksOnce
// name, open or ended: each its road_ref_key and, for a Land's road, the Land
// of the Gemeinde nearest the work within $2 metres, as roadHeld places a point
// of the list; by source and kind how many of them affect traffic, and the
// first and last sight of these. One nothing places in a Land names none.
//
//nolint:misspell // materialized is the SQL keyword
var cityWorkRoads = named("api_city_work_roads", `
with once as materialized (`+roadWorksOnce("")+`),
r as materialized (
  select o.key, o.source_feed, o.kind, o.affects_traffic told, o.first_seen_at first_at, o.last_seen_at last_at, case when o.key like 'B%' then '' else (
           select left(n.admin_code, 2) from gazetteer_places n
            where n.closed_at is null and n.source_id = '`+catalogue.GazetteerFamily+`' and n.kind = 'city' and n.geom is not null and st_dwithin(n.geom, o.anchor::geography, $2::float8)
            order by n.geom <-> o.anchor::geography limit 1) end land
    from once o)
select r.key, r.land, r.source_feed, r.kind, (count(*) filter (where r.told))::int,
       coalesce(min(r.first_at) filter (where r.told), min(r.first_at)), coalesce(max(r.last_at) filter (where r.told), max(r.last_at))
  from r where r.land is not null group by 1, 2, 3, 4 order by 1, 2, 3, 4`, "text[]", "float8")

// cityWorkRoad is a road the city roadworks of one source and kind name.
type cityWorkRoad struct {
	page  catalogue.RoadPage
	works catalogue.RoadMessage
}

// cityWorksOn are the city roadworks of the families on the road page p, open
// or ended, by source and kind.
func (s *Store) cityWorksOn(ctx context.Context, p catalogue.RoadPage, families []string) ([]cityWorkRoad, error) {
	all, err := nowKeptRead(ctx, s, "city_work_roads", [][]string{families}, s.nowFn(), func(ctx context.Context, _ time.Time) ([]cityWorkRoad, error) {
		return ReadValue(ctx, s, func(ctx context.Context, tx pgx.Tx) ([]cityWorkRoad, error) {
			rows, _ := run(ctx, tx, cityWorkRoads, families, s.reach.PlaceMaxM)
			return pgx.CollectRows(rows, func(r pgx.CollectableRow) (v cityWorkRoad, err error) {
				m := &v.works
				err = r.Scan(&v.page.Key, &v.page.Land, &m.Family, &m.WorkKind, &m.Total, &m.First, &m.Last)
				m.Key = v.page.Key
				return v, err
			})
		})
	})
	return slices.DeleteFunc(all, func(r cityWorkRoad) bool { return r.page != p }), err
}

// RoadWorkCounts sum up the city roadworks of the families on the road page p
// that affect traffic, open or ended, by source and kind.
func (s *Store) RoadWorkCounts(ctx context.Context, p catalogue.RoadPage, families []string) ([]catalogue.RoadMessage, error) {
	on, err := s.cityWorksOn(ctx, p, families)
	var out []catalogue.RoadMessage
	for _, r := range on {
		if r.works.Total > 0 {
			out = append(out, r.works)
		}
	}
	return out, err
}
