package roads

import (
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/mavrovde/viafrei-api/internal/domain/translation"
)

// WorkFact is what a publisher states of a city roadwork, named the same for
// every source; a source's answers say in which of its own properties each
// stands (answers.Facts.Works).
type WorkFact string

// The facts.
const (
	WorkWidth       WorkFact = "remaining_width_m"
	WorkWeight      WorkFact = "max_weight_t"
	WorkSpeed       WorkFact = "speed_limit_kmh"
	WorkLength      WorkFact = "length_m"
	WorkLanes       WorkFact = "lanes_total"
	WorkLanesClosed WorkFact = "lanes_closed"
	WorkFrom        WorkFact = "from"
	WorkTo          WorkFact = "to"
	WorkClosed      WorkFact = "closed_paths"
	WorkExplanation WorkFact = "explanation"
)

// ClosedPath is a part of the road a work closes.
type ClosedPath string

// The parts.
const (
	PathCarriageway ClosedPath = "carriageway"
	PathFootway     ClosedPath = "footway"
	PathCycleway    ClosedPath = "cycleway"
)

// PublishedWork is what a source holds of a city roadwork: its facts under
// their common names, its text of the period and its page.
type PublishedWork struct {
	Facts map[WorkFact]any `json:"facts"`
	Hours *string          `json:"hours"`
	Page  *string          `json:"page"`
}

// WorkFacts are the facts of a city roadwork as answered; nil or empty is not
// published.
type WorkFacts struct {
	RemainingWidthM, MaxWeightT *float64
	SpeedLimitKmh               *int
	// Hours are the days and hours of the work in the publisher's words.
	Hours            *string
	HoursTranslation *translation.Result
	// From and To are the ends of the stretch.
	From, To               *string
	Closed                 []ClosedPath
	Explanation            *string
	ExplanationTranslation *translation.Result
	// Page is the publisher's page of this very work.
	Page *string
}

// The bounds a measure is one within; a value outside is none: a 0 stands for
// "not stated", and tonnes in the metres' place are seen by them.
const (
	workWidthMinM, workWidthMaxM     = 0.5, 30
	workWeightMinT, workWeightMaxT   = 0.5, 100
	workSpeedMinKmh, workSpeedMaxKmh = 5, 130
	workLengthMaxM                   = 200000
	workLanesMax                     = 12
)

var (
	// registerNumber is a street register's number behind a name.
	registerNumber = regexp.MustCompile(`\s*\([0-9]{4,}\)\s*$`)
	// clockRange is a time of day to another; wholeDay is one that says nothing.
	clockRange  = regexp.MustCompile(`\b[0-2]?[0-9][:.][0-5][0-9]\s*(Uhr\s*)?(-|–|bis)\s*[0-2]?[0-9][:.][0-5][0-9]\b`)
	wholeDay    = regexp.MustCompile(`^\s*täglich\s+0?0:00\s*(-|–|bis)\s*(0?0:00|23:59|24:00)(\s*Uhr)?\s*$`)
	weekdayList = regexp.MustCompile(`(^|[^\pL])(Mo|Di|Mi|Do|Fr|Sa|So)\s*[,–-]\s*(Mo|Di|Mi|Do|Fr|Sa|So)([^\pL]|$)`)
	timestamp   = regexp.MustCompile(`\b[0-9]{4}-[0-9]{2}-[0-9]{2}\b`)

	partClosure = regexp.MustCompile(`(?i)halbseitig|teilsperr|teilweise|zeitweise|einseitig`)
	anyClosure  = regexp.MustCompile(`(?i)sperrung|gesperrt`)
	onFoot      = regexp.MustCompile(`(?i)fußgänger|fussgänger|gehweg|fußweg`)
	onCycle     = regexp.MustCompile(`(?i)fahrrad|radverkehr|radweg|radfahrer`)
	wholeRoad   = regexp.MustCompile(`(?i)gesamtsperrung|vollsperrung|fahrbahn`)
)

// StateWork sets on a city roadwork what its source holds of it: its length and
// its lanes where they are not stated yet, and its facts, nil when it
// publishes none.
func (s *Situation) StateWork(w PublishedWork) {
	if s.LengthM == nil {
		s.LengthM = wholeOf(w.Facts[WorkLength], 1, workLengthMaxM)
	}
	if s.LanesTotal == nil && s.LanesClosed == nil {
		s.LanesTotal, s.LanesClosed = wholeOf(w.Facts[WorkLanes], 1, workLanesMax), wholeOf(w.Facts[WorkLanesClosed], 0, workLanesMax)
		if s.LanesTotal != nil && s.LanesClosed != nil && *s.LanesClosed > *s.LanesTotal {
			s.LanesTotal, s.LanesClosed = nil, nil
		}
	}
	f := WorkFacts{RemainingWidthM: measureOf(w.Facts[WorkWidth], workWidthMinM, workWidthMaxM), MaxWeightT: measureOf(w.Facts[WorkWeight], workWeightMinT, workWeightMaxT),
		SpeedLimitKmh: wholeOf(w.Facts[WorkSpeed], workSpeedMinKmh, workSpeedMaxKmh), Hours: workHours(w.Hours),
		From: stretchEnd(w.Facts[WorkFrom]), To: stretchEnd(w.Facts[WorkTo]), Closed: closedOf(w.Facts[WorkClosed]),
		Explanation: explanationOf(w.Facts[WorkExplanation]), Page: pageOf(w.Page)}
	if f.Explanation != nil && s.Description != nil && strings.Contains(*s.Description, *f.Explanation) {
		f.Explanation = nil
	}
	if f.RemainingWidthM == nil && f.MaxWeightT == nil && f.SpeedLimitKmh == nil && f.Hours == nil && f.From == nil && f.To == nil &&
		f.Closed == nil && f.Explanation == nil && f.Page == nil {
		return
	}
	s.WorkFacts = &f
}

// AddSection adds v, a section of the city roadwork s (s's own row or
// another), and the parties its row names: s names every one of them once,
// and is as new as the newest of its sections.
func (s *Situation) AddSection(v Situation, names map[string]*string) {
	s.Sections = append(s.Sections, v)
	if v.UpdatedAt.After(s.UpdatedAt) {
		s.UpdatedAt = v.UpdatedAt
	}
	if v.ID == s.ID {
		return
	}
	parties, unlisted := WorksParties(names)
	s.WorksUnlisted += unlisted
	for _, p := range parties {
		if !slices.Contains(s.Works, p) {
			s.Works = append(s.Works, p)
		}
	}
}

// measureOf is a published number between low and high, one written as text
// included ("3,5"); nil for any other value.
func measureOf(v any, low, high float64) *float64 {
	n, ok := v.(float64)
	if text, is := v.(string); is {
		var err error
		n, err = strconv.ParseFloat(strings.Replace(strings.TrimSpace(text), ",", ".", 1), 64)
		ok = err == nil
	}
	if !ok || !(n >= low && n <= high) {
		return nil
	}
	return &n
}

// wholeOf is measureOf for a whole number.
func wholeOf(v any, low, high float64) *int {
	n := measureOf(v, low, high)
	if n == nil || *n != float64(int(*n)) {
		return nil
	}
	i := int(*n)
	return &i
}

// wordsOf is a published text; empty for none and for the word "null", which
// one city writes where it has no text.
func wordsOf(v any) string {
	if text, _ := v.(string); text != "null" {
		return text
	}
	return ""
}

// stretchEnd is one end of a stretch: a street, without its register's number,
// or a house number.
func stretchEnd(v any) *string {
	text := registerNumber.ReplaceAllString(wordsOf(v), "")
	return WorksPlace(&text)
}

// workHours is a text of the period that says days of the week or times of the
// day; nil for one that only repeats the start and the end.
func workHours(text *string) *string {
	if text == nil || timestamp.MatchString(*text) || wholeDay.MatchString(*text) || !clockRange.MatchString(*text) && !weekdayList.MatchString(*text) {
		return nil
	}
	t := oneSpaced(*text)
	return &t
}

// closedOf are the parts of the road a publisher's words close for all, clause
// by clause; a half-side or a passing closure is none.
func closedOf(v any) []ClosedPath {
	text, _ := v.(string)
	seen := map[ClosedPath]bool{}
	for _, c := range strings.FieldsFunc(text, func(r rune) bool { return r == ';' || r == ',' }) {
		if !anyClosure.MatchString(c) || partClosure.MatchString(c) {
			continue
		}
		foot, cycle := onFoot.MatchString(c), onCycle.MatchString(c)
		seen[PathFootway] = seen[PathFootway] || foot
		seen[PathCycleway] = seen[PathCycleway] || cycle
		seen[PathCarriageway] = seen[PathCarriageway] || !foot && !cycle && wholeRoad.MatchString(c)
	}
	var out []ClosedPath
	for _, p := range []ClosedPath{PathCarriageway, PathFootway, PathCycleway} {
		if seen[p] {
			out = append(out, p)
		}
	}
	return slices.Clip(out)
}

// explanationOf is what is built and why, cleaned as a description is
// (unnamed).
func explanationOf(v any) *string {
	text := strings.TrimSpace(unnamed(strings.ReplaceAll(wordsOf(v), "\r\n", "\n")))
	if text == "" {
		return nil
	}
	return &text
}

// pageOf is the address of a page of its own; nil for a start page, which is no
// page of the work.
func pageOf(link *string) *string {
	if link == nil {
		return nil
	}
	u, err := url.Parse(strings.TrimSpace(*link))
	if err != nil || u.Scheme != "https" && u.Scheme != "http" || u.Host == "" || strings.Trim(u.Path, "/") == "" && u.RawQuery == "" {
		return nil
	}
	s := u.String()
	return &s
}
