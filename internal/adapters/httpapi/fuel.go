package httpapi

import (
	"context"
	"math"
	"slices"
	"strconv"
	"sync"
	"time"

	"github.com/danielgtaylor/huma/v2"

	"github.com/mavrovde/viafrei-api/internal/app/features"
	"github.com/mavrovde/viafrei-api/internal/domain/access"
	"github.com/mavrovde/viafrei-api/internal/domain/energy"
	"github.com/mavrovde/viafrei-api/internal/domain/limits"
	"github.com/mavrovde/viafrei-api/internal/domain/openinghours"
)

// The filling-station operation (FR-ENERGY).

// The defaults of a fuel search, inside the provider's own ceiling of 25 km
// and ten stations.
const (
	fuelDefaultRadiusM = 5000
	fuelDefaultLimit   = 5
	// fuelConsumerLimit is the most stations one list may hold for a key:
	// the provider's terms cap a consumer list at 10.
	fuelConsumerLimit = 10
	// siteFuelLimit is the most stations one list may hold for a key with
	// the scope site (api#345, the data steward's ruling of 2026-12-01): the
	// current site renderer considers this many stations around a page
	// (its FUEL_STATIONS_CONSIDERED, 25) and states only its own summary of
	// them, never the list. The allowance holds only inside
	// siteFuelRadiusM, and the areas a key reads with it are bounded per
	// minute (fuel.site_areas_per_minute).
	siteFuelLimit = 25
	// siteFuelRadiusM is the widest radius a list of more than
	// fuelConsumerLimit stations may cover.
	siteFuelRadiusM = 10000
)

// FuelInput is the input of listFuelOptions.
type FuelInput struct {
	TownOrPosition
	RadiusM  int    `query:"radius_m" minimum:"1000" maximum:"25000" doc:"Search radius in metres (1000 to 25000, the provider's ceiling); default 5000. Not with ags."`
	Fuel     string `query:"fuel" enum:"e5,e10,diesel" doc:"Only stations with a price for this grade. Required with sort=price."`
	Brand    string `query:"brand" maxLength:"60" doc:"Only stations of this brand: a part of it, any case."`
	Name     string `query:"name" maxLength:"60" doc:"Only stations whose name or brand holds this text, any case."`
	OpenNow  bool   `query:"open_now" doc:"Only stations reported open now; meta.query counts those left out as closed and as of unknown state."`
	OpenAt   string `query:"open_at" maxLength:"16" pattern:"^([0-9]{4}-[0-9]{2}-[0-9]{2}[T ])?[0-9]{1,2}:[0-9]{2}$" example:"23:30" doc:"Only stations whose published opening hours have them open at that time in Germany (Europe/Berlin): 23:30 is the next time the clock shows 23:30, 2026-09-30 06:15 that date and time. Not with open_now. A station whose hours are unknown or unreadable is counted in meta.query.droppedUnknown, never guessed open."`
	WholeDay bool   `query:"whole_day" doc:"Only stations the provider flags as open around the clock; meta.query.droppedNotWholeDay counts the others."`
	Sort     string `query:"sort" enum:"distance,price,name" doc:"distance (default, nearest first), price (the prices current is true for cheapest first, then those of the last 24 hours cheapest first, then the last known prices nearest first; needs fuel) or name (alphabetical, as German sorts it)."`
	Limit    int    `query:"limit" minimum:"1" maximum:"25" doc:"Most stations to return; default 5. A key without the scope site may ask 1 to 10 (the provider's terms cap a consumer list at 10): above 10 is a 400 naming query.limit. A key with the scope site may ask up to 25, within a radius of at most 10000 when above 10, a bounded number of such areas a minute (429 beyond); with ags at most 10 for every key."`
}

// Resolve reads the position, requires fuel with sort=price, and holds the
// limit to the key's: 10, or with the scope site 25 within 10 km.
func (in *FuelInput) Resolve(ctx huma.Context) []error {
	if errs := in.TownOrPosition.Resolve(ctx); errs != nil {
		return errs
	}
	var errs []error
	if in.Limit > fuelConsumerLimit {
		switch {
		case !principalFrom(ctx.Context()).Key.Plan.Has(access.ScopeSite):
			errs = append(errs, &huma.ErrorDetail{Location: "query.limit", Message: "expected limit to be at most 10, the provider's terms' cap of a consumer list", Value: in.Limit})
		case in.AGS != "":
			errs = append(errs, &huma.ErrorDetail{Location: "query.limit", Message: "a list of a whole town (ags) holds at most 10 stations", Value: in.Limit})
		case in.RadiusM > siteFuelRadiusM:
			errs = append(errs, &huma.ErrorDetail{Location: "query.radius_m", Message: "a list of more than 10 stations covers a radius of at most 10000", Value: in.RadiusM})
		}
	}
	if in.Sort == "price" && in.Fuel == "" {
		errs = append(errs, &huma.ErrorDetail{Location: "query.fuel", Message: "fuel is required with sort=price"})
	}
	if in.OpenAt != "" {
		if in.OpenNow {
			errs = append(errs, &huma.ErrorDetail{Location: "query.open_at", Message: "give either open_now or open_at, not both", Value: in.OpenAt})
		} else if _, ok := openinghours.ResolveOpenAt(in.OpenAt, time.Now()); !ok {
			errs = append(errs, &huma.ErrorDetail{Location: "query.open_at", Message: "not a time: use HH:MM or YYYY-MM-DD HH:MM", Value: in.OpenAt})
		}
	}
	return errs
}

// FuelPrice is a station's newest price for a grade.
type FuelPrice struct {
	Fuel            string    `json:"fuel" doc:"The grade: e5, e10, diesel. Open enumeration."`
	PriceEur        float64   `json:"priceEur" doc:"Euro per litre, three decimals."`
	ReportedAt      time.Time `json:"reportedAt" doc:"When the price was last checked: it moves with every check, also when the price stayed the same, and is not the time of the last price change."`
	ReportedAtLocal string    `json:"reportedAtLocal" format:"date-time" doc:"reportedAt in Europe/Berlin time."`
	Current         bool      `json:"current" doc:"True when the price was last checked inside fuel.price_fresh (30 minutes by default, the platform's price cache window). Under sort=price these are ranked first, then the prices checked inside fuel.price_current (24 hours); an older price is the last known one, never ranked."`
}

// FuelStation is a filling station of an answer.
type FuelStation struct {
	ID        string   `json:"id"`
	Name      *string  `json:"name" nullable:"true" doc:"The station's name; null when not published."`
	Brand     *string  `json:"brand" nullable:"true" doc:"The brand; null when not published."`
	Location  Position `json:"location"`
	DistanceM int      `json:"distanceM" doc:"Distance from the asked position in metres, to the nearest 100 m: the platform's filling-station search states it in kilometres to one decimal (0.1 km). The order is by the exact distance."`
	OpenState string   `json:"openingState" doc:"open, closed or unknown at the answer's instant (open_at's, when asked), read from the published opening hours, their published exceptions and the public holidays of its Land: unknown when there are none, they do not say what holds that day or they cannot be read. Under sort=price, the state the station reported, as the platform's cheapest-fuel search states it. Open enumeration."`
	// OpenObservedAt is when the station reported the state openingState
	// states under sort=price.
	OpenObservedAt *time.Time `json:"openingObservedAt" nullable:"true" doc:"When the station reported the open state it reported, with a price (under sort=price, with the asked grade's price): the state openingState states under sort=price. Null when no observation stated one."`
	// HoursAsOf is when the published hours were last read.
	HoursAsOf    *time.Time     `json:"openingHoursAsOf" nullable:"true" doc:"When the station's published opening hours were last read from the provider. Null when never: then the station has no published hours and no claim of being open around the clock is made."`
	Prices       []FuelPrice    `json:"prices" doc:"The newest price per grade the station reported, by grade; empty when it reported none, and for a key with the scope site when openingState is closed (the site shows a closed station no price). Under sort=price, the asked grade's only."`
	SourceFamily string         `json:"sourceFamily" doc:"The source family of the item; its attribution is in meta.attribution."`
	Address      *PostalAddress `json:"address" doc:"The station's published address, as getFuelStation states it; null when none of it is published."`
	Slug         *string        `json:"slug" nullable:"true" doc:"The station's page slug, the key the site's page of the station is addressed by; null when none is assigned."`
	FuelOpening
}

// FuelQueryMeta is meta.query of listFuelOptions.
type FuelQueryMeta struct {
	At                 Position   `json:"at"`
	RadiusM            int        `json:"radiusM"`
	AGS                string     `json:"ags,omitempty" doc:"The town asked for; at is then its point, radiusM 0, and what this member says of the radius holds for the town."`
	Sort               string     `json:"sort"`
	Matched            int        `json:"matched" doc:"Stations the filters kept; more than listed when meta.page.hasMore."`
	DroppedClosed      int        `json:"droppedClosed" doc:"Stations open_now left out as reported closed; for a key with the scope site, by price, also those whose asked grade's newest price came with a closed report, never ranked among the cheapest."`
	DroppedUnknown     int        `json:"droppedUnknown" doc:"Stations open_now left out as of unknown state, or open_at as of unknown or unreadable hours."`
	DroppedNotWholeDay int        `json:"droppedNotWholeDay" doc:"Stations whole_day left out."`
	OpenAt             *time.Time `json:"openAt,omitempty" doc:"The instant open_at named."`
	AreaCoverage       string     `json:"areaCoverage" enum:"held,priced_beyond,unknown" doc:"What we hold around the position, by no filter but the grade: held = a station within the radius, priced or not; priced_beyond = none within the radius, but one with a price for the grade (any grade when none was asked) within 25 km; unknown = neither. Read on every answer under sort=price, else on an empty one; held when stations are listed."`
	StationsInRadius   *int       `json:"stationsInRadius,omitempty" doc:"The stations we hold within the radius, priced or not, whatever the filters but the grade. Present where areaCoverage was read."`
	NearestPricedKm    *float64   `json:"nearestPricedKm,omitempty" doc:"On an empty answer, the kilometres to the nearest station with a price for the grade (any grade when none was asked) within 25 km, to the metre. Absent when there is none."`
	WithoutCurrent     int        `json:"stationsWithoutCurrentPrice" doc:"Under sort=price, the stations we hold within the radius with no price for the grade reported within the price cache window (fuel.price_fresh); else the listed stations without such a price (for the grade asked, else for any grade)."`
}

// OSMFuelStation is an OpenStreetMap filling station without a price.
type OSMFuelStation struct {
	Name         *string       `json:"name" nullable:"true" doc:"Its own name; null for a place without one, which its kind, operator or brand and street tell then: never made up, and the operator is never a name."`
	Brand        *string       `json:"brand" nullable:"true" doc:"The brand; null when not mapped."`
	Address      PostalAddress `json:"address"`
	Location     Position      `json:"location"`
	DistanceM    int           `json:"distanceM" doc:"Distance from the asked position in metres, to the nearest 100 m, as the stations' distanceM."`
	SourceFamily string        `json:"sourceFamily" doc:"The source family of the item; its attribution is in meta.attribution."`
	Operator     *string       `json:"operator" nullable:"true" doc:"The operator; null when not mapped."`
	NearStreet   *string       `json:"nearStreet" nullable:"true" doc:"For a place without a name and a street of its own, the street of the nearest address within 100 m: say \"near\" it, never \"in\" it. Null otherwise, and when no street is known."`
	StatedFacts
}

// osmFuelStations are OpenStreetMap's stations without a price, as the
// fuel list and the nearby answer state them.
func osmFuelStations(ctx context.Context, in []energy.OSMFuelStation, at time.Time) []OSMFuelStation {
	out := make([]OSMFuelStation, len(in))
	for i, o := range in {
		out[i] = OSMFuelStation{Name: o.Name, Brand: o.Brand, Address: PostalAddress{Street: o.Address.Street, Number: o.Address.HouseNumber,
			Postcode: o.Address.Postcode, Place: o.Address.City}, Location: position(o.Location), DistanceM: tenthKm(o.DistanceM), SourceFamily: o.Family,
			Operator: o.Operator, NearStreet: o.NearStreet, StatedFacts: statedFacts(ctx, "osm fuel "+strconv.FormatInt(o.Key, 10), o.Facts, at)}
	}
	return out
}

// FuelMeta is the meta member of listFuelOptions.
type FuelMeta struct {
	DataMeta
	Page  Page          `json:"page"`
	Query FuelQueryMeta `json:"query"`
	Town  *FuelTown     `json:"town,omitempty" doc:"With ags: the town, and how many filling stations we know in it."`
}

// FuelEnvelope is the enveloped answer of listFuelOptions.
type FuelEnvelope struct {
	Data []FuelStation `json:"data"`
	// OSMWithoutPrice are OpenStreetMap's stations without a price.
	OSMWithoutPrice []OSMFuelStation `json:"osmWithoutPrice" doc:"More filling stations mapped by OpenStreetMap with no station we hold within 300 m: no price for these stations yet. Nearest first, at most the limit and 5; empty when there are none or the key may not read OpenStreetMap's places. Credited in meta.attribution (ODbL)."`
	Meta            FuelMeta         `json:"meta"`
	Links           Links            `json:"links"`
}

// FuelOutput is the response of listFuelOptions.
type FuelOutput struct {
	CacheControl string `header:"Cache-Control"`
	Body         FuelEnvelope
}

func registerFuel(api huma.API, s *server, op huma.Operation) {
	op.Summary = "Filling stations and their prices near a position"
	op.Description = "The filling stations within the radius with the newest price each reported per grade, filtered by grade, brand, name and open state, ordered by distance, by price or by name; or, with ags, those of a whole town, chosen from an index kept in the background: while it is not computed yet after a start such a question answers 503 not-ready with a Retry-After. With ags osmWithoutPrice is empty. Needs the scope energy."
	featureResponses(api, &op, "No Gemeinde has the key ags.")
	op.Extensions[counterpartExtension] = "filling station search"
	huma.Register(api, op, func(ctx context.Context, in *FuelInput) (*FuelOutput, error) {
		if err := s.featuresOff(ctx); err != nil {
			return nil, err
		}
		q := energy.FuelQuery{At: in.point, AGS: in.AGS, RadiusM: in.RadiusM, Fuel: in.Fuel, Brand: in.Brand, Name: in.Name,
			OpenNow: in.OpenNow, OpenAt: in.OpenAt, WholeDay: in.WholeDay, Sort: in.Sort, Limit: in.Limit, Window: s.cfg.Fuel.PriceCurrent,
			Coverage: true, Fresh: s.cfg.Fuel.PriceFresh}
		if q.RadiusM == 0 {
			q.RadiusM = fuelDefaultRadiusM
		}
		if q.Limit == 0 {
			q.Limit = fuelDefaultLimit
		}
		if q.Sort == "" {
			q.Sort = "distance"
		}
		key := principalFrom(ctx).Key
		site := key.Plan.Has(access.ScopeSite)
		q.HideClosed = site
		if q.Limit > fuelConsumerLimit {
			if retry, ok := s.fuelAreas.take(key.ID, s.now()); !ok {
				return nil, newProblem(ctx, SlugRateLimited, "The key's areas a minute with more than 10 filling stations are used up.", limits.Seconds(retry))
			}
		}
		a, err := s.features.FuelStations(ctx, key, q)
		if err != nil {
			return nil, s.featureProblem(ctx, err)
		}
		if a.Town != nil {
			q.At, q.RadiusM = a.Town.At, 0
		}
		data := fuelStations(a, s.cfg.Fuel.PriceFresh)
		if q.Sort == "price" {
			data = cheapest(a, data, q.Fuel)
		}
		for i := range data {
			data[i].Prices = shownPrices(site, data[i].OpenState, data[i].Prices)
		}
		query := FuelQueryMeta{At: position(q.At), RadiusM: q.RadiusM, AGS: q.AGS, Sort: q.Sort, Matched: a.Matched,
			DroppedClosed: a.DroppedClosed, DroppedUnknown: a.DroppedUnknown, DroppedNotWholeDay: a.DroppedNotWholeDay, OpenAt: utc(a.OpenAt)}
		fuelCoverage(&query, a.Coverage, data, q.Fuel)
		town := fuelTown(a.Town)
		if town != nil {
			// The town and its stations are the index's, whose reads no
			// family's version tells.
			noteContent(ctx, []any{data, town})
		}
		return &FuelOutput{CacheControl: privateNoStore, Body: FuelEnvelope{
			Data: data, OSMWithoutPrice: osmFuelStations(ctx, a.OSMWithoutPrice, a.At),
			Meta: FuelMeta{
				DataMeta: s.dataMeta(ctx, a.Families, a.At, a.Partial, partialDetail),
				Page:     Page{Limit: q.Limit, HasMore: a.HasMore},
				Query:    query,
				Town:     town,
			},
			Links: s.selfLink(ctx),
		}}, nil
	})
}

// fuelCoverage states the coverage of a fuel answer in its meta.query, as
// the platform's fuel searches state it: the read's state and stations
// where it was read (held, unread, when stations are listed), the nearest
// priced station on an empty answer, and the stations without a current
// price, the read's under sort=price, else the listed ones'.
func fuelCoverage(m *FuelQueryMeta, c *energy.FuelCoverage, data []FuelStation, fuel string) {
	m.AreaCoverage = energy.CoverageHeld
	for _, st := range data {
		if !slices.ContainsFunc(st.Prices, func(p FuelPrice) bool { return p.Current && (fuel == "" || p.Fuel == fuel) }) {
			m.WithoutCurrent++
		}
	}
	if c == nil {
		return
	}
	m.AreaCoverage, m.StationsInRadius = c.State(), &c.StationsInRadius
	if m.Sort == "price" {
		m.WithoutCurrent = c.WithoutCurrent
	}
	if len(data) == 0 && c.NearestPricedM != nil {
		km := math.Round(*c.NearestPricedM) / 1000
		m.NearestPricedKm = &km
	}
}

// fuelStations are the stations of a fuel answer, each price current when
// reported within window of the answer's instant, each station's opening
// state read from its published hours at the instant open_at named, else at
// the answer's.
func fuelStations(a features.FuelStations, window time.Duration) []FuelStation {
	data := make([]FuelStation, len(a.Items))
	for i, st := range a.Items {
		prices := make([]FuelPrice, len(st.Prices))
		for j, p := range st.Prices {
			prices[j] = FuelPrice{Fuel: p.Product, PriceEur: p.Price, ReportedAt: p.ObservedAt.UTC(),
				ReportedAtLocal: local(p.ObservedAt), Current: p.Current(a.At, window)}
		}
		state, opening := fuelOpening(st.Hours, openStateInstant(a))
		data[i] = FuelStation{ID: st.ID, Name: st.Name, Brand: st.Brand, Location: position(st.Location),
			DistanceM: tenthKm(st.DistanceM), OpenState: state, FuelOpening: opening, OpenObservedAt: utc(st.OpenObservedAt),
			HoursAsOf: utc(st.Hours.AsOf), Prices: prices, SourceFamily: st.Family, Address: postalAddress(st.Address), Slug: st.Slug}
	}
	return data
}

// postalAddress is a published address; nil when none of it is.
func postalAddress(a energy.Address) *PostalAddress {
	if a == (energy.Address{}) {
		return nil
	}
	return &PostalAddress{Street: a.Street, Number: a.HouseNumber, Postcode: a.Postcode, Place: a.City}
}

// shownPrices are the prices a station is shown with: to the site (the
// scope site) none when it is stated closed (the steward's ruling of
// 2026-12-01, api#345: the site shows a closed station no price), else all
// of them; every other key is shown all of them, as the MCP capability
// lists a closed station with its price.
func shownPrices(site bool, state string, prices []FuelPrice) []FuelPrice {
	if site && state == "closed" {
		return []FuelPrice{}
	}
	return prices
}

// cheapest restates a price-ordered answer as the platform's cheapest-fuel
// search states it: each station with the asked grade's price only, and the
// opening state the station reported with that price and when, not the
// published hours'; until when stands only beside the same state.
func cheapest(a features.FuelStations, data []FuelStation, fuel string) []FuelStation {
	for i, st := range a.Items {
		byHours := data[i].OpenState
		data[i].Prices = slices.DeleteFunc(data[i].Prices, func(p FuelPrice) bool { return p.Fuel != fuel })
		data[i].OpenState, data[i].OpenObservedAt = "unknown", nil
		if p := st.Price(fuel); p != nil {
			s, at := energy.Reported([]energy.FuelPrice{*p})
			data[i].OpenState, data[i].OpenObservedAt = s, utc(at)
		}
		if data[i].OpenState != byHours {
			data[i].OpenUntil, data[i].OpensAt = nil, nil
		}
	}
	return data
}

// tenthKm states a distance as the platform's filling-station search states
// it: kilometres to one decimal (Math.round(km*10)/10, halves up), here in
// metres, so 110 m is 100 and 150 m is 200.
func tenthKm(m int) int {
	return (m + 50) / 100 * 100
}

// openStateInstant is the instant a fuel answer's opening states are read at.
func openStateInstant(a features.FuelStations) time.Time {
	if a.OpenAt != nil {
		return *a.OpenAt
	}
	return a.At
}

// areaCeiling bounds, per key, the fuel areas read at the site allowance
// (more than fuelConsumerLimit stations) in one minute: a fixed window per
// key, kept in memory, so a key cannot sweep the country's prices at 25
// stations a read (api#345).
type areaCeiling struct {
	per int
	mu  sync.Mutex
	win map[string]areaWindow
}

// areaWindow is one key's count in the minute that started at start.
type areaWindow struct {
	start time.Time
	n     int
}

func newAreaCeiling(per int) *areaCeiling {
	return &areaCeiling{per: per, win: map[string]areaWindow{}}
}

// take counts one area of key at now; when the minute's are used up it
// counts nothing and returns the wait until the next minute.
func (c *areaCeiling) take(key string, now time.Time) (time.Duration, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	start := now.Truncate(time.Minute)
	w := c.win[key]
	if !w.start.Equal(start) {
		// a new minute: the windows of minutes past are dropped with it
		for k, o := range c.win {
			if o.start.Before(start) {
				delete(c.win, k)
			}
		}
		w = areaWindow{start: start}
	}
	if w.n >= c.per {
		return start.Add(time.Minute).Sub(now), false
	}
	w.n++
	c.win[key] = w
	return 0, true
}
