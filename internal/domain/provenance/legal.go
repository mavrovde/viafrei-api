package provenance

import (
	"regexp"
	"strings"
	"time"
)

// Legal is what the database holds of a source's terms beside its credit
// (Family): each part as it is held, nil where it is not, never derived from
// the credit line.
type Legal struct {
	Family string
	// SourceName and PublisherName are what the source's own configuration
	// calls the source and its publisher.
	SourceName, PublisherName *string
	// TextURL is where the text of the licence itself can be read; nil when
	// there is none, whatever else the licence's link leads to. URLKind says what the licence's link
	// (Source.LicenceURL) leads to: licence_text, statute, source_terms,
	// provider_page or rights_class.
	TextURL, URLKind *string
	// ChangesNote is the statement that the data was changed.
	ChangesNote      *string
	NoRedistribution bool
	// CheckedOn is the day the terms were last read.
	CheckedOn *time.Time
	// Notes are the publisher's notes to be shown word for word, in every
	// language held.
	Notes []LegalNote
}

// LegalNote is a note in one language.
type LegalNote struct {
	Kind NoteKind
	Lang string
	Body string
}

// privatePerson is how the sources state that their publisher is a private
// person, whose name is not published.
const privatePerson = "Privatperson"

// privateSource is the neutral id of such a source: a number, no name.
var privateSource = regexp.MustCompile(`^afir_privat_laden_[0-9]+_(stat|dyn)$`)

// ByPrivatePerson reports whether the publisher of f is a private person: no
// list of sources names such a one, for its key may carry the name.
func (l Legal) ByPrivatePerson(f Family) bool {
	if privateSource.MatchString(f.Source.Family) {
		return true
	}
	if l.PublisherName != nil {
		return strings.TrimSpace(*l.PublisherName) == privatePerson
	}
	return strings.HasSuffix(strings.TrimSpace(f.Source.Publisher), privatePerson)
}

// fileSize is what a catalogue's working title adds about the file read, which
// is no part of a publisher's name: "(static, 24 495 720 B)".
var fileSize = regexp.MustCompile(`\s*\([^()]*\d\s?(?:B|kB|KB|MB|GB)\)`)

// PublicTitle is title without the size of the file it was read from.
func PublicTitle(title string) string { return fileSize.ReplaceAllString(title, "") }

// Dated is l with the date placeholder of its notes filled with the
// Europe/Berlin day the source was last read (readAt), as Filled fills an
// answer's. A dated note without a read is ErrUndated.
func (l Legal) Dated(readAt *time.Time) (Legal, error) {
	notes := make([]LegalNote, len(l.Notes))
	for i, n := range l.Notes {
		if strings.Contains(n.Body, DatePlaceholder) {
			if readAt == nil {
				return Legal{}, ErrUndated
			}
			n.Body = strings.ReplaceAll(n.Body, DatePlaceholder, readAt.In(berlin).Format(dayLayout(n.Lang)))
		}
		notes[i] = n
	}
	l.Notes = notes
	return l, nil
}
