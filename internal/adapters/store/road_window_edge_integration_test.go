//go:build integration

package store_test

import (
	"slices"
	"testing"
	"time"

	"github.com/mavrovde/viafrei-api/internal/domain/roads"
	"github.com/mavrovde/viafrei-api/internal/fixtures"
	"github.com/mavrovde/viafrei-api/internal/testkit/req"
)

// TestAWindowIsHalfOpen (mcp #290 B5): a situation that ends exactly at the
// window's start, or starts exactly at its end, does not overlap the window;
// one that starts at its start does.
func TestAWindowIsHalfOpen(t *testing.T) {
	req.Covers(t, "FR-ROAD-001", "FR-ROAD-002")
	start := time.Date(2101, 1, 10, 0, 0, 0, 0, time.UTC)
	end := start.Add(48 * time.Hour)
	st, _ := private(t, `insert into vf_seed.traffic_event (event_id, event_kind, road_ref, road_class, valid_from, valid_to, headline, source_ref,
    origin_key, published_at, recorded_at, changed_at)
  select v.id, 'other', 'L 1026', 'state', v.f::timestamptz, v.u::timestamptz, 'Baustelle', e.source_ref,
    substr(v.id, 11), '2100-12-01T00:00:00Z', '2100-12-01T00:00:00Z', '2100-12-01T00:00:00Z'
  from vf_seed.traffic_event e,
    (values ('`+fixtures.PlantedEvent("ev-w-before")+`', '2101-01-09T00:00:00Z', '2101-01-10T00:00:00Z'),
            ('`+fixtures.PlantedEvent("ev-w-at-start")+`', '2101-01-10T00:00:00Z', '2101-01-10T06:00:00Z'),
            ('`+fixtures.PlantedEvent("ev-w-after")+`', '2101-01-12T00:00:00Z', null)) v(id, f, u)
  where e.event_id = '`+fixtures.PlantedEvent("ev-u-kind")+`'`)
	q := roads.CorridorQuery{Road: "L1026", Unregistered: true, Class: roads.ClassState, Direction: roads.DirectionBoth,
		Filter: roads.Filter{MinSeverity: roads.SeverityInfo, From: start, Until: end}, Limit: 10}
	p, err := st.SituationsOnRoad(bounded(t), q, roads.Families{Roads: families(t, st, "roads")}, start.Add(-30*24*time.Hour))
	if err != nil || !slices.Equal(ids(p.Items), []string{fixtures.PlantedEvent("ev-w-at-start")}) {
		t.Errorf("the window keeps %v, %v", ids(p.Items), err)
	}
}
