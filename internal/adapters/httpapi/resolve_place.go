package httpapi

import (
	"cmp"
	"context"

	"github.com/danielgtaylor/huma/v2"

	"github.com/mavrovde/viafrei-api/internal/app/features"
	"github.com/mavrovde/viafrei-api/internal/domain/geo"
	"github.com/mavrovde/viafrei-api/internal/domain/places"
)

// ResolvePlaceInput is the input of resolvePlace.
type ResolvePlaceInput struct {
	Q string `query:"q" required:"true" minLength:"2" maxLength:"80" example:"Neustadt" doc:"The place as typed: a town, a district, a station or stop, a landmark or other place of interest, an address, a motorway junction; case, umlauts written out (koeln for Köln), accents and punctuation do not matter; any of its names (an English one too) answers."`
}

// ResolvedAlternative is another place of the same name the label names.
type ResolvedAlternative struct {
	Name string `json:"name" doc:"How the label names it."`
	Kind string `json:"kind" doc:"Its kind."`
}

// SuggestedPlace is a place near what a text says, never the answer to it.
type SuggestedPlace struct {
	Name         string   `json:"name" doc:"Its name, with the Land or the kind where several are alike."`
	Kind         string   `json:"kind" doc:"Its kind."`
	Location     Position `json:"location"`
	DistrictCode *string  `json:"districtCode" nullable:"true" doc:"The municipality key (AGS) of a town; null for any other place."`
	Poi          *Poi     `json:"poi" doc:"The place of interest it is, as getPoi answers it: its kind (a car park among them), who may park there, and all it states; null for any other place."`
}

// ResolvedPlace is the one place a text names.
type ResolvedPlace struct {
	Name         string                `json:"name" doc:"The place's name: the label without the other places of the same name."`
	Label        string                `json:"label" doc:"What the answer says of the place, with its kind and the alternatives where the name is shared."`
	Kind         string                `json:"kind" doc:"The kind of the place."`
	Location     Position              `json:"location"`
	DistrictCode *string               `json:"districtCode" nullable:"true" doc:"The municipality key (AGS) of a town; null for any other place."`
	State        *string               `json:"state" nullable:"true" doc:"The Land a town lies in, in the request's language; null for any other place. With kreis it tells a town from a better-known place of the same name elsewhere (Rom in Mecklenburg-Vorpommern)."`
	Kreis        *string               `json:"kreis" nullable:"true" doc:"The Kreis a town lies in, in German, as listPlaces states it; null for any other place."`
	Alternatives []ResolvedAlternative `json:"alternatives" doc:"The other places of the same name the label names; empty when none."`
	Poi          *Poi                  `json:"poi" doc:"Where kind is poi, the place of interest as getPoi answers it: its kind (a car park among them), who may park there, and all it states; null for any other place."`
}

// ResolvePlaceEnvelope is the enveloped answer of resolvePlace.
type ResolvePlaceEnvelope struct {
	Data  *ResolvedPlace   `json:"data" doc:"The place; null when the text names no one place (none, or several alike): meta.unresolved then says why."`
	Meta  ResolvePlaceMeta `json:"meta"`
	Links Links            `json:"links"`
}

// ResolvePlaceMeta is the meta member of resolvePlace.
type ResolvePlaceMeta struct {
	DataMeta
	// Unresolved and Suggestions are additive.
	Unresolved  *string          `json:"unresolved" nullable:"true" enum:"ambiguous,outside_germany,not_found,address_not_found,house_number,no_coordinate,gazetteer_empty" doc:"Why data is null; null when a place is given. outside_germany: the text names another country, alone or beside the place (Wien, Österreich). ambiguous: several places alike bear the name (meta.suggestions). not_found: no place held is called what the text says; what is merely similar is in meta.suggestions. address_not_found: no such address is held. house_number: a street with a house number, and no addresses are held. no_coordinate: the place is held without a position. gazetteer_empty: the places are not loaded. Open enumeration."`
	Suggestions []SuggestedPlace `json:"suggestions" doc:"Where data is null: for ambiguous the places that bear the name; for not_found the places whose names are nearest the text, which the text does not name as it stands: offer them as a question, and take none for the answer. Empty when there are none, and beside a place."`
}

// ResolvePlaceOutput is the response of resolvePlace.
type ResolvePlaceOutput struct {
	CacheControl string `header:"Cache-Control"`
	Body         ResolvePlaceEnvelope
}

func registerResolvePlace(api huma.API, s *server, op huma.Operation) {
	op.Summary = "The one place a text names"
	op.Description = "The one place a free text names, as the platform's resolver reads it: a town by its gazetteer point, a stop, station, landmark or other place of interest, an address or a motorway junction where the text names one ('Berlin Alexanderplatz'), the other places of the same name said as alternatives ('Sylt (town), also: Sylt (island)'). The label is what the answer says; meta.attribution credits the sources the place came from. data is null when the text names no one place, and meta.unresolved says why; a place whose name is only similar to the text is never the answer and stands in meta.suggestions. Needs the scope places."
	featureResponses(api, &op, "Not used by this operation.")
	op.Extensions[counterpartExtension] = "place resolver"
	huma.Register(api, op, func(ctx context.Context, in *ResolvePlaceInput) (*ResolvePlaceOutput, error) {
		if err := s.featuresOff(ctx); err != nil {
			return nil, err
		}
		a, err := s.features.ResolvePlace(ctx, principalFrom(ctx).Key, in.Q)
		if err != nil {
			return nil, s.featureProblem(ctx, err)
		}
		return &ResolvePlaceOutput{CacheControl: noStore, Body: resolvePlaceEnvelope(s, ctx, a)}, nil
	})
}

func resolvePlaceEnvelope(s *server, ctx context.Context, a features.ResolveAnswer) ResolvePlaceEnvelope {
	env := ResolvePlaceEnvelope{Meta: ResolvePlaceMeta{DataMeta: s.dataMeta(ctx, a.Meta.Families, a.Meta.At, a.Meta.Partial, partialDetail), Suggestions: []SuggestedPlace{}}, Links: s.selfLink(ctx)}
	r := a.Resolution
	poiOf := func(key int64) *Poi {
		p, ok := a.Pois[key]
		if !ok {
			return nil
		}
		v := poi(ctx, p, a.Meta.At)
		return &v
	}
	if r.Kind != places.ResolvedPoint {
		why := cmp.Or(r.Reason, "ambiguous")
		env.Meta.Unresolved = &why
		for _, o := range r.Suggestions {
			p := SuggestedPlace{Name: o.Label, Kind: places.ResolvedKind(o.Kind, "", o.AGS), Location: position(geo.Point{Lat: o.Lat, Lon: o.Lon}), Poi: poiOf(o.PoiKey)}
			if o.AGS != "" {
				p.DistrictCode = &o.AGS
			}
			env.Meta.Suggestions = append(env.Meta.Suggestions, p)
		}
		return env
	}
	p := &ResolvedPlace{Name: places.ChosenName(r, a.Lang), Label: r.Label, Kind: places.ResolvedKind(r.PlaceKind, r.Via, r.AGS),
		Location: position(geo.Point{Lat: r.Lat, Lon: r.Lon}), Alternatives: []ResolvedAlternative{},
		State: r.LandName, Kreis: r.Kreis, Poi: poiOf(r.PoiKey)}
	if r.AGS != "" {
		p.DistrictCode = &r.AGS
	}
	for _, o := range r.Alternatives {
		p.Alternatives = append(p.Alternatives, ResolvedAlternative{Name: o.Label, Kind: places.ResolvedKind(o.Kind, "", "")})
	}
	env.Data = p
	return env
}
