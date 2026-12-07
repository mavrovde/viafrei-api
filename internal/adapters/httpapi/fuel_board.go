package httpapi

import (
	"context"
	"time"

	"github.com/danielgtaylor/huma/v2"

	"github.com/mavrovde/viafrei-api/internal/domain/energy"
)

// FuelBoardInput is the input of getFuelBoard: none. The board is one fixed
// answer, so any query parameter (the terms acceptance too, which other
// operations ignore) and any body is refused, never ignored.
type FuelBoardInput struct{}

// Resolve refuses a query or a body.
func (in *FuelBoardInput) Resolve(ctx huma.Context) []error {
	var errs []error
	if ctx.URL().RawQuery != "" {
		errs = append(errs, &huma.ErrorDetail{Location: "query", Message: "this operation takes no parameter"})
	}
	if n, _ := ctx.BodyReader().Read(make([]byte, 1)); n > 0 {
		errs = append(errs, &huma.ErrorDetail{Location: "body", Message: "this operation takes no body"})
	}
	return errs
}

// FuelBoardPrices are a station's newest prices, each the publisher's text
// in euros, null where the station reported none.
type FuelBoardPrices struct {
	E5     *string `json:"e5" nullable:"true" example:"1.799" doc:"Super E5, in euros, as published; null when none."`
	E10    *string `json:"e10" nullable:"true" example:"1.739" doc:"Super E10, in euros, as published; null when none."`
	Diesel *string `json:"diesel" nullable:"true" example:"1.659" doc:"Diesel, in euros, as published; null when none."`
}

// FuelBoardTown is the Gemeinde a station's town names.
type FuelBoardTown struct {
	AGS  string `json:"ags" example:"99999999" doc:"The Gemeinde's eight-digit key."`
	Name string `json:"name" example:"Musterstadt" doc:"The Gemeinde's name."`
}

// FuelBoardStation is one station of the board: its published words, its
// newest prices and when they were reported. Never an id or a position.
type FuelBoardStation struct {
	Brand      *string         `json:"brand" nullable:"true" example:"Musterbrand" doc:"The brand, as published."`
	Name       *string         `json:"name" nullable:"true" example:"Muster Tankstelle" doc:"The station's name, as published."`
	Street     *string         `json:"street" nullable:"true" example:"Musterstraße" doc:"The street, as published."`
	HouseNo    *string         `json:"houseNo" nullable:"true" example:"1" doc:"The house number, as published."`
	Postcode   *string         `json:"postcode" nullable:"true" example:"99999" doc:"The postcode, as published."`
	City       *string         `json:"city" nullable:"true" example:"Musterstadt" doc:"The town, as published."`
	Town       *FuelBoardTown  `json:"town" doc:"The Gemeinde the town names among the five nearest, as the site links it; null when none matches."`
	Prices     FuelBoardPrices `json:"prices"`
	ObservedAt time.Time       `json:"observedAt" doc:"When the newest of the prices was reported (UTC)."`
	Current    bool            `json:"current" doc:"True when reported inside the cache window (windowSeconds); an older price is listed after the current ones and never ranked by price."`
}

// FuelBoardLand is one Land of the board.
type FuelBoardLand struct {
	AGS       string             `json:"ags" example:"01" doc:"The Land's two-digit key."`
	Name      string             `json:"name" example:"Schleswig-Holstein" doc:"The Land's German name."`
	NameEn    string             `json:"nameEn" example:"Schleswig-Holstein" doc:"The Land's English name."`
	HeldCount int                `json:"heldCount" doc:"How many stations of the Land hold a price in the held window."`
	Stations  []FuelBoardStation `json:"stations" maxItems:"3" doc:"At most three stations: the current ones first, cheapest Super E10, Super E5, then Diesel; then the older ones, newest first. Empty when the Land holds none."`
}

// FuelBoardData is the data member of getFuelBoard.
type FuelBoardData struct {
	Lands         []FuelBoardLand `json:"lands" minItems:"16" maxItems:"16" doc:"The sixteen Länder, in key order, each listed even with no station."`
	UnplacedCount int             `json:"unplacedCount" doc:"How many stations priced in the held window no Land is known for; never listed."`
	WindowSeconds int64           `json:"windowSeconds" doc:"The cache window: a price this young is current."`
	HeldSeconds   int64           `json:"heldSeconds" doc:"The held window: a station priced this recently is on the board."`
}

// FuelBoardNotes are the board's notes.
type FuelBoardNotes struct {
	Purpose string `json:"purpose" doc:"The MTS-K's note on the purpose the prices may be used for, German, verbatim; shown beside the board."`
}

// FuelBoardMeta is the meta member of getFuelBoard: the credits and the
// note travel in the body, each once.
type FuelBoardMeta struct {
	ResponseMeta
	Attribution    []string       `json:"attribution" minItems:"2" maxItems:"2" doc:"The credits to show beside the board, each once: the prices' line, then the gazetteer's line for the Länder."`
	AttributionURL string         `json:"attributionUrl" format:"uri" doc:"Where the prices' credit links."`
	Notes          FuelBoardNotes `json:"notes"`
}

// FuelBoardEnvelope is the enveloped answer of getFuelBoard.
type FuelBoardEnvelope struct {
	Data  FuelBoardData `json:"data"`
	Meta  FuelBoardMeta `json:"meta"`
	Links Links         `json:"links"`
}

// FuelBoardOutput is the response of getFuelBoard.
type FuelBoardOutput struct {
	CacheControl string `header:"Cache-Control"`
	Body         FuelBoardEnvelope
}

func registerFuelBoard(api huma.API, s *server, op huma.Operation) {
	op.Summary = "The national fuel board of the site"
	op.Description = "The site's national fuel board: the sixteen Länder in key order, each with how many stations hold a price in the held window and at most three of them, current first and cheapest Super E10, Super E5, then Diesel, then the older ones newest first; each with its published words and newest prices, never an id or a position. Stations no Land is known for are counted, never listed. Takes no parameter and no body. Only the site's own key may read it: every other key is refused source-not-permitted. Never cached by anyone: private, no-store."
	featureResponses(api, &op, featureOffDoc)
	op.Responses["403"].Description = "The key is not the site's own (source-not-permitted)."
	huma.Register(api, op, func(ctx context.Context, _ *FuelBoardInput) (*FuelBoardOutput, error) {
		if err := s.featuresOff(ctx); err != nil {
			return nil, err
		}
		b, err := s.features.FuelBoard(ctx, principalFrom(ctx).Key, s.cfg.Fuel.PriceFresh)
		if err != nil {
			return nil, s.featureProblem(ctx, err)
		}
		lands := make([]FuelBoardLand, len(b.Lands))
		for i, l := range b.Lands {
			sts := make([]FuelBoardStation, len(l.Stations))
			for j, st := range l.Stations {
				var town *FuelBoardTown
				if st.Town != nil {
					town = &FuelBoardTown{AGS: st.Town.AGS, Name: st.Town.Name}
				}
				sts[j] = FuelBoardStation{Brand: st.Brand, Name: st.Name, Street: st.Street, HouseNo: st.HouseNo, Postcode: st.Postcode, City: st.City,
					Town: town, Prices: FuelBoardPrices{E5: st.E5, E10: st.E10, Diesel: st.Diesel}, ObservedAt: st.ObservedAt.UTC(), Current: st.Current}
			}
			lands[i] = FuelBoardLand{AGS: l.AGS, Name: l.Name, NameEn: l.NameEn, HeldCount: l.Held, Stations: sts}
		}
		meta := FuelBoardMeta{ResponseMeta: s.envelopeMeta(ctx),
			Attribution:    []string{energy.FuelBoardAttribution, energy.FuelBoardGazetteerText},
			AttributionURL: energy.FuelBoardAttributionURL,
			Notes:          FuelBoardNotes{Purpose: energy.MTSKConsumerNote}}
		meta.GeneratedAt = b.At.UTC()
		return &FuelBoardOutput{CacheControl: privateNoStore, Body: FuelBoardEnvelope{
			Data:  FuelBoardData{Lands: lands, UnplacedCount: b.Unplaced, WindowSeconds: b.WindowS, HeldSeconds: b.HeldS},
			Meta:  meta,
			Links: s.selfLink(ctx),
		}}, nil
	})
}
