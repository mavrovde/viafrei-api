//go:build integration

package store_test

import (
	"bytes"
	"context"
	"log/slog"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/mavrovde/viafrei-api/internal/adapters/store"
	"github.com/mavrovde/viafrei-api/internal/domain/geo"
	"github.com/mavrovde/viafrei-api/internal/domain/places"
	"github.com/mavrovde/viafrei-api/internal/testkit/req"
)

// TestAPlacesSourceMissingFromTheListCostsItsFactsAlone is the outage of
// 2026-12-25: a catalogue row whose licence_id is the register id of the
// addresses' source takes that source out of the list of sources, so the
// places are read of the families without it. The register's read says so at
// error, once a read; a position is then described by what else is held, as
// partial and never as lying abroad; and no read touches the source's tables.
func TestAPlacesSourceMissingFromTheListCostsItsFactsAlone(t *testing.T) {
	req.Covers(t, "FR-PLACE-001", "NFR-PERF-001", "ENV-003")
	var at geo.Point
	if !fixtureRow(t, `select st_y(geom::geometry), st_x(geom::geometry) from public.gazetteer_places
		where kind = 'city' and source_id = 'bkg_gvisys' and closed_at is null and geom is not null order by id limit 1`, &at.Lat, &at.Lon) {
		t.Fatal("the fixtures hold no Gemeinde")
	}
	const source = "osm"
	addresses := `insert into public.osm_addresses (osm_type, osm_id, street, house_number, street_norm, house_number_norm, postcode, place, place_norm, geom, extract_date)
	 select 'node', 880000000 + g, 'Weg', g::text, 'weg', g::text, '99999', 'Ort', 'ort', st_setsrid(st_makepoint(6 + (g % 100) * 0.08, 47.5 + (g / 100) * 0.35), 4326)::geography, '2026-12-01'
	   from generate_series(1, 2000) g`
	whole, _ := private(t, addresses, `analyse public.osm_addresses`)
	st, pdb := private(t, addresses,
		landArea(areaNames[0], 990201, at.Lon, at.Lat),
		`insert into public.feed_catalog (feed_key, provider, display_name, licence_id, cadence_s) values ('extract-of-a-land', 'p', 'k', '`+source+`', 86400)`,
		`analyse public.osm_addresses`)

	register := func(st *store.Store) ([]string, string) {
		t.Helper()
		var logs bytes.Buffer
		st.WithRegisterSnapshot(0, 0).WithReferenceVersions(0).WithLogger(slog.New(slog.NewTextHandler(&logs, nil)))
		terms, err := st.Register(bounded(t))
		if err != nil {
			t.Fatal(err)
		}
		fams := make([]string, len(terms))
		for i, x := range terms {
			fams[i] = x.Family
		}
		return fams, logs.String()
	}
	const line = "missing from the list of sources"
	if fams, logged := register(whole); !slices.Contains(fams, source) || strings.Contains(logged, line) {
		t.Fatalf("with its source listed: %v, logged %s", slices.Contains(fams, source), logged)
	}
	fams, logged := register(st)
	if slices.Contains(fams, source) || !slices.Contains(fams, "bkg_gvisys") {
		t.Fatalf("the catalogue row did not take the source out of the list: %v", fams)
	}
	if strings.Count(logged, line) != 1 || !strings.Contains(logged, "level=ERROR") || !strings.Contains(logged, "family="+source) || !strings.Contains(logged, "osm_addresses") {
		t.Errorf("logged %s", logged)
	}
	if _, again := register(st); strings.Count(again, line) != 1 {
		t.Errorf("the next read logged %s", again)
	}

	t.Run("a position is described by what else is held", func(t *testing.T) {
		l, err := st.Location(bounded(t), places.LocationQuery{At: at}, fams)
		if err != nil || l.Municipality == nil || l.Gemeinde == nil || !l.Withheld || l.MayLieAbroad || l.Address != nil {
			t.Errorf("described as %+v, %v", l, err)
		}
		// Basel: judged to lie abroad by the Land areas; without their source it is
		// not judged, and the answer is a partial one that says no more.
		basel := places.LocationQuery{At: geo.Point{Lat: 47.55, Lon: 7.59}}
		if l, err := st.Location(bounded(t), basel, append(slices.Clone(fams), source)); err != nil || !l.MayLieAbroad {
			t.Errorf("Basel with the Land areas: %+v, %v", l, err)
		}
		if l, err := st.Location(bounded(t), basel, fams); err != nil || !l.Withheld || l.MayLieAbroad {
			t.Errorf("Basel without them: %+v, %v", l, err)
		}
		if c, err := st.PlacesCoverage(bounded(t), fams); err != nil || len(c.Addresses) != 0 || len(c.Kinds) == 0 {
			t.Errorf("the coverage without the source: %+v, %v", c, err)
		}
		if l, err := whole.Location(bounded(t), places.LocationQuery{At: at}, append(slices.Clone(fams), source)); err != nil || l.Withheld {
			t.Errorf("with its source listed: %+v, %v", l, err)
		}
	})

	t.Run("a read that was cut is an error", func(t *testing.T) {
		cut, cancel := context.WithTimeout(bounded(t), 300*time.Millisecond)
		defer cancel()
		defer store.OutlastAt("api_location_address_source")()
		if _, err := st.Location(cut, places.LocationQuery{At: geo.Point{Lat: 55.9, Lon: 3.1}}, fams); err == nil {
			t.Error("a read of the addresses' source that was cut is no error")
		}
	})
	// The check that cannot be read is said, and the register is read.
	ownerExec(t, pdb, `revoke select on public.osm_streets from api_reader`)
	if again, logged := register(st); len(again) != len(fams) || !strings.Contains(logged, "could not be read") {
		t.Errorf("%d of %d families, logged %s", len(again), len(fams), logged)
	}

	t.Run("no statement reads the tables of the source", func(t *testing.T) {
		ctx := bounded(t)
		conn, err := pgx.Connect(ctx, pdb.ReaderURL)
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = conn.Close(ctx) }()
		sql := map[string]string{}
		for _, s := range store.NamedReads() {
			sql[s.Name] = s.SQL
		}
		for name, args := range map[string][]any{
			"api_location_address":        {at.Lon, at.Lat, places.AddressReachM, fams},
			"api_location_abroad_family":  {at.Lon, at.Lat, fams},
			"api_location_sectors":        {places.SectorWedges(at, places.AbroadScanM, places.AbroadSectors), fams},
			"api_location_land_area":      {at.Lon, at.Lat, fams},
			"api_address_nearest_door":    {[]float64{at.Lon}, []float64{at.Lat}, fams},
			"api_nearby_need_food":        {at.Lon, at.Lat, places.NeedMaxM, fams, 3},
			"api_coverage_addresses":      {fams},
			"api_postcode_centre":         {fams, "99999"},
			"api_near_national_border":    {[]float64{at.Lon}, []float64{at.Lat}, 5000, fams},
			"api_place_junctions_named":   {"ost", 0.4, 5, fams},
			"api_town_near_each":          {[]float64{at.Lon}, []float64{at.Lat}, 5000, fams},
			"api_place_junction_of_names": {[]string{"kreuz ost"}, fams},
			"api_place_street_by_place":   {"weg", "weg", "ort", "ort", 5, fams},
		} {
			if sql[name] == "" {
				t.Errorf("no statement %s", name)
				continue
			}
			rows, err := conn.Query(ctx, "explain (analyse, costs off, timing off) "+sql[name], args...)
			if err != nil {
				t.Fatal(name, err)
			}
			plan, err := pgx.CollectRows(rows, pgx.RowTo[string])
			if err != nil {
				t.Fatal(name, err)
			}
			scans := 0
			for _, p := range plan {
				// The table's first row by its key (alias z) is the one read.
				if !strings.Contains(p, "Scan") || !strings.Contains(p, " on osm_") || strings.Contains(p, " z") {
					continue
				}
				scans++
				if !strings.Contains(p, "never executed") {
					t.Errorf("%s reads the table for families without its source: %s", name, p)
				}
			}
			if scans == 0 {
				t.Errorf("%s: the plan names no scan of the table, so this proves nothing:\n%s", name, strings.Join(plan, "\n"))
			}
		}
	})
}

// TestTheNearestMunicipalityIsLookedForWithinTheReach: the walk to the place
// nearest a position ends at the reach, so families that hold no municipality
// do not read every place of the kind.
func TestTheNearestMunicipalityIsLookedForWithinTheReach(t *testing.T) {
	req.Covers(t, "NFR-PERF-001")
	_, pdb := private(t, `insert into public.gazetteer_places (kind, name, name_norm, source_id, external_id, admin_code, geom)
  select 'city', 'G' || g, 'g' || g, 'bkg_gvisys', 'reach-' || g, (10000000 + g)::text,
    st_setsrid(st_makepoint(6 + (g % 60) * 0.15, 47.4 + (g / 60) * 0.18), 4326)::geography
  from generate_series(1, 2400) g`, `analyse public.gazetteer_places`)
	ctx := bounded(t)
	conn, err := pgx.Connect(ctx, pdb.ReaderURL)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = conn.Close(ctx) }()
	i := slices.IndexFunc(store.NamedReads(), func(s store.NamedRead) bool { return s.Name == "api_location_place" })
	start := time.Now()
	rows, _ := conn.Query(ctx, "explain (analyse, costs off, timing off) "+store.NamedReads()[i].SQL, 9.03, 50.5, "municipality", places.MunicipalityReachM, []string{"osm"})
	plan, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		t.Fatal(err)
	}
	removed := 0
	for _, p := range plan {
		if n, ok := strings.CutPrefix(strings.TrimSpace(p), "Rows Removed by Filter: "); ok {
			v := 0
			for _, c := range n {
				v = v*10 + int(c-'0')
			}
			removed = max(removed, v)
		}
	}
	if removed == 0 || removed > 300 {
		t.Errorf("read %d places of the wrong source in %v, about 40 lie within the reach:\n%s", removed, time.Since(start), strings.Join(plan, "\n"))
	}
}

// TestEveryStatementHasItsParityOrAReason: the parity runs at a release alone;
// a new statement it does not know is to stop its own pull request.
func TestEveryStatementHasItsParityOrAReason(t *testing.T) {
	req.Covers(t, "NFR-PERF-001")
	if names := store.WithoutParity(); len(names) != 0 {
		t.Errorf("neither a frozen view statement nor a reason in noPlatformRead: %v", names)
	}
}
