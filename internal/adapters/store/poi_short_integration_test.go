//go:build integration

package store_test

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5"

	"github.com/mavrovde/viafrei-api/internal/adapters/store"
	"github.com/mavrovde/viafrei-api/internal/domain/geo"
	"github.com/mavrovde/viafrei-api/internal/domain/places"
	"github.com/mavrovde/viafrei-api/internal/testkit/pgtest"
	"github.com/mavrovde/viafrei-api/internal/testkit/req"
)

// shortSeed: names and brands that hold the letter k or the text a1 as a word,
// at a sign that is no letter, inside a word, as a brand alone, and not at all,
// and a car park without a name, the one kind of place that may have none.
var shortSeed = []string{
	`insert into public.osm_pois (osm_type, osm_id, name, name_norm, brand, category, category_value, geom, source_id, extract_date, place, place_norm)
	 select 'node', 9800 + n, v.name, lower(v.name), v.brand, case when v.name is null then 'amenity' else 'shop' end, case when v.name is null then 'parking' else 'kiosk' end, st_setsrid(st_makepoint(-18.5, 74 + n * 0.0005), 4326)::geography, 'osm', '2026-12-30', 'Kurzort', 'kurzort'
	   from (values (1, 'K', null), (2, 'K²', null), (3, 'K-BBQ', null), (4, 'o.k.', null), (5, 'Mont K', null), (6, 'K und K Hofzuckerbäckerei am alten Markt', null),
	                (7, 'Kiosk', null), (8, 'Backstube', null), (9, 'Laden', 'K'), (10, 'Laden zwei', 'K+K'), (11, 'Laden drei', 'Kette'), (12, 'Ufer', null),
	                (13, 'A1', null), (14, 'A1 mobile-family', null), (15, 'Halle A12', null), (16, 'Stand 1', 'A1'), (17, 'Ausgang-A1', null), (18, 'A 1', null), (19, null, 'A1')) v(n, name, brand)`,
}

// shortTextCases are the cases of a place resolver's read of a short text over
// shortSeed: each text, beside the places (near) or far off, of every category,
// of one kind and of a kind none has, of a few and of all.
func shortTextCases(near bool, texts ...string) func(*testing.T, context.Context, *pgx.Conn) [][]any {
	return func(*testing.T, context.Context, *pgx.Conn) [][]any {
		var out [][]any
		for _, text := range texts {
			for _, kinds := range [][]string{nil, {"shop=kiosk"}, {"shop=none"}} {
				for _, limit := range []int{200, 2} {
					end := []any{0.3, limit, nil, kinds, []string{"osm"}}
					if !near {
						out = append(out, append([]any{text, strings.ToUpper(text)}, end...))
						continue
					}
					for _, lat := range []float64{74, 50} {
						out = append(out, append([]any{text, strings.ToUpper(text), -18.5, lat, 5000.0}, end...))
					}
				}
			}
		}
		return out
	}
}

// TestAShortTextFindsWhatEveryTextDoes: the place resolver's reads of a text of
// one letter and of two answer what the read of every other text answers for
// it, row for row; only the index they ask is another.
func TestAShortTextFindsWhatEveryTextDoes(t *testing.T) {
	req.Covers(t, "FR-PLACE-001")
	_, cp := private(t, shortSeed...)
	ctx, cancel := context.WithTimeout(context.Background(), pgtest.SetupBound)
	defer cancel()
	conn, err := pgx.Connect(ctx, cp.ReaderURL)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = conn.Close(context.WithoutCancel(ctx)) }()
	// read is the places name answers, each as its key and its name.
	read := func(name string, args ...any) []string {
		t.Helper()
		reads := store.NamedReads()
		i := slices.IndexFunc(reads, func(r store.NamedRead) bool { return r.Name == name })
		if i < 0 {
			t.Fatalf("no statement %s", name)
		}
		rows, err := conn.Query(ctx, reads[i].SQL, args...)
		if err != nil {
			t.Fatal(err)
		}
		out, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (string, error) {
			v, err := r.Values()
			if err != nil {
				return "", err
			}
			return fmt.Sprintf("%v %v", v[0], v[1]), nil
		})
		if err != nil {
			t.Fatalf("%s %v: %v", name, args, err)
		}
		return out
	}
	const floor, limit = 0.3, 200
	named := func(found []string, name string) bool {
		return slices.ContainsFunc(found, func(f string) bool { return strings.SplitN(f, " ", 2)[1] == name })
	}
	for _, c := range []struct {
		text, raw, short string
		holds, not       []string
	}{
		{"k", "K", "one", []string{"K", "K²", "K-BBQ", "o.k.", "Mont K", "K und K Hofzuckerbäckerei am alten Markt", "Laden", "Laden zwei"}, []string{"Kiosk", "Backstube", "Laden drei", "Ufer"}},
		{"a1", "A1", "two", []string{"A1", "A1 mobile-family", "Stand 1", "Ausgang-A1"}, []string{"A 1", "Ufer", "K"}},
	} {
		near := []any{c.text, c.raw, -18.5, 74.0, 5000.0, floor, limit, nil, []string(nil), []string{"osm"}}
		anywhere := []any{c.text, c.raw, floor, limit, nil, []string(nil), []string{"osm"}}
		for name, args := range map[string][]any{"api_place_poi_near": near, "api_place_poi_anywhere": anywhere} {
			want, got := read(name, args...), read(name+"_"+c.short, args...)
			if !slices.Equal(got, want) {
				t.Errorf("%s of %q:\n got %q\nwant %q", name, c.text, got, want)
			}
			for _, n := range c.holds {
				if !named(got, n) {
					t.Errorf("%s of %q does not find %q: %q", name, c.text, n, got)
				}
			}
			for _, n := range c.not {
				if named(got, n) {
					t.Errorf("%s of %q finds %q", name, c.text, n)
				}
			}
		}
	}
}

// TestPlacesByAShortNameAroundAPointAndInATown: listPois finds a name of two
// letters around a point, in a town and anywhere alike.
func TestPlacesByAShortNameAroundAPointAndInATown(t *testing.T) {
	req.Covers(t, "FR-PLACE-001")
	st, _ := private(t, shortSeed...)
	at := geo.Point{Lat: 74, Lon: -18.5}
	shops := []string{"osm:node9813", "osm:node9814", "osm:node9815", "osm:node9816", "osm:node9817"}
	all := append(slices.Clone(shops), "osm:node9819") // the car park, by its brand
	for name, c := range map[string]struct {
		q    places.PoiQuery
		want []string
	}{
		"around the point": {places.PoiQuery{Name: "A1", At: &at, RadiusM: 5000}, all},
		"in the town":      {places.PoiQuery{Name: "A1", In: "Kurzort"}, all},
		"shops anywhere":   {places.PoiQuery{Name: "A1", Category: "shop"}, shops},
	} {
		got, err := st.Pois(bounded(t), c.q, []string{"osm"})
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		var ids []string
		for _, p := range got {
			if strings.HasPrefix(p.ID, "osm:node98") {
				ids = append(ids, p.ID)
			}
		}
		if slices.Sort(ids); !slices.Equal(ids, c.want) {
			t.Errorf("%s: %v, want %v", name, ids, c.want)
		}
	}
}
