package transit

// The OpenStreetMap match of a station page: a timetable station (DELFI's
// zHV, its IFOPT its DHID) whose page exists only because a tram or bus
// halt was matched to an underground OpenStreetMap station. The match is
// ODbL 1.0 (share-alike), so every answer showing such a station credits it
// and states the offer of a machine-readable copy, as today's station page
// does in its sources card.

// OSMStationsFamily is the match's source family, credited in
// meta.attribution where an OSM-decided station is shown.
const OSMStationsFamily = "osm_underground_stations"

// OSMStationsDatabase is the ODbL database the match is derived from, by
// the name the share-alike offer gives it.
const OSMStationsDatabase = "OpenStreetMap"

// OSMStationsODbLOffer is the share-alike offer of the match, in the answer's
// language: today's station page's words (its sources card), the link to
// the Impressum written as its name.
func OSMStationsODbLOffer(language string) string {
	if language == "en" {
		return "We offer the matching of stops to underground stations from OpenStreetMap as a complete machine-readable copy (CSV) under ODbL 1.0, free of charge on request; contact in the Impressum."
	}
	return "Die Zuordnung der Haltestellen zu unterirdischen Stationen aus OpenStreetMap bieten wir als vollständige, maschinenlesbare Kopie (CSV) unter der ODbL 1.0 kostenlos auf Anfrage an; Kontakt im Impressum."
}

// OSMStationsODbL are the ODbL databases and the offer of an answer that
// shows an OSM-decided station: none and an empty offer otherwise.
func OSMStationsODbL(osmDecided bool, language string) ([]string, string) {
	if !osmDecided {
		return []string{}, ""
	}
	return []string{OSMStationsDatabase}, OSMStationsODbLOffer(language)
}
