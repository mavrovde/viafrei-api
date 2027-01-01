// Package roads is the road-conditions context: road situations (closures,
// roadworks, jams, hazards, restrictions) on a motorway or near a position,
// and the lamp that sums them up.
package roads

import (
	"errors"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/mavrovde/viafrei-api/internal/domain/ampel"
	"github.com/mavrovde/viafrei-api/internal/domain/geo"
	"github.com/mavrovde/viafrei-api/internal/domain/provenance"
	"github.com/mavrovde/viafrei-api/internal/domain/translation"
)

// Other is the value of every open enumeration for a stored code the service
// cannot map (ENV-051): a raw storage code never reaches an answer.
const Other = "other"

// ErrUnknownRoad means no road with the asked reference is held.
var ErrUnknownRoad = errors.New("roads: no such road")

// ErrNoRegister means the register of motorways is not loaded, so whether a
// road exists cannot be told.
var ErrNoRegister = errors.New("roads: the register of motorways is not loaded")

// ErrUnknownSituation means no situation with the asked id is held.
var ErrUnknownSituation = errors.New("roads: no such situation")

// ErrRoadReference is the error of a road reference that cannot be read.
var ErrRoadReference = errors.New("roads: not a road reference")

// Kind is what a situation is.
type Kind string

// The known kinds.
const (
	KindClosure     Kind = "closure"
	KindRoadworks   Kind = "roadworks"
	KindJam         Kind = "jam"
	KindAccident    Kind = "accident"
	KindHazard      Kind = "hazard"
	KindRestriction Kind = "restriction"
	KindWeather     Kind = "weather"
	// KindRecommendation is a strategy its source switched: the publisher's
	// recommendation of a route, which restricts nobody.
	KindRecommendation Kind = "recommendation"
	KindOther          Kind = Other
)

// Kinds lists every kind an answer can carry; every one but the last is a
// stored code the service maps one to one.
var Kinds = []Kind{KindClosure, KindRoadworks, KindJam, KindAccident, KindHazard, KindRestriction, KindWeather, KindRecommendation, KindOther}

// MapKind maps a stored kind code.
func MapKind(raw string) Kind { return mapCode(raw, Kinds[:len(Kinds)-1], KindOther) }

// Severity is the effect of a situation on traffic, ordered from info to
// road_closed. A stored code the service cannot map is other, which has no
// place in the order.
type Severity string

// The known severities, in ascending order.
const (
	SeverityInfo       Severity = "info"
	SeverityMinor      Severity = "minor"
	SeverityLaneClosed Severity = "lane_closed"
	SeverityMajor      Severity = "major"
	SeverityRoadClosed Severity = "road_closed"
	SeverityOther      Severity = Other
)

// Severities lists every severity an answer can carry; the first five in
// ascending order.
var Severities = []Severity{SeverityInfo, SeverityMinor, SeverityLaneClosed, SeverityMajor, SeverityRoadClosed, SeverityOther}

// Ordered returns the five ordered severities, lowest first.
func Ordered() []Severity { return slices.Clone(Severities[:5]) }

// MapSeverity maps a stored severity code.
func MapSeverity(raw string) Severity { return mapCode(raw, Severities[:5], SeverityOther) }

// Rank is the place of a severity in the order, from 1 (info) to 5
// (road_closed); other has the rank 0.
func (s Severity) Rank() int { return slices.Index(Severities[:5], s) + 1 }

// Floor is the lowest rank a min_severity filter keeps: info keeps every
// situation, including one whose severity cannot be graded; any higher
// minimum keeps only the graded situations at or above it.
func (s Severity) Floor() int {
	if s == SeverityInfo {
		return 0
	}
	return s.Rank()
}

// Direction is the carriageway a situation affects.
type Direction string

// The known directions.
const (
	DirectionNorth   Direction = "north"
	DirectionEast    Direction = "east"
	DirectionSouth   Direction = "south"
	DirectionWest    Direction = "west"
	DirectionBoth    Direction = "both"
	DirectionUnknown Direction = "unknown"
)

// Directions lists every direction an answer can carry.
var Directions = []Direction{DirectionNorth, DirectionEast, DirectionSouth, DirectionWest, DirectionBoth, DirectionUnknown}

// Compass lists the four directions of travel a filter can ask for.
func Compass() []Direction { return slices.Clone(Directions[:4]) }

// MapDirection maps a stored direction code; a code the service cannot map
// is unknown, since a direction is a closed enumeration.
func MapDirection(raw string) Direction { return mapCode(raw, Directions[:5], DirectionUnknown) }

// Class is the class of the road a situation is on.
type Class string

// The known road classes.
const (
	ClassMotorway Class = "motorway"
	ClassFederal  Class = "federal"
	ClassState    Class = "state"
	ClassUrban    Class = "urban"
	ClassOther    Class = Other
)

// Classes lists every road class an answer can carry.
var Classes = []Class{ClassMotorway, ClassFederal, ClassState, ClassUrban, ClassOther}

// MapClass maps a stored road class code.
func MapClass(raw string) Class { return mapCode(raw, Classes[:4], ClassOther) }

func mapCode[T ~string](raw string, known []T, other T) T {
	if i := slices.Index(known, T(raw)); i >= 0 {
		return known[i]
	}
	return other
}

// roadReference is a national road designation (CONV-011): a motorway (A)
// or federal road (B) letter, an optional space, one to four digits.
var roadReference = regexp.MustCompile(`^[AaBb] ?[0-9]{1,4}$`)

// ParseRoad reads a road reference case-insensitively, with an optional
// space after the letter, and returns its canonical form (A8, B27).
func ParseRoad(s string) (string, error) {
	if !roadReference.MatchString(s) {
		return "", ErrRoadReference
	}
	return Canonical(s), nil
}

// anyRoadReference is roadReference widened to the Land roads: a
// Landesstraße (L) or Staatsstraße (S), one to four digits, as the
// platform's roadworks-ahead answer admits them. A Kreisstraße (K) is no
// reference: its number repeats in every Kreis.
var anyRoadReference = regexp.MustCompile(`^[AaBbLlSs] ?[0-9]{1,4}$`)

// ParseAnyRoad is ParseRoad for a road of any class the conditions answer:
// a motorway, a federal road, a Landesstraße or a Staatsstraße.
func ParseAnyRoad(s string) (string, error) {
	if !anyRoadReference.MatchString(s) {
		return "", ErrRoadReference
	}
	return Canonical(s), nil
}

// ClassOf is the class a canonical road reference names by its letter: A
// a motorway, B a federal road, L and S a state road; any other letter is
// other.
func ClassOf(ref string) Class {
	switch {
	case strings.HasPrefix(ref, "A"):
		return ClassMotorway
	case strings.HasPrefix(ref, "B"):
		return ClassFederal
	case strings.HasPrefix(ref, "L"), strings.HasPrefix(ref, "S"):
		return ClassState
	}
	return ClassOther
}

// Canonical writes a road reference without spaces, in upper case and
// without leading zeros in its number (CONV-011: a08 and A 8 are A8). A
// stored reference is shown in this form too.
func Canonical(s string) string {
	s = strings.ToUpper(strings.ReplaceAll(s, " ", ""))
	if s == "" {
		return s
	}
	number := strings.TrimLeft(s[1:], "0")
	if number == "" && len(s) > 1 {
		number = "0"
	}
	return s[:1] + number
}

// Road is a road the service holds.
type Road struct {
	// Ref is the canonical reference (A8).
	Ref   string
	Class Class
	// LengthKm is the road's length; nil when it is not known.
	LengthKm *float64
	// States are the ISO 3166-2 codes of the states the road crosses.
	States []string
}

// ClosureScope is what a closure closes, where its publisher says.
type ClosureScope string

// The closure scopes: a junction's entry or exit, or the carriageway.
const (
	ClosureRamp        ClosureScope = "ramp"
	ClosureCarriageway ClosureScope = "carriageway"
)

// Situation is one thing that affects travel on a road.
type Situation struct {
	// ClosureScope is, for a closure whose publisher says, whether it
	// closes a junction's entry or exit or the carriageway; empty else.
	ClosureScope ClosureScope
	// OriginKey is the publisher's own key of the record (an Autobahn
	// item's identifier, a traffic message's publication id); empty when
	// none is held.
	OriginKey string
	// State is the two-digit key of the Land the platform placed the
	// situation in; nil when it placed it in none.
	State *string
	// Near is the municipality whose centre is nearest to Location; nil for a
	// situation without a point or on a stretch between junctions (Place), with
	// none in reach, and for a key that may not read the municipalities.
	Near *NearMunicipality
	// EventKey is the platform's own key of the situation's event, stable
	// across ticks: its source, the source record and the publisher's key
	// (source:sourceId#sourceKey), as the platform keys the events of its
	// road reads; nil for a situation of no such record (a city's
	// roadworks) or without the publisher's key.
	EventKey *string
	ID       string
	Family   string
	// AlsoFrom are the other families that state this same situation, each
	// credited beside Family: a city's work a road administration publishes
	// too, or a planned work two lists of the motorways hold, is listed once.
	// Empty for a situation one family states.
	AlsoFrom []string
	// PlaceText is a city roadwork's place in its publisher's words
	// (WorksPlace); nil for any other situation and where none is published.
	PlaceText *string
	// Works are a city roadwork's parties whose names are on the reviewed
	// list, and WorksUnlisted how many names it gives that are not
	// (WorksParties).
	Works         []WorksParty
	WorksUnlisted int
	// WorkFacts are what a city roadwork's publisher states of it (StateWork); nil
	// for none and for any other situation.
	WorkFacts *WorkFacts
	// Sections are the sections of a city roadwork its publisher states in
	// several rows of the same words, this one's own among them, nearest
	// first (AddSection): what differs between them. Nil for a work of one
	// row and for any other situation.
	Sections  []Situation
	Kind      Kind
	Severity  Severity
	Road      *string
	Class     Class
	Direction Direction
	// Towards is the signed destination of the carriageway, as published
	// (the road operator's from its subtitle, OperatorTowards).
	Towards  *string
	Location *geo.Point
	// ByCode is true when Location is the point of a location
	// code (TMC).
	ByCode bool
	From   time.Time
	// StartUnknown is true when the publisher announces the situation and
	// states no start ahead that can be read: it is not in force, and From is
	// the instant it was seen or the past start it states.
	StartUnknown bool
	// Until is nil when the situation is open-ended.
	Until       *time.Time
	LanesClosed *int
	LanesTotal  *int
	DelayMin    *int
	LengthM     *int
	// Headline is the publisher's, or ViaFrei's own word for a traffic
	// message's kind (WordHeadline); empty when neither may be stated.
	Headline string
	// TitleTranslation is a city roadwork's title in the message language
	// asked; nil for any other headline, and as Translation is.
	TitleTranslation *translation.Result
	// HeadlineBy is HeadlineByViaFrei for a headline of ViaFrei's own; empty
	// for the publisher's or none.
	HeadlineBy string
	// HeadlineIn is a headline of ViaFrei's own in the language asked; nil
	// when that is German or one the table does not hold.
	HeadlineIn  *HeadlineIn
	Description *string
	// WordsPhase is the phase of the works Description is of; nil when that is
	// the whole works, From to Until.
	WordsPhase *WordsPhase
	// TextLanguage is the language of Headline and Description.
	TextLanguage string
	// Subtitle is the publisher's second line (on Autobahn GmbH messages
	// the carriageway's direction), in TextLanguage; nil when not published.
	Subtitle *string
	// Blocked is whether the publisher states the carriageway is blocked;
	// false when it does not say.
	Blocked   bool
	UpdatedAt time.Time
	// AtKm is the situation's position along its road in kilometres, one
	// decimal, projected onto the road's line; nil where it cannot be
	// placed on the road.
	AtKm *float64
	// DistanceM is the distance from an asked position; nil when the
	// question asked for none.
	DistanceM *int
	// JamEnd is, for a jam, where it ends as its description words it
	// (JamEndOf); nil for any other kind or when no line says it.
	JamEnd *JamEnd
	// Place is where it lies on its motorway's junction register
	// (PlaceSituation); not placed when it lies on none.
	Place Placement
	// Translation is Description in the message language asked; nil when
	// none is asked, the language is German, or the message may not be
	// translated.
	Translation *translation.Result
	// AutobahnList is, for a situation of the Autobahn GmbH, the list it
	// published the item in (warning, roadworks, closure,
	// closure_entry_exit), whatever kind the situation is shown as: a
	// warning the publisher marks blocked is a road_closed warning, not an
	// item of the closure list. Nil for any other publisher.
	AutobahnList *string
	// Note is what the platform's road card reads of a traffic message
	// to name the places of its note (SituationNotes); empty for any
	// other situation.
	Note SituationNote
}

// WordsPhase is the phase of the works a message's words are of: a message may
// tell a work in phases, each with its own times, and its words are those of
// the phase in force, else of the next, else of the last that ended. From and
// Until are nil when the publisher states none.
type WordsPhase struct {
	From, Until *time.Time
	State       string
}

// The states of a WordsPhase at the instant it is asked for.
const (
	PhaseInForce  = "in_force"
	PhaseNotBegun = "not_begun"
	PhaseEnded    = "ended"
)

// SituationNote is what a traffic message holds beyond its situation for
// the row its note is shown on: its type, road and point as the
// platform's road read reads them (the type stated, on the road
// operator's rows its kind; the road as published; the centre of its
// location), the publisher's words for where it is, and the ends of its
// located stretch; and, for a message of the type abnormalTraffic, whether
// it is a queue in force (JamRecord) and whether its words speak of works
// (WorksText), by which the platform reads it as a jam, works or a
// restriction (now.EventOf); and WorksKind, the kind of works that stands
// under the name in the situation's description, when it holds both.
type SituationNote struct {
	EventType, Road, PlaceWords, ReferentFrom, ReferentTo *string
	WorksKind                                             *string
	At                                                    *geo.Point
	JamRecord, WorksText                                  *bool
}

// Lamp sums up the situations of a road or an area: the platform's motorway
// Ampel, whose yellow is amber here.
type Lamp string

// The lamps.
const (
	LampGreen Lamp = Lamp(ampel.LampGreen)
	LampAmber Lamp = Lamp(ampel.LampAmber)
	LampRed   Lamp = Lamp(ampel.LampRed)
)

// Lamps lists every lamp an answer can carry.
var Lamps = []Lamp{LampGreen, LampAmber, LampRed}

// Record is how the lamp reads a situation's record.
type Record string

// The records.
const (
	// RecordOperatorEvent is the motorway operator's own event record, read
	// by its kind, its scope, its traffic type and its words.
	RecordOperatorEvent Record = "operator_event"
	// RecordTrafficMessage is any other traffic message, read by its kind
	// and its words.
	RecordTrafficMessage Record = "traffic_message"
	// RecordBridgeState is a bridge's state record, read by its state text
	// (the description) alone.
	RecordBridgeState Record = "bridge_state"
)

// MapRecord maps a stored record code; a code the service cannot map is a
// traffic message, the reading that needs no field of the others.
func MapRecord(raw string) Record {
	return mapCode(raw, []Record{RecordOperatorEvent, RecordBridgeState}, RecordTrafficMessage)
}

// Message is what the lamp reads of one situation in the question's scope.
type Message struct {
	Record   Record
	Kind     Kind
	Headline string
	// Subtitle is an operator event's subtitle; nil for any other record.
	Subtitle *string
	// Description is the publisher's description, its lines joined with one
	// newline; a bridge state's state text.
	Description *string
	// PlaceText is a traffic message's place words; nil for any other
	// record.
	PlaceText *string
	// Blocked is true when the publisher marks an operator event blocked.
	Blocked bool
	// TrafficType is an operator event's abnormal traffic type; nil when it
	// carries none.
	TrafficType *string
	// DelayS is the published delay in seconds; DelayMin the same in whole
	// minutes. Both nil when none is published.
	DelayS   *int
	DelayMin *int
}

// delay is the delay the lamp reads, in seconds: the published seconds,
// else the published minutes; nil when none is published.
func (m Message) delay() *float64 {
	var d float64
	switch {
	case m.DelayS != nil:
		d = float64(*m.DelayS)
	case m.DelayMin != nil:
		d = float64(*m.DelayMin) * 60
	default:
		return nil
	}
	return &d
}

// lines splits a description into its lines; nil for none.
func lines(s *string) []*string {
	if s == nil {
		return nil
	}
	parts := strings.Split(*s, "\n")
	out := make([]*string, len(parts))
	for i := range parts {
		out[i] = &parts[i]
	}
	return out
}

// Signal is the platform's signal of the situation, read as the platform
// reads its record: an operator event as the operator's row (its kind, its
// location line or subtitle, its traffic type, its words), a bridge state by
// its state text, any other message as a traffic message (its kind, its
// headline, place words and description, its delay). False: the record
// gives no signal (a bridge state that states nothing, a recommendation).
func (m Message) Signal() (ampel.Signal, bool) {
	switch m.Record {
	case RecordOperatorEvent:
		return ampel.OperatorEventSignal(ampel.OperatorEvent{
			Kind: string(m.Kind), TrafficType: m.TrafficType, DelayS: m.delay(),
			Title: &m.Headline, Subtitle: m.Subtitle, Description: lines(m.Description), Blocked: m.Blocked,
		}), true
	case RecordBridgeState:
		return ampel.BridgeSignal(ampel.BridgeStateOf(m.Description))
	}
	if m.Kind == KindRecommendation {
		return ampel.Signal{}, false
	}
	return ampel.MessageSignal(ampel.Message{
		Kind: string(m.Kind), What: m.Headline, PlaceText: m.PlaceText, DetailText: m.Description, DelayS: m.delay(),
	}), true
}

// Reason says why the lamp has its colour: the key of the lamp's first
// reason (reasonKeyOf), a jam split by its colour. Open enumeration.
type Reason string

// The reasons.
const (
	// ReasonRoadClosed: a closure of the carriageway (red).
	ReasonRoadClosed Reason = "road_closed"
	// ReasonRampClosed: an entry, an exit or a junction's link closed
	// (amber).
	ReasonRampClosed Reason = "ramp_closed"
	// ReasonSafety: a safety message by its words, on any kind: a wrong-way
	// driver, an object, a person or an animal on the road, an accident
	// with a closure of the road (red).
	ReasonSafety Reason = "safety"
	// ReasonBridgeClosed: a bridge closed by its state record (red). A
	// bridge that is only restricted (a wind warning, a limit) is a warning.
	ReasonBridgeClosed Reason = "bridge_closed"
	// ReasonLongJam: a jam with a delay of 30 minutes or more (red).
	ReasonLongJam Reason = "long_jam"
	// ReasonJam: a shorter jam, or one with no delay (amber).
	ReasonJam Reason = "jam"
	// ReasonWeatherWarning: an official weather warning in force on the road
	// or within the radius: red from level 3, amber at levels 1 and 2.
	ReasonWeatherWarning Reason = "weather_warning"
	// ReasonSlippery: slippery road from the road weather (amber). The read
	// contract holds no road-weather forecast, so it is never given today.
	ReasonSlippery Reason = "slippery"
	// ReasonWarning: any other message of the publisher, including an
	// accident with no closure of the road and a restricted bridge (amber).
	ReasonWarning Reason = "warning"
	// ReasonNarrowing: roadworks or a lane restriction on the carriageway
	// (amber); works on a ramp give no colour.
	ReasonNarrowing Reason = "narrowing"
	// ReasonLimitedSight: a group the lamp reads is stale or missing (amber):
	// a roads family stale or without data, a roads family the key may not
	// read, the weather warnings unread or their source not current, or a
	// state in scope whose traffic messages no current source covers.
	ReasonLimitedSight Reason = "limited_sight"
)

// Reasons lists every reason in the platform's order of the signals
// (closures, safety, bridges, jams, weather warnings, slippery road, other
// warnings, roadworks), the red one of a kind before its amber one, and the
// limited sight last. The lamp's reason is its first reason: a red one
// before any amber one, in this order inside each colour.
var Reasons = []Reason{ReasonRoadClosed, ReasonRampClosed, ReasonSafety, ReasonBridgeClosed, ReasonLongJam, ReasonJam,
	ReasonWeatherWarning, ReasonSlippery, ReasonWarning, ReasonNarrowing, ReasonLimitedSight}

// reasonOfKey names a reason by its key; a jam is named by its colour.
var reasonOfKey = map[ampel.ReasonKey]Reason{
	ampel.ReasonKey(ampel.SignalClosure): ReasonRoadClosed, ampel.KeyRampClosure: ReasonRampClosed,
	ampel.ReasonKey(ampel.SignalSafety): ReasonSafety, ampel.ReasonKey(ampel.SignalBridgeWind): ReasonBridgeClosed,
	ampel.ReasonKey(ampel.SignalWeather): ReasonWeatherWarning, ampel.ReasonKey(ampel.SignalSlippery): ReasonSlippery,
	ampel.ReasonKey(ampel.SignalWarning): ReasonWarning, ampel.ReasonKey(ampel.SignalRoadworks): ReasonNarrowing,
	ampel.KeySight: ReasonLimitedSight,
}

// ReasonOf names one reason of the lamp.
func ReasonOf(r ampel.Reason) Reason {
	if r.Signal != nil && r.Signal.Kind == ampel.SignalJam {
		if r.Lamp == ampel.LampRed {
			return ReasonLongJam
		}
		return ReasonJam
	}
	return reasonOfKey[ampel.ReasonKeyOf(r)]
}

// GroupRoads is the sight of one roads family: the service judges the
// situations it answers by the freshness of the family that publishes them.
const GroupRoads = "roads"

// SourceSight is a family's sight from its freshness: missing when it has
// published no data, stale when its data is older than its threshold, fresh
// otherwise.
func SourceSight(f provenance.Freshness) ampel.Sight {
	if f.DataAsOf == nil {
		return ampel.SightMissing
	}
	if f.Stale {
		return ampel.SightStale
	}
	return ampel.SightFresh
}

// LampOf is the lamp rule (FR-ROAD-004), the platform's motorway Ampel as
// its tool judges it (toolAmpel): the signal of every situation in the
// question's scope (the road and direction, or the radius), whatever the
// list's filters keep, and of every weather warning in force there
// (levels), ordered as the platform orders them, judged with the sight of
// every group read (ampelOf): red when a signal gives red; amber when a
// signal gives amber or a group's sight is limited; green otherwise, which
// is never a guarantee that the road is free. The reason names the first of
// the lamp's reasons; nil for green.
func LampOf(messages []Message, levels []int, sight []ampel.SightEntry) (Lamp, *Reason) {
	a := AccountOf(messages, levels, sight)
	return a.Lamp, a.Reason
}

// ReasonCount is one reason of a lamp, the colour it gives and how many
// signals or groups of limited sight give it.
type ReasonCount struct {
	Reason Reason
	Lamp   Lamp
	Count  int
}

// Account is a lamp with everything it rests on: its first reason (nil for
// green), every reason in the lamp's order (red before amber, the order of
// Reasons inside a colour) with its count, and the sight of every group
// read, as given.
type Account struct {
	Lamp    Lamp
	Reason  *Reason
	Reasons []ReasonCount
	Sight   []ampel.SightEntry
}

// AccountOf is LampOf with every reason and the sight it judged.
func AccountOf(messages []Message, levels []int, sight []ampel.SightEntry) Account {
	signals := make([]ampel.Signal, 0, len(messages)+len(levels))
	for _, m := range messages {
		if s, ok := m.Signal(); ok {
			signals = append(signals, s)
		}
	}
	for _, l := range levels {
		signals = append(signals, ampel.Signal{Kind: ampel.SignalWeather, Level: l})
	}
	ampel.SortSignals(signals)
	a := ampel.Of(signals, sight)
	out := Account{Lamp: Lamp(a.Lamp), Sight: slices.Clone(sight)}
	for _, r := range a.Reasons {
		name := ReasonOf(r)
		if i := slices.IndexFunc(out.Reasons, func(c ReasonCount) bool { return c.Reason == name }); i >= 0 {
			out.Reasons[i].Count++
			continue
		}
		out.Reasons = append(out.Reasons, ReasonCount{Reason: name, Lamp: Lamp(r.Lamp), Count: 1})
	}
	if len(out.Reasons) > 0 {
		first := out.Reasons[0].Reason
		out.Reason = &first
	}
	return out
}

// Families are the source families a conditions question reads: the roads
// families of its situations and the weather families of its warnings.
type Families struct {
	Roads   []string
	Weather []string
	// MotorwayPlans are the motorway planning families: in a Land's list of
	// what starts and in a place's over a window ahead, a row of theirs is a
	// works whatever its record type, as the platform's week of a Land reads
	// the motorway plans (viafrei-api#382, #599). Empty elsewhere.
	MotorwayPlans []string
}

// Warning is an official weather warning in force in a question's scope, as
// the lamp reads it.
type Warning struct {
	Family string
	Level  int
}

// Page is the answer of one conditions read, from one snapshot: a page of
// situations and what the lamp reads over the whole scope.
type Page struct {
	Items   []Situation
	HasMore bool
	// Counts are, by family, how many situations the list's filters keep,
	// before the limit (the platform's counts per publisher); a family
	// with none is absent.
	Counts map[string]int
	// Messages is the lamp's view of every situation in the scope, whatever
	// the list's filters keep.
	Messages []Message
	// Warnings are the weather warnings in force in the scope; nil when no
	// weather family was read.
	Warnings []Warning
	// Sources are the freshness of every family read.
	Sources []provenance.Family
	// Elsewhere are, for a Land, by road (its reference without spaces), how
	// many situations the list's filters keep in the other Länder (or in no
	// Land) on each road the Land's own situations are on; nil for any other
	// scope, empty when none.
	Elsewhere map[string]int
	// Motorways are, for a Land, every motorway with an Autobahn GmbH
	// situation in force in it, with those situations by kind, in road
	// order, whatever the list's filters keep; nil for any other scope.
	Motorways []MotorwayCount
	// States are the codes of the states in scope, each once: the states of
	// the road's junctions, or of the junctions within the radius, else of
	// the junction nearest the position.
	States []string
	// Coverage is, by state in scope, the roads families that cover its
	// traffic messages; only the families read are named.
	Coverage map[string]ampel.Coverage
	// Confirmations are the newest confirmation of every family read that
	// has a freshness row, by family (its instant nil when it was never
	// confirmed); a family without one is absent.
	Confirmations map[string]ampel.Confirmation
	// NextChange is the earliest instant after the read at which a
	// situation or a warning of the scope starts or ends (its valid_from or
	// valid_to), whatever the list's filters keep; nil when none does.
	NextChange *time.Time
	// Covering are, for an unregistered road, the roads families read that
	// hold a situation on a road of its class, in name order (empty when
	// none does); nil for a road the register holds.
	Covering []string
	// Placed are the families that placed the scope's situations in their
	// Land (contract.traffic_event's placement_source_ref), read only for
	// a Land's answer; the platform credits them on its Land form.
	Placed []string
	// ReadAt is when a kept read (#365) read the page, off the request
	// path; zero for a page read for the request.
	ReadAt time.Time
}

// ChangesAt is the earliest instant after now at which the answer read in p
// changes with the clock alone: a situation or a warning of the scope
// starting or ending (NextChange), a family read turning stale (the first
// whole second past its threshold, as Assess counts it), or a family's
// confirmation lapsing (ampel.LapsesAt), or a family's Stand turning
// possibly out of date (Stamp.LapsesAt). Nil when nothing in it changes
// with the clock; until then, only a new version of a family read, of its
// confirmation or of the lamp's reference rows changes it.
func (p Page) ChangesAt(now time.Time) *time.Time {
	var out *time.Time
	consider := func(t *time.Time) {
		if t != nil && t.After(now) && (out == nil || t.Before(*out)) {
			out = t
		}
	}
	consider(p.NextChange)
	for _, f := range p.Sources {
		if t, ok := f.TurnsStale(); ok {
			consider(&t)
		}
	}
	for _, c := range p.Confirmations {
		consider(ampel.LapsesAt(&c))
	}
	// A source's Stand turning possibly out of date (Stamp.LapsesAt).
	for _, s := range Stamps(p.Sources, p.Confirmations) {
		consider(s.LapsesAt())
	}
	return out
}

// Filter narrows the situations a question reads.
type Filter struct {
	// Kinds keeps the situations of these kinds; empty keeps every kind.
	// KindOther keeps the situations whose kind cannot be mapped.
	Kinds []Kind
	// MinSeverity keeps the situations at or above it (see Severity.Floor).
	MinSeverity Severity
	// From and Until bound the window a situation's validity must overlap;
	// a zero bound is the instant of the read, so a zero window keeps the
	// situations in force then.
	From, Until time.Time
	// Horizon, when set, is how far the window reaches from the instant it
	// was asked (horizon_days): From is that instant and Until Horizon
	// after it. A kept read (#365) moves the window to its own read.
	Horizon time.Duration
	// Ahead marks a question over the days ahead (horizon_days, or from and
	// to): what is planned is told as such in it. It reads what every other
	// question reads. A watch's window is not one.
	Ahead bool
	// Listed, when not nil, are the only kinds the question lists at all,
	// whatever Kinds asks: the conditions near a position list what the
	// platform's road status lists there (AreaKinds), never its warnings.
	Listed []Kind
}

// AreaKinds are the kinds the platform's road status lists around a
// position: the closures, the roadworks and lane restrictions, and the jams;
// a hazard, an accident or a weather report it reads for its lamp only. The
// recommendations of a source of strategies are listed too, as such.
var AreaKinds = []Kind{KindClosure, KindRoadworks, KindJam, KindRestriction, KindRecommendation}

// Window is the window of the filter at now: its bounds, a zero one now.
func (f Filter) Window(now time.Time) (start, end time.Time) {
	start, end = f.From, f.Until
	if start.IsZero() {
		start = now
	}
	if end.IsZero() {
		end = now
	}
	return start, end
}

// KnownKinds returns the mapped kinds a filter keeps, and whether it keeps
// the kinds that cannot be mapped. No kinds keeps every kind: every mapped
// one and the unmapped ones.
//
// Listed narrows both: only its kinds are kept, and never an unmapped one.
func (f Filter) KnownKinds() ([]Kind, bool) {
	known, other := split(f.Kinds, Kinds)
	if f.Listed == nil {
		return known, other
	}
	return slices.DeleteFunc(known, func(k Kind) bool { return !slices.Contains(f.Listed, k) }), false
}

// ClosingWorks is whether the filter keeps a city's work that closes its road
// among the roadworks. Its kind is closure, and a list of closures and
// roadworks tells it once, as one; but over a window ahead the question is the
// planned works, and the works that close a road are the first of them
// (viafrei-api#599). Situations in force keep the kind alone.
func (f Filter) ClosingWorks() bool {
	return f.Ahead && slices.Contains(f.Kinds, KindRoadworks) && !slices.Contains(f.Kinds, KindClosure)
}

// split separates the mapped values of a filter list from its other, the
// last value of every. An empty list keeps everything.
func split[T comparable](list, every []T) ([]T, bool) {
	other := every[len(every)-1]
	if len(list) == 0 {
		return slices.Clone(every[:len(every)-1]), true
	}
	known := []T{}
	for _, v := range list {
		if v != other {
			known = append(known, v)
		}
	}
	return known, slices.Contains(list, other)
}

// CorridorQuery asks for the situations on one road.
type CorridorQuery struct {
	Road string
	// Unregistered asks for a road the road register does not hold (a
	// federal or Land road, or a motorway it lacks): its situations are those
	// whose reference names it, none placed along a line, and the page names
	// the families read that hold a situation on a road of Class.
	Unregistered bool
	// Class is the class of an unregistered road (ClassOf).
	Class Class
	// AnyMotorway reads a motorway the register lacks as an unregistered
	// road rather than refusing it: a watch takes any valid road number, as
	// the platform's watch does, and reports what names the road.
	AnyMotorway bool
	// SituationsOnly reads the situations and their scope alone, without
	// the platform's motorway answer and road status: a watch reports the
	// situations only and states neither, so it does not read them.
	SituationsOnly bool
	// Direction keeps the situations on this carriageway, on both, and
	// those whose direction is unknown; DirectionBoth keeps every one.
	Direction Direction
	// Stretch, when set, keeps the situations inside the stretch between
	// two of a registered motorway's exits (StretchOf), and reads the lamp's
	// messages, weather warnings and Länder there.
	Stretch *StretchQuery
	Filter
	Limit int
	// Offset skips this many situations of the order: the page a cursor names.
	Offset int
}

// AreaQuery asks for the situations near a position.
type AreaQuery struct {
	At      geo.Point
	RadiusM int
	// Place is the name of the place whose page asks, which the notes'
	// translations name as the platform's road card on that page does
	// (SituationNotes); empty for a page of none.
	Place string
	// State, when set, asks for the situations of one Land (its two-digit
	// code) instead of the radius of At: a situation is in the Land of the
	// nearest Gemeinde to its point, the platform's Land rule; de asks for
	// every situation of the country.
	State string
	// Classes keeps the situations on roads of these classes; empty keeps
	// every class.
	Classes []Class
	// SectionsM is how far apart, in metres, two rows of one city roadwork
	// may lie and be told once, as sections of it (Situation.Sections); 0
	// tells every row on its own. The Land form reads no city roadworks.
	SectionsM int
	Filter
	Limit int
	// Offset is how many situations of the order the page skips (the
	// cursor of the page before).
	Offset int
	// MinDuration, in the Land form, keeps only the situations whose
	// publisher states an end still to come, not the open-ended sentinel
	// (OpenEndedYear), at least this long after the earlier of their start
	// and now (after now when no start is stated); zero keeps every one.
	MinDuration time.Duration
	// MinAge, in the Land form, keeps only the situations in force for at
	// least this long: a stated start at least this long before now; a
	// situation without a stated start is not kept. Zero keeps every one.
	MinAge time.Duration
	// Starting, in the Land form over a window, keeps only the situations
	// not yet shown as begun: the start each is shown with (a planned works'
	// next validity window) after now and within the window (viafrei-web#100:
	// the Land page's works starting this week).
	Starting bool
}

// OpenEndedYear is the publishers' sentinel year of an open end: an end in
// it or after it states none.
const OpenEndedYear = 2099

// KnownClasses returns the mapped classes the query keeps, and whether it
// keeps the classes that cannot be mapped. No classes keeps every class.
func (q AreaQuery) KnownClasses() ([]Class, bool) { return split(q.Classes, Classes) }
