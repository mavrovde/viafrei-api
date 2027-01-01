package httpapi

import (
	"context"
	"fmt"

	"github.com/danielgtaylor/huma/v2"

	"github.com/mavrovde/viafrei-api/internal/app/features"
	"github.com/mavrovde/viafrei-api/internal/domain/places"
)

// addressDefaultLimit is the platform's: three addresses, more than one
// when the same address carries more than one OpenStreetMap object.
const addressDefaultLimit = 3

// AddressInput is the input of listAddresses.
type AddressInput struct {
	Q     string `query:"q" required:"true" minLength:"5" maxLength:"120" example:"Marktweg 1, 10001 Neustadt" doc:"The address as typed: street and house number, then a postcode or a town or both (\"Hauptstr. 12, 50667 Köln\")."`
	Limit int    `query:"limit" minimum:"1" maximum:"5" doc:"Most addresses to return; default 3."`
	query places.AddressQuery
}

// Resolve reads the address (huma calls it after the schema checks): a
// street and a number with no postcode and no town is refused.
func (a *AddressInput) Resolve(huma.Context) []error {
	q, ok := places.ParseAddress(a.Q)
	if !ok {
		return []error{&huma.ErrorDetail{Location: "query.q", Message: "give a street and a house number with a postcode or a town", Value: a.Q}}
	}
	a.query = q
	return nil
}

// Address is an address of an answer.
type Address struct {
	Street       *string  `json:"street" nullable:"true" doc:"The street; null when not mapped."`
	HouseNumber  *string  `json:"number" nullable:"true" doc:"The house number; null when not mapped."`
	Postcode     *string  `json:"postcode" nullable:"true" doc:"The postcode; null when not mapped."`
	Place        *string  `json:"place" nullable:"true" doc:"The town; null when not mapped."`
	Land         *string  `json:"land" nullable:"true" doc:"The Land; null when not known."`
	Location     Position `json:"location"`
	DataAsOf     *string  `json:"dataAsOf" nullable:"true" doc:"The day of the OpenStreetMap extract (YYYY-MM-DD)."`
	SourceFamily string   `json:"sourceFamily"`
}

// ListedAddress is an address of listAddresses: the address, what its
// point was folded from and what is mapped at it (mcp #193).
type ListedAddress struct {
	Address
	OSMType    string   `json:"osmType" enum:"node,way,relation" doc:"The OpenStreetMap object the point is: node (an address point), way or relation (an outline, usually the building; the point is its centre)."`
	MergedFrom Merged   `json:"mergedFrom" doc:"The OpenStreetMap objects of this address folded into this one point: one door mapped more than once (street and number alike, postcode and town not contradicting, at most 150 m apart). A door mapped once has count 1 and spread 0."`
	FromFirstM *int     `json:"fromFirstM" nullable:"true" minimum:"0" doc:"How far in metres this address lies from the first one listed: the same street and number mapped again further than one door spans (150 m) is an address of its own, saying where it is. Null for the first."`
	Objects    []Object `json:"objects" doc:"The named things OpenStreetMap maps at this address: those whose own tags carry it, then those with no house number of their own within 30 m whose nearest address it is; one name's rows folded, with what they state alike (a place's own statement goes before that of its car park) and, for a car park, who may park there. Empty, never null, when none."`
}

// Merged is what an address's point was folded from.
type Merged struct {
	Count   int           `json:"count" minimum:"1" doc:"How many OpenStreetMap objects were folded into the point."`
	SpreadM int           `json:"spreadM" minimum:"0" doc:"The largest distance in metres of one of them from the point shown."`
	Points  []MergedPoint `json:"points" doc:"Each object folded, the one shown included."`
}

// MergedPoint is one OpenStreetMap object an address point was folded from.
type MergedPoint struct {
	OSMType   string   `json:"osmType" enum:"node,way,relation" doc:"node, way or relation."`
	Location  Position `json:"location"`
	DistanceM int      `json:"distanceM" minimum:"0" doc:"Its distance in metres from the point shown."`
}

// Object is one named thing mapped at an address.
type Object struct {
	Name         *string  `json:"name" nullable:"true" doc:"Its own name; null for a place without one, which its kind, operator or brand and street tell then: never made up, and the operator is never a name."`
	NearStreet   *string  `json:"nearStreet" nullable:"true" doc:"For a place without a name and a street of its own, the street of this address, its nearest: say \"near\" it, never \"in\" it. Null otherwise."`
	Brand        *string  `json:"brand" nullable:"true" doc:"The brand all its rows state; null when none does or they differ."`
	Operator     *string  `json:"operator" nullable:"true" doc:"The operator all its rows state; null when none does or they differ."`
	AlsoNamed    []string `json:"alsoNamed" doc:"The other names its folded rows carry; empty when none."`
	Kinds        []string `json:"kinds" doc:"Its OpenStreetMap kinds (key=value, such as building=house or office=ngo), in the order met."`
	DistanceM    int      `json:"distanceM" minimum:"0" doc:"Its distance in metres from the nearest point of the address."`
	OwnAddress   bool     `json:"ownAddress" doc:"Whether its own tags carry this address; false: it has no house number of its own and this is its nearest address."`
	Location     Position `json:"location"`
	SourceFamily string   `json:"sourceFamily"`
	// The rule is that of the car parks among kinds.
	CarParkRule
	HasSeveralRules bool `json:"hasSeveralRules" doc:"True when car parks of this name at the address have different rules: whoMayPark, forVehicles and ruleStatedBy are then null."`
	// The facts are those the rows agree on.
	StatedFacts
}

// AddressData is the data of listAddresses: the addresses, as the
// platform's address search states them (no identifier, no reading of the
// typed text: docs/parity.md).
type AddressData struct {
	Addresses []ListedAddress `json:"addresses"`
}

// AddressEnvelope is the enveloped answer of listAddresses.
type AddressEnvelope struct {
	Data  AddressData `json:"data"`
	Meta  PagedMeta   `json:"meta"`
	Links Links       `json:"links"`
}

// AddressOutput is the response of listAddresses.
type AddressOutput struct {
	CacheControl string `header:"Cache-Control"`
	Body         AddressEnvelope
}

func registerAddress(api huma.API, s *server, op huma.Operation) {
	op.Summary = "An address"
	op.Description = "The addresses OpenStreetMap maps for a typed street and house number in a postcode or a town, those in the postcode first; one door mapped more than once is one address (mergedFrom), and each names what is mapped at it (objects). Needs the scope places."
	featureResponses(api, &op, "Not used by this operation.")
	op.Extensions[counterpartExtension] = "address search"
	huma.Register(api, op, func(ctx context.Context, in *AddressInput) (*AddressOutput, error) {
		if err := s.featuresOff(ctx); err != nil {
			return nil, err
		}
		q := in.query
		q.Limit = in.Limit
		if q.Limit == 0 {
			q.Limit = addressDefaultLimit
		}
		a, err := s.features.Addresses(ctx, principalFrom(ctx).Key, q)
		if err != nil {
			return nil, s.featureProblem(ctx, err)
		}
		return &AddressOutput{CacheControl: noStore, Body: addressEnvelope(s, ctx, a, q)}, nil
	})
}

func addressEnvelope(s *server, ctx context.Context, a features.AddressAnswer, q places.AddressQuery) AddressEnvelope {
	data := AddressData{Addresses: make([]ListedAddress, len(a.Addresses))}
	for i, v := range a.Addresses {
		data.Addresses[i] = ListedAddress{Address: Address{Street: v.Street, HouseNumber: v.HouseNumber, Postcode: v.Postcode, Place: v.Place, Land: v.Land,
			Location: position(v.Location), DataAsOf: day(v.DataAsOf), SourceFamily: v.Family}, OSMType: v.OSMType,
			MergedFrom: Merged{Count: max(len(v.Points), 1), SpreadM: v.SpreadM, Points: make([]MergedPoint, len(v.Points))},
			FromFirstM: v.FromFirstM, Objects: make([]Object, len(v.Objects))}
		for j, p := range v.Points {
			data.Addresses[i].MergedFrom.Points[j] = MergedPoint{OSMType: p.OSMType, Location: position(p.Location), DistanceM: p.DistanceM}
		}
		for j, o := range v.Objects {
			v := Object{Name: o.Name, NearStreet: o.NearStreet, Brand: o.Brand, Operator: o.Operator, AlsoNamed: o.AlsoNamed, Kinds: o.Kinds, DistanceM: o.DistanceM,
				OwnAddress: o.OwnAddress, Location: position(o.Location), SourceFamily: o.Family,
				HasSeveralRules: o.HasSeveralRules, StatedFacts: statedFacts(ctx, fmt.Sprint("address object ", o.Keys), o.Facts, a.Meta.At)}
			if o.Rule != nil {
				v.CarParkRule = carParkRule(*o.Rule)
			}
			data.Addresses[i].Objects[j] = v
		}
	}
	return AddressEnvelope{Data: data,
		Meta:  PagedMeta{DataMeta: s.dataMeta(ctx, a.Meta.Families, a.Meta.At, a.Meta.Partial, partialDetail), Page: Page{Limit: q.Limit}},
		Links: s.selfLink(ctx)}
}
