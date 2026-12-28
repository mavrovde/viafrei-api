//go:build integration

package store_test

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/mavrovde/viafrei-api/internal/domain/access"
	"github.com/mavrovde/viafrei-api/internal/domain/catalogue"
	"github.com/mavrovde/viafrei-api/internal/domain/geo"
	"github.com/mavrovde/viafrei-api/internal/domain/transit"
)

// stopPagesTiePlant is the stops near's tie plant (stopsNearPlant) with a
// station page far from its grid, zeta-hbf (DB's register), and around it
// bus stops of page-shaped keys: :1 to :7 nearest first, :7 given as two
// platforms of one stop, :5 in both
// timetables at one point, and at the eighth place :8 of the later
// timetable and :9 of the earlier at exactly one point, so only their
// names take the place on the boards. Past them stands :6_G, a stop place
// of the station of :6 (its first three parts are one DHID's). Eleven
// metres north of zeta-hbf stands zeta-u, a timetable station whose page
// an underground OpenStreetMap match decided.
var stopPagesTiePlant = func() []string {
	at := func(lon, lat float64) string {
		return fmt.Sprintf("st_setsrid(st_makepoint(%g, %g), 4326)::geography", lon, lat)
	}
	stop := func(feed, seq int, n, name string, lon, lat float64) []string {
		return []string{
			fmt.Sprintf(`insert into stops (gtfs_feed_key, id, name, geom, location_type) values (%d, 'de:08111:%s', '%s', %s, 0)`, feed, n, name, at(lon, lat)),
			fmt.Sprintf(`insert into stop_times (gtfs_feed_key, trip_id, stop_sequence, stop_id, departure) values (%d, 'tz', %d, 'de:08111:%s', interval '1 minute')`, feed, seq, n),
		}
	}
	extra := []string{
		`insert into routes (gtfs_feed_key, id, route_type, short_name) values (81, 'rz', 3, 'Z'), (82, 'rz', 3, 'Z')`,
		`insert into trips (gtfs_feed_key, id, route_id, service_id) values (81, 'tz', 'rz', 'daily'), (82, 'tz', 'rz', 'daily')`,
	}
	for i, name := range []string{"Z Eins", "Z Zwei", "Z Drei", "Z Vier", "Z Fuenf", "Z Sechs"} {
		extra = append(extra, stop(81, i+1, fmt.Sprint(i+1), name, 10.5, 50+float64(i+1)*0.00045)...)
	}
	extra = append(extra, stop(81, 7, "7:1:1", "Z Sieben", 10.5, 50.00315)...)
	extra = append(extra, stop(81, 10, "7:1:2", "Z Sieben Steig 2", 10.5, 50.0032)...)
	extra = append(extra, stop(82, 5, "5", "Z Fuenf", 10.5, 50.00225)...)
	extra = append(extra, stop(82, 8, "8", "Z Acht", 10.5053, 50)...)
	extra = append(extra, stop(81, 9, "9", "Z Neun", 10.5053, 50)...)
	extra = append(extra, stop(81, 8, "6_G", "Z Sechs Ersatz", 10.5, 50.00355)...)
	station := func(no, slug, src, ifopt string, lat float64) []string {
		return []string{`insert into db_stations (station_no, name, eva_nos, ifopt, geom, source_id, content_hash, first_seen_at, last_seen_at, updated_at)
			values ('` + no + `', '` + slug + `', '{}', ` + ifopt + `, ` + at(10.5, lat) + `, '` + src + `', 'h', now(), now(), now())`,
			`insert into station_slugs (slug, station_no, name, assigned_at) values ('` + slug + `', '` + no + `', 'x', now())`}
	}
	extra = append(extra, station("99031", "zeta-hbf", "db_stada", "null", 50)...)
	extra = append(extra, station("de:08111:700", "zeta-u", transit.TimetableFamily, "'de:08111:700'", 50.0001)...)
	extra = append(extra, metroMatch("de:08111:700", 990030, true))
	i := slices.IndexFunc(stopsNearPlant, func(s string) bool { return strings.HasPrefix(s, "refresh ") })
	return append(append(slices.Clone(stopsNearPlant[:i]), extra...), stopsNearPlant[i:]...)
}()

// The stop catalogue and the stop page take a tie as the stops near take
// it: nearest first, then by name. The two platforms of :7 are one stop, so
// an eighth place is left on the boards; there Z Acht (:8) is listed and Z
// Neun (:9) is not, though it answers under its key and the catalogue has
// it; :5, which both timetables hold, is credited to the earlier one's family
// only. The stop page of every stop around zeta-hbf is listed under
// the station the catalogue lists it under, and a station whose page the
// OpenStreetMap match decided lists none without that match's family.
func TestStopPagesTakeATieAsTheStopsNear(t *testing.T) {
	st, _ := private(t, stopPagesTiePlant...)
	ctx := access.WithAudience(bounded(t), access.AudienceOwn)
	fams := []string{"db_stada", transit.TimetableFamily, "tie_a", "tie_b"}
	all, err := st.Catalogue(ctx, catalogue.Query{Kind: catalogue.Stops, Limit: 50000}, fams, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	var zeta []string
	for i, e := range all.Items {
		station, key, _ := strings.Cut(e.Slug, "/")
		if station == "zeta-u" {
			t.Errorf("the OSM-decided station lists %s without the match's family", key)
		}
		if station != "zeta-hbf" {
			continue
		}
		zeta = append(zeta, key)
		if key == "de-08111-5" {
			one, err := st.Catalogue(ctx, catalogue.Query{Kind: catalogue.Stops, Limit: 1, Offset: i}, fams, time.Now())
			if err != nil || len(one.Items) != 1 || !slices.Equal(one.Families, []string{"db_stada", "tie_a"}) {
				t.Errorf("the stop both timetables hold is credited %v: %v", one.Families, err)
			}
		}
	}
	want := []string{"de-08111-1", "de-08111-2", "de-08111-3", "de-08111-4", "de-08111-5", "de-08111-6", "de-08111-6_G", "de-08111-7", "de-08111-8", "de-08111-9"}
	if !slices.Equal(zeta, want) {
		t.Fatalf("zeta-hbf lists %v, want %v", zeta, want)
	}
	// The boards around the station name the same stops, the platforms of :7
	// one of them with the lines and stops of both.
	ask := transit.StopBoardsQuery{At: geo.Point{Lat: 50, Lon: 10.5}, RadiusM: transit.StationAroundM, Limit: 9, PerStop: 4, From: time.Now(), Window: time.Hour}
	bs, err := st.StopBoards(bounded(t), ask, fams)
	if err != nil {
		t.Fatal(err)
	}
	var boards []string
	for _, b := range bs {
		key, _ := transit.StopPageKey(b.Stop.Root)
		boards = append(boards, key)
		if key == "de-08111-7" && (b.Stop.Name != "Z Sieben Steig 2" || !slices.Equal(b.Stop.StopIDs, []string{"de:08111:7:1:1", "de:08111:7:1:2"})) {
			t.Errorf("the stop of two platforms: %+v", b.Stop)
		}
	}
	onCard := []string{"de-08111-1", "de-08111-2", "de-08111-3", "de-08111-4", "de-08111-5", "de-08111-6", "de-08111-7", "de-08111-8"}
	slices.Sort(boards)
	if !slices.Equal(boards, onCard) {
		t.Errorf("the boards list %v, want %v", boards, onCard)
	}
	// The ninth stop of the mode is past the list, and answers under its key;
	// a key no stop there holds answers none.
	for key, name := range map[string]string{"de-08111-9": "Z Neun", "de-08111-7": "Z Sieben Steig 2", "de-08111-77": ""} {
		ask.Key = key
		bs, err := st.StopBoards(bounded(t), ask, fams)
		if err != nil || (name == "") != (len(bs) == 0) || (name != "" && (len(bs) != 1 || bs[0].Stop.Name != name || !slices.Equal(bs[0].Stop.PageKeys(), []string{key}))) {
			t.Errorf("asked by %s: %+v %v", key, bs, err)
		}
	}
	for _, id := range []string{"81:de:08111:1", "81:de:08111:5", "82:de:08111:5", "81:de:08111:6", "81:de:08111:7:1:2", "81:de:08111:9", "82:de:08111:8"} {
		l, err := st.StopStation(bounded(t), id, fams)
		if err != nil {
			t.Fatal(err)
		}
		_, stop, _ := strings.Cut(id, ":")
		key, _ := transit.StopPageKey(stop)
		listed := slices.Contains(zeta, key)
		if listed != (l != nil) || (l != nil && *l != (transit.StopLink{Slug: "zeta-hbf", Key: key})) {
			t.Errorf("%s: the stop page is listed under %+v, the catalogue lists it %t", id, l, listed)
		}
	}
	// With the match's family, the decided station, nearer the stop, lists
	// the stop page.
	l, err := st.StopStation(bounded(t), "81:de:08111:1", append(slices.Clone(fams), "osm_underground_stations"))
	if err != nil || l == nil || l.Slug != "zeta-u" {
		t.Errorf("with the match's family: %+v %v", l, err)
	}
}

// TestAStopHasTheCallsOfItsOwnStopPlace: :6 and :6_G are two stop places of
// one station (stationFamily reads both for either), and each has the calls
// of its own: :6 in the list, which :6_G is past, and either asked by its
// key. The reads are not replayed against the platform's statement
// (WithTest): that one reads no stop of a station's suffixed ids, a
// difference older than this (stationFamily).
func TestAStopHasTheCallsOfItsOwnStopPlace(t *testing.T) {
	st, _ := private(t, append(slices.Clone(stopPagesTiePlant),
		`insert into gtfs_service_dates (gtfs_feed_key, service_id, service_date) values (81, 'daily', (now() at time zone 'Europe/Berlin')::date)`)...)
	six, sixG := "81:de:08111:6", "81:de:08111:6_G"
	for key, root := range map[string]string{"": six, "de-08111-6": six, "de-08111-6_G": sixG} {
		ctx, cancel := context.WithTimeout(t.Context(), testBound)
		bs, err := st.StopBoards(ctx, transit.StopBoardsQuery{At: geo.Point{Lat: 50, Lon: 10.5}, RadiusM: transit.StationAroundM, Limit: 9, PerStop: 4,
			From: time.Now().Add(-25 * time.Hour), Window: 50 * time.Hour, Key: key}, []string{"db_stada", transit.TimetableFamily, "tie_a", "tie_b"})
		cancel()
		if err != nil {
			t.Fatal(err)
		}
		var points []string
		for _, b := range bs {
			if b.Stop.Root == root {
				for _, d := range b.Board.Rows {
					points = append(points, d.StopPointID)
				}
			}
		}
		if !slices.Equal(points, []string{root}) {
			t.Errorf("asked by %q, the calls of %s are at %v", key, root, points)
		}
	}
}
