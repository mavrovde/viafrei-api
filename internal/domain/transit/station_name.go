package transit

import (
	"regexp"
	"slices"
	"strings"
	"unicode"

	"golang.org/x/text/unicode/norm"

	"github.com/mavrovde/viafrei-api/internal/domain/geo"
)

// StationLinkRadiusM is how far a stop may be from a station it is linked to
// by name (the site's second slug rule): the platform's measure of the stops
// named for a main station that are not of its DHID family, nearly all of
// them within 400 m of its register point.
const StationLinkRadiusM = 400

// slugKindWords are the words a station's kind is said in: Hauptbahnhof and
// Hbf are one word, as are Bahnhof, Bhf and Bf.
var slugKindWords = map[string]string{"hauptbahnhof": "hbf", "hbf": "hbf", "bahnhof": "bf", "bhf": "bf", "bf": "bf"}

var nonWord = regexp.MustCompile(`[^a-z0-9]+`)

// wordsOf are the words of a name as the site compares station names: its
// marks dropped, lower case, ß as ss, split at every character that is not
// a letter a to z or a digit, each kind word in its one form.
func wordsOf(name string) []string {
	var b strings.Builder
	for _, r := range norm.NFD.String(name) {
		if !unicode.Is(unicode.M, r) {
			b.WriteRune(r)
		}
	}
	s := strings.ReplaceAll(strings.ToLower(b.String()), "ß", "ss")
	var out []string
	for _, w := range nonWord.Split(s, -1) {
		if w == "" {
			continue
		}
		if k, ok := slugKindWords[w]; ok {
			w = k
		}
		out = append(out, w)
	}
	return out
}

// NamesSameStation is whether a stop's name names the station, as the
// site's second slug rule reads it: a main station is named by a stop that
// says Hbf or Hauptbahnhof ("Köln Dom/Hbf"); any other station by a stop
// carrying its name, or part of it with the word Bahnhof, or a bare
// "Bahnhof". A stop saying Hbf names no station but a main one.
func NamesSameStation(stop, station string) bool {
	s, t := wordsOf(station), wordsOf(stop)
	if slices.Contains(s, "hbf") {
		return slices.Contains(t, "hbf")
	}
	own := func(ws []string) []string {
		return slices.DeleteFunc(slices.Clone(ws), func(w string) bool { return w == "bf" })
	}
	sc := map[string]bool{}
	for _, w := range own(s) {
		sc[w] = true
	}
	tc := own(t)
	if len(tc) == 0 {
		return slices.Contains(t, "bf")
	}
	distinct := map[string]bool{}
	for _, w := range tc {
		if !sc[w] {
			return false
		}
		distinct[w] = true
	}
	return slices.Contains(t, "bf") || len(distinct) == len(sc)
}

// StationNear is a register station with a page near a stop: its name, its
// current slug, its family and its distance in metres.
type StationNear struct {
	Name, Slug, Family string
	DistanceM          float64
}

// NearestNamed is the nearest of near (nearest first) within
// StationLinkRadiusM whose name the stop's name names; false when none.
func NearestNamed(stop string, near []StationNear) (StationNear, bool) {
	if strings.TrimSpace(stop) == "" {
		return StationNear{}, false
	}
	for _, n := range near {
		if n.DistanceM <= StationLinkRadiusM && NamesSameStation(stop, n.Name) {
			return n, true
		}
	}
	return StationNear{}, false
}

// SlugAsk is a stop whose station page is asked: its stop place id, its
// name, and its point (nil when it has none, so the second rule cannot place
// it).
type SlugAsk struct {
	ID, Name string
	At       *geo.Point
}

// RegisterFamilies are the families of DB's station register that hold
// station pages: StaDa's stations, and the timetable's railway stations it
// does not list (keyed by their DHID); the register's own check admits no
// other source.
var RegisterFamilies = []string{"db_stada", "delfi_static"}
