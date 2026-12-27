//go:build integration

package store_test

import (
	"fmt"
	"slices"
	"testing"
	"time"

	"github.com/mavrovde/viafrei-api/internal/domain/access"
	"github.com/mavrovde/viafrei-api/internal/domain/geo"
	"github.com/mavrovde/viafrei-api/internal/domain/roads"
	"github.com/mavrovde/viafrei-api/internal/testkit/req"
)

// planned is a row of a motorway planning feed, on a point near kiel.
func planned(feed, id, kind string, lat float64, until string) string {
	return fmt.Sprintf(`insert into public.road_events (feed_key, source_id, publication_id, version, payload, event_type, road_number, geom, overall_start, overall_end, source_feed, first_seen_at, updated_at, last_seen_at)
		 values ('%[1]s', '%[1]s', '%[2]s', 1, '{"situationRecord": [{}]}', '%[3]s', 'A215', st_setsrid(st_makepoint(10.1200, %[4]g), 4326),
		         now() - interval '1 day', now() + interval '%[5]s', '%[1]s', now(), now(), now())`, feed, id, kind, lat, until)
}

// TestAWorkTwoListsPlanIsListedOnceNearAPlace: a motorway's planned work that
// one source publishes and another repeats (road_event_twins, or the same id) is
// listed and counted once near a place, now and over the days ahead, as the
// original, which names the copy's source. The copy stays where the original is
// not in the same answer.
func TestAWorkTwoListsPlanIsListedOnceNearAPlace(t *testing.T) {
	req.Covers(t, "FR-ROAD-003", "FR-ROAD-006")
	const (
		original, repeat = "roadworks_bast", "ald_14d"
		works, managed   = "MaintenanceWorks", "roadOrCarriagewayOrLaneManagement"
	)
	st, _ := private(t,
		planned(original, "pair", works, 54.3250, "3 days"), planned(repeat, "pair-copy", works, 54.3251, "3 days"),
		planned(original, "same", works, 54.3252, "3 days"), planned(repeat, "same", works, 54.3252, "3 days"),
		planned(original, "far", works, 54.4500, "3 days"), planned(repeat, "far-copy", works, 54.3253, "3 days"),
		planned(original, "over", works, 54.3254, "1 hour"), planned(repeat, "over-copy", works, 54.3254, "3 days"),
		planned(original, "closed", managed, 54.3255, "3 days"), planned(repeat, "closed-copy", works, 54.3255, "3 days"),
		`insert into public.road_event_twins (twin_id, origin_id, rule, score)
		 select c.id, o.id, 'asb_node', 3 from public.road_events c join public.road_events o on c.publication_id = o.publication_id || '-copy'`)
	now := time.Now()
	for _, c := range []struct {
		name   string
		fams   []string
		plans  []string
		filter roads.Filter
		limit  int
		want   []string
		counts map[string]int
	}{
		{name: "now", fams: []string{original, repeat}, want: []string{"closed+ald_14d", "far-copy", "over+ald_14d", "pair+ald_14d", "same+ald_14d"},
			counts: map[string]int{original: 4, repeat: 1}},
		{name: "past the limit", fams: []string{original, repeat}, limit: 1, want: []string{"pair+ald_14d"}, counts: map[string]int{original: 4, repeat: 1}},
		{name: "the original's source not read", fams: []string{repeat}, want: []string{"closed-copy", "far-copy", "over-copy", "pair-copy", "same"}, counts: map[string]int{repeat: 5}},
		{name: "the original outside the filter", fams: []string{original, repeat}, filter: roads.Filter{Kinds: []roads.Kind{roads.KindRoadworks}},
			want: []string{"closed-copy", "far-copy", "over+ald_14d", "pair+ald_14d", "same+ald_14d"}, counts: map[string]int{original: 3, repeat: 2}},
		{name: "ahead, a plan of any type is a work", fams: []string{original, repeat}, plans: []string{original, repeat},
			filter: roads.Filter{Kinds: []roads.Kind{roads.KindRoadworks}, Ahead: true, From: now.Add(24 * time.Hour), Until: now.Add(48 * time.Hour)},
			want:   []string{"closed+ald_14d", "far-copy", "over-copy", "pair+ald_14d", "same+ald_14d"}, counts: map[string]int{original: 3, repeat: 2}},
	} {
		t.Run(c.name, func(t *testing.T) {
			f, limit := c.filter, c.limit
			f.MinSeverity = roads.SeverityInfo
			if limit == 0 {
				limit = 50
			}
			p, err := st.SituationsNear(access.WithAudience(bounded(t), access.AudienceOwn), roads.AreaQuery{At: geo.Point{Lat: 54.3250, Lon: 10.1200}, RadiusM: 3000, Filter: f, Limit: limit},
				roads.Families{Roads: c.fams, MotorwayPlans: c.plans}, now)
			if err != nil {
				t.Fatal(err)
			}
			var got []string
			for _, v := range p.Items {
				id := v.OriginKey
				for _, a := range v.AlsoFrom {
					id += "+" + a
				}
				got = append(got, id)
				if c.plans != nil && v.Kind != roads.KindRoadworks {
					t.Errorf("%s ahead is of the kind %s", id, v.Kind)
				}
			}
			if slices.Sort(got); !slices.Equal(got, c.want) {
				t.Errorf("listed %v, want %v", got, c.want)
			}
			if fmt.Sprint(p.Counts) != fmt.Sprint(c.counts) {
				t.Errorf("counted %v, want %v", p.Counts, c.counts)
			}
		})
	}
}
