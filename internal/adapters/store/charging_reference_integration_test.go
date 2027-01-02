//go:build integration

package store_test

import (
	"testing"
	"time"

	"github.com/mavrovde/viafrei-api/internal/domain/energy"
)

// A charging site of the road operator has one reference, page key and way
// back from both, under either name its source is read by; a site of another
// source is found by its own name alone.
func TestAChargingSiteIsTheSameUnderEitherNameOfItsSource(t *testing.T) {
	for source, public := range map[string]string{"autobahn": "autobahn", "autobahn_charging": "autobahn", "vfr_open": "vfr_open"} {
		t.Run(source, func(t *testing.T) {
			rows := []string{`insert into public.charging_sites (source_feed, site_id, name, operator, city, geom)
			 values ('` + source + `', '29804', 'Rasthof Musterau', 'Musterstrom', 'Musterau', 'SRID=4326;POINT(11.66 48.15)')`,
				`insert into public.charging_points (source_feed, site_id, point_key, connector_types, max_power_kw, geom)
			 values ('` + source + `', '29804', 'p1', array['iec62196T2COMBO'], 150, 'SRID=4326;POINT(11.66 48.15)')`}
			if source != "autobahn" {
				rows = append([]string{exitRegister(source, "CC BY 4.0", false)}, rows...)
			}
			st, db := private(t, rows...)
			ref := public + ":29804"
			var key string
			ownerOf(t, db, `select vf_page_key('charging:`+ref+`')`, &key)
			if got, err := st.ChargingSiteOfSlug(bounded(t), "musterstrom-musterau-"+key); err != nil || got != ref {
				t.Errorf("the page key names %q, %v; want %q", got, err, ref)
			}
			for _, asked := range []string{ref, source + ":29804"} {
				q := energy.Query{SiteID: asked, Access: energy.FilterAll, Limit: 1}
				sites, _, _, _, err := st.ChargingNear(bounded(t), q, []string{source}, time.Now())
				if err != nil || len(sites) != 1 || sites[0].ID != ref || sites[0].Family != source || len(sites[0].Points) != 1 || sites[0].Points[0].ID != public+":p1" {
					t.Errorf("%s: %+v %v", asked, sites, err)
				}
			}
			sites, _, err := st.ChargingOf(bounded(t), []string{ref}, energy.Query{Access: energy.FilterAll, RadiusM: 1000}, []string{source}, time.Now())
			if err != nil || len(sites) != 1 || sites[0].ID != ref {
				t.Errorf("of the index: %+v %v", sites, err)
			}
			// Under another source's name it is no site.
			if sites, _, _, _, err := st.ChargingNear(bounded(t), energy.Query{SiteID: "other:29804", Access: energy.FilterAll, Limit: 1}, []string{source}, time.Now()); err != nil || len(sites) != 0 {
				t.Errorf("another source: %+v %v", sites, err)
			}
		})
	}
}
