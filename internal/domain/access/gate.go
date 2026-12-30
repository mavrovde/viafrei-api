package access

import (
	"errors"
	"fmt"
	"slices"
)

// Terms are the licence terms of one source family as the source register
// publishes them.
type Terms struct {
	Family string
	// Domain is the domain the family answers for, such as energy or
	// parking: the families that can answer a feature's question.
	Domain     string
	UseClasses []UseClass
	// AcceptanceRequired families are withheld from a request that has not
	// accepted their terms: Version is then their terms gate (sid-terms-1),
	// the value the request passes in accept_terms.
	AcceptanceRequired bool
	Version            string
	// Audience is who may read the family at all: AudienceOwn families
	// (licences that permit our own display only) are read by ViaFrei's own
	// keys alone. Anything but AudienceOwn is public.
	Audience Audience
	// HoldReason, when set, holds the family back from every key, whatever
	// its plan, audience or acceptances (LIC-009): the read contract states
	// why (for example no_api_terms).
	HoldReason string
	// Rows are the kinds of rows the family has that say by themselves which
	// question they answer (RowsCityWorks and the kinds after it): what it
	// has rows of decides which answers read it, never its name. It is no
	// term: the gate does not read it.
	Rows []string
}

// The kinds of rows of Terms.Rows.
const (
	// RowsStopSurvey are what a survey counted at a stop.
	RowsStopSurvey = "stop_survey"
	// RowsRoadEvents are road messages, of any publisher.
	RowsRoadEvents = "road_messages"
	// RowsCityWorks are rows of the two stores of the cities' and Länder's
	// open roadworks portals, which hold planned and running works alone.
	RowsCityWorks = "city_works"
	// RowsBorderCrossing and RowsMotorwayDetour are the road context's rows
	// of these kinds.
	RowsBorderCrossing = "border_crossing"
	RowsMotorwayDetour = "motorway_detour"
	// RowsRoadContext are the road context's rows of any kind.
	RowsRoadContext = "road_context"
	// RowsWebcam, RowsMeasured, RowsMeasuredLanes and RowsPlatform are traffic
	// cameras, measured traffic at a cross-section and per lane, and the
	// platforms of stations.
	RowsWebcam        = "webcam"
	RowsMeasured      = "measured_traffic"
	RowsMeasuredLanes = "measured_lanes"
	RowsPlatform      = "station_platform"
	// RowsRoadStation are road-weather stations.
	RowsRoadStation = "road_weather_station"
	// RowsLorry, followed by a network's key, are rows of the lorry network
	// of that key, each a table of its own; RowsLongLorry are roads of the
	// long-lorry network.
	RowsLorry     = "lorry:"
	RowsLongLorry = "lorry:long"
)

// WithRows are named, in their order, and after them the other families of
// the register that have rows of kind, sorted: a source not known by name
// is read as soon as its rows are there.
func WithRows(named []string, register []Terms, kind string) []string {
	out := slices.Clone(named)
	for _, t := range register {
		if slices.Contains(t.Rows, kind) && !slices.Contains(named, t.Family) {
			out = append(out, t.Family)
		}
	}
	slices.Sort(out[len(named):])
	return out
}

// Audience is who a key, a source family or a row is for.
type Audience string

// The two audiences of the read contract's licence envelope.
const (
	// AudiencePublic is any key.
	AudiencePublic Audience = "public"
	// AudienceOwn is ViaFrei's own keys only (its web and MCP callers).
	AudienceOwn Audience = "own"
)

// RowPermitted is the licence envelope's rule for one row of the read
// contract, checked for a key of audience key: a row its publisher or the
// steward withholds (display class withhold), a row held back (hold reason
// set) and a row for ViaFrei's own keys read by any other key are never
// served. Any audience but AudienceOwn is public, for a row and a key alike.
func RowPermitted(displayClass string, rowAudience Audience, holdReason string, key Audience) bool {
	if displayClass == "withhold" {
		return false
	}
	if holdReason != "" {
		return false
	}
	return rowAudience != AudienceOwn || key == AudienceOwn
}

// Refusal says why the gate denies one family. The zero value is "allowed".
type Refusal string

// The reasons the gate gives.
const (
	Allowed           Refusal = ""
	NotInPlan         Refusal = "not_in_plan"
	UseClassForbidden Refusal = "use_class_forbidden"
	// Unreviewed is a family whose terms grant no use class yet: it is
	// never served, though ViaFrei's own keys see it listed (Catalogued).
	Unreviewed       Refusal = "unreviewed"
	TermsNotAccepted Refusal = "terms_not_accepted"
	Held             Refusal = "held"
	OwnAudienceOnly  Refusal = "audience_own"
	Unknown          Refusal = "unknown_family"
	Disabled         Refusal = "disabled"
)

// profile is a key's side of the gate, its lists held as sets: what the
// decision on every family of the register reads.
type profile struct {
	useClass                    UseClass
	audience                    Audience
	sources, accepted, disabled set
	// every is a plan of every source (Plan.Every) held by one of ViaFrei's
	// own keys.
	every bool
}

func newProfile(plan Plan, audience Audience, accepted []string, disabled []string) profile {
	return profile{
		useClass: plan.UseClass,
		audience: audience,
		sources:  setOf(plan.Sources),
		accepted: setOf(accepted),
		disabled: setOf(disabled),
		every:    plan.Every() && audience == AudienceOwn,
	}
}

// inPlan reports whether the key's plan includes family.
func (p profile) inPlan(family string) bool { return p.every || p.sources.has(family) }

// set is a list of names held for lookup.
type set map[string]struct{}

func setOf(names []string) set {
	s := make(set, len(names))
	for _, n := range names {
		s[n] = struct{}{}
	}
	return s
}

func (s set) has(name string) bool {
	_, ok := s[name]
	return ok
}

// decide applies the licence gate to one family for the key: it is readable
// only if it is not disabled, not held, for the key's audience (a family
// whose terms need accepting is for ViaFrei's own keys only), in the plan,
// the plan's use class is permitted by its terms, and the request accepted
// the current terms when they need accepting (SEC-030, SEC-034). Anything
// else is denied.
func (p profile) decide(t Terms) Refusal {
	// An if chain, not a switch: a mutation tool reports a switch's case
	// expressions as uncovered, and these are the rules it must mutate.
	if p.disabled.has(t.Family) {
		return Disabled
	}
	if t.HoldReason != "" {
		return Held
	}
	if t.Audience == AudienceOwn && p.audience != AudienceOwn {
		return OwnAudienceOnly
	}
	// A family whose terms a person must accept (the Toll Collect SID's
	// lorry-park occupancy) is read by ViaFrei's own keys alone, whatever
	// the register's audience, the plan or the request's acceptance: the
	// site and the MCP server put the terms to their end user, and no
	// other key has a recorded contract that binds its users to them (data
	// steward 2026-12-21, api#111 K5, B1 to B3).
	if t.AcceptanceRequired && p.audience != AudienceOwn {
		return OwnAudienceOnly
	}
	if !p.inPlan(t.Family) {
		return NotInPlan
	}
	if len(t.UseClasses) == 0 {
		return Unreviewed
	}
	if !slices.Contains(t.UseClasses, p.useClass) {
		return UseClassForbidden
	}
	if t.AcceptanceRequired && !p.accepted.has(t.Version) {
		return TermsNotAccepted
	}
	return Allowed
}

// Gate is the result of the licence gate for one key: the families it may
// receive and why each other one is refused.
type Gate struct {
	allowed []string
	refused map[string]Refusal
	own     bool
	// off are the families of the key's plan that the instance switched
	// off (SwitchedOff).
	off []string
}

// NewGate decides every family of the register for a key of plan and
// audience.
func NewGate(register []Terms, plan Plan, audience Audience, accepted []string, disabled []string) Gate {
	p := newProfile(plan, audience, accepted, disabled)
	g := Gate{refused: map[string]Refusal{}, own: audience == AudienceOwn}
	for _, t := range register {
		if r := p.decide(t); r != Allowed {
			g.refused[t.Family] = r
			if r == Disabled && p.inPlan(t.Family) {
				g.off = append(g.off, t.Family)
			}
			continue
		}
		g.allowed = append(g.allowed, t.Family)
	}
	slices.Sort(g.allowed)
	return g
}

// Allowed returns the sorted families the key may receive: the set the
// storage read is restricted to (SEC-031).
func (g Gate) Allowed() []string { return slices.Clone(g.allowed) }

// Permits reports whether family may be served.
func (g Gate) Permits(family string) bool {
	_, ok := slices.BinarySearch(g.allowed, family)
	return ok
}

// Refused returns the reason a family is denied; a family missing from the
// register is denied as unknown.
func (g Gate) Refused(family string) Refusal {
	if g.Permits(family) {
		return Allowed
	}
	if r, ok := g.refused[family]; ok {
		return r
	}
	return Unknown
}

// ErrForbiddenItem is the post-check's verdict: storage returned an item of a
// family outside the allowed set (SEC-032). The answer must be aborted.
var ErrForbiddenItem = errors.New("access: an item of a family the key may not receive was read")

// Check verifies every returned item's family against the allowed set again,
// after the storage read (SEC-032).
func (g Gate) Check(families []string) error {
	for _, f := range families {
		if !g.Permits(f) {
			return fmt.Errorf("%w (%d characters)", ErrForbiddenItem, len(f))
		}
	}
	return nil
}

// ErrNonePermitted means none of the families that could answer is permitted
// (403 source-not-permitted). ErrTermsNotAccepted narrows it when acceptance
// is the only thing missing (403 terms-not-accepted).
var (
	ErrNonePermitted    = errors.New("access: no answering source family is permitted")
	ErrTermsNotAccepted = errors.New("access: the terms of the answering source family are not accepted")
)

// Answer narrows the families that could answer a question to the permitted
// ones (SEC-033): partial is set when some but not all are permitted, and an
// error is returned only when none is.
func (g Gate) Answer(answering []string) (permitted []string, partial bool, err error) {
	terms := len(answering) > 0
	for _, f := range answering {
		if g.Permits(f) {
			permitted = append(permitted, f)
			continue
		}
		terms = terms && g.Refused(f) == TermsNotAccepted
	}
	if len(permitted) > 0 {
		return permitted, len(permitted) < len(answering), nil
	}
	if terms {
		return nil, false, ErrTermsNotAccepted
	}
	return nil, false, ErrNonePermitted
}

// Source is one source family's attribution, as a keyed answer carries it.
type Source struct {
	Family          string
	Domain          string
	Publisher       string
	AttributionText string
	Licence         string
	LicenceURL      string
	ShareAlike      bool
	ShareAlikeOffer *string
	TermsURL        *string
	// SourceURL is the page the source's own configuration names for the
	// family (its publisher's dataset or offer page), else the one the source
	// register names; nil when none is recorded.
	SourceURL *string
}

// Open is whether every key may read the source for every use, no terms to
// accept and no hold: only such a source may be answered under another
// one's name, for a key is then asked for that name alone.
func (t Terms) Open() bool {
	return t.HoldReason == "" && !t.AcceptanceRequired && t.Audience == AudiencePublic &&
		!slices.ContainsFunc([]UseClass{"consumer", "non_commercial", "commercial"}, func(c UseClass) bool { return !slices.Contains(t.UseClasses, c) })
}

// Answering returns the families of the register that answer for domain:
// the families that could answer a feature's question, sorted.
func Answering(register []Terms, domain string) []string {
	var out []string
	for _, t := range register {
		if t.Domain == domain {
			out = append(out, t.Family)
		}
	}
	slices.Sort(out)
	return out
}

// Pending returns the families among answering that are refused only because
// their terms are not accepted: such a family's items may be listed, without
// the data its terms protect (SEC-030).
func (g Gate) Pending(answering []string) []string {
	var out []string
	for _, f := range answering {
		if g.Refused(f) == TermsNotAccepted {
			out = append(out, f)
		}
	}
	return out
}

// Denied returns the families an instance's switches deny to every key
// under register: the disabled ones (sources.disabled) and, with
// termsGatedOff (sources.terms_gated_off), every family whose terms a
// person must accept, so one switch turns the Toll Collect SID's lorry-park
// occupancy off whatever families carry it (api#111 K5, B9).
func Denied(register []Terms, disabled []string, termsGatedOff bool) []string {
	out := slices.Clone(disabled)
	if !termsGatedOff {
		return out
	}
	for _, t := range register {
		if t.AcceptanceRequired && !slices.Contains(out, t.Family) {
			out = append(out, t.Family)
		}
	}
	return out
}

// SwitchedOff returns the families among answering that are in the key's
// plan and that this instance has switched off (Denied): their data is
// unavailable to every key, which an answer says apart from "no data"
// (api#111 K5, B9). A family outside the plan is not named: the key was
// never to read it, so the switch changes nothing for it.
func (g Gate) SwitchedOff(answering []string) []string {
	var out []string
	for _, f := range answering {
		if slices.Contains(g.off, f) {
			out = append(out, f)
		}
	}
	return out
}

// Catalogued returns the families among answering that a source list names
// although the key may not read them: for ViaFrei's own keys, the families of
// their plan whose terms are not reviewed yet, as the own catalogue lists them
// (the platform's coverage resource). No data of theirs is served to any key
// (SEC-030); any other key gets none.
func (g Gate) Catalogued(answering []string) []string {
	var out []string
	for _, f := range answering {
		if g.own && g.Refused(f) == Unreviewed {
			out = append(out, f)
		}
	}
	return out
}
