package roads

import (
	"fmt"
	"log/slog"
	"regexp"
	"slices"
	"strings"
	"sync"

	"github.com/mavrovde/viafrei-api/internal/domain/translation"
)

// rawCodeTerms are the enumeration values of the traffic-message exchange format a publisher may leave in
// its words, by the safety glossary's term each says (#105 B3). The entry
// rule writes a code with a term as the term's German word, which every
// language then reads term by term from the glossary; a code listed with
// no term ("") is taken out. A camel-case word that is no exchange-format value
// (a glued German word, "mitWechselampel") is not a code and is left to
// the glued-word rule. The record class conditions is not listed: it is an
// English word too, which a text may say.
var rawCodeTerms = map[string]string{
	// roadOrCarriagewayOrLaneManagementType
	"roadClosed":                    "fullyClosed",
	"carriagewayClosures":           "closed",
	"laneClosures":                  "closed",
	"rampClosures":                  "closed",
	"closedPermanentlyForTheWinter": "closed",
	"singleAlternateLineTraffic":    "",
	"contraflow":                    "",
	"narrowLanes":                   "",
	"hardShoulderRunning":           "",
	"useOfSpecifiedLanesOrCarriagewaysAllowed": "",
	"laneOrCarriagewayClosed":                  "closed",
	"intermittentShortTermClosures":            "closed",
	"newRoadworksLayout":                       "roadworks",
	"hardShoulderRunningInOperation":           "",
	"useOfHardShoulderAllowed":                 "",
	"doNotUseSpecifiedLanesOrCarriageways":     "",
	"keepToTheLeft":                            "",
	"keepToTheRight":                           "",
	// abnormalTrafficType
	"stationaryTraffic": "jam",
	"queuingTraffic":    "jam",
	"slowTraffic":       "",
	"heavyTraffic":      "",
	// accidentType
	"accident":                            "accident",
	"accidentInvolvingHeavyLorries":       "accident",
	"accidentInvolvingBuses":              "accident",
	"accidentInvolvingHazardousMaterials": "accident",
	"multipleVehicleCollision":            "accident",
	"seriousAccident":                     "accident",
	"earlierAccident":                     "accident",
	"accidentInvestigationWork":           "accidentInvestigation",
	// roadMaintenanceType
	"roadworks":             "roadworks",
	"maintenanceWork":       "roadworks",
	"constructionWork":      "roadworks",
	"resurfacingWork":       "roadworks",
	"roadMarkingWork":       "roadworks",
	"bridgeMaintenanceWork": "roadworks",
	"longTermRoadworks":     "longTermWorks",
	"roadworksClearance":    "",
	// poorEnvironmentType
	"fog":           "fog",
	"denseFog":      "fog",
	"patchyFog":     "fog",
	"freezingFog":   "fog",
	"ice":           "ice",
	"blackIce":      "ice",
	"icyPatches":    "ice",
	"slipperyRoad":  "ice",
	"heavySnowfall": "",
	"snowfall":      "",
	"strongWinds":   "",
	// vehicleObstructionType, obstructionType, animalPresenceType
	"vehicleOnWrongCarriageway": "wrongWayDriver",
	"vehicleOnWrongSide":        "wrongWayDriver",
	"objectOnTheRoad":           "hazard",
	"obstructionOnTheRoad":      "hazard",
	"peopleOnRoadway":           "hazard",
	"animalsOnTheRoad":          "hazard",
	"brokenDownVehicle":         "",
	"vehicleOnFire":             "danger",
	"dangerOfFire":              "danger",
	// situation record classes
	"abnormalTraffic":                        "",
	"roadOrCarriagewayOrLaneManagement":      "",
	"maintenanceWorks":                       "roadworks",
	"generalObstruction":                     "hazard",
	"vehicleObstruction":                     "",
	"animalPresenceObstruction":              "hazard",
	"poorEnvironmentConditions":              "",
	"nonWeatherRelatedRoadConditions":        "",
	"weatherRelatedRoadConditions":           "",
	"constructionWorks":                      "roadworks",
	"environmentalObstruction":               "hazard",
	"infrastructureDamageObstruction":        "hazard",
	"equipmentOrSystemFault":                 "",
	"operatorAction":                         "",
	"reroutingManagement":                    "",
	"generalNetworkManagement":               "",
	"speedManagement":                        "",
	"generalInstructionOrMessageToRoadUsers": "",
	"authorityOperation":                     "",
	"publicEvent":                            "",
	"disturbanceActivity":                    "",
	"carParks":                               "",
	"transitInformation":                     "",
	"roadsideServiceDisruption":              "",
	"roadsideAssistance":                     "",
	"networkManagement":                      "",
	"trafficElement":                         "",
}

// rawCodeWords are the German words of the codes with a term: the term's
// first German word in the glossary.
var rawCodeWords = mustWords(rawCodeWordsOf(rawCodeTerms, translation.Glossary()))

// mustWords is the table, or a panic at start: a code naming a term the
// glossary does not hold is a broken build, never a request's fault.
func mustWords(words map[string]string, err error) map[string]string {
	if err != nil {
		panic(err.Error())
	}
	return words
}

// rawCodeWordsOf is each code's term's first German word; an error names a
// code whose term the glossary does not hold.
func rawCodeWordsOf(terms map[string]string, glossary []translation.Term) (map[string]string, error) {
	de := map[string]string{}
	for _, t := range glossary {
		de[t.Key] = t.De[0]
	}
	out := map[string]string{}
	for code, key := range terms {
		if key == "" {
			continue
		}
		w, ok := de[key]
		if !ok {
			return nil, fmt.Errorf("roads: exchange-format code %s names no glossary term %s", code, key)
		}
		out[code] = w
	}
	return out, nil
}

// rawCodeToken is what is looked up in rawCodeTerms (codeOf): a word, words
// joined by underscores, or a whole web or mail address, which is no code
// whatever words it is made of.
var rawCodeToken = regexp.MustCompile(`(?:https?://|www\.)[^\s,;]+|[\p{L}\p{N}.@_-]+\.(?:de|com|eu|info|net|org)\b(?:/[^\s,;]*)?|\b(?:[a-z]+(?:_[a-z]+)+|[A-Z]+(?:_[A-Z]+)+)\b|[\p{L}\p{N}]+`)

// spelledCode is a whole token in the publishers' other spellings of an
// enumeration: road_closed, STATIONARY_TRAFFIC or ROADWORKS. A short word in
// capitals is none (ICE is a train). Its letters are ASCII, no part is empty.
var spelledCode = regexp.MustCompile(`^(?:[a-z]+(?:_[a-z]+)+|[A-Z]+(?:_[A-Z]+)+|[A-Z]{4,})$`)

// codeOf is the code of rawCodeTerms a token writes, and whether it is one: as
// it stands, or in another spelling (spelledCode).
func codeOf(w string) (string, bool) {
	code := w
	if spelledCode.MatchString(w) {
		parts := strings.Split(strings.ToLower(w), "_")
		for i, p := range parts[1:] {
			parts[i+1] = strings.ToUpper(p[:1]) + p[1:]
		}
		code = strings.Join(parts, "")
	}
	_, ok := rawCodeTerms[code]
	return code, ok
}

// roadSpace is the space inside a road number (A 7), roadNumber a token that
// names a road, and partEnd what stands between two parts of a text: any mark
// but a hyphen inside a word, and a dash between spaces.
var (
	roadSpace  = regexp.MustCompile(`\b(BAB|St|[ABEKLS])[ \x{00a0}]+(\d)`)
	roadNumber = regexp.MustCompile(`^(?:BAB|(?:BAB|St|[ABEKLS])\d+[a-z]?)$`)
	partEnd    = regexp.MustCompile(`[^\s_'’-]|\s-+\s|\n`)
)

// plainWord reports whether a code is written as one lower-case word, which
// is an English word too (contraflow, ice).
func plainWord(w string) bool { return strings.ToLower(w) == w && !strings.Contains(w, "_") }

// HasRawCode reports whether a German text carries an exchange-format code
// (codeOf): a text that may not be changed is then left out as a whole (#105
// B3). A plain word is a code where it is a whole part of the text, road
// numbers set aside ("A9 | roadworks", "contraflow"); among other words
// ("contraflow auf der A8") it is that word.
func HasRawCode(text string) bool {
	text = roadSpace.ReplaceAllString(text, "$1$2")
	code, others, end := false, false, 0
	for _, at := range rawCodeToken.FindAllStringIndex(text, -1) {
		if partEnd.MatchString(text[end:at[0]]) {
			if code && !others {
				return true
			}
			code, others = false, false
		}
		w := text[at[0]:at[1]]
		end = at[1]
		switch _, ok := codeOf(w); {
		case ok && !plainWord(w):
			return true
		case ok:
			code = true
		case !roadNumber.MatchString(w):
			others = true
		}
	}
	return code && !others
}

// HasRawCodeInEnglish is HasRawCode of an English text, in which a plain word
// (accident, fog) is that word wherever it stands.
func HasRawCodeInEnglish(text string) bool {
	return slices.ContainsFunc(rawCodeToken.FindAllString(text, -1), func(w string) bool {
		_, ok := codeOf(w)
		return ok && !plainWord(w)
	})
}

// codes counts the dropped codes; each is logged the first time.
var codes = struct {
	sync.Mutex
	log     *slog.Logger
	dropped map[string]int
}{dropped: map[string]int{}}

// LogDroppedCodes is where the first drop of each exchange-format code with no
// glossary term is logged (kind raw_code_dropped); nil logs nowhere.
func LogDroppedCodes(log *slog.Logger) {
	codes.Lock()
	defer codes.Unlock()
	codes.log = log
}

// DroppedCodes are how many times each code with no term was taken out
// since the start.
func DroppedCodes() map[string]int {
	codes.Lock()
	defer codes.Unlock()
	out := make(map[string]int, len(codes.dropped))
	for k, v := range codes.dropped {
		out[k] = v
	}
	return out
}

func dropped(code string) {
	codes.Lock()
	defer codes.Unlock()
	codes.dropped[code]++
	if codes.dropped[code] == 1 && codes.log != nil {
		codes.log.Warn("a raw exchange-format code with no glossary term was taken out of a publisher's words", "kind", "raw_code_dropped", "code", code)
	}
}

// withoutRawCodes is a segment with every exchange-format code written as its
// glossary term's German word, or taken out when it has none: no raw code
// reaches an answer, in any language (#105 B3).
func withoutRawCodes(segment string) string {
	return rawCodeToken.ReplaceAllStringFunc(segment, func(w string) string {
		code, ok := codeOf(w)
		if !ok {
			return w
		}
		if rawCodeTerms[code] == "" {
			dropped(code)
			return ""
		}
		return rawCodeWords[code]
	})
}

// WithoutRawCodes is an answered text with its exchange-format codes written as
// their terms' German words or taken out (withoutRawCodes), its spaces
// then single; a text with no code comes back as it is, byte for byte.
func WithoutRawCodes(text string) string {
	out := withoutRawCodes(text)
	if out == text {
		return text
	}
	return jsTrim(collapse(out))
}
