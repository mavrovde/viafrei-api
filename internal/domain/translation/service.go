package translation

// Kind is what a text is to the translation service.
type Kind string

// The kinds: a message's own text; one beside the messages; one that says only
// where; one that is no road message and tells no journey; days and hours
// alone; a service alert's headline.
const (
	KindMessage Kind = "message"
	KindBeside  Kind = "beside"
	KindPlace   Kind = "place"
	KindWords   Kind = "words"
	KindHours   Kind = "hours"
	KindAlert   Kind = "alert"
)

// KindOf is the kind of a message, read in the order it is planned in.
func KindOf(m Message) Kind {
	switch {
	case m.Place:
		return KindPlace
	case m.Hours:
		return KindHours
	case m.Plain:
		return KindAlert
	case m.Streets:
		return KindWords
	case m.Beside:
		return KindBeside
	}
	return KindMessage
}

// Asked is one text as the translation service is asked for it: cleaned, on
// one line, in its publisher's lines, with a second text under it; who wrote
// it, each of whom permits a translation; the names its row carries; and its
// point. AskStreet has the street nearest to the point named too.
type Asked struct {
	Text      string
	Lines     []string
	Under     string
	Kind      Kind
	Authors   []string
	Row       Row
	At        *Point
	AskStreet bool
}

// Told is the service's answer for one text: nil when nothing of it is
// translated (names and figures alone), and the ticket of a pending one; none
// when the service did not reach it.
type Told struct {
	*Result
	Ticket string
}
