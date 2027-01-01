//go:build integration

package store_test

import (
	"cmp"
	"context"
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/mavrovde/viafrei-api/internal/adapters/store"
	"github.com/mavrovde/viafrei-api/internal/domain/transit"
	"github.com/mavrovde/viafrei-api/internal/testkit/req"
)

// plantedTown is a town of the gazetteer with its district key and people.
type plantedTown struct {
	name, key string
	people    int
}

// plantedStop is a stop of the timetable; register and rank make it a station
// of DB's register in the town of its district, idle one nothing leaves from.
type plantedStop struct {
	id, name, register string
	rank               int
	idle               bool
}

// townsWith is a store over the planted towns and stops.
func townsWith(t *testing.T, towns []plantedTown, stops []plantedStop) *store.Store {
	t.Helper()
	st, _ := private(t, townsSeed(towns, stops)...)
	return st
}

// townsSeed are the statements that plant the towns and stops.
func townsSeed(towns []plantedTown, stops []plantedStop) []string {
	var places, at, held, served []string
	for i, w := range towns {
		places = append(places, fmt.Sprintf(`('city', '%s', '%s', 'bkg_gvisys', 'vf-main-%d', '%s001', %d, now(), now(), vf_test.point(null))`, w.name, transit.NameFold(w.name), i, w.key, w.people))
	}
	for i, s := range stops {
		at = append(at, fmt.Sprintf(`(1, '%s', '%s', vf_test.point(null), 1)`, s.id, s.name))
		if !s.idle {
			served = append(served, s.id)
		}
		if s.register != "" {
			held = append(held, fmt.Sprintf(`('9497%04d', '%s', 'test', now(), now(), now(), '%s', 'db_stada', '94970%04d', nullif(%d, 0), '%s001')`, i, s.register, s.id, i, s.rank, strings.Split(s.id, ":")[1]))
		}
	}
	return []string{
		`insert into public.gazetteer_places (kind, name, name_norm, source_id, external_id, admin_code, population, first_seen_at, last_seen_at, geom) values ` + strings.Join(places, ", "),
		`insert into public.stops (gtfs_feed_key, id, name, geom, location_type) values ` + strings.Join(at, ", "),
		`insert into public.db_stations (station_no, name, content_hash, first_seen_at, last_seen_at, updated_at, ifopt, source_id, eva_no, category, municipality_code) values ` + strings.Join(held, ", "),
		leaves(served...),
	}
}

// asked are the stations a name finds, each by its id without its timetable's key, and
// behind it the town it is said to be meant for.
func asked(t *testing.T, st *store.Store, q transit.Query) []string {
	t.Helper()
	ss, _, err := st.Stations(bounded(t), q, []string{"delfi_static"})
	if err != nil {
		t.Fatalf("%q: %v", q.Text, err)
	}
	out := []string{}
	for _, s := range ss {
		town := ""
		if s.TownNamed != nil {
			town = "=" + *s.TownNamed
			if s.TownBy == nil || *s.TownBy != "bkg_gvisys" {
				t.Errorf("%q: the gazetteer that names %s is not credited", q.Text, *s.TownNamed)
			}
		}
		out = append(out, strings.TrimPrefix(s.ID, "1:")+town)
	}
	return out
}

// A city's bare name finds its main station, for a board and, among the
// railway stations, for a station page: of the 16 capitals and the cities of
// mainStations, and of those whose official name is longer than the one people
// say. Beside each stand what led there before: a stop of the bare name nothing
// leaves from, one of a hamlet that is served, a second stop of the station's
// name without departures, and another station of the town.
func TestABareCityNameFindsItsMainStation(t *testing.T) {
	req.Covers(t, "FR-TRANSIT-001")
	type city struct{ said, town, stop, register string }
	cities := []city{
		{"Münster", "Münster", "Münster Hauptbahnhof", "Münster (Westf) Hbf"},
		{"Aachen", "Aachen", "Aachen, Hbf", "Aachen Hbf"},
		{"Halle", "Halle (Saale)", "Halle (Saale) Hbf", "Halle (Saale) Hbf"},
		{"Freiburg", "Freiburg im Breisgau", "Freiburg Hauptbahnhof", "Freiburg (Breisgau) Hbf"},
		{"Frankfurt", "Frankfurt am Main", "Frankfurt (Main) Hauptbahnhof", "Frankfurt (Main) Hbf"},
	}
	for _, m := range mainStations {
		if !slices.ContainsFunc(cities, func(c city) bool { return strings.HasPrefix(m.city, c.said) }) {
			cities = append(cities, city{m.city, m.city, m.stop, cmp.Or(m.db, m.city+" Hbf")})
		}
	}
	var towns []plantedTown
	var stops []plantedStop
	for i, c := range cities {
		key, small := fmt.Sprintf("97%03d", i), fmt.Sprintf("98%03d", i)
		towns = append(towns, plantedTown{c.town, key, 200_000}, plantedTown{c.said + " (Dorf)", small, 9_000})
		stops = append(stops,
			plantedStop{id: "de:" + key + ":1", name: c.said, idle: true},
			plantedStop{id: "de:" + key + ":2", name: c.stop, idle: true},
			plantedStop{id: "de:" + key + ":5", name: c.stop, register: c.register, rank: 2},
			plantedStop{id: "de:" + key + ":6", name: c.said + " Ost", register: c.said + " Ost", rank: 1},
			plantedStop{id: "de:" + small + ":1", name: c.said},
			plantedStop{id: "de:" + small + ":2", name: c.said + " (Dorf)", register: c.said + " (Dorf)", rank: 6})
	}
	st := townsWith(t, towns, stops)
	for i, c := range cities {
		t.Run(c.said, func(t *testing.T) {
			want := fmt.Sprintf("de:97%03d:5=%s", i, c.town)
			for _, railway := range []bool{false, true} {
				got := asked(t, st, transit.Query{Text: c.said, Limit: 10, Railway: railway})
				if len(got) < 2 || got[0] != want || strings.Contains(strings.Join(got[1:], " "), "=") {
					t.Errorf("railway %t: %q, want %s first and it alone named", railway, got, want)
				}
			}
		})
	}
}

// A name that is a stop's whole name and only the beginning of a small town's
// finds the stop first; the town's station stands behind it, and before it
// where nothing leaves from the stop.
func TestAStopsWholeNameStandsBeforeASmallTownsStation(t *testing.T) {
	req.Covers(t, "FR-TRANSIT-001")
	towns := []plantedTown{{"Seeaue an der Plant", "97001", 20_000}, {"Lindaue v.d.Höhe", "97002", 50_000}, {"Idelaue am See", "97003", 20_000}, {"Großaue (Plant)", "97004", transit.MajorTown}, {"Bad Oberaue", "97005", 60_000}}
	st := townsWith(t, towns, []plantedStop{
		{id: "de:97901:1", name: "S Seeaue"}, {id: "de:97001:1", name: "Seeaue Bahnhof", register: "Seeaue (Plant)", rank: 4},
		// The station is called just so in the register: it is the one meant.
		{id: "de:97901:2", name: "Lindaue"}, {id: "de:97002:1", name: "Lindaue v.d.H. Bahnhof", register: "Lindaue", rank: 3},
		{id: "de:97901:3", name: "Idelaue", idle: true}, {id: "de:97003:1", name: "Idelaue, Bahnhof", register: "Idelaue (See)", rank: 4},
		{id: "de:97901:4", name: "Großaue"}, {id: "de:97004:1", name: "Großaue, Bahnhof", register: "Großaue (Plant)", rank: 4},
		{id: "de:97005:1", name: "Bad Oberaue", register: "Bad Oberaue", rank: 3},
	})
	for text, want := range map[string]string{
		"Seeaue":         "de:97901:1 de:97001:1=Seeaue an der Plant",
		"S Seeaue":       "de:97901:1 de:97001:1=Seeaue an der Plant",
		"Seeaue Bahnhof": "de:97001:1",
		"Lindaue":        "de:97002:1=Lindaue v.d.Höhe de:97901:2",
		"Idelaue":        "de:97003:1=Idelaue am See de:97901:3",
		"Großaue":        "de:97004:1=Großaue (Plant) de:97901:4",
		"Bad Oberaue":    "de:97005:1=Bad Oberaue",
	} {
		if got := strings.Join(asked(t, st, transit.Query{Text: text, Limit: 10}), " "); got != want {
			t.Errorf("%q: %s; want %s", text, got, want)
		}
	}
}

// Where no station is the town's main one, or towns of the name are alike, the
// stations to choose between lead, each with its town; an area leaves one. The
// page is cut behind them as behind any, and a main station nothing leaves from
// is none.
func TestTheStationsToChooseBetweenAreNamed(t *testing.T) {
	req.Covers(t, "FR-TRANSIT-001")
	st := townsWith(t, []plantedTown{{"Levaue", "97001", 160_000}, {"Neuaue (Weinberg)", "97002", 53_000}, {"Neuaue am Berge", "97003", 44_000}, {"Neuaue an der Orle", "97004", 5_000}, {"Stillaue", "97005", 30_000}},
		[]plantedStop{
			{id: "de:97001:1", name: "Levaue Mitte", register: "Levaue Mitte", rank: 4}, {id: "de:97001:2", name: "Opaue Bf", register: "Opaue", rank: 3},
			{id: "de:97001:3", name: "Levaue Süd", register: "Levaue Süd", rank: 5, idle: true}, {id: "de:97001:4", name: "Levaue Zoo"},
			{id: "de:97002:1", name: "Neuaue, Hauptbahnhof", register: "Neuaue (Weinb) Hbf", rank: 2}, {id: "de:97003:1", name: "Neuaue a Berge", register: "Neuaue a Berge", rank: 4},
			{id: "de:97004:1", name: "Neuaue (Orle)", register: "Neuaue (Orle)", rank: 6},
			{id: "de:97005:1", name: "Stillaue Bf", register: "Stillaue", rank: 4, idle: true}, {id: "de:97005:2", name: "Stillaue Markt"},
		})
	for _, c := range []struct {
		q    transit.Query
		want string
	}{
		{transit.Query{Text: "Levaue", Limit: 10}, "de:97001:2=Levaue de:97001:1=Levaue de:97001:4 de:97001:3"},
		{transit.Query{Text: "Levaue", Limit: 1}, "de:97001:2=Levaue"},
		{transit.Query{Text: "Neuaue", Limit: 10}, "de:97002:1=Neuaue (Weinberg) de:97003:1=Neuaue am Berge de:97004:1"},
		{transit.Query{Text: "Neuaue", Limit: 10, Area: "97003"}, ""},
		{transit.Query{Text: "Stillaue", Limit: 10}, "de:97005:2 de:97005:1"},
	} {
		got := strings.Join(asked(t, st, c.q), " ")
		if c.q.Area != "" {
			c.want = "de:97003:1=Neuaue am Berge"
			if !strings.HasPrefix(got, c.want) || strings.Contains(got, "Weinberg") {
				t.Errorf("%+v: %s; want %s first and alone", c.q, got, c.want)
			}
			continue
		}
		if got != c.want {
			t.Errorf("%+v: %s; want %s", c.q, got, c.want)
		}
	}
	if _, more, err := st.Stations(bounded(t), transit.Query{Text: "Levaue", Limit: 1}, []string{"delfi_static"}); err != nil || !more {
		t.Errorf("a cut page says so: %t, %v", more, err)
	}
}

// No read of a town's stations is left out in silence: each statement of a
// search whose text is the beginning of a town's name fails the search.
func TestATownsStationsFailOnEachStatement(t *testing.T) {
	_, pdb := private(t, townsSeed(
		[]plantedTown{{"Seeaue an der Plant", "97001", 20_000}},
		[]plantedStop{{id: "de:97901:1", name: "S Seeaue"}, {id: "de:97001:1", name: "Seeaue Bahnhof", register: "Seeaue (Plant)", rank: 4}})...)
	fst, f := faultyOn(t, pdb.ReaderURL)
	failEach(t, fst, f, "Stations", func(ctx context.Context, s *store.Store) error {
		_, _, err := s.Stations(ctx, transit.Query{Text: "Seeaue", Limit: 10}, []string{"delfi_static"})
		return err
	})
}
