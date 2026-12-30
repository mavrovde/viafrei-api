package httpapi

import (
	"context"
	"strings"

	"github.com/danielgtaylor/huma/v2"

	"github.com/mavrovde/viafrei-api/internal/domain/geo"
	"github.com/mavrovde/viafrei-api/internal/domain/places"
)

// The place search (FR-PLACE): the place a name means, for every operation
// that asks a position.

const placesDefaultLimit = 5

// PlacesInput is the input of listPlaces.
type PlacesInput struct {
	Q       string `query:"q" minLength:"2" maxLength:"80" example:"Neustadt" doc:"The place name as typed: case, umlauts written out (koeln for Köln), accents and punctuation do not matter; any of its names (an English one too) answers. Required, unless geoname_id asks for a city district instead."`
	Kind    string `query:"kind" enum:"municipality,district,locality,region,state,station_area,motorway,junction,postcode" doc:"Only places of this kind. Default: every kind but postcode. motorway and junction are the gazetteer's motorway places; a q that starts with a junction word (AK, AD, AS, Kreuz, Dreieck, Anschlussstelle, interchange, junction, exit ...) asks for a junction by the name after it. postcode asks for one German postcode, computed from the OpenStreetMap addresses that carry it: q is a whole postcode, five digits (10115), alone or with its town before or after it (34121 Kassel, Kassel 34121), which answers only when the town is the postcode's own; any other q, a part of a postcode among it, answers none and credits nothing. It answers one place at most and never more to page. With postcode, radius_m, state and kreis are refused, and so is a limit above 1."`
	At      string `query:"at" pattern:"^-?[0-9]{1,3}(\\.[0-9]+)?,-?[0-9]{1,3}(\\.[0-9]+)?$" example:"53.55,10.0" doc:"A position to tell same-named places apart: lat,lon in decimal degrees (WGS 84). Every place then carries its distance from it."`
	RadiusM int    `query:"radius_m" minimum:"1000" maximum:"200000" doc:"With at, keep only places within this many metres. Default: none dropped."`
	Limit   int    `query:"limit" minimum:"1" maximum:"10" doc:"Most places to return, best match first; default 5."`
	State   string `query:"state" pattern:"^(0[1-9]|1[0-6])$" example:"15" doc:"Only places in this Land, by its official key (01 to 16, 15 Sachsen-Anhalt), as districtCode starts: tells namesakes apart beyond the limit. Default: every Land."`
	Kreis   string `query:"kreis" pattern:"^[0-9]{5}$" example:"15002" doc:"Only places in this Kreis or kreisfreie Stadt, by its five-digit official key (15002 Halle (Saale)), as districtCode starts. With state, it must lie in that Land. Default: every Kreis."`
	// GeonameID asks for one city district by its GeoNames id (#385).
	GeonameID int `query:"geoname_id" minimum:"1" maximum:"999999999" doc:"Instead of q, the one city district (kind locality) whose GeoNames id this is, as PlaceItem.geonameId names it: the key the platform's district picker names a district by. It answers that district, or none for an id no open city district carries. It takes no q, at, radius_m, state or kreis, a kind other than locality, or a limit above 1."`
	point     *geo.Point
}

// Resolve reads the position (huma calls it after the schema checks).
func (in *PlacesInput) Resolve(huma.Context) []error {
	if in.GeonameID != 0 {
		return in.districtByID()
	}
	if in.Q == "" {
		return []error{&huma.ErrorDetail{Location: "query.q", Message: "q is required unless geoname_id is given", Value: in.Q}}
	}
	if in.Kind == string(places.KindPostcode) {
		var errs []error
		for _, p := range []struct {
			name string
			set  bool
			v    any
		}{{"radius_m", in.RadiusM != 0, in.RadiusM}, {"state", in.State != "", in.State}, {"kreis", in.Kreis != "", in.Kreis}} {
			if p.set {
				errs = append(errs, &huma.ErrorDetail{Location: "query." + p.name, Message: "a postcode search takes no " + p.name, Value: p.v})
			}
		}
		// One whole postcode, one row at most: data-steward ruling
		// 2026-12-04 (#364), a paged list is a Derivative Database.
		if in.Limit > 1 {
			errs = append(errs, &huma.ErrorDetail{Location: "query.limit", Message: "a postcode search answers one postcode: limit is at most 1", Value: in.Limit})
		}
		if len(errs) > 0 {
			return errs
		}
	}
	if in.State != "" && in.Kreis != "" && !strings.HasPrefix(in.Kreis, in.State) {
		return []error{&huma.ErrorDetail{Location: "query.kreis", Message: "the Kreis does not lie in the Land state names", Value: in.Kreis}}
	}
	if in.At == "" {
		return nil
	}
	p, err := geo.ParsePoint(in.At)
	if err != nil {
		return []error{&huma.ErrorDetail{Location: "query.at", Message: err.Error(), Value: in.At}}
	}
	in.point = &p
	return nil
}

// districtByID checks the parameters of a district read by GeoNames id: the
// id alone (kind locality at most, one row at most).
func (in *PlacesInput) districtByID() []error {
	var errs []error
	for _, p := range []struct {
		name string
		set  bool
		v    any
	}{{"q", in.Q != "", in.Q}, {"at", in.At != "", in.At}, {"radius_m", in.RadiusM != 0, in.RadiusM}, {"state", in.State != "", in.State}, {"kreis", in.Kreis != "", in.Kreis},
		{"kind", in.Kind != "" && in.Kind != "locality", in.Kind}, {"limit", in.Limit > 1, in.Limit}} {
		if p.set {
			errs = append(errs, &huma.ErrorDetail{Location: "query." + p.name, Message: "a district read by geoname_id takes no " + p.name, Value: p.v})
		}
	}
	return errs
}

// PlaceFacts is what a list of places says of each.
type PlaceFacts struct {
	PlaceSummary
	DistrictCode *string `json:"districtCode" nullable:"true" doc:"The official key of the district or Land the place lies in; null when not recorded."`
	DistanceM    *int    `json:"distanceM,omitempty" doc:"Distance from at in metres. Present when at is."`
	NameEn       *string `json:"nameEn,omitempty" doc:"The place's English name where it differs from name (Munich for München), as the platform's place search states it. Absent else."`
	Kreis        *string `json:"kreis,omitempty" doc:"The Kreis the place lies in, in German, as the platform's place search states it: kreisfreie Stadt for a town that is one, else Kreis and the district's name (kreisfreie Stadt and the name for a place in one; the name alone when it says Kreis or Region itself). Absent when none can be named, as for a district, a Land, a city-state and a stop."`
	AGS          *string `json:"ags,omitempty" doc:"The place's own official key when it is an AGS (Amtlicher Gemeindeschlüssel): a Gemeinde's eight digits, a district's five, a Land's two. Absent when the place has none, as a stop and a motorway have none."`
	PartOf       *string `json:"partOf,omitempty" doc:"For a city district (kind locality), the municipality it is part of; its Land and Kreis are that municipality's (districtCode, kreis). Absent for any other place."`
	Population   *int    `json:"population,omitempty" doc:"The place's population where the gazetteer holds one. Absent else, as for a stop, a junction and a motorway."`
	Slug         *string `json:"slug,omitempty" doc:"For a municipality with a place page, that page's slug (koeln), the key getPlaceOverview takes and listCatalogue kind=places names. Absent for any other place."`
	GeonameID    *int    `json:"geonameId,omitempty" minimum:"1" doc:"For a city district (kind locality), its GeoNames id: the key the platform's district picker names it by. Absent for any other place."`
	Postcode     *string `json:"postcode,omitempty" pattern:"^[0-9]{5}$" example:"10115" doc:"For a postcode (kind postcode), its five digits; the place's name is then its town (the town most of its addresses name, else the nearest Gemeinde within 15 km; the postcode itself when neither names one), its location the centre of its addresses and its id postcode: and the digits. The row is computed from OpenStreetMap's addresses (ODbL), not one of them. Absent for any other place."`
}

// PlaceItem is a place of a search, marked by how its name answers.
type PlaceItem struct {
	PlaceFacts
	Match string `json:"match" enum:"exact,similar" doc:"exact: the text asked names the place: every word of it is a word of one of the place's names (its own, its English one) or a usual abbreviation of one (Frankfurt a.M.), the word for what the place is (Insel Sylt), or something true of it (its Land: München, Bayern); a Gemeinde may be named without what its official name adds (Frankfurt for Frankfurt am Main). similar: the place's name resembles the text or holds a part of it (Wienhausen for Wien); it may or may not be what was meant. When no place is exact, offer the similar ones as a question, and do not take one for the answer."`
}

// PlacesQuery is meta.query of listPlaces.
type PlacesQuery struct {
	Q         string    `json:"q" doc:"The text asked for; empty when geoname_id is."`
	GeonameID *int      `json:"geonameId,omitempty" doc:"The GeoNames id asked for. Present when geoname_id is."`
	Kind      *string   `json:"kind" nullable:"true"`
	At        *Position `json:"at,omitempty" doc:"The position measured from. Present when at is."`
	RadiusM   *int      `json:"radiusM" nullable:"true"`
	State     *string   `json:"state,omitempty" doc:"The Land asked for. Present when state is."`
	Kreis     *string   `json:"kreis,omitempty" doc:"The Kreis asked for. Present when kreis is."`
}

// PlacesMeta is the meta member of listPlaces.
type PlacesMeta struct {
	DataMeta
	Page  Page        `json:"page"`
	Query PlacesQuery `json:"query"`
}

// PlacesEnvelope is the enveloped answer of listPlaces.
type PlacesEnvelope struct {
	Data  []PlaceItem `json:"data"`
	Meta  PlacesMeta  `json:"meta"`
	Links Links       `json:"links"`
}

// PlacesOutput is the response of listPlaces.
type PlacesOutput struct {
	CacheControl string `header:"Cache-Control"`
	Body         PlacesEnvelope
}

func registerPlaces(api huma.API, s *server, op huma.Operation) {
	op.Summary = "The places a name means"
	op.Description = "The places one of whose names answers the text, and the timetable stops whose name does (kind station_area, from the stop families the key may read), best match first, each marked as bearing the name or only similar to it (match): a whole name before the start of one, the start before a part, then the more prominent place, then the nearer to at. The id is what getPlaceOverview takes, and the location is what every position operation asks. With kind postcode, the one German postcode the text names instead, computed from the OpenStreetMap addresses that carry it, credited with ODbL's share-alike offer in meta.attribution (a postcode's id is not one getPlaceOverview takes). Needs the scope places."
	featureResponses(api, &op, "Not used by this operation.")
	op.Extensions[counterpartExtension] = "place search"
	huma.Register(api, op, func(ctx context.Context, in *PlacesInput) (*PlacesOutput, error) {
		if err := s.featuresOff(ctx); err != nil {
			return nil, err
		}
		name, land := places.SearchText(in.Q)
		q := places.Query{Text: name, Asked: in.Q, Region: land, Kind: places.Kind(in.Kind), At: in.point, Limit: in.Limit, GeonameID: in.GeonameID}
		if q.Limit == 0 {
			q.Limit = placesDefaultLimit
			if q.Kind == places.KindPostcode || q.GeonameID != 0 {
				q.Limit = 1
			}
		}
		query := PlacesQuery{Q: in.Q}
		if in.GeonameID != 0 {
			query.GeonameID = &in.GeonameID
		}
		if in.Kind != "" {
			query.Kind = &in.Kind
		}
		if in.State != "" {
			q.Region, query.State = in.State, &in.State
		}
		if in.Kreis != "" {
			q.Region, query.Kreis = in.Kreis, &in.Kreis
		}
		if in.point != nil {
			p := position(*in.point)
			query.At = &p
			if in.RadiusM != 0 {
				q.RadiusM = in.RadiusM
				query.RadiusM = &q.RadiusM
			}
		}
		a, err := s.features.Places(ctx, principalFrom(ctx).Key, q)
		if err != nil {
			return nil, s.featureProblem(ctx, err)
		}
		data := make([]PlaceItem, len(a.Items))
		for i, p := range a.Items {
			data[i] = PlaceItem{Match: "similar", PlaceFacts: PlaceFacts{
				PlaceSummary: PlaceSummary{ID: p.ID, Name: p.Name, Kind: string(p.Kind), Location: position(p.Location), SourceFamily: p.Family},
				DistrictCode: p.RegionCode, DistanceM: p.DistanceM, AGS: p.AGS(), NameEn: p.NameEn, Kreis: p.Kreis,
				PartOf: p.PartOf, Population: p.Population, Slug: p.Slug, GeonameID: p.GeonameID, Postcode: p.Postcode,
			}}
			if p.NamedBy(q) {
				data[i].Match = "exact"
			}
		}
		return &PlacesOutput{CacheControl: noStore, Body: PlacesEnvelope{
			Data: data,
			Meta: PlacesMeta{
				DataMeta: s.dataMeta(ctx, a.Families, a.At, a.Partial, partialDetail),
				Page:     Page{Limit: q.Limit, HasMore: a.HasMore},
				Query:    query,
			},
			Links: s.selfLink(ctx),
		}}, nil
	})
}
