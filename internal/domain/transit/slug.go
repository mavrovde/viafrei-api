package transit

import "regexp"

// stationSlugShape is a station page slug's shape as the register keeps
// it: lower-case words of letters and digits joined by single hyphens, a
// letter among them, so a register or EVA number (digits alone) and a stop
// place id (colons) are never read as a slug.
var stationSlugShape = regexp.MustCompile(`^[a-z0-9]+(?:-[a-z0-9]+)*$`)

// stationSlugLetter is the letter a slug holds and a number does not.
var stationSlugLetter = regexp.MustCompile(`[a-z]`)

// StationSlugMax is the longest station slug the site serves.
const StationSlugMax = 80

// stationReserved are the site's own words under its station route, never a
// station's slug: the routes /station/index, /station/list and /station/top
// of today's site, which its slug builder never assigns.
var stationReserved = map[string]bool{"index": true, "list": true, "top": true}

// IsStationSlug tells whether id is a station page slug rather than a
// station id, as today's site tells a station page's path segment: the
// slug's shape, at most StationSlugMax characters, not one of the route's
// own words.
func IsStationSlug(id string) bool {
	return len(id) <= StationSlugMax && stationSlugShape.MatchString(id) && stationSlugLetter.MatchString(id) && !stationReserved[id]
}

// StationSlug is the page slug of the station a stop place id names: the
// current slug (the newest assigned) of the DB register station whose IFOPT
// is the stop place's DHID, the register family it was read from, and the
// station's name there.
type StationSlug struct {
	ID, Slug, Family, Name string
}

// NameOf is the name a reader is given a stop under: its own, or, where that
// says only that it is a station ("Hauptbahnhof" of Stuttgart), the one its
// station has in DB's register.
func (s StationSlug) NameOf(stop string) string {
	if s.Name != "" && SaysOnlyStation(stop) {
		return s.Name
	}
	return stop
}

// stationNumber is the shape of DB's register number and of an EVA number:
// digits alone, which no stop place id ("<source>:<stop id>") and no page slug
// (it holds a letter) has.
var stationNumber = regexp.MustCompile(`^[0-9]{1,9}$`)

// IsStationNumber is whether id has the shape of a register or EVA number.
func IsStationNumber(id string) bool {
	return stationNumber.MatchString(id)
}
