//go:build integration

package store_test

import (
	"context"
	"errors"
	"slices"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/mavrovde/viafrei-api/internal/adapters/store"
	"github.com/mavrovde/viafrei-api/internal/domain/geo"
	"github.com/mavrovde/viafrei-api/internal/domain/roads"
	"github.com/mavrovde/viafrei-api/internal/testkit/req"
)

// a101Exits are road A101's junctions in the order of its register (each
// with its order), as listMotorways gives them.
func a101Exits(t *testing.T, st *store.Store, fams []string) []roads.Junction {
	t.Helper()
	ms, _, _, err := st.Motorways(bounded(t), roads.CatalogueQuery{Road: "A101", Limit: 1}, fams, time.Now())
	if err != nil || len(ms) != 1 {
		t.Fatalf("A101: %+v %v", ms, err)
	}
	var out []roads.Junction
	for _, j := range ms[0].Exits {
		if j.Order != nil {
			out = append(out, j)
		}
	}
	slices.SortFunc(out, func(a, b roads.Junction) int { return *a.Order - *b.Order })
	return out
}

// inStretchOf is the junction order nearest p within 15 km, the later on a
// tie (the platform's junctionOf), lying in lo..hi.
func inStretchOf(exits []roads.Junction, p *geo.Point, lo, hi int) bool {
	if p == nil {
		return false
	}
	at := roads.NearestJunction(exits, *p)
	return at >= 0 && *exits[at].Order >= lo && *exits[at].Order <= hi
}

// TestAStretchKeepsTheSituationsAtItsJunctions: between two exits of a
// registered motorway, the situations listed and counted, and the lamp's
// messages and Länder, are those placed at a junction of the stretch; the
// whole road's stretch is the road; an exit that is no junction of the
// road is refused.
func TestAStretchKeepsTheSituationsAtItsJunctions(t *testing.T) {
	req.Covers(t, "FR-ROAD-003")
	st := seeded(t)
	now, _ := busiest(t)
	fams := families(t, st, "roads")
	exits := a101Exits(t, st, fams)
	if len(exits) < 3 {
		t.Fatalf("A101's register holds %d junctions", len(exits))
	}
	q := roads.CorridorQuery{Road: "A101", Direction: roads.DirectionBoth, Filter: roads.Filter{MinSeverity: roads.SeverityInfo}, Limit: 100}
	whole, err := st.SituationsOnRoad(bounded(t), q, onRoads(fams), now)
	if err != nil || len(whole.Items) == 0 {
		t.Fatalf("the road: %d %v", len(whole.Items), err)
	}
	// A stretch that keeps some of the road's situations and not all.
	split := false
	for k := 1; k < len(exits)-1; k++ {
		for _, ends := range [][2]int{{0, k}, {k, len(exits) - 1}} {
			lo, hi := *exits[ends[0]].Order, *exits[ends[1]].Order
			var want []string
			for _, s := range whole.Items {
				if inStretchOf(exits, s.Location, lo, hi) {
					want = append(want, s.ID)
				}
			}
			sq := q
			// named the other way round: the road's order decides
			sq.Stretch = &roads.StretchQuery{From: exits[ends[1]].ID, To: exits[ends[0]].ID}
			p, err := st.SituationsOnRoad(bounded(t), sq, onRoads(fams), now)
			if err != nil {
				t.Fatal(err)
			}
			if got := ids(p.Items); !slices.Equal(got, want) && (len(got) > 0 || len(want) > 0) {
				t.Errorf("%d to %d: %v, want %v", lo, hi, got, want)
			}
			n := 0
			for _, c := range p.Counts {
				n += c
			}
			if n != len(want) || len(p.Messages) > len(whole.Messages) || len(p.States) == 0 || len(p.States) > len(whole.States) {
				t.Errorf("%d to %d: counts %v, %d messages of %d, states %v of %v", lo, hi, p.Counts, len(p.Messages), len(whole.Messages), p.States, whole.States)
			}
			for _, s := range p.Items {
				if !hasMessage(p.Messages, s) {
					t.Errorf("the message of %s missing from the stretch's lamp", s.ID)
				}
			}
			split = split || (len(want) > 0 && len(want) < len(whole.Items))
		}
	}
	if !split {
		t.Error("no stretch of A101 split its situations: the test proves nothing")
	}
	// The whole road named as a stretch is the road.
	sq := q
	sq.Stretch = &roads.StretchQuery{From: exits[0].ID, To: exits[len(exits)-1].ID}
	if p, err := st.SituationsOnRoad(bounded(t), sq, onRoads(fams), now); err != nil || !slices.Equal(ids(p.Items), ids(whole.Items)) {
		t.Errorf("the whole road: %v %v", ids(p.Items), err)
	}
	for _, bad := range []roads.StretchQuery{{From: "58:1:999999"}, {To: exits[0].ID + "0"}} {
		sq.Stretch = &bad
		if _, err := st.SituationsOnRoad(bounded(t), sq, onRoads(fams), now); !errors.Is(err, roads.ErrUnknownExit) {
			t.Errorf("%+v: %v", bad, err)
		}
	}
	// A road the register does not hold has no exit to name.
	if _, err := st.SituationsOnRoad(bounded(t), roads.CorridorQuery{Road: "B9", Unregistered: true, Class: roads.ClassFederal, Direction: roads.DirectionBoth, Limit: 5,
		Stretch: &roads.StretchQuery{From: exits[1].ID}}, onRoads(fams), now); !errors.Is(err, roads.ErrUnknownExit) {
		t.Errorf("an unregistered road: %v", err)
	}
}

// roadStretch is a road's motorway junctions in location-code order, as a
// stretch's arguments carry them: latitudes, longitudes and codes.
type roadStretch struct {
	lats, lons []float64
	codes      []int32
}

// stretchOf reads ref's junctions (none for a road the table lacks).
func stretchOf(t *testing.T, ctx context.Context, c *pgx.Conn, ref string) roadStretch {
	t.Helper()
	var out roadStretch
	rows, _ := c.Query(ctx, `select st_y(geom::geometry), st_x(geom::geometry), lcd from public.tmc_locations
		where upper(replace(road_number, ' ', '')) = $1 and cid = 58 and tabcd = 1 and tcd = 1 and geom is not null and name is not null
		order by lcd`, ref)
	defer rows.Close()
	for rows.Next() {
		var lat, lon float64
		var lcd int32
		if err := rows.Scan(&lat, &lon, &lcd); err != nil {
			t.Fatal(err)
		}
		out.lats, out.lons, out.codes = append(out.lats, lat), append(out.lons, lon), append(out.codes, lcd)
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	if out.lats == nil {
		out.lats, out.lons, out.codes = []float64{}, []float64{}, []int32{}
	}
	return out
}

// stretchBounds are the bounds a case asks of a road of n junctions: all
// of them, its first half, and an empty stretch.
func stretchBounds(n int) [][2]int32 {
	return [][2]int32{{1, int32(max(1, n))}, {1, int32(max(1, n/2))}, {2, 1}}
}

// onStretchRoads are a road case's argument set on its own road and on
// A101, a motorway the fixture holds junctions and situations of; ref the
// index of the road's argument.
func onStretchRoads(a []any, ref int) [][]any {
	b := with(a)
	b[ref] = "A101"
	return [][]any{a, b}
}

// The stretch statements' cases are those of the road's statements, each
// with the road's junctions and the bounds of its first half and of none.
func roadSituationStretchCases(t *testing.T, ctx context.Context, c *pgx.Conn) [][]any {
	var out [][]any
	for _, base := range roadSituationCases(t, ctx, c) {
		for _, a := range onStretchRoads(base, 7) {
			r := stretchOf(t, ctx, c, a[7].(string))
			for _, b := range stretchBounds(len(r.codes)) {
				out = append(out, with(a, r.lats, r.lons, b[0], b[1]))
			}
		}
	}
	return out
}

func roadMessageStretchCases(t *testing.T, ctx context.Context, c *pgx.Conn) [][]any {
	var out [][]any
	for _, base := range roadMessageCases(t, ctx, c) {
		for _, a := range onStretchRoads(base, 2) {
			r := stretchOf(t, ctx, c, a[2].(string))
			for _, b := range stretchBounds(len(r.codes)) {
				out = append(out, with(a, r.lats, r.lons, b[0], b[1]))
			}
		}
	}
	return out
}

func lampRoadStretchCases(t *testing.T, ctx context.Context, c *pgx.Conn) [][]any {
	var out [][]any
	for _, a := range lampRoadCases(t, ctx, c) {
		r := stretchOf(t, ctx, c, a[2].(string))
		out = append(out, with(a, r.codes[:len(r.codes)/2]), with(a, []int32{}))
	}
	return out
}

func statesRoadStretchCases(t *testing.T, ctx context.Context, c *pgx.Conn) [][]any {
	var out [][]any
	for _, a := range statesRoadCases(t, ctx, c) {
		r := stretchOf(t, ctx, c, a[0].(string))
		out = append(out, with(a, r.codes[:len(r.codes)/2]), with(a, []int32{}))
	}
	return out
}
