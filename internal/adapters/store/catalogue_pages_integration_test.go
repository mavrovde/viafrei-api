//go:build integration

package store_test

import (
	"errors"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/mavrovde/viafrei-api/internal/domain/access"
	"github.com/mavrovde/viafrei-api/internal/domain/catalogue"
)

// TestCatalogueStationsArePagedBySlug: every open register station with a
// page slug, counted, in slug order, paged without a gap or a repeat, of
// the permitted families only.
func TestCatalogueStationsArePagedBySlug(t *testing.T) {
	st := seeded(t)
	ctx := access.WithAudience(bounded(t), access.AudienceOwn)
	fams := everyFamily(t)
	var want int
	owner(t, `select count(*)::int from db_stations s where s.closed_at is null and exists (select 1 from station_slugs g where g.station_no = s.station_no)`, &want)
	all, err := st.Catalogue(ctx, catalogue.Query{Kind: catalogue.Stations, Limit: 50000}, fams, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	if all.Total != want || len(all.Items) != want || all.HasMore {
		t.Fatalf("total %d items %d more %v, the register holds %d", all.Total, len(all.Items), all.HasMore, want)
	}
	if want == 0 {
		t.Fatal("the fixture holds no station page")
	}
	if !slices.IsSortedFunc(all.Items, func(a, b catalogue.Entry) int { return strings.Compare(a.Slug, b.Slug) }) || len(all.Families) == 0 {
		t.Errorf("not in slug order, or uncredited: %+v", all)
	}
	// Each names what the site's search finds it by: the register's name,
	// town and category of its record, and the family it is read from.
	for _, e := range all.Items {
		var name, family string
		var town *string
		var cat *int
		owner(t, `select s.name, s.city, s.category::int, s.source_id from db_stations s
where s.station_no = (select g.station_no from station_slugs g where g.slug = '`+e.Slug+`')`, &name, &town, &cat, &family)
		if e.Name == nil || *e.Name != name || !reflect.DeepEqual(e.Town, town) || !reflect.DeepEqual(e.Category, cat) || e.Family == nil || *e.Family != family {
			t.Errorf("%s: %+v, the register: %q %v %v %q", e.Slug, e, name, town, cat, family)
		}
	}
	first, err := st.Catalogue(ctx, catalogue.Query{Kind: catalogue.Stations, Limit: 1}, fams, time.Now())
	if err != nil || first.Total != want || len(first.Items) != 1 || first.HasMore != (want > 1) || first.Items[0].Slug != all.Items[0].Slug {
		t.Errorf("the first page: %+v %v", first, err)
	}
	past, err := st.Catalogue(ctx, catalogue.Query{Kind: catalogue.Stations, Limit: 5, Offset: want}, fams, time.Now())
	if err != nil || past.Total != want || len(past.Items) != 0 || past.HasMore {
		t.Errorf("past the end: %+v %v", past, err)
	}
	none, err := st.Catalogue(ctx, catalogue.Query{Kind: catalogue.Stations, Limit: 5}, []string{"autobahn"}, time.Now())
	if err != nil || none.Total != 0 || len(none.Items) != 0 {
		t.Errorf("of no station family: %+v %v", none, err)
	}
}

// TestCatalogueStatesRoadsPlacesChargingRead: the sixteen Länder, stamped
// with the newest motorway tick only when its family is read; the road
// pages, the place pages and the charging pages read without an error, in
// their order, and nothing of a family not permitted.
func TestCatalogueStatesRoadsPlacesChargingRead(t *testing.T) {
	st := seeded(t)
	ctx := access.WithAudience(bounded(t), access.AudienceOwn)
	fams := everyFamily(t)
	states, err := st.Catalogue(ctx, catalogue.Query{Kind: catalogue.States, Limit: 50000}, fams, time.Now())
	if err != nil || states.Total != 16 || len(states.Items) != 16 || states.Items[0].Slug != "schleswig-holstein" {
		t.Fatalf("states: %+v %v", states, err)
	}
	var tick *time.Time
	owner(t, `select max(tick) from motorway_summary`, &tick)
	if (tick == nil) != (states.Items[0].LastModified == nil) || (tick != nil && !tick.Equal(*states.Items[0].LastModified)) {
		t.Errorf("states stamped %v, the newest tick is %v", states.Items[0].LastModified, tick)
	}
	unstamped, err := st.Catalogue(ctx, catalogue.Query{Kind: catalogue.States, Limit: 2, Offset: 15}, nil, time.Now())
	if err != nil || len(unstamped.Items) != 1 || unstamped.Items[0].LastModified != nil || unstamped.HasMore || len(unstamped.Families) != 0 {
		t.Errorf("states without the road operator's family: %+v %v", unstamped, err)
	}
	for _, kind := range []catalogue.Kind{catalogue.Roads, catalogue.Places, catalogue.Charging} {
		got, err := st.Catalogue(ctx, catalogue.Query{Kind: kind, Limit: 50000, MinPopulation: catalogue.PlacesMinPopulation}, fams, time.Now())
		if err != nil || got.Total < len(got.Items) || got.Items == nil {
			t.Errorf("%s: %+v %v", kind, got, err)
		}
		if kind == catalogue.Roads && !slices.IsSortedFunc(got.Items, func(a, b catalogue.Entry) int { return strings.Compare(a.Slug, b.Slug) }) {
			t.Errorf("%s: not in slug order", kind)
		}
		none, err := st.Catalogue(ctx, catalogue.Query{Kind: kind, Limit: 5}, []string{"db_stada"}, time.Now())
		if err != nil || none.Total != 0 || len(none.Items) != 0 {
			t.Errorf("%s of no family of its own: %+v %v", kind, none, err)
		}
	}
}

// everyFamily is every family the fixture's tables hold rows of: the
// register's, the checked ones, the charging list's, the gazetteer's and
// the underground stations' match.
func everyFamily(t *testing.T) []string {
	t.Helper()
	var fams []string
	owner(t, `select array_agg(distinct f order by f) from (
  select source_id f from db_stations union select feed_key from feed_checks
  union select jsonb_object_keys(feed_counts) from energy_page_key_heads
  union values ('bkg_gvisys'), ('osm_underground_stations'), ('autobahn')) x`, &fams)
	return fams
}

// TestAnUnknownCatalogueKindIsRefused: a kind the catalogue does not list
// answers ErrUnknownKind, never an empty page.
func TestAnUnknownCatalogueKindIsRefused(t *testing.T) {
	ctx := bounded(t)
	if p, err := seeded(t).Catalogue(ctx, catalogue.Query{Kind: "motorways", Limit: 5}, []string{"autobahn"}, time.Now()); !errors.Is(err, catalogue.ErrUnknownKind) {
		t.Errorf("%+v, %v", p, err)
	}
}
