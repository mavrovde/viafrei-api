package httpapi

import (
	"context"
	"encoding/json"
	"reflect"
	"slices"
	"time"

	"github.com/danielgtaylor/huma/v2"

	pagecat "github.com/mavrovde/viafrei-api/internal/domain/catalogue"
)

// RoadFactsInput is the input of getRoadFacts: the road, and its Land for a
// Land's road.
type RoadFactsInput struct {
	Road  string `path:"road" pattern:"^[BLSbls][1-9][0-9]{0,3}[A-Za-z]?$" example:"L249" doc:"The road: a Bundesstraße (B51, B96n), a Landesstraße (L249) or a Staatsstraße (S84), case-insensitive. A motorway or a Kreisstraße is a 400."`
	State string `query:"state" pattern:"^(0[1-9]|1[0-6])$" example:"01" doc:"The Land of an L or S road, by its two-digit key (01 to 16): required for an L or S road, refused for a B road (a 400)."`
	page  pagecat.RoadPage
}

// Resolve reads the road page the input asks.
func (in *RoadFactsInput) Resolve(huma.Context) []error {
	p, err := pagecat.RoadPageOf(in.Road, in.State)
	if err != nil {
		return []error{&huma.ErrorDetail{Location: "query.state", Message: err.Error(), Value: in.State}}
	}
	in.page = p
	return nil
}

// RoadFactsMotorway is a motorway junction near the road.
type RoadFactsMotorway struct {
	Motorway string  `json:"motorway" example:"A1"`
	Number   *string `json:"number" nullable:"true" example:"77" doc:"The junction's number; null when the list gives none."`
	Name     string  `json:"name" example:"Münster-Süd"`
	Slug     string  `json:"slug" example:"a1/exit-77-muenster-sued" doc:"Its exit page, as the exit pages of the catalogue are addressed: <motorway>/<junction>."`
}

// RoadFactsObject is a filling station, charging site or car park at the
// road.
type RoadFactsObject struct {
	ID           string  `json:"id" doc:"Its id, as the operations of its kind give it."`
	Name         *string `json:"name" nullable:"true"`
	Operator     *string `json:"operator" nullable:"true" doc:"A filling station's brand, else the operator; null when none is stated."`
	Town         *string `json:"town" nullable:"true" doc:"The town of its address; null for a car park and when none is stated."`
	Slug         *string `json:"slug" nullable:"true" doc:"The slug of its page on the site; null for a car park, one without a page, and a key without the scope site."`
	Lat          float64 `json:"lat"`
	Lon          float64 `json:"lon"`
	DistanceM    int     `json:"distanceM" doc:"How far it lies from the nearest point known of the road, in metres, as the crow flies."`
	SourceFamily string  `json:"sourceFamily" doc:"Its credit in meta.attribution."`
}

// RoadFactsObjects are the objects of one kind at the road.
type RoadFactsObjects struct {
	Total          int               `json:"total" doc:"How many there are, of the sources the key may read."`
	SourceFamilies []string          `json:"sourceFamilies" doc:"The families of all of them, not only of the nearest, sorted: whom the total is to be credited to. Each is credited in meta.attribution; empty when there is none."`
	Nearest        []RoadFactsObject `json:"nearest" maxItems:"20" doc:"The nearest to the road first, roads.lasting_nearest at most (5 by default)."`
}

// NullableRoadFactsObjects are the objects of one kind, or null.
type NullableRoadFactsObjects struct{ O *RoadFactsObjects }

// MarshalJSON writes the objects, or null.
func (n NullableRoadFactsObjects) MarshalJSON() ([]byte, error) { return json.Marshal(n.O) }

// Schema is the objects' schema, inline, with null allowed.
func (NullableRoadFactsObjects) Schema(r huma.Registry) *huma.Schema {
	s := huma.SchemaFromType(r, reflect.TypeFor[RoadFactsObjects]())
	s.Nullable = true
	return s
}

// RoadFactsMessages sum up the stored messages on the road.
type RoadFactsMessages struct {
	Total     int                    `json:"total" doc:"How many messages of the traffic centres and how many roadworks of the cities and Länder that affect traffic are stored with the road's number, open or ended, however long ago; a roadwork drawn twice at one spot counts once, as listRoadSituations lists it. 0 when there is none."`
	FirstSeen *time.Time             `json:"firstSeen" nullable:"true" doc:"When the first of them was first seen; null without one."`
	LastSeen  *time.Time             `json:"lastSeen" nullable:"true" doc:"When one of them was last seen."`
	Kinds     []RoadFactsMessageKind `json:"kinds" doc:"How many of each kind, the most frequent first; together they are the total."`
	// SourceFamilies is additive.
	SourceFamilies []string `json:"sourceFamilies" doc:"The families of all of them, sorted: whom the total is to be credited to. Each is credited in meta.attribution; empty when there is none."`
}

// RoadFactsMessageKind is how many stored messages of a kind the road has.
type RoadFactsMessageKind struct {
	Kind           string   `json:"kind" example:"roadworks" doc:"As listRoadSituations gives it. Open enumeration."`
	Total          int      `json:"total"`
	SourceFamilies []string `json:"sourceFamilies" doc:"The families the messages of this kind are of, sorted; each credited in meta.attribution."`
}

// RoadFactsData is the data member of getRoadFacts.
type RoadFactsData struct {
	Road              string                   `json:"road" example:"B51" doc:"The road's key, upper-cased."`
	State             *string                  `json:"state" nullable:"true" doc:"The Land of an L or S road; null for a B road."`
	Permanent         *bool                    `json:"permanent" nullable:"true" doc:"Whether the road's page holds something lasting, as the catalogue kind roads says it: the same for every key. null while that is not known (the first minute after a start), never false then, and when no source may decide it."`
	States            []string                 `json:"states" doc:"The Länder it passes, by their two-digit keys, in road order."`
	Towns             []RoadSituationGemeinde  `json:"towns" doc:"The Gemeinden it passes, in road order: of each point the location-code list gives on the road, the Gemeinde whose centre is nearest; then, by name, those nearest the places of its stored messages (messages). A Gemeinde between two points, or one whose centre lies farther off than a neighbour's, is not named."`
	JunctionCount     int                      `json:"junctionCount" doc:"How many named junctions the location-code list gives on it."`
	FirstJunction     *string                  `json:"firstJunction" nullable:"true" doc:"The first named junction in road order; null when it has none."`
	LastJunction      *string                  `json:"lastJunction" nullable:"true"`
	MotorwayJunctions []RoadFactsMotorway      `json:"motorwayJunctions" doc:"The motorway junctions within roads.lasting_motorway_m (800 m by default) of a point of the road, in road order."`
	Messages          RoadFactsMessages        `json:"messages" doc:"What was ever reported on the road, as far as it is stored, of the sources the key may read: the messages of the traffic centres (roadworks, closures, accidents) and the roadworks a city or a Land publishes itself with the road's number. It counts open and ended ones alike and says nothing about now: listRoadSituations gives those in force or recently ended."`
	Fuel              NullableRoadFactsObjects `json:"fuel" doc:"The filling stations at the road, without prices: within roads.lasting_near_m (250 m by default) of a point the location-code list gives on it, or of the place of a stored message on it. What lies between two of those points is not found, so it is at least this many. null without the scope energy, and when the key may read no source of this kind: it is not known then, never 0."`
	Charging          NullableRoadFactsObjects `json:"charging" doc:"The public charging sites at the road, as fuel: those of the charging site list the site's charging pages are. null without the scope energy, and when the key may read no source of this kind: it is not known then, never 0."`
	Parking           NullableRoadFactsObjects `json:"parking" doc:"The car parks at the road, as fuel: lorry parks, park and ride sites and car parks, no bicycle parking; one that two sources name alike at the same point of the road is counted once. null without the scope parking, and when the key may read no source of this kind."`
}

// RoadFactsEnvelope is the enveloped answer of getRoadFacts.
type RoadFactsEnvelope struct {
	Data  RoadFactsData `json:"data"`
	Meta  PageMeta      `json:"meta"`
	Links Links         `json:"links"`
}

// RoadFactsOutput is the response of getRoadFacts.
type RoadFactsOutput struct {
	CacheControl string `header:"Cache-Control"`
	Body         RoadFactsEnvelope
}

func registerRoadFacts(api huma.API, s *server, op huma.Operation) {
	op.Summary = "What lies on a Bundesstraße or a Land's road, whatever happens on it"
	op.Description = "The lasting facts of a federal road (or a Land's road in its Land), which change with the road network and not with the traffic: the Länder and the Gemeinden it passes, how many junctions it has and the first and the last of them, the motorway junctions near it, and the filling stations, charging sites and car parks at it, each kind with its total and the nearest few; and how many messages and city roadworks on it are stored. The road is known by its points in the national location-code list and by the places of the messages stored on it, so what is said to be at it lies near one of those; its length is not stated, for no source gives it. A road only a city roadwork names has its count alone; one nothing names is a 404. Needs the scope roads; what lies at the road needs the scopes energy and parking too."
	featureResponses(api, &op, "The list of road points does not hold this road and no stored message or city roadwork names it, or the feature operations are switched off.")
	huma.Register(api, op, func(ctx context.Context, in *RoadFactsInput) (*RoadFactsOutput, error) {
		if err := s.featuresOff(ctx); err != nil {
			return nil, err
		}
		a, err := s.features.RoadFacts(ctx, principalFrom(ctx).Key, in.page)
		if err != nil {
			return nil, s.featureProblem(ctx, err)
		}
		f := a.Facts
		data := RoadFactsData{Road: a.Road.Key, Permanent: a.Permanent, States: append([]string{}, f.Lands...), Towns: make([]RoadSituationGemeinde, len(f.Towns)),
			JunctionCount: f.Junctions, MotorwayJunctions: make([]RoadFactsMotorway, len(f.Motorways))}
		if a.Road.Land != "" {
			data.State = &a.Road.Land
		}
		if f.Junctions > 0 {
			data.FirstJunction, data.LastJunction = &f.From, &f.To
		}
		for i, t := range f.Towns {
			data.Towns[i] = RoadSituationGemeinde(t)
		}
		for i, m := range f.Motorways {
			data.MotorwayJunctions[i] = RoadFactsMotorway{Motorway: m.Road, Name: m.Name, Slug: m.Slug()}
			if m.No != "" {
				data.MotorwayJunctions[i].Number = &m.No
			}
		}
		data.Messages = RoadFactsMessages{SourceFamilies: []string{}, Kinds: make([]RoadFactsMessageKind, len(a.Kinds))}
		for i, k := range a.Kinds {
			data.Messages.Kinds[i] = RoadFactsMessageKind{Kind: k.Kind, Total: k.Total, SourceFamilies: append([]string{}, k.Families...)}
			data.Messages.SourceFamilies = append(data.Messages.SourceFamilies, k.Families...)
		}
		slices.Sort(data.Messages.SourceFamilies)
		data.Messages.SourceFamilies = slices.Compact(data.Messages.SourceFamilies)
		for _, m := range f.Messages {
			data.Messages.Total += m.Total
			if first := m.First.UTC(); data.Messages.FirstSeen == nil || first.Before(*data.Messages.FirstSeen) {
				data.Messages.FirstSeen = &first
			}
			if last := m.Last.UTC(); data.Messages.LastSeen == nil || last.After(*data.Messages.LastSeen) {
				data.Messages.LastSeen = &last
			}
		}
		data.Fuel, data.Charging, data.Parking = roadFactsObjects(f.Fuel), roadFactsObjects(f.Charging), roadFactsObjects(f.Parking)
		// It lists filling stations, so it is never stored (uncachedOperations).
		return &RoadFactsOutput{CacheControl: privateNoStore, Body: RoadFactsEnvelope{Data: data,
			Meta: PageMeta{DataMeta: s.dataMeta(ctx, a.Meta.Families, a.Meta.At, a.Meta.Partial, partialDetail), Page: fixedPage(a.Road.Slug())}, Links: s.selfLink(ctx)}}, nil
	})
}

// roadFactsObjects are the objects of one kind of the answer, null when no
// source the key may read here has any of the kind.
func roadFactsObjects(o pagecat.RoadObjects) NullableRoadFactsObjects {
	if !o.Known {
		return NullableRoadFactsObjects{}
	}
	out := &RoadFactsObjects{Total: o.Total, SourceFamilies: append([]string{}, o.Families...), Nearest: make([]RoadFactsObject, len(o.Nearest))}
	for i, v := range o.Nearest {
		out.Nearest[i] = RoadFactsObject{ID: v.ID, Name: v.Name, Operator: v.Operator, Town: v.Town, Slug: v.Slug, Lat: v.Lat, Lon: v.Lon, DistanceM: int(v.Metres + 0.5), SourceFamily: v.Family}
	}
	return NullableRoadFactsObjects{out}
}
