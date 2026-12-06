//go:build integration

package store_test

import (
	"context"
	"slices"
	"strconv"
	"testing"
	"time"

	"github.com/mavrovde/viafrei-api/internal/adapters/store"
	"github.com/mavrovde/viafrei-api/internal/domain/access"
	"github.com/mavrovde/viafrei-api/internal/domain/roads"
)

// contextSeed is, at A101's junction Sausneskamp, a border crossing on the
// road and one on another road; two pieces of one signed detour route, a
// second route 5 km off the line, one closed and one whose period has not
// begun; and a detour of a source not checked within its cadences.
func contextSeed() []string {
	pt := func(dLat float64) string {
		return "st_setsrid(st_makepoint(12.273215, " + strconv.FormatFloat(50.840925+dLat, 'f', -1, 64) + "), 4326)"
	}
	row := func(feed, id, kind, name, ref, props, geom, closed string) string {
		return `insert into public.road_context_features (source_feed, source_publisher, feature_id, kind, variant, name, ref, props, geom, anchor, content_hash, first_seen_at, last_seen_at, closed_at)
		  values ('` + feed + `', 'p', '` + id + `', '` + kind + `', '` + map[string]string{roads.BorderKind: "motorway", roads.MotorwayDetourKind: "signed"}[kind] + `', '` + name + `', ` + ref + `, '` + props + `', ` + geom + `, ` + geom + `, 'h` + id + `', now(), now(), ` + closed + `)`
	}
	rows := append(publisherFeed(roads.BorderFamily, "1 minute"), publisherFeed(roads.MotorwayDetourFamily, "1 minute")...)
	rows = append(rows, publisherFeed("stale_detours", "2 hours")...)
	return append(rows,
		row(roads.BorderFamily, "b1", roads.BorderKind, "Grenze", "'A101'", "{}", pt(0.001), "null"),
		row(roads.BorderFamily, "b2", roads.BorderKind, "Andere", "'A4'", "{}", pt(0.001), "null"),
		row(roads.MotorwayDetourFamily, "d1", roads.MotorwayDetourKind, "U 1", "null", "{}", pt(0.002), "null"),
		row(roads.MotorwayDetourFamily, "d2", roads.MotorwayDetourKind, "U 1", "null", "{}", pt(0.004), "null"),
		row(roads.MotorwayDetourFamily, "d3", roads.MotorwayDetourKind, "U 2", "null", "{}", pt(0.045), "null"),
		row(roads.MotorwayDetourFamily, "d4", roads.MotorwayDetourKind, "U 3", "null", "{}", pt(0.002), "now()"),
		row(roads.MotorwayDetourFamily, "d5", roads.MotorwayDetourKind, "U 4", "null", `{"valid_from": "2999-01-01"}`, pt(0.002), "null"),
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
	fams := []string{roads.BorderFamily, roads.MotorwayDetourFamily, "stale_detours"}
	r, err := st.MotorwayContext(ctx, "A101", fams, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	var ids []string
	for _, row := range r.Rows {
		ids = append(ids, row.ID)
	}
	if !slices.Equal(ids, []string{"b1", "d1"}) || r.Rows[0].Kind != roads.BorderKind || *r.Rows[0].Name != "Grenze" || r.Rows[1].DistanceM < 200 || r.Rows[1].LastSeenAt.Location() != time.UTC {
		t.Fatalf("rows %v %+v", ids, r.Rows)
	}
	if len(r.Lands) == 0 || len(r.Exits) == 0 || r.Exits[0].Order == nil {
		t.Errorf("lands %v exits %+v", r.Lands, r.Exits)
	}
	b, d := roads.ContextAlong(r)
	if b.Outcome != roads.OutcomeOK || b.Items[0].Junction == nil || d.Outcome != roads.OutcomeOK {
		t.Errorf("judged %+v %+v", b, d)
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
