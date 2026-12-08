package transit_test

import (
	"slices"
	"testing"

	"github.com/mavrovde/viafrei-api/internal/domain/transit"
)

// A station the OSM match decided names OpenStreetMap among the databases
// offered under the ODbL with the offer in the answer's language, the
// platform's words; any other names none and offers nothing.
func TestOSMStationsODbL(t *testing.T) {
	if transit.OSMStationsFamily != "osm_underground_stations" || transit.OSMStationsDatabase != "OpenStreetMap" {
		t.Errorf("family %q database %q", transit.OSMStationsFamily, transit.OSMStationsDatabase)
	}
	de := "Die Zuordnung der Haltestellen zu unterirdischen Stationen aus OpenStreetMap bieten wir als vollständige, maschinenlesbare Kopie (CSV) unter der ODbL 1.0 kostenlos auf Anfrage an; Kontakt im Impressum."
	en := "We offer the matching of stops to underground stations from OpenStreetMap as a complete machine-readable copy (CSV) under ODbL 1.0, free of charge on request; contact in the Impressum."
	for lang, want := range map[string]string{"de": de, "en": en, "": de, "fr": de} {
		dbs, offer := transit.OSMStationsODbL(true, lang)
		if !slices.Equal(dbs, []string{"OpenStreetMap"}) || offer != want || transit.OSMStationsODbLOffer(lang) != want {
			t.Errorf("%q: %v %q", lang, dbs, offer)
		}
	}
	if dbs, offer := transit.OSMStationsODbL(false, "en"); dbs == nil || len(dbs) != 0 || offer != "" {
		t.Errorf("not decided: %v %q", dbs, offer)
	}
}
