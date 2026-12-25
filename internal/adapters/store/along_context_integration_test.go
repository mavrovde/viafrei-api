//go:build integration

package store_test

import (
	"context"
	"math"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/mavrovde/viafrei-api/internal/adapters/store"
	"github.com/mavrovde/viafrei-api/internal/domain/access"
	"github.com/mavrovde/viafrei-api/internal/domain/roads"
)

// contextSeed is, at A101's junction Sausneskamp, a border crossing on the
// road and one on another road; two pieces of one signed detour route, a
// second route 5 km off the line, one closed and one whose period has not
// begun; and a detour of a source not checked within its cadences; and the
// standing detours of A101 (two open, one starting at junction 1, and one
// closed) and one of the A4.
func contextSeed() []string {
	pt := func(dLat float64) string {
		return "st_setsrid(st_makepoint(12.273215, " + strconv.FormatFloat(50.840925+dLat, 'f', -1, 64) + "), 4326)"
	}
	row := func(feed, id, kind, name, ref, props, geom, closed string) string {
		return `insert into public.road_context_features (source_feed, source_publisher, feature_id, kind, variant, name, ref, props, geom, anchor, content_hash, first_seen_at, last_seen_at, provider_updated_at, closed_at)
		  values ('` + feed + `', 'p', '` + id + `', '` + kind + `', '` + map[string]string{roads.BorderKind: "motorway", roads.MotorwayDetourKind: "signed"}[kind] + `', '` + name + `', ` + ref + `, '` + props + `', ` + geom + `, ` + geom + `, 'h` + id + `', now(), now(), '2026-02-14T00:00:00+01:00', ` + closed + `)`
	}
	rows := append(publisherFeed("bb_grenzuebergaenge", "1 minute"), publisherFeed("hh_bedarfsumleitungen", "1 minute")...)
	rows = append(rows, publisherFeed("stale_detours", "2 hours")...)
	rows = append(rows, publisherFeed("bw_bedarfsumleitungen", "1 minute")...)
	rows = append(rows, `insert into public.bw_detours (version_date, source_url, sheet_row, autobahn, autobahn_raw, direction, u_number,
	    from_junction_no, from_junction, to_junction_no, to_junction, route, first_seen_at, last_seen_at, closed_at, source_feed, source_publisher) values
	  ('2026-10-12', 'https://bw.example/u.xlsx', 2, 'A101', 'A 101', 'Süd', 'U 2', '1', 'Sausneskamp', '99', 'Nirgendwo', 'über die B 1', now(), now(), null, 'bw_bedarfsumleitungen', 'p'),
	  ('2026-10-12', 'https://bw.example/u.xlsx', 3, 'A101', 'A 101', null, 'U 1', null, null, null, null, null, now(), now(), null, 'bw_bedarfsumleitungen', 'p'),
	  ('2026-10-12', 'https://bw.example/u.xlsx', 4, 'A101', 'A 101', null, 'U 3', null, null, null, null, null, now(), now(), now(), 'bw_bedarfsumleitungen', 'p'),
	  ('2026-10-12', 'https://bw.example/u.xlsx', 5, 'A4', 'A 4', null, 'U 4', null, null, null, null, null, now(), now(), null, 'bw_bedarfsumleitungen', 'p')`)
	return append(rows,
		row("bb_grenzuebergaenge", "b1", roads.BorderKind, "Grenze", "'A101'", "{}", pt(0.001), "null"),
		row("bb_grenzuebergaenge", "b2", roads.BorderKind, "Andere", "'A4'", "{}", pt(0.001), "null"),
		row("hh_bedarfsumleitungen", "d1", roads.MotorwayDetourKind, "U 1", "null", "{}", pt(0.002), "null"),
		row("hh_bedarfsumleitungen", "d2", roads.MotorwayDetourKind, "U 1", "null", "{}", pt(0.004), "null"),
		row("hh_bedarfsumleitungen", "d3", roads.MotorwayDetourKind, "U 2", "null", "{}", pt(0.045), "null"),
		row("hh_bedarfsumleitungen", "d4", roads.MotorwayDetourKind, "U 3", "null", "{}", pt(0.002), "now()"),
		row("hh_bedarfsumleitungen", "d5", roads.MotorwayDetourKind, "U 4", "null", `{"valid_from": "2999-01-01"}`, pt(0.002), "null"),
		row("stale_detours", "s1", roads.MotorwayDetourKind, "U 5", "null", "{}", pt(0.002), "null"))
}

// The road context along the motorway: each kind's rows of the families
// within its radius of the line, a border crossing only on the road
// itself, a detour route once by its nearest piece, only open rows in their
// period of sources checked; the road's Länder and junctions. A road with
// no line or no family reads no row; every statement's fault fails it.
func TestMotorwayContextReadsAlongTheLine(t *testing.T) {
	st, pdb := private(t, contextSeed()...)
	ctx := access.WithAudience(bounded(t), access.AudienceOwn)
	fams := []string{"bb_grenzuebergaenge", "hh_bedarfsumleitungen", "bw_bedarfsumleitungen", "stale_detours"}
	r, err := st.MotorwayContext(ctx, "A101", fams, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	var ids []string
	for _, row := range r.Rows {
		ids = append(ids, row.ID)
	}
	if !slices.Equal(ids, []string{"b1", "d1"}) || r.Rows[0].Kind != roads.BorderKind || *r.Rows[0].Name != "Grenze" || r.Rows[1].DistanceM < 200 || r.Rows[1].LastSeenAt.Location() != time.UTC ||
		r.Rows[1].ProviderUpdatedAt == nil || !r.Rows[1].ProviderUpdatedAt.Equal(time.Date(2026, 2, 13, 23, 0, 0, 0, time.UTC)) {
		t.Fatalf("rows %v %+v", ids, r.Rows)
	}
	if len(r.Lands) == 0 || len(r.Exits) == 0 || r.Exits[0].Order == nil {
		t.Errorf("lands %v exits %+v", r.Lands, r.Exits)
	}
	if len(r.Standing) != 2 || r.Standing[0].UNumber != "U 1" || r.Standing[1].UNumber != "U 2" || *r.Standing[1].Direction != "Süd" ||
		*r.Standing[1].Route != "über die B 1" || r.Standing[1].VersionDate != "2026-10-12" || len(r.Register) == 0 {
		t.Errorf("standing %+v", r.Standing)
	}
	b, d := roads.ContextAlong(r)
	if b.Outcome != roads.OutcomeOK || b.Items[0].Junction == nil || d.Outcome != roads.OutcomeOK || d.Standing[1].FromEnd == nil || d.Standing[1].ToEnd != nil {
		t.Errorf("judged %+v %+v", b, d)
	}
	// the standing detours alone: read without a row, the junctions read for them
	if r, err = st.MotorwayContext(ctx, "A101", []string{"bw_bedarfsumleitungen"}, time.Now()); err != nil || len(r.Rows) != 0 || len(r.Standing) != 2 || len(r.Exits) == 0 {
		t.Errorf("standing alone: %+v %v", r, err)
	}
	// three hours on, past three of its cadences, the register counts as unchecked
	if r, err = st.MotorwayContext(ctx, "A101", []string{"bw_bedarfsumleitungen"}, time.Now().Add(3*time.Hour)); err != nil || len(r.Standing) != 0 {
		t.Errorf("unchecked: %+v %v", r.Standing, err)
	}
	if r, err = st.MotorwayContext(ctx, "A99", fams, time.Now()); err != nil || len(r.Rows) != 0 || r.Exits != nil || len(r.Lands) != 0 {
		t.Errorf("no line: %+v %v", r, err)
	}
	if r, err = st.MotorwayContext(ctx, "A101", nil, time.Now()); err != nil || len(r.Rows) != 0 || r.Exits != nil || len(r.Lands) == 0 {
		t.Errorf("no family: %+v %v", r, err)
	}
	fst, f := faultyOn(t, pdb.ReaderURL)
	failEach(t, fst, f, "MotorwayContext", func(ctx context.Context, s *store.Store) error {
		_, err := s.MotorwayContext(access.WithAudience(ctx, access.AudienceOwn), "A101", fams, time.Now())
		return err
	})
}

// A route is measured against the points whose box it meets, and none within
// the radius is lost by it: signs all around a point of the line, some just
// inside the radius and some just outside, are those the whole line's distance
// gives, each at that distance.
func TestMotorwayContextLeavesOutNoneWithinTheRadius(t *testing.T) {
	st, pdb := private(t, append(contextSeed(), `insert into public.road_context_features (source_feed, source_publisher, feature_id, kind, variant, name, props, geom, anchor, content_hash, first_seen_at, last_seen_at)
	  select 'hh_bedarfsumleitungen', 'p', 'r' || b || '-' || d, 'motorway_detour', 'signed', 'R ' || b || '-' || d, '{}', g, g, 'h' || b || '-' || d, now(), now()
	    from generate_series(0, 330, 30) b, (values (990), (1010)) v(d),
	         lateral (select st_project(st_setsrid(st_makepoint(12.273215, 50.840925), 4326)::geography, d, radians(b))::geometry) p(g)`)...)
	ctx := access.WithAudience(bounded(t), access.AudienceOwn)
	want := map[string]float64{}
	conn, err := pgx.Connect(ctx, pdb.OwnerURL)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = conn.Close(ctx) }()
	rows, _ := conn.Query(ctx, `select f.feature_id, st_distance(f.geom::geography, l.g::geography)
	  from public.road_context_features f, (select st_collect(geom::geometry) g from public.tmc_locations where cid = 58 and tabcd = 1 and road_number = 'A101' and geom is not null) l
	 where f.feature_id like 'r%' and st_dwithin(f.geom::geography, l.g::geography, 1000)`)
	var id string
	var m float64
	if _, err := pgx.ForEachRow(rows, []any{&id, &m}, func() error { want[id] = m; return nil }); err != nil {
		t.Fatal(err)
	}
	if len(want) < 12 || len(want) > 18 {
		t.Fatalf("%d signs within the radius: the list of 20 is to hold them and the two routes of the seed", len(want))
	}
	r, err := st.MotorwayContext(ctx, "A101", []string{"hh_bedarfsumleitungen"}, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	got := 0
	for _, row := range r.Rows {
		if !strings.HasPrefix(row.ID, "r") {
			continue
		}
		got++
		if d, near := want[row.ID]; !near || math.Abs(d-row.DistanceM) > 0.001 {
			t.Errorf("%s at %f, the whole line says %f, within %t", row.ID, row.DistanceM, d, near)
		}
	}
	if got != len(want) {
		t.Errorf("%d signs, %d lie within the radius", got, len(want))
	}
}
