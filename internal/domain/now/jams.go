package now

import (
	"math"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"golang.org/x/text/collate"
	"golang.org/x/text/language"

	"github.com/mavrovde/viafrei-api/internal/domain/answers"

	"github.com/mavrovde/viafrei-api/internal/domain/translation"
)

// Jams is the topic of the jams reported now in the ten largest cities.
const Jams Topic = "jams"

const (
	// JamRadiusM is the circle around a city's point its jams are read in.
	JamRadiusM = 25000
	// JamRows are the rows read per city: enough to fold its whole set.
	JamRows = 50
	// JamCheckedIntervals are how many of its cadences a jam source may go
	// unchecked and still answer.
	JamCheckedIntervals = 3
	// JamSilenceS is how long, in seconds, a police jam message may go
	// without a new version and still be a jam of now.
	JamSilenceS = 21600
	// JamSweepS is how old, in seconds, the road operator's newest sweep
	// of a road may be for its jam warnings to count.
	JamSweepS = 1800
	// JamsStaleS is the age, in seconds, past which the newest check of a
	// jam source is stale.
	JamsStaleS = 1800
	// JamCandidates are the longest jams the tile carries.
	JamCandidates = 12
	// jamTwinM is how near an Autobahn jam warning and a police jam message
	// of the same road are one jam told twice.
	jamTwinM = 3000
)

// NationwideJamFamily is the nationwide police relay, empty when no source is
// one: the tile states a count only while it is current.
func NationwideJamFamily() string {
	for _, f := range JamPoliceFamilies() {
		if answers.Of(f).Police == answers.PoliceRelay {
			return f
		}
	}
	return ""
}

// JamPoliceFamilies are the police sources that report jams by point; the
// relay among them carries the others' messages under their own ids.
func JamPoliceFamilies() []string { return answers.Current().Reading(answers.ReadJams) }

// JamMotorwayFamily is the road operator, whose jam warnings count beside
// the police's.
const JamMotorwayFamily = "autobahn"

// JamPlacesFamily is the gazetteer whose municipality points the circles
// are drawn around.
const JamPlacesFamily = "bkg_gvisys"

// jamNoteLand is the Land whose police source's note rides with its line
// (JamsFigures.RVWD).
const jamNoteLand = "08"

// JamCity is one of the ten largest cities: its key, its municipality key
// and its point.
type JamCity struct {
	Key, AGS string
	Lat, Lon float64
}

// JamCities are Germany's ten largest cities by population, in that order,
// each at its gazetteer municipality point.
var JamCities = []JamCity{
	{"berlin", "11000000", 52.51767, 13.40554},
	{"hamburg", "02000000", 53.55068, 9.99697},
	{"muenchen", "09162000", 48.14344, 11.5736},
	{"koeln", "05315000", 50.93811, 6.95707},
	{"frankfurt", "06412000", 50.11088, 8.68243},
	{"duesseldorf", "05111000", 51.22422, 6.78007},
	{"stuttgart", "08111000", 48.77582, 9.17773},
	{"leipzig", "14713000", 51.33829, 12.37793},
	{"dortmund", "05913000", 51.51417, 7.46416},
	{"essen", "05113000", 51.45584, 7.01258},
}

// PoliceJamRow is one police row of the jam read: the city it was read for
// (1 first), the sources current, the city's place, and the jam message
// (none for a city without one).
type PoliceJamRow struct {
	City         int
	CurrentFeeds []string
	CheckedAt    *time.Time
	PlaceID      *string
	Family       *string
	ID           string
	Start        *time.Time
	VersionAt    time.Time
	Lat, Lon     float64
	DistanceM    int
	Total        int
	JamType      *string
	Length       *string
	Text         *string
}

// MotorwayJamRow is one road operator row of the jam read: the city it was
// read for and the jam warning (none for a city without one).
type MotorwayJamRow struct {
	City            int
	Family          *string
	Road            string
	ID              string
	Title, Subtitle *string
	JamType         *string
	DelayS          *int
	Lat, Lon        float64
	DistanceM       int
	Start           *string
	Total           int
}

// JamLine is one jam: a police message, or a road operator warning no
// police message tells.
type JamLine struct {
	Police bool
	Family string
	ID     string
	Roads  []string
	Where  string
	Text   *string
	// TextTranslation is Text in the message language asked.
	TextTranslation *translation.Result
	Since           *time.Time
	Lat, Lon        float64
	DistanceM       int
	Direction       *string
	QueueKm         *float64
	DelayS          *int
	JamType         *string
	Also            []string
}

var (
	jamRoadsRe = regexp.MustCompile(`^[` + jsSpaceClass + `]*((?:[AB]\d{1,3}[A-Za-z]?)(?:[` + jsSpaceClass + `]*,[` + jsSpaceClass + `]*[AB]\d{1,3}[A-Za-z]?)*)(?:[` + jsSpaceClass + `,]|$)`)
	jamRoadSep = regexp.MustCompile(`[` + jsSpaceClass + `]*,[` + jsSpaceClass + `]*`)
	jamToward  = regexp.MustCompile(`\bRichtung[` + jsSpaceClass + `]+([^\n\r\x{2028}\x{2029}]+?)[` + jsSpaceClass + `]*$`)
	jamQueue   = regexp.MustCompile(`(?i)(\d+(?:,\d+)?)[` + jsSpaceClass + `]*km[` + jsSpaceClass + `]+(?:Stau|stockender|zähfließender|dichter)`)
	jamDigits  = regexp.MustCompile(`^\d+$`)
	jamLineBrk = regexp.MustCompile(`[` + jsSpaceClass + `]*\n[` + jsSpaceClass + `]*`)
)

// jamRoads are the motorway or federal road numbers a police message opens
// with.
func jamRoads(text string) []string {
	m := jamRoadsRe.FindStringSubmatch(text)
	if m == nil {
		return []string{}
	}
	return jamRoadSep.Split(m[1], -1)
}

// jamDirection is the direction the message's first line states.
func jamDirection(text string) *string {
	first, _, _ := strings.Cut(text, "\n")
	m := jamToward.FindStringSubmatch(first)
	if m == nil {
		return nil
	}
	return &m[1]
}

// jamQueueKm is the queue the message states, else the record's length in
// metres; none when neither is given.
func jamQueueKm(text string, length *string) *float64 {
	if m := jamQueue.FindStringSubmatch(text); m != nil {
		v, _ := strconv.ParseFloat(strings.Replace(m[1], ",", ".", 1), 64)
		return &v
	}
	if length == nil || !jamDigits.MatchString(*length) {
		return nil
	}
	metres, _ := strconv.ParseFloat(*length, 64)
	if metres <= 0 {
		return nil
	}
	v := math.Floor(metres/100+0.5) / 10
	return &v
}

// foldJams are one city's jam lines, nearest first: every police message
// once (the relay's copy of an originating source's message credited on
// its line), and every road operator warning no police message of the
// same road within 3 km tells (a twin's delay goes onto the police line);
// with how many twins and relayed copies were folded.
func foldJams(police []PoliceJamRow, motorway []MotorwayJamRow) (lines []JamLine, twins, relayed int) {
	// a collator of its own: one is not safe for concurrent use
	jamCollator := collate.New(language.English)
	originator, nationwide := map[string]int{}, NationwideJamFamily()
	for i, r := range police {
		if _, ok := originator[r.ID]; !ok && *r.Family != nationwide {
			originator[r.ID] = i
		}
	}
	carriers := map[int][]string{}
	var speaking []int
	for i, r := range police {
		into, ok := originator[r.ID]
		if *r.Family != nationwide || !ok {
			speaking = append(speaking, i)
			continue
		}
		if !slices.Contains(carriers[into], *r.Family) {
			carriers[into] = append(carriers[into], *r.Family)
		}
	}
	relayed = len(police) - len(speaking)
	items := make([]JamLine, 0, len(speaking))
	for _, i := range speaking {
		r := police[i]
		text := ""
		if r.Text != nil {
			text = *r.Text
		}
		var parts []string
		for _, s := range jamLineBrk.Split(text, -1) {
			if s != "" {
				parts = append(parts, s)
			}
		}
		where := strings.Join(parts, ", ")
		if where == "" {
			where = "—"
		}
		since := r.Start
		if since == nil {
			v := r.VersionAt
			since = &v
		}
		also := slices.Clone(carriers[i])
		slices.Sort(also)
		items = append(items, JamLine{Police: true, Family: *r.Family, ID: *r.Family + ":" + r.ID, Roads: jamRoads(text), Where: where, Text: r.Text,
			Since: since, Lat: r.Lat, Lon: r.Lon, DistanceM: r.DistanceM, Direction: jamDirection(text), QueueKm: jamQueueKm(text, r.Length),
			JamType: r.JamType, Also: also})
	}
	var own []JamLine
	for _, a := range motorway {
		twin, best := -1, math.Inf(1)
		for i, p := range items {
			if d := metresBetween(p.Lat, p.Lon, a.Lat, a.Lon); slices.Contains(p.Roads, a.Road) && d <= jamTwinM && d < best {
				twin, best = i, d
			}
		}
		if twin >= 0 {
			twins++
			if a.DelayS != nil && (items[twin].DelayS == nil || *a.DelayS > *items[twin].DelayS) {
				items[twin].DelayS = a.DelayS
			}
			continue
		}
		var words []string
		for _, s := range []*string{a.Title, a.Subtitle} {
			if s != nil && jsTrim(*s) != "" {
				words = append(words, *s)
			}
		}
		where := strings.Join(words, " · ")
		if where == "" {
			where = a.Road
		}
		var since *time.Time
		if a.Start != nil {
			if t, err := time.Parse(time.RFC3339Nano, *a.Start); err == nil {
				since = &t
			}
		}
		own = append(own, JamLine{Family: *a.Family, ID: *a.Family + ":" + a.ID, Roads: []string{a.Road}, Where: where, Since: since,
			Lat: a.Lat, Lon: a.Lon, DistanceM: a.DistanceM, DelayS: a.DelayS, JamType: a.JamType, Also: []string{}})
	}
	lines = append(items, own...)
	slices.SortStableFunc(lines, func(x, y JamLine) int {
		if x.DistanceM != y.DistanceM {
			return x.DistanceM - y.DistanceM
		}
		return jamCollator.CompareString(x.ID, y.ID)
	})
	return lines, twins, relayed
}

// JamCityCount is one city's jam count and its place.
type JamCityCount struct {
	Key     string
	PlaceID *string
	Count   int
}

// JamShown is one of the longest jams and the city it is nearest to.
type JamShown struct {
	City string
	Line JamLine
}

// JamsFigures are the jams tile's figures: whether the nationwide police
// relay is current (never an all-clear when not, and then nothing is
// counted), each city's count, the longest jams each once, and whether
// the source with a note was asked.
type JamsFigures struct {
	Current  bool
	Cities   []JamCityCount
	Longest  []JamShown
	RVWD     bool
	Families []string
}

func orMinus(v *float64) float64 {
	if v == nil {
		return -1
	}
	return *v
}

// BuildJams is the tile of the two reads: each city's count over its
// folded lines (one jam can count in two cities), the longest jams each
// listed once under its nearest city (longest queue, then the road
// operator's delay, then nearness), the sources credited (the current
// police sources, the road operator when asked, the gazetteer of the
// points when it names any), seen at the newest check of a current
// source. A current source counts only when asked is among the police
// sources the key asked for.
func BuildJams(police []PoliceJamRow, asked []string, motorway []MotorwayJamRow, motorwayAsked bool, staleAfter time.Duration) (JamsFigures, Seen) {
	// a collator of its own: one is not safe for concurrent use
	jamCollator := collate.New(language.English)
	f := JamsFigures{Cities: []JamCityCount{}, Longest: []JamShown{}, Families: []string{}}
	var current []string
	if len(police) > 0 {
		current = slices.DeleteFunc(slices.Clone(police[0].CurrentFeeds), func(s string) bool { return !slices.Contains(asked, s) })
	}
	if !slices.Contains(current, NationwideJamFamily()) {
		return f, Seen{StaleAfter: staleAfter}
	}
	head := police[0]
	f.Current = true
	type nearest struct {
		city string
		line JamLine
	}
	var order []string
	near := map[string]nearest{}
	for i, c := range JamCities {
		var p []PoliceJamRow
		var placeID *string
		for _, r := range police {
			if r.City == i+1 {
				placeID = r.PlaceID
				if r.Family != nil {
					p = append(p, r)
				}
			}
		}
		var m []MotorwayJamRow
		for _, r := range motorway {
			if r.City == i+1 && r.Family != nil {
				m = append(m, r)
			}
		}
		lines, twins, relayed := foldJams(p, m)
		count := -twins - relayed
		if len(p) > 0 {
			count += p[0].Total
		}
		if len(m) > 0 {
			count += m[0].Total
		}
		f.Cities = append(f.Cities, JamCityCount{Key: c.Key, PlaceID: placeID, Count: count})
		for _, l := range lines {
			known, ok := near[l.ID]
			if !ok {
				order = append(order, l.ID)
			}
			if !ok || l.DistanceM < known.line.DistanceM {
				near[l.ID] = nearest{city: c.Key, line: l}
			}
		}
	}
	ranked := make([]nearest, 0, len(order))
	for _, id := range order {
		ranked = append(ranked, near[id])
	}
	delay := func(v *int) float64 {
		if v == nil {
			return -1
		}
		return float64(*v)
	}
	slices.SortStableFunc(ranked, func(a, b nearest) int {
		if d := orMinus(b.line.QueueKm) - orMinus(a.line.QueueKm); d != 0 {
			return int(math.Copysign(1, d))
		}
		if d := delay(b.line.DelayS) - delay(a.line.DelayS); d != 0 {
			return int(math.Copysign(1, d))
		}
		if a.line.DistanceM != b.line.DistanceM {
			return a.line.DistanceM - b.line.DistanceM
		}
		return jamCollator.CompareString(a.line.ID, b.line.ID)
	})
	for _, n := range ranked[:min(len(ranked), JamCandidates)] {
		f.Longest = append(f.Longest, JamShown{City: n.city, Line: n.line})
	}
	f.Families = current
	slices.Sort(f.Families)
	if motorwayAsked {
		f.Families = append(f.Families, JamMotorwayFamily)
	}
	if slices.ContainsFunc(f.Cities, func(c JamCityCount) bool { return c.PlaceID != nil }) {
		f.Families = append(f.Families, JamPlacesFamily)
	}
	f.RVWD = slices.ContainsFunc(current, func(s string) bool { return answers.Of(s).Land == jamNoteLand })
	return f, seenAt(head.CheckedAt, staleAfter)
}
