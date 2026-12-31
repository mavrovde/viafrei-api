//go:build integration

package store_test

import (
	"context"
	"errors"
	"reflect"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/mavrovde/viafrei-api/internal/domain/access"
	"github.com/mavrovde/viafrei-api/internal/domain/catalogue"
	"github.com/mavrovde/viafrei-api/internal/domain/transit"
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
	if name := states.Items[0].Name; name == nil || *name != "Schleswig-Holstein" {
		t.Errorf("the first Land's name: %v", name)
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

// TestCatalogueFuelPagesArePagedBySlug: every open filling station with a
// point and a page slug, counted, by slug, paged without a gap, of the
// permitted families only; a withdrawn station's slug and a charging slug
// are no fuel page.
func TestCatalogueFuelPagesArePagedBySlug(t *testing.T) {
	var a, b, c string
	owner(t, `select (array_agg(id order by id))[1], (array_agg(id order by id))[2], (array_agg(id order by id))[3]
from fuel_stations where deleted_at is null and geom is not null`, &a, &b, &c)
	st, _ := private(t,
		`insert into public.energy_page_slugs (kind, source_feed, item_id, slug, assigned_at) values
		   ('fuel', '', '`+a+`', 'tanke-sued', now()), ('fuel', '', '`+b+`', 'tanke-nord', now()), ('fuel', '', '`+c+`', 'tanke-zu', now()),
		   ('charging', 'ein_feed', '`+a+`', 'nur-laden', now())
		 on conflict do nothing`,
		`update public.fuel_stations set deleted_at = now() where id = '`+c+`'`)
	ctx := access.WithAudience(bounded(t), access.AudienceOwn)
	var fams []string
	owner(t, `select array_agg(distinct coalesce(source_feed, source)) from fuel_stations`, &fams)
	all, err := st.Catalogue(ctx, catalogue.Query{Kind: catalogue.Fuel, Limit: 50000}, fams, time.Now())
	if err != nil || all.Total != 2 || all.HasMore || len(all.Families) == 0 || len(all.Items) != 2 ||
		all.Items[0].Slug != "tanke-nord" || all.Items[1].Slug != "tanke-sued" || all.Items[0].LastModified == nil {
		t.Fatalf("%+v %v", all, err)
	}
	second, err := st.Catalogue(ctx, catalogue.Query{Kind: catalogue.Fuel, Limit: 1, Offset: 1}, fams, time.Now())
	if err != nil || second.Total != 2 || second.HasMore || len(second.Items) != 1 || second.Items[0].Slug != "tanke-sued" {
		t.Errorf("the second page: %+v %v", second, err)
	}
	none, err := st.Catalogue(ctx, catalogue.Query{Kind: catalogue.Fuel, Limit: 5}, []string{"autobahn"}, time.Now())
	if err != nil || none.Total != 0 || len(none.Items) != 0 {
		t.Errorf("of no fuel family: %+v %v", none, err)
	}
}

// TestCatalogueStopPagesAreTheStationPagesStops: a station page standing
// at a stop family lists the families around it as <station>/<key>, by
// slug, once each, paged without a gap, credited to the station's and the
// timetable's families; nothing of a family not permitted, and no station
// without a stop family around it.
func TestCatalogueStopPagesAreTheStationPagesStops(t *testing.T) {
	var slug, family string
	owner(t, `select g.slug, s.source_id from db_stations s join station_slugs g using (station_no)
where s.closed_at is null and s.geom is not null order by g.slug limit 1`, &slug, &family)
	st, _ := private(t, stopStationsSeed...)
	// Each read has the whole bound: together they may outlast one.
	ctx := func() context.Context { return access.WithAudience(bounded(t), access.AudienceOwn) }
	fams := []string{family, transit.TimetableFamily}
	all, err := st.Catalogue(ctx(), catalogue.Query{Kind: catalogue.Stops, Limit: 50000}, fams, time.Now())
	if err != nil || all.Total == 0 || all.Total != len(all.Items) || all.HasMore ||
		!slices.Contains(all.Families, transit.TimetableFamily) || !slices.Contains(all.Families, family) {
		t.Fatalf("%+v %v", all, err)
	}
	if !slices.ContainsFunc(all.Items, func(e catalogue.Entry) bool { return e.Slug == slug+"/de-03001-1" }) {
		t.Errorf("the family the station stands at is not listed: %+v", all.Items)
	}
	for i, e := range all.Items {
		station, key, ok := strings.Cut(e.Slug, "/")
		if !ok || station != slug || !stopKeyShape.MatchString(key) || (i > 0 && all.Items[i-1].Slug >= e.Slug) {
			t.Errorf("%d %q: no station page's stop, or out of order", i, e.Slug)
		}
	}
	tail, err := st.Catalogue(ctx(), catalogue.Query{Kind: catalogue.Stops, Limit: 2, Offset: all.Total - 1}, fams, time.Now())
	if err != nil || len(tail.Items) != 1 || tail.HasMore || tail.Items[0].Slug != all.Items[all.Total-1].Slug {
		t.Errorf("the last page: %+v %v", tail, err)
	}
	none, err := st.Catalogue(ctx(), catalogue.Query{Kind: catalogue.Stops, Limit: 5}, []string{family}, time.Now())
	if err != nil || none.Total != 0 || len(none.Items) != 0 {
		t.Errorf("of no timetable family: %+v %v", none, err)
	}
	seed, err := seeded(t).Catalogue(ctx(), catalogue.Query{Kind: catalogue.Stops, Limit: 5}, fams, time.Now())
	if err != nil || seed.Total != 0 || len(seed.Items) != 0 || seed.Items == nil {
		t.Errorf("no stop family around a station: %+v %v", seed, err)
	}
}

// A kept stop catalogue (WithStopsKeeper) answers, every page, what the
// live read answers, for the audience that asked: Catalogue's kept branch.
// The first question reads live and registers its key for the start lap.
func TestAKeptStopCatalogueIsTheLiveCatalogue(t *testing.T) {
	var family string
	owner(t, `select s.source_id from db_stations s join station_slugs g using (station_no)
where s.closed_at is null and s.geom is not null order by g.slug limit 1`, &family)
	st, cp := private(t, stopStationsSeed...)
	kept := st.WithKeeper(time.Minute, 5*time.Minute, time.Hour, 8*time.Second, 2).WithStopsKeeper(time.Hour, 3*time.Hour, 30*time.Second)
	live := storeOn(t, cp)
	fams := []string{family, transit.TimetableFamily}
	for _, aud := range []access.Audience{access.AudiencePublic, access.AudienceOwn} {
		for _, q := range []catalogue.Query{{Kind: catalogue.Stops, Limit: 500}, {Kind: catalogue.Stops, Limit: 1, Offset: 1}} {
			if _, err := kept.Catalogue(access.WithAudience(bounded(t), aud), q, fams, time.Now()); err != nil {
				t.Fatal(err)
			}
			if cold := kept.WarmKept(access.WithAudience(lapped(t), aud)); len(cold) != 0 {
				t.Fatalf("%s: cold after the lap: %v", aud, cold)
			}
			ctx := access.WithAudience(bounded(t), aud)
			got, err := kept.Catalogue(ctx, q, fams, time.Now())
			if err != nil {
				t.Fatal(err)
			}
			want, err := live.Catalogue(ctx, q, fams, time.Now())
			if err != nil {
				t.Fatal(err)
			}
			if !reflect.DeepEqual(got, want) || want.Total == 0 {
				t.Errorf("%s %+v: kept %+v\nlive %+v", aud, q, got, want)
			}
		}
	}
}

var stopKeyShape = regexp.MustCompile(`^[a-z]{2}-\d{5}-[A-Za-z0-9_.-]{1,60}$`)

// stopStationsSeed stands the first station page at the stop family
// de:03001:1 over the refreshed stop families: the rows the stop catalogue's
// read answers (the shared fixture holds no stop around a station page).
var stopStationsSeed = []string{
	`refresh materialized view public.transit_stop_modes`, //nolint:misspell // the SQL keyword
	`update public.db_stations s set geom = (select t.geom from public.transit_stop_modes t where t.root_id = 'de:03001:1' limit 1)
	  where s.station_no = (select g.station_no from public.station_slugs g join public.db_stations x using (station_no)
	                        where x.closed_at is null and x.geom is not null order by g.slug limit 1)`,
}
