package roads

import (
	"math"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/mavrovde/viafrei-api/internal/domain/answers"
	"github.com/mavrovde/viafrei-api/internal/domain/translation"
)

// What the motorway operator plans or recommends on a motorway, as the
// platform's motorway page says it (one statement, one judgement): the
// switched strategies (a strategy source's recommendation, in force at the
// instant) and the plans of the plans-only sources (in force now by their
// stated windows, or planned with their next window inside StrategyPlanDays),
// StrategyPlanMax rows a road at most with the rest counted. A source is
// read only while it is current; a stale one is named with its last check.
// Nothing here is read by a count or a lamp.

// LocatedByCode reports whether the source's rows are located through the
// location code list, which its own credit does not carry: the list is
// credited beside a row of its.
func LocatedByCode(family string) bool { return answers.Of(family).ByLocationCode }

// PlanReadFamilies are the sources a motorway's plans read: the strategy
// sources, then the plans-only ones.
func PlanReadFamilies() []string { return append(StrategyFamilies(), PlansOnlyFamilies()...) }

// EntryFacts are what a plan's record valid at its moment states: its
// location codes, its directions, its lanes, hard shoulder and speed limit,
// its management types, its works type and its line's two ends.
type EntryFacts struct {
	LcdFrom, LcdTo                           *int
	Senses                                   []string
	LanesRestricted, LanesTotal, LanesClosed *int
	HardShoulderClosed                       bool
	SpeedKmh                                 *int
	Management                               []string
	WorksType                                *string
	Ends                                     []LatLon
	// WorksTypeTranslation is WorksType as Plan's texts are translated.
	WorksTypeTranslation *translation.Result
}

// factNumber is a fact's number: a JSON number, or a string that is one.
func factNumber(v any) (float64, bool) {
	switch x := v.(type) {
	case float64:
		return x, !math.IsInf(x, 0) && !math.IsNaN(x)
	case string:
		if strings.TrimFunc(x, isJSSpace) == "" {
			return 0, false
		}
		f, err := strconv.ParseFloat(strings.TrimFunc(x, isJSSpace), 64)
		return f, err == nil && !math.IsInf(f, 0)
	}
	return 0, false
}

func factInt(v any) *int {
	f, ok := factNumber(v)
	if !ok {
		return nil
	}
	n := int(f)
	return &n
}

// factStrings are the non-blank strings of a list.
func factStrings(v any) []string {
	xs, _ := v.([]any)
	out := []string{}
	for _, x := range xs {
		if s, ok := x.(string); ok && jsTrim(s) != "" {
			out = append(out, s)
		}
	}
	return out
}

// factFlatStrings is one list out of a list of each record's list, or out
// of a flat list.
func factFlatStrings(v any) []string {
	xs, _ := v.([]any)
	out := []string{}
	for _, x := range xs {
		if inner, ok := x.([]any); ok {
			out = append(out, factStrings(inner)...)
		} else {
			out = append(out, factStrings([]any{x})...)
		}
	}
	return out
}

func uniqueStrings(xs []string) []string {
	out := []string{}
	for _, x := range xs {
		if !slices.Contains(out, x) {
			out = append(out, x)
		}
	}
	return out
}

var laneName = regexp.MustCompile(`^lane\d+$`)

// closedListed is how many lanes a closedLanes list names, each once; nil
// when it names none.
func closedListed(v any) *int {
	var lanes []string
	for _, l := range factStrings(v) {
		if laneName.MatchString(l) && !slices.Contains(lanes, l) {
			lanes = append(lanes, l)
		}
	}
	if len(lanes) == 0 {
		return nil
	}
	n := len(lanes)
	return &n
}

// lanesClosedOf is the lanes closed by the one lane rule: the lanes in use
// (listed, else none when the width is 0) taken from the total, else the
// closedLanes counted; nil when the lanes in use exceed the total.
func lanesClosedOf(total, inUseListed, width, listed *int) *int {
	var inUse *int
	if inUseListed != nil && *inUseListed > 0 {
		if total != nil && *inUseListed > *total {
			return nil
		}
		inUse = inUseListed
	} else if width != nil && *width == 0 {
		zero := 0
		inUse = &zero
	}
	if inUse != nil && total != nil {
		n := max(0, *total-*inUse)
		return &n
	}
	return listed
}

// lineEnds are a gml posList's first and last point.
func lineEnds(v any) []LatLon {
	s, ok := v.(string)
	if !ok {
		return []LatLon{}
	}
	parts := strings.FieldsFunc(jsTrim(s), isJSSpace)
	if len(parts) < 2 {
		return []LatLon{}
	}
	xs := make([]float64, len(parts))
	for i, p := range parts {
		f, err := strconv.ParseFloat(p, 64)
		if err != nil || math.IsInf(f, 0) {
			return []LatLon{}
		}
		xs[i] = f
	}
	first := LatLon{Lat: xs[0], Lon: xs[1]}
	if len(xs) < 4 {
		return []LatLon{first}
	}
	return []LatLon{first, {Lat: xs[len(xs)-2], Lon: xs[len(xs)-1]}}
}

// EntryFactsOf are the facts the statement read (nil: none asked). A value
// recorded before the lanes were read per record reads as it did.
func EntryFactsOf(j any) *EntryFacts {
	o, ok := j.(map[string]any)
	if !ok {
		return nil
	}
	var works *string
	if w, ok := o["works"].(string); ok && jsTrim(w) != "" {
		t := jsTrim(w)
		works = &t
	}
	total := factInt(o["total"])
	senses := factFlatStrings(o["sensesNow"])
	if len(senses) == 0 {
		senses = factStrings(o["senses"])
	}
	return &EntryFacts{
		LcdFrom: factInt(o["pri"]), LcdTo: factInt(o["sec"]), Senses: uniqueStrings(senses),
		LanesRestricted: factInt(o["restricted"]), LanesTotal: total,
		LanesClosed:        lanesClosedOf(total, factInt(o["inuse"]), factInt(o["width"]), closedListed(o["closed"])),
		HardShoulderClosed: o["shoulder"] == "closed", SpeedKmh: factInt(o["speed"]),
		Management: uniqueStrings(factFlatStrings(o["mgmt"])), WorksType: works, Ends: lineEnds(o["line"]),
	}
}

// Impact is one impact an entry states: its code, and for lanes how many of
// how many, for a speed limit its km/h.
type Impact struct {
	Code  string
	N, Of *int
	Kmh   *int
}

var obstructionTypes = []string{"accident", "vehicleObstruction", "generalObstruction", "animalPresenceObstruction", "environmentalObstruction", "infrastructureDamageObstruction"}

// RecordImpact is the impact a record states by its publisher's fields only:
// its management type, lanes, hard shoulder and speed limit, and its record
// type where that is itself the impact.
func RecordImpact(eventType *string, f *EntryFacts) []Impact {
	out := []Impact{}
	var m []string
	if f != nil {
		m = f.Management
	}
	has := func(x string) bool { return slices.Contains(m, x) }
	positive := func(n *int) bool { return n != nil && *n > 0 }
	switch {
	case has("roadClosed"):
		out = append(out, Impact{Code: "full_closure"})
	case has("carriagewayClosures") || has("laneOrCarriagewayClosed"):
		out = append(out, Impact{Code: "carriageway_closed"})
	case f != nil && positive(f.LanesClosed):
		out = append(out, Impact{Code: "lanes_closed", N: f.LanesClosed, Of: f.LanesTotal})
	case has("laneClosures") && f != nil && positive(f.LanesRestricted):
		out = append(out, Impact{Code: "lanes_closed", N: f.LanesRestricted, Of: f.LanesTotal})
	case f != nil && positive(f.LanesRestricted):
		out = append(out, Impact{Code: "lanes_restricted", N: f.LanesRestricted, Of: f.LanesTotal})
	}
	for _, c := range [][2]string{{"narrowLanes", "narrow_lanes"}, {"contraflow", "contraflow"}, {"singleAlternateLineTraffic", "alternate_one_lane"}} {
		if has(c[0]) {
			out = append(out, Impact{Code: c[1]})
		}
	}
	if f != nil && f.HardShoulderClosed {
		out = append(out, Impact{Code: "hard_shoulder_closed"})
	}
	if eventType != nil {
		switch {
		case *eventType == "reroutingManagement":
			out = append(out, Impact{Code: "detour_signed"})
		case *eventType == "abnormalTraffic":
			out = append(out, Impact{Code: "jam"})
		case slices.Contains(obstructionTypes, *eventType):
			out = append(out, Impact{Code: "danger"})
		}
	}
	if f != nil && f.SpeedKmh != nil && *f.SpeedKmh > 0 && *f.SpeedKmh < 130 {
		out = append(out, Impact{Code: "speed_limit", Kmh: f.SpeedKmh})
	}
	return out
}

// planTitleEnds are the two named ends of a planning title, "von X (AS)
// nach Y (AD)", the first such pair of its halves; nil when it names none.
var planTitleEnds = regexp.MustCompile(js(`\bvon\s+(.+?)\s+\(([^)]+)\)\s+nach\s+(.+?)\s+\(([^)]+)\)\s*`))

func titleEnds(title *string) []string {
	if title == nil {
		return nil
	}
	for _, half := range strings.Split(collapse(*title), " - ") {
		if m := planTitleEnds.FindStringSubmatch(half); m != nil {
			return []string{jsTrim(m[1]), jsTrim(m[3])}
		}
	}
	return nil
}

// PlacePlan places a plan on its motorway's register as the platform's
// entry rule does: by its location codes (a junction as it is, another
// point of the list projected on the line), else its point (or its line's
// ends) projected within onLineM, both placed by viafrei; else the two ends
// its title names, placed by the publisher; a plan in one direction is said
// in the direction of travel. Its map point is the stretch's middle (the
// plan's own point when it has exactly one and the stretch spans two
// junctions), else the plan's first point. Not placed otherwise.
func PlacePlan(r Register, at *LatLon, title *string, f *EntryFacts) Placement {
	var points []ll
	if at != nil {
		points = []ll{{at.Lat, at.Lon}}
	} else if f != nil {
		for _, e := range f.Ends {
			points = append(points, ll{e.Lat, e.Lon})
		}
	}
	points = slices.DeleteFunc(points, func(p ll) bool { return !finite(p.lat) || !finite(p.lon) })
	var first *LatLon
	if len(points) > 0 {
		first = &LatLon{points[0].lat, points[0].lon}
	}
	if len(r.Junctions) == 0 {
		return Placement{Point: first}
	}
	p := Placement{}
	if f != nil {
		var sides []int
		for _, code := range []*int{f.LcdFrom, f.LcdTo} {
			if code == nil {
				continue
			}
			if j := slices.IndexFunc(r.Junctions, func(j RegisterJunction) bool { return j.Code == *code }); j >= 0 {
				sides = append(sides, j)
				continue
			}
			if pt, ok := r.pointOf(*code); ok {
				if o, ok := r.project(pt); ok {
					for _, x := range []int{o.lo, o.hi} {
						if x >= 0 {
							sides = append(sides, x)
						}
					}
				}
			}
		}
		if len(sides) > 0 {
			p = r.place(slices.Min(sides), slices.Max(sides))
		}
	}
	if !p.Placed() {
		p = r.placeOn(points, nil)
	}
	p.By = "viafrei"
	if !p.Placed() {
		p = r.placeOn(nil, titleEnds(title))
		p.By = "publisher"
	}
	if !p.Placed() {
		return Placement{Point: first}
	}
	if len(points) == 1 && p.lo != p.hi {
		p.Point = first
	} else {
		p.Point = &LatLon{(p.From.Lat + p.To.Lat) / 2, (p.From.Lon + p.To.Lon) / 2}
	}
	if f != nil && len(r.Junctions) > 1 && !slices.Contains(f.Senses, "both") &&
		slices.Contains(f.Senses, "negative") && !slices.Contains(f.Senses, "positive") {
		p.From, p.To = p.To, p.From
	}
	return p
}

func finite(x float64) bool { return !math.IsNaN(x) && !math.IsInf(x, 0) }

// pointOf is the point of the register's line a location code names.
func (r Register) pointOf(code int) (ll, bool) {
	for _, chain := range r.Line {
		for _, pt := range chain {
			if pt.Code == code {
				return ll{pt.Lat, pt.Lon}, true
			}
		}
	}
	return ll{}, false
}

// Plan is one plan of a plans-only source: never in place, "laut Planung
// jetzt" when Now, else planned with its window. Where is its section, else
// its works name, cleaned and never the bare road number; Title its works
// name verbatim; MoreWindows how many windows follow the one given.
type Plan struct {
	Road, Family, ID string
	// Origins are the authors a relay names by the publication (RelayedFrom).
	Origins          []string
	Where            *string
	From, To         *time.Time
	Now              bool
	EventType, Title *string
	At               *LatLon
	// ByCode is true when At is the point of the location code the publisher
	// gives, not a place it states.
	ByCode bool
	Facts  *EntryFacts
	// WordsPhase is the phase of the works its record is of (WordsPhase).
	WordsPhase  *WordsPhase
	MoreWindows int
	Impact      []Impact
	Place       Placement
	What        What
	Direction   PlanDirection
	// Where and Title in the message language asked; nil when none is asked
	// or the source may not be translated.
	WhereTranslation, TitleTranslation *translation.Result
}

// MotorwayPlans is one motorway's switched strategies and plans: More the
// plans counted beyond those listed, Stale the sources read that were not
// current, Placed whether a plan was placed on the register.
type MotorwayPlans struct {
	Strategies []Strategy
	Plans      []Plan
	More       int
	Stale      []SourceCheck
	Placed     bool
}

// PlanWhereOf is where a plan is in its publisher's words: its section,
// else its works name, cleaned; never the bare road number.
func PlanWhereOf(section, name *string, road string) *string {
	for _, t := range []*string{section, name} {
		c := CleanRoadEntryText(t, "")
		if c != nil && jsTrim(*c) != "" && strings.Join(strings.FieldsFunc(*c, isJSSpace), "") != road {
			return c
		}
	}
	return nil
}

// MotorwayPlansOf judges one motorway's rows: the strategies in force
// (StrategiesOf), the plans with their place on reg (nil: none placed) and
// the plans counted beyond those listed.
func MotorwayPlansOf(rows []StrategyRow, stale []SourceCheck, reg *Register) MotorwayPlans {
	out := MotorwayPlans{Strategies: StrategiesOf(rows), Plans: []Plan{}, Stale: nonNil(stale)}
	counted := 0
	for _, r := range rows {
		if answers.Of(r.Family).Strategy || !plansOnly(answers.Of(r.Family)) {
			continue
		}
		p := Plan{Road: r.Road, Family: r.Family, Origins: RelayedFrom(r.Family, r.PublicationID), ID: r.SourceID + "#" + r.PublicationID, Where: PlanWhereOf(r.Section, r.Name, r.Road),
			From: r.WindowFrom, To: r.WindowTo, Now: r.NowInForce, EventType: r.EventType, Title: r.Name, Facts: EntryFactsOf(r.Facts), WordsPhase: r.WordsPhase}
		if r.Lat != nil && r.Lon != nil {
			p.At, p.ByCode = &LatLon{Lat: *r.Lat, Lon: *r.Lon}, r.ByCode
		}
		if r.Windows != nil {
			p.MoreWindows = max(0, *r.Windows-1)
		}
		p.Impact = RecordImpact(p.EventType, p.Facts)
		on := Register{}
		if reg != nil {
			on = *reg
		}
		p.Place = PlacePlan(on, p.At, p.Title, p.Facts)
		out.Placed = out.Placed || p.Place.Placed()
		var works *string
		var senses []string
		if p.Facts != nil {
			works, senses = p.Facts.WorksType, p.Facts.Senses
		}
		p.What = WhatOf(p.EventType, p.Title, works, r.Road).withoutStretch(p.Place)
		p.Direction = planDirection(reg, senses)
		out.Plans = append(out.Plans, p)
		if r.OnRoad != nil {
			counted = max(counted, *r.OnRoad)
		}
	}
	out.More = max(0, counted-len(out.Plans))
	return out
}

// MotorwayPlansRead is what the store reads for a motorway's plans: the
// statement's rows of the current sources, the sources not current, and the
// road's register (nil when not asked or the road has none).
type MotorwayPlansRead struct {
	Rows     []StrategyRow
	Stale    []SourceCheck
	Register *Register
}
