package httpapi

import (
	"context"
	"strconv"

	"github.com/danielgtaylor/huma/v2"

	pagecat "github.com/mavrovde/viafrei-api/internal/domain/catalogue"
)

// StateCapital is a capital of a Land.
type StateCapital struct {
	ID   *string `json:"id" nullable:"true" doc:"The place id of its Gemeinde, as listPlaces gives it; null when the gazetteer holds it not."`
	AGS  string  `json:"ags" doc:"Its Gemeinde's official key (AGS, 8 digits)."`
	Name string  `json:"name" doc:"Its name, as the site's Land page names it."`
	Slug *string `json:"slug" nullable:"true" doc:"Its place page slug, as listCatalogue kind=places names it; null when it has none."`
}

// StateTown is one of a Land's largest towns.
type StateTown struct {
	ID         string          `json:"id" doc:"The place id, as listPlaces gives it."`
	AGS        string          `json:"ags" doc:"The Gemeinde's official key (AGS, 8 digits)."`
	Name       string          `json:"name" doc:"Its name in the gazetteer."`
	Slug       *string         `json:"slug" nullable:"true" doc:"Its place page slug, as listCatalogue kind=places names it; null when it has none."`
	Population *int            `json:"population" nullable:"true" doc:"Its population in the gazetteer; null when none is stated."`
	Lamp       *string         `json:"lamp" nullable:"true" enum:"green,amber,red" doc:"The lamp of the Autobahn GmbH situations placed at it (red: a closure or a jam of 30 minutes or more; amber: any other; green: none); null when they were not read."`
	Counts     *MotorwayCounts `json:"counts" doc:"The Autobahn GmbH situations in force whose nearest Gemeinde centre (within 20 km) is it, by kind (warnings: those that are no jam); null when they were not read."`
}

// StateExtent is the box a Land's map is framed to.
type StateExtent struct {
	Lat0 float64 `json:"lat0" doc:"The least latitude of the Land's Gemeinde centres (WGS 84)."`
	Lon0 float64 `json:"lon0" doc:"The least longitude of the Land's Gemeinde centres."`
	Lat1 float64 `json:"lat1" doc:"The greatest latitude of the Land's Gemeinde centres."`
	Lon1 float64 `json:"lon1" doc:"The greatest longitude of the Land's Gemeinde centres."`
}

// StateFactsData is the answer of getStateFacts.
type StateFactsData struct {
	State      string         `json:"state" doc:"The Land's code."`
	AreaKm2    *float64       `json:"areaKm2" nullable:"true" doc:"Its area in km², the Destatis Gemeindeverzeichnis figure (31.12.2024) as printed; null when the key may not read it."`
	Capitals   []StateCapital `json:"capitals" doc:"Its capitals: one, or for Bremen its two cities."`
	Neighbours []string       `json:"neighbours" doc:"The Länder it borders, by code."`
	Cities     []StateTown    `json:"cities" doc:"Its ten most populous Gemeinden, the most populous first."`
	Extent     *StateExtent   `json:"extent" doc:"The box around the centres of its Gemeinden in the BKG gazetteer, as the site's Land page frames its map; null when the gazetteer holds none of the Land."`
	// CitySituations tells why the cities' counts and lamps are null.
	CitySituations string `json:"citySituations" enum:"read,not_permitted,not_fresh" doc:"Whether the cities carry their Autobahn GmbH situations: read; not_permitted when the key may not read them (meta.partial is then true); not_fresh when the Autobahn GmbH's listing was not confirmed recently enough, as the site's Land page then states none. With not_permitted or not_fresh every city's counts and lamp are null; read when no city is listed and the key may read them."`
}

// StateFactsEnvelope is the enveloped answer of getStateFacts.
type StateFactsEnvelope struct {
	Data  StateFactsData `json:"data"`
	Meta  PageMeta       `json:"meta"`
	Links Links          `json:"links"`
}

// StateFactsOutput is the response of getStateFacts.
type StateFactsOutput struct {
	CacheControl string `header:"Cache-Control"`
	Body         StateFactsEnvelope
}

func registerStateFacts(api huma.API, s *server, op huma.Operation) {
	op.Summary = "What is a Land, and which are its towns"
	op.Description = "One Land's reference facts with its largest towns now, as the site's Land page states them: its area (Destatis), its capitals, the Länder it borders, and its ten most populous Gemeinden, the most populous first, each with the Autobahn GmbH situations in force whose nearest Gemeinde centre is it (counts and the lamp they give); those are null when the key may not read the Autobahn GmbH's situations or they are not fresh, and data.citySituations says which; and the box of its Gemeinde centres the page frames its map to. Needs the scope places."
	featureResponses(api, &op, featureOffDoc)
	huma.Register(api, op, func(ctx context.Context, in *StateInput) (*StateFactsOutput, error) {
		if err := s.featuresOff(ctx); err != nil {
			return nil, err
		}
		a, err := s.features.StateFacts(ctx, principalFrom(ctx).Key, in.State)
		if err != nil {
			return nil, s.featureProblem(ctx, err)
		}
		data := StateFactsData{State: a.State, AreaKm2: a.AreaKm2, Capitals: make([]StateCapital, len(a.Capitals)),
			Neighbours: append([]string{}, a.Neighbours...), Cities: make([]StateTown, len(a.Towns)), CitySituations: string(a.Situations)}
		for i, c := range a.Capitals {
			data.Capitals[i] = StateCapital{AGS: c.AGS, Name: c.Name, Slug: c.Slug}
			if c.ID != "" {
				id := c.ID
				data.Capitals[i].ID = &id
			}
		}
		if e := a.Extent; e != nil {
			data.Extent = &StateExtent{Lat0: e.Lat0, Lon0: e.Lon0, Lat1: e.Lat1, Lon1: e.Lon1}
		}
		for i, t := range a.Towns {
			data.Cities[i] = StateTown{ID: t.ID, AGS: t.AGS, Name: t.Name, Slug: t.Slug, Population: t.Population}
			if c := t.Counts; c != nil {
				lamp := string(c.Lamp())
				data.Cities[i].Lamp = &lamp
				data.Cities[i].Counts = &MotorwayCounts{Closures: c.Closures, Jams: c.Jams, Warnings: c.Warnings, Roadworks: c.Roadworks}
			}
		}
		return &StateFactsOutput{CacheControl: noStore, Body: StateFactsEnvelope{Data: data,
			Meta: PageMeta{DataMeta: s.dataMeta(ctx, a.Meta.Families, a.Meta.At, a.Meta.Partial, partialDetail), Page: statePage(a.State)}, Links: s.selfLink(ctx)}}, nil
	})
}

// statePage is the address of the page of the Land of code state (01 to 16).
func statePage(state string) *PageAddress {
	n, _ := strconv.Atoi(state)
	return fixedPage(pagecat.LandSlugs[n-1])
}
