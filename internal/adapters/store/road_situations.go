package store

import (
	"context"
	"slices"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/mavrovde/viafrei-api/internal/domain/catalogue"
)

// roadPageReadings is the platform's read of one road's page (ROAD_PAGE_SQL)
// on the base tables: every published reading of the road $1 (its
// road_ref_key) of the families $2 the source rules leave, open or ended
// within $4 days of $3, newest first, $5 + 1 at most; whether each is in
// force, whether its source was checked within $6 of its cadences, when it
// ended, whether it closes the road by its type or its own words, the
// publisher's place, detail and detour words, and the Gemeinde nearest its
// point within $7 metres. The live road events view is spelled as its
// definition over the base table; the Gemeinde's stored page slug, and the
// outer order (the inner read's), are the API's additions. What each
// reading's point and payload derive (its point, whether it is in force,
// whether it closes the road, its place, detail and detour words) is read
// after the order and the limit, for the $5 + 1 readings kept (each read
// again by its id), not for every reading of the road (995 on A1 on prod,
// 2026-12-10).
var roadPageReadings = named("api_road_page", `
with e as (
  select e.feed_key, e.source_id, e.publication_id, e.event_type, e.road_number,
         e.overall_start, e.overall_end, e.closed_at, e.first_seen_at, e.last_seen_at,
         e.id,
         (e.feed_key = any(array(
       select f.feed_key from feed_checks f
        where f.feed_key = any((`+ruledFamilies("$2::text[]")+`)::text[])
          and (f.checked_at >= $3::timestamptz - make_interval(secs => $6::float8 * f.cadence_s) or (f.paused and f.checked_at is not null))))) as fresh,
         case
           when e.closed_at is not null then least(e.closed_at, coalesce(e.overall_end, e.closed_at))
           when e.overall_end is not null and e.overall_end <= $3::timestamptz then e.overall_end
         end as ended_at
    from road_events e
   where e.deleted_at is null and e.road_number is not null
     and road_ref_key(e.road_number) = $1::text
     and `+messagesGiven("e", "$2::text[]")+`
     and (e.closed_at is null or e.closed_at >= $3::timestamptz - make_interval(days => $4::int))
     and (e.overall_end is null or e.overall_end >= $3::timestamptz - make_interval(days => $4::int))
   order by (e.closed_at is null) desc, e.overall_start desc nulls last, e.publication_id
   limit $5::int + 1
)
select k.feed_key, k.source_id, k.publication_id, k.event_type, k.road_number,
       k.overall_start, k.overall_end, k.closed_at, k.first_seen_at, k.last_seen_at,
       d.lat, d.lon, d.in_force, k.fresh, k.ended_at, d.closes, d.place_text, coalesce(d.told ->> 'words', d.first_words) as detail_text, d.detour_via, nullif(d.told -> 'phase', 'null') as words_phase,
       g.admin_code as gem_ags, g.name as gem_name,
       (select s.slug from place_slugs s where s.ags = g.admin_code) as gem_slug
  from e k
  cross join lateral (
    select
         st_y(st_centroid(e.geom)) as lat,
         st_x(st_centroid(e.geom)) as lon,
         case when e.geom is not null then st_centroid(e.geom)::geography end as pt,
         (e.closed_at is null and road_event_in_force(e.overall_start, e.overall_end, e.payload, e.valid_windows, $3::timestamptz)) as in_force,
         (coalesce(e.event_type, '') ~* 'closure|closed|blocked|sperrung' or (regexp_replace(regexp_replace(regexp_replace(regexp_replace(regexp_replace(regexp_replace(regexp_replace(regexp_replace(regexp_replace(coalesce((select string_agg(v #>> '{}', ' ') from jsonb_path_query(e.payload, '$.situationRecord[*].generalPublicComment[*].comment.values.value."#text"') v), ''), '(?:[A-Za-zÄÖÜäöüß]*(?:streifen|spur)|(?<![A-Za-zÄÖÜäöüß])(?:(?:geh|rad|fuß|fuss|fußgänger|wander|reit|bürger)-\s*(?:/\s*|und\s+|oder\s+)?)?(?:geh|rad|fuß|fuss|fußgänger|wander|reit|bürger)(?:weg|steig))[A-Za-zÄÖÜäöüß]*sperrung', ' ', 'gi'), '(?<![A-Za-zÄÖÜäöüß])(?<!(?:und|oder|sowie)\s+(?:(?:der|die|das|den)\s+)?)(?:[A-Za-zÄÖÜäöüß]*(?:streifen|spur)|(?<![A-Za-zÄÖÜäöüß])(?:(?:geh|rad|fuß|fuss|fußgänger|wander|reit|bürger)-\s*(?:/\s*|und\s+|oder\s+)?)?(?:geh|rad|fuß|fuss|fußgänger|wander|reit|bürger)(?:weg|steig))[A-Za-zÄÖÜäöüß]*(?:\s*(?:und|oder|sowie)\s*(?:(?:der|die|das|den)\s+)?(?:[A-Za-zÄÖÜäöüß]*(?:streifen|spur)|(?<![A-Za-zÄÖÜäöüß])(?:(?:geh|rad|fuß|fuss|fußgänger|wander|reit|bürger)-\s*(?:/\s*|und\s+|oder\s+)?)?(?:geh|rad|fuß|fuss|fußgänger|wander|reit|bürger)(?:weg|steig))[A-Za-zÄÖÜäöüß]*)*(?:\s+(?:ist|sind|wird|werden|teilweise|zeitweise|jeweils|abschnittsweise|einseitig|kurzzeitig))*\s+gesperrt', ' ', 'gi'), '(?:voll)?sperrung(?:\s*/\s*[A-Za-zÄÖÜäöüß]+)?\s+(?:nur\s+)?(?:(?:des|der|von|einer|eines|zweier|für\s+den|für\s+die)\s+)?(?:(?:link|recht|mittler|äußer|inner|erst|zweit|dritt)(?:en|er|es|e)\s+)?(?:[A-Za-zÄÖÜäöüß]*(?:streifen|spur)|(?<![A-Za-zÄÖÜäöüß])(?:(?:geh|rad|fuß|fuss|fußgänger|wander|reit|bürger)-\s*(?:/\s*|und\s+|oder\s+)?)?(?:geh|rad|fuß|fuss|fußgänger|wander|reit|bürger)(?:weg|steig))[A-Za-zÄÖÜäöüß]*', ' ', 'gi'), '(?:^|(?<=[.;:!?\n]))\s*?(?:(?:der|die|das)\s+)?(?:(?:link|recht|mittler|äußer|inner|erst|zweit|dritt)(?:en|er|es|e)\s+)?(?:[A-Za-zÄÖÜäöüß]*(?:streifen|spur)|(?<![A-Za-zÄÖÜäöüß])(?:(?:geh|rad|fuß|fuss|fußgänger|wander|reit|bürger)-\s*(?:/\s*|und\s+|oder\s+)?)?(?:geh|rad|fuß|fuss|fußgänger|wander|reit|bürger)(?:weg|steig))[A-Za-zÄÖÜäöüß]*(?:\s*(?:,|und|oder|sowie)\s*(?:(?:der|die|das)\s+)?(?:[A-Za-zÄÖÜäöüß]*(?:streifen|spur)|(?<![A-Za-zÄÖÜäöüß])(?:(?:geh|rad|fuß|fuss|fußgänger|wander|reit|bürger)-\s*(?:/\s*|und\s+|oder\s+)?)?(?:geh|rad|fuß|fuss|fußgänger|wander|reit|bürger)(?:weg|steig))[A-Za-zÄÖÜäöüß]*)*(?:\s+(?:der|des)(?:\s+[A-Za-zÄÖÜäöüß]+){1,3})?\s+(?:ist|sind|wird|werden|bleibt|bleiben)\s(?:(?!(?<![A-Za-zÄÖÜäöüß])(?:ist|sind|wird|werden|bleibt|bleiben|(?:und|oder|sowie)\s+(?:der|die|das))(?![A-Za-zÄÖÜäöüß]))(?:[^.;,\n]|[0-9]\.|,(?!\s*(?:der|die|das)\s)))*?gesperrt', ' ', 'gi'), '(?:halb|ein)seitig[A-Za-zÄÖÜäöüß]*\s+(?:gesperrt|sperrung)', ' ', 'gi'), 'sperrung\s+(?:ist\s+|wurde\s+|wird\s+)?(?:aufgehoben|beendet)', ' ', 'gi'), '(?:nicht|kein[A-Za-zÄÖÜäöüß]*)\s+(?:mehr\s+)?(?:gesperrt|sperrung)', ' ', 'gi'), 'für\s+(?:(?:kraft)?fahrzeuge|lkw|lastkraftwagen|lastwagen)\s+(?:mit\s+(?:einem\s+)?(?:zul[äa]ssigen\s+)?gesamtgewicht\s+)?(?:über|ab|von)\s+[0-9]+(?:[,.][0-9]+)?\s*t(?![A-Za-zÄÖÜäöüß])\s+gesperrt', ' ', 'gi'), '(?:gesperrt|sperrung)\s+für\s+(?:(?:kraft)?fahrzeuge|lkw|lastkraftwagen|lastwagen)\s+(?:mit\s+(?:einem\s+)?(?:zul[äa]ssigen\s+)?gesamtgewicht\s+)?(?:über|ab|von)\s+[0-9]+(?:[,.][0-9]+)?\s*t(?![A-Za-zÄÖÜäöüß])', ' ', 'gi') ~* 'gesperrt|sperrung'
           or (jsonb_path_exists(e.payload, '$.situationRecord[*].roadOrCarriagewayOrLaneManagementType."#text" ? (@ == "roadClosed" || @ == "carriagewayClosures")')
               and not coalesce((select string_agg(v #>> '{}', ' ') from jsonb_path_query(e.payload, '$.situationRecord[*].generalPublicComment[*].comment.values.value."#text"') v), '') ~* 'gesperrt|sperrung'))) as closes,
         coalesce(
           jsonb_path_query_first(e.payload, '$.headerInformation.headerInformationExtension.EventName."#text"') #>> '{}',
           jsonb_path_query_first(e.payload, '$.situationRecord.generalPublicComment ? (@.commentType."#text" == "locationDescriptor").comment.values.value."#text"') #>> '{}',
           jsonb_path_query_first(e.payload, '$.situationRecord.groupOfLocations.**.roadName.values.value."#text"') #>> '{}'
         ) as place_text,
         (select jsonb_build_object('words', t.words, 'phase', case when t.words is not null then `+wordsPhase("t", "e.overall_start", "e.overall_end", "$3::timestamptz")+` end)
            from (`+recordTold("e", "e.payload", "$3::timestamptz")+`) t) as told,
         jsonb_path_query_first(e.payload, '$.situationRecord.generalPublicComment ? (!exists(@.commentType) || @.commentType."#text" == "description").comment.values.value."#text"') #>> '{}' as first_words,
         case when e.event_type = 'reroutingManagement' then (select string_agg(v.n, ', ' order by v.o) from (
             select r.j #>> '{}' as n, min(r.o) as o
               from jsonb_path_query(e.payload, '$.situationRecord[*] ? (@."@xsi:type" == "ReroutingManagement").alternativeRoute.**.roadNumber."#text"') with ordinality as r(j, o)
              group by 1
           ) v) end as detour_via
      from road_events e
     where e.id = k.id) d
  left join lateral (
    select n.admin_code, n.name
      from gazetteer_places n
     where n.closed_at is null and n.source_id = 'bkg_gvisys' and n.kind = 'city'
       and n.geom is not null
       and d.pt is not null
       and st_dwithin(n.geom, d.pt, $7::float8)
     order by n.geom <-> d.pt
     limit 1) g on true
 order by (k.closed_at is null) desc, k.overall_start desc nulls last, k.publication_id, k.feed_key`, "text", "text[]", "timestamptz", "int", "int", "float8", "float8")

// RoadSituations reads the readings on the road page p of the families at
// at, limit + 1 at most, newest first (catalogue.RoadSituationRow).
func (s *Store) RoadSituations(ctx context.Context, p catalogue.RoadPage, families []string, at time.Time, limit int) ([]catalogue.RoadSituationRow, error) {
	return ReadValue(ctx, s, func(ctx context.Context, tx pgx.Tx) ([]catalogue.RoadSituationRow, error) {
		rs, _ := run(ctx, tx, roadPageReadings, p.Key, families, at, catalogue.RoadRecentDays, limit, roadFreshCadences, s.reach.PlaceMaxM)
		out, err := pgx.CollectRows(rs, func(r pgx.CollectableRow) (catalogue.RoadSituationRow, error) {
			var (
				v                      catalogue.RoadSituationRow
				road                   *string
				inForce, fresh, closes *bool
			)
			err := r.Scan(&v.Family, &v.SourceID, &v.PublicationID, &v.EventType, &road,
				&v.Start, &v.End, &v.ClosedAt, &v.FirstSeen, &v.LastSeen, &v.Lat, &v.Lon, &inForce, &fresh, &v.EndedAt, &closes,
				&v.PlaceText, &v.DetailText, &v.DetourVia, &v.WordsPhase, &v.GemAGS, &v.GemName, &v.GemSlug)
			v.InForce, v.Fresh, v.Closes = isSet(inForce), isSet(fresh), isSet(closes)
			return v, err
		})
		if err != nil {
			return nil, err
		}
		var points []placed
		for i := range out {
			if v := &out[i]; v.Lon != nil && v.Lat != nil {
				points = append(points, placed{*v.Lon, *v.Lat, &v.ByCode})
			}
		}
		return out, s.markCodePlaces(ctx, tx, points)
	})
}

// roadHeld tells of a road page ($1 its road_ref_key, $2 its numbers as the
// location-code list writes them, $3 its Land's two digits, "" for a federal
// road) whether the list has a point on it (in the Land: whose nearest
// Gemeinde within $5 metres is of it), whether a message of the families $4 is
// stored on it, open or ended, and whether the list is loaded at all.
var roadHeld = named("api_road_held", `
select exists (
         select 1 from tmc_locations t
         where t.cid = 58 and t.tabcd = 1 and t.class = 'P' and t.tcd in (1, 3) and t.geom is not null and t.road_number = any((select $2::text[])::text[])
           and ((select $3::text) = '' or (select left(n.admin_code, 2) from gazetteer_places n
                 where n.closed_at is null and n.source_id = '`+catalogue.GazetteerFamily+`' and n.kind = 'city' and n.geom is not null and st_dwithin(n.geom, t.geom, (select $5::float8))
                 order by n.geom <-> t.geom limit 1) = (select $3::text))),
       exists (
         select 1 from road_events e
         where e.road_number is not null and road_ref_key(e.road_number) = (select $1::text) and e.deleted_at is null and `+messagesGiven("e", "$4::text[]")+`),
       exists (select 1 from tmc_locations t where t.cid = 58 and t.tabcd = 1)`, "text", "text[]", "text", "text[]", "float8")

// cityWorkRoads are the roads of the road pages the city roadworks of the
// families $1 (the source rules' say, as every read of them) name, open or
// ended: each its road_ref_key and, for a Land's road, the Land of the
// Gemeinde nearest the work within $2 metres, as roadHeld places a point of
// the list. A row its writer holds back (answerable) names none, one nothing
// places in a Land neither. domains.road_works names no road by number.
//
// The table has no index a road is found by, and reading it for one road takes
// 11 to 77 ms on prod (49,486 rows, 1,720 of them with a road, 2026-12-28):
// the roads are read all at once off the request path (nowKeptRead).
//
//nolint:misspell // materialized is the SQL keyword
var cityWorkRoads = named("api_city_work_roads", `
with w as materialized (
  select distinct road_ref_key(o.road_number) key, o.anchor
    from opendata_roadworks o
   where o.road_number is not null and o.answerable and road_ref_key(o.road_number) ~ '^[BLS][1-9]'
     and o.source_feed = any((`+ruledFamilies("$1::text[]")+`)::text[])),
r as materialized (
  select w.key, case when w.key like 'B%' then '' else (
           select left(n.admin_code, 2) from gazetteer_places n
            where n.closed_at is null and n.source_id = '`+catalogue.GazetteerFamily+`' and n.kind = 'city' and n.geom is not null and st_dwithin(n.geom, w.anchor::geography, $2::float8)
            order by n.geom <-> w.anchor::geography limit 1) end land
    from w)
select distinct r.key, r.land from r where r.land is not null order by r.key, r.land`, "text[]", "float8")

// RoadHeld tells whether the road of page p exists, as far as the location-code
// list, the stored messages and the city roadworks of families know it, and
// whether the list is loaded, without which it cannot be told (features.Pages).
// The roadworks are asked only for a road the first two do not know.
func (s *Store) RoadHeld(ctx context.Context, p catalogue.RoadPage, families []string) (held, loaded bool, err error) {
	held, err = ReadValue(ctx, s, func(ctx context.Context, tx pgx.Tx) (bool, error) {
		var listed, told bool
		err := runRow(ctx, tx, roadHeld, p.Key, listNumbers(p), p.Land, p.Families(families), s.reach.PlaceMaxM).Scan(&listed, &told, &loaded)
		return listed || told, err
	})
	if err != nil || held {
		return held, loaded, err
	}
	worked, err := nowKeptRead(ctx, s, "city_work_roads", [][]string{families}, s.nowFn(), func(ctx context.Context, _ time.Time) ([]catalogue.RoadPage, error) {
		return ReadValue(ctx, s, func(ctx context.Context, tx pgx.Tx) ([]catalogue.RoadPage, error) {
			rows, _ := run(ctx, tx, cityWorkRoads, families, s.reach.PlaceMaxM)
			return pgx.CollectRows(rows, pgx.RowToStructByPos[catalogue.RoadPage])
		})
	})
	return slices.Contains(worked, p), loaded, err
}

// listNumbers are the ways the location-code list writes the road's number:
// its letter in either case (B96a, B96N).
func listNumbers(p catalogue.RoadPage) []string {
	return []string{p.Key, p.Key[:1] + strings.ToLower(p.Key[1:])}
}

// isSet is a nullable truth: null is false.
func isSet(b *bool) bool { return b != nil && *b }
