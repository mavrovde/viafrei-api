// Package weather is the weather-risk context: the official weather
// warnings in force at a position, and the lamp that sums them up.
package weather

import (
	"errors"
	"slices"
	"time"

	"github.com/mavrovde/viafrei-api/internal/domain/geo"
	"github.com/mavrovde/viafrei-api/internal/domain/translation"
)

// Other is the hazard of a stored code the service cannot map (ENV-051).
const Other = "other"

// ErrLevel is the error of a stored warning level outside 1 to 4.
var ErrLevel = errors.New("weather: level outside 1 to 4")

// Hazard is what a warning warns of.
type Hazard string

// Hazards lists every hazard an answer can carry; every one but the last is
// a stored code the service maps one to one.
var Hazards = []Hazard{"thunderstorm", "wind", "rain", "snow", "ice", "fog", "heat", "frost", "uv", "flood", Other}

// MapHazard maps a stored hazard code.
func MapHazard(raw string) Hazard {
	if i := slices.Index(Hazards[:len(Hazards)-1], Hazard(raw)); i >= 0 {
		return Hazards[i]
	}
	return Other
}

// Level is the issuer's warning level, 1 (minor) to 4 (extreme), as issued
// (FR-WEATHER-002): the service never re-grades it.
type Level int

// The bounds of a level.
const (
	MinLevel Level = 1
	MaxLevel Level = 4
)

// NoticeLevel is the level of the issuer's advance notice (the DWD's
// Vorabinformation Unwetter, level 0): listed as the platform lists it,
// and no warning level, so the lamp does not light for it.
const NoticeLevel Level = 0

// CheckLevel refuses a stored level outside 0 to 4 rather than grading it.
func CheckLevel(raw int) (Level, error) {
	if raw < int(NoticeLevel) || raw > int(MaxLevel) {
		return 0, ErrLevel
	}
	return Level(raw), nil
}

// Warning is one official weather warning.
type Warning struct {
	ID        string
	Family    string
	Hazard    Hazard
	Level     Level
	LevelName string
	Issuer    string
	Headline  string
	// TextLanguage is the language of Headline, as issued.
	TextLanguage string
	From         time.Time
	// Until is nil when the warning is open-ended.
	Until    *time.Time
	AreaName string
	// CellID is the issuer's warning cell (the DWD warn cell id), Event the
	// issuer's event name and Identifier its message identifier, each as
	// issued; Published is when it was issued. Each is nil when not given.
	CellID, Event, Identifier *string
	Published                 *time.Time
	// Description and Instruction are the issuer's full text and advice,
	// in TextLanguage, as issued; Urgency and Certainty its CAP urgency and
	// certainty, as issued. Each is nil when not given.
	Description, Instruction, Urgency, Certainty *string
	// LevelSource says where Level came from, as stored: published (the
	// issuer's number) or derived_from_severity (the issuer gave no number;
	// the platform mapped its CAP severity word); nil when not stored.
	LevelSource *string
	// Unaltered is whether Description is, provably, the text the issuer
	// published (its hash taken when it was received still matches); false when there
	// is none.
	Unaltered bool
	// English is the issuer's own English text of the warning, its English
	// message for the same alert; nil when the issuer gave none or its
	// English source is not read.
	English *Text
	// The translations are of the German texts in the message language asked;
	// nil when none is asked, when English answers it, or when the source may
	// not be translated.
	EventTranslation, HeadlineTranslation, DescriptionTranslation, InstructionTranslation *translation.Result
}

// Text is a warning's wording in one more language, as issued, and the
// source family that carries it; each part is nil when not given.
type Text struct {
	Family                             string
	Headline, Description, Instruction *string
	// Unaltered is whether the text is, provably, the issuer's own (its
	// hash taken when it was received still matches).
	Unaltered bool
}

// Query asks for the warnings in force at a position, or starting within
// LookAhead.
type Query struct {
	At       geo.Point
	MinLevel Level
	// Hazards keeps the warnings of these hazards; empty keeps every
	// hazard. Other keeps the hazards that cannot be mapped.
	Hazards []Hazard
	// Limit is the most warnings one answer lists (weather.max_warnings).
	// Warnings come worst first, so the limit never hides the warning that
	// decides the lamp, and the lamp reads every warning in force.
	Limit int
	// LookAhead is how far ahead a warning starting later is listed beside
	// those in force (weather.lookahead), as the platform's weather check
	// lists the warnings of now and the next 24 hours: an upcoming warning
	// is safety information. The lamp reads only those in force.
	LookAhead time.Duration
}

// KnownHazards returns the mapped hazards the query keeps, and whether it
// keeps the hazards that cannot be mapped. No hazards keeps every hazard.
func (q Query) KnownHazards() ([]Hazard, bool) {
	if len(q.Hazards) == 0 {
		return slices.Clone(Hazards[:len(Hazards)-1]), true
	}
	known := []Hazard{}
	for _, h := range q.Hazards {
		if h != Other {
			known = append(known, h)
		}
	}
	return known, slices.Contains(q.Hazards, Other)
}

// Lamp sums up the warnings at a position.
type Lamp string

// The lamps.
const (
	LampGreen Lamp = "green"
	LampAmber Lamp = "amber"
	LampRed   Lamp = "red"
)

// RedLevel is the lowest level that makes the lamp red.
const RedLevel Level = 3

// LampOf is the weather lamp, the platform's warning lamp (its
// weather-warning signal and sight), in the order of the roads lamp. It reads the levels of every
// warning in force at the position, whatever the list's level floor and
// hazards keep, whether the answer is partial and whether a weather family
// read is missing or stale; first match from the top:
//
//   - red when a warning of level 3 or 4 is in force;
//   - amber for a warning of level 1 or 2, or, with no warning in force,
//     when the sight is limited: the answer is partial (a family the key
//     may not read was left out) or a family read has no data or stale
//     data, so "no warning" cannot be told from "not heard";
//   - green when no warning is in force and every family is fresh.
func LampOf(levels []Level, partial, stale bool) Lamp {
	worst := Level(0)
	for _, l := range levels {
		worst = max(worst, l)
	}
	if worst >= RedLevel {
		return LampRed
	}
	if worst >= MinLevel || partial || stale {
		return LampAmber
	}
	return LampGreen
}

// Scope is one snapshot of the warnings at a position.
type Scope struct {
	// Warnings are those the floor and the hazards keep, worst first; at
	// most the query's Limit.
	Warnings []Warning
	// HasMore is set when more than the query's Limit answer.
	HasMore bool
	// Levels are the levels of every warning in force at the position,
	// whatever the floor and the hazards keep: the lamp's.
	Levels []Level
	// NextChange is the earliest instant after the read at which a warning
	// placed at the position starts or ends, of any level and hazard: the
	// list or the lamp may change then with no new data. Nil when none
	// starts or ends.
	NextChange *time.Time
}
