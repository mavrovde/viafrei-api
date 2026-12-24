package roads

import (
	"regexp"
	"strings"
	"testing"
)

// The platform's cleaning rule's own cases (entry-text.test.ts), each
// expected value taken from them, not from the code under test.

func cleaned(in string, lang ...string) any {
	l := ""
	if len(lang) > 0 {
		l = lang[0]
	}
	if out := CleanRoadEntryText(&in, l); out != nil {
		return *out
	}
	return nil
}

func expectCleaned(t *testing.T, cases [][2]any, lang ...string) {
	t.Helper()
	for _, c := range cases {
		if got := cleaned(c[0].(string), lang...); got != c[1] {
			t.Errorf("%q: %#v, want %#v", c[0], got, c[1])
		}
	}
}

func TestCleanRoadEntryTextDropsPlaceholdersIdsAndRecords(t *testing.T) {
	if CleanRoadEntryText(nil, "") != nil {
		t.Error("nil")
	}
	expectCleaned(t, [][2]any{
		{"null - null", nil}, {"Baustelle B438: null - null", "Baustelle B438"}, {"entfällt", nil},
		{"Leitungsarbeiten — Vollsperrung — G", "Leitungsarbeiten — Vollsperrung"}, {"G", nil}, {"Strecke", nil}, {"stretch", nil},
		{"Keine", nil}, {"Genehmigungszeitraum", nil}, {"-", nil}, {"   ", nil},
		{"STR_Einbahnstraße_Musterweg_Richtung_Osten", "Einbahnstraße Musterweg Richtung Osten"}, {"Sperrung: STR_00123_45", "Sperrung"},
		{"zwischen Musterstra?e und Beispiel-Muster-Straße", "zwischen Musterstraße und Beispiel-Muster-Straße"},
		{"zwischen Musterstra�e und Kiel", "zwischen Musterstraße und Kiel"}, {"M�nchener Platz", nil},
		{"Ist die Straße frei?", "Ist die Straße frei?"}, {"Gro?e Stra?e am Schlo?", "Große Straße am Schloß"},
		{"TestheimerStraße", "Testheimer Straße"}, {"LangeStraße (Sachsen)", "Lange Straße (Sachsen)"}, {"MusterauerWeg", "Musterauer Weg"},
		{"BismarckStraße", "Bismarckstraße"}, {"Hauptstraße, Ecke Theaterstraße", "Hauptstraße, Ecke Theaterstraße"},
		{"Am BismarckStr. 3 und GoetheRing", "Am Bismarckstr. 3 und Goethe Ring"}, {"BismarckStraßenbahn", "BismarckStraßenbahn"},
		{"Keine Durchfahrt für Lkw", "Keine Durchfahrt für Lkw"}, {"Umleitung über G-Straße", "Umleitung über G-Straße"},
		{"9900001A", nil}, {"A544 - 9900001A", "A544"}, {"9900001A; Musterfeld - Musterau-Festplatz", "Musterfeld - Musterau-Festplatz"},
		{"004078; EWE_0131", nil}, {"Brueckenneubau_Musterbach_12345", "Brueckenneubau Musterbach"},
		{"Baustelle - B96/B101 - 01067", "Baustelle - B96/B101 - 01067"}, {"B96/B101 - 9900001A", "B96/B101"},
	})
	for _, road := range []string{"A544", "L1025", "B 183A", "S93", "K7441", "B183A", "A1", "B96/B101", "L1025/L1030", "A1/A3", "K7441/K7442", "St2345/St2346", "01067", "D-01067"} {
		if got := cleaned(road); got != road {
			t.Errorf("%s: %v", road, got)
		}
	}
	if !IsRoadEntryPlaceholder(" NULL ") || IsRoadEntryPlaceholder("Nullstellung") {
		t.Error("placeholder")
	}
	for in, want := range map[string]bool{
		"9900001A": true, "2026-055818": true, "km 80,3": false, "06217 Merseburg": false, "Brueckenneubau_Musterbach_12345": true,
		"Brueckenneubau_Musterbach_12": false, "Brueckenneubau Musterbach_12345": false, "B96/B101": false, "01067": false, "D-01067": false,
		"A544/9900001A": true, "12345/67890": true, "B96/123456": true, "13.04.-01.10.2026": false, "": false, "DE_Wagen_76131 (öffentlich)": false, "DE_Wagen_76131": true,
	} {
		if IsRoadEntryRecordNumber(in) != want {
			t.Errorf("record %q: want %v", in, want)
		}
	}
}

func TestCleanRoadEntryTextDropsTheOperatorsMarkersAndRoundsLengths(t *testing.T) {
	expectCleaned(t, [][2]any{
		{"Grundhafte Instandsetzung Grenze D_ABC - AK Musterau - __TB 001 FR D - FR D", "Grundhafte Instandsetzung Grenze D_ABC - AK Musterau"},
		{"Fahrbahnerneuerung (Musterbau) - __Bauphase 1.0 AS Testheim-Ost", "Fahrbahnerneuerung (Musterbau) - AS Testheim-Ost"},
		{"__TB 001", nil}, {"Vor __TB 1.0x Nach", "Vor 1.0x Nach"}, {"__TBx1 Ende", "__TBx1 Ende"},
		{"Behelf für Sperrung Nebenfahrbahn KBW A97-A970 - Spureinzug FR MR", "Behelf für Sperrung Nebenfahrbahn KBW A97-A970 - Spureinzug"},
		{"Sperrung - FR NL", "Sperrung"}, {"Ziel (FR NL) frei", "Ziel (FR NL) frei"}, {"Ziel FR NL) frei", "Ziel ) frei"}, {"FR ABCD bleibt", "FR ABCD bleibt"},
		{"A97 Musterbrücke Testheim - Bauphase Sicherung 1 FR Musterstadt - Lage-1", "A97 Musterbrücke Testheim - Bauphase Sicherung 1 FR Musterstadt"},
		{"A97 - Einschränkungen BW AK Musterauer Südkreuz - AlD 9001 - im AK Musterauer Südkreuz", "A97 - Einschränkungen BW AK Musterauer Südkreuz - im AK Musterauer Südkreuz"},
		{"A97 Brückenneubau Hochbrücke Testheim - Bauphase - Lage-1", "A97 Brückenneubau Hochbrücke Testheim - Bauphase"},
		{"A97 zw. Musterau-Lindenhain → Kreuz Musterau 8,916 km", "A97 zw. Musterau-Lindenhain → Kreuz Musterau 8,9 km"},
		{"A97 zw. Testwald → Bad Musterbrunn/Testkron 12,998 km", "A97 zw. Testwald → Bad Musterbrunn/Testkron 13,0 km"},
		{"A970 zw. Musterauer Südkreuz → Langmuster 0,163 km", "A970 zw. Musterauer Südkreuz → Langmuster 0,2 km"},
		{"A97, Musterhagen, Rampe F → G 0,038 km", "A97, Musterhagen, Rampe 40 m"},
		{"A3 Rampe 0,000 km", "A3 Rampe 0,000 km"}, {"A3 Rampe 0,004 km", "A3 Rampe 0,004 km"}, {"A3 Rampe 0,005 km", "A3 Rampe 10 m"},
		{"Länge 1,25 km", "Länge 1,3 km"}, {"Abschnitt 1.234,5 km", "Abschnitt 1.234,5 km"},
		{"A97 Musterbrücke Testheim - Brückeninstandsetzung", "A97 Musterbrücke Testheim - Brückeninstandsetzung"},
		{"Tangente A97 MST nach A970 TH", "Tangente A97 MST nach A970 TH"}, {"km 80,3", "km 80,3"},
		{"FRANKFURT - Lagerhalle", "FRANKFURT - Lagerhalle"}, {"Umleitung über Lage-Heiden", "Umleitung über Lage-Heiden"},
	})
	expectCleaned(t, [][2]any{{"A97 zw. Musterau-Lindenhain → Kreuz Musterau 8,916 km", "A97 zw. Musterau-Lindenhain → Kreuz Musterau 8.9 km"}}, "en")
	expectCleaned(t, [][2]any{{"A97 zw. Musterau-Lindenhain → Kreuz Musterau 8,916 km", "A97 zw. Musterau-Lindenhain → Kreuz Musterau 8,9 km"}}, "de")
}

func TestCleanRoadEntryTextCutsTheContactClauses(t *testing.T) {
	expectCleaned(t, [][2]any{
		{"Asphaltsanierung. Auftraggeber: Stadt X - Tiefbauamt. Ausführende Firma: Muster GmbH & Co.KG, Musterweg 1, 12345 Musterstadt. Baustellenhotline der Stadt X: 0000-000-0000.", "Asphaltsanierung."},
		{"Störung Wasserversorgung. Auftraggeber: Stadtwerke X, Tel.: 0000-0000-000. Ausführende Firma: Muster GmbH. https://www.example.de/", "Störung Wasserversorgung."},
		{"Halbseitige Sperrung der Fahrbahn, Verlegung Versorgungsleitungen Auftraggeber: Stadtwerke X, 0000-0000-000.", "Halbseitige Sperrung der Fahrbahn, Verlegung Versorgungsleitungen"},
		{"Aufstellung Netzverteilerschrank. Auftraggeber: Muster GmbH. Ausführung: Muster Infrastruktur GmbH. Baustellenhotline: 0000-000-0000.", "Aufstellung Netzverteilerschrank."},
		{"Stützwandsanierung. Ausführendes Unternehmen: Muster GmbH. Baustellenhotline: 0000-000-0000.", "Stützwandsanierung."},
		{"Sanierung Stollen, Musterstraße - Ecke Ruhrstraße. Unternehmer: Muster GmbH, Musterstraße 9a, 12345 Musterstadt.", "Sanierung Stollen, Musterstraße - Ecke Ruhrstraße."},
		{"Erneuerung der Kanalanlage. Bauleitung ESW: person@example.de. Baustellenhotline der Stadt X: 0000", "Erneuerung der Kanalanlage."},
		{"Private Baumaßnahme - Vollsperrung Musterweg - Umleitung über Beispielallee - Verantwortliche Personen: Bauherren (Musterweg 99 X) - Ausführende Firma: Muster", "Private Baumaßnahme - Vollsperrung Musterweg - Umleitung über Beispielallee"},
		{"Halbseitige Sperrung wg. privatem Hochbauprojekt. Halteverbotszonen beachten. Kontakt: person@example.de.", "Halbseitige Sperrung wg. privatem Hochbauprojekt. Halteverbotszonen beachten."},
		{"Hausanschlüsse Breitbandausbau. Auftragnehmer: Firma Muster GmbH.", "Hausanschlüsse Breitbandausbau."},
		{"Vollsperrung, Infos unter www.example.de oder person@example.de", "Vollsperrung, Infos unter oder"},
		{"Auftraggeber: Stadt X", nil}, {"XKontakt: a Kontakt: b", "XKontakt: a"},
		{"Bauherr ist das Regierungspräsidium Karlsruhe", "Bauherr ist das Regierungspräsidium Karlsruhe"},
		{"Ausführung durch die Straßenbaufirma bei den Betroffenen", "Ausführung durch die Straßenbaufirma bei den Betroffenen"},
		{"Telefonzelle Musterhof - Vollsperrung", "Telefonzelle Musterhof - Vollsperrung"},
		{"Neubau Kontaktstelle - halbseitige Sperrung", "Neubau Kontaktstelle - halbseitige Sperrung"},
	})
}

func TestCleanRoadEntryTextDropsThePlanningCodes(t *testing.T) {
	expectCleaned(t, [][2]any{
		{"Flussbr. Musterort - xx_Zulaufstrecken D7 - (c) 2+2", "Flussbr. Musterort - Zulaufstrecken D7 - 2+2"},
		{"BW Musterstraße - xx_Bauphase 1.0", "BW Musterstraße"},
		{"Flussbrücke Musterort - xx_BP 4.0 beide FR - FR Testheim", "Flussbrücke Musterort - beide FR - FR Testheim"},
		{"(ABCDE) Umbau AD Musterau - __(A97) TB 901 (XYZ)", "(ABCDE) Umbau AD Musterau - (A97) TB 901 (XYZ)"},
		{"A97 - Ersatzneubau TB Mustertal - AlD 9002 - abgeschlossen - BP 1.2 und 1.3 - FR Musterstadt - 2-streifig", "A97 - Ersatzneubau TB Mustertal - abgeschlossen - FR Musterstadt - 2-streifig"},
		{"A97, Musterauer Dreieck, Rampe D → A 0,9 km", "A97, Musterauer Dreieck, Rampe 0,9 km"},
		{"AS Testsee, Grundhafte Erneuerung  - Bauphase 1b, Rifa Musterstadt - Lage-1", "AS Testsee, Grundhafte Erneuerung, Rifa Musterstadt"},
		{"B999 - 6-str. Ausbau - AlD 9003 - abgeschlossen - BP2 - 3s plus 1 - 3 auf Richtung MU km 11,1 bis km 18,3 - Lage-1", "B999 - 6-str. Ausbau - abgeschlossen - 3s plus 1 - 3 auf Richtung MU km 11,1 bis km 18,3"},
		{"Bauphase 0: 07.04.-13.04.2026 Bauphase 1a: 13.04.-01.10.2026", "Bauphase 0: 07.04.-13.04.2026 Bauphase 1a: 13.04.-01.10.2026"},
		{"Bauphase 2", "Bauphase 2"}, {"xx_BP 1.0", "xx_BP 1.0"}, {"null - null", nil},
		{"Rampe G → H 90 m", "Rampe 90 m"}, {"Rampe K99 A97-> A970", "Rampe K99 A97-> A970"}, {"Rampe Musterau → Testheim", "Rampe Musterau → Testheim"},
		{"Rampe G → Hx frei", "Rampe G → Hx frei"},
	})
	text := "Flussbr. Musterort - xx_ (A970) TB 902 beide FR - BP 2.1 Vollsperrung nachts FR Musterstadt, Fahrtrichtung Testheim, Talbrücke Musterbach - (c) 2+2 - __(A97)"
	out := cleaned(text).(string)
	for _, w := range []string{"FR Musterstadt", "beide FR", "Fahrtrichtung", "A970", "(A97)", "Flussbr.", "Talbrücke", "TB", "Vollsperrung", "nachts", "2+2"} {
		if !strings.Contains(out, w) {
			t.Errorf("keep-list %q lost: %q", w, out)
		}
	}
	if regexp.MustCompile(`xx_|__|BP 2\.1|\(c\)`).MatchString(out) {
		t.Errorf("a code left: %q", out)
	}
}

func TestCleanRoadEntryTextSaysAWholeRepeatOnce(t *testing.T) {
	twice := "A97 von Musterteich (Parkplatz) nach Testheim-Süd (AS) Beschilderungsarbeiten"
	expectCleaned(t, [][2]any{
		{twice + " - " + twice, twice},
		{"AS Nord - AS Süd: Fahrbahnerneuerung - AS Nord - AS Süd: Fahrbahnerneuerung", "AS Nord - AS Süd: Fahrbahnerneuerung"},
		{"AS Nord - AS Süd - AS Nord", "AS Nord - AS Süd - AS Nord"},
		{"AS A - AS B: Fahrstreifen gesperrt; AS B - AS C: Fahrstreifen gesperrt", "AS A - AS B: Fahrstreifen gesperrt; AS B - AS C: Fahrstreifen gesperrt"},
		{"Brücke Nord - Brücke Nord-Ost", "Brücke Nord - Brücke Nord-Ost"}, {"Fahrbahnerneuerung", "Fahrbahnerneuerung"},
	})
	for in, want := range map[string]string{twice + " - " + twice: twice, "X; X; X": "X", "A  -  B - A - B": "A  -  B"} {
		if got := WithoutRepeat(in); got != want {
			t.Errorf("%q: %q", in, got)
		}
	}
}

func TestToFixedIsJavaScripts(t *testing.T) {
	for v, want := range map[float64]string{1.25: "1.3", 1.15: "1.1", 9.916: "9.9", 10.998: "11.0", 0.154: "0.2", 2.75: "2.8", 0.95: "0.9"} {
		if got := toFixed1(v); got != want {
			t.Errorf("%v: %s, want %s", v, got, want)
		}
	}
}
