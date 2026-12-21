//go:build integration

package store_test

import (
	"context"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/mavrovde/viafrei-api/internal/adapters/store"
	"github.com/mavrovde/viafrei-api/internal/domain/geo"
	"github.com/mavrovde/viafrei-api/internal/domain/national"
	"github.com/mavrovde/viafrei-api/internal/domain/places"
	"github.com/mavrovde/viafrei-api/internal/domain/transit"
	"github.com/mavrovde/viafrei-api/internal/domain/weather"
)

// mapStationSeed are stations of every kind the live map draws or does
// not: two hubs and a category 3 of DB's register, one of them with an
// older slug; a category 4, a closed hub and a hub without a position.
var mapStationSeed = []string{
	`insert into public.db_stations (station_no, name, category, source_id, geom, closed_at, content_hash, first_seen_at, last_seen_at, updated_at)
	 values ('990101', 'Mapt Zeta Hbf', 1, 'db_stada', 'SRID=4326;POINT(10 53.5)', null, 'h', now(), now(), now()),
	        ('990102', 'Mapt Alpha Hbf', 1, 'db_stada', 'SRID=4326;POINT(11 52.5)', null, 'h', now(), now(), now()),
	        ('990103', 'Mapt Beta', 3, 'db_stada', 'SRID=4326;POINT(12 51.5)', null, 'h', now(), now(), now()),
	        ('990104', 'Mapt Four', 4, 'db_stada', 'SRID=4326;POINT(12 51.5)', null, 'h', now(), now(), now()),
	        ('990105', 'Mapt Closed', 1, 'db_stada', 'SRID=4326;POINT(12 51.5)', now(), 'h', now(), now(), now()),
	        ('990106', 'Mapt Nowhere', 1, 'db_stada', null, null, 'h', now(), now(), now())`,
	`insert into public.station_slugs (slug, station_no, name, assigned_at)
	 values ('mapt-zeta', '990101', 'x', now()), ('mapt-alpha', '990102', 'x', now()), ('mapt-beta', '990103', 'x', now()),
	        ('mapt-four', '990104', 'x', now()), ('mapt-closed', '990105', 'x', now()), ('mapt-nowhere', '990106', 'x', now()),
	        ('mapt-zeta-old', '990101', 'x', now() - interval '1 day')`,
}

func TestTheLiveMapsStationsAreTheRegistersHubs(t *testing.T) {
	st, _ := private(t, mapStationSeed...)
	ours := func(fams []string) []transit.MapStation {
		t.Helper()
		v, err := st.MapRailStations(bounded(t), fams)
		if err != nil {
			t.Fatal(err)
		}
		return slices.DeleteFunc(v, func(s transit.MapStation) bool { return !strings.HasPrefix(s.Slug, "mapt-") })
	}
	want := []transit.MapStation{
		{Slug: "mapt-alpha", Name: "Mapt Alpha Hbf", At: geo.Point{Lat: 52.5, Lon: 11}},
		{Slug: "mapt-zeta", Name: "Mapt Zeta Hbf", At: geo.Point{Lat: 53.5, Lon: 10}},
		{Slug: "mapt-beta", Name: "Mapt Beta", At: geo.Point{Lat: 51.5, Lon: 12}},
	}
	if got := ours([]string{transit.MapStationFamily}); !slices.Equal(got, want) {
		t.Errorf("register: %+v", got)
	}
	if got := ours([]string{"delfi_static"}); len(got) != 0 {
		t.Errorf("another family: %+v", got)
	}
	if got := ours(nil); len(got) != 0 {
		t.Errorf("no family: %+v", got)
	}
}

// mapWarning copies the first stored warning with an area as a warning of
// cell at level, of event (null when empty), from from to to (null when
// empty), closed when closed.
func mapWarning(n, cell, level, event, from, to string, closed bool) string {
	ev, end, cl := "'"+event+"'", "'"+to+"'", "null"
	if event == "" {
		ev = "null"
	}
	if to == "" {
		end = "null"
	}
	if closed {
		cl = "'2101-06-01T00:00:00Z'"
	}
	return `insert into public.weather_warnings overriding system value
	select (jsonb_populate_record(null::public.weather_warnings, to_jsonb(w) || jsonb_build_object(
	  'id', (select max(id) from public.weather_warnings) + 1, 'version', w.version + 5000 + ` + n + `, 'identifier', 'mapw-` + n + `',
	  'warncell_id', '` + cell + `', 'level', ` + level + `, 'event', ` + ev + `,
	  'valid_from', '` + from + `', 'valid_to', ` + end + `, 'closed_at', ` + cl + `, 'closed_reason', null, 'deleted_at', null))).*
	from public.weather_warnings w where w.area is not null order by w.id limit 1`
}

// mapWarningAt is the instant mapWarningSeed is read at: past every stored
// warning's end.
var mapWarningAt = time.Date(2101, 6, 1, 12, 0, 0, 0, time.UTC)

// mapWarningSeed are warnings in Kreise no stored warning names (99…): in
// 99001 a frost and a heat warning of levels 2 and 4 from a Gemeinde and a
// district cell, the frost ending an hour after mapWarningAt; in 99002 one
// with no event; in 99003 one of level 0, one starting two hours after,
// one closed; in 99004 black ice ending ninety minutes after, later than
// the frost; and one of a cell that is no Gemeinde's or district's.
var mapWarningSeed = []string{
	mapWarning("1", "899001001", "2", "FROST", "2101-06-01T10:00:00Z", "2101-06-01T13:00:00Z", false),
	mapWarning("2", "799001000", "4", "HITZE", "2101-06-01T11:00:00Z", "", false),
	mapWarning("3", "899002001", "1", "", "2101-06-01T11:00:00Z", "", false),
	mapWarning("4", "899003001", "0", "NEBEL", "2101-06-01T11:00:00Z", "", false),
	mapWarning("5", "899003002", "3", "STURM", "2101-06-01T14:00:00Z", "", false),
	mapWarning("6", "899003003", "3", "STURM", "2101-06-01T11:00:00Z", "", true),
	mapWarning("7", "999003001", "3", "STURM", "2101-06-01T11:00:00Z", "", false),
	mapWarning("8", "899004001", "2", "GLATTEIS", "2101-06-01T10:00:00Z", "2101-06-01T13:30:00Z", false),
}

func TestTheLiveMapsWeatherIsEachKreissWarningsInForce(t *testing.T) {
	st, pdb := private(t, mapWarningSeed...)
	ctx := bounded(t)
	conn, err := pgx.Connect(ctx, pdb.OwnerURL)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close(context.Background())
	fams := column(t, ctx, conn, `select distinct source_feed from public.weather_warnings where identifier like 'mapw-%'`)
	got, next, err := st.MapWeatherDistricts(ctx, fams, mapWarningAt)
	if err != nil {
		t.Fatal(err)
	}
	got = slices.DeleteFunc(got, func(d weather.District) bool { return !strings.HasPrefix(d.AGS, "99") })
	if len(got) != 3 || got[0].AGS != "99001" || got[0].Level != 4 || !slices.Equal(got[0].Events, []string{"FROST", "HITZE"}) ||
		!slices.Equal(got[0].Families, fams) || got[1].AGS != "99002" || got[1].Level != 1 || got[1].Events == nil || len(got[1].Events) != 0 ||
		got[2].AGS != "99004" || got[2].Level != 2 || !slices.Equal(got[2].Events, []string{"GLATTEIS"}) {
		t.Errorf("districts: %+v", got)
	}
	if want := mapWarningAt.Add(time.Hour); next == nil || !next.Equal(want) || next.Location() != time.UTC {
		t.Errorf("next %v, want the frost's end", next)
	}
	// Past the frost's end the heat and the black ice stay, and the black
	// ice's end is next; past that the storm's start.
	got, next, err = st.MapWeatherDistricts(ctx, fams, mapWarningAt.Add(time.Hour))
	got = slices.DeleteFunc(got, func(d weather.District) bool { return !strings.HasPrefix(d.AGS, "99") })
	if err != nil || len(got) != 3 || !slices.Equal(got[0].Events, []string{"HITZE"}) || next == nil || !next.Equal(mapWarningAt.Add(90*time.Minute)) {
		t.Errorf("an hour on: %+v next %v %v", got, next, err)
	}
	got, next, err = st.MapWeatherDistricts(ctx, fams, mapWarningAt.Add(90*time.Minute))
	got = slices.DeleteFunc(got, func(d weather.District) bool { return !strings.HasPrefix(d.AGS, "99") })
	if err != nil || len(got) != 2 || next == nil || !next.Equal(mapWarningAt.Add(2*time.Hour)) {
		t.Errorf("ninety minutes on: %+v next %v %v", got, next, err)
	}
	if got, next, err = st.MapWeatherDistricts(ctx, nil, mapWarningAt); err != nil || len(got) != 0 || next != nil {
		t.Errorf("no family: %+v %v %v", got, next, err)
	}
}

// TestTheNationalWarningsCountEachWarningAndEachCellOnce reads the national
// picture's warnings over mapWarningSeed and a second frost warning in the
// first frost's cell: per level and family, every warning in force once
// and every cell once, as the warnings' own table counts them, so a level
// with two warnings in one cell counts more warnings than cells.
func TestTheNationalWarningsCountEachWarningAndEachCellOnce(t *testing.T) {
	seed := append(slices.Clone(mapWarningSeed),
		mapWarning("9", "899001001", "2", "FROST", "2101-06-01T09:00:00Z", "", false))
	st, pdb := private(t, seed...)
	ctx := bounded(t)
	conn, err := pgx.Connect(ctx, pdb.OwnerURL)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close(context.Background())
	fams := column(t, ctx, conn, `select distinct source_feed from public.weather_warnings where identifier like 'mapw-%'`)
	rows, _ := conn.Query(ctx, `select w.level::int::text || '/' || w.source_feed || '/' || count(*) || '/' || count(distinct w.warncell_id)
from public.weather_warnings w
where w.deleted_at is null and w.closed_at is null and w.valid_from is not null and w.closed_reason is distinct from 'withdrawn'
  and w.source_feed = any($1) and w.valid_from <= $2 and (w.valid_to is null or w.valid_to > $2)
group by w.level::int, w.source_feed
order by 1`, fams, mapWarningAt)
	want, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		t.Fatal(err)
	}
	read, err := st.National(ctx, "weather", fams, mapWarningAt, time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	shared := false
	for _, r := range read.Rows {
		if r.Section != national.SectionWarnings || r.M == nil {
			t.Fatalf("not a warnings row: %+v", r)
		}
		got = append(got, r.Key+"/"+r.Family+"/"+strconv.Itoa(r.N)+"/"+strconv.Itoa(*r.M))
		shared = shared || r.N > *r.M
	}
	if !slices.Equal(got, want) || !shared {
		t.Errorf("warnings %v, the table counts %v (a level with a shared cell: %v)", got, want, shared)
	}
	if read, err := st.National(ctx, "weather", []string{"no-such-family"}, mapWarningAt, time.Hour); err != nil || len(read.Rows) != 0 {
		t.Errorf("no family: %+v %v", read.Rows, err)
	}
}

// mapTownSeed are Gemeinden the map's town layer draws or does not, far
// from every fixture town (lon 3, lat 47): three keyed open Gemeinden, one
// without a slug, one without a population; a closed one, an unkeyed one
// and a GeoNames city.
var mapTownSeed = []string{
	`insert into public.gazetteer_places (kind, name, name_norm, source_id, external_id, admin_code, population, geom, closed_at)
	 values ('city', 'Mapt Gross', 'mapt gross', 'bkg_gvisys', 'mapt-1', '99100001', 500000, 'SRID=4326;POINT(3.1 47.1)', null),
	        ('city', 'Mapt Mittel', 'mapt mittel', 'bkg_gvisys', 'mapt-2', '99100002', 50000, 'SRID=4326;POINT(3.5 47.5)', null),
	        ('city', 'Mapt Klein', 'mapt klein', 'bkg_gvisys', 'mapt-3', '99100003', null, 'SRID=4326;POINT(3.9 47.9)', null),
	        ('city', 'Mapt Zu', 'mapt zu', 'bkg_gvisys', 'mapt-4', '99100004', 900000, 'SRID=4326;POINT(3.2 47.2)', now()),
	        ('city', 'Mapt Verband', 'mapt verband', 'bkg_gvisys', 'mapt-5', '991000', 900000, 'SRID=4326;POINT(3.2 47.2)', null),
	        ('city', 'Mapt Geonames', 'mapt geonames', 'geonames', 'mapt-6', '99100006', 900000, 'SRID=4326;POINT(3.2 47.2)', null)`,
	`insert into public.place_slugs (ags, slug, name, assigned_at)
	 values ('99100001', 'mapt-gross', 'x', now()), ('99100002', 'mapt-mittel', 'x', now())`,
}

func TestTheMapsTownsAreTheGazetteersGemeindenLargestFirst(t *testing.T) {
	st, cp := private(t)
	ownerExec(t, cp, mapTownSeed...)
	read := func(fams []string, q places.MapTownsQuery) []string {
		t.Helper()
		v, err := st.MapTowns(bounded(t), fams, q)
		if err != nil {
			t.Fatal(err)
		}
		var out []string
		for _, m := range v {
			if strings.HasPrefix(m.Name, "Mapt ") {
				slug := "-"
				if m.Slug != nil {
					slug = *m.Slug
				}
				out = append(out, m.AGS+"/"+m.Name+"/"+slug)
			}
		}
		return out
	}
	box := &places.Box{West: 3, South: 47, East: 4, North: 48}
	all := []string{"99100001/Mapt Gross/mapt-gross", "99100002/Mapt Mittel/mapt-mittel", "99100003/Mapt Klein/-"}
	gaz := []string{"bkg_gvisys"}
	for name, c := range map[string]struct {
		fams []string
		q    places.MapTownsQuery
		want []string
	}{
		"the box, every size":           {gaz, places.MapTownsQuery{Box: box, Limit: 10}, all},
		"the whole layer":               {gaz, places.MapTownsQuery{Limit: places.MapTownsMax}, all},
		"the floor":                     {gaz, places.MapTownsQuery{Box: box, MinPopulation: 50000, Limit: 10}, all[:2]},
		"the limit keeps the largest":   {gaz, places.MapTownsQuery{Box: box, Limit: 1}, all[:1]},
		"a box beside them":             {gaz, places.MapTownsQuery{Box: &places.Box{West: 3.2, South: 47, East: 3.4, North: 48}, Limit: 10}, nil},
		"a box holding the middle only": {gaz, places.MapTownsQuery{Box: &places.Box{West: 3.4, South: 47.4, East: 3.6, North: 47.6}, Limit: 10}, all[1:2]},
		"another family":                {[]string{"geonames"}, places.MapTownsQuery{Box: box, Limit: 10}, nil},
	} {
		if got := read(c.fams, c.q); !slices.Equal(got, c.want) {
			t.Errorf("%s: %v, want %v", name, got, c.want)
		}
	}
	v, err := st.MapTowns(bounded(t), gaz, places.MapTownsQuery{Box: box, Limit: 1})
	if err != nil || len(v) != 1 || v[0].At != (geo.Point{Lat: 47.1, Lon: 3.1}) {
		t.Errorf("the point: %+v %v", v, err)
	}
}

func TestTheLiveMapsLayersFailOnEachStatement(t *testing.T) {
	_, pdb := private(t, mapStationSeed...)
	fst, f := faultyOn(t, pdb.ReaderURL)
	failEach(t, fst, f, "MapRailStations", func(ctx context.Context, s *store.Store) error {
		_, err := s.MapRailStations(ctx, []string{transit.MapStationFamily})
		return err
	})
	failEach(t, fst, f, "MapTowns", func(ctx context.Context, s *store.Store) error {
		_, err := s.MapTowns(ctx, []string{"bkg_gvisys"}, places.MapTownsQuery{Limit: 1})
		return err
	})
	failEach(t, fst, f, "MapTowns in a box", func(ctx context.Context, s *store.Store) error {
		_, err := s.MapTowns(ctx, []string{"bkg_gvisys"}, places.MapTownsQuery{Box: &places.Box{West: 3, South: 47, East: 4, North: 48}, Limit: 1})
		return err
	})
	failEach(t, fst, f, "MapWeatherDistricts", func(ctx context.Context, s *store.Store) error {
		_, _, err := s.MapWeatherDistricts(ctx, []string{"dwd_warnings"}, time.Now())
		return err
	})
}
