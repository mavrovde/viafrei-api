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

// roadWorks are the open city roadworks on a numbered road of a road page, of
// the families $1 the source rules leave, at $2: those the list around a place
// reads (cityWorksNear: open, answerable, affecting traffic, not ended), each
// with its road_ref_key, its kind, whether it closes the road, whether its
// source was checked within $3 of its cadences, and the Gemeinde nearest it
// within $4 metres, whose Land is a Land's road's. A closure its own words
// date closes the road while it runs; of a work still to come, when it runs on
// the work's first day.
//
// Last is the message of the families $5 on the same road that tells the same
// work, the nearest: at most twinDistanceM from it, in an overlapping period,
// and the same by its words (sameBridge, sameWorks), as a place's list tells
// the one work of two sources (domainTwins). The road stands for the street
// that rule asks.
//
// The table has no index a road is found by: the works of every road are read
// at once off the request path (nowKeptRead).
//
//nolint:misspell // materialized is the SQL keyword
var roadWorks = named("api_road_works", `
with w as materialized (
  select o.source_feed, o.site_id, road_ref_key(o.road_number) key, `+roadWorkKind+` kind,
         (o.closure and (o.closure_ends_at is null or o.closure_ends_at > $2::timestamptz)
          and (o.closure_starts_at is null or o.closure_starts_at < case when o.starts_at > $2::timestamptz then o.starts_at + interval '1 day' else $2::timestamptz end)) closes,
         o.title headline, o.detail_text, o.place_text, o.starts_at, o.ends_at, o.first_seen_at, o.last_seen_at,
         coalesce(o.starts_at, o.first_seen_at) valid_from, o.ends_at valid_to, o.anchor, o.geom reach
    from opendata_roadworks o
   where o.closed_at is null and o.answerable and o.affects_traffic and (o.ends_at is null or o.ends_at > $2::timestamptz)
     and o.road_number is not null and road_ref_key(o.road_number) ~ '^[BLS][1-9]'
     and o.source_feed = any((`+ruledFamilies("$1::text[]")+`)::text[])),
f as materialized (
  select f.feed_key from feed_checks f
   where f.feed_key = any($1::text[]) and (f.checked_at >= $2::timestamptz - make_interval(secs => $3::float8 * f.cadence_s) or (f.paused and f.checked_at is not null)))
select w.key, w.source_feed, w.site_id, w.kind, w.closes, w.headline, w.detail_text, w.place_text, w.starts_at, w.ends_at, w.first_seen_at, w.last_seen_at,
       st_y(w.anchor), st_x(w.anchor), exists (select from f where f.feed_key = w.source_feed),
       g.admin_code, g.name, (select s.slug from place_slugs s where s.ags = g.admin_code), t.family, t.publication
  from w
  left join lateral (
    select n.admin_code, n.name from gazetteer_places n
     where n.closed_at is null and n.source_id = '`+catalogue.GazetteerFamily+`' and n.kind = 'city' and n.geom is not null and st_dwithin(n.geom, w.anchor::geography, $4::float8)
     order by n.geom <-> w.anchor::geography limit 1) g on true
  left join lateral (
    select l.family, l.publication
      from (select e.feed_key family, e.publication_id publication, e.id note_ref, null::text headline, null::text description, null::text place_text,
                   coalesce(e.overall_start, e.first_seen_at) valid_from, e.overall_end valid_to, e.geom::geometry location
              from road_events e
             where e.road_number is not null and road_ref_key(e.road_number) = w.key and e.closed_at is null and e.deleted_at is null and e.geom is not null
               and `+messagesGiven("e", "$5::text[]")+`) l
     where `+twinBox+` and st_dwithin(l.location::geography, w.reach::geography, `+twinDistanceM+`)
       and (l.valid_to is null or l.valid_to > w.valid_from) and (w.valid_to is null or w.valid_to > l.valid_from)
       and (`+sameBridge+` or `+sameWorks+`)
     order by st_distance(l.location::geography, w.reach::geography), l.family, l.publication limit 1) t on true
 order by w.starts_at desc nulls last, w.site_id, w.source_feed`, "text[]", "timestamptz", "float8", "float8", "text[]")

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

// cityWorkRoads are the roads of the road pages the city roadworks of the
// families $1 (the source rules' say, as every read of them) name, open or
// ended: each its road_ref_key and, for a Land's road, the Land of the
// Gemeinde nearest the work within $2 metres, as roadHeld places a point of
// the list; by source and kind how many of them affect traffic, and the first
// and last sight of these. A row its writer holds back (answerable) names
// none, one nothing places in a Land neither. domains.road_works names no road
// by number.
//
// The table has no index a road is found by, and reading it for one road takes
// 11 to 77 ms on prod (49,486 rows, 1,720 of them with a road, 2026-12-28):
// the roads are read all at once off the request path (nowKeptRead).
//
//nolint:misspell // materialized is the SQL keyword
var cityWorkRoads = named("api_city_work_roads", `
with w as materialized (
  select road_ref_key(o.road_number) key, o.anchor, o.source_feed, `+roadWorkKind+` kind,
         o.affects_traffic told, count(*) total, min(o.first_seen_at) first_at, max(o.last_seen_at) last_at
    from opendata_roadworks o
   where o.road_number is not null and o.answerable and road_ref_key(o.road_number) ~ '^[BLS][1-9]'
     and o.source_feed = any((`+ruledFamilies("$1::text[]")+`)::text[])
   group by 1, 2, 3, 4, 5),
r as materialized (
  select w.key, w.source_feed, w.kind, w.told, w.total, w.first_at, w.last_at, case when w.key like 'B%' then '' else (
           select left(n.admin_code, 2) from gazetteer_places n
            where n.closed_at is null and n.source_id = '`+catalogue.GazetteerFamily+`' and n.kind = 'city' and n.geom is not null and st_dwithin(n.geom, w.anchor::geography, $2::float8)
            order by n.geom <-> w.anchor::geography limit 1) end land
    from w)
select r.key, r.land, r.source_feed, r.kind, coalesce(sum(r.total) filter (where r.told), 0)::int,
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
