//go:build integration

package store_test

import (
	"context"
	"maps"
	"testing"
	"time"

	"github.com/mavrovde/viafrei-api/internal/adapters/store"
	"github.com/mavrovde/viafrei-api/internal/domain/access"
	"github.com/mavrovde/viafrei-api/internal/domain/catalogue"
	"github.com/mavrovde/viafrei-api/internal/domain/geo"
	"github.com/mavrovde/viafrei-api/internal/domain/roads"
	"github.com/mavrovde/viafrei-api/internal/testkit/req"
)

// codePlacedSeed is, of a publisher of messages and of one of plans, a work
// at the point of a location code and one 30 metres beside it, on A101.
func codePlacedSeed() []string {
	const code = `(select geom::geometry from public.tmc_locations where cid = 58 and tabcd = 1 and lcd = 1001)`
	const beside = `(select st_project(geom, 30, 0)::geometry from public.tmc_locations where cid = 58 and tabcd = 1 and lcd = 1001)`
	rows := append(publisherFeed("traffic_sh", "1 minute"), publisherFeed("roadworks_akd", "1 minute")...)
	for _, family := range []string{"traffic_sh", "roadworks_akd"} {
		rows = append(rows,
			publisherEvent(family, "coded", "constructionWorks", `'{"situationRecord": [{}]}'::jsonb`, "geom = "+code, "road_number = 'A101'"),
			publisherEvent(family, "stated", "constructionWorks", `'{"situationRecord": [{}]}'::jsonb`, "geom = "+beside, "road_number = 'A101'"))
	}
	return rows
}

// TestARoadWorkPlacedByACodeSaysSo: a road work whose point is that of the
// location code its publisher gives is marked in every read that answers its
// point, one with a point of its own in none; with the list's points kept
// beside the road shapes and with them read at each call.
func TestARoadWorkPlacedByACodeSaysSo(t *testing.T) {
	req.Covers(t, "FR-ROAD-002")
	_, pdb := private(t, codePlacedSeed()...)
	fams := []string{"traffic_sh", "roadworks_akd"}
	page := catalogue.RoadPage{Key: "A101"}
	situations := func(list []roads.Situation) map[string]bool {
		out := map[string]bool{}
		for _, v := range list {
			if v.Family == "traffic_sh" {
				out[v.OriginKey] = v.ByCode
			}
		}
		return out
	}
	reads := map[string]func(context.Context, *store.Store) (map[string]bool, error){
		"situations near a point": func(ctx context.Context, st *store.Store) (map[string]bool, error) {
			p, err := st.SituationsNear(ctx, roads.AreaQuery{At: geo.Point{Lat: 50.840925, Lon: 12.273215}, RadiusM: 1000, Limit: 50}, roads.Families{Roads: fams}, time.Now())
			return situations(p.Items), err
		},
		"situation by id": func(ctx context.Context, st *store.Store) (map[string]bool, error) {
			out := map[string]bool{}
			for _, id := range []string{"coded", "stated"} {
				v, err := st.Situation(ctx, "datex:traffic_sh:"+id, fams, time.Time{})
				if err != nil {
					return nil, err
				}
				out[id] = v.ByCode
			}
			return out, nil
		},
		"situations by id": func(ctx context.Context, st *store.Store) (map[string]bool, error) {
			list, err := st.Situations(ctx, []string{"datex:traffic_sh:coded", "datex:traffic_sh:stated"}, fams, time.Time{})
			return situations(list), err
		},
		"road page": func(ctx context.Context, st *store.Store) (map[string]bool, error) {
			list, err := st.RoadSituations(ctx, page, []string{"traffic_sh"}, time.Now(), 40)
			out := map[string]bool{}
			for _, v := range list {
				out[v.PublicationID] = v.ByCode
			}
			return out, err
		},
		"messages along": func(ctx context.Context, st *store.Store) (map[string]bool, error) {
			r, err := st.MotorwayMessages(ctx, "A101", []string{"traffic_sh"}, time.Now())
			out := map[string]bool{}
			for _, v := range r.Rows {
				out[v.SourceKey] = v.ByCode
			}
			return out, err
		},
		"reports now": func(ctx context.Context, st *store.Store) (map[string]bool, error) {
			list, err := st.NowReports(ctx, []string{"traffic_sh"}, time.Now())
			out := map[string]bool{}
			for _, v := range list {
				out[v.SourceKey] = v.ByCode
			}
			return out, err
		},
		"plans": func(ctx context.Context, st *store.Store) (map[string]bool, error) {
			r, err := st.MotorwayPlans(ctx, "A101", []string{"roadworks_akd"}, time.Now(), true)
			out := map[string]bool{}
			for _, v := range r.Rows {
				out[v.PublicationID] = v.ByCode
			}
			return out, err
		},
	}
	fst, f := faultyOn(t, pdb.ReaderURL) // no snapshot: the list's points are read at each call
	// The road shapes' own read hands the list's points over, and fails with
	// them; what it kept answers without the statement.
	kst, kf := faultyOn(t, pdb.ReaderURL, "VFAPI_DB_ROAD_SNAPSHOT_TTL=10m", "VFAPI_DB_ROAD_STALE_FOR=1h")
	kf.armNamed("api_code_points")
	if err := kst.WarmRoads(lapped(t)); err == nil || !kf.hasFired() {
		t.Errorf("the road shapes were kept without the list's points: %v", err)
	}
	kf.arm(0)
	if err := kst.WarmRoads(lapped(t)); err != nil {
		t.Fatal(err)
	}
	kf.armNamedAt("api_code_points", 0)
	for name, read := range reads {
		t.Run(name, func(t *testing.T) {
			for how, s := range map[string]*store.Store{"kept": kst, "read": fst} {
				got, err := read(access.WithAudience(bounded(t), access.AudienceOwn), s)
				if want := map[string]bool{"coded": true, "stated": false}; err != nil || !maps.Equal(got, want) {
					t.Errorf("%s: by a code %v, want %v (%v)", how, got, want, err)
				}
			}
			f.armNamed("api_code_points")
			_, err := read(access.WithAudience(bounded(t), access.AudienceOwn), fst)
			fired := f.hasFired()
			f.arm(0)
			if !fired || err == nil {
				t.Errorf("the list's points unread (%v): the read answered %v", fired, err)
			}
		})
	}
	if n := kf.runsOf(); n != 0 {
		t.Errorf("the list's points were read %d times beside the kept ones", n)
	}
	// A list that cannot be read fails its own answer.
	f.armNamed("api_now_reports")
	if _, err := fst.NowReports(bounded(t), []string{"traffic_sh"}, time.Now()); err == nil || !f.hasFired() {
		t.Errorf("the reports unread answered %v", err)
	}
	f.arm(0)
}

// TestTheRoadOperatorsPointsAreItsOwn: a work of the motorway operator that
// lies at the very point of a location code is not marked, for the operator
// gives its points itself; a publisher's work at the same point, in the same
// answer, is.
func TestTheRoadOperatorsPointsAreItsOwn(t *testing.T) {
	req.Covers(t, "FR-ROAD-002")
	st, _ := private(t, append(codePlacedSeed(), `insert into public.autobahn_events (observed_at, road, kind, ext_id, title, subtitle, geom, source)
		 select now() - interval '1 minute', 'A101', 'roadworks', 'operators', 'A101 | AS Eins - AS Zwei', 'Nord -> Süd', geom, 'autobahn'
		   from public.tmc_locations where cid = 58 and tabcd = 1 and lcd = 1001`)...)
	fams := []string{"traffic_sh", roads.MotorwayFamily}
	want := map[string]bool{"traffic_sh": true, roads.MotorwayFamily: false}
	t.Run("situations near a point", func(t *testing.T) {
		req.Covers(t, "FR-ROAD-002")
		p, err := st.SituationsNear(access.WithAudience(bounded(t), access.AudienceOwn), roads.AreaQuery{At: geo.Point{Lat: 50.840925, Lon: 12.273215}, RadiusM: 10, Limit: 50}, roads.Families{Roads: fams}, time.Now())
		got := map[string]bool{}
		for _, v := range p.Items {
			got[v.Family] = v.ByCode
		}
		if err != nil || !maps.Equal(got, want) {
			t.Errorf("by a code %v, want %v (%v)", got, want, err)
		}
	})
	t.Run("reports now", func(t *testing.T) {
		req.Covers(t, "FR-ROAD-002")
		list, err := st.NowReports(access.WithAudience(bounded(t), access.AudienceOwn), fams, time.Now())
		got := map[string]bool{}
		for _, v := range list {
			if v.SourceKey == "coded" || v.Road != nil && *v.Road == "A101" && v.Origin == "autobahn" {
				got[v.Source] = v.ByCode
			}
		}
		if err != nil || !maps.Equal(got, want) {
			t.Errorf("by a code %v, want %v (%v)", got, want, err)
		}
	})
}
