// Package energy is the charging context: charging sites near a position,
// their charge points and the last reported availability of each.
package energy

import (
	"slices"
	"time"

	"github.com/mavrovde/viafrei-api/internal/domain/geo"
	"github.com/mavrovde/viafrei-api/internal/domain/placefacts"
)

// Other is the value of every open enumeration for a stored code the service
// cannot map (ENV-051): a raw storage code never reaches an answer.
const Other = "other"

// Access says who may use a charging site.
type Access string

// The known access values.
const (
	AccessPublic     Access = "public"
	AccessRestricted Access = "restricted"
	AccessUnknown    Access = "unknown"
	AccessOther      Access = Other
)

// Accesses lists every access value an answer can carry.
var Accesses = []Access{AccessPublic, AccessRestricted, AccessUnknown, AccessOther}

// MapAccess maps a stored access code.
func MapAccess(raw string) Access {
	return mapCode(raw, Accesses[:3], AccessOther)
}

// Current is the kind of current a charge point delivers.
type Current string

// The known currents.
const (
	CurrentAC    Current = "ac"
	CurrentDC    Current = "dc"
	CurrentOther Current = Other
)

// Currents lists every current an answer can carry.
var Currents = []Current{CurrentAC, CurrentDC, CurrentOther}

// MapCurrent maps a stored current code; nil (not published) stays nil.
func MapCurrent(raw *string) *Current {
	if raw == nil {
		return nil
	}
	c := mapCode(*raw, Currents[:2], CurrentOther)
	return &c
}

// State is the reported availability of a charge point.
type State string

// The known availability states.
const (
	StateAvailable State = "available"
	StateOccupied  State = "occupied"
	// StateReserved stays in the open enumeration, because removing a value
	// a response may carry is a breaking change (VER-002), but it is never
	// sent: a reserved report is answered occupied (MapState).
	StateReserved   State = "reserved"
	StateOutOfOrder State = "out_of_order"
	StateUnknown    State = "unknown"
	StateOther      State = Other
	// StateStale is the state of a report too old to count (Availability.Live):
	// an answer states it instead of the reported code. No stored code maps
	// to it.
	StateStale State = "stale"
)

// States lists every availability state of the contract. reserved, unknown
// and other stay in the enum but are never sent: MapState answers reserved
// occupied, and a report of unknown or other says nothing
// (Availability.Says), so its point is answered as availability: null.
var States = []State{StateAvailable, StateOccupied, StateReserved, StateOutOfOrder, StateUnknown, StateOther, StateStale}

// MapState maps a stored availability code; reserved is answered occupied.
func MapState(raw string) State {
	// A reserved point is not free to charge at, so it is answered
	// occupied: the MCP capability's rule (#18). No answer states reserved.
	if raw == string(StateReserved) {
		return StateOccupied
	}
	return mapCode(raw, States[:5], StateOther)
}

func mapCode[T ~string](raw string, known []T, other T) T {
	if i := slices.Index(known, T(raw)); i >= 0 {
		return known[i]
	}
	return other
}

// Availability is the last reported state of a charge point.
type Availability struct {
	State State
	// ObservedAt is when the service received the report: the age limits
	// (Live) are measured from it.
	ObservedAt time.Time
	// StatedAt is the time the source states for the report, its
	// publication's, else its record's; nil when it states none.
	StatedAt *time.Time
	// Family is the source family of the report.
	Family string
}

// StatusLimit is how old a report may be and still count: the shorter of
// the status age limit (charging.status_max_age, the MCP capability's own
// limit) and the design threshold of the report's family. This is the MCP
// capability's rule for a point's status: a report older than either is
// stale.
func StatusLimit(maxAge, staleAfter time.Duration) time.Duration {
	return min(maxAge, staleAfter)
}

// ReportedAt is the time an answer gives for the report: the source's own,
// never later than its receipt (a source's clock may run ahead), and the
// receipt when the source states none.
func (a Availability) ReportedAt() time.Time {
	if a.StatedAt != nil && a.StatedAt.Before(a.ObservedAt) {
		return *a.StatedAt
	}
	return a.ObservedAt
}

// Says reports whether the report states anything: a report of unknown, or
// of a code the service cannot map (other), says nothing about the point and
// is answered as no report at all. The MCP capability's rule: a status whose
// own word is unknown is no status, stale or otherwise.
func (a Availability) Says() bool {
	return a.State != StateUnknown && a.State != StateOther
}

// Live reports whether the report still counts at now: no older than limit
// (StatusLimit). A report exactly at the limit is live.
func (a Availability) Live(now time.Time, limit time.Duration) bool {
	return now.Sub(a.ObservedAt) <= limit
}

// Shown is the state an answer states at now: the reported one while the
// report is live, StateStale once it is not.
func (a Availability) Shown(now time.Time, limit time.Duration) State {
	if a.Live(now, limit) {
		return a.State
	}
	return StateStale
}

// ChargePoint is one point of a site.
type ChargePoint struct {
	ID           string
	Current      *Current
	MaxPowerKw   *float64
	Availability *Availability
	// ConnectorTypes are the plug values the source publishes for the point,
	// as published.
	ConnectorTypes []string
	// Terms are the terms (Terms) the register states the point meets;
	// TermsSaid those it states either way (a term in neither is not
	// stated).
	Terms, TermsSaid []string
	// FurtherFee is set when the source publishes a fee above zero beside the
	// price per kWh: a minute, a session, or for the time the point is taken.
	FurtherFee bool
	// Prices are the point's published prices; nil for none.
	Prices *Prices
	// Ranking is its price as an order by price compares it; nil in any other.
	Ranking *Ranking
}

// Indexed is whether the question is answered from the index of all charging
// places (Index) instead of the read around a position: one about a whole town,
// in an order other than the distance, of one class of points, or by pages.
func (q Query) Indexed() bool {
	return q.AGS != "" || q.Sort != "" && q.Sort != SortDistance || q.Class != "" || q.Paged
}

// Site is a charging site near the asked position.
type Site struct {
	ID        string
	Family    string
	Name      *string
	Operator  *string
	Access    Access
	Location  geo.Point
	DistanceM int
	Points    []ChargePoint
	// Address is the postal address its operator publishes.
	Address Address
	// Slug is the page slug of its place (the record the platform's charging
	// page of its source and coordinate stands for); nil when none is assigned.
	Slug *string
	// Best is the lowest price of its points an order by price compares; nil
	// when it compares none, and in any other order.
	Best *BestPrice
	// Bay is the tally of the on-street EV bays beside it whose sensors
	// report; nil when none is near or none was read.
	Bay *Bay
	// Facts are what the site's publisher states of it as a whole: hours, the
	// operator's telephone line, access for wheelchairs, means of payment.
	Facts placefacts.Facts
	// SourceVersion is the publication the site was last read from, as its
	// source states it: a time or a date; nil when it states none.
	SourceVersion *string
	// Ended is set when its publisher ended its source and it still
	// answers in the source's grace window; nil else.
	Ended *SourceEnded
	// LastReported is when its source last listed it, once it does no longer
	// and still answers its page (pages.gone_after); nil while it lists it.
	LastReported *time.Time
}

// SourceEnded is an ended source's answer: when it last published.
type SourceEnded struct {
	// LastBodyAt is the source's last body read; nil when none is known.
	LastBodyAt *time.Time
}

// EndSources marks the sites of the sources ended (retired and answering
// at now, SourceRegister.Ended), as the platform's charging card does: such
// a site states where and what, never whether a point is free (no report
// of any family stands for its points), carries no page slug and the date
// its source last published (lastBody, by source), and yields endedYieldM
// in the order, which stays by distance otherwise.
func EndSources(sites []Site, ended map[string]bool, lastBody map[string]time.Time) {
	MarkEnded(sites, ended, lastBody)
	slices.SortStableFunc(sites, func(a, b Site) int { return a.rankM() - b.rankM() })
}

// MarkEnded is EndSources for sites in another order, which stays.
func MarkEnded(sites []Site, ended map[string]bool, lastBody map[string]time.Time) {
	for i := range sites {
		s := &sites[i]
		if !ended[s.Family] {
			continue
		}
		s.Ended = &SourceEnded{}
		if t, ok := lastBody[s.Family]; ok {
			s.Ended.LastBodyAt = &t
		}
		s.Slug = nil
		for k := range s.Points {
			s.Points[k].Availability = nil
		}
	}
}

// rankM is the distance a site is ordered by: an ended source's yields.
func (s Site) rankM() int {
	if s.Ended != nil {
		return s.DistanceM + endedYieldM
	}
	return s.DistanceM
}

// BayReachM is how near a site an on-street EV bay is its bay, as the
// platform's charging card counts it (BAY_AT_CHARGER_M).
const BayReachM = 25

// Bay is the tally of the on-street EV bays beside a charging site whose
// sensors report, as the platform's charging card counts them (tallyBays):
// each bay counted at the site it is nearest to; a bay whose newest reading
// is not current is unknown, never free.
type Bay struct {
	Sensors, Free, Occupied int
	// AsOf is the newest current reading; nil when none is current.
	AsOf *time.Time
	// Until is when the oldest current reading stops being current; nil
	// when none is current.
	Until *time.Time
	// Families are the families of the bays tallied.
	Families []string
}

// Unknown is how many of the bays have no current reading.
func (b Bay) Unknown() int { return b.Sensors - b.Free - b.Occupied }

// Families returns the source family of the site and of every availability
// report it carries that says something (Availability.Says): the families
// that contributed a fact, which the answer credits and the licence gate's
// post-check verifies. A report that says nothing is answered as no report,
// so its family contributed nothing (the MCP capability's rule).
func (s Site) Families() []string {
	out := []string{s.Family}
	for _, p := range s.Points {
		if p.Availability != nil && p.Availability.Says() {
			out = append(out, p.Availability.Family)
		}
	}
	return out
}

// Summary sums up a site's points.
type Summary struct {
	ChargePoints int
	// AvailableNow counts the points whose live report is available; nil
	// when no point has a live report.
	AvailableNow *int
	// MaxPowerKw is the highest power of any point; nil when none is known.
	MaxPowerKw *float64
}

// Summarise sums up the site at now. A report counts while it says something
// (Availability.Says) and is live (Availability.Live) by the limit of the
// report's own family, which may differ from the site's; an older one is
// shown on its point as stale and not counted.
func (s Site) Summarise(now time.Time, limit func(family string) time.Duration) Summary {
	out := Summary{ChargePoints: len(s.Points)}
	for _, p := range s.Points {
		if a := p.Availability; a != nil && a.Says() && a.Live(now, limit(a.Family)) {
			n := 0
			if out.AvailableNow != nil {
				n = *out.AvailableNow
			}
			if a.State == StateAvailable {
				n++
			}
			out.AvailableNow = &n
		}
		if p.MaxPowerKw != nil && (out.MaxPowerKw == nil || *p.MaxPowerKw > *out.MaxPowerKw) {
			out.MaxPowerKw = p.MaxPowerKw
		}
	}
	return out
}

// AccessFilter is the access the caller asks for.
type AccessFilter string

// The access filters.
const (
	FilterPublic     AccessFilter = "public"
	FilterRestricted AccessFilter = "restricted"
	FilterAll        AccessFilter = "all"
)

// Codes returns the access values a filter keeps; nil keeps every site.
func (f AccessFilter) Codes() []Access {
	if f == FilterAll {
		return nil
	}
	return []Access{Access(f)}
}

// Query asks for charging sites near a position.
type Query struct {
	At      geo.Point
	RadiusM int
	// MinKw keeps sites with at least one point of at least this power, and
	// of each site only those points.
	MinKw  float64
	Access AccessFilter
	// Filter narrows the points and sites further (the platform's filter).
	Filter Filter
	Limit  int
	// AGS asks for the sites of a whole Gemeinde by its key instead of those
	// within RadiusM of At.
	AGS string
	// Sort is the order (ChargingSorts); empty is by distance. Class keeps the
	// points of one class (empty: every point); an order by price needs one.
	Sort  string
	Class PowerClass
	// Paged asks for a page of the order by a cursor, Offset is how many of its
	// sites come before the answer's.
	Paged  bool
	Offset int
	// SiteID, when set, reads that one site by its id instead of the sites
	// within the radius of At (the site's own page).
	SiteID string
	// PageSlugs reads each site's page slug (Site.Slug): the site's answer
	// alone (the scope site), a read of its own, so no other key's read
	// pays for it.
	PageSlugs bool
	// ClosedSince lets the one site of SiteID also be one closed at or after
	// it, with its last facts (Site.LastReported); zero: an open one alone.
	ClosedSince time.Time
}
