package energy

import (
	"regexp"
	"strings"

	"github.com/mavrovde/viafrei-api/internal/domain/catalogue"
)

// The places a charging site's page names beside it, as the platform's
// charging page reads them: its town, the Gemeinde its address's town names
// among the nearest, and the nearest motorway junction.
const (
	// SiteTownMaxM is how far a Gemeinde may lie and still be the site's
	// town, whatever its name (the platform's FUEL_TOWN_MAX_M).
	SiteTownMaxM = 20000
	// SiteTownCandidates is how many of the nearest Gemeinden are weighed:
	// more than lie within SiteTownMaxM of any place, so that a site's page and
	// its town's list name the same town (Index).
	SiteTownCandidates = 1000
	// SiteExitMaxM is how far the platform looks for the nearest junction.
	SiteExitMaxM = 3000
)

// TownCandidate is one of the Gemeinden nearest a site, nearest first.
type TownCandidate struct {
	AGS, Name string
	// Slug is its place page's slug; nil when none is assigned.
	Slug *string
	// DistanceM is its distance from the site, in metres.
	DistanceM float64
}

// SiteTown is the Gemeinde a site's town names.
type SiteTown struct {
	AGS, Name string
	Slug      *string
}

// SiteExit is the nearest named motorway junction of a site.
type SiteExit struct {
	Road string
	// JunctionNo is its number; nil when the list gives none.
	JunctionNo *string
	Name       string
	DistanceM  int
}

// Slug is the junction's exit page segment (catalogue.ExitSlug).
func (e SiteExit) Slug() string {
	no := ""
	if e.JunctionNo != nil {
		no = *e.JunctionNo
	}
	return catalogue.ExitSlug(no, e.Name)
}

// SiteContext is what a site's page names beside it; each nil when none.
type SiteContext struct {
	Town *SiteTown
	Exit *SiteExit
}

// gemeindeKey is the only kind of key a place page is built for.
var gemeindeKey = regexp.MustCompile(`^[0-9]{8}$`)

// TownOf is the Gemeinde the town city names among the candidates, nearest
// first, within SiteTownMaxM and under an eight-digit key: the nearest one of
// that very name, else the nearest whose name starts with the town's or with
// whose name the town starts, at a word boundary ("Frankfurt" and "Frankfurt
// am Main", "Berlin-Charlottenburg" and "Berlin"), both compared as slugs. Nil
// when none matches: a town the gazetteer cannot confirm is never put on a
// neighbour's page.
func TownOf(city *string, cands []TownCandidate) *SiteTown {
	if city == nil {
		return nil
	}
	c := catalogue.Slugify(*city)
	if c == "" {
		return nil
	}
	var named *SiteTown
	for _, p := range cands {
		if !(p.DistanceM <= SiteTownMaxM) || !gemeindeKey.MatchString(p.AGS) {
			continue
		}
		g := catalogue.Slugify(p.Name)
		if g == c {
			return &SiteTown{AGS: p.AGS, Name: p.Name, Slug: p.Slug}
		}
		if named == nil && g != "" && (strings.HasPrefix(g, c+"-") || strings.HasPrefix(c, g+"-")) {
			named = &SiteTown{AGS: p.AGS, Name: p.Name, Slug: p.Slug}
		}
	}
	return named
}
