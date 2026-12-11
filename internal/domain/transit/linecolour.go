package transit

import (
	"regexp"
	"strings"
)

// lineColourForm is a timetable's colour: six hexadecimal digits, no
// leading #.
var lineColourForm = regexp.MustCompile(`^[0-9A-Fa-f]{6}$`)

// LineColour is a timetable's line colour (a route's colour or its text
// colour) as an answer states it: #RRGGBB, upper case; nil for
// none and for a value that is no colour, which a board cannot draw.
func LineColour(raw *string) *string {
	if raw == nil {
		return nil
	}
	v := strings.TrimSpace(*raw)
	if !lineColourForm.MatchString(v) {
		return nil
	}
	v = "#" + strings.ToUpper(v)
	return &v
}

// TripOfJourney splits a journey id (feed:trip:YYYYMMDD) into its feed
// and trip; ok is false for an id of another form.
func TripOfJourney(id string) (feed, trip string, ok bool) {
	feed, rest, found := strings.Cut(id, ":")
	k := strings.LastIndexByte(rest, ':')
	if !found || feed == "" || k <= 0 {
		return "", "", false
	}
	return feed, rest[:k], true
}
