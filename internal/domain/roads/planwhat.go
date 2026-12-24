package roads

import (
	"regexp"
	"slices"
	"sort"
	"strings"

	"github.com/mavrovde/viafrei-api/internal/domain/translation"
)

// RecordCodes are the record and management types the road sources
// carry, as the platform's entry rule keys them: a code is a key for a plain
// phrase, never words a person reads.
var RecordCodes = []string{
	// situation record types
	"maintenanceWorks", "constructionWorks", "roadOrCarriagewayOrLaneManagement", "operatorAction", "abnormalTraffic",
	"reroutingManagement", "generalNetworkManagement", "generalObstruction", "publicEvent", "equipmentOrSystemFault",
	"vehicleObstruction", "carParks", "environmentalObstruction", "authorityOperation", "accident",
	"animalPresenceObstruction", "poorEnvironmentConditions", "nonWeatherRelatedRoadConditions", "transitInformation",
	"generalInstructionOrMessageToRoadUsers", "speedManagement", "disturbanceActivity", "weatherRelatedRoadConditions",
	"infrastructureDamageObstruction", "roadsideAssistance", "networkManagement", "trafficElement",
	// roadOrCarriagewayOrLaneManagementType values
	"roadClosed", "carriagewayClosures", "laneClosures", "narrowLanes", "contraflow", "singleAlternateLineTraffic",
	"newRoadworksLayout", "intermittentShortTermClosures", "useOfSpecifiedLanesOrCarriagewaysAllowed",
	"hardShoulderRunningInOperation", "laneOrCarriagewayClosed", "doNotUseSpecifiedLanesOrCarriageways",
	"closedPermanentlyForTheWinter", "keepToTheLeft", "keepToTheRight", "useOfHardShoulderAllowed",
}

func isRecordCode(s *string) bool { return s != nil && slices.Contains(RecordCodes, *s) }

// EntryTerms is the road-works vocabulary a measure is made of, in the
// platform's order: each term with the German spellings that name it.
var EntryTerms = []struct {
	Term      string
	Spellings []string
}{
	{"surfaceRepair", []string{"Fahrbahninstandhaltung", "Fahrbahninstandsetzung", "Instandsetzung auf/an der Deckschicht", "Instandsetzung der Deckschicht"}},
	{"surfaceRenewal", []string{"Erneuerung der Fahrbahn", "Erneuerung an der Fahrbahn", "Fahrbahnerneuerung", "Erneuerung an der Decke", "Deckenerneuerung", "Deckschichterneuerung", "Erneuerung an der Tragschicht / Oberbau", "Erneuerung des Oberbaus"}},
	{"vergeCare", []string{"Grünpflege", "Gehölzpflege", "Mäharbeiten", "Baumfällarbeiten"}},
	{"structureWorks", []string{"Bauwerksarbeiten", "Bauwerksprüfung", "Bauwerk", "BW"}},
	{"bridgeWorks", []string{"Brückeninstandsetzung", "Brückenarbeiten", "Brückenwartung", "Brückenprüfung", "Brückenumbau"}},
	{"bridgeNew", []string{"Brückenneubau", "Ersatzneubau"}},
	{"interchangeStructure", []string{"Hauptkreuzungsbauwerk", "Kreuzungsbauwerk"}},
	{"jointSealing", []string{"Längsfugenabdichtung", "Fugenabdichtung", "Fugensanierung"}},
	{"trafficSafety", []string{"Auf.- und Abbau der Verkehrssicherung", "Auf- und Abbau der Verkehrssicherung", "Auf-/Abbau Verkehrsführung", "Verkehrssicherung"}},
	{"trafficLayout", []string{"Änderung Verkehrsführung", "Verkehrsführung"}},
	{"siteSetup", []string{"Baustelleneinrichtung", "Absicherung Baustellenzufahrt"}},
	{"cleaning", []string{"Reinigungsarbeiten", "Tunnelreinigung", "Schilderreinigung"}},
	{"ruts", []string{"Spurrinnenprogramm", "Spurrinnen"}},
	{"gritSigns", []string{"Rollsplittschilder", "Rollsplitt"}},
	{"markings", []string{"Markierungsarbeiten", "Markierung"}},
	{"barriers", []string{"Arbeiten an Schutzeinrichtungen", "Schutzplankenarbeiten", "Schutzplanke", "Leitplanke"}},
	{"noiseBarrier", []string{"Neubau Lärmschutzwand", "Lärmschutzwand", "Schallschutzarbeiten"}},
	{"utilities", []string{"Leitungsarbeiten", "Arbeiten an Versorgungsleitungen", "Wasserleitungs- und Kanalisationsarbeiten", "Arbeiten der öffentlichen Versorgungsbetriebe", "Kanalarbeiten"}},
	{"drainage", []string{"Entwässerungsarbeiten", "Entwässerung"}},
	{"signs", []string{"Beschilderungsarbeiten", "Arbeiten an Maut- oder Verkehrszeichenbrücken", "Beschilderung"}},
	{"survey", []string{"Vermessungsarbeiten", "Bodenuntersuchungen"}},
	{"tunnelWorks", []string{"Tunnelwartung", "Tunnelinstandsetzung", "Tunnelnachrüstung"}},
	{"roadBuilding", []string{"Straßenausbau", "Straßenumbau", "Straßenneubau", "Um- und Ausbauarbeiten", "Anbau von Fahrstreifen", "Verbreiterung der Fahrbahn"}},
	{"junctionWorks", []string{"Umbau einer Anschlussstelle", "Neubau einer Anschlussstelle", "Sperrung einer Anschlussstelle", "Sperrung der Anschlussstelle"}},
	{"restAreaWorks", []string{"Arbeiten an Parkplätzen/Rastanlagen"}},
	{"accidentClearance", []string{"Beseitigung Unfallfolgen"}},
	{"acuteHazard", []string{"Akute Verkehrsgefaehrdung", "Akute Verkehrsgefährdung"}},
	{"maintenance", []string{"Unterhaltungsarbeiten", "Instandhaltung"}},
	{"mainLanes", []string{"Hauptspuren"}},
	{"carriagewayClosure", []string{"Sperrung Richtungsfahrbahn"}},
	{"foundations", []string{"Tiefbauarbeiten neben der Fahrbahn", "Tiefbau-/Fundamentarbeiten neben der Fahrbahn"}},
	{"cyclePath", []string{"Arbeiten an Geh-/Radwegen", "Neubau eines Radwegs", "Radwegneubau", "Radweginstandsetzung"}},
	{"other", []string{"Sonstiges"}},
	{"installation", []string{"Auf- und Abbau", "Auf.- und Abbau"}},
	{"works", []string{"Bauarbeiten", "Arbeiten"}},
}

// termSpellings are every spelling of every term folded into its words,
// longest first, so "Fahrbahninstandhaltung" is read before
// "Instandhaltung".
var termSpellings = func() []struct {
	term  string
	words []string
} {
	type spelling = struct {
		term  string
		words []string
	}
	var out []spelling
	for _, t := range EntryTerms {
		for _, s := range t.Spellings {
			out = append(out, spelling{t.Term, strings.Split(fold(s), " ")})
		}
	}
	sort.SliceStable(out, func(i, j int) bool {
		return utf16Len(strings.Join(out[i].words, " ")) > utf16Len(strings.Join(out[j].words, " "))
	})
	return out
}()

var (
	measureVersion = regexp.MustCompile(js(`\s+\d+(?:\.\d+)+\s*$`))
	measureEdges   = regexp.MustCompile(`^[` + jsSpace + `:,]+|[` + jsSpace + `:,]+$`)
	measureLead    = regexp.MustCompile(js(`^([^,]+?)\s*,\s*(.+)$`))
)

// MeasureOf is the measure a planning title states, said once: its halves
// around " - " without the road number, the stretch "von X (AS) nach Y
// (AD)" and a version tail; halves that say the same are one, a later half
// containing an earlier one replaces it. Nil when none is left.
func MeasureOf(title *string, road string) *string {
	if title == nil || jsTrim(*title) == "" {
		return nil
	}
	n := regexp.QuoteMeta(strings.TrimPrefix(road, "A"))
	roadRe := regexp.MustCompile(js(`(?i)^(?:A\s?` + n + `|BAB\s?` + n + `)\b[` + jsSpace + `:,]*`))
	bare := regexp.MustCompile(js(`(?i)^(?:A\s?` + n + `|BAB\s?` + n + `)$`))
	var parts []string
	for _, raw := range strings.Split(collapse(*title), " - ") {
		p := roadRe.ReplaceAllString(jsTrim(raw), "")
		if m := planTitleEnds.FindStringIndex(p); m != nil {
			p = jsTrim(p[:m[0]] + p[m[1]:])
		}
		p = jsTrim(measureEdges.ReplaceAllString(measureVersion.ReplaceAllString(p, ""), ""))
		if p == "" || roadRe.MatchString(p) || bare.MatchString(p) {
			continue
		}
		fp := fold(p)
		if slices.ContainsFunc(parts, func(q string) bool { return strings.Contains(fold(q), fp) }) {
			continue
		}
		if i := slices.IndexFunc(parts, func(q string) bool { return strings.Contains(fp, fold(q)) }); i >= 0 {
			parts[i] = p
		} else {
			parts = append(parts, p)
		}
	}
	if len(parts) == 0 {
		return nil
	}
	m := strings.Join(parts, " · ")
	return &m
}

// MeasureTerms are the terms of EntryTerms a measure is made of, in order
// and each once: matched on whole words over the folded text, the longest
// spelling first.
func MeasureTerms(measure *string) []string {
	out := []string{}
	if measure == nil {
		return out
	}
	type sub struct {
		f           string
		first, last bool
	}
	var subs []sub
	for _, w := range strings.FieldsFunc(*measure, isJSSpace) {
		fs := strings.Fields(fold(w))
		for k, f := range fs {
			subs = append(subs, sub{f, k == 0, k == len(fs)-1})
		}
	}
	for s := 0; s < len(subs); {
		hit := -1
		if subs[s].first {
			for k, sp := range termSpellings {
				end := s + len(sp.words) - 1
				if end >= len(subs) || !subs[end].last {
					continue
				}
				if slices.EqualFunc(sp.words, subs[s:end+1], func(w string, x sub) bool { return w == x.f }) {
					hit = k
					break
				}
			}
		}
		if hit < 0 {
			s++
			continue
		}
		if t := termSpellings[hit].term; !slices.Contains(out, t) {
			out = append(out, t)
		}
		s += len(termSpellings[hit].words)
	}
	return out
}

// What is what a plan is: its record type (nil for none), its measure
// in the publisher's German without the names of the stretch it is placed
// on (nil when none is stated), and the terms that measure is made of.
type What struct {
	Code    *string
	Measure *string
	Terms   []string
	// MeasureTranslation is Measure as Plan's texts are translated.
	MeasureTranslation *translation.Result
}

// WhatOf is what a plan is, as the platform's entry rule reads it: the
// publisher's works type where it states one ("Sonstiges" states none),
// else its title's measure; never a record code as the measure.
func WhatOf(eventType, title, worksType *string, road string) What {
	measure := MeasureOf(title, road)
	if worksType != nil && utf16Len(*worksType) <= 80 && fold(*worksType) != "sonstiges" {
		measure = worksType
	}
	w := What{Terms: MeasureTerms(measure), Measure: measure}
	if isRecordCode(eventType) {
		w.Code = eventType
	}
	if isRecordCode(measure) {
		w.Measure = nil
	}
	return w
}

// measureWithout is a measure without the names of the stretch it is placed
// on: a half that is such a name is dropped, as is such a name leading a
// half before its comma; any other word stays the publisher's. Nil when
// nothing is left.
func measureWithout(measure *string, names []string) *string {
	if measure == nil || len(names) == 0 {
		return measure
	}
	named := map[string]bool{}
	for _, n := range names {
		if f := foldName(n); f != "" {
			named[f] = true
		}
	}
	var kept []string
	for _, part := range strings.Split(*measure, " · ") {
		p := jsTrim(part)
		for m := measureLead.FindStringSubmatch(p); m != nil && named[foldName(m[1])]; m = measureLead.FindStringSubmatch(p) {
			p = jsTrim(m[2])
		}
		if !named[foldName(p)] {
			kept = append(kept, p)
		}
	}
	if len(kept) == 0 {
		return nil
	}
	out := strings.Join(kept, " · ")
	return &out
}

// withoutStretch is what with the placed stretch's junction names taken out
// of its measure, its terms re-read when that changed it.
func (w What) withoutStretch(p Placement) What {
	var names []string
	if p.Placed() {
		names = []string{p.From.Name}
		if p.lo != p.hi {
			names = append(names, p.To.Name)
		}
	}
	m := measureWithout(w.Measure, names)
	if m == w.Measure {
		return w
	}
	return What{Code: w.Code, Measure: m, Terms: MeasureTerms(m)}
}

// PlanDirection is which way a plan runs: toward the town (else the name) of
// the register's end its one Alert-C sense points to, both, or unknown.
type PlanDirection struct {
	Kind   string
	Toward *string
}

// planDirection is a plan's direction by its Alert-C senses against the
// register's order (positive is toward the register's last junction): both
// senses are both; one sense on a register of two junctions or more is
// toward that end; anything else unknown.
func planDirection(r *Register, senses []string) PlanDirection {
	pos, neg := slices.Contains(senses, "positive"), slices.Contains(senses, "negative")
	if slices.Contains(senses, "both") || pos && neg {
		return PlanDirection{Kind: "both"}
	}
	if r == nil || len(r.Junctions) < 2 || !pos && !neg {
		return PlanDirection{Kind: "unknown"}
	}
	end := r.Junctions[0]
	if pos {
		end = r.Junctions[len(r.Junctions)-1]
	}
	toward := end.Name
	if end.Town != nil {
		toward = end.Town.Name
	}
	return PlanDirection{Kind: "toward", Toward: &toward}
}
