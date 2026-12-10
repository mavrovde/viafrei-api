package httpapi

import (
	"context"
	"errors"
	"strings"

	"github.com/danielgtaylor/huma/v2"

	"github.com/mavrovde/viafrei-api/internal/domain/geo"
	"github.com/mavrovde/viafrei-api/internal/domain/roads"
)

// MotorwaysInput is the input of listMotorways.
type MotorwaysInput struct {
	State string `query:"state" pattern:"^(0[1-9]|1[0-6])$" example:"09" doc:"Only the motorways that run through this Land (its key, 01 to 16)."`
	Road  string `query:"road" maxLength:"6" pattern:"^[Aa] ?[0-9]{1,3}$" example:"A7" doc:"Only this motorway, with its junctions (exits) in number order."`
	Limit int    `query:"limit" minimum:"1" maximum:"200" doc:"Most motorways; default 200 (every motorway)."`
	// WithExits lists every motorway's junctions.
	WithExits bool   `query:"with_exits" doc:"true: every motorway listed carries its junctions (exits) in number order, as one asked with road does, so one answer holds every motorway junction; what the platform's site search matches a typed junction name against. Without it, or false, only a road asked alone carries them."`
	At        string `query:"at" pattern:"^(ags:[0-9]{8}|-?[0-9]{1,3}(\\.[0-9]+)?,-?[0-9]{1,3}(\\.[0-9]+)?)$" example:"52.52,13.4025" doc:"Only the motorways around this place, as the platform's motorway index lists them around a remembered place: a position (lat,lon), or a chosen Gemeinde by its AGS (ags:<8 digits>, listed around its centroid). Each motorway whose overview line (its location-code chains in the maps' frame, simplified to 2 km) lies within radius_m of it, nearest first, eight at most (fewer with limit), each with its distanceM. A position must lie on the rounded cell grid (0.005 degrees of latitude, 0.0075 of longitude); a finer one is refused. It answers this request only: never stored, never logged."`
	RadiusM   int    `query:"radius_m" minimum:"1000" maximum:"100000" multipleOf:"1000" doc:"With at: the radius in metres, whole kilometres from 1 to 100; default 25000."`
	Q         string `query:"q" maxLength:"200" example:"Kassel" doc:"Only the motorways this search names, as the platform's motorway index searches. Letters, digits, spaces, hyphens and dots are read (anything else dropped, spaces folded), the first 12 characters when the text holds a digit, else the first 40 (roads.motorway_search_number_max, roads.motorway_search_name_max). A text with a digit is a motorway number, its first one to three digits: that motorway first, then those whose number begins with them (7: A7, A70, A71, ...), each with no hits. Any other text is a junction or a town: each motorway with a junction whose name (with its type, AS, AK or AD) it matches, German spelling folded (ü as ue, ß as ss, accents dropped; Kreuz, Dreieck, Anschlussstelle as AK, AD, AS), the best match first (the whole name, then a name it begins, then one it is inside), then by number, each with the junctions it matched (hits). A search naming nothing lists no motorway and, for a junction or town, suggests the junction names nearest its spelling (suggestions). With the other filters (state, road, at), the search keeps of the motorways they list; around a position, nearest first."`
	road      string
	near      *roads.NearQuery
}

// errOffCellGrid refuses a position finer than the rounded cell grid.
var errOffCellGrid = errors.New("the position must lie on the rounded cell grid (0.005 degrees of latitude, 0.0075 of longitude)")

// Resolve reads the road and the position.
func (in *MotorwaysInput) Resolve(huma.Context) []error {
	km := roads.NearRadiusDefaultKm
	if in.RadiusM != 0 {
		km = in.RadiusM / 1000
	}
	if ags, ok := strings.CutPrefix(in.At, "ags:"); ok {
		in.near = &roads.NearQuery{AGS: ags, RadiusKm: km}
	} else if in.At != "" {
		p, err := geo.ParsePoint(in.At)
		if err == nil && !roads.OnCellGrid(roads.LatLon{Lat: p.Lat, Lon: p.Lon}) {
			err = errOffCellGrid
		}
		if err != nil {
			return []error{&huma.ErrorDetail{Location: "query.at", Message: err.Error(), Value: in.At}}
		}
		in.near = &roads.NearQuery{At: roads.LatLon{Lat: p.Lat, Lon: p.Lon}, RadiusKm: km}
	}
	if in.Road == "" {
		return nil
	}
	r, err := roads.ParseRoad(in.Road)
	if err != nil {
		return []error{&huma.ErrorDetail{Location: "query.road", Message: err.Error(), Value: in.Road}}
	}
	in.road = r
	return nil
}

// MotorwayJunction is one junction of a motorway.
type MotorwayJunction struct {
	ID     string  `json:"id"`
	Number *string `json:"number" nullable:"true" doc:"The junction number as signed."`
	Name   string  `json:"name"`
	Kind   string  `json:"kind" enum:"junction,interchange,triangle"`
	State  *string `json:"state" nullable:"true" doc:"The Land it lies in (two-digit key)."`
	Lat    float64 `json:"lat"`
	Lon    float64 `json:"lon"`
}

// MotorwayExit is one junction of a motorway the catalogue lists, with its
// place along the road.
type MotorwayExit struct {
	MotorwayJunction
	Km    *float64 `json:"km" nullable:"true" example:"412.3" doc:"Its kilometre along the road as the platform's motorway page measures it: walked along the location code list's chains in the order of the road from the start of the first, the gap between two chains not counted, one decimal; a spur's junction takes the kilometre of the main point nearest the spur. Not the signed Autobahn kilometre. Null for a junction the road's register does not hold."`
	Order *int     `json:"order" nullable:"true" minimum:"1" doc:"Its place among the road's named junctions in the order of the road, from 1; a stretch between two exits is every junction whose order lies between theirs. Null for a junction the road's register does not hold."`
}

// MotorwayRow is one motorway of the catalogue.
type MotorwayRow struct {
	Road         string          `json:"road"`
	Name         string          `json:"name"`
	LengthKm     *float64        `json:"kilometres" nullable:"true" doc:"Its length in km."`
	States       []string        `json:"states" doc:"The Länder it runs through (two-digit keys)."`
	Junctions    int             `json:"junctions"`
	Situations   int             `json:"situations" doc:"Its situations in force now (closures, roadworks, jams, ...)."`
	Exits        []MotorwayExit  `json:"exits,omitempty" doc:"With road, or with_exits: its junctions in number order."`
	Hits         *[]MotorwayExit `json:"hits,omitempty" doc:"With q: the junctions of this motorway the search matched, in the order of the road (at most roads.motorway_search_hits_per_road); empty for a number search; absent without q."`
	SourceFamily string          `json:"sourceFamily"`
	Lamp         string          `json:"lamp" enum:"green,amber,red" doc:"Its motorway Ampel now, as getMotorwayConditions states it for the whole road."`
	Counts       *MotorwayCounts `json:"counts" doc:"Its situations in force now by the four kinds the motorway summary counts (written once per Autobahn GmbH sweep); null when the summary is not current (older than the setting roads.motorway_summary_fresh, 30 minutes by default) or holds no row of it. The home's 'most affected' list ranks by closures + jams, then worstDelayS, then warnings, then roadworks."`
	Ends         *MotorwayEnds   `json:"ends" doc:"Its two end junctions by their register names, in the order of the road (the location code list's chains laid end to end, spurs not counted as ends); null when the register holds fewer than two named junctions of it or both ends carry one name."`
	WorstDelayS  *int            `json:"worstDelayS" nullable:"true" doc:"The longest delay, in seconds, a jam on it states now (the summary's worst item); null when none states one or the summary is not current."`
	DistanceM    *int            `json:"distanceM,omitempty" doc:"With at: its distance from the position in metres, to its overview line."`
	Meets        []string        `json:"meets" example:"[\"A1\",\"A3\"]" doc:"The motorways it meets at an interchange (Autobahnkreuz) or triangle (Autobahndreieck), by road number; empty when none. Two interchange points of the location code list are one interchange when they carry one name within 3 km, or lie within 200 m whatever their names."`
}

// MotorwayCounts are a motorway's situations now by kind.
type MotorwayCounts struct {
	Closures  int `json:"closures"`
	Jams      int `json:"jams"`
	Warnings  int `json:"warnings"`
	Roadworks int `json:"roadworks"`
}

// MotorwayEnds are a motorway's two end junctions.
type MotorwayEnds struct {
	From string `json:"from"`
	To   string `json:"to"`
}

// MotorwaysEnvelope is the enveloped answer of listMotorways.
type MotorwaysEnvelope struct {
	Data []MotorwayRow `json:"data"`
	// Suggestions are the junction names nearest a search that named
	// nothing.
	Suggestions []string `json:"suggestions,omitempty" doc:"With q naming a junction or town and no motorway listed: the junction names nearest its spelling, nearest first (at most roads.motorway_search_suggestions); absent else."`
	Meta        DataMeta `json:"meta"`
	Links       Links    `json:"links"`
}

// MotorwaysOutput is the response of listMotorways.
type MotorwaysOutput struct {
	CacheControl string `header:"Cache-Control"`
	Body         MotorwaysEnvelope
}

// motorwayRow is a motorway's row of the catalogue.
func motorwayRow(m roads.Motorway) MotorwayRow {
	out := MotorwayRow{Road: m.Road, Name: m.Name, LengthKm: m.LengthKm, States: append([]string{}, m.States...),
		Junctions: m.Junctions, Situations: m.Situations, SourceFamily: m.Family, Lamp: string(m.Lamp), WorstDelayS: m.WorstDelayS,
		Meets: append([]string{}, m.Meets...), DistanceM: m.DistanceM}
	if c := m.Counts; c != nil {
		out.Counts = &MotorwayCounts{Closures: c.Closures, Jams: c.Jams, Warnings: c.Warnings, Roadworks: c.Roadworks}
	}
	if e := m.Ends; e != nil {
		out.Ends = &MotorwayEnds{From: e.From, To: e.To}
	}
	for _, j := range m.Exits {
		out.Exits = append(out.Exits, MotorwayExit{MotorwayJunction: motorwayJunction(j), Km: j.Km, Order: j.Order})
	}
	if m.Hits != nil {
		hits := make([]MotorwayExit, len(m.Hits))
		for i, j := range m.Hits {
			hits[i] = MotorwayExit{MotorwayJunction: motorwayJunction(j), Km: j.Km, Order: j.Order}
		}
		out.Hits = &hits
	}
	return out
}

func registerMotorways(api huma.API, s *server, op huma.Operation) {
	op.Summary = "The motorways: length, Länder, junctions, situations now"
	op.Description = "The motorway catalogue (the site's motorway index, list, top list and exits): each motorway with its length, the Länder it runs through, its junction count, the count of its situations in force now, its lamp and the motorways it meets; with road, its junctions in number order; with q, the motorways a number, junction or town search names. By road number. MCP counterpart: motorway traffic. Needs the scope roads."
	featureResponses(api, &op, "The operation is switched off on this instance (feature-disabled), or at is no German place (not-found): the platform judges it as its index around a remembered place does, inside the national boundary with a Gemeinde within 50 km (with no boundary loaded, a Gemeinde within 15 km), and shows nothing around a position abroad.")
	huma.Register(api, op, func(ctx context.Context, in *MotorwaysInput) (*MotorwaysOutput, error) {
		if err := s.featuresOff(ctx); err != nil {
			return nil, err
		}
		limit := in.Limit
		if limit == 0 {
			limit = roads.CatalogueDefaultLimit
			if in.near != nil {
				limit = roads.NearListMax
			}
		}
		a, err := s.features.Motorways(ctx, principalFrom(ctx).Key, roads.CatalogueQuery{State: in.State, Road: in.road, Limit: limit, WithExits: in.WithExits, Near: in.near, Search: in.Q})
		if err != nil {
			return nil, s.featureProblem(ctx, err)
		}
		out := make([]MotorwayRow, len(a.Motorways))
		for i, m := range a.Motorways {
			out[i] = motorwayRow(m)
		}
		return &MotorwaysOutput{CacheControl: noStore, Body: MotorwaysEnvelope{Data: out, Suggestions: a.Suggestions,
			Meta: s.dataMeta(ctx, a.Meta.Families, a.Meta.At, a.Meta.Partial, partialDetail), Links: s.selfLink(ctx)}}, nil
	})
}
