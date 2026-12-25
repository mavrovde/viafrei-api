package features

import (
	"context"
	"errors"
	"slices"
	"time"

	"github.com/mavrovde/viafrei-api/internal/domain/access"
	"github.com/mavrovde/viafrei-api/internal/domain/energy"
	"github.com/mavrovde/viafrei-api/internal/domain/geo"
	"github.com/mavrovde/viafrei-api/internal/domain/parking"
	"github.com/mavrovde/viafrei-api/internal/domain/places"
	"github.com/mavrovde/viafrei-api/internal/domain/roads"
	"github.com/mavrovde/viafrei-api/internal/domain/transit"
)

// Nearby is the what-is-around port: the junctions and the everyday needs.
type Nearby interface {
	// Junctions returns the junctions within q's radius, nearest first, rest
	// areas left out, at most q.Limit.
	Junctions(ctx context.Context, q places.NearbyQuery, families []string) (places.Junctions, error)
	// NeedPlaces returns, per need of q, the nearest places.NeedRows places
	// of its kinds within places.NeedMaxM.
	NeedPlaces(ctx context.Context, q places.NearbyQuery, families []string) (map[string]places.NeedFound, error)
	// NearestMotorways returns the motorways nearest at by their nearest
	// junction, at most limit, none when families lacks the location code
	// list.
	NearestMotorways(ctx context.Context, at geo.Point, limit int, families []string) ([]roads.NearestMotorway, error)
}

// The vehicle categories of the what-is-around answer, as the platform's:
// what an omitted category list answers.
var VehicleCategories = []string{"fuel", "charging", "parking", "station", "junction"}

// NearbyPerCategory is how many items each vehicle category shows.
const NearbyPerCategory = 3

// NearbyQuery asks what is within RadiusM of At, for Categories (vehicle
// categories and needs); FuelWindow is how old a price may be and still be
// ranked, FuelFresh how old one ranked before every older one.
type NearbyQuery struct {
	At         places.NearbyQuery
	Categories []string
	FuelWindow time.Duration
	FuelFresh  time.Duration
	// ChargingByPlace answers the charging category one item a place
	// (ChargingPlaces), as the platform's what-is-around answer.
	ChargingByPlace bool
}

// NearbyAnswer is the what-is-around answer: each asked category's block,
// nil when not asked or not ok, and each category's outcome.
type NearbyAnswer struct {
	Fuel     *FuelStations
	Charging *Answer[energy.Site]
	// ChargingPlaces is the charging category with ChargingByPlace.
	ChargingPlaces *PlacesAnswer
	Parking        *Answer[parking.Site]
	Stations       *Answer[transit.Station]
	Junctions      *Answer[places.Junction]
	// JunctionsFrom is the source the junctions came from
	// (places.JunctionsFromOSM or places.JunctionsFromGazetteer).
	JunctionsFrom string
	Motorways     *Answer[NearbyMotorway]
	Needs         map[string]places.NeedPick
	// CityPlaces are the blocks of the asked CityPlaceKinds, in the order
	// asked; nil when none is.
	CityPlaces []CityPlaces
	Parts      []PartResult
	Meta       Answer[struct{}]
}

// nearbyScope is the scope each category needs; a need needs places. The
// junctions are the motorway location table's, a roads source.
var nearbyScope = map[string]access.Scope{"fuel": "energy", "charging": "energy", "parking": "parking", "station": "transit", "junction": "roads", "motorways": "roads"}

// Nearby answers "what is around me" for key as the platform's
// what-is-around answer: each asked category on its own, the nearest three
// of each vehicle category within the radius, cheapest current E5 first for
// fuel, and each need within its own widening radius. The answer stands
// when at least one category is ok.
func (s *Service) Nearby(ctx context.Context, key access.Record, q NearbyQuery) (NearbyAnswer, error) {
	out := NearbyAnswer{}
	var families []string
	partial, unanswered, ok := false, false, false
	var needs, city []string
	for _, c := range q.Categories {
		if CityPlaceKinds[c] != "" {
			city = append(city, c)
			continue
		}
		if slices.Contains(places.Needs, c) {
			needs = append(needs, c)
			continue
		}
		a, err := s.nearbyPart(ctx, key, c, q, &out)
		out.Parts = append(out.Parts, PartResult{Part: Part(c), Status: s.status(err), Err: err})
		if errors.Is(err, ErrGateViolation) {
			return NearbyAnswer{}, err
		}
		if err == nil {
			ok, partial, unanswered = true, partial || a.Partial, unanswered || a.Unanswered
			for _, f := range a.Families {
				families = append(families, f.Source.Family)
			}
		}
	}
	for _, extra := range []struct {
		part  Part
		asked []string
		read  func() (Answer[struct{}], error)
	}{
		{"needs", needs, func() (Answer[struct{}], error) { return s.nearbyNeeds(ctx, key, q, needs, &out) }},
		{"city_places", city, func() (Answer[struct{}], error) { return s.nearbyCityPlaces(ctx, key, q, city, &out) }},
	} {
		if len(extra.asked) == 0 {
			continue
		}
		a, err := extra.read()
		out.Parts = append(out.Parts, PartResult{Part: extra.part, Status: s.status(err), Err: err})
		if errors.Is(err, ErrGateViolation) {
			return NearbyAnswer{}, err
		}
		if err == nil {
			ok, partial, unanswered = true, partial || a.Partial, unanswered || a.Unanswered
			for _, f := range a.Families {
				families = append(families, f.Source.Family)
			}
		}
	}
	if !ok {
		return out, ErrNoPart
	}
	slices.Sort(families)
	fams, err := s.attributed(ctx, slices.Compact(families))
	at := s.now()
	if out.Motorways != nil {
		at = oldestRead(at, out.Motorways.At) // their plans may be a kept read's
	}
	out.Meta = Answer[struct{}]{Families: fams, Partial: partial, Unanswered: unanswered, At: at}
	return out, err
}

// nearbyPart answers one vehicle category into out and returns its meta.
func (s *Service) nearbyPart(ctx context.Context, key access.Record, c string, q NearbyQuery, out *NearbyAnswer) (Answer[struct{}], error) {
	if !key.Plan.Has(nearbyScope[c]) {
		return Answer[struct{}]{}, ErrScopeDenied
	}
	at, r, n := q.At.At, q.At.RadiusM, NearbyPerCategory
	switch c {
	case "fuel":
		a, err := s.FuelStations(ctx, key, energy.FuelQuery{At: at, RadiusM: r, Fuel: "e5", Sort: "price", Limit: n, Window: q.FuelWindow, Fresh: q.FuelFresh})
		if err == nil {
			out.Fuel = &a
		}
		return meta(a.Answer), err
	case "charging":
		if q.ChargingByPlace {
			a, err := s.ChargingPlaces(ctx, key, PlaceQuery{At: at, RadiusM: r, Limit: n})
			if err == nil {
				out.ChargingPlaces = &a
			}
			return meta(a.Answer), err
		}
		a, err := s.Charging(ctx, key, energy.Query{At: at, RadiusM: r, Access: energy.FilterPublic, Limit: n, PageSlugs: key.Plan.Has(access.ScopeSite)})
		if err == nil {
			out.Charging = &a
		}
		return meta(a), err
	case "parking":
		a, err := s.Parking(ctx, key, parking.Query{At: at, RadiusM: r, Limit: n, CarParks: true})
		if err == nil {
			out.Parking = &a
		}
		return meta(a), err
	case "station":
		a, err := s.Stations(ctx, key, transit.Query{At: &at, RadiusM: r, Limit: n, Railway: true})
		if err == nil {
			out.Stations = &a
		}
		return meta(a), err
	case "motorways":
		return s.nearbyMotorways(ctx, key, q, out)
	}
	jq := q.At
	jq.Limit = n
	// The junctions are OpenStreetMap's nodes or the gazetteer's points
	// (places families) and the LCL's roads (roads families), as today's.
	js, m, err := listedOwn(ctx, s, key, "roads", func(permitted []string) (places.Junctions, []string, error) {
		// The register and gate were read a moment ago by listedOwn.
		if reg, gate, err := s.gate(ctx, key); err == nil {
			if fams, _, err := gate.Answer(access.Answering(reg, "places")); err == nil {
				permitted = append(slices.Clone(permitted), fams...)
			}
		}
		js, err := s.repos.Nearby.Junctions(ctx, jq, permitted)
		var contributed []string
		for _, j := range js.Rows {
			contributed = append(contributed, j.Family)
			if j.RoadBy != "" {
				contributed = append(contributed, j.RoadBy)
			}
		}
		return js, contributed, err
	})
	if err == nil {
		out.Junctions = &Answer[places.Junction]{Items: js.Rows, Families: m.Families, Partial: m.Partial, At: m.At}
		out.JunctionsFrom = js.From
	}
	return m, err
}

// CityPlaceKinds are the categories of the places a source brings with it, by
// the kind they are of.
var CityPlaceKinds = map[string]string{"taxi": roads.ContextTaxiRank, "mobility_station": roads.ContextMobilityStation,
	"bike_parking": roads.ContextBikeParking, "bike_service": roads.ContextBikeService}

// CityPlaces is the block of one of them: Known is false when no source
// answered here has places of the kind, so nothing was looked for.
type CityPlaces struct {
	Category string
	Known    bool
	roads.ContextGroup
}

// nearbyCityPlaces answers the asked CityPlaceKinds within q's radius into out,
// from the road context.
func (s *Service) nearbyCityPlaces(ctx context.Context, key access.Record, q NearbyQuery, asked []string, out *NearbyAnswer) (Answer[struct{}], error) {
	if !key.Plan.Has("roads") {
		return Answer[struct{}]{}, ErrScopeDenied
	}
	cq := roads.ContextQuery{At: q.At.At, Limit: NearbyPerCategory, Others: s.set.ContextOthers}
	cq.Others.Limit, cq.Others.Within = NearbyPerCategory, q.At.RadiusM
	for _, c := range asked {
		cq.Kinds = append(cq.Kinds, CityPlaceKinds[c])
	}
	a, err := s.RoadContext(ctx, key, cq)
	if err != nil {
		return a.Meta, err
	}
	for i, c := range asked {
		b := CityPlaces{Category: c, Known: !slices.Contains(a.Unknown, cq.Kinds[i]), ContextGroup: roads.ContextGroup{Kind: cq.Kinds[i], RadiusM: q.At.RadiusM}}
		if at := slices.IndexFunc(a.Groups, func(g roads.ContextGroup) bool { return g.Kind == b.Kind }); at >= 0 {
			b.ContextGroup = a.Groups[at]
		}
		out.CityPlaces = append(out.CityPlaces, b)
	}
	return a.Meta, nil
}

// nearbyNeeds answers the asked needs into out.
func (s *Service) nearbyNeeds(ctx context.Context, key access.Record, q NearbyQuery, needs []string, out *NearbyAnswer) (Answer[struct{}], error) {
	if !key.Plan.Has("places") {
		return Answer[struct{}]{}, ErrScopeDenied
	}
	nq := q.At
	nq.Needs = needs
	found, m, err := listed(ctx, s, key, "places", "", func(permitted []string) (map[string]places.NeedFound, []string, error) {
		found, err := s.repos.Nearby.NeedPlaces(ctx, nq, permitted)
		var contributed []string
		for _, f := range found {
			for _, p := range f.Places {
				contributed = append(contributed, p.Family)
			}
			contributed = append(contributed, f.Counted...)
		}
		return found, contributed, err
	})
	if err != nil {
		return m, err
	}
	out.Needs = map[string]places.NeedPick{}
	for _, n := range needs {
		out.Needs[n] = places.PickNeed(n, found[n])
	}
	return m, nil
}

// meta is a vehicle category's meta in the what-is-around answer: a
// category that lists nothing credits no family, as the platform's nearby
// search credits the rows it states (docs/parity.md).
func meta[T any](a Answer[T]) Answer[struct{}] {
	if len(a.Items) == 0 {
		return Answer[struct{}]{Partial: a.Partial, Unanswered: a.Unanswered, At: a.At}
	}
	return Answer[struct{}]{Families: a.Families, Partial: a.Partial, Unanswered: a.Unanswered, At: a.At}
}
