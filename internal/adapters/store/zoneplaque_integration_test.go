//go:build integration

package store_test

import (
	"slices"
	"testing"
	"time"

	"github.com/mavrovde/viafrei-api/internal/domain/geo"
	"github.com/mavrovde/viafrei-api/internal/domain/rules"
	"github.com/mavrovde/viafrei-api/internal/testkit/req"
)

// The curated zone list ships with the schema: an entry is found by any of
// its Gemeinde keys, and a seeded entry is read beside the shipped ones.
func TestZoneEntriesReadTheCuratedListByGemeinde(t *testing.T) {
	req.Covers(t, "SEC-030")
	st := seeded(t)
	plant(t, `insert into vf_seed.low_emission_zone_entry (entry_key, name, place_codes, plaque, covered, lifted_on)
values ('testdorf', 'Testdorf', array['99000101', '99000102'], null, false, '2025-01-31')`)
	got, err := st.ZoneEntries(bounded(t), []string{"09162000", "03241001", "99000102", "00000000"})
	if err != nil {
		t.Fatal(err)
	}
	by := map[string]rules.ListEntry{}
	for _, e := range got {
		by[e.Key] = e
	}
	// Expected from the platform's curated list, not from the code under test.
	if m := by["muenchen"]; len(by) != 3 || m.Name != "München" || m.Plaque == nil || *m.Plaque != "green" || !m.Covered || m.LiftedOn != nil {
		t.Errorf("München: %+v of %d", m, len(by))
	}
	if m := by["muenchen"]; !m.ReviewedOn.Equal(time.Date(2026, 10, 22, 0, 0, 0, 0, time.UTC)) ||
		m.SourceName != "Umweltbundesamt, Liste der Umweltzonen in Deutschland" || m.SourceURL != "https://gis.uba.de/website/umweltzonen/index.php#uwz" {
		t.Errorf("München's review and source: %+v", m)
	}
	// The list's own words (viafrei-database 0372), in German and English.
	if m := by["muenchen"]; m.Zone.De != "Umweltzone innerhalb des Mittleren Rings; der Mittlere Ring selbst ist frei befahrbar." ||
		m.Zone.En != "Zone inside the Mittlerer Ring; the ring road itself may be used freely." || m.Excluded.De != nil || m.Excluded.En != nil ||
		m.ToVerify.De == nil || *m.ToVerify.De != "ob zusätzlich ein Diesel-Fahrverbot gilt und für welche Euro-Normen" ||
		m.ToVerify.En == nil || *m.ToVerify.En != "whether an additional diesel ban applies and to which Euro classes" {
		t.Errorf("München's words: %+v", m)
	}
	if h := by["hannover"]; h.Plaque != nil || h.LiftedOn == nil || !h.LiftedOn.Equal(time.Date(2024, 2, 22, 0, 0, 0, 0, time.UTC)) ||
		h.Zone.En != "The low-emission zone was lifted on 22.02.2024 (Umweltbundesamt); no plaque is needed there any more — the signs on the spot still decide." ||
		h.ToVerify.De != nil || h.ToVerify.En != nil {
		t.Errorf("Hannover, lifted: %+v", h)
	}
	// A seeded entry takes the seed's forms: lifted first, then the closed licence of an uncovered entry.
	if d := by["testdorf"]; d.Covered || !slices.Equal(d.PlaceCodes, []string{"99000101", "99000102"}) ||
		d.Zone.De != "Die Umweltzone wurde am 31.01.2025 aufgehoben (Umweltbundesamt); eine Plakette ist dort nicht mehr nötig — maßgeblich bleibt die Beschilderung vor Ort." ||
		d.Excluded.En == nil || *d.Excluded.En != "The zone data for Testdorf is under a closed licence that forbids us to pass it on. This expressly does not mean there is no zone." ||
		d.ToVerify.De != nil {
		t.Errorf("seeded: %+v", d)
	}
	if got, err := st.ZoneEntries(bounded(t), []string{"99999999"}); err != nil || len(got) != 0 {
		t.Errorf("no entry: %+v %v", got, err)
	}
}

func TestZoneEntryNamedReadsTheCuratedListByNameOrAlias(t *testing.T) {
	req.Covers(t, "FR-RULES-001")
	st := seeded(t)
	// Expected from the platform's curated list: München's aliases name it.
	for _, name := range []string{"muenchen", "munich", "monacodibaviera"} {
		if e, err := st.ZoneEntryNamed(bounded(t), name); err != nil || e == nil || e.Name != "München" || !e.Covered {
			t.Errorf("%s: %+v %v", name, e, err)
		}
	}
	// Düsseldorf's entry states no zone: its data may not be carried.
	if e, err := st.ZoneEntryNamed(bounded(t), "dusseldorf"); err != nil || e == nil || e.Covered || e.Plaque != nil || e.SourceName == "" ||
		e.Zone.De != "Düsseldorf hat eine Umweltzone — welche Straßen dazugehören, steht hier aber nicht." || e.Excluded.De == nil ||
		*e.Excluded.De != "Die Zonendaten für Düsseldorf stehen unter einer geschlossenen Lizenz, die uns die Weitergabe verbietet. Das heißt ausdrücklich nicht, dass es keine Zone gibt: ohne grüne Plakette besser nicht hineinfahren und die Angaben der Stadt Düsseldorf sowie die Liste des Umweltbundesamts prüfen." {
		t.Errorf("Düsseldorf: %+v %v", e, err)
	}
	if e, err := st.ZoneEntryNamed(bounded(t), "matfienland"); err != nil || e != nil {
		t.Errorf("no entry: %+v %v", e, err)
	}
	if zs, err := st.Zones(bounded(t), rules.ZoneQuery{City: "München"}, []string{"lez_alpha"}, time.Now()); err != nil || zs != nil {
		t.Errorf("no zone row is read for a city: %+v %v", zs, err)
	}
}

// The Gemeinde that finds a list entry is the nearest municipality of the
// families asked within the reach, none beyond it.
func TestGemeindeAtReadsTheNearestMunicipalityWithinReach(t *testing.T) {
	req.Covers(t, "SEC-030")
	st := seeded(t)
	plant(t, `insert into vf_seed.place (place_id, place_kind, name, location, official_key, prominence, source_ref, origin_key, recorded_at, changed_at)
values ('99000101', 'municipality', 'Testdorf', st_setsrid(st_makepoint(-30.0, 72.0), 4326), '99000101', 1, 'bkg_gvisys', 'lez:t', '2026-03-28T00:00:00Z', '2026-03-28T00:00:00Z')`)
	near := geo.Point{Lat: 72.05, Lon: -30.0} // about 5.6 km north
	g, err := st.GemeindeAt(bounded(t), near, rules.GemeindeReachM, []string{"bkg_gvisys"})
	if err != nil || g == nil || g.Name != "Testdorf" || g.OfficialKey == nil || *g.OfficialKey != "99000101" || g.Family != "bkg_gvisys" {
		t.Errorf("near: %+v %v", g, err)
	}
	if g, err := st.GemeindeAt(bounded(t), near, 5000, []string{"bkg_gvisys"}); err != nil || g != nil {
		t.Errorf("beyond the reach: %+v %v", g, err)
	}
	if g, err := st.GemeindeAt(bounded(t), near, rules.GemeindeReachM, []string{"other"}); err != nil || g != nil {
		t.Errorf("another family: %+v %v", g, err)
	}
}
