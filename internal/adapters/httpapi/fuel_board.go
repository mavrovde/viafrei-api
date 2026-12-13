package httpapi

import (
	"context"
	"encoding/json"
	"reflect"
	"strconv"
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
	AGS  string  `json:"ags" example:"99999999" doc:"The Gemeinde's eight-digit key."`
	Name string  `json:"name" example:"Musterstadt" doc:"The Gemeinde's name."`
	Slug *string `json:"slug" nullable:"true" example:"musterstadt" doc:"The Gemeinde's page slug the site links its place page by; null when none is stored."`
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
	Summary       FuelSummaryData `json:"summary" doc:"The national summary shown above the board, as today's fuel tile shows it."`
	Lands         []FuelBoardLand `json:"lands" minItems:"16" maxItems:"16" doc:"The sixteen Länder, in key order, each listed even with no station."`
	UnplacedCount int             `json:"unplacedCount" doc:"How many stations priced in the held window no Land is known for; never listed."`
	WindowSeconds int64           `json:"windowSeconds" doc:"The cache window: a price this young is current."`
	HeldSeconds   int64           `json:"heldSeconds" doc:"The held window: a station priced this recently is on the board."`
}

// FuelSummaryCheapest is a grade's cheapest current price: the station's
// name, the Gemeinde its town names, its Land and when it was observed.
// Never an id or a position.
type FuelSummaryCheapest struct {
	_           struct{}         `nullable:"true"`
	Price       string           `json:"price" example:"1.599" doc:"In euros per unit, as published."`
	StationName *string          `json:"stationName" nullable:"true" example:"Muster Tankstelle" doc:"The station's name, as published."`
	Brand       *string          `json:"brand" nullable:"true" example:"Muster" doc:"The station's brand, as published."`
	Street      *string          `json:"street" nullable:"true" example:"Musterweg" doc:"The station's street, as published."`
	HouseNo     *string          `json:"houseNo" nullable:"true" example:"1" doc:"The station's house number, as published."`
	Postcode    *string          `json:"postcode" nullable:"true" example:"99999" doc:"The station's postcode, as published."`
	City        *string          `json:"city" nullable:"true" example:"Musterstadt" doc:"The station's town, as published."`
	Town        NullableFuelTown `json:"town" doc:"The Gemeinde the station's town names among the five nearest, as the site links it; null when none matches."`
	Land        *string          `json:"land" nullable:"true" example:"05" doc:"The two-digit key of the Land the station lies in, from the gazetteer; null when none is known."`
	ObservedAt  time.Time        `json:"observedAt" doc:"When the price was observed (UTC)."`
}

// FuelSummaryGrade is one MTS-K grade of the summary.
type FuelSummaryGrade struct {
	Grade         string               `json:"grade" example:"diesel" doc:"The grade's code: diesel, e10 or e5."`
	Label         string               `json:"label" example:"Diesel" doc:"The grade's name, as the register states it."`
	Unit          string               `json:"unit" example:"EUR/l" doc:"The unit its prices are in."`
	NewestPriceAt *time.Time           `json:"newestPriceAt" nullable:"true" doc:"When the newest price of the grade held at all was observed (UTC), current or not; null when none is held."`
	Cheapest      *FuelSummaryCheapest `json:"cheapest" doc:"The cheapest current price among the stations ViaFrei observes (the newer observation, then the station's name, breaking a tie); null when none is current."`
	Median        *string              `json:"median" nullable:"true" example:"1.689" doc:"The median of the grade's current prices, in euros per unit, rounded to the tenth of a cent; null when none is current."`
}

// FuelSummaryData is the national summary today's fuel tile shows above the
// board: per grade the cheapest current price and the median, the sample,
// and the sentence the figures are shown with.
type FuelSummaryData struct {
	Grades         []FuelSummaryGrade `json:"grades" doc:"The active MTS-K grades in code order (diesel, e10, e5), each listed even with no current price."`
	SampleStations int                `json:"sampleStations" doc:"How many stations the median of the first grade holding one was taken over; 0 when no grade holds a median."`
	SampleFrom     *time.Time         `json:"sampleFrom" nullable:"true" doc:"The oldest observation the sample's median was taken over (UTC); null, with sampleTo, when no grade holds a median."`
	SampleTo       *time.Time         `json:"sampleTo" nullable:"true" doc:"The newest observation the figures show (UTC); null, with sampleFrom, when no grade holds a median."`
	WindowSeconds  int64              `json:"windowSeconds" doc:"The cache window the figures are taken over: a price this young is current."`
	Qualifier      string             `json:"qualifier" doc:"The sentence the figures are shown with, in the answer's language: they describe the stations ViaFrei observes, a sample, not every filling station in Germany."`
}

// NullableFuelTown is a station's Gemeinde or null: its schema is the
// town's, inline, with null allowed, wherever it is used (a second use of
// a pointer to FuelBoardTown is a reference that does not allow null).
type NullableFuelTown struct{ Town *FuelBoardTown }

// MarshalJSON writes the town, or null.
func (n NullableFuelTown) MarshalJSON() ([]byte, error) { return json.Marshal(n.Town) }

// Schema is the town's schema, inline, with null allowed.
func (NullableFuelTown) Schema(r huma.Registry) *huma.Schema {
	s := huma.SchemaFromType(r, reflect.TypeFor[FuelBoardTown]())
	s.Nullable = true
	return s
}

// townOf is the Gemeinde of a station's town as the answer states it; nil
// for none.
func townOf(t *energy.FuelTown) *FuelBoardTown {
	if t == nil {
		return nil
	}
	return &FuelBoardTown{AGS: t.AGS, Name: t.Name, Slug: t.Slug}
}

// fuelSummaryData is the summary as the answer states it, in lang.
func fuelSummaryData(sum energy.FuelSummary, windowS int64, lang string) FuelSummaryData {
	out := FuelSummaryData{Grades: make([]FuelSummaryGrade, len(sum.Grades)), WindowSeconds: windowS, Qualifier: energy.FuelSummaryQualifier(lang)}
	for i, g := range sum.Grades {
		row := FuelSummaryGrade{Grade: g.Product, Label: g.Label, Unit: g.Unit, Median: g.Median, NewestPriceAt: utcOf(g.LastSeen)}
		if g.Price != nil && g.ObservedAt != nil {
			row.Cheapest = &FuelSummaryCheapest{Price: *g.Price, StationName: g.Name, Brand: g.Brand, Street: g.Street, HouseNo: g.HouseNo, Postcode: g.Postcode,
				City: g.City, Town: NullableFuelTown{townOf(g.Town)}, Land: g.Land, ObservedAt: g.ObservedAt.UTC()}
		}
		out.Grades[i] = row
	}
	if sum.Sample != nil {
		out.SampleStations = sum.Sample.Stations
		out.SampleFrom, out.SampleTo = utcOf(&sum.Sample.From), utcOf(&sum.Sample.To)
	}
	return out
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
	Credits        []Attribution  `json:"credits" doc:"The credits of attribution in the structured form meta.attribution has in every other answer, one per family the board and its summary read, each with its register line, licence and links: the prices' families, then the gazetteer's."`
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
	op.Description = "The site's national fuel board: the sixteen Länder in key order, each with how many stations hold a price in the held window and at most three of them, current first and cheapest Super E10, Super E5, then Diesel, then the older ones newest first; each with its published words and newest prices, never an id or a position. Stations no Land is known for are counted, never listed. Takes no parameter and no body. Only the site's own key may read it: every other key is refused source-not-permitted. Never cached by anyone but the browser that asked: sent private with the max-age of cache.fuel_board (60 seconds by default, at most 60), with no ETag or Last-Modified, never public and never a shared copy."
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
				sts[j] = FuelBoardStation{Brand: st.Brand, Name: st.Name, Street: st.Street, HouseNo: st.HouseNo, Postcode: st.Postcode, City: st.City,
					Town: townOf(st.Town), Prices: FuelBoardPrices{E5: st.E5, E10: st.E10, Diesel: st.Diesel}, ObservedAt: st.ObservedAt.UTC(), Current: st.Current}
			}
			lands[i] = FuelBoardLand{AGS: l.AGS, Name: l.Name, NameEn: l.NameEn, HeldCount: l.Held, Stations: sts}
		}
		meta := FuelBoardMeta{ResponseMeta: s.envelopeMeta(ctx),
			Attribution:    []string{energy.FuelBoardAttribution, energy.FuelBoardGazetteerText},
			AttributionURL: energy.FuelBoardAttributionURL,
			Notes:          FuelBoardNotes{Purpose: energy.MTSKConsumerNote},
			Credits:        make([]Attribution, len(b.Credits))}
		for i, f := range b.Credits {
			meta.Credits[i] = attribution(f.Source)
		}
		meta.GeneratedAt = b.At.UTC()
		return &FuelBoardOutput{CacheControl: s.fuelBoardCacheControl(), Body: FuelBoardEnvelope{
			Data: FuelBoardData{Summary: fuelSummaryData(b.Summary, b.WindowS, answerLanguage(ctx)), Lands: lands, UnplacedCount: b.Unplaced, WindowSeconds: b.WindowS,
				HeldSeconds: b.HeldS},
			Meta:  meta,
			Links: s.selfLink(ctx),
		}}, nil
	})
}

// fuelBoardCacheControl is the board's Cache-Control: private, max-age of
// cache.fuel_board (the data steward's ruling FB8, amended 2026-12-11),
// no-store when the cache is off. Never public or s-maxage, and never a
// validator: the board stays out of the result cache.
func (s *server) fuelBoardCacheControl() string {
	if !s.cfg.Cache.Enabled {
		return privateNoStore
	}
	return "private, max-age=" + strconv.Itoa(int(s.cfg.Cache.FuelBoard.Seconds()))
}
