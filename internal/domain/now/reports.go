package now

import (
	"math"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/mavrovde/viafrei-api/internal/domain/answers"

	"github.com/mavrovde/viafrei-api/internal/domain/translation"
)

// Reports is the topic of the ranked road reports.
const Reports Topic = "reports"

// The ranked reports' rules, as the site applies them.
const (
	// ReportCount is how many reports the tile ranks.
	ReportCount = 10
	// ReportsPerRoad is how many of them one road may hold: the road
	// operator publishes one item per direction and per segment, and one
	// closure must not spend the whole tile.
	ReportsPerRoad = 2
	// ReportRows is how many reports in force the read takes, at most,
	// interleaving the road operator's and the message publishers' halves.
	ReportRows = 5000
	// ReportsAutobahnFreshS is how old the road operator's newest sweep of
	// a road may be, in seconds, for its items to count as in force.
	ReportsAutobahnFreshS = 1800
	// ReportsCheckedIntervals is how many of its cadences a message
	// publisher's newest check may be old for its messages to count.
	ReportsCheckedIntervals = 3
	// ReportsStaleS is the age, in seconds, past which a report is stale.
	ReportsStaleS = 1800
	// longJamS is the published delay from which a jam ranks as long.
	longJamS = 600
	// sameStartS is how far apart, in seconds, two copies' starts may be.
	sameStartS = 600
	// sameDistanceM is how far apart two sources' copies' points may be.
	sameDistanceM = 1000
	// JunctionNearM is how far the nearest named junction is looked for.
	JunctionNearM = 25000
)

// ReportFamilies are the sources the ranked reports are read from.
func ReportFamilies() []string { return answers.Current().Reading(answers.ReadNational) }

// JunctionNamers are the families whose junction names may stand beside a
// report: the road operator's.
var JunctionNamers = []string{"autobahn"}

// ReportRow is one report in force as the store reads it.
type ReportRow struct {
	Origin, Source, SourceID, SourceKey                   string
	EventType, AbnormalTrafficType, Title, Subtitle, Road *string
	ReferentFrom, ReferentTo, Extent                      *string
	Lon, Lat                                              *float64
	Since, Until                                          *time.Time
	DelayS                                                *int
	LastSeen                                              time.Time
	JamRecord, WorksText                                  *bool
	// ByCode is true when the point is that of a location code (TMC).
	ByCode bool
}

// Event is one report as the ranking reads it.
type Event struct {
	Key, Source, Kind, What string
	// SourceKey is the publisher's own key of the record: a relay names its
	// message's author by it.
	SourceKey string
	// Untitled is true when the publisher gives no title: What is then its
	// record type or kind, a key and never words to show.
	Untitled                 bool
	EventType                *string
	Road                     *string
	Lon, Lat                 *float64
	Subtitle, Extent         *string
	ReferentFrom, ReferentTo *string
	Since, Until             *time.Time
	DelayS                   *int
	LastSeen                 time.Time
	Band                     int
	// ByCode is ReportRow's.
	ByCode bool
	Also   []string
}

// Located says whether the event has a road and a point to look a
// junction up by.
func (e Event) Located() bool { return e.Road != nil && e.Lon != nil && e.Lat != nil }

var jamTypes = []string{"QUEUING_TRAFFIC", "STATIONARY_TRAFFIC", "SLOW_TRAFFIC", "HEAVY_TRAFFIC"}

var eventTypeKinds = map[string]string{
	"accident": "accident", "abnormalTraffic": "jam", "constructionWorks": "roadworks", "maintenanceWorks": "roadworks",
	"roadworks": "roadworks", "roadOrCarriagewayOrLaneManagement": "restriction", "generalNetworkManagement": "restriction",
	"reroutingManagement": "restriction", "vehicleObstruction": "warning", "animalPresenceObstruction": "warning",
	"environmentalObstruction": "warning", "poorEnvironmentConditions": "warning",
}

// EventTypeKind is the kind of a message of a publisher's record type: the
// platform's road-now kind of a road event (roadNowKindOf, origin
// road_event), other for a type it does not know or none.
func EventTypeKind(t *string) string {
	if t != nil {
		if v, ok := eventTypeKinds[*t]; ok {
			return v
		}
	}
	return "other"
}

// StrategyEventTypes are the record types of a switched strategy.
var StrategyEventTypes = []string{"generalNetworkManagement", "reroutingManagement", "reroutingManagementEnhanced"}

// recommendation is the kind of a strategy its source switched: what the
// publisher recommends, never a restriction.
const recommendation = "recommendation"

// MessageKind is EventTypeKind of a message of source: a source of strategies
// recommends where another one restricts.
func MessageKind(source string, t *string) string {
	if t != nil && slices.Contains(StrategyEventTypes, *t) && answers.Of(source).Strategy {
		return recommendation
	}
	return EventTypeKind(t)
}

var bands = map[string]int{"closure": 0, "accident": 1, "roadworks": 3, "jam": 4, "restriction": 5, "warning": 6, "other": 7, recommendation: 8}

// kindOf is a row's kind: the road operator's list, a warning of a jam
// type a jam; a message by its record type; a police jam message that is
// no jam now (its own words say works, or it is cleared) works or a
// restriction.
func kindOf(r ReportRow) string {
	if r.Origin == "autobahn" {
		k := "other"
		if r.EventType != nil {
			switch *r.EventType {
			case "closure", "roadworks", "warning":
				k = *r.EventType
			}
		}
		if k == "warning" && r.AbnormalTrafficType != nil && slices.Contains(jamTypes, *r.AbnormalTrafficType) {
			return "jam"
		}
		return k
	}
	k := MessageKind(r.Source, r.EventType)
	if k != "jam" || r.JamRecord == nil || *r.JamRecord {
		return k
	}
	if r.WorksText != nil && *r.WorksText {
		return "roadworks"
	}
	return "restriction"
}

func bandOf(kind string, delay *int) int {
	if kind == "jam" && delay != nil && *delay >= longJamS {
		return 2
	}
	return bands[kind]
}

var roadParts = regexp.MustCompile(`^([A-Z]+)0*(\d+)(.*)$`)

// normalRoad is a road number upper case, without spaces, dots, hyphens
// and leading zeros.
func normalRoad(road *string) *string {
	if road == nil {
		return nil
	}
	c := strings.Map(func(r rune) rune {
		if strings.ContainsRune(jsSpaces+"._-", r) {
			return -1
		}
		return r
	}, strings.ToUpper(*road))
	if c == "" {
		return nil
	}
	if m := roadParts.FindStringSubmatch(c); m != nil {
		c = m[1] + m[2] + m[3]
	}
	return &c
}

// EventOf is a row as an event.
func EventOf(r ReportRow) Event {
	kind := kindOf(r)
	what := kind
	if r.Title != nil {
		what = *r.Title
	} else if r.EventType != nil {
		what = *r.EventType
	}
	return Event{
		Key: r.Source + ":" + r.SourceID + "#" + r.SourceKey, Source: r.Source, SourceKey: r.SourceKey, Kind: kind, What: what, Untitled: r.Title == nil, EventType: r.EventType,
		Road: normalRoad(r.Road), Lon: r.Lon, Lat: r.Lat, Subtitle: r.Subtitle, Extent: r.Extent,
		ReferentFrom: r.ReferentFrom, ReferentTo: r.ReferentTo, Since: r.Since, Until: r.Until, DelayS: r.DelayS,
		LastSeen: r.LastSeen, Band: bandOf(kind, r.DelayS), ByCode: r.ByCode,
	}
}

func nullsLast[T any](a, b *T, f func(x, y T) int) int {
	switch {
	case a == nil && b == nil:
		return 0
	case a == nil:
		return 1
	case b == nil:
		return -1
	}
	return f(*a, *b)
}

// compareEvents is the ranking: the band (closure, accident, long jam,
// roadworks, jam, restriction, warning, other), then the longer delay,
// then the newer start, then the key.
func compareEvents(a, b Event) int {
	return CompareEvents(a, b)
}

// CompareEvents is the platform's ranking of road events (compareRoadNow):
// the band, then the longer delay, then the newer start, then the key.
func CompareEvents(a, b Event) int {
	if a.Band != b.Band {
		return a.Band - b.Band
	}
	if d := nullsLast(a.DelayS, b.DelayS, func(x, y int) int { return y - x }); d != 0 {
		return d
	}
	if d := nullsLast(a.Since, b.Since, func(x, y time.Time) int { return y.Compare(x) }); d != 0 {
		return d
	}
	return strings.Compare(a.Key, b.Key)
}

// staysBefore reports whether of two rows of one event a's stays, not b's.
func staysBefore(a, b string) bool {
	return answers.Of(a).DuplicateRank < answers.Of(b).DuplicateRank
}

func normText(s string) string {
	return strings.Join(strings.FieldsFunc(strings.ToLower(s), isJSSpace), " ")
}

func metresBetween(alat, alon, blat, blon float64) float64 {
	rad := math.Pi / 180
	dLat, dLon := (blat-alat)*rad, (blon-alon)*rad
	// float64(...) rounds each product: no fused multiply-add (arm64), as the platform's JS arithmetic.
	h := math.Pow(math.Sin(dLat/2), 2) + float64(math.Cos(alat*rad)*math.Cos(blat*rad)*math.Pow(math.Sin(dLon/2), 2))
	return 2 * 6371000 * math.Asin(math.Min(1, math.Sqrt(h)))
}

// sameEvent says whether two reports are one event published twice: one
// road, one band, starts within ten minutes, and the same words, or two
// sources' points within a kilometre.
func sameEvent(a, b Event) bool {
	if a.Road == nil || b.Road == nil || *a.Road != *b.Road || a.Band != b.Band {
		return false
	}
	if a.Since == nil || b.Since == nil || a.Since.Sub(*b.Since).Abs() > sameStartS*time.Second {
		return false
	}
	if normText(a.What) == normText(b.What) {
		return true
	}
	if a.Source == b.Source || a.Lat == nil || a.Lon == nil || b.Lat == nil || b.Lon == nil {
		return false
	}
	return metresBetween(*a.Lat, *a.Lon, *b.Lat, *b.Lon) <= sameDistanceM
}

// TopReports are the ranked reports: the rows ranked, each event published
// twice once (the source of precedence kept, the others credited beside
// it), at most two a road, at most ten.
func TopReports(rows []ReportRow) []Event {
	events := make([]Event, len(rows))
	for i, r := range rows {
		events[i] = EventOf(r)
	}
	slices.SortStableFunc(events, compareEvents)
	var kept []Event
	// sameEvent holds only between two events of one road and one band, so
	// each event is compared with the kept events of its own road and band
	// alone, in their kept order: the first that matches is the one a scan
	// of every kept event finds. A scan of all of them was quadratic over
	// the rows (4,498 on 2026-12-16: 135 ms of Germany now's answer).
	type bucket struct {
		road string
		band int
	}
	byBucket := map[bucket][]int{}
	for _, e := range events {
		i := -1
		var at bucket
		if e.Road != nil {
			at = bucket{*e.Road, e.Band}
			for _, j := range byBucket[at] {
				if sameEvent(kept[j], e) {
					i = j
					break
				}
			}
		}
		if i < 0 {
			if e.Road != nil {
				byBucket[at] = append(byBucket[at], len(kept))
			}
			kept = append(kept, e)
			continue
		}
		k := kept[i]
		winner, loser := k, e
		if staysBefore(e.Source, k.Source) {
			winner, loser = e, k
		}
		also := append(append(append([]string{}, k.Also...), e.Also...), loser.Source)
		also = slices.DeleteFunc(also, func(s string) bool { return s == winner.Source })
		slices.Sort(also)
		winner.Also = slices.Compact(also)
		kept[i] = winner
	}
	perRoad := map[string]int{}
	out := []Event{}
	for _, e := range kept {
		if e.Road != nil {
			perRoad[*e.Road]++
			if perRoad[*e.Road] > ReportsPerRoad {
				continue
			}
		}
		if out = append(out, e); len(out) == ReportCount {
			break
		}
	}
	return out
}

// --- the publisher's words ---

const jsSpaces = "\t\n\v\f\r \u00a0\u1680\u2000\u2001\u2002\u2003\u2004\u2005\u2006\u2007\u2008\u2009\u200a\u2028\u2029\u202f\u205f\u3000\ufeff"

// jsSpaceClass is jsSpaces as a regular expression's class body.
const jsSpaceClass = `\t\n\v\f\r \x{a0}\x{1680}\x{2000}-\x{200a}\x{2028}\x{2029}\x{202f}\x{205f}\x{3000}\x{feff}`

func isJSSpace(r rune) bool { return strings.ContainsRune(jsSpaces, r) }

func jsTrim(s string) string { return strings.TrimFunc(s, isJSSpace) }

var (
	spaceRun      = regexp.MustCompile(`[` + jsSpaceClass + `]+`)
	separatorRun  = regexp.MustCompile(`[` + jsSpaceClass + `\-–—_]+`)
	separatorMark = regexp.MustCompile(`[-–—_]`)
	titleHead     = regexp.MustCompile(`^[` + jsSpaceClass + `\-–—_|:,.]+`)
	titleTail     = regexp.MustCompile(`[` + jsSpaceClass + `\-–—_|:,.]+$`)
	nonValue      = regexp.MustCompile(`(?i)^(?:undefined|null|nan|n/?a|-+)$`)
	workOrder     = regexp.MustCompile(`[A-Za-zÄÖÜäöü]{0,6}[_ -]?\d{4}-\d{4,}(?:[_-][A-Za-z0-9]+)*[_-]?`)
	trailingRef   = regexp.MustCompile(`[` + jsSpaceClass + `]*[-–—][` + jsSpaceClass + `]*(?:[A-ZÄÖÜ][A-Za-zÄÖÜäöü]{1,3}[` + jsSpaceClass + `]+\d{2,6}|\d{1,4}-\d{1,4})[` + jsSpaceClass + `]*$`)
	roadLetters   = regexp.MustCompile(`^([A-Z]+)(\d+)$`)
	camelType     = regexp.MustCompile(`^[a-z]+(?:[A-Z][a-z0-9]*)+$`)
	directionRe   = regexp.MustCompile(`^[` + jsSpaceClass + `]*(.+?)[` + jsSpaceClass + `]*(?:-+>|–>|—>|→)[` + jsSpaceClass + `]*(.+?)[` + jsSpaceClass + `]*$`)
)

// collapseSeparatorRuns is a run of spaces and dashes holding two dashes
// or more as one spaced dash.
func collapseSeparatorRuns(text string) string {
	return separatorRun.ReplaceAllStringFunc(text, func(run string) string {
		if len(separatorMark.FindAllString(run, -1)) >= 2 {
			return " – "
		}
		return run
	})
}

// tidyTitle is a text with its spaces single, its dash runs one dash, and
// no separator at either end.
func tidyTitle(text string) string {
	s := collapseSeparatorRuns(spaceRun.ReplaceAllString(text, " "))
	return jsTrim(titleTail.ReplaceAllString(titleHead.ReplaceAllString(s, ""), ""))
}

func leadingRoad(road string) *regexp.Regexp {
	m := roadLetters.FindStringSubmatch(road)
	if m == nil {
		return nil
	}
	return regexp.MustCompile(`^(?:` + m[1] + `[` + jsSpaceClass + `]*0*` + m[2] + `|0*` + m[2] + `)\b`)
}

// TitleParts are a title's stretch (the part after a pipe) and its words
// without the road number and the publisher's internal references.
type TitleParts struct {
	Section, What *string
}

// titlePartsOf splits a report's title: "A97 | Musterau-Nord -
// Musterau-Süd" names a stretch; "A97 - Fahrbahnverbreiterung - AlD 9004"
// is Fahrbahnverbreiterung.
func titlePartsOf(road *string, title string) TitleParts {
	original := jsTrim(title)
	var re *regexp.Regexp
	if road != nil {
		re = leadingRoad(*road)
	}
	without := func(t string) string {
		if re == nil {
			return t
		}
		return re.ReplaceAllString(t, "")
	}
	if pipe := strings.Index(original, "|"); pipe >= 0 {
		section := tidyTitle(original[pipe+1:])
		head := tidyTitle(without(tidyTitle(original[:pipe])))
		if section != "" && !nonValue.MatchString(section) {
			p := TitleParts{Section: &section}
			if head != "" && !nonValue.MatchString(head) {
				p.What = &head
			}
			return p
		}
	}
	cleaned := tidyTitle(trailingRef.ReplaceAllString(workOrder.ReplaceAllString(without(original), " "), ""))
	if cleaned == "" || nonValue.MatchString(cleaned) {
		return TitleParts{}
	}
	return TitleParts{What: &cleaned}
}

// eventTitle is the event's title, empty when it is only its record type.
func eventTitle(e Event) string { return EventTitle(e) }

// EventTitle is the event's title as the platform's pages print it
// (eventTitle), empty when it is only its record type or kind.
func EventTitle(e Event) string {
	w := jsTrim(e.What)
	if (e.EventType != nil && w == *e.EventType) || w == e.Kind || camelType.MatchString(w) {
		return ""
	}
	return e.What
}

// Direction is the carriageway the publisher states, from and to.
type Direction struct{ From, To string }

func directionOf(subtitle *string) *Direction {
	if subtitle == nil {
		return nil
	}
	m := directionRe.FindStringSubmatch(*subtitle)
	if m == nil {
		return nil
	}
	from, to := jsTrim(m[1]), jsTrim(m[2])
	if from == "" || to == "" {
		return nil
	}
	return &Direction{From: from, To: to}
}

// whereText is where the event is in the publisher's raw words: its extent,
// or its referents, one that is both ends once.
func whereText(e Event) *string {
	if e.Extent != nil && jsTrim(*e.Extent) != "" {
		return e.Extent
	}
	if e.ReferentFrom != nil && e.ReferentTo != nil && jsTrim(*e.ReferentFrom) != jsTrim(*e.ReferentTo) {
		s := *e.ReferentFrom + " → " + *e.ReferentTo
		return &s
	}
	if e.ReferentFrom != nil {
		return e.ReferentFrom
	}
	return e.ReferentTo
}

// --- where ---

// The kinds of a report's place, and why there is none.
const (
	PlaceSection  = "section"
	PlaceNote     = "note"
	PlaceJunction = "junction"
	PlaceNone     = "none"

	WhyNoCoordinates       = "no_coordinates"
	WhyNoPlaceNearby       = "no_place_nearby"
	WhyLookupUnavailable   = "lookup_unavailable"
	WhyGazetteerNotLoaded  = "gazetteer_not_loaded"
	WhyGazetteerNotAllowed = "gazetteer_not_attributable"
)

// Place is where a report is in words: the stretch its title names, the
// publisher's second line, the nearest named junction of its road, or
// none and why; with the exit page segment of each junction it names.
type Place struct {
	Kind string
	Text *string
	// TextTranslation is Text in the message language asked.
	TextTranslation *translation.Result
	Name            *string
	Metres          *int
	Why             *string
	ExitSlugs       []*string
}

// Near is what the junction lookup answered for one report: found (a name
// and how far), or nothing near.
type Near struct {
	Name   string
	Metres int
}

// PlacesNear is the junction lookup's answer: whether it was read, whether
// the gazetteer holds any place, the reports asked about (by key) and the
// junction found for each.
type PlacesNear struct {
	Read, Loaded bool
	Asked        map[string]bool
	Found        map[string]Near
}

func placeOf(e Event, near PlacesNear) Place {
	parts := titlePartsOf(e.Road, eventTitle(e))
	if parts.Section != nil {
		return Place{Kind: PlaceSection, Text: parts.Section}
	}
	if directionOf(e.Subtitle) == nil && e.Subtitle != nil {
		if note := tidyTitle(*e.Subtitle); note != "" {
			return Place{Kind: PlaceNote, Text: &note}
		}
	}
	none := func(why string) Place { return Place{Kind: PlaceNone, Why: &why} }
	switch {
	case !e.Located():
		return none(WhyNoCoordinates)
	case !slices.Contains(JunctionNamers, e.Source):
		return none(WhyGazetteerNotAllowed)
	case !near.Read || !near.Asked[e.Key]:
		return none(WhyLookupUnavailable)
	}
	if f, ok := near.Found[e.Key]; ok {
		return Place{Kind: PlaceJunction, Name: &f.Name, Metres: &f.Metres}
	}
	if near.Loaded {
		return none(WhyNoPlaceNearby)
	}
	return none(WhyGazetteerNotLoaded)
}

// --- exit pages ---

// Junction is one named junction of a motorway as the location-code list
// gives it: its number, name and subtype (1 interchange, 2 triangle, 3
// exit).
type Junction struct {
	Road, No, Name string
	Subtype        int
}

// junctionRef is a junction a place names: its kind (exit, interchange, or
// none stated) and name.
type junctionRef struct{ kind, name string }

var (
	junctionName  = regexp.MustCompile(`^(AS|AK|AD)\s+(.+?)(?:\s+\(A\s?\d+\))?$`)
	junctionTail  = regexp.MustCompile(`\s+\(A\s?\d+\)$`)
	noteRe        = regexp.MustCompile(`^(?:(AS|AK|AD)\s+)?([^()]+?)\s*\((aus|in) Richtung ([^()]+?)\)(?:\s+nach\s+A\s?\d+)?$`)
	sectionSplit  = regexp.MustCompile(`\s+[-–—]\s+`)
	sentenceWords = regexp.MustCompile(`[,;]|\b(?:RF|RiFa|FR|zw|bis|und|nach|von|Richtung|km|beide)\b`)
	roadWords     = regexp.MustCompile(`(?i)(?:^|[^\p{L}\p{N}])(?:gesperrt|Sperrung|Vollsperrung|Teilsperrung|Stau|Baustelle|Ende|Beginn|Parkplatz|Rastplatz|Rastanlage|Raststätte|Raststaette|Rasthof|Ausfahrt|Auffahrt|Abfahrt|Einfahrt|Zufahrt|Fahrstreifen|Fahrbahn|Höhe|Anschlussstelle|Unfall|Arbeiten|Richtung)(?:[^\p{L}\p{N}]|$)`)
)

func kindWord(t string) string {
	if t == "AS" {
		return "exit"
	}
	return "interchange"
}

func junctionOf(name string) junctionRef {
	n := jsTrim(name)
	if m := junctionName.FindStringSubmatch(n); m != nil {
		return junctionRef{kind: kindWord(m[1]), name: jsTrim(m[2])}
	}
	return junctionRef{name: junctionTail.ReplaceAllString(n, "")}
}

func noteJunction(text string) (junctionRef, bool) {
	m := noteRe.FindStringSubmatch(jsTrim(text))
	if m == nil || jsTrim(m[2]) == "" || jsTrim(m[4]) == "" {
		return junctionRef{}, false
	}
	j := junctionRef{name: jsTrim(m[2])}
	if m[1] != "" {
		j.kind = kindWord(m[1])
	}
	return j, true
}

func isName(text string) bool {
	return jsTrim(text) != "" && !roadWords.MatchString(text) && !sentenceWords.MatchString(text)
}

func sectionJunctions(section string) []junctionRef {
	if sentenceWords.MatchString(section) {
		return nil
	}
	var out []junctionRef
	for _, end := range sectionSplit.Split(section, -1) {
		j := junctionOf(end)
		if !isName(j.name) {
			return nil
		}
		out = append(out, j)
	}
	return out
}

func foldName(s string) string {
	return strings.Join(strings.FieldsFunc(strings.ToLower(s), isJSSpace), " ")
}

// ExitIndex finds a motorway junction's exit page segment by the name a
// report gives it.
type ExitIndex struct {
	byName map[string]map[string]*string
	byKind map[string]map[string]string
}

// ExitIndexOf indexes the junctions, each road's in the order given: a
// name two junctions of one road share with different segments has none,
// unless the kind it is given tells them apart.
func ExitIndexOf(junctions []Junction, segment func(no, name string) string) ExitIndex {
	x := ExitIndex{byName: map[string]map[string]*string{}, byKind: map[string]map[string]string{}}
	for _, j := range junctions {
		if jsTrim(j.Name) == "" {
			continue
		}
		seg := segment(j.No, j.Name)
		if x.byName[j.Road] == nil {
			x.byName[j.Road], x.byKind[j.Road] = map[string]*string{}, map[string]string{}
		}
		n := foldName(j.Name)
		if had, ok := x.byName[j.Road][n]; ok && (had == nil || *had != seg) {
			x.byName[j.Road][n] = nil
		} else {
			x.byName[j.Road][n] = &seg
		}
		kind := map[int]string{1: "interchange", 2: "interchange", 3: "exit"}[j.Subtype]
		if _, ok := x.byKind[j.Road][kind+"|"+n]; kind != "" && !ok {
			x.byKind[j.Road][kind+"|"+n] = seg
		}
	}
	return x
}

func (x ExitIndex) segmentOf(road *string, j junctionRef) *string {
	if road == nil {
		return nil
	}
	n := foldName(j.name)
	if j.kind != "" {
		if s, ok := x.byKind[*road][j.kind+"|"+n]; ok {
			return &s
		}
	}
	return x.byName[*road][n]
}

func (x ExitIndex) slugsOf(road *string, p Place) []*string {
	var ends []junctionRef
	switch p.Kind {
	case PlaceSection:
		ends = sectionJunctions(*p.Text)
	case PlaceNote:
		if j, ok := noteJunction(*p.Text); ok {
			ends = []junctionRef{j}
		}
	case PlaceJunction:
		ends = []junctionRef{junctionOf(*p.Name)}
	}
	out := []*string{}
	for _, j := range ends {
		out = append(out, x.segmentOf(road, j))
	}
	return out
}

// --- the tile ---

// Report is one ranked report of the tile.
type Report struct {
	Rank         int
	Kind         string
	What         *string
	WhatVerbatim string
	// WhatTranslation and WhereTranslation are What and WhereRaw in the
	// message language asked; SourceKey as Event's.
	WhatTranslation, WhereTranslation *translation.Result
	SourceKey                         string
	Road                              *string
	Place                             Place
	Direction                         *Direction
	WhereRaw                          *string
	Since, Until                      *time.Time
	DelayS                            *int
	Seen                              Seen
	Family                            string
	Also                              []string
	Lat, Lon                          *float64
	// ByCode is ReportRow's.
	ByCode bool
}

// ReportsFigures are the reports tile's figures.
type ReportsFigures struct {
	Items []Report
}

// BuildReports is the tile of the ranked events: each with its words, its
// place and its exit pages (none without exits), the tile seen at its
// newest report.
func BuildReports(top []Event, near PlacesNear, exits *ExitIndex, staleAfter time.Duration) (ReportsFigures, Seen) {
	f := ReportsFigures{Items: []Report{}}
	var newestAt *time.Time
	for i, e := range top {
		parts := titlePartsOf(e.Road, eventTitle(e))
		p := placeOf(e, near)
		p.ExitSlugs = []*string{}
		if exits != nil {
			p.ExitSlugs = exits.slugsOf(e.Road, p)
		}
		also := e.Also
		if also == nil {
			also = []string{}
		}
		verbatim := e.What
		if e.Untitled {
			verbatim = ""
		}
		r := Report{
			Rank: i + 1, Kind: e.Kind, What: parts.What, WhatVerbatim: verbatim, Road: e.Road, Place: p,
			Direction: directionOf(e.Subtitle), WhereRaw: whereText(e), Since: e.Since, Until: e.Until, DelayS: e.DelayS,
			Seen: Seen{At: e.LastSeen, StaleAfter: staleAfter}, Family: e.Source, SourceKey: e.SourceKey, Also: also,
		}
		if e.Lat != nil && e.Lon != nil {
			r.Lat, r.Lon, r.ByCode = e.Lat, e.Lon, e.ByCode
		}
		f.Items = append(f.Items, r)
		at := e.LastSeen
		newestAt = newest(newestAt, &at)
	}
	return f, seenAt(newestAt, staleAfter)
}

// ExitSlugsShown says whether any report names a junction with an exit page.
func (f ReportsFigures) ExitSlugsShown() bool {
	for _, r := range f.Items {
		if slices.ContainsFunc(r.Place.ExitSlugs, func(s *string) bool { return s != nil }) {
			return true
		}
	}
	return false
}

// ReportFamiliesShown are the families the reports credit, each once, in
// the order their reports rank.
func (f ReportsFigures) ReportFamiliesShown() []string {
	out := []string{}
	for _, r := range f.Items {
		for _, fam := range append([]string{r.Family}, r.Also...) {
			if !slices.Contains(out, fam) {
				out = append(out, fam)
			}
		}
	}
	return out
}

// NearRow is one row of the junction lookup: the asked report's place in
// the asked list (1 first), the junction found, its name's source and how
// far, and whether the gazetteer holds any place.
type NearRow struct {
	Ord    int
	Name   *string
	Source *string
	Metres *int
	Loaded bool
}

// NearOf is the lookup's answer for the asked events from its rows: a
// junction only of a source that may name it.
func NearOf(asked []Event, rows []NearRow) PlacesNear {
	p := PlacesNear{Read: true, Asked: map[string]bool{}, Found: map[string]Near{}}
	for _, e := range asked {
		p.Asked[e.Key] = true
	}
	for _, r := range rows {
		p.Loaded = p.Loaded || r.Loaded
		if r.Ord < 1 || r.Ord > len(asked) || r.Name == nil || r.Metres == nil || r.Source == nil || !slices.Contains(JunctionNamers, *r.Source) {
			continue
		}
		p.Found[asked[r.Ord-1].Key] = Near{Name: *r.Name, Metres: *r.Metres}
	}
	return p
}

// TitlePartsOf is a road operator's title split as the platform's
// titleParts splits it: its stretch after a pipe and its words without the
// road number and the publisher's references.
func TitlePartsOf(road *string, title string) TitleParts { return titlePartsOf(road, title) }

// TitleSection is the stretch a road operator's title names after its pipe
// ("A97 | Musterau-Nord - Musterau-Süd"), as titlePartsOf reads it;
// nil when it names none.
func TitleSection(road *string, title string) *string {
	return titlePartsOf(road, title).Section
}
