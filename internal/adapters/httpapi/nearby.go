package httpapi

import (
	"context"
	"errors"
	"slices"
	"strings"

	"github.com/danielgtaylor/huma/v2"

	"github.com/mavrovde/viafrei-api/internal/app/features"
	"github.com/mavrovde/viafrei-api/internal/domain/places"
	"github.com/mavrovde/viafrei-api/internal/domain/roads"
)

// The what-is-around answer, as the platform's: 5 km by default, at most
// 15 km, a glance of three per vehicle category.
const nearbyDefaultRadiusM = 5000

// NearbyInput is the input of listNearby.
type NearbyInput struct {
	AtPosition
	RadiusM       int      `query:"radius_m" minimum:"1000" maximum:"15000" doc:"The vehicle categories' radius in metres (1000 to 15000); default 5000. A need uses its own radius."`
	Categories    []string `query:"categories" enum:"fuel,charging,parking,station,junction,motorways,groceries,health,money,food,lodging,garage,police,toilets,pharmacy,cash_machine,safety,taxi,mobility_station,bike_parking,bike_service" doc:"The categories, comma-separated. Default: fuel, charging, parking, station and junction. motorways (the motorways nearest the position, as the platform's place page lists them on its motorway card) only when named. An everyday need (groceries to cash_machine) only when named; pharmacy (OpenStreetMap's amenity=pharmacy and healthcare=pharmacy, a part of health) and cash_machine (amenity=atm, a part of money) are each a need of their own, each in its own radius of 1 or 2 km, widened up to 5 km where fewer than three are near. safety, the former name of police and toilets, answers as both. taxi (taxi ranks), mobility_station (places to change between shared vehicles and public transport), bike_parking (bicycle stands) and bike_service (repair stands and pumps) only when named: a city's own lists, within radius_m, in cityPlaces."`
	ChargingGroup string   `query:"charging_group" enum:"place" doc:"place: the charging sites one item a place, as listChargingOptions with group=place answers them (item.place), and data.chargingRegister when a register row is among them. Default: one item a site record."`
}

// NearbyJunction is a motorway junction near the position.
type NearbyJunction struct {
	ID           string   `json:"id"`
	Name         *string  `json:"name" nullable:"true" doc:"Null for an OpenStreetMap node without one: road and number tell it then, where the location code list knows it."`
	Road         *string  `json:"road" nullable:"true" doc:"The motorway: the gazetteer point's own, or for an OpenStreetMap node the one the BASt Location Code List places it on (two for an interchange named on both, A3/A46); null for a junction off any motorway that can be named."`
	Number       *string  `json:"number" nullable:"true" doc:"The junction's number; null when not published."`
	Location     Position `json:"location"`
	DistanceM    int      `json:"distanceM"`
	SourceFamily string   `json:"sourceFamily"`
}

// NearbyFuelStation is a filling station near the position, as the
// platform's nearby search states it: its E5 price and no opening state.
type NearbyFuelStation struct {
	ID           string      `json:"id"`
	Name         *string     `json:"name" nullable:"true" doc:"The station's name; null when not published."`
	Brand        *string     `json:"brand" nullable:"true" doc:"The brand; null when not published."`
	Location     Position    `json:"location"`
	DistanceM    int         `json:"distanceM" doc:"Distance in metres, to 0.1 km as the platform's nearby search states it."`
	Prices       []FuelPrice `json:"prices" doc:"The station's E5 price."`
	SourceFamily string      `json:"sourceFamily"`
}

func nearbyFuel(in []FuelStation) []NearbyFuelStation {
	out := make([]NearbyFuelStation, len(in))
	for i, f := range in {
		out[i] = NearbyFuelStation{ID: f.ID, Name: f.Name, Brand: f.Brand, Location: f.Location, DistanceM: f.DistanceM, Prices: f.Prices, SourceFamily: f.SourceFamily}
	}
	return out
}

// NeedPlace is a place of interest answering an everyday need.
type NeedPlace struct {
	Name         *string  `json:"name" nullable:"true" doc:"Its own name; null for a place without one, which its kind, operator or brand and street tell then: never made up, and the operator is never a name."`
	Kind         string   `json:"kind" doc:"The OpenStreetMap kind, category=value (shop=bakery)."`
	Street       *string  `json:"street" nullable:"true"`
	HouseNumber  *string  `json:"houseNo" nullable:"true"`
	Location     Position `json:"location"`
	DistanceM    int      `json:"distanceM" doc:"Distance in metres, to 0.1 km as the platform's nearby search states it."`
	SourceFamily string   `json:"sourceFamily"`
	Brand        *string  `json:"brand" nullable:"true" doc:"The brand; null when not mapped."`
	Operator     *string  `json:"operator" nullable:"true" doc:"The operator; null when not mapped."`
	NearStreet   *string  `json:"nearStreet" nullable:"true" doc:"For a place without a name and a street of its own, the street of the nearest address within 100 m: say \"near\" it, never \"in\" it. Null otherwise, and when no street is known."`
	StatedFacts
}

// NeedBlock is an everyday need's answer.
type NeedBlock struct {
	Need    string      `json:"need"`
	RadiusM int         `json:"radiusM" doc:"The radius read: the need's own, or wider when fewer than three were inside it."`
	Widened bool        `json:"widened"`
	Places  []NeedPlace `json:"places" doc:"Nearest first, at most five."`
	Total   int         `json:"total" doc:"The places of the need within radiusM in all, of which places lists the nearest."`
}

// NearbyData is the data of listNearby: each asked category that is ok.
type NearbyData struct {
	Fuel *[]NearbyFuelStation `json:"fuel,omitempty" doc:"The cheapest current E5 prices first, three at most, each with its E5 price only."`
	// OSMFuel are OpenStreetMap's filling stations without a price.
	OSMFuel  *[]OSMFuelStation `json:"osmFuel,omitempty" doc:"With fuel: OpenStreetMap's filling stations (ODbL) in the radius with no station we hold within 300 m, so no price yet, nearest first, three at most, as listFuelOptions' osmWithoutPrice; empty when there are none or the key may not read OpenStreetMap's places. Credited in meta.attribution."`
	Charging *[]ChargingSite   `json:"charging,omitempty" doc:"Public charging sites, nearest first, three at most."`
	// ChargingRegister names the register release of the charging places.
	ChargingRegister *NearbyChargingRegister `json:"chargingRegister,omitempty" doc:"Only with charging_group=place, when a Bundesnetzagentur register row is among the charging places: the register's release."`
	Parking          *[]ParkingListing       `json:"parking,omitempty" doc:"Parking sites, nearest first, three at most."`
	// OSMParking are OpenStreetMap's car parks, beside the parking sites.
	OSMParking *[]OSMCarPark `json:"osmParking,omitempty" doc:"OpenStreetMap's car parks (ODbL; no occupancy) in the radius that are none of the parking sites, whoever may park there (whoMayPark), with or without a name: those a visitor's car may use first, then the others, in each part unnamed spaces along a street last, then nearest first, same-named ones of one rule as one, three at most (listParkingOptions pages the rest); with parking, when the key may read OpenStreetMap."`
	// OSMParkingTotal counts them all.
	OSMParkingTotal *int              `json:"osmParkingTotal,omitempty" doc:"The car parks OpenStreetMap maps within the radius, before any are taken as one; with osmParking."`
	Stations        *[]Station        `json:"stations,omitempty" doc:"Stations, nearest first, three at most."`
	Junctions       *[]NearbyJunction `json:"junctions,omitempty" doc:"Motorway junctions, nearest first, three at most; services areas and car parks are none. OpenStreetMap's junction nodes, same-named ones within 1.5 km as one; with none, the gazetteer's junction points."`
	// JunctionsFrom is the source the junctions came from.
	JunctionsFrom *string            `json:"junctionsFrom,omitempty" enum:"osm,gazetteer" doc:"Where the junctions came from: osm, or gazetteer, when no OpenStreetMap junction node is within the radius. With junctions only."`
	Motorways     *[]NearbyMotorway  `json:"motorways,omitempty" doc:"With motorways: the motorways nearest the position by their nearest junction of the BASt location code list (an Anschlussstelle, Kreuz or Dreieck), one item a motorway, nearest first, three at most, with no radius, so the nearest motorway is named even where none is close; each with its catalogue row and the motorway operator's plans on it, as the platform's place page shows its motorway card."`
	Needs         *[]NeedBlock       `json:"needs,omitempty" doc:"The asked everyday needs, in the order asked."`
	CityPlaces    *[]CityPlacesBlock `json:"cityPlaces,omitempty" doc:"The asked taxi, mobility_station, bike_parking and bike_service, a block each in the order asked."`
}

// CityPlacesBlock is one category of places the cities list themselves.
type CityPlacesBlock struct {
	Category string            `json:"category" enum:"taxi,mobility_station,bike_parking,bike_service"`
	Held     bool              `json:"held" doc:"Whether any source answered here lists such places. false: nothing was looked for, so an empty block says nothing about the place; true with total 0: none is listed within radiusM, and only the cities whose lists we hold are searched."`
	Name     *string           `json:"name" nullable:"true" doc:"What the entries' source calls the kind, in nameLanguage; null when none is listed or none names it."`
	Language *string           `json:"nameLanguage" nullable:"true" doc:"The language of name (BCP 47); null when name is."`
	RadiusM  int               `json:"radiusM"`
	Total    int               `json:"total" doc:"How many are listed within radiusM, of which items are the nearest."`
	Items    []RoadContextItem `json:"items" doc:"Nearest first, three at most, as listRoadContext answers them."`
}

// NearbyMotorwayJunction is a motorway's junction nearest the position.
type NearbyMotorwayJunction struct {
	Code      int      `json:"code" doc:"Its location code in the BASt location code list."`
	Number    *string  `json:"number" nullable:"true" doc:"Its number in the list; null when it has none."`
	Name      *string  `json:"name" nullable:"true"`
	Location  Position `json:"location"`
	DistanceM int      `json:"distanceM" doc:"Its distance from the position, in metres."`
}

// NearbyMotorway is a motorway near the position.
type NearbyMotorway struct {
	Road         string                 `json:"road" doc:"The motorway without spaces."`
	Junction     NearbyMotorwayJunction `json:"junction" doc:"Its junction nearest the position."`
	SourceFamily string                 `json:"sourceFamily" doc:"The location code list's family, credited in meta.attribution."`
	Motorway     *MotorwayRow           `json:"motorway,omitempty" doc:"Its row of listMotorways: its situations now by kind (counts), its lamp, its longest delay; absent when the catalogue holds no row of it."`
	Plans        *MotorwayPlansData     `json:"plans,omitempty" doc:"The motorway operator's switched strategies and plans on it, as listMotorwayPlans answers them; absent when the key may read none of their sources."`
}

func nearbyMotorways(in []features.NearbyMotorway) []NearbyMotorway {
	out := make([]NearbyMotorway, len(in))
	for i, m := range in {
		out[i] = NearbyMotorway{Road: m.Road, SourceFamily: roads.TMCRegisterFamily,
			Junction: NearbyMotorwayJunction{Code: m.Code, Number: m.Number, Name: m.Name, Location: position(m.At), DistanceM: m.DistanceM}}
		if m.Motorway != nil {
			row := motorwayRow(*m.Motorway)
			out[i].Motorway = &row
		}
		if m.Plans != nil {
			p := motorwayPlansData(*m.Plans)
			out[i].Plans = &p
		}
	}
	return out
}

// NearbyChargingRegister is the release of the charging register rows
// shown.
type NearbyChargingRegister struct {
	ReleasedOn string `json:"releasedOn" format:"date" doc:"The release (Berlin date) of the Bundesnetzagentur register file."`
}

// NearbyPartStatus is the outcome of one category.
type NearbyPartStatus struct {
	Part        string `json:"part" enum:"fuel,charging,parking,station,junction,motorways,needs,city_places"`
	Status      string `json:"status" enum:"ok,timeout,not_permitted,unavailable,not_requested"`
	ProblemType string `json:"problemType,omitempty" format:"uri" doc:"The problem type of a category that is not ok, where one applies."`
}

// NearbyMeta is the meta of listNearby.
type NearbyMeta struct {
	DataMeta
	Parts []NearbyPartStatus `json:"parts"`
}

// NearbyEnvelope is the enveloped answer of listNearby.
type NearbyEnvelope struct {
	Data  NearbyData `json:"data"`
	Meta  NearbyMeta `json:"meta"`
	Links Links      `json:"links"`
}

// NearbyOutput is the response of listNearby.
type NearbyOutput struct {
	CacheControl string `header:"Cache-Control"`
	Body         NearbyEnvelope
}

// nearbyCategories are the asked categories, each once, safety as police
// and toilets; none asked is the vehicle categories.
func nearbyCategories(asked []string) []string {
	if len(asked) == 0 {
		return features.VehicleCategories
	}
	var out []string
	for _, c := range asked {
		for _, c := range strings.Split(strings.ReplaceAll(c, "safety", "police,toilets"), ",") {
			if !slices.Contains(out, c) {
				out = append(out, c)
			}
		}
	}
	return out
}

func registerNearby(api huma.API, s *server, op huma.Operation) {
	op.Summary = "What is around a position"
	op.Description = "A glance: the nearest three of each vehicle category within the radius (fuel, cheapest current E5 first; public charging; parking; stations; motorway junctions) and the everyday needs asked for, each category under the licence gate on its own. A category that is not ok is absent from data and named in meta.parts; 200 when at least one is ok. Needs the scope places; each category also needs its own scope (junctions: roads)."
	featureResponses(api, &op, "Not used by this operation.")
	op.Extensions[counterpartExtension] = "nearby search"
	huma.Register(api, op, func(ctx context.Context, in *NearbyInput) (*NearbyOutput, error) {
		if err := s.featuresOff(ctx); err != nil {
			return nil, err
		}
		q := features.NearbyQuery{At: places.NearbyQuery{At: in.point, RadiusM: in.RadiusM}, Categories: nearbyCategories(in.Categories),
			FuelWindow: s.cfg.Fuel.PriceCurrent, FuelFresh: s.cfg.Fuel.PriceFresh, ChargingByPlace: in.ChargingGroup == groupPlace}
		if q.At.RadiusM == 0 {
			q.At.RadiusM = nearbyDefaultRadiusM
		}
		a, err := s.features.Nearby(ctx, principalFrom(ctx).Key, q)
		if errors.Is(err, features.ErrNoPart) {
			return nil, noPartProblem(ctx, a.Parts)
		}
		if err != nil {
			return nil, s.featureProblem(ctx, err)
		}
		body := nearbyEnvelope(s, ctx, a, q)
		noteEmpty(ctx, "places", a.Meta.Families, body.Data)
		return &NearbyOutput{CacheControl: noStore, Body: body}, nil
	})
}

func nearbyEnvelope(s *server, ctx context.Context, a features.NearbyAnswer, q features.NearbyQuery) NearbyEnvelope {
	var data NearbyData
	if a.Fuel != nil {
		v := nearbyFuel(cheapest(*a.Fuel, fuelStations(*a.Fuel, q.FuelWindow), "e5"))
		data.Fuel = &v
		osm := osmFuelStations(ctx, a.Fuel.OSMWithoutPrice, a.Fuel.At)
		data.OSMFuel = &osm
	}
	if a.Charging != nil {
		v := chargingSites(ctx, *a.Charging, s.cfg.Charging.StatusMaxAge)
		data.Charging = &v
	}
	if a.ChargingPlaces != nil {
		v, _ := chargingPlaces(ctx, *a.ChargingPlaces)
		data.Charging = &v
		if r := a.ChargingPlaces.RegisterReleasedOn; r != nil {
			data.ChargingRegister = &NearbyChargingRegister{ReleasedOn: *r}
		}
	}
	if a.Parking != nil {
		v, _ := parkingSites(ctx, *a.Parking)
		data.Parking = &v
		if p := parkingAround(ctx, a.Parking.Around, nil, "", a.Parking.At); p != nil && p.OSMCarParks != nil {
			data.OSMParking, data.OSMParkingTotal = &p.OSMCarParks, &p.OSMPage.Total
		}
	}
	if a.Stations != nil {
		v := stations(*a.Stations)
		data.Stations = &v
	}
	if a.Junctions != nil {
		js := []NearbyJunction{}
		for _, j := range a.Junctions.Items {
			js = append(js, NearbyJunction{ID: j.ID, Name: j.Name, Road: j.Road, Number: j.Number,
				Location: position(j.Location), DistanceM: j.DistanceM, SourceFamily: j.Family})
		}
		data.Junctions = &js
		data.JunctionsFrom = &a.JunctionsFrom
	}
	if a.Motorways != nil {
		ms := nearbyMotorways(a.Motorways.Items)
		data.Motorways = &ms
		for _, m := range a.Motorways.Items {
			if m.Plans != nil {
				s.notePlansRead(ctx, *m.Plans)
			}
		}
	}
	var needs []NeedBlock
	for _, c := range q.Categories {
		p, ok := a.Needs[c]
		if !ok {
			continue
		}
		b := NeedBlock{Need: c, RadiusM: p.RadiusM, Widened: p.Widened, Places: []NeedPlace{}, Total: p.Total}
		for _, v := range p.Places {
			b.Places = append(b.Places, NeedPlace{Name: v.Name, Kind: v.Kind, Street: v.Street, HouseNumber: v.HouseNumber,
				Location: position(v.Location), DistanceM: tenthKm(v.DistanceM), SourceFamily: v.Family,
				Brand: v.Brand, Operator: v.Operator, NearStreet: v.NearStreet, StatedFacts: statedFacts(ctx, v.ID, v.Facts, a.Meta.At)})
		}
		needs = append(needs, b)
	}
	if needs != nil {
		data.Needs = &needs
	}
	if a.CityPlaces != nil {
		blocks := make([]CityPlacesBlock, len(a.CityPlaces))
		for i, p := range a.CityPlaces {
			blocks[i] = CityPlacesBlock{Category: p.Category, Held: p.Known, Name: p.Name, Language: p.Language, RadiusM: p.RadiusM, Total: p.Total, Items: roadContextItems(p.ContextGroup)}
		}
		data.CityPlaces = &blocks
	}
	var details []string
	if a.Meta.Unanswered {
		details = append(details, unansweredDetail)
	}
	if missingPart(a.Parts) {
		details = append(details, partDetail)
		noteDegraded(ctx)
	}
	meta := NearbyMeta{DataMeta: unanswered(s.dataMeta(ctx, a.Meta.Families, a.Meta.At, a.Meta.Partial, partialDetail), details...), Parts: []NearbyPartStatus{}}
	for _, r := range a.Parts {
		meta.Parts = append(meta.Parts, NearbyPartStatus{Part: string(r.Part), Status: string(r.Status), ProblemType: s.partProblem(ctx, r)})
	}
	return NearbyEnvelope{Data: data, Meta: meta, Links: s.selfLink(ctx)}
}
