//go:build integration

package store_test

import (
	"context"
	"errors"
	"strconv"
	"testing"

	"github.com/jackc/pgx/v5"

	"github.com/mavrovde/viafrei-api/internal/domain/places"
	"github.com/mavrovde/viafrei-api/internal/testkit/req"
)

// tilePoiByID is the platform's pick of a place of interest by its key
// (the digest's POI_BY_ID_SQL), frozen, its view inlined as the database
// defines it (the open rows).
const tilePoiByID = `
  select p.id::text as id, p.name, p.category, p.category_value, p.place,
         st_y(p.geom::geometry) as lat, st_x(p.geom::geometry) as lon
    from (select * from public.osm_pois where closed_at is null) p
   where p.id = $1::bigint and p.category not in ('highway', 'railway')`

// A place of interest is picked by its key as the platform picks it: the
// same row, or none, for every key the platform's statement is asked;
// its town is the one it maps, trimmed, else the nearest Gemeinde within
// reach, else none; a closed row, a road or rail feature, a key of no row
// and a family not asked for are not found.
func TestAPoiIsPickedByItsKeyAsThePlatformPicksIt(t *testing.T) {
	req.Covers(t, "ENV-040")
	st, cp := private(t,
		`insert into public.gazetteer_places (kind, name, name_norm, source_id, external_id, admin_code, geom)
		 values ('city', 'Pickingen', 'pickingen', 'bkg_gvisys', 'p-09997001', '09997001', st_setsrid(st_makepoint(-17.5, 72.5), 4326)::geography)`,
		`insert into public.osm_pois (osm_type, osm_id, name, name_norm, category, category_value, geom, source_id, extract_date, place, place_norm, closed_at) values
		   ('node', 9301, 'Adler Apotheke', 'adler apotheke', 'amenity', 'pharmacy', st_setsrid(st_makepoint(-17.5, 72.51), 4326)::geography, 'osm', '2026-10-27', ' Ort ', 'ort', null),
		   ('node', 9302, 'Kiosk', 'kiosk', 'shop', 'kiosk', st_setsrid(st_makepoint(-17.5, 72.52), 4326)::geography, 'osm', '2026-10-27', '  ', null, null),
		   ('node', 9303, 'Fern', 'fern', 'shop', 'kiosk', st_setsrid(st_makepoint(-10, 60), 4326)::geography, 'osm', '2026-10-27', null, null, null),
		   ('way', 9304, 'Ausfahrt', 'ausfahrt', 'highway', 'motorway_junction', st_setsrid(st_makepoint(-17.5, 72.5), 4326)::geography, 'osm', '2026-10-27', 'Ort', 'ort', null),
		   ('node', 9305, 'Zu', 'zu', 'shop', 'bakery', st_setsrid(st_makepoint(-17.5, 72.5), 4326)::geography, 'osm', '2026-10-27', 'Ort', 'ort', now())`,
	)
	ctx := bounded(t)
	o, err := pgx.Connect(ctx, cp.OwnerURL)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = o.Close(context.WithoutCancel(ctx)) }()
	keys := map[int64]int64{}
	rows, _ := o.Query(ctx, `select osm_id, id from public.osm_pois where osm_id between 9301 and 9305`)
	var osmID, id int64
	if _, err := pgx.ForEachRow(rows, []any{&osmID, &id}, func() error { keys[osmID] = id; return nil }); err != nil || len(keys) != 5 {
		t.Fatalf("keys %v %v", keys, err)
	}
	fams := []string{"osm", "bkg_gvisys"}
	towns := map[int64]string{9301: "Ort", 9302: "Pickingen", 9303: ""}
	for osm, key := range keys {
		got, err := st.Poi(ctx, key, fams)
		var want struct {
			id, category       string
			name, value, place *string
			lat, lon           float64
		}
		werr := o.QueryRow(ctx, tilePoiByID, key).Scan(&want.id, &want.name, &want.category, &want.value, &want.place, &want.lat, &want.lon)
		if errors.Is(werr, pgx.ErrNoRows) {
			if !errors.Is(err, places.ErrNotFound) {
				t.Errorf("%d: the platform picks none, the API %+v %v", osm, got, err)
			}
			continue
		}
		if werr != nil || err != nil {
			t.Fatalf("%d: %v %v", osm, werr, err)
		}
		if got.Key != key || want.id != strconv.FormatInt(got.Key, 10) || !eqp(got.Name, want.name) || got.Category != want.category ||
			!eqp(got.CategoryValue, want.value) || !eqp(got.Place, want.place) || got.Location.Lat != want.lat || got.Location.Lon != want.lon ||
			got.Family != "osm" {
			t.Errorf("%d: %+v, the platform %+v", osm, got, want)
		}
		if w := towns[osm]; (w == "") != (got.Town == nil) || (got.Town != nil && *got.Town != w) {
			t.Errorf("%d: town %v, want %q", osm, got.Town, w)
		}
		if fam := map[int64]string{9302: "bkg_gvisys"}[osm]; got.TownFamily != fam {
			t.Errorf("%d: town family %q", osm, got.TownFamily)
		}
	}
	// Not found: a key of no row, a family not asked for.
	if _, err := st.Poi(ctx, 1<<40, fams); !errors.Is(err, places.ErrNotFound) {
		t.Errorf("no row: %v", err)
	}
	if _, err := st.Poi(ctx, keys[9301], []string{"bkg_gvisys"}); !errors.Is(err, places.ErrNotFound) {
		t.Errorf("another family: %v", err)
	}
	// Without the gazetteer's family the nearest Gemeinde names no town.
	if p, err := st.Poi(ctx, keys[9302], []string{"osm"}); err != nil || p.Town != nil {
		t.Errorf("no gazetteer: %+v %v", p, err)
	}
}
