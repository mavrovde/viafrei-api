//go:build integration

package store_test

import (
	"context"
	"fmt"
	"math"
	"testing"

	"github.com/jackc/pgx/v5"

	"github.com/mavrovde/viafrei-api/internal/adapters/store"
	"github.com/mavrovde/viafrei-api/internal/domain/geo"
	"github.com/mavrovde/viafrei-api/internal/domain/places"
)

// A position lies in the Gemeinde the nearest address names as its town,
// else in the nearest Gemeinde, which names its Kreis and Regierungsbezirk
// by key; another family's is never read.
func TestAPositionLiesInAGemeindeThatNamesItsKreisAndBezirk(t *testing.T) {
	at := geo.Point{Lat: 51.0004, Lon: 10.0004}
	st, cp := private(t,
		`insert into public.gazetteer_places (kind, name, name_norm, source_id, external_id, admin_code, geom, closed_at)
		 values ('city', 'Lindental', 'lindental', 'bkg_gvisys', 'p-09999001', '09999001', st_setsrid(st_makepoint(10.0004, 51.0004), 4326)::geography, null),
		        ('city', 'Alttal', 'alttal', 'bkg_gvisys', 'p-09999002', '09999002', st_setsrid(st_makepoint(10.0004, 51.0004), 4326)::geography, now()),
		        ('district', 'Kreis Lindental', 'kreis lindental', 'bkg_gvisys', 'p-09999', '09999', vf_test.point(null), null),
		        ('admin', 'Bezirk Lindental', 'bezirk lindental', 'bkg_gvisys', 'p-099', '099', vf_test.point(null), null),
		        ('city', 'Obertal', 'obertal', 'bkg_gvisys', 'p-09999003', '09999003', st_setsrid(st_makepoint(10.0104, 51.0004), 4326)::geography, null)`,
		`insert into public.osm_addresses (osm_type, osm_id, street, house_number, postcode, place, street_norm, house_number_norm, place_norm, geom, source_id, extract_date, first_seen_at, last_seen_at, land)
		 values ('node', 999999001, 'Talweg', '1', '99999', 'Obertal, Gemeinde', 'talweg', '1', 'obertal', st_setsrid(st_makepoint(10.0004, 51.0005), 4326)::geography, 'osm', current_date, now(), now(), 'Bayern')`)
	l, err := st.Location(bounded(t), places.LocationQuery{At: at}, every(t))
	g := l.Gemeinde
	if err != nil || g == nil || g.Name != "Obertal" || g.Code != "09999003" || !g.Inside || g.Family != "bkg_gvisys" ||
		g.Kreis == nil || *g.Kreis != "Kreis Lindental" || g.Bezirk == nil || *g.Bezirk != "Bezirk Lindental" {
		t.Fatalf("gemeinde %+v (address %+v) %v", g, l.Address, err)
	}
	// The key alone is the same Gemeinde's; none of another family's, and an
	// unanswered read is an error, not a place without one.
	if key, err := st.GemeindeKeyAt(bounded(t), at, every(t)); err != nil || key != g.Code {
		t.Errorf("the key alone: %q %v, want %s", key, err, g.Code)
	}
	if key, err := st.GemeindeKeyAt(bounded(t), at, []string{"osm"}); err != nil || key != "" {
		t.Errorf("the key of another family: %q %v", key, err)
	}
	gone, cancel := context.WithCancel(bounded(t))
	cancel()
	if key, err := st.GemeindeKeyAt(gone, at, every(t)); err == nil || key != "" {
		t.Errorf("an unanswered read: %q %v", key, err)
	}
	// Either of its two reads fails it, the address's and the Gemeinde's.
	fams := every(t)
	fst, f := faultyOn(t, cp.ReaderURL)
	failEach(t, fst, f, "GemeindeKeyAt", func(ctx context.Context, s *store.Store) error {
		_, err := s.GemeindeKeyAt(ctx, at, fams)
		return err
	})
	// The address's town named no Gemeinde within reach: the nearest, not
	// inside.
	far := geo.Point{Lat: 51.0004, Lon: 10.0006}
	st2, _ := private(t,
		`insert into public.gazetteer_places (kind, name, name_norm, source_id, external_id, admin_code, geom)
		 values ('city', 'Lindental', 'lindental', 'bkg_gvisys', 'p-09999001', '09999001', st_setsrid(st_makepoint(10.0006, 51.0004), 4326)::geography)`,
		`insert into public.osm_addresses (osm_type, osm_id, street, house_number, postcode, place, street_norm, house_number_norm, place_norm, geom, source_id, extract_date, first_seen_at, last_seen_at, land)
		 values ('node', 999999002, 'Talweg', '2', '99999', 'Nirgendwo', 'talweg', '2', 'nirgendwo', st_setsrid(st_makepoint(10.0006, 51.0005), 4326)::geography, 'osm', current_date, now(), now(), 'Bayern')`)
	if l, err := st2.Location(bounded(t), places.LocationQuery{At: far}, every(t)); err != nil || l.Gemeinde == nil || l.Gemeinde.Name != "Lindental" || l.Gemeinde.Inside ||
		l.Gemeinde.Kreis != nil {
		t.Errorf("nearest: %+v %v", l.Gemeinde, err)
	}
	if l, err := st.Location(bounded(t), places.LocationQuery{At: at}, []string{"osm"}); err != nil || l.Gemeinde != nil {
		t.Errorf("another family's: %+v %v", l.Gemeinde, err)
	}
}

// TestAPositionNamesTheNearestGemeindeWithin50Km (#391): a point in Germany
// that no named town places is named by the nearest Gemeinde centre within
// 50 km, not inside it, as the site names a point inside Germany (its
// INSIDE_NAME_M); one farther from every Gemeinde names none, and a point
// that may lie outside Germany names none at any distance. Each point has
// its own Gemeinde due east, placed on the spheroid at the stated distance,
// and an address beside it whose town names no Gemeinde, so it lies in
// Germany; the points lie a degree and more apart, beyond each other's reach,
// and far west of the seed's Gemeinden (the read takes a point, not a
// country).
func TestAPositionNamesTheNearestGemeindeWithin50Km(t *testing.T) {
	type at struct {
		name       string
		lat        float64
		metres     float64
		named      bool
		withoutAny bool // no address near: the point may lie outside Germany
	}
	cases := []at{
		// The old 15 km reach is short of this one.
		{"Zwanzig", 48.0, 20_000, true, false},
		// Half a metre either side of the bound, so a bound a metre
		// shorter or longer answers the other way.
		{"Kante", 50.0, 49_999.5, true, false},
		{"Jenseits", 51.0, 50_000.5, false, false},
		{"Ausland", 53.0, 20_000, false, true},
	}
	var rows []string
	for i, c := range cases {
		rows = append(rows, fmt.Sprintf(`insert into public.gazetteer_places (kind, name, name_norm, source_id, external_id, admin_code, geom)
		 values ('city', '%[1]s', lower('%[1]s'), 'bkg_gvisys', 'p-0999910%[2]d', '0999910%[2]d', st_project(st_setsrid(st_makepoint(-5, %[3]v), 4326)::geography, %[4]v, radians(90)))`,
			c.name, i, c.lat, c.metres))
		if !c.withoutAny {
			rows = append(rows, fmt.Sprintf(`insert into public.osm_addresses (osm_type, osm_id, street, house_number, postcode, place, street_norm, house_number_norm, place_norm, geom, source_id, extract_date, first_seen_at, last_seen_at, land)
			 values ('node', 99999910%[1]d, 'Feldweg', '1', '99999', 'Nirgendwo', 'feldweg', '1', 'nirgendwo', st_setsrid(st_makepoint(-5, %[2]v + 0.0001), 4326)::geography, 'osm', current_date, now(), now(), 'Bayern')`,
				i, c.lat))
		}
	}
	st, pdb := private(t, rows...)
	ctx := bounded(t)
	conn, err := pgx.Connect(ctx, pdb.OwnerURL)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = conn.Close(ctx) }()
	// The planted distances are the ones the read measures, to a tenth of a
	// metre, or the half-metre cases prove nothing: one read for all.
	names, lats := make([]string, len(cases)), make([]float64, len(cases))
	for i, c := range cases {
		names[i], lats[i] = c.name, c.lat
	}
	var ds []float64
	if err := conn.QueryRow(ctx, `select array_agg(st_distance(g.geom, st_setsrid(st_makepoint(-5, x.lat), 4326)::geography) order by x.i)
		from unnest($1::text[], $2::float8[]) with ordinality x(name, lat, i) join public.gazetteer_places g on g.name = x.name`, names, lats).Scan(&ds); err != nil || len(ds) != len(cases) {
		t.Fatalf("distances %v: %v", ds, err)
	}
	for i, c := range cases {
		if math.Abs(ds[i]-c.metres) > 0.1 {
			t.Fatalf("%s lies %.3f m away, not %.1f", c.name, ds[i], c.metres)
		}
		l, err := st.Location(bounded(t), places.LocationQuery{At: geo.Point{Lat: c.lat, Lon: -5}}, every(t))
		switch {
		case err != nil:
			t.Fatalf("%s: %v", c.name, err)
		case c.withoutAny != l.MayLieAbroad:
			t.Errorf("%s: may lie outside Germany %v", c.name, l.MayLieAbroad)
		case c.named && (l.Gemeinde == nil || l.Gemeinde.Name != c.name || l.Gemeinde.Inside):
			t.Errorf("%s at %.1f m: gemeinde %+v, want it named, not inside", c.name, c.metres, l.Gemeinde)
		case !c.named && l.Gemeinde != nil:
			t.Errorf("%s at %.1f m: gemeinde %+v, want none", c.name, c.metres, l.Gemeinde)
		}
	}
}
