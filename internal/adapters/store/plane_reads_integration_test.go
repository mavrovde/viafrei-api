//go:build integration

package store_test

import (
	_ "embed"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/mavrovde/viafrei-api/internal/adapters/store"
	"github.com/mavrovde/viafrei-api/internal/domain/geo"
	"github.com/mavrovde/viafrei-api/internal/domain/roads"
)

// roadContextWholeRegion is api_road_context_near as it read before a kind
// asked far away was read by its name and before a row was looked at on the
// plane: every row within the widest radius, each measured on the ellipsoid.
//
//go:embed testdata/road-context-whole-region.sql
var roadContextWholeRegion string

// edgeAt is the point the made-up lines lie around.
var edgeAt = geo.Point{Lat: 53.55, Lon: 9.99}

// edgeLines are lines (r, f, az, half, g) that pass edgeAt at r*f metres, for
// the radii r and the shares f around the edge: straight ones of 200 metres,
// 40 and 150 kilometres between their two points, whose nearest point is no
// point of theirs, in six directions, and (half 0) a ring of four such sides,
// whose box holds the place.
func edgeLines(radii string) string {
	return fmt.Sprintf(`(select r.r, f.f, a.az, h.half,
         st_makeline(st_project(q.q, h.half, radians(a.az + 90))::geometry, st_project(q.q, h.half, radians(a.az - 90))::geometry) g
    from p cross join unnest(array[%[1]s]::float8[]) r(r) cross join shares f cross join unnest(array[0, 45, 90, 135, 180, 270]) a(az)
   cross join unnest(array[100, 20000, 75000]) h(half) cross join lateral (select st_project(p.p, r.r * f.f, radians(a.az)) q) q
  union all
  select r.r, f.f, 0, 0, (select st_makeline(st_project(p.p, r.r * f.f * sqrt(2), radians(45 + 90 * n))::geometry order by n) from generate_series(0, 4) n)
    from p cross join unnest(array[%[1]s]::float8[]) r(r) cross join shares f)`, radii)
}

var edgeWith = fmt.Sprintf(`with p as (select st_setsrid(st_makepoint(%v, %v), 4326)::geography p),
  shares as (select f from unnest(array[0.5, 0.985, 0.99, 0.995, 0.999, 0.9999, 1, 1.0001, 1.001, 1.005, 1.01, 1.015, 1.05]::float8[]) f) `, edgeAt.Lon, edgeAt.Lat)

// sameRows are the rows both texts answer to args in one snapshot, under the
// settings a read begins with; the test fails when they differ.
func sameRows(t *testing.T, url, before, after string, args []any) []string {
	t.Helper()
	ctx := bounded(t)
	conn, err := pgx.Connect(ctx, url)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = conn.Close(ctx) }()
	tx, err := conn.BeginTx(ctx, pgx.TxOptions{IsoLevel: pgx.RepeatableRead, AccessMode: pgx.ReadOnly})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = tx.Rollback(ctx) }()
	if _, err := tx.Exec(ctx, store.ReadSettings); err != nil {
		t.Fatal(err)
	}
	want, got := collect(t, ctx, tx, before, args), collect(t, ctx, tx, after, args)
	if len(want) != len(got) {
		t.Errorf("%d rows, %d before", len(got), len(want))
	}
	for i := range min(len(want), len(got)) {
		if got[i] != want[i] {
			t.Fatalf("row %d is\n%s\nbefore\n%s", i, got[i], want[i])
		}
	}
	return want
}

// textOf is the text of the named read name.
func textOf(t *testing.T, name string) string {
	t.Helper()
	reads := store.NamedReads()
	i := slices.IndexFunc(reads, func(r store.NamedRead) bool { return r.Name == name })
	if i < 0 {
		t.Fatal("no such statement: " + name)
	}
	return reads[i].SQL
}

// The road context lists the same rows, counts and distances as when it
// measured every row of the region: at the edge of the radius, for the kinds
// asked 10 000 metres around (read by the place) and just above (by their
// name), for long lines that bend away from the plane's, and for lines of so
// many points that they are cut before they are measured (distanceNear).
func TestTheRoadContextIsTheSameAtTheEdgeOfItsRadius(t *testing.T) {
	radii := []int{500, 5000, 9999, 10000, 10001, 25000}
	_, cp := private(t,
		`insert into public.feed_catalog (feed_key, provider, display_name, licence_id, cadence_s) select 'edge', 'p', 'edge', licence_id, 3600 from public.feed_catalog limit 1`,
		`insert into control.feed_state (ledger, key, updated_at, last_success_at) values ('feed', 'edge', now(), now())`,
		`insert into public.road_context_features (source_feed, source_publisher, feature_id, kind, variant, name, props, geom, anchor, content_hash, first_seen_at, last_seen_at)
		 `+edgeWith+`select 'edge', 'p', id, 'edge_' || l.r, 'plain', id, '{}', l.g, st_startpoint(l.g), id, now(), now()
		   from `+edgeLines(strings.Trim(strings.ReplaceAll(fmt.Sprint(radii), " ", ","), "[]"))+` l
		  cross join lateral (select l.r || '/' || l.f || '/' || l.az || '/' || l.half id) i`,
		// The same lines with a point every 0.002 degrees, and with their
		// last part alone so: one long segment before many short ones.
		`insert into public.road_context_features (source_feed, source_publisher, feature_id, kind, variant, name, props, geom, anchor, content_hash, first_seen_at, last_seen_at)
		 select f.source_feed, f.source_publisher, replace(f.feature_id, '/', '-') || v.v, f.kind, f.variant, replace(f.name, '/', '-') || v.v, f.props, v.g, f.anchor, f.content_hash, f.first_seen_at, f.last_seen_at
		   from public.road_context_features f
		  cross join lateral (values ('/dense', st_segmentize(f.geom::geometry, 0.002)),
		        ('/long', st_makeline(st_startpoint(f.geom::geometry), st_segmentize(st_linesubstring(f.geom::geometry, 0.6, 1), 0.002)))) v(v, g)
		  where f.source_feed = 'edge'`)
	q := roads.ContextQuery{At: edgeAt, Now: time.Now(), Limit: 10000, CameraM: 5000}
	for _, r := range radii {
		q.Rules = append(q.Rules, roads.ContextNearRule{Kind: fmt.Sprintf("edge_%d", r), RadiusM: float64(r), Nearest: true})
	}
	rows := sameRows(t, cp.ReaderURL, roadContextWholeRegion, textOf(t, "api_road_context_near"), store.RoadContextArgs(q, []string{"edge"}))
	for _, r := range radii {
		for id, in := range map[string]bool{"/0.9999/0/75000": true, "/1.015/0/75000": false, "/0.9999/90/75000": true, "/1.001/45/20000": false, "/0.5/0/0": true, "/1.05/0/0": false} {
			id = fmt.Sprintf("%d%s", r, id)
			if got := slices.ContainsFunc(rows, func(row string) bool { return strings.Contains(row, id) }); got != in {
				t.Errorf("%s is listed: %v, want %v", id, got, in)
			}
		}
	}
}

// The long-lorry roads near a place are the same roads, with the same number
// of sections and nearest distance, as when each section was measured on the
// ellipsoid: roads with a single section at the edge of the radius, and roads
// with sections inside, across and outside of it.
func TestTheLongLorryRoadsAreTheSameAtTheEdgeOfTheirRadius(t *testing.T) {
	_, cp := private(t,
		`insert into public.lorry_long_network (source_feed, feature_key, layer, road, geom, first_seen_at, source_publisher)
		 `+edgeWith+`select 'lorry_bast_langlkw', w.road || '/' || l.f || '/' || l.az || '/' || l.half, (select layer from public.lorry_long_network limit 1), w.road, l.g::geography, now(), 'p'
		   from `+edgeLines(fmt.Sprint(roads.LorryLongNearM))+` l
		  cross join lateral (values ('alone ' || l.f || '/' || l.az || '/' || l.half), ('across ' || l.az || '/' || l.half), ('outside ' || (l.f > 0.995) || (l.f > 1) || l.half)) w(road)`)
	rows := sameRows(t, cp.ReaderURL, store.LegacyLorryLongNear(), textOf(t, "api_lorry_long_near"),
		[]any{edgeAt.Lon, edgeAt.Lat, float64(roads.LorryLongNearM), 10000, []string{"lorry_bast_langlkw"}})
	for road, in := range map[string]bool{"alone 0.9999/0/75000": true, "alone 1.0001/0/75000": false, "across 0/75000": true, "outside truetrue20000": false} {
		if got := slices.ContainsFunc(rows, func(row string) bool { return strings.Contains(row, road) }); got != in {
			t.Errorf("%s is listed: %v, want %v", road, got, in)
		}
	}
}
