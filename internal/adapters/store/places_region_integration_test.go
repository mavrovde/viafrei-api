//go:build integration

package store_test

import (
	"slices"
	"strings"
	"testing"

	"github.com/mavrovde/viafrei-api/internal/domain/places"
	"github.com/mavrovde/viafrei-api/internal/testkit/req"
)

// TestAPlaceSearchKeepsOneRegionsNamesakes (mcp #291): with a region, the
// search answers only the places whose region key starts with it, a Land's
// two digits or a Kreis's five, so namesakes past the limit can be reached;
// a region none lies in answers none.
func TestAPlaceSearchKeepsOneRegionsNamesakes(t *testing.T) {
	req.Covers(t, "FR-PLACE-001")
	st := seeded(t)
	var name, land string
	var fams []string
	owner(t, `select g.name, min(left(g.admin_code, 2)) from gazetteer_places g
  where g.closed_at is null and g.geom is not null and g.admin_code ~ '^[0-9]{8}$'
  group by g.name having count(distinct left(g.admin_code, 2)) > 1 order by g.name limit 1`, &name, &land)
	owner(t, `select array_agg(distinct source_id order by source_id) from gazetteer_places`, &fams)
	all, _, err := st.Places(bounded(t), places.Query{Text: name, Limit: 10}, fams, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	in, _, err := st.Places(bounded(t), places.Query{Text: name, Limit: 10, Region: land}, fams, nil, nil)
	if err != nil || len(in) == 0 || len(in) >= len(all) {
		t.Fatalf("%q in %s: %d of %d, %v", name, land, len(in), len(all), err)
	}
	for _, p := range in {
		if p.RegionCode == nil || !strings.HasPrefix(*p.RegionCode, land) {
			t.Errorf("%s lies in %v, not in %s", p.ID, p.RegionCode, land)
		}
	}
	kreis := (*in[0].RegionCode + "000")[:5]
	if k, _, err := st.Places(bounded(t), places.Query{Text: name, Limit: 10, Region: kreis}, fams, nil, nil); err != nil || len(k) == 0 || len(k) > len(in) {
		t.Errorf("%q in Kreis %s: %d, %v", name, kreis, len(k), err)
	}
	if none, _, err := st.Places(bounded(t), places.Query{Text: name, Limit: 10, Region: "17"}, fams, nil, nil); err != nil || len(none) != 0 {
		t.Errorf("a region none lies in: %d, %v", len(none), err)
	}
}

// TestAStopOfNoKnownRegionLiesInNoLand: a stop whose key is no region the
// platform knows (09999) has no region code, so a search narrowed to the
// Land its key starts with does not answer it, as the view did not; the
// unnarrowed search does. Under -parity the reads are compared with the
// frozen view on this copy.
func TestAStopOfNoKnownRegionLiesInNoLand(t *testing.T) {
	req.Covers(t, "FR-PLACE-001")
	st, cp := private(t, `insert into vf_seed.stop_place (stop_place_id, name, location, national_stop_code, source_ref)
values ('1:de:09999:7', 'Ohnekreisbahnhof', st_setsrid(st_makepoint(11.0, 49.0), 4326), 'de:09999:7', 'delfi_static')`)
	var fams []string
	var known bool
	ownerOf(t, cp, `select array_agg(distinct source_id order by source_id) from gazetteer_places`, &fams)
	stops := []string{"delfi_static"}
	ownerOf(t, cp, `select exists (select from ags_regions where ags = '09999')`, &known)
	if known {
		t.Fatal("09999 is a known region of the seed")
	}
	listed := func(region string) bool {
		got, _, err := st.Places(bounded(t), places.Query{Text: "Ohnekreisbahnhof", Limit: 10, Region: region}, fams, stops, nil)
		if err != nil {
			t.Fatal(err)
		}
		return slices.ContainsFunc(got, func(p places.Place) bool { return p.ID == "1:de:09999:7" && p.RegionCode == nil })
	}
	if !listed("") {
		t.Fatal("the stop is not found unnarrowed")
	}
	for _, region := range []string{"09", "09999"} {
		if listed(region) {
			t.Errorf("narrowed to %s, the stop of no known region is answered", region)
		}
	}
}
