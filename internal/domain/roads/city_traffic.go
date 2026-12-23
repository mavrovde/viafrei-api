package roads

import (
	"math"
	"slices"
	"strings"
	"time"

	"github.com/mavrovde/viafrei-api/internal/domain/geo"
)

// CityTrafficSettings are the bounds of a city traffic answer
// (roads.city_*).
type CityTrafficSettings struct {
	// StateMaxAge is how old a publisher's measuring time may be and still
	// be a state; FutureSlack how far after the answer's instant a stamp
	// may lie before it is a misread clock.
	StateMaxAge, FutureSlack time.Duration
	// CountRadiusM is how far a counting site may lie, Sections how many
	// cross-sections are listed, CountMaxAge how long after its interval's
	// end a count is still the newest one.
	CountRadiusM float64
	Sections     int
	CountMaxAge  time.Duration
	// HistoryDays is how many days back the usual count is looked for,
	// MinDays how many days of the same kind it needs.
	HistoryDays, MinDays int
	// ProfileMonths is how many months back a stored monthly profile may
	// have been measured and still be called usual.
	ProfileMonths int
}

// CityTrafficQuery asks for the measured state and the counts of the city
// streets around At: the segments within RadiusM, at most Limit listed.
type CityTrafficQuery struct {
	At      geo.Point
	RadiusM int
	Limit   int
	Now     time.Time
	Set     CityTrafficSettings
}

// The levels of a measured state, worst last.
const (
	LevelFree       = "free"
	LevelHeavy      = "heavy"
	LevelCongested  = "congested"
	LevelStandstill = "standstill"
	LevelUnknown    = "unknown"
)

// CityLevelOf is the level of a stored one; a state with none (its
// publisher says it cannot be measured now) or another word is unknown.
func CityLevelOf(stored *string) string {
	if stored == nil {
		return LevelUnknown
	}
	switch *stored {
	case "freeFlow":
		return LevelFree
	case "heavy":
		return LevelHeavy
	case "congested":
		return LevelCongested
	case "impossible":
		return LevelStandstill
	}
	return LevelUnknown
}

// The classes of a street, as codes.
const (
	StreetMotorway   = "motorway"
	StreetMain       = "main_road"
	StreetConnecting = "connecting_road"
	StreetResidents  = "residents_road"
)

// StreetClassOf is the publisher's word for a street's class with its code.
// Both are nil where the publisher says the class is not known; a word of
// no code keeps its word alone.
func StreetClassOf(word *string) (code, said *string) {
	if word == nil || *word == "unbekannt" {
		return nil, nil
	}
	return wordCode(map[string]string{"Autobahn": StreetMotorway, "Hauptverkehrsstraße": StreetMain, "Verbindungsstraße": StreetConnecting,
		"Anliegerstraße": StreetResidents}, *word), word
}

// compass are the compass directions by their German names.
var compass = map[string]string{"Nord": "north", "Nordost": "northeast", "Ost": "east", "Südost": "southeast",
	"Süd": "south", "Südwest": "southwest", "West": "west", "Nordwest": "northwest"}

// HeadingOf is the compass direction the traffic of a counted direction
// heads to, from the publisher's words (Nord nach Süd, or Süd alone); nil
// for other words.
func HeadingOf(words *string) *string {
	if words == nil {
		return nil
	}
	to := *words
	if from, rest, ok := strings.Cut(to, " nach "); ok {
		if wordCode(compass, from) == nil {
			return nil
		}
		to = rest
	}
	return wordCode(compass, to)
}

// wordCode is the code of a word; nil when it has none.
func wordCode(codes map[string]string, word string) *string {
	if c, ok := codes[word]; ok {
		return &c
	}
	return nil
}

// CityLevelCount is how many segments of the newest listing within the
// radius have one state, in the publisher's word.
type CityLevelCount struct {
	Level string
	Word  string
	Count int
}

// CitySegment is one street segment that is not flowing.
type CitySegment struct {
	ID        int64
	Level     string
	Word      string
	SpeedKmh  *int
	Since     *time.Time
	RoadClass *string
	// Street is the street's name as the source gives it; nil where it names none.
	Street    *string
	At        geo.Point
	DistanceM int
}

// CityState is one source's measured state around the position: when it was
// measured, whether its listing names every segment or only those not
// flowing, the counts per state and the nearest segments not flowing.
type CityState struct {
	Family     string
	MeasuredAt time.Time
	ListsAll   bool
	Levels     []CityLevelCount
	NotFlowing int
	Items      []CitySegment
}

// CountSite is one counting site as read: of its cross-section (Section),
// counting the whole of it (Whole) or one direction, with its fresh newest
// count and its monthly profile's value for the hour asked, each nil when
// there is none.
type CountSite struct {
	ID        int64
	Family    string
	Section   string
	Whole     bool
	Name      string
	Street    *string
	Direction *string
	Towards   *string
	At        geo.Point
	DistanceM float64
	Count     *SiteCount
	// ProfileMonth is the newest month the site has a profile of, nil for
	// none; Profile its value for the kind of day and hour asked.
	ProfileMonth *time.Time
	Profile      *SiteProfile
}

// SiteCount is a count of one interval.
type SiteCount struct {
	Family     string
	Start, End time.Time
	Vehicles   int
	Heavy      *int
}

// SiteProfile is the median count of an hour on a kind of day over Days
// days of a month.
type SiteProfile struct {
	Family   string
	Vehicles int
	Days     int
}

// CountsRead are the sites of the nearest cross-sections, nearest section
// first, and how many cross-sections lie in reach; the Land the position lies
// in ("" where none is named), and the sites' earlier counts (PastAsks).
type CountsRead struct {
	Sites    []CountSite
	Sections int
	Land     string
	Past     []CountPast
}

// PastAsk asks for the counts of the sites of the intervals of Length that
// began at Starts (at least one).
type PastAsk struct {
	Sites  []int64
	Starts []time.Time
	Length time.Duration
}

// CountPast is a site's count of an earlier interval.
type CountPast struct {
	Family   string
	Site     int64
	Start    time.Time
	Vehicles int
}

// CountDirection is one direction of a cross-section.
type CountDirection struct {
	Direction *string
	Towards   *string
	Vehicles  *int
	Heavy     *int
	Usual     *int
}

// What a usual count rests on.
const (
	// UsualMonthlyProfile is the publisher's archive of one month, by hour.
	UsualMonthlyProfile = "monthly_profile"
	// UsualRecordedCounts is the median of the same interval's counts on
	// earlier days of the same kind.
	UsualRecordedCounts = "recorded_counts"
)

// Why a cross-section has no usual count.
const (
	UsualTooLittleHistory = "too_little_history"
	UsualTooOld           = "too_old"
	UsualNoValue          = "no_value_for_hour"
)

// UsualCount is the usual count of a cross-section: over the whole of it
// (Vehicles, nil when only directions are known), and what it rests on.
type UsualCount struct {
	Vehicles *int
	Basis    string
	DayKind  string
	// HolidaysKnown says that every public holiday of the Land is known;
	// otherwise only the nationwide ones are.
	HolidaysKnown bool
	// From and To are the interval's local clock times (07:15).
	From, To string
	Days     int
	// Month is the profile's month (2025-06); FirstDay and LastDay bound
	// the recorded counts' days.
	Month             *string
	FirstDay, LastDay *string
}

// CountSection is one cross-section of the answer.
type CountSection struct {
	ID         string
	Families   []string
	Name       string
	Street     *string
	At         geo.Point
	DistanceM  int
	Start, End *time.Time
	// Vehicles is the count over the whole cross-section, nil when it is
	// not known; Summed says it is the sum of every direction.
	Vehicles   *int
	Summed     bool
	Heavy      *int
	Directions []CountDirection
	Usual      *UsualCount
	UsualWhy   string
	// Percent is the count in per cent of the usual one, nil without both.
	Percent *int
}

// berlinOf is t in Europe/Berlin.
func berlinOf(t time.Time) time.Time { return t.In(berlinZone) }

// PastStarts are the instants of the same local interval as start on the
// days before it, newest first, at most days back, that are of the same
// kind as its own day.
func PastStarts(start time.Time, days int, kindOf func(time.Time) string) []time.Time {
	l, kind := berlinOf(start), kindOf(start)
	var out []time.Time
	for d := 1; d <= days; d++ {
		at := time.Date(l.Year(), l.Month(), l.Day()-d, l.Hour(), l.Minute(), l.Second(), 0, berlinZone)
		if kindOf(at) == kind {
			out = append(out, at.UTC())
		}
	}
	return out
}

// BerlinHour is the hour of t on Berlin's clocks.
func BerlinHour(t time.Time) int { return berlinOf(t).Hour() }

// PastAsks are the earlier counts of every section counted now, the same
// interval's on the days before of the same kind: one question per length of
// interval, none when no section is counted or no day is in reach.
func PastAsks(sections [][]CountSite, days int, kindOf func(time.Time) string) []PastAsk {
	var asks []PastAsk
	for _, sites := range sections {
		start := NewestStart(sites)
		if start.IsZero() {
			continue
		}
		starts := PastStarts(start, days, kindOf)
		if len(starts) == 0 {
			continue
		}
		for _, site := range sites {
			if site.Count == nil || !site.Count.Start.Equal(start) {
				continue
			}
			length := site.Count.End.Sub(site.Count.Start)
			i := slices.IndexFunc(asks, func(a PastAsk) bool { return a.Length == length })
			if i < 0 {
				i = len(asks)
				asks = append(asks, PastAsk{Length: length})
			}
			a := &asks[i]
			a.Sites = append(a.Sites, site.ID)
			for _, at := range starts {
				if !slices.ContainsFunc(a.Starts, at.Equal) {
					a.Starts = append(a.Starts, at)
				}
			}
		}
	}
	return asks
}

// OldestProfileMonth is the first day of the month months before now's
// Berlin month.
func OldestProfileMonth(now time.Time, months int) time.Time {
	l := berlinOf(now)
	return time.Date(l.Year(), l.Month()-time.Month(months), 1, 0, 0, 0, 0, time.UTC)
}

// Sections groups the sites by cross-section, in their order.
func Sections(sites []CountSite) [][]CountSite {
	var out [][]CountSite
	at := map[[2]string]int{}
	for _, s := range sites {
		k := [2]string{s.Family, s.Section}
		i, ok := at[k]
		if !ok {
			i = len(out)
			at[k] = i
			out = append(out, nil)
		}
		out[i] = append(out[i], s)
	}
	return out
}

// NewestStart is the start of the newest interval a site of the section has
// a count of; the zero time for none.
func NewestStart(sites []CountSite) time.Time {
	var out time.Time
	for _, s := range sites {
		if s.Count != nil && s.Count.Start.After(out) {
			out = s.Count.Start
		}
	}
	return out
}

// sectionTotal is the value of the whole cross-section: that of the site
// counting the whole of it, else the sum of its directions, only when there
// are at least two and every one has a value; nil otherwise. Two
// cross-sections are never added together.
func sectionTotal(sites []CountSite, of func(CountSite) *int) (total *int, summed bool) {
	sum, ways, valued := 0, 0, 0
	for _, s := range sites {
		v := of(s)
		if s.Whole {
			if v != nil {
				return v, false
			}
			continue
		}
		ways++
		if v != nil {
			valued++
			sum += *v
		}
	}
	if ways >= 2 && valued == ways {
		return &sum, true
	}
	return nil, false
}

// medianOf is the median of v (not empty), rounded half up.
func medianOf(v []int) int {
	slices.Sort(v)
	m := len(v) / 2
	if len(v)%2 == 1 {
		return v[m]
	}
	return (v[m-1] + v[m] + 1) / 2
}

// SectionOf is the answer of one cross-section (its sites, at least one):
// the count of its newest interval, and beside it the usual one. A section
// counted now is compared with its own recorded counts of the same interval
// on earlier days (past, by site and start), a section that only has a
// monthly profile states that. A section never says "usual" on fewer than
// MinDays days nor on a month older than ProfileMonths. The families of what
// the usual count rests on are among the section's.
func SectionOf(sites []CountSite, past map[int64]map[time.Time]CountPast, now time.Time, set CityTrafficSettings, kindOf func(time.Time) string, holidaysKnown bool) CountSection {
	anchor := sites[0]
	for _, s := range sites {
		if s.Whole {
			anchor = s
		}
	}
	nearest := sites[0].DistanceM
	out := CountSection{ID: anchor.Section, Name: anchor.Name, Street: anchor.Street, At: anchor.At, Directions: []CountDirection{}}
	for _, s := range sites {
		nearest = min(nearest, s.DistanceM)
		out.Families = append(out.Families, s.Family)
		if s.Count != nil {
			out.Families = append(out.Families, s.Count.Family)
		}
		if !s.Whole {
			out.Directions = append(out.Directions, CountDirection{Direction: s.Direction, Towards: s.Towards})
		}
	}
	out.DistanceM = int(math.Round(nearest))
	if start := NewestStart(sites); !start.IsZero() {
		countedSection(&out, sites, start, past, set, kindOf)
	} else {
		profiledSection(&out, sites, now, set, kindOf)
	}
	if out.Usual != nil {
		out.Usual.HolidaysKnown = holidaysKnown
	}
	slices.Sort(out.Families)
	out.Families = slices.Compact(out.Families)
	if out.Vehicles != nil && out.Usual != nil && out.Usual.Vehicles != nil && *out.Usual.Vehicles > 0 {
		p := int(math.Round(100 * float64(*out.Vehicles) / float64(*out.Usual.Vehicles)))
		out.Percent = &p
	}
	return out
}

// directionsOf sets each direction's value.
func directionsOf(out *CountSection, sites []CountSite, set func(d *CountDirection, s CountSite)) {
	i := 0
	for _, s := range sites {
		if !s.Whole {
			set(&out.Directions[i], s)
			i++
		}
	}
}

func countedSection(out *CountSection, sites []CountSite, start time.Time, past map[int64]map[time.Time]CountPast, set CityTrafficSettings, kindOf func(time.Time) string) {
	now := func(s CountSite) *SiteCount {
		if s.Count == nil || !s.Count.Start.Equal(start) {
			return nil
		}
		return s.Count
	}
	vehicles := func(s CountSite) *int {
		if c := now(s); c != nil {
			return &c.Vehicles
		}
		return nil
	}
	heavy := func(s CountSite) *int {
		if c := now(s); c != nil {
			return c.Heavy
		}
		return nil
	}
	var end time.Time
	for _, s := range sites {
		if c := now(s); c != nil {
			end = c.End
		}
	}
	out.Start, out.End = &start, &end
	out.Vehicles, out.Summed = sectionTotal(sites, vehicles)
	if h, summed := sectionTotal(sites, heavy); summed == out.Summed {
		// The heavy vehicles are stated from the same sites as the total.
		out.Heavy = h
	}
	directionsOf(out, sites, func(d *CountDirection, s CountSite) { d.Vehicles, d.Heavy = vehicles(s), heavy(s) })

	var totals []int
	var first, last time.Time
	bySite := map[int64][]int{}
	var usualOf []string
	for _, at := range PastStarts(start, set.HistoryDays, kindOf) {
		seen := func(s CountSite) *int {
			if v, ok := past[s.ID][at]; ok {
				usualOf = append(usualOf, v.Family)
				return &v.Vehicles
			}
			return nil
		}
		total, _ := sectionTotal(sites, seen)
		counted := total != nil
		if total != nil {
			totals = append(totals, *total)
		}
		for _, s := range sites {
			if v := seen(s); v != nil && !s.Whole {
				bySite[s.ID] = append(bySite[s.ID], *v)
				counted = true
			}
		}
		if counted {
			first = at
			if last.IsZero() {
				last = at
			}
		}
	}
	u := UsualCount{Basis: UsualRecordedCounts, DayKind: kindOf(start), From: berlinOf(start).Format("15:04"), To: berlinOf(end).Format("15:04"), Days: len(totals)}
	enough := func(v []int) *int {
		if len(v) < set.MinDays {
			return nil
		}
		m := medianOf(v)
		return &m
	}
	u.Vehicles = enough(totals)
	known := u.Vehicles != nil
	directionsOf(out, sites, func(d *CountDirection, s CountSite) {
		if d.Usual = enough(bySite[s.ID]); d.Usual != nil {
			known = true
			if u.Vehicles == nil {
				u.Days = max(u.Days, len(bySite[s.ID]))
			}
		}
	})
	if !known {
		out.UsualWhy = UsualTooLittleHistory
		return
	}
	f, l := berlinOf(first).Format(time.DateOnly), berlinOf(last).Format(time.DateOnly)
	u.FirstDay, u.LastDay = &f, &l
	out.Families = append(out.Families, usualOf...)
	out.Usual = &u
}

func profiledSection(out *CountSection, sites []CountSite, now time.Time, set CityTrafficSettings, kindOf func(time.Time) string) {
	var month time.Time
	for _, s := range sites {
		if s.ProfileMonth != nil && s.ProfileMonth.After(month) {
			month = *s.ProfileMonth
		}
	}
	if month.Before(OldestProfileMonth(now, set.ProfileMonths)) {
		out.UsualWhy = UsualTooOld
		return
	}
	of := func(s CountSite) *SiteProfile {
		if s.ProfileMonth == nil || !s.ProfileMonth.Equal(month) {
			return nil
		}
		return s.Profile
	}
	value := func(s CountSite) *int {
		if p := of(s); p != nil {
			return &p.Vehicles
		}
		return nil
	}
	hour, m := berlinOf(now).Truncate(time.Hour), month.Format("2006-01")
	u := UsualCount{Basis: UsualMonthlyProfile, DayKind: kindOf(now), From: hour.Format("15:04"), To: hour.Add(time.Hour).Format("15:04"), Month: &m}
	for _, s := range sites {
		if p := of(s); p != nil {
			out.Families = append(out.Families, p.Family)
			if u.Days == 0 || p.Days < u.Days {
				u.Days = p.Days
			}
		}
	}
	if u.Days == 0 {
		out.UsualWhy = UsualNoValue
		return
	}
	u.Vehicles, out.Summed = sectionTotal(sites, value)
	directionsOf(out, sites, func(d *CountDirection, s CountSite) { d.Usual = value(s) })
	out.Usual = &u
}

// CityTraffic is the answer: the measured states and the counts around the
// position, how many cross-sections lie in reach, and the first instant it
// changes with the clock alone.
type CityTraffic struct {
	States        []CityState
	Counts        []CountSection
	SectionsTotal int
	ChangesAt     time.Time
}

// NextChange is the first instant after now an answer of t changes with the
// clock alone: a state or a count passes its age, or the hour a monthly
// profile is read for ends.
func (t CityTraffic) NextChange(now time.Time, set CityTrafficSettings) time.Time {
	next := berlinOf(now).Truncate(time.Hour).Add(time.Hour).UTC()
	earlier := func(at time.Time) {
		if at.Before(next) {
			next = at
		}
	}
	for _, s := range t.States {
		earlier(s.MeasuredAt.Add(set.StateMaxAge))
	}
	for _, c := range t.Counts {
		if c.End != nil {
			earlier(c.End.Add(set.CountMaxAge))
		}
	}
	return next.UTC()
}
