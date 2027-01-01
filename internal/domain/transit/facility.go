package transit

import (
	"cmp"
	"regexp"
	"slices"
	"strings"
	"time"

	"golang.org/x/text/collate"
	"golang.org/x/text/language"

	"github.com/mavrovde/viafrei-api/internal/domain/translation"
)

// Facility is a lift or escalator of a station and its reported state.
type Facility struct {
	ID string
	// Kind is elevator, escalator or other.
	Kind     string
	Position *string
	// PositionTranslation is Position in the message language asked; nil when
	// none is asked, or its source may not be translated or shown.
	PositionTranslation *translation.Result
	// Place is Position without the unit's own kind and number (UnitPlace);
	// nil when nothing is left, and for a source whose description is not
	// shown. PlaceTranslation is it in the message language
	// asked, set where it is not Position itself (PlaceIn).
	Place            *string
	PlaceTranslation *translation.Result
	// State is active, inactive or unknown: a state reported longer ago
	// than its family's freshness threshold is unknown, never the last
	// known word.
	State      string
	ObservedAt *time.Time
	Family     string
	// Listing is the family the unit's listing (its kind and position)
	// comes from when its state is another family's; "" when they are one.
	Listing string
	// EquipmentNo is DB's equipment number of the unit, as its source
	// lists it; nil when the source gives none.
	EquipmentNo *string
	// StateExplanation is the operator's explanation of the state ("not
	// monitored"), verbatim; nil when it gives none or one that repeats the
	// state.
	StateExplanation *string
	// StateExplanationTranslation is StateExplanation in the message language
	// asked; nil when there is none.
	StateExplanationTranslation *translation.Result
	// NameShared marks a unit another unit of the station shares its kind
	// and position with, so an answer names its number.
	NameShared bool
}

// PlaceIn is Place in the message language asked: Position's where the two are
// the same words, which are then translated once.
func (f *Facility) PlaceIn() *translation.Result {
	if f.Place != nil && *f.Place == deref(f.Position) {
		return f.PositionTranslation
	}
	return f.PlaceTranslation
}

// ListedBy is the family Position comes from.
func (f *Facility) ListedBy() string { return cmp.Or(f.Listing, f.Family) }

// ownKind is the word of a unit's own kind a description begins with ("Aufzug",
// "Personenaufzug", "PAufzug_").
var ownKind = regexp.MustCompile(`(?i)^(?:personen|lasten|p)?-?(?:aufzug|fahrstuhl|lift|fahrtreppe|rolltreppe)(?:[^\pL]|$)`)

// ownNumber is the unit's number behind that word ("Aufzug 04 zu Gleis 1"); a
// number that goes on ("1/2") is a track's.
var ownNumber = regexp.MustCompile(`^\d{1,4}(?:[^\d/\pL]|$)`)

// unitEdge are what separates the parts of a description.
const unitEdge = " \t,;:_-–"

// UnitPlace is where a unit is by its description: without the word of its own
// kind and its number in front, which an answer that names the kind would say
// twice ("Lift Aufzug 04 zu Gleis 1"). nil when nothing else is described.
func UnitPlace(description *string) *string {
	at := strings.TrimSpace(deref(description))
	if kind := ownKind.FindString(at); kind != "" {
		at = strings.Trim(at[len(kind):], unitEdge)
		if n := ownNumber.FindString(at); n != "" {
			at = strings.Trim(at[len(n):], unitEdge)
		}
	}
	if at == "" {
		return nil
	}
	return &at
}

// OnePerUnit keeps one row per DB equipment number, as today's check keeps
// them (dedupeByEquipment): the first, unless it is unknown and a later copy
// has a state; a row without a number is its own unit.
func OnePerUnit(fs []Facility) []Facility {
	at := map[string]int{}
	keep := make([]bool, len(fs))
	for i, f := range fs {
		if f.EquipmentNo == nil {
			keep[i] = true
			continue
		}
		j, seen := at[*f.EquipmentNo]
		if !seen || (fs[j].State == "unknown" && f.State != "unknown") {
			if seen {
				keep[j] = false
			}
			at[*f.EquipmentNo], keep[i] = i, true
		}
	}
	out := []Facility{}
	for i, f := range fs {
		if keep[i] {
			out = append(out, f)
		}
	}
	return out
}

// FacilityQuery asks for the facilities of a station: of one kind (empty:
// every kind), at most Limit.
type FacilityQuery struct {
	StationID string
	Kind      string
	Limit     int
}

// Facilities is a station's facilities shown and the count of every one of
// the asked kind by state.
type Facilities struct {
	Rows                      []Facility
	Active, Inactive, Unknown int
}

// facilityOrder lists out-of-service equipment first: a shorter list never
// hides a broken lift.
var facilityOrder = map[string]int{"inactive": 0, "unknown": 1, "active": 2}

// ListFacilities is the answer of q from a station's facilities, as the
// platform lists them: of the kind asked, out of service first, then
// unknown, then in service, then by position as German sorts it; the
// counts cover all of them, the rows at most q.Limit.
func ListFacilities(all []Facility, q FacilityQuery) Facilities {
	out := Facilities{Rows: []Facility{}}
	for _, f := range all {
		if q.Kind != "" && f.Kind != q.Kind {
			continue
		}
		switch f.State {
		case "active":
			out.Active++
		case "inactive":
			out.Inactive++
		default:
			f.State = "unknown"
			out.Unknown++
		}
		out.Rows = append(out.Rows, f)
	}
	shared := map[string]int{}
	for _, f := range out.Rows {
		shared[f.Kind+"\x00"+text(f.Position)]++
	}
	for i, f := range out.Rows {
		out.Rows[i].NameShared = shared[f.Kind+"\x00"+text(f.Position)] > 1
	}
	german := collate.New(language.German)
	slices.SortStableFunc(out.Rows, func(a, b Facility) int {
		return cmp.Or(cmp.Compare(facilityOrder[a.State], facilityOrder[b.State]), german.CompareString(text(a.Position), text(b.Position)))
	})
	if len(out.Rows) > q.Limit {
		out.Rows = out.Rows[:q.Limit]
	}
	return out
}

// facilityStopPrefix is the prefix of the stop ids whose station a facility
// read can know: the national timetable's (its timetable key 1), the one
// timetable whose stops DB files its lifts and escalators under (the
// store's station facility relation reads no other).
const facilityStopPrefix = "1:"

// FacilitiesKnowable reports whether a facility read can know the station
// of the stop id: false for a stop of any other timetable, whose read
// answers no facility.
func FacilitiesKnowable(stopID string) bool {
	return strings.HasPrefix(stopID, facilityStopPrefix)
}

// StopFacilities is a stop's station with every facility it has.
type StopFacilities struct {
	Station    Station
	Facilities []Facility
}
