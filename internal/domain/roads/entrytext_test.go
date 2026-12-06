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
		{"STR_Einbahnstraße_Bischofsweg_Richtung_Osten", "Einbahnstraße Bischofsweg Richtung Osten"}, {"Sperrung: STR_00123_45", "Sperrung"},
		{"zwischen Lerchenstra?e und Herzog-Friedrich-Straße", "zwischen Lerchenstraße und Herzog-Friedrich-Straße"},
		{"zwischen Lerchenstra�e und Kiel", "zwischen Lerchenstraße und Kiel"}, {"M�nchener Platz", nil},
		{"Ist die Straße frei?", "Ist die Straße frei?"}, {"Gro?e Stra?e am Schlo?", "Große Straße am Schloß"},
		{"IngelheimerStraße", "Ingelheimer Straße"}, {"LangeStraße (Sachsen)", "Lange Straße (Sachsen)"}, {"HainicherWeg", "Hainicher Weg"},
		{"BismarckStraße", "Bismarckstraße"}, {"Hauptstraße, Ecke Theaterstraße", "Hauptstraße, Ecke Theaterstraße"},
		{"Am BismarckStr. 3 und GoetheRing", "Am Bismarckstr. 3 und Goethe Ring"}, {"BismarckStraßenbahn", "BismarckStraßenbahn"},
		{"Keine Durchfahrt für Lkw", "Keine Durchfahrt für Lkw"}, {"Umleitung über G-Straße", "Umleitung über G-Straße"},
		{"5103027A", nil}, {"A544 - 5103027A", "A544"}, {"5103027A; Würselen - Aachen-Europaplatz", "Würselen - Aachen-Europaplatz"},
		{"004078; EWE_0131", nil}, {"Brueckenneubau_Musterbach_12345", "Brueckenneubau Musterbach"},
		{"Baustelle - B96/B101 - 01067", "Baustelle - B96/B101 - 01067"}, {"B96/B101 - 5103027A", "B96/B101"},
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
		"5103027A": true, "2026-055818": true, "km 80,3": false, "06217 Merseburg": false, "Brueckenneubau_Musterbach_12345": true,
		"Brueckenneubau_Musterbach_12": false, "Brueckenneubau Musterbach_12345": false, "B96/B101": false, "01067": false, "D-01067": false,
		"A544/5103027A": true, "12345/67890": true, "B96/123456": true, "13.04.-01.10.2026": false, "": false, "DE_Wagen_76131 (öffentlich)": false, "DE_Wagen_76131": true,
	} {
		if IsRoadEntryRecordNumber(in) != want {
			t.Errorf("record %q: want %v", in, want)
		}
	}
}

func TestCleanRoadEntryTextDropsTheOperatorsMarkersAndRoundsLengths(t *testing.T) {
	expectCleaned(t, [][2]any{
		{"Grundhafte Instandsetzung Grenze D_BEL - AK Aachen - __TB 001 FR D - FR D", "Grundhafte Instandsetzung Grenze D_BEL - AK Aachen"},
		{"Fahrbahnerneuerung (Autmatec) - __Bauphase 1.0 AS Eschweiler-Ost", "Fahrbahnerneuerung (Autmatec) - AS Eschweiler-Ost"},
		{"__TB 001", nil}, {"Vor __TB 1.0x Nach", "Vor 1.0x Nach"}, {"__TBx1 Ende", "__TBx1 Ende"},
		{"Provisorium für Sperrung Parallelfahrbahn KBW A45-A485 - Spureinzug FR MR", "Provisorium für Sperrung Parallelfahrbahn KBW A45-A485 - Spureinzug"},
		{"Sperrung - FR NL", "Sperrung"}, {"Ziel (FR NL) frei", "Ziel (FR NL) frei"}, {"Ziel FR NL) frei", "Ziel ) frei"}, {"FR ABCD bleibt", "FR ABCD bleibt"},
		{"A61 Moselbrücke Winningen - Bauphase Sicherung 1 FR Koblenz - Lage-1", "A61 Moselbrücke Winningen - Bauphase Sicherung 1 FR Koblenz"},
		{"A45 - Einschränkungen BW AK Gießener Südkreuz - AlD 2160 - im AK Gießener Südkreuz", "A45 - Einschränkungen BW AK Gießener Südkreuz - im AK Gießener Südkreuz"},
		{"A9 Brückenneubau Hochbrücke Bayreuth - Bauphase - Lage-1", "A9 Brückenneubau Hochbrücke Bayreuth - Bauphase"},
		{"A44 zw. Aachen-Lichtenbusch → Kreuz Aachen 9,916 km", "A44 zw. Aachen-Lichtenbusch → Kreuz Aachen 9,9 km"},
		{"A9 zw. Trockau → Bad Berneck/Himmelkron 10,998 km", "A9 zw. Trockau → Bad Berneck/Himmelkron 11,0 km"},
		{"A485 zw. Gießener Südkreuz → Langgöns 0,154 km", "A485 zw. Gießener Südkreuz → Langgöns 0,2 km"},
		{"A100, Schmargendorf, Rampe F → G 0,042 km", "A100, Schmargendorf, Rampe 40 m"},
		{"A3 Rampe 0,000 km", "A3 Rampe 0,000 km"}, {"A3 Rampe 0,004 km", "A3 Rampe 0,004 km"}, {"A3 Rampe 0,005 km", "A3 Rampe 10 m"},
		{"Länge 1,25 km", "Länge 1,3 km"}, {"Abschnitt 1.234,5 km", "Abschnitt 1.234,5 km"},
		{"A61 Moselbrücke Winningen - Brückeninstandsetzung", "A61 Moselbrücke Winningen - Brückeninstandsetzung"},
		{"Tangente A45 FFM nach A485 BU", "Tangente A45 FFM nach A485 BU"}, {"km 80,3", "km 80,3"},
		{"FRANKFURT - Lagerhalle", "FRANKFURT - Lagerhalle"}, {"Umleitung über Lage-Heiden", "Umleitung über Lage-Heiden"},
	})
	expectCleaned(t, [][2]any{{"A44 zw. Aachen-Lichtenbusch → Kreuz Aachen 9,916 km", "A44 zw. Aachen-Lichtenbusch → Kreuz Aachen 9.9 km"}}, "en")
	expectCleaned(t, [][2]any{{"A44 zw. Aachen-Lichtenbusch → Kreuz Aachen 9,916 km", "A44 zw. Aachen-Lichtenbusch → Kreuz Aachen 9,9 km"}}, "de")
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
		{"Private Baumaßnahme - Vollsperrung Parkweg - Umleitung über Helenenbergweg - Verantwortliche Personen: Bauherren (Parkweg 1 A) - Ausführende Firma: Muster", "Private Baumaßnahme - Vollsperrung Parkweg - Umleitung über Helenenbergweg"},
		{"Halbseitige Sperrung wg. privatem Hochbauprojekt. Halteverbotszonen beachten. Kontakt: person@example.de.", "Halbseitige Sperrung wg. privatem Hochbauprojekt. Halteverbotszonen beachten."},
		{"Hausanschlüsse Breitbandausbau. Auftragnehmer: Firma Muster GmbH.", "Hausanschlüsse Breitbandausbau."},
		{"Vollsperrung, Infos unter www.example.de oder person@example.de", "Vollsperrung, Infos unter oder"},
		{"Auftraggeber: Stadt X", nil}, {"XKontakt: a Kontakt: b", "XKontakt: a"},
		{"Bauherr ist das Regierungspräsidium Karlsruhe", "Bauherr ist das Regierungspräsidium Karlsruhe"},
		{"Ausführung durch die Straßenbaufirma bei den Betroffenen", "Ausführung durch die Straßenbaufirma bei den Betroffenen"},
		{"Telefonzelle Kirschhof - Vollsperrung", "Telefonzelle Kirschhof - Vollsperrung"},
		{"Neubau Kontaktstelle - halbseitige Sperrung", "Neubau Kontaktstelle - halbseitige Sperrung"},
	})
}

func TestCleanRoadEntryTextDropsThePlanningCodes(t *testing.T) {
	expectCleaned(t, [][2]any{
		{"Rheinbr. Leverkusen - xx_Zulaufstrecken D7 - (c) 2+2", "Rheinbr. Leverkusen - Zulaufstrecken D7 - 2+2"},
		{"BW Merowingerstraße - xx_Bauphase 1.0", "BW Merowingerstraße"},
		{"Rheinbrücke Rodenkirchen - xx_BP 4.0 beide FR - FR Olpe", "Rheinbrücke Rodenkirchen - beide FR - FR Olpe"},
		{"(DEGES) Umbau AD Heumar - __(A4) TB 090 (AVS)", "(DEGES) Umbau AD Heumar - (A4) TB 090 (AVS)"},
		{"A1 - Ersatzneubau TB Liedbachtal - AlD 2834 - abgeschlossen - BP 1.2 und 1.3 - FR Köln - 2-streifig", "A1 - Ersatzneubau TB Liedbachtal - abgeschlossen - FR Köln - 2-streifig"},
		{"A66, Krifteler Dreieck, Rampe D → A 0,9 km", "A66, Krifteler Dreieck, Rampe 0,9 km"},
		{"AS Scharbeutz, Grundhafte Erneuerung  - Bauphase 1b, Rifa Lübeck - Lage-1", "AS Scharbeutz, Grundhafte Erneuerung, Rifa Lübeck"},
		{"B1 - 6-str. Ausbau - AlD 1344 - abgeschlossen - BP2 - 3s plus 1 - 3 auf Richtung DO km 31,1 bis km 38,3 - Lage-1", "B1 - 6-str. Ausbau - abgeschlossen - 3s plus 1 - 3 auf Richtung DO km 31,1 bis km 38,3"},
		{"Bauphase 0: 07.04.-13.04.2026 Bauphase 1a: 13.04.-01.10.2026", "Bauphase 0: 07.04.-13.04.2026 Bauphase 1a: 13.04.-01.10.2026"},
		{"Bauphase 2", "Bauphase 2"}, {"xx_BP 1.0", "xx_BP 1.0"}, {"null - null", nil},
		{"Rampe G → H 90 m", "Rampe 90 m"}, {"Rampe K31 A1-> A59", "Rampe K31 A1-> A59"}, {"Rampe Kassel → Dortmund", "Rampe Kassel → Dortmund"},
		{"Rampe G → Hx frei", "Rampe G → Hx frei"},
	})
	text := "Rheinbr. Leverkusen - xx_ (A59) TB 137 beide FR - BP 2.1 Vollsperrung nachts FR Köln, Fahrtrichtung Olpe, Talbrücke Brunsbach - (c) 2+2 - __(A4)"
	out := cleaned(text).(string)
	for _, w := range []string{"FR Köln", "beide FR", "Fahrtrichtung", "A59", "(A4)", "Rheinbr.", "Talbrücke", "TB", "Vollsperrung", "nachts", "2+2"} {
		if !strings.Contains(out, w) {
			t.Errorf("keep-list %q lost: %q", w, out)
		}
	}
	if regexp.MustCompile(`xx_|__|BP 2\.1|\(c\)`).MatchString(out) {
		t.Errorf("a code left: %q", out)
	}
}

func TestCleanRoadEntryTextSaysAWholeRepeatOnce(t *testing.T) {
	a52 := "A52 von Ickten (Parkplatz) nach Essen-Kettwig (AS) Beschilderungsarbeiten"
	expectCleaned(t, [][2]any{
		{a52 + " - " + a52, a52},
		{"AS Nord - AS Süd: Fahrbahnerneuerung - AS Nord - AS Süd: Fahrbahnerneuerung", "AS Nord - AS Süd: Fahrbahnerneuerung"},
		{"AS Nord - AS Süd - AS Nord", "AS Nord - AS Süd - AS Nord"},
		{"AS A - AS B: Fahrstreifen gesperrt; AS B - AS C: Fahrstreifen gesperrt", "AS A - AS B: Fahrstreifen gesperrt; AS B - AS C: Fahrstreifen gesperrt"},
		{"Brücke Nord - Brücke Nord-Ost", "Brücke Nord - Brücke Nord-Ost"}, {"Fahrbahnerneuerung", "Fahrbahnerneuerung"},
	})
	for in, want := range map[string]string{a52 + " - " + a52: a52, "X; X; X": "X", "A  -  B - A - B": "A  -  B"} {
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
