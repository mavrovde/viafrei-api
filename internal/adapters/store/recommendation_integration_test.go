//go:build integration

package store_test

import (
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/mavrovde/viafrei-api/internal/domain/ampel"
	"github.com/mavrovde/viafrei-api/internal/domain/geo"
	"github.com/mavrovde/viafrei-api/internal/domain/roads"
	"github.com/mavrovde/viafrei-api/internal/testkit/req"
)

// TestASwitchedStrategyIsARecommendation: what a source of
// strategies publishes is a kind of its own, listed near a place under it and
// never as a restriction, and gives the lamp nothing; the same record type of
// another source stays a restriction, and another type of the strategy source
// keeps its kind. Its public id names no source and is read by it.
func TestASwitchedStrategyIsARecommendation(t *testing.T) {
	req.Covers(t, "FR-ROAD-002", "FR-ROAD-006")
	event := func(source, id, kind string) string {
		return "('" + source + "', 'rec', '" + id + "', 1, '{}', '" + kind + "', 'B999', now() - interval '1 hour', now() + interval '1 hour', '" + source +
			"', now(), now(), now(), st_setsrid(st_makepoint(4.71, 54.71), 4326))"
	}
	st, _ := private(t, `insert into public.road_events (feed_key, source_id, publication_id, version, payload, event_type, road_number, overall_start, overall_end, source_feed, first_seen_at, updated_at, last_seen_at, geom) values `+
		strings.Join([]string{event("routing_bab", "fair", "generalNetworkManagement"), event("nms_events", "limit", "generalNetworkManagement"), event("routing_bab", "works", "maintenanceWorks")}, ", "))
	fams := []string{"routing_bab", "nms_events"}
	since := time.Now().Add(-time.Hour)
	list, err := st.Situations(bounded(t), []string{"datex:rec:fair", "datex:rec:limit", "datex:rec:works"}, fams, since)
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]roads.Situation{}
	for _, v := range list {
		got[v.Family+" "+v.OriginKey] = v
	}
	if len(got) != 3 {
		t.Fatalf("read %+v", list)
	}
	rec := got["routing_bab fair"]
	if rec.Kind != roads.KindRecommendation || rec.Severity != roads.MapSeverity("info") || got["nms_events limit"].Kind != roads.KindRestriction || got["routing_bab works"].Kind != roads.KindRoadworks {
		t.Errorf("kinds %+v", got)
	}
	near := func(kinds ...roads.Kind) []string {
		p, err := st.SituationsNear(bounded(t), roads.AreaQuery{At: geo.Point{Lat: 54.71, Lon: 4.71}, RadiusM: 500, Limit: 10, Filter: roads.Filter{Kinds: kinds, Listed: roads.AreaKinds}}, roads.Families{Roads: fams}, time.Now())
		if err != nil {
			t.Fatal(err)
		}
		var out []string
		for _, v := range p.Items {
			out = append(out, v.Family+" "+v.OriginKey)
		}
		slices.Sort(out)
		if len(kinds) == 0 {
			if n := len(p.Messages); n != 3 || p.Counts["routing_bab"] != 2 {
				t.Errorf("messages %+v, counts %v", p.Messages, p.Counts)
			}
			if a := roads.AccountOf(p.Messages, nil, []ampel.SightEntry{}); len(a.Reasons) != 1 || a.Reasons[0].Count != 2 {
				t.Errorf("the lamp rests on %+v", a.Reasons)
			}
		}
		return out
	}
	if v := near(); len(v) != 3 {
		t.Errorf("listed %v", v)
	}
	if v := near(roads.KindRestriction); !slices.Equal(v, []string{"nms_events limit"}) {
		t.Errorf("restrictions %v", v)
	}
	if v := near(roads.KindRecommendation); !slices.Equal(v, []string{"routing_bab fair"}) {
		t.Errorf("recommendations %v", v)
	}
	id := rec.PublicID()
	if strings.Contains(id, "routing") || strings.Contains(id, "rec:") || !roads.IsRecommendationID(id) {
		t.Errorf("public id %q", id)
	}
	if v, err := st.Situation(bounded(t), id, fams, since); err != nil || v.OriginKey != "fair" || v.Family != "routing_bab" {
		t.Errorf("by its public id: %+v %v", v, err)
	}
	for _, x := range []struct {
		id   string
		fams []string
	}{{id, []string{"nms_events"}}, {roads.RecommendationID("x:none"), fams}} {
		if _, err := st.Situation(bounded(t), x.id, x.fams, since); !errors.Is(err, roads.ErrUnknownSituation) {
			t.Errorf("%s of %v: %v", x.id, x.fams, err)
		}
	}
}
