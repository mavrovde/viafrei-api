package roads

import (
	"regexp"
	"slices"
	"strings"
	"unicode/utf16"

	"github.com/mavrovde/viafrei-api/internal/domain/geo"
	"github.com/mavrovde/viafrei-api/internal/domain/now"
	"github.com/mavrovde/viafrei-api/internal/domain/translation"
)

// NoteOf is a message's note as the platform's road card shows and
// translates it: the publisher's description through the entry rule
// (cleanRoadEntryText); nil when nothing of it is content.
func NoteOf(description *string) *string { return CleanRoadEntryText(description, "") }

// NoteRowOf is the row of the platform's road card that shows a road
// event's note, as far as its translation step reads names from it
// (roadListing, then itemNames): the event's road; its stretch
// (roadSection); the direction its subtitle signs (the platform's rule,
// directionOf), none for a site folded across both directions; the street
// read near it when it names neither a stretch nor a road; and place, the
// page's own place (empty on a page of none). A junction is read only for
// the road operator's rows, whose items carry no note.
func NoteRowOf(e now.Event, placeText *string, place, street string, bothDirections bool) translation.Row {
	r := translation.Row{Place: place, Section: roadSection(e, placeText)}
	if e.Road != nil {
		r.Road = *e.Road
	}
	if !bothDirections {
		r.Direction = signedDirection(e.Subtitle)
	}
	if e.Road != nil {
		return r
	}
	return WithStreet(r, street)
}

// StreetAsk is the point of a road event the platform's road card asks the
// nearest street of (unnamedRoadPoints): one with no road and no publisher
// place words, located; nil else.
func StreetAsk(e now.Event, placeText *string) *geo.Point {
	if e.Road != nil || placeText != nil || e.Lat == nil || e.Lon == nil {
		return nil
	}
	return &geo.Point{Lat: *e.Lat, Lon: *e.Lon}
}

// WithStreet is a note row with the street read near its event: set only
// when the row names neither a stretch nor a road and the street is not
// blank, as NoteRowOf sets it.
func WithStreet(r translation.Row, street string) translation.Row {
	if r.Section == "" && r.Road == "" && strings.TrimFunc(street, isJSSpace) != "" {
		r.NearStreet = street
	}
	return r
}

// roadSection is where a road row is in the publisher's words: the stretch
// its title names, else its place words, else the ends of its located
// stretch that name a place, through the entry rule; empty when none.
func roadSection(e now.Event, placeText *string) string {
	if s := CleanRoadEntryText(now.TitlePartsOf(e.Road, now.EventTitle(e)).Section, ""); s != nil {
		return *s
	}
	if s := CleanRoadEntryText(placeText, ""); s != nil {
		return *s
	}
	return strings.Join(namedSectionEnds(e.ReferentFrom, e.ReferentTo), " – ")
}

// namedSectionEnds are the ends of a stretch's reference markers that name
// a place (two letters in a row), trimmed, each once; a network id is not
// one.
func namedSectionEnds(from, to *string) []string {
	var out []string
	for _, p := range []*string{from, to} {
		if p == nil {
			continue
		}
		t := jsTrim(*p)
		if twoLetters.MatchString(t) && !slices.Contains(out, t) {
			out = append(out, t)
		}
	}
	return out
}

var (
	twoLetters  = regexp.MustCompile(`\p{L}{2}`)
	signedArrow = regexp.MustCompile(js(`^(.+?)\s*-+>\s*(.+)$`))
)

// signedDirection is the direction a subtitle signs ("Nürnberg -> München"
// is "Nürnberg → München"); empty when it has no arrow or is longer than
// 100 characters.
func signedDirection(subtitle *string) string {
	if subtitle == nil {
		return ""
	}
	s := jsTrim(collapse(*subtitle))
	m := signedArrow.FindStringSubmatch(s)
	if m == nil || len(utf16.Encode([]rune(s))) > 100 {
		return ""
	}
	return m[1] + " → " + m[2]
}
