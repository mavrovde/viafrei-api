package roads

import (
	"regexp"
	"slices"
	"strconv"
	"strings"
	"unicode/utf16"

	"github.com/mavrovde/viafrei-api/internal/domain/geo"
	"github.com/mavrovde/viafrei-api/internal/domain/now"
	"github.com/mavrovde/viafrei-api/internal/domain/translation"
)

// NoteOf is a message's note as the platform's road card shows and
// translates it: the publisher's description through the entry rule
// (cleanRoadEntryText), its raw codes as their terms (noteText); nil when
// nothing of it is content.
func NoteOf(description *string) *string { return noteText(description) }

// NoteLines is a message's note (NoteOf) in the publisher's lines: each line
// of text through the entry rule, those it empties left out. The lines say
// where the place ends (translation.MessagePlanOf), so they count only when
// together they are the note word for word; else the note is one line.
func NoteLines(text, note string) []string {
	var out []string
	for l := range strings.SplitSeq(text, "\n") {
		if n := noteText(&l); n != nil {
			out = append(out, *n)
		}
	}
	if strings.Join(out, " ") != note {
		return []string{note}
	}
	return out
}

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
	if s := noteText(now.TitlePartsOf(e.Road, now.EventTitle(e)).Section); s != nil {
		return *s
	}
	if s := noteText(placeText); s != nil {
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

// operatorEvent starts the id of a situation the road operator's read
// carries (its own messages and those it relays): its type is the
// operator's kind and its headline the title it publishes.
const operatorEvent = "autobahn:"

// SituationNotes are the rows of the platform's road card the situations'
// notes are shown on, in their order, and the point each asks the nearest
// street of (nil for none), on the page of place (empty for a page of
// none). A traffic message (one with a Note point) is read as the
// platform's road read reads its event: its type, title, road and point,
// the publisher's place words and the ends of its located stretch; the
// messages are folded into sites as the platform's road listing folds
// them (foldRoadSites), so a site told in both directions names no
// direction. The fold only names: every situation keeps its own row. Any
// other situation is read from its road, headline and subtitle.
func SituationNotes(items []Situation, place string) ([]translation.Row, []*geo.Point) {
	rows := make([]translation.Row, len(items))
	asks := make([]*geo.Point, len(items))
	var events []MessageEvent
	at := map[string]int{}
	for i, v := range items {
		if v.Note.At == nil && v.CityWork() {
			rows[i] = v.workRow(place)
			continue
		}
		if v.Note.At == nil {
			rows[i] = NoteRowOf(now.Event{Road: v.Road, What: v.Headline, Subtitle: v.Subtitle}, nil, place, "", false)
			continue
		}
		r := now.ReportRow{Source: v.Family, SourceID: v.ID, SourceKey: strconv.Itoa(i),
			EventType: v.Note.EventType, Subtitle: v.Subtitle, Road: v.Note.Road, ReferentFrom: v.Note.ReferentFrom, ReferentTo: v.Note.ReferentTo,
			Lon: &v.Note.At.Lon, Lat: &v.Note.At.Lat, Since: &v.From, Until: v.Until,
			JamRecord: v.Note.JamRecord, WorksText: v.Note.WorksText}
		if strings.HasPrefix(v.ID, operatorEvent) {
			r.Origin, r.Title = "autobahn", &v.Headline
		}
		e := MessageEvent{Event: now.EventOf(r), PlaceText: cleanWords(v.Note.PlaceWords), DetailText: cleanWords(v.Description)}
		at[e.Key] = i
		events = append(events, e)
	}
	for _, s := range foldRoadSites(events) {
		for _, e := range s.members {
			i := at[e.Key]
			rows[i] = NoteRowOf(e.Event, e.PlaceText, place, "", s.bothDirections)
			asks[i] = StreetAsk(e.Event, e.PlaceText)
		}
	}
	return rows, asks
}

// cityWorksEvent starts the id of a city's or a Land's open-data roadworks
// and of Hamburg's own (the store's cityWorksNear).
const cityWorksEvent = "roadworks:"

// NoteTranslated says whether a situation's description is translated: every
// one but the road operator's, whose description lines are shown as published.
// The platform's cards left the city roadworks German; a reader of another
// language needs their words as every other's.
func NoteTranslated(v Situation) bool { return v.Family != MotorwayFamily }

// CityWork reports whether the situation is a city's or a Land's open-data
// roadwork: its title is its publisher's, no kind of ours.
func (s *Situation) CityWork() bool { return strings.HasPrefix(s.ID, cityWorksEvent) }

// workRow is what names places in the words of a city roadwork on the page of
// place: its road and its publisher's place words.
func (s *Situation) workRow(place string) translation.Row {
	return translation.Row{Road: orEmpty(s.Road), Place: place, Section: orEmpty(s.PlaceText)}
}

// HeadlineRow is workRow, for the title of a city roadwork; false for any
// other situation, whose headline is no text of its publisher's to translate.
func (s *Situation) HeadlineRow(place string) (translation.Row, bool) {
	return s.workRow(place), s.CityWork() && s.Headline != "" && s.HeadlineBy == ""
}

// Origins are the authors the relay that carries the situation names by its
// publication (RelayedFrom); none when its family wrote it.
func (s *Situation) Origins() []string { return RelayedFrom(s.Family, s.OriginKey) }
