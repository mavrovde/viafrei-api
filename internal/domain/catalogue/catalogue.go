// Package catalogue is the domain of the reference records a client lists,
// links or counts: the pages of one kind (stations, places, charging sites,
// roads, Länder, motorway exits, filling stations, the stops around a
// station page), each by its slug with the instant its data
// last changed.
package catalogue

import (
	"cmp"
	"errors"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode"

	"golang.org/x/text/unicode/norm"

	"github.com/mavrovde/viafrei-api/internal/domain/answers"
	"github.com/mavrovde/viafrei-api/internal/domain/germany"
)

// Kind is a kind of reference record.
type Kind string

// The kinds the catalogue lists.
const (
	Stations Kind = "stations"
	Places   Kind = "places"
	Charging Kind = "charging"
	Roads    Kind = "roads"
	States   Kind = "states"
	Exits    Kind = "exits"
	Fuel     Kind = "fuel"
	Stops    Kind = "stops"
)

// Kinds are the kinds the catalogue lists, in their documented order.
var Kinds = []Kind{Stations, Places, Charging, Roads, States, Exits, Fuel, Stops}

// ErrUnknownKind is the error of a kind the catalogue does not list.
var ErrUnknownKind = errors.New("catalogue: unknown kind")

// Entry is one record: its page slug and when its data last changed (nil
// when unknown). A station, a place, a junction and a Land carry their own
// name; nil for every other kind. A station's carries what the site's search
// finds it by, as its station index holds it: the register's name, town and
// category, and the family it is read from; nil for every other kind.
type Entry struct {
	Slug         string
	LastModified *time.Time
	Name, Town   *string
	Category     *int
	// Land and Municipality are a station's Land (as the register names
	// it) and municipality key; nil for every other kind.
	Land, Municipality *string
	Family             *string
	// OSMDecided marks a station whose page exists only because an
	// underground OpenStreetMap station decided it (ODbL 1.0).
	OSMDecided bool
	// Permanent says whether a road page holds something lasting, whatever
	// its situations; nil when it is not told, and for every other kind.
	Permanent *bool
	// ChargingSites and FuelStations count the charging places and filling
	// stations of a Gemeinde; nil when not known, and for every other kind.
	ChargingSites, FuelStations *int
}

// Page is one page of a kind's records, in slug order, with how many there
// are in all and the families whose rows it lists.
type Page struct {
	Total    int
	Items    []Entry
	HasMore  bool
	Families []string
	// ChangesAt is the instant the list changes with the clock alone (a
	// day's rows leaving the exit rule; on the road rule an ended situation
	// leaving it, a validity window or stated start or end passing, a
	// family's check turning stale); zero when only its data changes it.
	ChangesAt time.Time
}

// Query asks one page of a kind: at most Limit records past Offset.
type Query struct {
	Kind   Kind
	Limit  int
	Offset int
	// MinPopulation keeps the places of at least that many people (places
	// only; 0 keeps every size, a caller not asked passes
	// PlacesMinPopulation).
	MinPopulation int
	// MinKw and MinPoints keep the charging sites with a point of at least that
	// power or with at least that many points, either of them (charging only);
	// 0 asks nothing.
	MinKw     float64
	MinPoints int
	// Lasting are the road pages that hold something lasting (roads only),
	// listed whatever their situations; nil when they are not told.
	Lasting *[]LastingRoad
	// PlacesLargest caps the places listed above a floor of MinPopulation
	// (the largest first); 0 lists every one. A floor of 0 is never capped.
	PlacesLargest int
}

// PlacesMinPopulation is the place list's default floor: the site's place
// index lists the Gemeinden of 10,000 people or more.
const PlacesMinPopulation = 10000

// landISO is the ISO 3166-2 code of a Land key, the Land segment of a Land's
// road page (nw/l249); false for a key of none.
func landISO(key string) (string, bool) {
	l, ok := germany.LandOf(func(l germany.Land) bool { return l.Key == key })
	return l.ISO, ok
}

// RoadPageLand is the Land the source covers whose situations the site's road
// pages read, false for one they do not: a Land's road (L, S) is that Land's
// page, a federal road (B) one page for every Land.
func RoadPageLand(family string) (string, bool) {
	if !slices.Contains(answers.Current().Reading(answers.ReadRoadPages), family) {
		return "", false
	}
	return answers.Of(family).Land, true
}

// RoadPageID is the page slug of a road key (B51, L249, S177, B96N; the
// database's road_ref_key) read from a family of land: b51 for a federal
// road, nw/l249 for a Land's road; false for a key that is no road page's.
func RoadPageID(key, land string) (string, bool) {
	if !roadPageKey(key) {
		return "", false
	}
	road := strings.ToLower(key)
	if key[0] == 'B' {
		return road, true
	}
	iso, ok := landISO(land)
	if !ok {
		return "", false
	}
	return iso + "/" + road, true
}

// roadPageKey reports whether key is ^(B|L|S)[1-9][0-9]{0,3}[A-Z]?$.
func roadPageKey(key string) bool {
	if len(key) < 2 || (key[0] != 'B' && key[0] != 'L' && key[0] != 'S') || key[1] < '1' || key[1] > '9' {
		return false
	}
	digits, i := 1, 2
	for ; i < len(key) && key[i] >= '0' && key[i] <= '9'; i++ {
		digits++
	}
	if digits > 4 {
		return false
	}
	rest := key[i:]
	return rest == "" || (len(rest) == 1 && rest[0] >= 'A' && rest[0] <= 'Z')
}

// RoadIndexable is the road page rule: a page is listed when one of its
// situations is active, or one ended at or after floor.
func RoadIndexable(active bool, ended *time.Time, floor time.Time) bool {
	return active || (ended != nil && !ended.Before(floor))
}

// RoadRecentDays is how far back an ended situation keeps a road page
// listed, in days.
const RoadRecentDays = 7

// ExitListHours is how many hours a closure or roadworks site seen at a
// junction keeps its exit page listed: the site's EXIT_LIST_HOURS, the
// window in which its sitemap lists an exit judged indexable at any step. A
// rule of the list the API reproduces, as RoadRecentDays is, not a tunable.
const ExitListHours = 2

// ExitListWindow is ExitListHours as a duration.
const ExitListWindow = ExitListHours * time.Hour

// ExitsAt are the rows still listed at now, of rows read at or before it:
// a row whose Until is not after now has left the list with the clock
// alone; and when the list changes next with the clock alone, the earliest
// Until of the rows kept (zero when none leaves by the clock).
func ExitsAt(rows []ExitRow, now time.Time) ([]ExitRow, time.Time) {
	var (
		out     []ExitRow
		changes time.Time
	)
	for _, r := range rows {
		if r.Until != nil && !r.Until.After(now) {
			continue
		}
		out = append(out, r)
		if r.Until != nil && (changes.IsZero() || r.Until.Before(changes)) {
			changes = *r.Until
		}
	}
	return out, changes
}

// RoadLeavesAt is when a road page listed only by a situation that ended at
// ended leaves the road rule: RoadRecentDays after it, as RoadIndexable
// compares (the page is listed while ended is not before the floor).
func RoadLeavesAt(ended time.Time) time.Time {
	return ended.AddDate(0, 0, RoadRecentDays).Add(time.Nanosecond)
}

// ExitRegisterFamily is the family of the location-code list whose named
// junctions the exit pages are.
const ExitRegisterFamily = "bast_lcl"

// ExitRow is one motorway junction the exit rule lists: its motorway (A1),
// its number and name as the location-code list gives them, the newest
// start of a begun closure or roadworks site placed at it (nil when none
// states one), the families of the rows that listed it, and when it leaves
// the list with the clock alone: ExitListWindow after the newest sweep that
// saw a site there (nil when a facility or a crossing's lowest point holds
// it, which no clock ends).
type ExitRow struct {
	Road, No, Name string
	Since          *time.Time
	Families       []string
	Until          *time.Time
}

// ExitEntries are the exit pages of rows, each once (two junctions of one
// motorway with the same segment are one page, the first row's), slugged
// <motorway>/<exit segment> as the site's exit pages are addressed under
// /autobahn/, by motorway number, then in road order (the junction number,
// a junction without one last), then by slug; with the families of each
// page's rows, by its slug.
func ExitEntries(rows []ExitRow) ([]Entry, map[string][]string) {
	seen := map[string]int{}
	var out []Entry
	keys := map[string]exitKey{}
	fams := map[string][]string{}
	for _, r := range rows {
		slug := strings.ToLower(r.Road) + "/" + ExitSlug(r.No, r.Name)
		if _, ok := keys[slug]; !ok {
			keys[slug] = exitOrder(r)
		}
		if i, ok := seen[slug]; ok {
			if r.Since != nil && (out[i].LastModified == nil || r.Since.After(*out[i].LastModified)) {
				out[i].LastModified = r.Since
			}
		} else {
			seen[slug] = len(out)
			e := Entry{Slug: slug, LastModified: r.Since}
			if r.Name != "" {
				e.Name = &r.Name
			}
			out = append(out, e)
		}
		fams[slug] = append(fams[slug], r.Families...)
	}
	slices.SortFunc(out, func(a, b Entry) int {
		ka, kb := keys[a.Slug], keys[b.Slug]
		if c := cmp.Compare(ka.road, kb.road); c != 0 {
			return c
		}
		if c := cmp.Compare(ka.no, kb.no); c != 0 {
			return c
		}
		if c := strings.Compare(ka.suffix, kb.suffix); c != 0 {
			return c
		}
		return strings.Compare(a.Slug, b.Slug)
	})
	return out, fams
}

// exitKey is an exit page's place in the list: its motorway's number, its
// junction's number (noNumber when it has none) and the number's letter.
type exitKey struct {
	road, no int
	suffix   string
}

// noNumber sorts a junction without a number after every numbered one.
const noNumber = 1 << 30

func exitOrder(r ExitRow) exitKey {
	k := exitKey{no: noNumber}
	k.road, _ = strconv.Atoi(strings.TrimLeft(strings.ToUpper(r.Road), "A"))
	if no := strings.ToLower(strings.TrimSpace(r.No)); exitNumber.MatchString(no) {
		digits := strings.TrimRight(no, "abcdefghijklmnopqrstuvwxyz")
		k.no, _ = strconv.Atoi(digits)
		k.suffix = no[len(digits):]
	}
	return k
}

// slugMax is the longest a page slug segment is.
const slugMax = 80

// slugLetters are the letters a decomposition does not take apart, or takes
// apart wrongly for German.
var slugLetters = map[rune]string{
	'ä': "ae", 'ö': "oe", 'ü': "ue", 'ß': "ss", 'ẞ': "ss",
	'æ': "ae", 'œ': "oe", 'ø': "o", 'ł': "l", 'đ': "d", 'ð': "d", 'þ': "th", 'ı': "i", 'ŀ': "l", 'ħ': "h",
}

var (
	slugOther  = regexp.MustCompile(`[^a-z0-9]+`)
	exitNumber = regexp.MustCompile(`^[0-9]{1,3}[a-z]?$`)
)

// Slugify is a text as a page slug segment, as the site makes one: lower
// case, the German letters spelled out, accents dropped, every other run
// of characters one hyphen, no edge hyphen, cut at a hyphen to at most 80.
func Slugify(text string) string {
	return SlugifyMax(text, slugMax)
}

// SlugifyMax is Slugify cut at a hyphen to at most maxLen characters.
func SlugifyMax(text string, maxLen int) string {
	var b strings.Builder
	for _, r := range strings.ToLower(text) {
		if w, ok := slugLetters[r]; ok {
			b.WriteString(w)
		} else {
			b.WriteRune(r)
		}
	}
	var d strings.Builder
	for _, r := range norm.NFKD.String(b.String()) {
		if !unicode.Is(unicode.Mn, r) || r < 0x300 || r > 0x36f {
			d.WriteRune(r)
		}
	}
	s := strings.Trim(slugOther.ReplaceAllString(d.String(), "-"), "-")
	if len(s) <= maxLen {
		return s
	}
	cut := s[:maxLen+1]
	if at := strings.LastIndex(cut, "-"); at > 0 {
		return strings.TrimRight(cut[:at], "-")
	}
	return strings.TrimRight(s[:maxLen], "-")
}

// ExitSlug is a junction's exit page segment: exit-<number>-<name>, the
// number only when it is one to three digits and a letter (exit-138-
// nesselwang, exit-hamburg-elbinsel).
func ExitSlug(no, name string) string {
	n := Slugify(no)
	if !exitNumber.MatchString(n) {
		n = ""
	} else {
		n += "-"
	}
	return Slugify("exit-" + n + name)
}
