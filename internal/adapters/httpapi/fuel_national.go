package httpapi

import (
	"context"
	"time"

	"github.com/danielgtaylor/huma/v2"

	"github.com/mavrovde/viafrei-api/internal/domain/energy"
)

// FuelNationalCheapest is the station of a grade's cheapest price:
// its published words, the Gemeinde its town names and when the price was
// observed. Never an id or a position.
type FuelNationalCheapest struct {
	Brand      *string          `json:"brand" nullable:"true" example:"Musterbrand" doc:"The station's brand, as published."`
	Name       *string          `json:"name" nullable:"true" example:"Muster Tankstelle" doc:"The station's name, as published."`
	Street     *string          `json:"street" nullable:"true" example:"Musterstraße" doc:"The station's street, as published."`
	HouseNo    *string          `json:"houseNo" nullable:"true" example:"1" doc:"The station's house number, as published."`
	Postcode   *string          `json:"postcode" nullable:"true" example:"99999" doc:"The station's postcode, as published."`
	City       *string          `json:"city" nullable:"true" example:"Musterstadt" doc:"The station's town, as published."`
	Town       NullableFuelTown `json:"town" doc:"The Gemeinde the station's town names among the five nearest, as the site links it; null when none matches."`
	ObservedAt time.Time        `json:"observedAt" doc:"When the price was observed (UTC)."`
}

// FuelNationalGrade is one MTS-K grade of the national figure.
type FuelNationalGrade struct {
	Grade        string               `json:"grade" enum:"diesel,e10,e5" example:"e10" doc:"The grade's code."`
	MedianEur    string               `json:"medianEur" example:"1.739" doc:"The median of the grade's prices inside the national window, in euros per litre, rounded half-up to the tenth of a cent."`
	CheapestEur  string               `json:"cheapestEur" example:"1.659" doc:"The cheapest price inside the national window, in euros per litre, as published (the newer observation, then the station's name, breaking a tie)."`
	Stations     int                  `json:"stations" example:"120" doc:"How many stations the figures were taken over: each station's latest positive price, the station not reported closed, inside the national window (fuel.national_window): one price per station."`
	ObservedFrom time.Time            `json:"observedFrom" doc:"The oldest observation the figures were taken over (UTC)."`
	ObservedTo   time.Time            `json:"observedTo" doc:"The newest observation the figures were taken over (UTC)."`
	Cheapest     FuelNationalCheapest `json:"cheapest" doc:"The station of the cheapest price."`
}

// FuelNationalData is the data member of getFuelNational.
type FuelNationalData struct {
	Grades        []FuelNationalGrade `json:"grades" maxItems:"3" doc:"The grades diesel, e10 and e5, in that order, each only when its prices inside the national window were read from at least the configured least sample of stations (fuel.national_min_stations); a grade below it is left out, never estimated. Empty when none qualifies."`
	WindowSeconds int64               `json:"windowSeconds" doc:"The window the figures are taken over, in seconds (fuel.national_window, 6 hours by default): only a price this young enters them. It is the national figure's own and may be longer than the cache window in which every other answer states a price current."`
}

// FuelNationalMeta is the meta member of getFuelNational: the credits and
// the note travel in the body, each once.
type FuelNationalMeta struct {
	ResponseMeta
	Attribution    []string       `json:"attribution" minItems:"2" maxItems:"2" doc:"The credits to show beside the figures, each once: the prices' line, then the gazetteer's line for the towns."`
	AttributionURL string         `json:"attributionUrl" format:"uri" doc:"Where the prices' credit links."`
	Notes          FuelBoardNotes `json:"notes"`
	Credits        []Attribution  `json:"credits" doc:"The credits of attribution in the structured form meta.attribution has in every other answer, one per family the figures read, each with its register line, licence and links: the prices' families, then the gazetteer's."`
}

// FuelNationalEnvelope is the enveloped answer of getFuelNational.
type FuelNationalEnvelope struct {
	Data  FuelNationalData `json:"data"`
	Meta  FuelNationalMeta `json:"meta"`
	Links Links            `json:"links"`
}

// FuelNationalOutput is the response of getFuelNational.
type FuelNationalOutput struct {
	CacheControl string `header:"Cache-Control"`
	Body         FuelNationalEnvelope
}

func registerFuelNational(api huma.API, s *server, op huma.Operation) {
	op.Summary = "The national fuel figure of the site"
	op.Description = "The site's national fuel figure, as its home page's fuel tile shows it: per grade (diesel, e10, e5) the median of the prices observed inside the national window (each station's newest price; windowSeconds names the window) rounded half-up to the tenth of a cent, the cheapest of them as published with its station's published words, how many stations the figures were taken over and their observation window. A grade read from fewer stations than the configured least sample is left out. Never an id, a position, a series or a figure per Land. Takes no parameter and no body. Only the site's own key may read it: every other key is refused source-not-permitted. Never cached by anyone: private, no-store."
	featureResponses(api, &op, featureOffDoc)
	op.Responses["403"].Description = "The key is not the site's own (source-not-permitted)."
	huma.Register(api, op, func(ctx context.Context, _ *FuelBoardInput) (*FuelNationalOutput, error) {
		if err := s.featuresOff(ctx); err != nil {
			return nil, err
		}
		n, err := s.features.FuelNational(ctx, principalFrom(ctx).Key, s.cfg.Fuel.NationalWindow, s.cfg.Fuel.NationalMinStations)
		if err != nil {
			return nil, s.featureProblem(ctx, err)
		}
		grades := make([]FuelNationalGrade, len(n.Grades))
		for i, g := range n.Grades {
			grades[i] = FuelNationalGrade{Grade: g.Product, MedianEur: g.Median, CheapestEur: g.Price, Stations: g.Stations,
				ObservedFrom: g.From.UTC(), ObservedTo: g.To.UTC(),
				Cheapest: FuelNationalCheapest{Brand: g.Brand, Name: g.Name, Street: g.Street, HouseNo: g.HouseNo, Postcode: g.Postcode, City: g.City,
					Town: NullableFuelTown{townOf(g.Town)}, ObservedAt: g.ObservedAt.UTC()}}
		}
		meta := FuelNationalMeta{ResponseMeta: s.envelopeMeta(ctx),
			Attribution:    []string{energy.FuelBoardAttribution, energy.FuelBoardGazetteerText},
			AttributionURL: energy.FuelBoardAttributionURL,
			Notes:          FuelBoardNotes{Purpose: energy.MTSKConsumerNote},
			Credits:        make([]Attribution, len(n.Credits))}
		for i, f := range n.Credits {
			meta.Credits[i] = attribution(f.Source)
		}
		meta.GeneratedAt = n.At.UTC()
		return &FuelNationalOutput{CacheControl: privateNoStore, Body: FuelNationalEnvelope{
			Data:  FuelNationalData{Grades: grades, WindowSeconds: n.WindowS},
			Meta:  meta,
			Links: s.selfLink(ctx),
		}}, nil
	})
}
