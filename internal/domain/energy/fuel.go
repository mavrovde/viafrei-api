package energy

import (
	"cmp"
	"slices"
	"strings"
	"time"

	"golang.org/x/text/collate"
	"golang.org/x/text/language"

	"github.com/mavrovde/viafrei-api/internal/domain/geo"
	"github.com/mavrovde/viafrei-api/internal/domain/openinghours"
	"github.com/mavrovde/viafrei-api/internal/domain/placefacts"
)

// The fuel domain (FR-ENERGY): filling stations and their prices.

// Fuels are the grades a fuel answer asks for.
var Fuels = []string{"e5", "e10", "diesel"}

// MaxFuelRadiusM is the provider's ceiling on a fuel search's radius: the
// circle in which a coverage read looks for the nearest priced station.
const MaxFuelRadiusM = 25000

// The coverage states of a fuel area, as the platform's fuel surfaces name
// them: no station held within the radius and none priced within the
// ceiling; none held within the radius but one priced within the ceiling;
// a station held within the radius.
const (
	CoverageUnknown      = "unknown"
	CoveragePricedBeyond = "priced_beyond"
	CoverageHeld         = "held"
)

// FuelCoverage is what we hold around a fuel search's position, whatever its
// filters but the grade: the stations within the radius, priced or not; the
// metres to the nearest station with a price for the grade (any grade when
// none was asked) within MaxFuelRadiusM, nil for none; and the stations
// within the radius with no price for the grade reported within the fresh
// window (zero when no grade was asked).
type FuelCoverage struct {
	StationsInRadius int
	NearestPricedM   *float64
	WithoutCurrent   int
}

// CoverageOf is the coverage of stations read whole, those of a town: how many
// have no price for the grade q asks reported within its fresh window at now.
func CoverageOf(stations []FuelStation, q FuelQuery, now time.Time) FuelCoverage {
	c := FuelCoverage{StationsInRadius: len(stations)}
	for _, s := range stations {
		if p := s.Price(q.Fuel); q.Fuel != "" && (p == nil || !p.Current(now, q.Fresh)) {
			c.WithoutCurrent++
		}
	}
	return c
}

// State is the coverage state, the platform's one classification: held
// when a station is held within the radius, else priced_beyond when one is
// priced within the ceiling, else unknown.
func (c FuelCoverage) State() string {
	switch {
	case c.StationsInRadius > 0:
		return CoverageHeld
	case c.NearestPricedM != nil:
		return CoveragePricedBeyond
	}
	return CoverageUnknown
}

// FuelSorts are the orders of a fuel answer.
var FuelSorts = []string{"distance", "price", "name"}

// FuelPrice is the newest price a station reported for one grade.
type FuelPrice struct {
	Product    string
	Price      float64
	ObservedAt time.Time
	// Open is the open state the station reported with the price; nil when
	// it stated none.
	Open *bool
}

// Current says whether the price is current at now, under a window: an
// older one is the last known price, listed but never ranked.
func (p FuelPrice) Current(now time.Time, window time.Duration) bool {
	return p.ObservedAt.After(now.Add(-window))
}

// FuelStation is a filling station with its newest price per grade.
type FuelStation struct {
	ID        string
	Name      *string
	Brand     *string
	Location  geo.Point
	DistanceM int
	// Open is the station's reported state: open, closed or unknown. The
	// answer states the published hours' state instead (OpenStateAt), as the
	// platform does; the reported one is kept for the reader that has no hours.
	Open string
	// OpenObservedAt is when the station reported Open: the newest price
	// observation that stated it; nil when none did.
	OpenObservedAt *time.Time
	// Hours are the published opening hours.
	Hours  openinghours.Hours
	Prices []FuelPrice
	Family string
	// Address is its published address, as its page states it.
	Address Address
	// Slug is the page slug assigned to it; nil when none is.
	Slug *string
}

// Price is the station's price for a grade, or nil.
func (s FuelStation) Price(product string) *FuelPrice {
	for i := range s.Prices {
		if s.Prices[i].Product == product {
			return &s.Prices[i]
		}
	}
	return nil
}

// OpenStateAt is open, closed or unknown at at, from the published hours,
// their exceptions and the public holidays of its Land (openinghours): open
// when the hours have the station open; closed when they were read and have
// it shut; unknown otherwise (no hours, none for that day, or hours that could
// not be read).
func (s FuelStation) OpenStateAt(at time.Time) string {
	return s.Hours.StateAt(at)
}

// Label is how a person reads the station: its name, else its brand, else
// its id.
func (s FuelStation) Label() string {
	switch {
	case s.Name != nil && *s.Name != "":
		return *s.Name
	case s.Brand != nil && *s.Brand != "":
		return *s.Brand
	}
	return s.ID
}

// FuelQuery asks for the filling stations within RadiusM of At: of a grade
// (empty: any), a brand and a name (empty: any; a part of it, any case),
// open now only, in an order, at most Limit.
type FuelQuery struct {
	At      geo.Point
	RadiusM int
	// AGS asks for the stations of a whole Gemeinde by its key instead of those
	// within RadiusM of At.
	AGS     string
	Fuel    string
	Brand   string
	Name    string
	OpenNow bool
	// OpenAt keeps the stations the published hours have open at that
	// Berlin time (openinghours.ResolveOpenAt); WholeDay those open around the clock.
	OpenAt   string
	WholeDay bool
	Sort     string
	Limit    int
	// Window is how long a reported price is ranked by price at all.
	Window time.Duration
	// Coverage asks for the coverage read (FuelCoverage) where the
	// platform reads it: on every answer ordered by price (its cheapest-fuel
	// search), else on an empty one (its filling-station search). Its
	// stations without a current price are counted over Fresh.
	Coverage bool
	// Fresh is how long a reported price is stated current, the price cache
	// window: by price, every such price is ranked before any older one, so
	// an old price never takes a current one's place in the limit.
	Fresh time.Duration
	// HideClosed leaves out of a list by price the stations whose asked
	// grade's newest price came with a closed report: the site's answer
	// (the scope site, api#345). Every other key's list ranks them as the
	// MCP capability does.
	HideClosed bool
}

// FuelAnswer is the stations shown and how many the open filter left out.
type FuelAnswer struct {
	Stations []FuelStation
	// Matched is how many stations the filters kept, before the limit.
	Matched int
	// DroppedClosed and DroppedUnknown count the stations the open filter
	// left out: reported closed, and with no reported state. With
	// HideClosed, DroppedClosed also counts, by price, the stations whose
	// asked grade's newest price came with a closed report.
	DroppedClosed  int
	DroppedUnknown int
	// DroppedNotWholeDay counts the stations WholeDay left out.
	DroppedNotWholeDay int
	// OpenAt is the instant OpenAt named, when asked.
	OpenAt *time.Time
}

// RankFuel is the answer to q from the stations within its radius, nearest
// first, as the platform's filling-station search ranks them: the grade,
// brand and name filters, the open filter, then the order — by distance; by
// name, as German sorts it; or by price, every price reported inside Fresh
// cheapest first, then those inside Window cheapest first, then the last
// known ones, nearest first.
func RankFuel(stations []FuelStation, q FuelQuery, now time.Time) FuelAnswer {
	out := FuelAnswer{Stations: []FuelStation{}}
	brand, name := strings.ToLower(q.Brand), strings.ToLower(q.Name)
	if q.OpenAt != "" {
		if at, ok := openinghours.ResolveOpenAt(q.OpenAt, now); ok {
			out.OpenAt = &at
		}
	}
	for _, s := range stations {
		if q.Fuel != "" && s.Price(q.Fuel) == nil {
			continue
		}
		if brand != "" && (s.Brand == nil || !strings.Contains(strings.ToLower(*s.Brand), brand)) {
			continue
		}
		if name != "" && !contains(s.Name, name) && !contains(s.Brand, name) {
			continue
		}
		if q.WholeDay && (s.Hours.WholeDay == nil || !*s.Hours.WholeDay) {
			out.DroppedNotWholeDay++
			continue
		}
		// open_now and open_at are one filter, as on the platform: the
		// published hours at the instant asked (open_at, else now).
		if q.OpenNow || out.OpenAt != nil {
			switch s.OpenStateAt(openAt(out.OpenAt, now)) {
			case "open":
			case "closed":
				out.DroppedClosed++
				continue
			default:
				out.DroppedUnknown++
				continue
			}
		}
		// The site's list by price ranks the cheapest places to fill up
		// now: a station whose asked grade's newest price came with a
		// closed report has no price to fill up at there, so it is left out
		// and counted with the closed ones, never ranked among the cheapest
		// nor taking a place of the limit (api#345).
		if q.HideClosed && q.Sort == "price" && q.Fuel != "" {
			if state, _ := Reported([]FuelPrice{*s.Price(q.Fuel)}); state == "closed" {
				out.DroppedClosed++
				continue
			}
		}
		out.Stations = append(out.Stations, s)
	}
	german := collate.New(language.German) // one per sort, not per comparison; never shared
	slices.SortStableFunc(out.Stations, func(a, b FuelStation) int {
		switch q.Sort {
		case "name":
			return german.CompareString(a.Label(), b.Label())
		case "price":
			pa, pb := a.Price(q.Fuel), b.Price(q.Fuel)
			ta, tb := q.priceTier(pa, now), q.priceTier(pb, now)
			if c := cmp.Compare(ta, tb); c != 0 {
				return c
			}
			if ta < tierLastKnown {
				if c := cmp.Compare(pa.Price, pb.Price); c != 0 {
					return c
				}
			}
		}
		return cmp.Compare(a.DistanceM, b.DistanceM)
	})
	out.Matched = len(out.Stations)
	if len(out.Stations) > q.Limit {
		out.Stations = out.Stations[:q.Limit]
	}
	return out
}

// The tiers of a list by price, in its order.
const (
	tierFresh = iota
	tierRanked
	tierLastKnown
)

// priceTier is the tier p stands in at now; a station with no price stands
// with the last known ones.
func (q FuelQuery) priceTier(p *FuelPrice, now time.Time) int {
	switch {
	case p != nil && p.Current(now, q.Fresh):
		return tierFresh
	case p != nil && p.Current(now, q.Window):
		return tierRanked
	}
	return tierLastKnown
}

// openAt is the instant an answer states the open state at: the one open_at
// named, else now.
func openAt(named *time.Time, now time.Time) time.Time {
	if named != nil {
		return *named
	}
	return now
}

func contains(s *string, part string) bool {
	return s != nil && strings.Contains(strings.ToLower(*s), part)
}

// Reported is the open state the newest price observation stated, open or
// closed, and its time, as today's cheapest-fuel line states it ("open when
// last seen, as of"); unknown and nil when no observation stated one.
func Reported(prices []FuelPrice) (string, *time.Time) {
	var at *time.Time
	state := "unknown"
	for i := range prices {
		p := &prices[i]
		if p.Open == nil || (at != nil && !p.ObservedAt.After(*at)) {
			continue
		}
		at, state = &p.ObservedAt, "closed"
		if *p.Open {
			state = "open"
		}
	}
	return state, at
}

// MaxOSMFuel is the most OpenStreetMap stations without a price an answer
// lists, as today's (OSM_FUEL_MAX).
const MaxOSMFuel = 5

// OSMFuelStation is an OpenStreetMap filling station no priced station stands
// hold: no id, no state, no grade, no price.
type OSMFuelStation struct {
	Name      *string
	Brand     *string
	Address   Address
	Location  geo.Point
	DistanceM int
	Family    string
	// Key is the place's key, Operator who runs it and Facts what it states
	// of itself.
	Key      int64
	Operator *string
	Facts    placefacts.Facts
	// NearStreet, for one without a name and a street, is the street nearest
	// it; nil when none is known.
	NearStreet *string
}
