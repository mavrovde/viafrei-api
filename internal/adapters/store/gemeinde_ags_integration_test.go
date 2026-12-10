//go:build integration

package store_test

import (
	"context"
	"errors"
	"testing"

	"github.com/jackc/pgx/v5"

	"github.com/mavrovde/viafrei-api/internal/domain/places"
	"github.com/mavrovde/viafrei-api/internal/testkit/req"
)

// tileGemeindeByAGS is the platform's read of a Gemeinde by its key
// (GEMEINDE_BY_AGS_SQL, liveGemeinde), frozen, with the slug it links the
// Gemeinde by (placeSlugOf: the one stored for its key).
const tileGemeindeByAGS = `
  select g.name, g.admin_code, st_y(g.geom::geometry) as lat, st_x(g.geom::geometry) as lon,
         (select s.slug from public.place_slugs s where s.ags = g.admin_code)
    from public.gazetteer_places g
   where g.closed_at is null and g.source_id = 'bkg_gvisys' and g.kind = 'city' and g.admin_code ~ '^[0-9]{8}$'
     and g.geom is not null and g.admin_code = $1::text
   order by g.rank desc, g.external_id
   limit 1`

// A Gemeinde read by its key is the platform's: the same row (the higher
// ranked of two with one key), point and stored slug, or none for a closed
// one, a Kreis row and a key no row carries; a family
// not asked for reads none.
func TestAGemeindeIsReadByItsKeyAsThePlatformReadsIt(t *testing.T) {
	req.Covers(t, "ENV-040")
	st, cp := private(t,
		`insert into public.gazetteer_places (kind, name, name_norm, source_id, external_id, admin_code, geom, rank) values
		   ('city', 'Agsdorf', 'agsdorf', 'bkg_gvisys', 'a-09997101', '09997101', st_setsrid(st_makepoint(-17.5, 72.5), 4326)::geography, 1),
		   ('city', 'Agsdorf Mitte', 'agsdorf mitte', 'bkg_gvisys', 'b-09997101', '09997101', st_setsrid(st_makepoint(-17.4, 72.5), 4326)::geography, 5),
		   ('district', 'Kreis Ags', 'kreis ags', 'bkg_gvisys', 'a-09997103', '09997103', st_setsrid(st_makepoint(-17.5, 72.5), 4326)::geography, 1)`,
		`insert into public.gazetteer_places (kind, name, name_norm, source_id, external_id, admin_code, geom, closed_at) values
		   ('city', 'Zu', 'zu', 'bkg_gvisys', 'a-09997104', '09997104', st_setsrid(st_makepoint(-17.5, 72.5), 4326)::geography, now())`,
		`insert into public.gazetteer_places (kind, name, name_norm, source_id, external_id, admin_code, geom) values
		   ('city', 'Ohneslug', 'ohneslug', 'bkg_gvisys', 'a-09997105', '09997105', st_setsrid(st_makepoint(-17.5, 72.6), 4326)::geography)`,
		`insert into public.place_slugs (ags, slug, name, assigned_at) values ('09997101', 'agsdorf-mitte', 'x', now())`,
	)
	ctx := bounded(t)
	o, err := pgx.Connect(ctx, cp.OwnerURL)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = o.Close(context.WithoutCancel(ctx)) }()
	fams := []string{places.KreisFamily}
	for _, ags := range []string{"09997101", "09997103", "09997104", "09997105", "09999999"} {
		got, err := st.GemeindeByAGS(ctx, ags, fams)
		var (
			name, code string
			lat, lon   float64
			slug       *string
		)
		werr := o.QueryRow(ctx, tileGemeindeByAGS, ags).Scan(&name, &code, &lat, &lon, &slug)
		if errors.Is(werr, pgx.ErrNoRows) {
			if !errors.Is(err, places.ErrNotFound) {
				t.Errorf("%s: the platform reads none, the API %+v %v", ags, got, err)
			}
			continue
		}
		if werr != nil || err != nil {
			t.Fatalf("%s: %v %v", ags, werr, err)
		}
		if got.Name != name || got.AGS != code || got.Location.Lat != lat || got.Location.Lon != lon || !eqp(got.StoredSlug, slug) || got.Family != places.KreisFamily {
			t.Errorf("%s: %+v, the platform %s %s %v %v %v", ags, got, name, code, lat, lon, slug)
		}
	}
	if g, err := st.GemeindeByAGS(ctx, "09997101", fams); err != nil || g.Name != "Agsdorf Mitte" || g.StoredSlug == nil || *g.StoredSlug != "agsdorf-mitte" {
		t.Errorf("the higher ranked: %+v %v", g, err)
	}
	if g, err := st.GemeindeByAGS(ctx, "09997105", fams); err != nil || g.StoredSlug != nil {
		t.Errorf("no stored slug: %+v %v", g, err)
	}
	if _, err := st.GemeindeByAGS(ctx, "09997101", []string{"osm"}); !errors.Is(err, places.ErrNotFound) {
		t.Errorf("another family: %v", err)
	}
}
