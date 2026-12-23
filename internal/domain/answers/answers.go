// Package answers holds how the rows of each source are answered, as the
// database states it: a source's own registered facts (their object
// "answers"), or the row kept for a source that registers none. No source is
// named in the code, and the set is replaced while the service runs, as its
// register is read again.
//
// A field left out, or not of its type, is its default: the source is shown,
// and what is wrong is named once per read of the register. Nothing here
// opens, widens or un-holds a source: that is the licence gate's alone
// (access).
package answers

import (
	"cmp"
	"encoding/json"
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

	ScopeNational = "national"
	ScopeLand     = "land"
	ScopeCity     = "city"

	BlockBridges = "bridges"
	BlockDetours = "detours"

	ByID    = "id"
	ByNode  = "node"
	ByPlace = "place"
)

// The answers a source's reads fact names.
const (
	ReadRoadStatus       = "road_status"
	ReadMotorwayMessages = "motorway_messages"
	ReadRoadPages        = "road_pages"
	ReadNational         = "national"
	ReadJams             = "jams"
)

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

// Facts are how one source is answered.
type Facts struct {
	Rank int
	Land string
	// Scope is how far the source reaches: a Land's or a city's own row of a
	// message stands before a national relay's.
	Scope string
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
	Parties           map[string]string

	ParkingTwins   []Twin
	YieldsWithinM  float64
	ReadingMaxAgeS int
	LiveCaveat     bool
	Network        string
	ListKind       string
}

// Defaults are the facts of a source that states none.
func Defaults(source string) Facts {
	return Facts{Rank: DefaultRank, Scope: ScopeCity, PublicName: source, Plan: PlanNone, Police: PoliceNone, Network: source, ListKind: ListCurrent}
}

// reader reads the fields of one answers object, noting each that is not of
// its type.
type reader struct {
	fields map[string]json.RawMessage
	known  map[string]bool
	wrong  []string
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

func oneOf(all ...string) func(string) bool {
	return func(v string) bool { return slices.Contains(all, v) }
}

var (
	landKey  = regexp.MustCompile(`^(0[1-9]|1[0-6])$`)
	roles    = []string{"client", "contractor", "responsible", "requester"}
	planAsks = []string{"motorway", "federal", "state", "land", "place"}
	readers  = []string{ReadRoadStatus, ReadMotorwayMessages, ReadRoadPages, ReadNational, ReadJams}
)

// Read is the facts of source from the JSON of its answers object, and the
// fields that are unknown or not of their type, sorted; each of those has its
// default, or the value that hides nothing (closure_in_text, live_caveat and
// never_translate and states_change are then true).
func Read(source string, object []byte) (Facts, []string) {
	f := Defaults(source)
	r := &reader{known: map[string]bool{}}
	if json.Unmarshal(object, &r.fields) != nil {
		return f, []string{"answers"}
	}
	text := func(v string) bool { return v != "" }
	metres := func(v float64) bool { return v >= 0 }
	take(r, "rank", &f.Rank, DefaultRank, nil)
	take(r, "land", &f.Land, "", landKey.MatchString)
	take(r, "scope", &f.Scope, ScopeCity, oneOf(ScopeNational, ScopeLand, ScopeCity))
	take(r, "reads", &f.Reads, nil, func(v []string) bool {
		return !slices.ContainsFunc(v, func(a string) bool { return !slices.Contains(readers, a) })
	})
	take(r, "own_headline", &f.OwnHeadline, false, nil)
	take(r, "never_translate", &f.NeverTranslate, true, nil)
	take(r, "states_change", &f.StatesChange, true, nil)
	take(r, "public_name", &f.PublicName, source, text)
	take(r, "copies", &f.Copies, nil, func(v []Copy) bool {
		return !slices.ContainsFunc(v, func(c Copy) bool { return c.Source == "" || c.Source == source || !oneOf(ByID, ByNode, ByPlace)(c.By) })
	})
	take(r, "planned_for", &f.PlannedFor, nil, func(v []string) bool {
		return !slices.ContainsFunc(v, func(a string) bool { return !slices.Contains(planAsks, a) })
	})
	take(r, "plan", &f.Plan, PlanNone, oneOf(PlanNone, PlanTerm, PlansOnly))
	take(r, "programme", &f.Programme, false, nil)
	take(r, "permit", &f.Permit, false, nil)
	take(r, "strategy", &f.Strategy, false, nil)
	take(r, "block", &f.Block, "", oneOf(BlockBridges, BlockDetours))
	take(r, "place_in_text", &f.PlaceInText, false, nil)
	take(r, "closure_in_text", &f.ClosureInText, true, nil)
	take(r, "end_is_next_read", &f.EndIsNextRead, false, nil)
	take(r, "time_is_publication", &f.TimeIsPublication, false, nil)
	take(r, "by_location_code", &f.ByLocationCode, false, nil)
	take(r, "police", &f.Police, PoliceNone, oneOf(PoliceNone, PoliceLand, PoliceRelay))
	take(r, "current_only", &f.CurrentOnly, false, nil)
	take(r, "relayed", &f.Relayed, nil, func(v []Relayed) bool {
		return !slices.ContainsFunc(v, func(x Relayed) bool {
			_, err := regexp.Compile(x.IDPattern)
			return err != nil || x.IDPattern == "" || x.Credit == "" && x.Land == nil || x.Land != nil && !landKey.MatchString(*x.Land)
		})
	})
	for i := range f.Relayed {
		f.Relayed[i].ID = regexp.MustCompile(f.Relayed[i].IDPattern)
	}
	take(r, "parties", &f.Parties, nil, func(v map[string]string) bool {
		for role, property := range v {
			if !slices.Contains(roles, role) || property == "" {
				return false
			}
		}
		return true
	})
	take(r, "parking_twins", &f.ParkingTwins, nil, func(v []Twin) bool {
		return !slices.ContainsFunc(v, func(x Twin) bool { return x.Source == "" || x.WithinM <= 0 || x.SameNameWithinM < 0 })
	})
	take(r, "yields_within_m", &f.YieldsWithinM, 0, metres)
	take(r, "reading_max_age_s", &f.ReadingMaxAgeS, 0, func(v int) bool { return v > 0 })
	take(r, "live_caveat", &f.LiveCaveat, true, nil)
	take(r, "network", &f.Network, source, text)
	take(r, "list_kind", &f.ListKind, ListCurrent, oneOf(ListCurrent, ListYearlyStatistic))
	for name := range r.fields {
		if !r.known[name] {
			r.wrong = append(r.wrong, name)
		}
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
	reading map[string][]string
}

// source is one source of a set.
type source struct {
	facts     Facts
	translate bool
	rows      []string
}

// NewSet is the set of the registered facts, and what is wrong in them, by
// source.
func NewSet(registered []Registered) (*Set, map[string][]string) {
	s := &Set{sources: make(map[string]source, len(registered)), reading: map[string][]string{}}
	wrong := map[string][]string{}
	for _, r := range registered {
		v := source{facts: Defaults(r.Source), translate: r.MayTranslate, rows: r.Rows}
		if r.Answers != nil {
			var bad []string
			if v.facts, bad = Read(r.Source, r.Answers); len(bad) > 0 {
				wrong[r.Source] = bad
			}
		}
		s.sources[r.Source] = v
	}
	for _, a := range readers {
		s.reading[a] = s.which(func(v source) bool { return v.readBy(a) })
	}
	return s, wrong
}

// readBy reports whether the answer reads the source: its facts name the
// answer, or name none and its rows are of the kind the answer reads.
func (v source) readBy(answer string) bool {
	f := v.facts
	if f.Reads != nil {
		return slices.Contains(f.Reads, answer)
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

// Reading are the sources the answer reads (ReadRoadStatus and the answers
// after it), by rank, then by name. The slice is the set's: not to be
// changed.
func (s *Set) Reading(answer string) []string { return s.reading[answer] }

// Of is how the source called name is answered; the defaults for one the
// database does not state.
func (s *Set) Of(name string) Facts {
	if v, ok := s.sources[name]; ok {
		return v.facts
	}
	return Defaults(name)
}

// MayTranslate reports whether the licence of the source's text permits a
// translation; false for a source the database does not state.
func (s *Set) MayTranslate(name string) bool { return s.sources[name].translate }

// Which are the sources whose facts are as is says, by rank, then by name.
func (s *Set) Which(is func(Facts) bool) []string {
	return s.which(func(v source) bool { return is(v.facts) })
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

// Of is how the source called name is answered now (Current).
func Of(name string) Facts { return Current().Of(name) }
