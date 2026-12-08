package transit

import (
	"cmp"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"unicode"

	"golang.org/x/text/collate"
	"golang.org/x/text/language"
	"golang.org/x/text/unicode/norm"
)

// The station board's filters and their choices, as today's station board
// filters its rows (filterBoard, boardChoicesOf, placeRow): a travel mode, a
// place of the station (a track, a Steig, a Bussteig), a destination name, a
// line, the disrupted rows and the rows of a track reachable step-free now.

// TravelModes are the travel modes in the board's order.
var TravelModes = []string{TravelLong, TravelRegional, TravelSBahn, TravelSubway, TravelTram, TravelBus, TravelSEV}

// The kinds of place a row leaves from (platformPlaceOf): a station track,
// a tram or U-Bahn platform (Steig), a bus stand (Bussteig), or a value said
// as the timetable writes it.
const (
	PlaceTrack = "track"
	PlaceStop  = "stop"
	PlaceStand = "stand"
	PlacePlain = "plain"
)

// IssueDelayMin is the delay from which a row is disrupted.
const IssueDelayMin = 5

// The board's choices: at most namesMax names, and destinations only when
// at least destMin are distinct, at most destMax of them.
const (
	destMin  = 3
	destMax  = 5
	namesMax = 40
)

var (
	trackModes = []string{TravelLong, TravelRegional, TravelSBahn}
	stopModes  = []string{TravelSubway, TravelTram}
	standModes = []string{TravelBus, TravelSEV}
	// sectionRange is what follows a section's letter: "7A-D" is track 7;
	// a space is any JavaScript reads as one (\s there is Unicode's spaces,
	// the line and paragraph separators and the byte order mark).
	sectionRange = regexp.MustCompile(`^[\s\p{Zs}\x{2028}\x{2029}\x{feff}]*[-–—][\s\p{Zs}\x{2028}\x{2029}\x{feff}]*[a-zA-Z]`)
	bareTrack    = regexp.MustCompile(`^(\d{1,3})[a-z]$`)
)

// PlatformKey is a platform's key, as today's platformNumberKey: its number
// and an optional letter, sections dropped ("9 D-G" 9, "10a" 10a, "7A-D" 7);
// "" when it names no number.
func PlatformKey(p string) string {
	digit := func(i int) bool { return i < len(p) && p[i] >= '0' && p[i] <= '9' }
	letter := func(i int) bool { return i < len(p) && unicode.IsLetter(rune(p[i])) && p[i] < 0x80 }
	// a letter at i opens a section range: blanks, a dash, blanks, a letter
	opensRange := func(i int) bool { return sectionRange.MatchString(p[i:]) }
	// the regular expression's search, step by step: the first start, the
	// longest number, the letter before none, the first that holds
	for start := 0; start < len(p); start++ {
		for n := 3; n >= 1; n-- {
			end := start + n
			if end > len(p) || !allDigits(p[start:end]) {
				continue
			}
			if letter(end) && !opensRange(end+1) && !digit(end+1) {
				return p[start:end] + strings.ToLower(p[end:end+1])
			}
			if !digit(end) {
				return p[start:end]
			}
		}
	}
	return ""
}

func allDigits(s string) bool {
	for i := 0; i < len(s); i++ {
		if s[i] < '0' || s[i] > '9' {
			return false
		}
	}
	return true
}

// registeredKey is the register's key for key: itself when held, else for
// a lettered key its bare number when held; "" when neither.
func registeredKey(key string, tracks map[string]bool) string {
	if tracks[key] {
		return key
	}
	if m := bareTrack.FindStringSubmatch(key); m != nil && tracks[m[1]] {
		return m[1]
	}
	return ""
}

func highestTrack(tracks map[string]bool) int {
	top := 0
	for t := range tracks {
		top = max(top, leadingInt(t))
	}
	return top
}

// leadingInt is parseInt's reading: the leading digits, 0 without any.
func leadingInt(s string) int {
	i := 0
	for i < len(s) && s[i] >= '0' && s[i] <= '9' {
		i++
	}
	n, _ := strconv.Atoi(s[:i])
	return n
}

// Place is where a row leaves from: its kind and key ("" when none).
type Place struct{ Kind, Key string }

// PlaceOf is the place of a platform for a travel mode, as today's
// platformPlaceOf; tracks is the station's track register (nil: none).
func PlaceOf(platform *string, mode string, tracks map[string]bool) Place {
	if platform == nil || strings.TrimSpace(*platform) == "" {
		return Place{Kind: PlacePlain}
	}
	key := PlatformKey(*platform)
	if slices.Contains(stopModes, mode) {
		if key == "" {
			return Place{Kind: PlacePlain}
		}
		return Place{Kind: PlaceStop, Key: key}
	}
	if key == "" {
		return Place{Kind: PlacePlain}
	}
	track := ""
	if tracks != nil {
		track = registeredKey(key, tracks)
	}
	if slices.Contains(standModes, mode) {
		if track != "" {
			return Place{Kind: PlacePlain, Key: track}
		}
		return Place{Kind: PlaceStand, Key: key}
	}
	switch {
	case tracks == nil:
		return Place{Kind: PlacePlain, Key: key}
	case track != "":
		return Place{Kind: PlaceTrack, Key: track}
	case leadingInt(key) > highestTrack(tracks):
		return Place{Kind: PlaceStand, Key: key}
	}
	return Place{Kind: PlacePlain, Key: key}
}

// Value is a place's value in the platform filter: a track or a plain
// number as itself, a Steig s12, a Bussteig b85; "" without a key.
func (p Place) Value() string {
	switch {
	case p.Key == "":
		return ""
	case p.Kind == PlaceStop:
		return "s" + p.Key
	case p.Kind == PlaceStand:
		return "b" + p.Key
	}
	return p.Key
}

// TrackRegister is the station's track register: the keys of its
// platforms' tracks; nil when it holds none.
func TrackRegister(stops []StationPlatforms) map[string]bool {
	out := map[string]bool{}
	for _, s := range stops {
		for _, p := range s.Platforms {
			for _, t := range p.Tracks {
				if k := PlatformKey(t); k != "" {
					out[k] = true
				}
			}
		}
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

// StepFreeTracks are the tracks reachable step-free now (today's
// stepFreeTracksOf): of the platforms the inventory calls step-free, those
// whose lift works or that need none; an unknown lift does not count. Nil
// when the station's platforms or lifts are not known.
func StepFreeTracks(stops []StationPlatforms, units []Facility) map[string]bool {
	if stops == nil {
		return nil
	}
	out := map[string]bool{}
	for _, s := range stops {
		for _, p := range s.Platforms {
			if p.Facts == nil || p.Facts.StepFree != "yes" {
				continue
			}
			if l := PlatformLift(units, p.Tracks); l != "ok" && l != "none" {
				continue
			}
			for _, t := range p.Tracks {
				if k := PlatformKey(t); k != "" {
					out[k] = true
				}
			}
		}
	}
	return out
}

// BoardFilter is the board's filters; a zero field filters nothing.
type BoardFilter struct {
	Travel, Platform, To, Line string
	Issues, StepFree           bool
}

// Placed is a row as the board shows it at the station: its travel mode
// there, its place and the platform it moved away from ("" when none).
type Placed struct {
	Row       Departure
	Travel    string
	Place     Place
	MovedFrom string
	// End is the name the destination filter reads: the destination, on
	// an arrivals row its origin; "" when none.
	End string
}

// PlaceRow places a row, as today's placeRow: a row at a stand is the
// replacement bus (a tram or U-Bahn keeps its mode), and a live track over
// a planned stand is the train's track, never a platform change.
func PlaceRow(d Departure, tracks map[string]bool, arrivals bool) Placed {
	travel := TravelOf(d)
	place := PlaceOf(d.Platform, travel, tracks)
	if place.Kind == PlaceStand && !slices.Contains(stopModes, travel) {
		travel = TravelSEV
	}
	moved := ""
	if d.PlatformChanged && d.PlannedPlatform != nil && d.Platform != nil {
		moved = *d.PlannedPlatform
		if was := PlaceOf(&moved, TravelOf(d), tracks); was.Kind == PlaceStand && place.Kind == PlaceTrack {
			moved = ""
		}
	}
	end := deref(d.Destination)
	if arrivals {
		end = deref(d.Origin)
	}
	return Placed{Row: d, Travel: travel, Place: place, MovedFrom: moved, End: end}
}

// Disrupted is today's isDisrupted: cancelled, IssueDelayMin late or more,
// or moved to another platform.
func (p Placed) Disrupted() bool {
	return p.Row.Cancelled || (p.Row.DelayMin != nil && *p.Row.DelayMin >= IssueDelayMin) || p.MovedFrom != ""
}

const (
	dimTravel   = "travel"
	dimPlatform = "platform"
	dimTo       = "to"
	dimIssues   = "issues"
	dimStepFree = "stepFree"
)

// keeps is today's keeps: whether the row passes every filter but skip's.
func (p Placed) keeps(f BoardFilter, stepFree map[string]bool, skip string) bool {
	if skip != dimTravel && f.Travel != "" && p.Travel != f.Travel {
		return false
	}
	if skip != dimPlatform && f.Platform != "" && p.Place.Value() != f.Platform && (p.MovedFrom == "" || PlatformKey(p.MovedFrom) != f.Platform) {
		return false
	}
	if skip != dimTo && f.To != "" && (p.End == "" || !NameMatches(p.End, f.To)) {
		return false
	}
	if f.Line != "" && (p.Row.Line == nil || lineFold(*p.Row.Line) != lineFold(f.Line)) {
		return false
	}
	if skip != dimIssues && f.Issues && !p.Disrupted() {
		return false
	}
	if skip != dimStepFree && f.StepFree && (p.Place.Kind != PlaceTrack || p.Place.Key == "" || !stepFree[p.Place.Key]) {
		return false
	}
	return true
}

func lineFold(s string) string {
	return strings.Join(strings.Fields(strings.ToLower(s)), "")
}

// fold is today's two folds of a name: lower case, umlauts spelled out
// (spell) or not, ß ss, accents dropped, anything but a-z and 0-9 a space.
func fold(s string, spell bool) string {
	s = strings.ToLower(s)
	if spell {
		s = strings.NewReplacer("ä", "ae", "ö", "oe", "ü", "ue").Replace(s)
	}
	s = strings.ReplaceAll(s, "ß", "ss")
	var b strings.Builder
	space := false
	for _, r := range norm.NFKD.String(s) {
		if r >= 0x300 && r <= 0x36f {
			continue
		}
		if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') {
			b.WriteRune(r)
			space = false
			continue
		}
		if !space {
			b.WriteByte(' ')
			space = true
		}
	}
	return strings.TrimSpace(b.String())
}

// NameMatches is today's nameMatches: the folded name holds the folded
// query, umlauts spelled out or not.
func NameMatches(text, q string) bool {
	return strings.Contains(fold(text, true), fold(q, true)) || strings.Contains(fold(text, false), fold(q, false))
}

// CleanTo is the destination filter as today's board reads it: letters,
// digits and " .()/-", runs of space one, at most 40 characters.
func CleanTo(s string) string {
	s = norm.NFC.String(s)
	s = strings.Map(func(r rune) rune {
		if unicode.IsLetter(r) || unicode.IsNumber(r) || strings.ContainsRune(" .()/-", r) {
			return r
		}
		return ' '
	}, s)
	s = strings.Join(strings.Fields(s), " ")
	if r := []rune(s); len(r) > 40 {
		s = strings.TrimSpace(string(r[:40]))
	}
	return s
}

// PlaceChoice is one place of the platform choice: its value, kind, key
// and the rows it would keep.
type PlaceChoice struct {
	Value, Kind, Key string
	N                int
}

// Count is a value and the rows it would keep.
type Count struct {
	Value string
	N     int
}

// BoardChoices are what each choice of the filters would keep (today's
// boardChoicesOf), each counted under the other choices: the travel modes
// present, the places of the chosen mode, the most frequent destinations,
// every name the rows run to, the rows the issues and step-free filters
// would keep (StepFree nil when the station's step-free tracks are not
// known) and the chosen place dropped when the chosen mode has none such.
type BoardChoices struct {
	Total        int
	Travel       []Count
	Places       []PlaceChoice
	Destinations []Count
	Names        []string
	Issues       int
	StepFree     *int
	Dropped      *PlaceChoice
	// Applied is the filter applied: the dropped place removed.
	Applied BoardFilter
}

func placeKindsOf(mode string) []string {
	switch {
	case mode == "":
		return []string{PlaceTrack, PlacePlain, PlaceStop, PlaceStand}
	case slices.Contains(trackModes, mode):
		return []string{PlaceTrack, PlacePlain}
	case slices.Contains(stopModes, mode):
		return []string{PlaceStop}
	}
	return []string{PlaceStand, PlacePlain}
}

var placeOrder = map[string]int{PlaceTrack: 0, PlacePlain: 0, PlaceStop: 1, PlaceStand: 2}

// ChoicesOf reads the choices of the rows under the filter f, with the
// station's track register and step-free tracks (nil when unknown).
func ChoicesOf(rows []Placed, f BoardFilter, tracks, stepFree map[string]bool) BoardChoices {
	// A collator of its own: one holds its iterators' state and is not
	// safe for concurrent use, and boards are built at once.
	german := collate.New(language.German)
	placesUnder := func(g BoardFilter) []PlaceChoice {
		kinds := placeKindsOf(g.Travel)
		by := map[string]*PlaceChoice{}
		var order []string
		for _, r := range rows {
			if !r.keeps(g, stepFree, dimPlatform) {
				continue
			}
			at := []Place{r.Place}
			if r.MovedFrom != "" {
				m := r.MovedFrom
				if was := PlaceOf(&m, r.Travel, tracks); was.Value() != r.Place.Value() {
					at = append(at, was)
				}
			}
			for _, p := range at {
				v := p.Value()
				if v == "" || !slices.Contains(kinds, p.Kind) {
					continue
				}
				if by[v] == nil {
					by[v] = &PlaceChoice{Value: v, Kind: p.Kind, Key: p.Key}
					order = append(order, v)
				}
				by[v].N++
			}
		}
		out := make([]PlaceChoice, 0, len(order))
		for _, v := range order {
			out = append(out, *by[v])
		}
		slices.SortStableFunc(out, func(a, b PlaceChoice) int {
			return cmp.Or(cmp.Compare(placeOrder[a.Kind], placeOrder[b.Kind]), cmp.Compare(leadingInt(a.Key), leadingInt(b.Key)), german.CompareString(a.Key, b.Key))
		})
		return out
	}
	applied := f
	var dropped *PlaceChoice
	if f.Platform != "" && f.Travel != "" {
		if !slices.ContainsFunc(placesUnder(f), func(p PlaceChoice) bool { return p.Value == f.Platform }) {
			d := PlaceChoice{Value: f.Platform}
			all := f
			all.Travel = ""
			if i := slices.IndexFunc(placesUnder(all), func(p PlaceChoice) bool { return p.Value == f.Platform }); i >= 0 {
				d = placesUnder(all)[i]
			}
			dropped, applied.Platform = &d, ""
		}
	}
	count := func(g BoardFilter) int {
		n := 0
		for _, r := range rows {
			if r.keeps(g, stepFree, "") {
				n++
			}
		}
		return n
	}
	out := BoardChoices{Total: len(rows), Travel: []Count{}, Destinations: []Count{}, Names: []string{}, Dropped: dropped, Applied: applied}
	for _, m := range TravelModes {
		n := 0
		for _, r := range rows {
			if r.Travel == m && r.keeps(applied, stepFree, dimTravel) {
				n++
			}
		}
		if n > 0 {
			out.Travel = append(out.Travel, Count{Value: m, N: n})
		}
	}
	dest := map[string]int{}
	for _, r := range rows {
		if r.End != "" && r.keeps(applied, stepFree, dimTo) {
			dest[r.End]++
		}
	}
	for name, n := range dest {
		out.Destinations = append(out.Destinations, Count{Value: name, N: n})
		out.Names = append(out.Names, name)
	}
	slices.SortFunc(out.Destinations, func(a, b Count) int { return cmp.Or(cmp.Compare(b.N, a.N), german.CompareString(a.Value, b.Value)) })
	if len(out.Destinations) < destMin {
		out.Destinations = []Count{}
	}
	out.Destinations = out.Destinations[:min(destMax, len(out.Destinations))]
	slices.SortFunc(out.Names, german.CompareString)
	out.Names = out.Names[:min(namesMax, len(out.Names))]
	out.Places = placesUnder(applied)
	issues := applied
	issues.Issues = true
	out.Issues = count(issues)
	if stepFree != nil {
		sf := applied
		sf.StepFree = true
		n := count(sf)
		out.StepFree = &n
	}
	return out
}

// FilterRows keeps the rows the filter keeps.
func FilterRows(rows []Placed, f BoardFilter, stepFree map[string]bool) []Placed {
	out := []Placed{}
	for _, r := range rows {
		if r.keeps(f, stepFree, "") {
			out = append(out, r)
		}
	}
	return out
}
