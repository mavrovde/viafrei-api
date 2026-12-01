//go:build integration

package store_test

import (
	"testing"
	"time"

	"github.com/mavrovde/viafrei-api/internal/domain/access"
)

// TestNowReadsThePunctualityOfEveryArea: the nation, the Länder and the
// cities of the realtime reports, as the area read reads each of them,
// each city with its place page's slug; nothing of another family.
func TestNowReadsThePunctualityOfEveryArea(t *testing.T) {
	st := seeded(t)
	grantPageLists(t)
	// Reports inside the half hour, and a kreisfreie Stadt with a place page.
	change(t, freshDelays)
	t.Cleanup(func() { change(t, freshDelaysGone) })
	change(t, `insert into public.gazetteer_places (kind, name, name_norm, source_id, external_id, admin_code, geom)
	 values ('city', 'Testmünchen', 'testmuenchen', 'bkg_gvisys', 'n-09162000', '09162000', vf_test.point(null))`)
	t.Cleanup(func() { change(t, `delete from public.gazetteer_places where external_id = 'n-09162000'`) })
	// A slug is assigned once and never freed: it stays after the test.
	change(t, `insert into place_slugs (ags, slug, name) values ('09162000', 'testmuenchen-now', 'Testmünchen') on conflict do nothing`)
	ctx := access.WithAudience(bounded(t), access.AudienceOwn)
	rows, err := st.NowPunctuality(ctx, []string{"tripupdates"})
	if err != nil {
		t.Fatal(err)
	}
	var want int
	owner(t, `select count(*)::int from transit_punctuality_area_live where level in ('all', 'land', 'city') and trips_observed + trips_untimed + trips_skipped_stop > 0`, &want)
	if want == 0 {
		t.Fatal("the fixture holds no punctuality")
	}
	if len(rows) != want {
		t.Errorf("%d areas, the platform holds %d", len(rows), want)
	}
	named := 0
	for _, r := range rows {
		if r.Slug != nil {
			named++
		}
		var slug *string
		owner(t, `select (select slug from place_slugs where ags = '`+r.Area+`' || '000')`, &slug)
		if r.Level == "city" && (slug == nil) != (r.Slug == nil) || r.Level != "city" && r.Slug != nil || r.Level == "city" && slug != nil && *slug != *r.Slug {
			t.Errorf("%s %s: slug %v, the platform's %v", r.Level, r.Area, r.Slug, slug)
		}
	}
	if named == 0 {
		t.Error("no city is named by its place page")
	}
	if none, err := st.NowPunctuality(ctx, []string{"db_stada"}); err != nil || len(none) != 0 {
		t.Errorf("of another family: %v %v", none, err)
	}
}

// TestNowReadsTheEightMainStations: every main station a row in its
// order, a station with nothing reported included, each named by the
// register's slug where the register holds it.
func TestNowReadsTheEightMainStations(t *testing.T) {
	st := seeded(t)
	ctx := access.WithAudience(bounded(t), access.AudienceOwn)
	registerAt(t, "de:11000:900003201")
	rows, err := st.NowStations(ctx, everyFamily(t), time.Now())
	if err != nil {
		t.Fatal(err)
	}
	if len(rows) != 8 || rows[0].Ord != 1 || rows[0].Dhid != "de:11000:900003201" || rows[7].Ord != 8 {
		t.Fatalf("%+v", rows)
	}
	if slug, _ := registerName(t, rows[0].Dhid); slug == "" || rows[0].Slug == nil || *rows[0].Slug != slug {
		t.Errorf("Berlin Hbf named %v, the register %q", rows[0].Slug, slug)
	}
	if rows, err := st.NowStations(ctx, nil, time.Now()); err != nil || len(rows) != 8 || rows[0].Slug != nil {
		t.Errorf("of no register family: %+v %v", rows, err)
	}
}
