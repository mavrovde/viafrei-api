package httpapi

import (
	"context"
	"encoding/json"
	"math"
	"reflect"
	"strconv"

	"github.com/danielgtaylor/huma/v2"

	"github.com/mavrovde/viafrei-api/internal/app/features"
	"github.com/mavrovde/viafrei-api/internal/domain/energy"
	"github.com/mavrovde/viafrei-api/internal/domain/roads"
)

// MotorwayFuelInput is the input of listMotorwayFuelOptions: the motorway
// and, optionally, a stretch of it.
type MotorwayFuelInput struct {
	MotorwayRoadInput
	FromExit string `query:"from_exit" pattern:"^58:1:[0-9]{1,6}$" example:"58:1:10520" doc:"An end of a stretch of the motorway: one of its exits, by the id listMotorways gives it, as getMotorwayConditions takes it. With to_exit the stretch runs between the two in the road's order, whichever is named first; alone, to the road's last junction (to_exit alone: from its first). Only the junctions inside it, and the service areas whose nearest junction (within 15 km) lies inside it, are looked around. A stretch of the whole road is the road. An id that is no junction of the road is a 400."`
	ToExit   string `query:"to_exit" pattern:"^58:1:[0-9]{1,6}$" example:"58:1:10531" doc:"The other end of the stretch, as from_exit."`
}

// stretch is the stretch the input asks; nil for the whole road.
func (in *MotorwayFuelInput) stretch() *roads.StretchQuery {
	if in.FromExit == "" && in.ToExit == "" {
		return nil
	}
	return &roads.StretchQuery{From: in.FromExit, To: in.ToExit}
}

// MotorwayFuelJunction is the junction a station was found at.
type MotorwayFuelJunction struct {
	ID     string  `json:"id" example:"58:1:10520" doc:"The junction's exit id, as listMotorways gives it."`
	Number *string `json:"number" nullable:"true" doc:"The junction number as signed; null when it has none."`
	Name   string  `json:"name"`
	Order  int     `json:"order" minimum:"1" doc:"Its place among the road's named junctions in the order of the road, from 1."`
}

// NullableMotorwayFuelJunction is a station's junction, or null.
type NullableMotorwayFuelJunction struct{ J *MotorwayFuelJunction }

// MarshalJSON writes the junction, or null.
func (n NullableMotorwayFuelJunction) MarshalJSON() ([]byte, error) { return json.Marshal(n.J) }

// Schema is the junction's schema, inline, with null allowed.
func (NullableMotorwayFuelJunction) Schema(r huma.Registry) *huma.Schema {
	s := huma.SchemaFromType(r, reflect.TypeFor[MotorwayFuelJunction]())
	s.Nullable = true
	return s
}

// MotorwayFuelStation is a filling station along a motorway.
type MotorwayFuelStation struct {
	ID           string                       `json:"id" doc:"The station's id, as getFuelStation takes it."`
	Slug         *string                      `json:"slug" nullable:"true" doc:"The station's page slug; null when none is assigned."`
	Brand        *string                      `json:"brand" nullable:"true" doc:"The brand; null when not published."`
	Name         *string                      `json:"name" nullable:"true" doc:"The station's name; null when not published."`
	Address      PostalAddress                `json:"address"`
	Location     Position                     `json:"location"`
	Junction     NullableMotorwayFuelJunction `json:"junction" doc:"The junction it was found at (within roads.motorway_fuel_junction_m, 1.5 km by default); null when it was found at a service area."`
	ServiceArea  *string                      `json:"serviceArea" nullable:"true" doc:"The name of the Tank- und Rastanlage it was found at (within roads.motorway_fuel_service_area_m, 400 m by default), as the location code list names it; null when it was found at a junction, or the service area has no name."`
	DistanceM    int                          `json:"distanceM" doc:"Its distance from the junction or service area it was found at, in metres."`
	OpenState    string                       `json:"openingState" doc:"open, closed or unknown now, read from the published opening hours, as getFuelStation states it: unknown when there are none, they do not say what holds that day or they cannot be read. Open enumeration."`
	Closed       bool                         `json:"reportedClosed" doc:"True when the station reported itself closed with one of its held prices, as the platform's motorway fuel card marks it."`
	Current      bool                         `json:"current" doc:"True when one of its prices is current (inside fuel.price_fresh)."`
	Prices       []FuelPrice                  `json:"prices" doc:"Per grade, the newest price it reported in the held window (72 hours, or fuel.price_fresh when longer), by grade; current marks one inside fuel.price_fresh, an older one is the last known price. Empty when none was reported in it."`
	SourceFamily string                       `json:"sourceFamily"`
	FuelOpening
}

// MotorwayFuelData is the data member of listMotorwayFuelOptions.
type MotorwayFuelData struct {
	Road          string                `json:"road" example:"A3"`
	WindowSeconds int64                 `json:"windowSeconds" doc:"The cache window: a price this young is current (fuel.price_fresh)."`
	Stations      []MotorwayFuelStation `json:"stations" maxItems:"10" doc:"The stations along the motorway (or the stretch) in road order, at most fuel.motorway_max (10 by default), as the platform's motorway fuel card lists them: around every service area (400 m by default) and every named junction (1.5 km by default) the fuel.motorway_per_anchor nearest stations (two by default), each station once. The stations with a held price come first: more than 10 of them are spread evenly along the road, else the stations without one fill the list in road order. Empty when none is held."`
}

// MotorwayFuelEnvelope is the enveloped answer of listMotorwayFuelOptions.
type MotorwayFuelEnvelope struct {
	Data  MotorwayFuelData `json:"data"`
	Meta  DataMeta         `json:"meta"`
	Links Links            `json:"links"`
}

// MotorwayFuelOutput is the response of listMotorwayFuelOptions.
type MotorwayFuelOutput struct {
	CacheControl string `header:"Cache-Control"`
	Body         MotorwayFuelEnvelope
}

func registerMotorwayFuel(api huma.API, s *server, op huma.Operation) {
	op.Summary = "Filling stations along a motorway"
	op.Description = "The filling stations along one motorway, or a stretch of it (from_exit, to_exit), as the platform's motorway fuel card lists them: the nearest stations around every Tank- und Rastanlage and every named junction (settings of the service: by default the two nearest, within 400 m and 1.5 km), each station once at the first of them in road order, at most fuel.motorway_max, 10 by default (the priced ones first, spread along the road when more), each with its newest price per grade of the last 72 hours and whether it is current. No price ranks anything here. Only the site's own key may read it: every other key is refused source-not-permitted. Never cached by anyone: private, no-store."
	featureResponses(api, &op, motorwayNotFoundDoc)
	op.Responses["403"].Description = "The key is not the site's own (source-not-permitted)."
	huma.Register(api, op, func(ctx context.Context, in *MotorwayFuelInput) (*MotorwayFuelOutput, error) {
		if err := s.featuresOff(ctx); err != nil {
			return nil, err
		}
		a, err := s.features.MotorwayFuel(ctx, principalFrom(ctx).Key, in.road, in.stretch(), s.cfg.Fuel.PriceFresh)
		if err != nil {
			return nil, s.featureProblem(ctx, err)
		}
		stations := make([]MotorwayFuelStation, len(a.Stations))
		for i, st := range a.Stations {
			stations[i] = motorwayFuelStation(a, st)
		}
		return &MotorwayFuelOutput{CacheControl: privateNoStore, Body: MotorwayFuelEnvelope{
			Data:  MotorwayFuelData{Road: a.Road, WindowSeconds: int64(a.Window.Seconds()), Stations: stations},
			Meta:  s.dataMeta(ctx, a.Meta.Families, a.Meta.At, a.Meta.Partial, partialDetail),
			Links: s.selfLink(ctx),
		}}, nil
	})
}

// motorwayFuelStation is one station of the answer a.
func motorwayFuelStation(a features.MotorwayFuelAnswer, st energy.MotorwayFuelStation) MotorwayFuelStation {
	prices := make([]FuelPrice, len(st.Prices))
	for i, p := range st.Prices {
		prices[i] = FuelPrice{Fuel: p.Product, PriceEur: p.Price, ReportedAt: p.ObservedAt.UTC(), ReportedAtLocal: local(p.ObservedAt), Current: p.Current(a.Meta.At, a.Window)}
	}
	state, opening := fuelOpening(st.Hours, a.Meta.At)
	out := MotorwayFuelStation{ID: st.ID, Slug: st.Slug, Brand: st.Brand, Name: st.Name, Location: position(st.Location),
		Address:   PostalAddress{Street: st.Address.Street, Number: st.Address.HouseNumber, Postcode: st.Address.Postcode, Place: st.Address.City},
		DistanceM: int(math.Round(st.Metres)), OpenState: state, FuelOpening: opening, Closed: st.Closed, Current: st.Current, Prices: prices, SourceFamily: st.Family}
	if st.Service {
		if n, ok := a.Along.ServiceNames[st.Code]; ok {
			out.ServiceArea = &n
		}
	} else if j := a.Along.JunctionAt(st.Code); j >= 0 {
		rj := a.Along.Junctions[j]
		out.Junction.J = &MotorwayFuelJunction{ID: "58:1:" + strconv.Itoa(rj.Code), Number: rj.No, Name: rj.Name, Order: j + 1}
	}
	return out
}
