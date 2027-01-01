// Package answers holds how the rows of each source are answered, as the
// database states it: a source's own registered facts (their object
// "answers"), or the row kept for a source that registers none. No source is
// named in the code, and the set is replaced while the service runs, as its
// register is read again.
//
// A field left out is its default: the source is shown. One that is not of its
// form is its default too, or the restricting value where the default is the
// more permissive side, and is named once per version of the register. Nothing here
// opens, widens or un-holds a source: that is the licence gate's alone
// (access).
package answers

import (
	"bytes"
	"cmp"
	"encoding/json"
	"maps"
	"regexp"
	"slices"
	"strings"
	"sync/atomic"

	"github.com/mavrovde/viafrei-api/internal/domain/access"
)

// The ways a source's plan, police and list_kind facts are stated.
const (
	PlanNone  = "none"
	PlanTerm  = "plan"
	PlansOnly = "plans_only"

	PoliceNone  = "none"
	PoliceLand  = "land"
	PoliceRelay = "relay"

	ListCurrent         = "current"
	ListYearlyStatistic = "yearly_statistic"
	ListCheckLog        = "check_log"
	ListAnnouncement    = "announcement"

	// The roles a source has in an answer: a road operator's sweep and the
	// official warnings are what a lamp rests on (LampRoles).
	RoleSource    = "source"
	RoleReference = "reference"
	RoleSweep     = "sweep"
	RoleWarnings  = "warnings"

	UnitsAsPublished = "published"
	UnitsByNumber    = "number"

	// CreditAtData is a credit that stands in view at the data it is for. It is
	// the one placement there is: a fact can only tighten where a credit may
	// stand, never loosen it.
	CreditAtData = "at_data"

	ScopeNational = "national"
	ScopeLand     = "land"
	ScopeCity     = "city"

	BlockBridges = "bridges"
	BlockDetours = "detours"

	ByID    = "id"
	ByNode  = "node"
	ByPlace = "place"
	// ByNumber: both publish the works under one number, before the part and
	// phase the original adds to it.
	ByNumber = "number"
)

// What a question about planned works is asked of, as planned_for names it: a
// road by its class, a Land or a place.
const (
	PlannedMotorway = "motorway"
	PlannedFederal  = "federal"
	PlannedState    = "state"
	PlannedLand     = "land"
	PlannedPlace    = "place"
)

// The answers a source's reads fact names.
const (
	ReadRoadStatus       = "road_status"
	ReadMotorwayMessages = "motorway_messages"
	ReadRoadPages        = "road_pages"
	ReadNational         = "national"
	ReadJams             = "jams"
	ReadBorderCrossings  = "border_crossings"
	ReadDetours          = "motorway_detours"
	ReadWebcams          = "webcams"
	ReadMeasured         = "measured_traffic"
	ReadMeasuredLanes    = "measured_lanes"
	ReadPlatforms        = "station_platforms"
	ReadRoadForecast     = "road_forecast"
	ReadTrainBoard       = "train_board"
)

// rowsOf are, by answer, the kind of rows that let it read a source whose
// facts name none; the forecast's and the train board's tables name no
// source, so only the facts do.
var rowsOf = map[string]string{
	ReadBorderCrossings: access.RowsBorderCrossing, ReadDetours: access.RowsMotorwayDetour, ReadWebcams: access.RowsWebcam,
	ReadMeasured: access.RowsMeasured, ReadMeasuredLanes: access.RowsMeasuredLanes, ReadPlatforms: access.RowsPlatform,
	ReadRoadForecast: "", ReadTrainBoard: "",
}

// DefaultRank is the rank of a source that states none: after every ranked
// one.
const DefaultRank = 1000

// Copy is a source whose rows this one repeats, and how a copy is told: by
// the publisher's id, by the register's node or by place and dates.
type Copy struct {
	Source string `json:"source"`
	By     string `json:"by"`
}

// Relayed is a publisher a relay names by the id of a message: the family it
// is credited as and the Land it is of, when known.
type Relayed struct {
	IDPattern string  `json:"id_pattern"`
	Credit    string  `json:"credit"`
	Land      *string `json:"land"`
	// ID is IDPattern compiled.
	ID *regexp.Regexp `json:"-"`
}

// Twin is a broader source whose row within WithinM metres of this
// operator's is the same car park and is answered by the operator's.
type Twin struct {
	Source          string  `json:"source"`
	WithinM         float64 `json:"within_m"`
	SameID          bool    `json:"same_id"`
	AnyKind         bool    `json:"any_kind"`
	SameNameWithinM float64 `json:"same_name_within_m"`
}

// Statement is what a source says of its own data, which every answer that
// uses it gives beside it: where it records little, say, so that no entry is
// no all-clear. Text is German; Area the official key of the Land, the Kreis
// or the Gemeinde it is of (2, 5 or 8 digits), for an answer about a place
// there that lists no row of the source; empty when it is of none.
type Statement struct {
	Text string `json:"text"`
	Area string `json:"area"`
}

// Facts are how one source is answered.
type Facts struct {
	Rank int
	Land string
	// Scope is how far the source reaches: a Land's or a city's own row of a
	// message stands before a national relay's.
	Scope string
	// DuplicateRank says which of two rows of one event stays, the lower.
	DuplicateRank int
	// Reads are the answers that read the source whatever its rows are; nil
	// leaves that to its rows.
	Reads          []string
	OwnHeadline    bool
	NeverTranslate bool
	// StatesChange is a licence that asks the credit of a translated text to
	// say that it was changed.
	StatesChange bool
	PublicName   string
	Copies       []Copy

	PlannedFor []string
	Plan       string
	Programme  bool
	Permit     bool
	Strategy   bool
	// Block is the block of its own a motorway's messages list the source's
	// rows in: bridge states or signed detours; empty for none.
	Block             string
	PlaceInText       bool
	ClosureInText     bool
	EndIsNextRead     bool
	TimeIsPublication bool
	ByLocationCode    bool
	Police            string
	CurrentOnly       bool
	Relayed           []Relayed
	// LicenceCoversRelayed is a relay whose licence covers every message it
	// passes on: one whose author Relayed does not know is the relay's own to
	// permit. Silent, such an author permits nothing.
	LicenceCoversRelayed bool
	Parties              map[string]string
	// Works are what the source states of its roadworks, each by its common
	// name and the property it stands in: a further one needs configuration
	// alone.
	Works map[string]string

	ParkingTwins   []Twin
	YieldsWithinM  float64
	ReadingMaxAgeS int
	// ReadingUnchangedMaxS is how long, in seconds (at most readingWindowS), a figure of a source that
	// stamps its readings with their last change, not with the reading, is
	// still the state now while the source is read; 0 for a source that
	// stamps every reading, whose figure is as old as its stamp.
	ReadingUnchangedMaxS int
	// ReadingStaleS is after how many seconds (at most an hour) a reading of the
	// source is stale, for one whose stamp is already old when it is read; 0 for
	// three of its cadences.
	ReadingStaleS int
	LiveCaveat    bool
	// CreditPlacement is where the source's credit stands when its terms say
	// so (CreditAtData), CreditPlacementBasis the words they say it in; both
	// empty where nothing is stated.
	CreditPlacement, CreditPlacementBasis string
	// DatabaseName is the name of the source's database, which its licence asks
	// to be named beside the rows (ODbL); empty for one that asks none.
	DatabaseName string
	// WithholdsConfidential is a source whose publisher marks entries
	// confidential, which its database is offered without.
	WithholdsConfidential bool
	ListKind              string

	// PublisherName is the publisher's name alone, to print beside a row; empty
	// when none is registered.
	PublisherName string
	// MotorwayOperator is a source of the motorways' own operator.
	MotorwayOperator bool
	// Role is what the source is in an answer; empty when it states none.
	Role string
	// Units is how a station's lifts and escalators are named: as published, or
	// by their number alone where the publisher's terms ask it.
	Units string
	// PunctualityModes are the modes a punctuality count covers; nil for all.
	PunctualityModes []string
	// NoMap is a source whose rows may not be drawn on a map.
	NoMap bool
	// SinceYear is the year the rows have been in force since; 0 when the source
	// states none for all of them.
	SinceYear int
	// StreetsNamed is a network that names the streets of its routes.
	StreetsNamed bool
	// NameIsKey is a list whose rows carry a key in the place of a name.
	// ViewURL is the publisher's own page on which its images are seen.
	ViewURL   string
	NameIsKey bool
	Statement Statement
}

// LampRole reports whether a lamp rests on a source of this role: when its
// data is old, no lamp of the answer is green for want of a report.
func LampRole(role string) bool { return role == RoleSweep || role == RoleWarnings }

// CreditedWith are the further sources a row of the source may have to be
// credited to: the location-code register, and whom it relays.
func (f Facts) CreditedWith() []string {
	var out []string
	if f.ByLocationCode {
		out = append(out, LocationCodeRegister)
	}
	for _, r := range f.Relayed {
		if r.Credit != "" {
			out = append(out, r.Credit)
		}
	}
	return out
}

// LocationCodeRegister is the location-code list, the register a row placed by
// its codes is credited with.
const LocationCodeRegister = "bast_lcl"

// Defaults are the facts of a source that states none.
func Defaults(source string) Facts {
	return Facts{Rank: DefaultRank, DuplicateRank: DefaultRank, Scope: ScopeCity, PublicName: source, Plan: PlanNone, Police: PoliceNone, ListKind: ListCurrent, Units: UnitsAsPublished}
}

// reader reads the fields of one answers object, noting each that is not of
// its type.
type reader struct {
	fields map[string]json.RawMessage
	known  map[string]bool
	wrong  []string
	// broken is an answers object that is no object.
	broken bool
}

// take reads the field name into dst, which holds its default: a field left
// out or null keeps it, one that ok refuses or of another type becomes wrong.
func take[T any](r *reader, name string, dst *T, wrong T, ok func(T) bool) {
	r.known[name] = true
	raw, there := r.fields[name]
	if !there || string(raw) == "null" {
		return
	}
	var v T
	if json.Unmarshal(raw, &v) != nil || ok != nil && !ok(v) {
		r.wrong = append(r.wrong, name)
		*dst = wrong
		return
	}
	*dst = v
}

// restrict is take for a field whose default is the more permissive side: a
// value that is not of its form, null among them, is restricting, never the
// default. The fields that go through it are the ones an answers object that
// is no object restricts as a whole (Read).
func restrict[T any](r *reader, name string, dst *T, restricting T, ok func(T) bool) {
	if raw, there := r.fields[name]; r.broken || there && string(raw) == "null" {
		r.known[name] = true
		r.wrong = append(r.wrong, name)
		*dst = restricting
		return
	}
	take(r, name, dst, restricting, ok)
}

func oneOf(all ...string) func(string) bool {
	return func(v string) bool { return slices.Contains(all, v) }
}

var (
	areaKey   = regexp.MustCompile(`^(0[1-9]|1[0-6])([0-9]{3}([0-9]{3})?)?$`)
	landKey   = regexp.MustCompile(`^(0[1-9]|1[0-6])$`)
	roles     = []string{"client", "contractor", "responsible", "requester"}
	workFacts = []string{"remaining_width_m", "max_weight_t", "speed_limit_kmh", "length_m", "lanes_total", "lanes_closed", "from", "to", "closed_paths", "explanation"}
	planAsks  = []string{PlannedMotorway, PlannedFederal, PlannedState, PlannedLand, PlannedPlace}
	readers   = append([]string{ReadRoadStatus, ReadMotorwayMessages, ReadRoadPages, ReadNational, ReadJams}, slices.Sorted(maps.Keys(rowsOf))...)
)

// Read is the facts of source from the JSON of its answers object, and the
// fields that are unknown or not of their form, sorted; each of those has its
// default or, where the default is the more permissive side, the restricting
// value (restrict): a text is then not translated, a closure and a warning are
// not hidden, a credit is not left out and a reading is not called current. An
// object that is none restricts every such field and is named "answers".
func Read(source string, object []byte) (Facts, []string) {
	f := Defaults(source)
	r := &reader{known: map[string]bool{}}
	r.broken = json.Unmarshal(object, &r.fields) != nil || r.fields == nil
	text := func(v string) bool { return v != "" }
	metres := func(v float64) bool { return v >= 0 }
	take(r, "rank", &f.Rank, DefaultRank, nil)
	take(r, "duplicate_rank", &f.DuplicateRank, DefaultRank, nil)
	take(r, "land", &f.Land, "", landKey.MatchString)
	take(r, "scope", &f.Scope, ScopeCity, oneOf(ScopeNational, ScopeLand, ScopeCity))
	take(r, "reads", &f.Reads, nil, func(v []string) bool {
		return !slices.ContainsFunc(v, func(a string) bool { return !slices.Contains(readers, a) })
	})
	take(r, "own_headline", &f.OwnHeadline, false, nil)
	restrict(r, "never_translate", &f.NeverTranslate, true, nil)
	restrict(r, "states_change", &f.StatesChange, true, nil)
	take(r, "public_name", &f.PublicName, source, text)
	take(r, "copies", &f.Copies, nil, func(v []Copy) bool {
		return !slices.ContainsFunc(v, func(c Copy) bool {
			return c.Source == "" || c.Source == source || !oneOf(ByID, ByNode, ByPlace, ByNumber)(c.By)
		})
	})
	take(r, "planned_for", &f.PlannedFor, nil, func(v []string) bool {
		return !slices.ContainsFunc(v, func(a string) bool { return !slices.Contains(planAsks, a) })
	})
	take(r, "plan", &f.Plan, PlanNone, oneOf(PlanNone, PlanTerm, PlansOnly))
	take(r, "programme", &f.Programme, false, nil)
	restrict(r, "permit", &f.Permit, true, nil)
	take(r, "strategy", &f.Strategy, false, nil)
	take(r, "block", &f.Block, "", oneOf(BlockBridges, BlockDetours))
	take(r, "place_in_text", &f.PlaceInText, false, nil)
	restrict(r, "closure_in_text", &f.ClosureInText, true, nil)
	restrict(r, "end_is_next_read", &f.EndIsNextRead, true, nil)
	restrict(r, "time_is_publication", &f.TimeIsPublication, true, nil)
	restrict(r, "by_location_code", &f.ByLocationCode, true, nil)
	take(r, "police", &f.Police, PoliceNone, oneOf(PoliceNone, PoliceLand, PoliceRelay))
	restrict(r, "current_only", &f.CurrentOnly, true, nil)
	restrict(r, "relayed", &f.Relayed, nil, func(v []Relayed) bool {
		return !slices.ContainsFunc(v, func(x Relayed) bool {
			_, err := regexp.Compile(x.IDPattern)
			return err != nil || x.IDPattern == "" || x.Credit == "" && x.Land == nil || x.Land != nil && !landKey.MatchString(*x.Land)
		})
	})
	for i := range f.Relayed {
		f.Relayed[i].ID = regexp.MustCompile(f.Relayed[i].IDPattern)
	}
	take(r, "licence_covers_relayed", &f.LicenceCoversRelayed, false, nil)
	take(r, "parties", &f.Parties, nil, func(v map[string]string) bool {
		for role, property := range v {
			if !slices.Contains(roles, role) || property == "" {
				return false
			}
		}
		return true
	})
	take(r, "works", &f.Works, nil, func(v map[string]string) bool {
		for fact, property := range v {
			if !slices.Contains(workFacts, fact) || property == "" {
				return false
			}
		}
		return true
	})
	take(r, "parking_twins", &f.ParkingTwins, nil, func(v []Twin) bool {
		return !slices.ContainsFunc(v, func(x Twin) bool { return x.Source == "" || x.WithinM <= 0 || x.SameNameWithinM < 0 })
	})
	take(r, "yields_within_m", &f.YieldsWithinM, 0, metres)
	restrict(r, "reading_max_age_s", &f.ReadingMaxAgeS, 1, func(v int) bool { return v > 0 })
	take(r, "reading_unchanged_max_s", &f.ReadingUnchangedMaxS, 0, func(v int) bool { return v > 0 && v <= readingWindowS })
	take(r, "reading_stale_s", &f.ReadingStaleS, 0, func(v int) bool { return v > 0 && v <= readingStaleMaxS })
	restrict(r, "live_caveat", &f.LiveCaveat, true, nil)
	take(r, "database_name", &f.DatabaseName, "", text)
	take(r, "withholds_confidential", &f.WithholdsConfidential, false, nil)
	restrict(r, "credit_placement", &f.CreditPlacement, CreditAtData, oneOf(CreditAtData))
	take(r, "credit_placement_basis", &f.CreditPlacementBasis, "", text)
	restrict(r, "list_kind", &f.ListKind, ListYearlyStatistic, oneOf(ListCurrent, ListYearlyStatistic, ListCheckLog, ListAnnouncement))
	take(r, "publisher_name", &f.PublisherName, "", text)
	take(r, "motorway_operator", &f.MotorwayOperator, false, nil)
	take(r, "role", &f.Role, "", oneOf(RoleSource, RoleReference, RoleSweep, RoleWarnings))
	restrict(r, "units", &f.Units, UnitsByNumber, oneOf(UnitsAsPublished, UnitsByNumber))
	take(r, "punctuality_modes", &f.PunctualityModes, nil, func(v []string) bool { return !slices.Contains(v, "") })
	restrict(r, "no_map", &f.NoMap, true, nil)
	take(r, "since_year", &f.SinceYear, 0, func(v int) bool { return v > 1900 })
	take(r, "streets_named", &f.StreetsNamed, false, nil)
	take(r, "name_is_key", &f.NameIsKey, false, nil)
	take(r, "view_url", &f.ViewURL, "", func(v string) bool { return strings.HasPrefix(v, "https://") })
	take(r, "statement", &f.Statement, Statement{}, func(v Statement) bool {
		return strings.TrimSpace(v.Text) != "" && (v.Area == "" || areaKey.MatchString(v.Area))
	})
	for name := range r.fields {
		if !r.known[name] {
			r.wrong = append(r.wrong, name)
		}
	}
	// Whom a source relays decides whose licence is asked and who is credited.
	f.NeverTranslate = f.NeverTranslate || slices.Contains(r.wrong, "relayed")
	if r.broken {
		return f, []string{"answers"}
	}
	slices.Sort(r.wrong)
	return f, r.wrong
}

// Registered is what the database states of how one source is answered: its
// answers object (nil when it has none), whether its text may be translated,
// and the kinds of rows it has (RowsRoadEvents, RowsCityWorks).
type Registered struct {
	Source       string
	Answers      []byte
	MayTranslate bool
	Rows         []string
	// Publisher is the publisher's name in the source's own registration; it
	// stands before the publisher_name of its answers.
	Publisher string
	// Older is a source answered by its register row, which configuration
	// writes, and not by facts of its own: those lost together (Lacking).
	Older bool
	// MayBeNamed is whether its rows may be answered under another source's
	// name (PublicName): it is open to every key and use, and its licence
	// asks for no credit of its own rows.
	MayBeNamed bool
	// Kinds are the kinds of places its facts name (PlaceKind), as a JSON
	// list; nil when they name none.
	Kinds []byte
}

// PlaceKind is a kind of place a source has rows of, as its own facts state
// it: its word, its names by language, and how far from a position it is named.
type PlaceKind struct {
	Kind  string
	Names map[string]string
	// RadiusM is 0 when the source states none.
	RadiusM int
}

// The bounds of a kind's stated radius, in metres: those of the setting that
// stands in for one (roads.context_other_radius_m).
const (
	MinKindRadiusM = 50
	MaxKindRadiusM = 50000
)

var kindWord = regexp.MustCompile(`^[a-z][a-z0-9_]{1,62}$`)

// placeKinds reads the kinds a source's facts name, and whether all of it is
// of its form: a kind without a word or a name is left out, and a radius that
// is no whole number within the bounds is none.
func placeKinds(stated []byte) (out []PlaceKind, whole bool) {
	var list []struct {
		Kind   string            `json:"kind"`
		Names  map[string]string `json:"names"`
		Radius json.RawMessage   `json:"radius_m"`
	}
	if len(stated) == 0 {
		return nil, true
	}
	if json.Unmarshal(stated, &list) != nil {
		return nil, false
	}
	whole = true
	for _, k := range list {
		maps.DeleteFunc(k.Names, func(_, name string) bool { return strings.TrimSpace(name) == "" })
		if !kindWord.MatchString(k.Kind) || len(k.Names) == 0 {
			whole = false
			continue
		}
		v := PlaceKind{Kind: k.Kind, Names: k.Names}
		if len(k.Radius) > 0 && (json.Unmarshal(k.Radius, &v.RadiusM) != nil || v.RadiusM < MinKindRadiusM || v.RadiusM > MaxKindRadiusM) {
			v.RadiusM, whole = 0, false
		}
		out = append(out, v)
	}
	return out, whole
}

// The kinds of rows that let a source be read by an answer its facts do not
// name: the road events' table, and the cities' roadworks'.
const (
	RowsRoadEvents = access.RowsRoadEvents
	RowsCityWorks  = access.RowsCityWorks
)

// Set is the facts of every source at one read of the register; never
// changed once made.
type Set struct {
	sources map[string]source
	// reading are, by answer, the sources it reads (Reading).
	reading  map[string][]string
	copies   Copies
	parties  Parties
	readings Readings
	works    Parties
	// kindLangs are the languages a source names a kind of places in.
	kindLangs map[string]bool
	// names are the sources answered by another name, as Names gives them.
	names string
}

// Copies are the sources whose rows repeat another's, as the statements that
// fold them read them. Placed name their original in the row itself, Linked
// have it looked up by the location register's node; Source[i] is a copy of
// Of[i], told as By[i] says. Worded are those of them whose words may say a
// closure.
type Copies struct {
	Placed, Linked []string
	Source, Of, By []string
	Worded         []string
}

// readingWindowS and readingStaleMaxS bound the limits a source may state of its
// readings: the two days a parking report is read back, and an hour.
const (
	readingWindowS   = 172_800
	readingStaleMaxS = 3600
)

// Readings are the sources whose readings are judged by a limit of their own: a
// figure of Source[i] unchanged for at most UnchangedMaxS[i] seconds is the state
// now, and its reading is stale after StaleS[i] seconds; 0 for the common rule.
type Readings struct {
	Source                []string
	UnchangedMaxS, StaleS []int64
}

// Parties are where the sources state the parties of their works: Source[i]
// names the one of role Role[i] in its property Property[i]; and, by the same
// form, where they state the facts of their works (Set.Works), Role[i] the
// fact's common name.
type Parties struct{ Source, Role, Property []string }

// source is one source of a set.
type source struct {
	facts Facts
	// stated is the object the facts were read from; nil when none was.
	stated    []byte
	older     bool
	translate bool
	rows      []string
	kinds     []PlaceKind
}

// NewSet is the set of the registered facts, and what is wrong in them, by
// source.
func NewSet(registered []Registered) (*Set, map[string][]string) {
	s := &Set{sources: make(map[string]source, len(registered)), reading: map[string][]string{}, kindLangs: map[string]bool{}}
	wrong, names := map[string][]string{}, map[string]string{}
	for _, r := range registered {
		v := source{facts: Defaults(r.Source), stated: r.Answers, older: r.Older, translate: r.MayTranslate, rows: r.Rows}
		if r.Answers != nil {
			var bad []string
			if v.facts, bad = Read(r.Source, r.Answers); len(bad) > 0 {
				wrong[r.Source] = bad
			}
		}
		if r.Publisher != "" {
			v.facts.PublisherName = r.Publisher
		}
		var whole bool
		if v.kinds, whole = placeKinds(r.Kinds); !whole {
			wrong[r.Source] = append(wrong[r.Source], "kinds")
		}
		for _, k := range v.kinds {
			for lang := range k.Names {
				s.kindLangs[lang] = true
			}
		}
		s.sources[r.Source] = v
		if r.MayBeNamed && v.facts.PublicName != r.Source {
			names[r.Source] = v.facts.PublicName
		}
	}
	b, _ := json.Marshal(names) // strings by strings: it cannot fail
	s.names = string(b)
	for _, a := range readers {
		s.reading[a] = s.which(func(v source) bool { return v.readBy(a) })
	}
	s.copies = Copies{Placed: []string{}, Linked: []string{}, Source: []string{}, Of: []string{}, By: []string{}, Worded: []string{}}
	s.parties = Parties{Source: []string{}, Role: []string{}, Property: []string{}}
	s.readings = Readings{Source: []string{}, UnchangedMaxS: []int64{}, StaleS: []int64{}}
	for _, name := range s.which(func(v source) bool { return v.facts.ReadingUnchangedMaxS > 0 || v.facts.ReadingStaleS > 0 }) {
		f := s.sources[name].facts
		s.readings.Source, s.readings.UnchangedMaxS, s.readings.StaleS = append(s.readings.Source, name), append(s.readings.UnchangedMaxS, int64(f.ReadingUnchangedMaxS)), append(s.readings.StaleS, int64(f.ReadingStaleS))
	}
	s.works = Parties{Source: []string{}, Role: []string{}, Property: []string{}}
	for _, name := range s.which(func(v source) bool { return v.facts.Copies != nil || v.facts.Parties != nil || v.facts.Works != nil }) {
		f := s.sources[name].facts
		if f.Copies != nil && f.ClosureInText {
			s.copies.Worded = append(s.copies.Worded, name)
		}
		if slices.ContainsFunc(f.Copies, func(c Copy) bool { return c.By == ByPlace }) {
			s.copies.Placed = append(s.copies.Placed, name)
		} else if slices.ContainsFunc(f.Copies, func(c Copy) bool { return c.By == ByNode }) {
			s.copies.Linked = append(s.copies.Linked, name)
		}
		for _, c := range f.Copies {
			s.copies.Source, s.copies.Of, s.copies.By = append(s.copies.Source, name), append(s.copies.Of, c.Source), append(s.copies.By, c.By)
		}
		for _, role := range slices.Sorted(maps.Keys(f.Parties)) {
			s.parties.Source, s.parties.Role, s.parties.Property = append(s.parties.Source, name), append(s.parties.Role, role), append(s.parties.Property, f.Parties[role])
		}
		for _, fact := range slices.Sorted(maps.Keys(f.Works)) {
			s.works.Source, s.works.Role, s.works.Property = append(s.works.Source, name), append(s.works.Role, fact), append(s.works.Property, f.Works[fact])
		}
	}
	return s, wrong
}

// readBy reports whether the answer reads the source: its facts name the
// answer, or name none and its rows are of the kind the answer reads.
func (v source) readBy(answer string) bool {
	f := v.facts
	// The stations and their forecast are two sources of one register row, and
	// the forecast's table names none: it is the one that has no station.
	if answer == ReadRoadForecast && slices.Contains(v.rows, access.RowsRoadStation) {
		return false
	}
	if f.Reads != nil {
		return slices.Contains(f.Reads, answer)
	}
	if kind, ok := rowsOf[answer]; ok {
		return kind != "" && slices.Contains(v.rows, kind)
	}
	events := slices.Contains(v.rows, RowsRoadEvents)
	switch answer {
	case ReadRoadStatus:
		return !f.Strategy && (events || slices.Contains(v.rows, RowsCityWorks))
	case ReadMotorwayMessages:
		return events && f.PlaceInText
	case ReadRoadPages:
		return events && f.Land != "" && !f.Strategy
	case ReadJams:
		return events && f.Police != PoliceNone
	}
	return events && f.Scope == ScopeNational
}

// Names are, as a JSON object by source, the names of the sources answered
// by one that is not their own (PublicName), of those that may be
// (Registered.MayBeNamed).
func (s *Set) Names() string { return s.names }

// Lacking are the things no source states though answers rest on them, each
// by its fact, and "answers" when fewer than minPercent of the older sources
// (Registered.Older) state any; empty when the set is whole. One that is not whole is of a database
// whose values were not written, or were lost (Restricted): a plan would pass
// as a closure, a warning under the wrong name.
func (s *Set) Lacking(minPercent int) []string {
	var out []string
	older := len(s.which(func(v source) bool { return v.older }))
	if stated := len(s.which(func(v source) bool { return v.older && v.stated != nil })); stated*100 < minPercent*older {
		out = append(out, "answers")
	}
	for _, need := range []struct {
		fact string
		is   func(f Facts) bool
	}{
		{"role " + RoleWarnings, func(f Facts) bool { return f.Role == RoleWarnings }},
		{"role " + RoleSweep, func(f Facts) bool { return f.Role == RoleSweep }},
		{"motorway_operator", func(f Facts) bool { return f.MotorwayOperator }},
		{"plan " + PlansOnly, func(f Facts) bool { return f.Plan == PlansOnly }},
		{"planned_for", func(f Facts) bool { return f.PlannedFor != nil }},
		{"police", func(f Facts) bool { return f.Police != PoliceNone }},
	} {
		if len(s.which(func(v source) bool { return need.is(v.facts) })) == 0 {
			out = append(out, need.fact)
		}
	}
	return out
}

// Restricted are the registered facts of a set that is not whole (Lacking):
// a source that states none is answered as it stated in before, the set
// answered by until now, else on the restricting side of every fact (Read of
// no object); its text is not translated either way.
func Restricted(registered []Registered, before *Set) []Registered {
	out := slices.Clone(registered)
	for i, r := range out {
		if r.Answers != nil {
			continue
		}
		out[i].Answers, out[i].MayTranslate = noObject, false
		if before != nil && before.sources[r.Source].stated != nil {
			out[i].Answers = before.sources[r.Source].stated
		}
	}
	return out
}

// Unplaced are the sources of a set answered without what they state
// (Restricted) of which nothing says whether the answer reads them: their
// values are lost and none of their tables tells the kind of their rows. An
// answer that reads others alone is not complete. By rank, then by name; none
// in a set that is whole.
func (s *Set) Unplaced(answer string) []string {
	return s.which(func(v source) bool {
		return bytes.Equal(v.stated, noObject) && len(v.rows) == 0 && !v.readBy(answer)
	})
}

// noObject are the answers Restricted gives a source whose own are lost.
var noObject = []byte("null")

// Copies are the sources whose rows repeat another's, and of whom; its
// slices are the set's: not to be changed.
func (s *Set) Copies() Copies { return s.copies }

// Readings are the sources whose readings are judged by a limit of their own; its
// slices are the set's: not to be changed.
func (s *Set) Readings() Readings { return s.readings }

// Parties are where the sources state the parties of their works; its slices
// are the set's: not to be changed.
func (s *Set) Parties() Parties { return s.parties }

// Works are where the sources state the facts of their works; its slices are
// the set's: not to be changed.
func (s *Set) Works() Parties { return s.works }

// Reading are the sources the answer reads (ReadRoadStatus and the answers
// after it), by rank, then by name. The slice is the set's: not to be
// changed.
func (s *Set) Reading(answer string) []string { return s.reading[answer] }

// PlaceKinds are the kinds of places the source's own facts name; nil when
// they name none. The slice is the set's: not to be changed.
func (s *Set) PlaceKinds(name string) []PlaceKind { return s.sources[name].kinds }

// NamesKindsIn reports whether a source names a kind of places in lang.
func (s *Set) NamesKindsIn(lang string) bool { return s.kindLangs[lang] }

// Of is how the source called name is answered; the defaults for one the
// database does not state.
func (s *Set) Of(name string) Facts {
	if v, ok := s.sources[name]; ok {
		return v.facts
	}
	return Defaults(name)
}

// MayTranslate reports whether the source's text may be translated: its
// licence permits it and its facts do not forbid it (never_translate); false
// for a source the database does not state.
func (s *Set) MayTranslate(name string) bool {
	v := s.sources[name]
	return v.translate && !v.facts.NeverTranslate
}

// Which are the sources whose facts are as is says, by rank, then by name.
func (s *Set) Which(is func(Facts) bool) []string {
	return s.which(func(v source) bool { return is(v.facts) })
}

// Having are the sources that have rows of one of the kinds given, by rank,
// then by name.
func (s *Set) Having(kinds ...string) []string {
	return s.which(func(v source) bool {
		return slices.ContainsFunc(kinds, func(k string) bool { return slices.Contains(v.rows, k) })
	})
}

func (s *Set) which(is func(source) bool) []string {
	out := []string{}
	for name, v := range s.sources {
		if is(v) {
			out = append(out, name)
		}
	}
	slices.SortFunc(out, func(a, b string) int {
		return cmp.Or(cmp.Compare(s.sources[a].facts.Rank, s.sources[b].facts.Rank), strings.Compare(a, b))
	})
	return out
}

// current is the set the process answers by: the last read of its register.
var current atomic.Pointer[Set]

func init() {
	s, _ := NewSet(nil)
	current.Store(s)
}

// Current is the set the process answers by: the last one read; empty, every
// source by its defaults, until the register is first read.
func Current() *Set { return current.Load() }

// Use makes s the set the process answers by, and returns the one before.
func Use(s *Set) *Set { return current.Swap(s) }

// Take makes s the set the process answers by (Use).
func (s *Set) Take() { current.Store(s) }

// First is the first source the answer reads now, empty when there is none:
// the source of an answer whose table names none.
func First(answer string) string {
	for _, f := range Current().Reading(answer) {
		return f
	}
	return ""
}

// Of is how the source called name is answered now (Current).
func Of(name string) Facts { return Current().Of(name) }
