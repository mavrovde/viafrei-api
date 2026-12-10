//go:build integration

package store_test

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/mavrovde/viafrei-api/internal/adapters/store"
	"github.com/mavrovde/viafrei-api/internal/domain/access"
	"github.com/mavrovde/viafrei-api/internal/domain/catalogue"
	"github.com/mavrovde/viafrei-api/internal/testkit/req"
)

// tileRoadPage is the platform's read of one road's page (ROAD_PAGE_SQL),
// frozen.
const tileRoadPage = `
with e as (
  select e.feed_key, e.source_id, e.publication_id, e.event_type, e.road_number,
         e.overall_start, e.overall_end, e.closed_at, e.first_seen_at, e.last_seen_at,
         st_y(st_centroid(e.geom)) as lat,
         st_x(st_centroid(e.geom)) as lon,
         case when e.geom is not null then st_centroid(e.geom)::geography end as pt,
         (e.closed_at is null and road_event_in_force(e.overall_start, e.overall_end, e.payload, e.valid_windows, $3::timestamptz)) as in_force,
         (e.feed_key = any(array(
       select f.feed_key from feed_checks f
        where f.feed_key = any($2::text[])
          and (f.checked_at >= $3::timestamptz - make_interval(secs => $6::float8 * f.cadence_s) or (f.paused and f.checked_at is not null))))) as fresh,
         case
           when e.closed_at is not null then least(e.closed_at, coalesce(e.overall_end, e.closed_at))
           when e.overall_end is not null and e.overall_end <= $3::timestamptz then e.overall_end
         end as ended_at,
         (coalesce(e.event_type, '') ~* 'closure|closed|blocked|sperrung' or (regexp_replace(regexp_replace(regexp_replace(regexp_replace(regexp_replace(regexp_replace(regexp_replace(regexp_replace(regexp_replace(coalesce((select string_agg(v #>> '{}', ' ') from jsonb_path_query(e.payload, '$.situationRecord[*].generalPublicComment[*].comment.values.value."#text"') v), ''), '(?:[A-Za-zÄÖÜäöüß]*(?:streifen|spur)|(?<![A-Za-zÄÖÜäöüß])(?:(?:geh|rad|fuß|fuss|fußgänger|wander|reit|bürger)-\s*(?:/\s*|und\s+|oder\s+)?)?(?:geh|rad|fuß|fuss|fußgänger|wander|reit|bürger)(?:weg|steig))[A-Za-zÄÖÜäöüß]*sperrung', ' ', 'gi'), '(?<![A-Za-zÄÖÜäöüß])(?<!(?:und|oder|sowie)\s+(?:(?:der|die|das|den)\s+)?)(?:[A-Za-zÄÖÜäöüß]*(?:streifen|spur)|(?<![A-Za-zÄÖÜäöüß])(?:(?:geh|rad|fuß|fuss|fußgänger|wander|reit|bürger)-\s*(?:/\s*|und\s+|oder\s+)?)?(?:geh|rad|fuß|fuss|fußgänger|wander|reit|bürger)(?:weg|steig))[A-Za-zÄÖÜäöüß]*(?:\s*(?:und|oder|sowie)\s*(?:(?:der|die|das|den)\s+)?(?:[A-Za-zÄÖÜäöüß]*(?:streifen|spur)|(?<![A-Za-zÄÖÜäöüß])(?:(?:geh|rad|fuß|fuss|fußgänger|wander|reit|bürger)-\s*(?:/\s*|und\s+|oder\s+)?)?(?:geh|rad|fuß|fuss|fußgänger|wander|reit|bürger)(?:weg|steig))[A-Za-zÄÖÜäöüß]*)*(?:\s+(?:ist|sind|wird|werden|teilweise|zeitweise|jeweils|abschnittsweise|einseitig|kurzzeitig))*\s+gesperrt', ' ', 'gi'), '(?:voll)?sperrung(?:\s*/\s*[A-Za-zÄÖÜäöüß]+)?\s+(?:nur\s+)?(?:(?:des|der|von|einer|eines|zweier|für\s+den|für\s+die)\s+)?(?:(?:link|recht|mittler|äußer|inner|erst|zweit|dritt)(?:en|er|es|e)\s+)?(?:[A-Za-zÄÖÜäöüß]*(?:streifen|spur)|(?<![A-Za-zÄÖÜäöüß])(?:(?:geh|rad|fuß|fuss|fußgänger|wander|reit|bürger)-\s*(?:/\s*|und\s+|oder\s+)?)?(?:geh|rad|fuß|fuss|fußgänger|wander|reit|bürger)(?:weg|steig))[A-Za-zÄÖÜäöüß]*', ' ', 'gi'), '(?:^|(?<=[.;:!?\n]))\s*?(?:(?:der|die|das)\s+)?(?:(?:link|recht|mittler|äußer|inner|erst|zweit|dritt)(?:en|er|es|e)\s+)?(?:[A-Za-zÄÖÜäöüß]*(?:streifen|spur)|(?<![A-Za-zÄÖÜäöüß])(?:(?:geh|rad|fuß|fuss|fußgänger|wander|reit|bürger)-\s*(?:/\s*|und\s+|oder\s+)?)?(?:geh|rad|fuß|fuss|fußgänger|wander|reit|bürger)(?:weg|steig))[A-Za-zÄÖÜäöüß]*(?:\s*(?:,|und|oder|sowie)\s*(?:(?:der|die|das)\s+)?(?:[A-Za-zÄÖÜäöüß]*(?:streifen|spur)|(?<![A-Za-zÄÖÜäöüß])(?:(?:geh|rad|fuß|fuss|fußgänger|wander|reit|bürger)-\s*(?:/\s*|und\s+|oder\s+)?)?(?:geh|rad|fuß|fuss|fußgänger|wander|reit|bürger)(?:weg|steig))[A-Za-zÄÖÜäöüß]*)*(?:\s+(?:der|des)(?:\s+[A-Za-zÄÖÜäöüß]+){1,3})?\s+(?:ist|sind|wird|werden|bleibt|bleiben)\s(?:(?!(?<![A-Za-zÄÖÜäöüß])(?:ist|sind|wird|werden|bleibt|bleiben|(?:und|oder|sowie)\s+(?:der|die|das))(?![A-Za-zÄÖÜäöüß]))(?:[^.;,\n]|[0-9]\.|,(?!\s*(?:der|die|das)\s)))*?gesperrt', ' ', 'gi'), '(?:halb|ein)seitig[A-Za-zÄÖÜäöüß]*\s+(?:gesperrt|sperrung)', ' ', 'gi'), 'sperrung\s+(?:ist\s+|wurde\s+|wird\s+)?(?:aufgehoben|beendet)', ' ', 'gi'), '(?:nicht|kein[A-Za-zÄÖÜäöüß]*)\s+(?:mehr\s+)?(?:gesperrt|sperrung)', ' ', 'gi'), 'für\s+(?:(?:kraft)?fahrzeuge|lkw|lastkraftwagen|lastwagen)\s+(?:mit\s+(?:einem\s+)?(?:zul[äa]ssigen\s+)?gesamtgewicht\s+)?(?:über|ab|von)\s+[0-9]+(?:[,.][0-9]+)?\s*t(?![A-Za-zÄÖÜäöüß])\s+gesperrt', ' ', 'gi'), '(?:gesperrt|sperrung)\s+für\s+(?:(?:kraft)?fahrzeuge|lkw|lastkraftwagen|lastwagen)\s+(?:mit\s+(?:einem\s+)?(?:zul[äa]ssigen\s+)?gesamtgewicht\s+)?(?:über|ab|von)\s+[0-9]+(?:[,.][0-9]+)?\s*t(?![A-Za-zÄÖÜäöüß])', ' ', 'gi') ~* 'gesperrt|sperrung'
           or (jsonb_path_exists(e.payload, '$.situationRecord[*].roadOrCarriagewayOrLaneManagementType."#text" ? (@ == "roadClosed" || @ == "carriagewayClosures")')
               and not coalesce((select string_agg(v #>> '{}', ' ') from jsonb_path_query(e.payload, '$.situationRecord[*].generalPublicComment[*].comment.values.value."#text"') v), '') ~* 'gesperrt|sperrung'))) as closes,
         coalesce(
           jsonb_path_query_first(e.payload, '$.headerInformation.headerInformationExtension.EventName."#text"') #>> '{}',
           jsonb_path_query_first(e.payload, '$.situationRecord.generalPublicComment ? (@.commentType."#text" == "locationDescriptor").comment.values.value."#text"') #>> '{}',
           jsonb_path_query_first(e.payload, '$.situationRecord.groupOfLocations.**.roadName.values.value."#text"') #>> '{}'
         ) as place_text,
         jsonb_path_query_first(e.payload, '$.situationRecord.generalPublicComment ? (!exists(@.commentType) || @.commentType."#text" == "description").comment.values.value."#text"') #>> '{}' as detail_text,
         case when e.event_type = 'reroutingManagement' then (select string_agg(v.n, ', ' order by v.o) from (
             select r.j #>> '{}' as n, min(r.o) as o
               from jsonb_path_query(e.payload, '$.situationRecord[*] ? (@."@xsi:type" == "ReroutingManagement").alternativeRoute.**.roadNumber."#text"') with ordinality as r(j, o)
              group by 1
           ) v) end as detour_via
    from road_events_live e
   where e.road_number is not null
     and road_ref_key(e.road_number) = $1::text
     and e.feed_key = any($2::text[])
     and coalesce(e.confidentiality, 'noRestriction') = 'noRestriction'
     and (e.closed_at is null or e.closed_at >= $3::timestamptz - make_interval(days => $4::int))
     and (e.overall_end is null or e.overall_end >= $3::timestamptz - make_interval(days => $4::int))
   order by (e.closed_at is null) desc, e.overall_start desc nulls last, e.publication_id
   limit $5::int + 1
)
select e.feed_key, e.source_id, e.publication_id, e.event_type, e.road_number,
       e.overall_start, e.overall_end, e.closed_at, e.first_seen_at, e.last_seen_at,
       e.lat, e.lon, e.in_force, e.fresh, e.ended_at, e.closes, e.place_text, e.detail_text, e.detour_via,
       g.admin_code as gem_ags, g.name as gem_name
  from e
  left join lateral (
    select n.admin_code, n.name
      from gazetteer_places n
     where n.closed_at is null and n.source_id = 'bkg_gvisys' and n.kind = 'city'
       and n.geom is not null
       and e.pt is not null
       and st_dwithin(n.geom, e.pt, $7::float8)
     order by n.geom <-> e.pt
     limit 1) g on true`

// roadPageSource is a road page family whose source was checked at checked,
// once every five minutes.
func roadPageSource(key, checked string) []string {
	return []string{`insert into public.feed_catalog (feed_key, provider, display_name, licence_id, cadence_s)
	 select '` + key + `', 'p', '` + key + `', (select licence_id from public.feed_catalog limit 1), 300
	 on conflict (feed_key) do update set cadence_s = 300, closed_at = null`,
		`insert into control.feed_state (ledger, key, last_success_at, last_changed_at, updated_at) values ('feed', '` + key + `', ` + checked + `, now(), now())
	 on conflict (ledger, key) do update set last_success_at = excluded.last_success_at`}
}

// roadPageEvent is a reading of family on road with its payload, type and
// windows, at point (null: none), with its confidentiality and withdrawal.
func roadPageEvent(family, id, road, eventType, payload, start, end, closed, point, confidentiality, deleted string) string {
	return `insert into public.road_events (feed_key, source_id, publication_id, version, payload, event_type, road_number, geom, overall_start, overall_end, source_feed, first_seen_at, updated_at, last_seen_at, closed_at, confidentiality, deleted_at)
	 values ('` + family + `', '` + family + `', '` + id + `', 1, '` + payload + `', ` + eventType + `, '` + road + `', ` + point + `, ` + start + `, ` + end + `, '` + family + `', now() - interval '20 days', now(), now(), ` + closed + `, ` + confidentiality + `, ` + deleted + `)`
}

// roadPageSeed is a federal road far from every fixture with readings of
// two families, one fresh, one stale: in force and closing it by its words,
// ended two days ago, ended ten days ago, a detour, a stale one, one of no
// point, one restricted, one withdrawn and one on another road; and a
// Gemeinde with a stored slug beside the first.
func roadPageSeed() []string {
	pt := func(lon, lat string) string { return `st_setsrid(st_makepoint(` + lon + `, ` + lat + `), 4326)` }
	rows := append(roadPageSource("traffic_bw", "now()"), roadPageSource("roadworks_bayern", "now() - interval '1 day'")...)
	comment := `{"situationRecord": [{"generalPublicComment": [{"comment": {"values": {"value": [{"#text": "Die Fahrbahn ist voll gesperrt."}]}}}]}], "headerInformation": {"headerInformationExtension": {"EventName": {"#text": "Ortsdurchfahrt Eisdorf"}}}}`
	detour := `{"situationRecord": [{"@xsi:type": "ReroutingManagement", "alternativeRoute": [{"roadNumber": {"#text": "L 1"}}, {"roadNumber": {"#text": "K 2"}}, {"roadNumber": {"#text": "L 1"}}]}]}`
	return append(rows,
		roadPageEvent("traffic_bw", "rp-1", "B 9901", "'constructionWorks'", comment, "now() - interval '1 hour'", "now() + interval '1 day'", "null", pt("-25", "72.001"), "null", "null"),
		roadPageEvent("traffic_bw", "rp-2", "B9901", "'accident'", "{}", "now() - interval '3 days'", "null", "now() - interval '2 days'", pt("-25", "72.3"), "null", "null"),
		roadPageEvent("traffic_bw", "rp-3", "B9901", "'accident'", "{}", "now() - interval '12 days'", "null", "now() - interval '10 days'", "null", "null", "null"),
		roadPageEvent("traffic_bw", "rp-4", "B9901", "'reroutingManagement'", detour, "now() + interval '1 day'", "now() + interval '2 days'", "null", "null", "null", "null"),
		roadPageEvent("roadworks_bayern", "rp-5", "B9901", "'roadworks'", "{}", "now() - interval '30 minutes'", "null", "null", pt("-25.1", "72.0"), "null", "null"),
		roadPageEvent("roadworks_bayern", "rp-1", "B9901", "null", "{}", "now() - interval '2 hours'", "null", "null", "null", "null", "null"),
		roadPageEvent("traffic_bw", "rp-6", "B9901", "'roadworks'", "{}", "now() - interval '1 hour'", "null", "null", "null", "'restricted'", "null"),
		roadPageEvent("traffic_bw", "rp-7", "B9901", "'roadworks'", "{}", "now() - interval '1 hour'", "null", "null", "null", "null", "now()"),
		roadPageEvent("traffic_bw", "rp-8", "B9902", "'roadworks'", "{}", "now() - interval '1 hour'", "null", "null", "null", "null", "null"),
		`insert into public.gazetteer_places (kind, name, name_norm, source_id, external_id, admin_code, population, geom)
		 values ('city', 'Eisdorf', 'eisdorf', 'bkg_gvisys', 'vfr-08999001', '08999001', 100, vf_test.point(`+pt("-25", "72.0")+`)),
		        ('city', 'Weitweg', 'weitweg', 'bkg_gvisys', 'vfr-08999002', '08999002', 100, vf_test.point(`+pt("-25", "73.0")+`))`,
		`insert into public.place_slugs (ags, slug, name, assigned_at) values ('08999001', 'eisdorf-am-eis', 'x', now())`,
	)
}

// rpKey is a reading as both reads state it.
func rpKey(family, pub string, et *string, inForce, fresh, closes *bool, ended *time.Time, place, detail, detour, ags *string) string {
	s := func(v *string) string {
		if v == nil {
			return "-"
		}
		return *v
	}
	b := func(v *bool) bool { return v != nil && *v }
	e := "-"
	if ended != nil {
		e = ended.UTC().Format(time.RFC3339)
	}
	return fmt.Sprintf("%s %s %s %t %t %t %s %s %s %s %s", family, pub, s(et), b(inForce), b(fresh), b(closes), e, s(place), s(detail), s(detour), s(ags))
}

// One road's readings are the platform's road page read: the road's
// readings of the families asked, open or ended within seven days, newest
// first, the restricted, withdrawn and other road's left out, with the
// platform's closing, freshness, place and detour words and the Gemeinde
// nearest within 15 km, its stored slug beside; a family the source rules
// give to another audience, or withhold, reads none.
func TestRoadSituationsReadAsThePlatformReads(t *testing.T) {
	req.Covers(t, "FR-ROAD-007")
	st, cp := private(t, roadPageSeed()...)
	// One of the families is given to ViaFrei's own keys alone by the
	// database's source rules.
	own := func() context.Context { return access.WithAudience(bounded(t), access.AudienceOwn) }
	ctx := own()
	at := time.Now()
	fams := []string{"roadworks_bayern", "traffic_bw"}
	page := catalogue.RoadPage{Key: "B9901"}
	rows, err := st.RoadSituations(ctx, page, fams, at, 40)
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, r := range rows {
		inForce, fresh, closes := r.InForce, r.Fresh, r.Closes
		got = append(got, rpKey(r.Family, r.PublicationID, r.EventType, &inForce, &fresh, &closes, r.EndedAt, r.PlaceText, r.DetailText, r.DetourVia, r.GemAGS))
	}
	o, err := pgx.Connect(ctx, cp.OwnerURL)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = o.Close(context.WithoutCancel(ctx)) }()
	prs, err := o.Query(ctx, tileRoadPage, page.Key, fams, at, catalogue.RoadRecentDays, 40, 3.0, float64(catalogue.RoadPlaceMaxM))
	if err != nil {
		t.Fatal(err)
	}
	var want []string
	for prs.Next() {
		var (
			family, source, pub, road   string
			et, place, detail, det, ags *string
			gname                       *string
			start, end, closed, ended   *time.Time
			first, last                 time.Time
			lat, lon                    *float64
			inForce, fresh, closes      *bool
		)
		if err := prs.Scan(&family, &source, &pub, &et, &road, &start, &end, &closed, &first, &last, &lat, &lon, &inForce, &fresh, &ended, &closes,
			&place, &detail, &det, &ags, &gname); err != nil {
			t.Fatal(err)
		}
		want = append(want, rpKey(family, pub, et, inForce, fresh, closes, ended, place, detail, det, ags))
	}
	if err := prs.Err(); err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(got, want) {
		t.Fatalf("the API reads\n%s\nthe platform\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
	var pubs []string
	for _, r := range rows {
		pubs = append(pubs, r.Family+"/"+r.PublicationID)
	}
	if !slices.Equal(pubs, []string{"traffic_bw/rp-4", "roadworks_bayern/rp-5", "traffic_bw/rp-1", "roadworks_bayern/rp-1", "traffic_bw/rp-2"}) {
		t.Errorf("read %v", pubs)
	}
	first := rows[2]
	if !first.Closes || !first.InForce || !first.Fresh || first.GemSlug == nil || *first.GemSlug != "eisdorf-am-eis" || *first.GemName != "Eisdorf" ||
		first.Lat == nil || *first.PlaceText != "Ortsdurchfahrt Eisdorf" || rows[0].DetourVia == nil || *rows[0].DetourVia != "L 1, K 2" ||
		rows[1].Fresh || rows[4].EndedAt == nil || rows[4].GemAGS != nil {
		t.Errorf("rows %+v", rows)
	}
	// The read's bound, plus one; another family; a family withheld from
	// the key's audience.
	if rows, err := st.RoadSituations(own(), page, fams, at, 1); err != nil || len(rows) != 2 {
		t.Errorf("bound %d %v", len(rows), err)
	}
	if rows, err := st.RoadSituations(own(), page, []string{"traffic_sh"}, at, 40); err != nil || len(rows) != 0 {
		t.Errorf("another family %+v %v", rows, err)
	}
	if rows, err := st.RoadSituations(bounded(t), page, fams, at, 40); err != nil || len(rows) != 2 || rows[0].Family != "roadworks_bayern" || rows[1].Family != "roadworks_bayern" {
		t.Errorf("an own-audience family for the public %+v %v", rows, err)
	}
	plantRule(t, cp, 1, "^roadworks_bayern$", "public", "withhold")
	if rows, err := st.RoadSituations(own(), page, []string{"roadworks_bayern"}, at, 40); err != nil || len(rows) != 0 {
		t.Errorf("a withheld family %+v %v", rows, err)
	}
	// Its one statement failing fails the read.
	fst, f := faultyOn(t, cp.ReaderURL)
	failEnds(t, fst, f, "RoadSituations", func(ctx context.Context, s *store.Store) error {
		_, err := s.RoadSituations(access.WithAudience(ctx, access.AudienceOwn), page, fams, at, 40)
		return err
	})
}
