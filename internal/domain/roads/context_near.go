package roads

import (
	"maps"
	"slices"
	"time"

	"github.com/mavrovde/viafrei-api/internal/domain/geo"
	"github.com/mavrovde/viafrei-api/internal/domain/translation"
)

// The kinds of road context around a position.
const (
	ContextWinterService    = "winter_service"
	ContextLoadingZone      = "loading_zone"
	ContextPedestrianZone   = "pedestrian_zone_access"
	ContextTrafficSignal    = "traffic_signal"
	ContextSignalInstalled  = "signal_installation"
	ContextBorderCrossing   = "border_crossing"
	ContextWorksDetour      = "detour"
	ContextMotorwayDetour   = "motorway_detour"
	contextPreferPriority   = "priority_1"
	contextPreferPedestrian = "pedestrian_zone"
	contextPreferAcoustic   = "acoustic"
	contextPreferJunction   = "junction"
	contextPreferMotor      = "motor_vehicles"
)

// ContextNearRule is the rule of a kind around a position: how far, the
// variant named first and whether a name is named once however many pieces
// it has, and whether its total counts those names (CountNamed: streets and
// routes) or every entry (each loading bay, signal or entrance).
type ContextNearRule struct {
	Kind       string
	RadiusM    float64
	Prefer     string
	OnePerName bool
	CountNamed bool
	// Nearest lists the entries by their distance alone, no variant first,
	// not even one without a variant.
	Nearest bool
	// Limit is how many entries are listed; 0 the question's own.
	Limit int
}

// ContextRadii are the radii of the kinds around a position, in metres
// (roads.context_*_radius_m).
type ContextRadii struct {
	WinterService, LoadingZone, PedestrianZone, TrafficSignal, BorderCrossing, WorksDetour, MotorwayDetour int
}

// ContextNearRules are the kinds a road answer around a position names, in
// the order it names them.
func ContextNearRules(r ContextRadii) []ContextNearRule {
	return []ContextNearRule{
		{Kind: ContextWorksDetour, RadiusM: float64(r.WorksDetour), Prefer: contextPreferMotor, OnePerName: true, CountNamed: true},
		{Kind: ContextMotorwayDetour, RadiusM: float64(r.MotorwayDetour), OnePerName: true, CountNamed: true},
		{Kind: ContextWinterService, RadiusM: float64(r.WinterService), Prefer: contextPreferPriority, OnePerName: true, CountNamed: true},
		{Kind: ContextLoadingZone, RadiusM: float64(r.LoadingZone), OnePerName: true},
		{Kind: ContextPedestrianZone, RadiusM: float64(r.PedestrianZone), Prefer: contextPreferPedestrian},
		{Kind: ContextTrafficSignal, RadiusM: float64(r.TrafficSignal), Prefer: contextPreferAcoustic},
		{Kind: ContextSignalInstalled, RadiusM: float64(r.TrafficSignal), Prefer: contextPreferJunction},
		{Kind: ContextBorderCrossing, RadiusM: float64(r.BorderCrossing)},
	}
}

// ContextRuled reports whether a rule of ContextNearRules is of kind.
func ContextRuled(kind string) bool {
	return slices.ContainsFunc(ContextNearRules(ContextRadii{}), func(r ContextNearRule) bool { return r.Kind == kind })
}

// ContextOthers asks for the kinds no rule names, which the sources state
// themselves: at most Limit entries of each, within RadiusM metres where the
// source states no radius, and at most Max kinds.
type ContextOthers struct {
	RadiusM, Limit, Max int
	// Radii stand in for RadiusM for the kinds they name, which people travel
	// farther for.
	Radii map[string]int
	// Within, when set, is the radius of every kind, whatever a source states:
	// the question names it.
	Within int
}

// The kinds of places a source brings with it that other answers than the road
// context name too: the parking answer the first two, the what-is-around
// answer the rest and the bicycle stands.
const (
	ContextMotorhome       = "motorhome_parking"
	ContextBikeParking     = "bike_parking"
	ContextTaxiRank        = "taxi_rank"
	ContextMobilityStation = "mobility_station"
	ContextBikeService     = "bike_service"
)

// What a detour is: neither says that anybody is sent along it now.
const (
	// DetourStandby is a route signed for the case that a motorway is
	// closed.
	DetourStandby = "standby"
	// DetourDated is a route published for works, between the days it
	// states.
	DetourDated = "dated"
)

// DetourStateOf is what a context row of kind is as a detour; "" for a kind
// that is none.
func DetourStateOf(kind string) string {
	switch kind {
	case ContextMotorwayDetour:
		return DetourStandby
	case ContextWorksDetour:
		return DetourDated
	}
	return ""
}

// ContextQuery asks for the road context and the traffic cameras around At:
// at most Limit of each kind and of the cameras, the cameras within CameraM.
type ContextQuery struct {
	At      geo.Point
	Now     time.Time
	Rules   []ContextNearRule
	Limit   int
	CameraM float64
	Others  ContextOthers
	// Kinds are the kinds asked by name; none asks for every one. Rules holds
	// those of them that have a rule.
	Kinds []string
	// Street keeps the entries of the street of that name; empty keeps every
	// one. The cameras name no street and are answered either way.
	Street string
}

// ContextEntry is one entry of a kind around a position. Total and Variants
// count every entry of its kind in the radius.
type ContextEntry struct {
	Kind    string
	Family  string
	ID      string
	Variant *string
	Name    *string
	Ref     *string
	Detail  *string
	// DetailTranslation is Detail in the message language asked.
	DetailTranslation *translation.Result
	Facts             map[string]any
	At                geo.Point
	DistanceM         float64
	SeenAt            time.Time
	// ProviderUpdatedAt is the publisher's own date; nil when it states none.
	ProviderUpdatedAt *time.Time
	// ReadAt is when the source was last read with the entry in its list, also
	// when it answered that nothing had changed.
	ReadAt   time.Time
	Total    int
	Variants map[string]int
}

// ContextNamed reports whether the words of a kind's entries are the name of a
// place: a border crossing's, the street a motorway's detour is signed on.
func ContextNamed(kind string) bool {
	return kind == "border_crossing" || kind == "motorway_detour"
}

// Fact is the entry's published fact key as text; nil when it states none.
func (e ContextEntry) Fact(key string) *string {
	v, ok := e.Facts[key].(string)
	if !ok || v == "" {
		return nil
	}
	return &v
}

// loadingFacts are the facts of a loading zone every source states under one
// name: its length in metres, and whether only vehicles without emissions may
// use it.
var loadingFacts = []string{"length_m", "emission_free_only"}

// FactsOf are the facts of an entry of kind as answered: the publisher's as
// held, and for a loading zone its common facts, null when not published.
func (e ContextEntry) FactsOf(kind string) map[string]any {
	if kind != ContextLoadingZone {
		return e.Facts
	}
	out := map[string]any{}
	for _, k := range loadingFacts {
		out[k] = nil
	}
	maps.Copy(out, e.Facts)
	return out
}

// ContextGroup are the entries of one kind: within RadiusM metres, and called
// Name in Language, both nil when no source of its entries names it.
type ContextGroup struct {
	Kind     string
	RadiusM  int
	Name     *string
	Language *string
	Total    int
	Variants map[string]int
	Items    []ContextEntry
}

// ContextGroups groups the entries, read kind by kind, by kind.
func ContextGroups(rows []ContextEntry) []ContextGroup {
	out := []ContextGroup{}
	for _, r := range rows {
		if n := len(out); n == 0 || out[n-1].Kind != r.Kind {
			out = append(out, ContextGroup{Kind: r.Kind, Total: r.Total, Variants: r.Variants})
		}
		g := &out[len(out)-1]
		g.Items = append(g.Items, r)
	}
	return out
}

// TrafficCamera is a public traffic camera near a position.
type TrafficCamera struct {
	ID        string
	Family    string
	Label     *string
	At        geo.Point
	DistanceM int
	SeenAt    time.Time
	// ProviderUpdatedAt is the publisher's own date; nil when it states none.
	ProviderUpdatedAt *time.Time
	// ReadAt is when the source was last read with the entry in its list, also
	// when it answered that nothing had changed.
	ReadAt time.Time
}

// ContextNear is the read around a position.
type ContextNear struct {
	Rows         []ContextEntry
	Cameras      []TrafficCamera
	CamerasTotal int
}
