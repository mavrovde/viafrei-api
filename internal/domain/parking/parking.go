// Package parking is the parking context: parking sites near a position and
// the last reported occupancy of each.
package parking

import (
	"slices"
	"time"

	"github.com/mavrovde/viafrei-api/internal/domain/geo"
)

// Other is the value of every open enumeration for a stored code the service
// cannot map (ENV-051).
const Other = "other"

// Kind is the kind of a parking site.
type Kind string

// The known kinds.
const (
	KindGarage       Kind = "garage"
	KindLot          Kind = "lot"
	KindParkAndRide  Kind = "park_and_ride"
	KindOnStreet     Kind = "on_street"
	KindRestArea     Kind = "rest_area"
	KindTruckParking Kind = "truck_parking"
	KindOther        Kind = Other
)

// Kinds lists every kind an answer can carry.
var Kinds = []Kind{KindGarage, KindLot, KindParkAndRide, KindOnStreet, KindRestArea, KindTruckParking, KindOther}

// MapKind maps a stored kind code.
func MapKind(raw string) Kind { return mapCode(raw, Kinds[:6], KindOther) }

// State is the reported occupancy state of a site.
type State string

// The known occupancy states.
const (
	StateFree    State = "free"
	StateFilling State = "filling"
	StateFull    State = "full"
	StateClosed  State = "closed"
	StateUnknown State = "unknown"
	StateOther   State = Other
)

// States lists every occupancy state an answer can carry.
var States = []State{StateFree, StateFilling, StateFull, StateClosed, StateUnknown, StateOther}

// MapState maps a stored occupancy code.
func MapState(raw string) State { return mapCode(raw, States[:5], StateOther) }

func mapCode[T ~string](raw string, known []T, other T) T {
	if i := slices.Index(known, T(raw)); i >= 0 {
		return known[i]
	}
	return other
}

// Occupancy is the last reported occupancy of a site. Free and Total are nil
// where the source published none: an unknown count is never zero (ENV-041).
type Occupancy struct {
	Free, Total *int
	// Percent is the occupancy percentage as the source published it,
	// never computed from the counts; nil where it published none.
	Percent *float64
	State   State
	// ObservedAt is when the publisher states the report was made, else
	// when it was received.
	ObservedAt time.Time
	// Family is the source family of the report.
	Family string
	// Stale is set when the report is older than its family's own limit
	// (answers.Readings), else than three of its cadences
	// (UnknownStaleS when the family states none): a past report,
	// not the site's state now.
	Stale bool
	// UnchangedSince is the publisher's last stamp, for a source that stamps its
	// changes alone (answers.Readings): the figure is the same at least since
	// then, and ObservedAt is the receipt. Nil for every other report.
	UnchangedSince *time.Time
}

// Site is a parking site near the asked position.
type Site struct {
	ID        string
	Family    string
	Name      *string
	Operator  *string
	Kind      Kind
	Location  geo.Point
	DistanceM int
	// Road is the road the publisher files the site under; CapacityTruck
	// the lorry spaces its static data states (the site's own family, never
	// a report's), nil for none or 0.
	Road          *string
	CapacityTruck *int
	// Unranged is set when the site is stated without a distance, as the
	// platform states it: along a motorway (no point was asked), and a site
	// of a family whose terms need accepting (a Toll Collect site, which
	// the platform names beside its list, never by distance).
	Unranged bool
	// TermsRequired is set when the family's terms must be accepted before
	// its occupancy is given; the occupancy is then withheld.
	TermsRequired bool
	Occupancy     *Occupancy
	// Amenities are the amenities the site's own publisher states.
	Amenities Stated
	// StoredKind and ExternalID are the source's own kind and id, which the
	// twin rule reads.
	StoredKind string
	ExternalID *string
	// ShareAlike is set for a site of a share-alike database (CC BY-SA,
	// ODbL), which is never folded, compared or counted with the others.
	ShareAlike bool
	// Facts are what its publisher states of it beside its occupancy.
	Facts Facts
	// Also are the families of the twins this site stands for (FoldTwins),
	// credited beside it.
	Also []string
}

// Stated are the amenities a site's own publisher states it has and states
// it lacks; an amenity in neither is unknown.
type Stated struct {
	Present []string
	Absent  []string
}

// amenityOrder is the order the platform states amenities in.
var amenityOrder = []string{"toilet", "accessible_toilet", "shower", "restaurant", "snack", "cafe", "shop", "fuel", "charging", "drinking_water", "picnic", "playground", "wifi", "security"}

// StatedOf is the stated amenities from the stored lists, as the platform
// reads them: only the vocabulary's, in its order, once, and an amenity
// stated both present and absent only as present.
func StatedOf(present, absent []string) Stated {
	keep := func(v []string, skip []string) []string {
		out := []string{}
		for _, a := range amenityOrder {
			if slices.Contains(v, a) && !slices.Contains(skip, a) {
				out = append(out, a)
			}
		}
		return out
	}
	p := keep(present, nil)
	return Stated{Present: p, Absent: keep(absent, p)}
}

// Withheld returns the site as it is listed before its terms are accepted
// (SEC-030): without its occupancy, marked as needing the terms.
func (s Site) Withheld() Site {
	s.Occupancy = nil
	s.TermsRequired = true
	return s
}

// Scope counts the sites a road's list keeps over every page (#319): the
// sites, and those without a report of free spaces (none read, or one that
// states none; a report held back until terms are accepted is none read).
type Scope struct {
	Sites            int
	WithoutOccupancy int
}

// Query asks for parking sites near a position, or along a motorway.
type Query struct {
	At      geo.Point
	RadiusM int
	// Road, when set, asks for the sites along that motorway instead of
	// near At: the platform's corridor (CorridorM of the road's points, or
	// filed under the road by their source), in name order, with no distance.
	Road string
	// Nearest, with Road, orders and cuts the road's sites as the
	// platform's motorway page reads them (MOTORWAY_PARKING_SQL): the sites
	// filed under the road that no point of it is near first, then by the
	// distance to the nearest point, then by the facility's row; Limit cuts
	// that order.
	Nearest bool
	// SitesOnly, with Road and Nearest, says the caller reads the sites
	// alone: neither a site's occupancy nor the earliest future report is
	// looked for, and the read answers neither. The sites and their order
	// are those of the read that looks for both; it takes no FreeMin. With
	// a RadiusM, only the sites within it of At are read (0 = the road's).
	SitesOnly bool
	// Kind keeps only the sites whose source stores this kind (the
	// platform's car_park, park_and_ride or truck); empty keeps every kind.
	Kind string
	// Amenities keeps only the sites whose own publisher states all of them.
	Amenities []string
	// FreeMin keeps only sites whose live report has at least this many free
	// spaces; zero keeps every site.
	FreeMin int
	Limit   int
	// From is how many sites of the list come before the page.
	From int
	// CarParks asks for OpenStreetMap's car parks beside the list (OSMQuery
	// says which questions list them).
	CarParks bool
	// CarParksFrom is where the page of those car parks begins, in their list.
	CarParksFrom int
	// Around asks for the amenities near each listed site and the road
	// context near the place (ContextAsked says which questions read it).
	Around bool
	// Withheld are the families whose reports a read takes but must not
	// disclose (their terms are not accepted): a site whose newest report is
	// of one is listed without it (Site.Withheld); a free-space filter keeps
	// no such site, whatever its report says; the next report and a road's
	// scope read none of their reports.
	Withheld []string
	// Tables, for a read around a position, are the tables read: every
	// one (the zero value), those of no share-alike licence, or the
	// share-alike ones. A road read reads the platform's own table and the
	// sites only the SID's static offer carries.
	Tables Tables
	// ShareAlikeApart asks for the share-alike databases' sites apart from
	// the list, each family a block of its own (Around.ShareAlike), never
	// folded, compared or counted with the list.
	ShareAlikeApart bool
	// NearestCharging asks for the charging site nearest each listed site,
	// within ChargingRadiusM (Around.Charging).
	NearestCharging bool
	ChargingRadiusM int
	// Forecast asks for each listed site's own forecast, where its
	// publisher states one (Around.Forecasts).
	Forecast bool
}

// Circle tells whether q asks for the sites of one circle by their distance
// and kind alone, over every table: neither along a road nor filtered by
// free spaces or amenities. Such lists around one position are read
// together (Near).
func (q Query) Circle() bool {
	return q.Road == "" && q.FreeMin <= 0 && len(q.Amenities) == 0 && q.Tables == TablesAll
}

// Near is the list of one circle: its sites, nearest first, whether more lie
// in it, and the earliest report after the read's instant of any of them.
type Near struct {
	Sites []Site
	More  bool
	Next  *time.Time
}

// Cut keeps the first limit sites, and says whether there were more.
func (n *Near) Cut(limit int) {
	if len(n.Sites) > limit {
		n.Sites, n.More = n.Sites[:limit], true
	}
}

// Tables is a set of the parking tables, by licence.
type Tables int

// The sets: every table, those of no share-alike licence (the platform's
// own and the SID's), the share-alike ones (CC BY-SA, ODbL).
const (
	TablesAll Tables = iota
	TablesOwn
	TablesShareAlike
)

// TwinFetch is how many times the limit a list reads before its twins are
// folded (FoldSites) and it is cut to the limit.
const TwinFetch = 2

// UnknownStaleS is how old, in seconds, a report of a family that states
// no cadence may be before it is stale: three of the slowest cadence seen
// (600 s), as the platform's rule. It is also the maximum age the
// platform's parking registry gives MobiData BW's ParkAPI families
// (parkapi_bw_*), which the read contract holds no column for; like
// roads.PermitFamilies, it is kept here from that registry by hand.
const UnknownStaleS = 1800

// CorridorM is how far from one of a motorway's location-code points a
// facility is still on the motorway, in metres: the platform's corridor.
const CorridorM = 1500

// FilterKinds are the kinds a query can keep, as the platform's parking
// search names them; rest_area is accepted and answered unfiltered, because
// no source classifies a rest area.
var FilterKinds = []string{"car_park", "park_and_ride", "truck", "rest_area"}

// FilterKind is the stored kind a requested kind keeps; empty keeps every kind.
func FilterKind(asked string) string {
	if asked == "rest_area" {
		return ""
	}
	return asked
}

// Amenities is the amenity vocabulary of the platform's parking search.
var Amenities = []string{"toilet", "shower", "restaurant", "snack", "cafe", "shop", "fuel", "charging", "drinking_water", "picnic", "playground", "wifi", "security", "accessible_toilet"}
