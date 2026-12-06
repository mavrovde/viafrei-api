//go:build integration

package store_test

import (
	"context"
	"testing"
	"time"

	"github.com/mavrovde/viafrei-api/internal/adapters/store"
	"github.com/mavrovde/viafrei-api/internal/domain/roads"
)

// plansSeed is A101's switched detour and two plans of the planning
// source: one at junction Sausneskamp's point with its works name, one
// with no point; the strategy and planning sources checked now, the
// Bavarian strategy source a day ago.
var plansSeed = []string{
	`insert into public.road_events (feed_key, source_id, publication_id, version, payload, event_type, road_number, overall_start, overall_end, source_feed, first_seen_at, updated_at, last_seen_at, geom)
	 values ('routing_bab', 'r', 'g1', 1, '{"situationRecord": [{"alternativeRoute": [{"roadNumber": {"#text": "A92"}}], "generalPublicComment": [{"comment": [{"values": [{"value": [{"#text": "Umleitung - null"}]}]}]}]}]}',
	         'reroutingManagement', 'A101', now() - interval '1 hour', now() + interval '1 hour', 'routing_bab', now(), now(), now(), null),
	        ('roadworks_akd', 'a', 'p1', 1, '{"situationRecord": [{}]}', 'MaintenanceWorks', 'A101', now() + interval '1 day', now() + interval '2 days', 'roadworks_akd', now(), now(), now(),
	         st_setsrid(st_makepoint(12.273215, 50.840925), 4326)),
	        ('roadworks_akd', 'a', 'p2', 1, '{"situationRecord": [{}]}', 'MaintenanceWorks', 'A101', now() - interval '1 hour', now() + interval '1 hour', 'roadworks_akd', now(), now(), now(), null)`,
	`insert into public.feed_catalog (feed_key, provider, display_name, licence_id, cadence_s) select k, 'p', k, (select licence_id from public.feed_catalog limit 1), 300
	   from unnest(array['routing_bab', 'routing_bayern', 'roadworks_akd']) k on conflict (feed_key) do update set cadence_s = 300, closed_at = null`,
	`insert into control.feed_state (ledger, key, updated_at, last_success_at) values ('feed', 'routing_bab', now(), now()), ('feed', 'roadworks_akd', now(), now()),
	        ('feed', 'routing_bayern', now(), now() - interval '1 day')
	 on conflict (ledger, key) do update set last_success_at = excluded.last_success_at`,
}

// The motorway's plans: the current sources' strategy and plans, the stale
// source named, the plans placed on the register when asked; a road with
// no register places nothing; no source reads nothing; every statement's
// fault fails the read.
func TestMotorwayPlansReadTheStrategiesAndPlans(t *testing.T) {
	st, pdb := private(t, plansSeed...)
	now := time.Now()
	fams := roads.PlanReadFamilies()
	r, err := st.MotorwayPlans(bounded(t), "A101", fams, now, true)
	if err != nil || len(r.Rows) != 3 || len(r.Stale) != 1 || r.Stale[0].Family != "routing_bayern" || r.Register == nil {
		t.Fatalf("read %+v %v", r, err)
	}
	p := roads.MotorwayPlansOf(r.Rows, r.Stale, r.Register)
	if len(p.Strategies) != 1 || *p.Strategies[0].Words != "Umleitung" || *p.Strategies[0].Via != "A92" || len(p.Plans) != 2 || p.More != 0 || !p.Placed {
		t.Fatalf("judged %+v", p)
	}
	byID := map[string]roads.Plan{}
	for _, x := range p.Plans {
		byID[x.ID] = x
	}
	if at := byID["a#p1"]; at.Now || at.At == nil || !at.Place.Placed() || at.Place.From.Code != 1001 || at.Facts == nil {
		t.Errorf("at the junction: %+v", at)
	}
	if at := byID["a#p1"]; at.Place.By != "viafrei" || at.Place.Point == nil || at.Direction.Kind != "unknown" || at.Place.Land == nil || *at.Place.Land != "07" {
		t.Errorf("placed by %q, point %v, direction %+v, land %v", at.Place.By, at.Place.Point, at.Direction, at.Place.Land)
	}
	if loose := byID["a#p2"]; !loose.Now || loose.At != nil || loose.Place.Placed() {
		t.Errorf("no point: %+v", loose)
	}
	if r, err = st.MotorwayPlans(bounded(t), "A101", fams, now, false); err != nil || r.Register != nil || len(r.Rows) != 3 {
		t.Errorf("not placed: %+v %v", r, err)
	}
	if r, err = st.MotorwayPlans(bounded(t), "A99", fams, now, true); err != nil || r.Register != nil || len(r.Rows) != 0 {
		t.Errorf("no register: %+v %v", r, err)
	}
	if r, err = st.MotorwayPlans(bounded(t), "A101", []string{"routing_bayern"}, now, true); err != nil || r.Rows != nil || len(r.Stale) != 1 {
		t.Errorf("no current source: %+v %v", r, err)
	}
	if r, err = st.MotorwayPlans(bounded(t), "A101", nil, now, true); err != nil || r.Rows != nil || r.Stale != nil {
		t.Errorf("no source: %+v %v", r, err)
	}
	fst, f := faultyOn(t, pdb.ReaderURL)
	failEach(t, fst, f, "MotorwayPlans", func(ctx context.Context, s *store.Store) error {
		_, err := s.MotorwayPlans(ctx, "A101", fams, now, true)
		return err
	})
}
