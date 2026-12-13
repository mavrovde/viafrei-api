//go:build integration

package store_test

import (
	"context"
	"math"
	"testing"

	"github.com/mavrovde/viafrei-api/internal/adapters/store"
	"github.com/mavrovde/viafrei-api/internal/domain/geo"
	"github.com/mavrovde/viafrei-api/internal/domain/places"
	"github.com/mavrovde/viafrei-api/internal/testkit/req"
)

// positionSeed: far from the fixture's rows, a boundary piece (a box of
// 0.4 degrees around 30 E, 40 N) and a keyed Gemeinde 0.1 degrees north of
// its centre, a closed one nearer and one without a key nearer still.
var positionSeed = []string{
	landArea("bayern", 990001, 30, 40),
	`insert into public.gazetteer_places (kind, name, name_norm, source_id, external_id, admin_code, geom, closed_at) values
	 ('city', 'Nordort', 'nordort', 'bkg_gvisys', 'p-09990001', '09990001', st_setsrid(st_makepoint(30, 40.1), 4326)::geography, null),
	 ('city', 'Altort', 'altort', 'bkg_gvisys', 'p-09990002', '09990002', st_setsrid(st_makepoint(30, 40.05), 4326)::geography, '2100-01-01T00:00:00Z'),
	 ('city', 'Ohnekey', 'ohnekey', 'bkg_gvisys', 'p-0999', '0999', st_setsrid(st_makepoint(30, 40.02), 4326)::geography, null)`,
}

// TestAPositionIsJudgedByTheBoundaryAndTheNearestGemeinde: the facts a
// position is judged by are the boundary's (loaded, holding the position)
// and the open keyed Gemeinde nearest it within 50 km; with no boundary
// loaded only the Gemeinde is read.
func TestAPositionIsJudgedByTheBoundaryAndTheNearestGemeinde(t *testing.T) {
	req.Covers(t, "FR-ROAD-001")
	st, cp := private(t, positionSeed...)
	// Each read is held to its own bound (TST-012): one clock over every
	// read ran out under load and refused the later ones before they began.
	ctx := func() context.Context { return bounded(t) }
	near := func(f places.PositionFacts, m float64) bool {
		return f.NearestM != nil && math.Abs(*f.NearestM-m) < 100
	}
	f, err := st.PositionFacts(ctx(), geo.Point{Lat: 40, Lon: 30})
	if err != nil || !f.Loaded || !f.Inside || !near(f, 11100) || !f.InGermany() {
		t.Fatalf("inside: %+v %v", f, err)
	}
	// Outside the box, the Gemeinde within reach.
	if f, err = st.PositionFacts(ctx(), geo.Point{Lat: 40.3, Lon: 30}); err != nil || !f.Loaded || f.Inside || !near(f, 22200) || f.InGermany() {
		t.Fatalf("outside: %+v %v", f, err)
	}
	// No Gemeinde within 50 km.
	if f, err = st.PositionFacts(ctx(), geo.Point{Lat: 41, Lon: 30}); err != nil || f.Inside || f.NearestM != nil {
		t.Fatalf("far: %+v %v", f, err)
	}
	none, _ := private(t, append([]string{`delete from public.osm_boundary_de`}, positionSeed[1])...)
	if f, err = none.PositionFacts(ctx(), geo.Point{Lat: 40.05, Lon: 30}); err != nil || f.Loaded || f.Inside || !near(f, 5550) || !f.InGermany() {
		t.Fatalf("no boundary: %+v %v", f, err)
	}
	// A chosen Gemeinde: its centroid, never a closed or unkeyed one.
	if p, err := st.GemeindeCentroid(ctx(), "09990001"); err != nil || p == nil || *p != (geo.Point{Lat: 40.1, Lon: 30}) {
		t.Fatalf("by key: %v %v", p, err)
	}
	for _, ags := range []string{"09990002", "0999", "09990003"} {
		if p, err := st.GemeindeCentroid(ctx(), ags); err != nil || p != nil {
			t.Fatalf("%s: %v %v", ags, p, err)
		}
	}
	fst, fl := faultyOn(t, cp.ReaderURL)
	failEach(t, fst, fl, "PositionFacts", func(ctx context.Context, s *store.Store) error {
		_, err := s.PositionFacts(ctx, geo.Point{Lat: 40, Lon: 30})
		return err
	})
	failEach(t, fst, fl, "GemeindeCentroid", func(ctx context.Context, s *store.Store) error {
		_, err := s.GemeindeCentroid(ctx, "09990001")
		return err
	})
}
