//go:build integration

package store_test

import (
	"maps"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/mavrovde/viafrei-api/internal/app/features"
	"github.com/mavrovde/viafrei-api/internal/domain/access"
	"github.com/mavrovde/viafrei-api/internal/domain/roads"
	"github.com/mavrovde/viafrei-api/internal/runtime/wire"
	"github.com/mavrovde/viafrei-api/internal/testkit/req"
)

// TestTheRoadworksAheadHoldEveryWorkTheRoadStatusNames: the roadworks ahead of
// a place (roadworks alone, over a window) and its road status over the same
// days hold the same works, a city's full closure and a motorway's planned
// works among them, whichever store holds them. What the road status alone names is a city's event that
// closes no road and a notice, which are no works (#599). Without a window,
// roadworks stay the kind alone: a closure is asked by its own kind.
func TestTheRoadworksAheadHoldEveryWorkTheRoadStatusNames(t *testing.T) {
	req.Covers(t, "FR-ROAD-003", "FR-ROAD-006")
	st, _ := private(t, append(domainSeed(citySeed()...),
		`insert into opendata_roadworks (source_feed, source_publisher, site_id, kind, title, closure, props, geom, anchor, content_hash,
		   first_seen_at, last_seen_at, starts_at, ends_at, place_text)
		 select 'kiel_baustellen', 'Synthetic city', v.id, v.kind, v.id, v.closure, '{}', p.g, p.g, md5(v.id), now(), now(),
		   now() - interval '1 hour', now() + interval '3 days', 'Holstenstraße'
		 from (values ('kiel-market', 'event', false), ('kiel-race', 'event', true), ('kiel-notice', 'message', false)) v(id, kind, closure),
		   (select st_setsrid(st_makepoint(10.1262, 54.3231), 4326) g) p`,
		work("bochum-baustellen", "kiel-domain-closed", "Bergstraße", "closed", "10.1190", "54.3240", yesterday, nextWeek, "", ""),
		work("bochum-baustellen", "kiel-domain-open", "Lorentzendamm", "restricted", "10.1200", "54.3260", yesterday, nextWeek, "", ""),
		`insert into vf_seed.source (source_ref, domain, licence_code, attribution_text, terms_url, use_classes, freshness_target_s, stale_after_s, register_version)
		 select 'roadworks_bast', 'roads', 'CC BY 4.0', 'Synthetic motorway plans.', 'https://example.org/plans', '{consumer,non_commercial,commercial}', 900, 2700, current_date
		 where not exists (select 1 from contract_sources where source_ref = 'roadworks_bast')`,
		`insert into public.road_events (feed_key, source_id, publication_id, version, payload, event_type, road_number, geom, overall_start, overall_end, source_feed, first_seen_at, updated_at, last_seen_at)
		 values ('roadworks_bast', 's', 'kiel-motorway', 1, '{"situationRecord": [{}]}', 'MaintenanceWorks', 'A215', st_setsrid(st_makepoint(10.1200, 54.3250), 4326),
		         now() - interval '1 day', now() + interval '3 days', 'roadworks_bast', now(), now(), now())`)...)
	reg, err := st.Register(bounded(t))
	if err != nil {
		t.Fatal(err)
	}
	var fams []string
	for _, r := range reg {
		fams = append(fams, r.Family)
	}
	k := access.Record{Plan: access.Plan{Name: "t", UseClass: "consumer", Tier: "standard", Sources: fams, Scopes: []access.Scope{"roads", "weather"}}}
	svc := features.New(features.Repositories{Register: st, Roads: st}, wire.FeatureSettings(readerConfig(t)), time.Now)
	now := time.Now()
	read := func(t *testing.T, ahead bool, kinds ...roads.Kind) map[string]roads.Kind {
		t.Helper()
		f := roads.Filter{MinSeverity: roads.SeverityInfo, Kinds: kinds}
		if ahead {
			f.From, f.Until, f.Ahead = now, now.Add(7*24*time.Hour), true
		}
		got, err := svc.RoadConditions(bounded(t), k, roads.AreaQuery{At: kiel, RadiusM: 3000, Filter: f, Limit: 50})
		if err != nil {
			t.Fatal(err)
		}
		out := map[string]roads.Kind{}
		for _, v := range got.Items {
			if strings.HasPrefix(v.OriginKey, "kiel-") {
				out[v.OriginKey] = v.Kind
			}
		}
		return out
	}
	t.Run("over the coming days", func(t *testing.T) {
		req.Covers(t, "FR-ROAD-003", "FR-ROAD-006")
		status, ahead := read(t, true), read(t, true, roads.KindRoadworks)
		if want := map[string]roads.Kind{"kiel-closure": roads.KindClosure, "kiel-race": roads.KindClosure, "kiel-domain-closed": roads.KindClosure,
			"kiel-works": roads.KindRoadworks, "kiel-domain-open": roads.KindRoadworks, "kiel-motorway": roads.KindRoadworks}; !maps.Equal(ahead, want) {
			t.Errorf("the roadworks ahead are %v, want %v", ahead, want)
		}
		var alone []string
		for id := range status {
			if _, ok := ahead[id]; !ok {
				alone = append(alone, id)
			}
		}
		if slices.Sort(alone); len(status) != 8 || !slices.Equal(alone, []string{"kiel-market", "kiel-notice"}) {
			t.Errorf("the road status alone names %v of %v, want the event that closes no road and the notice", alone, status)
		}
	})
	t.Run("one kind asked", func(t *testing.T) {
		req.Covers(t, "FR-ROAD-003", "FR-ROAD-006")
		if inForce := read(t, false, roads.KindRoadworks); len(inForce) != 3 || inForce["kiel-works"] == "" || inForce["kiel-domain-open"] == "" {
			t.Errorf("the roadworks in force: %v", inForce)
		}
		if closed := read(t, true, roads.KindClosure); len(closed) != 3 {
			t.Errorf("the closures ahead: %v", closed)
		}
	})
}
