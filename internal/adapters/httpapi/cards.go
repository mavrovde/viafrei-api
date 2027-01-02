package httpapi

import (
	"bytes"
	"cmp"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"log/slog"
	"net/http"
	"net/url"
	"runtime/debug"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/danielgtaylor/huma/v2"
	"github.com/danielgtaylor/huma/v2/adapters/humachi"
	"github.com/go-chi/chi/v5"

	"github.com/mavrovde/viafrei-api/internal/app/admission"
	"github.com/mavrovde/viafrei-api/internal/app/features"
	"github.com/mavrovde/viafrei-api/internal/domain/access"
	"github.com/mavrovde/viafrei-api/internal/domain/geo"
	"github.com/mavrovde/viafrei-api/internal/domain/parking"
	"github.com/mavrovde/viafrei-api/internal/domain/provenance"
	"github.com/mavrovde/viafrei-api/internal/domain/translation"
)

// placeCard is one card of a place page as the site reads it: the
// operation that answers it and its query at the page's position.
type placeCard struct {
	name  string
	op    string
	path  string
	query func(at string, in *PlaceCardsInput) url.Values
	// place: only with a place (its path names it).
	place bool
	// late: read with the others, but in the tier admission.late_cards_tier
	// and behind every other waiting read (admission.Below), so it costs no
	// other card its answer.
	late bool
	// parking is a parking list's circle and kind, the query's own: the
	// cards' lists are read together (features.WithParkingTogether).
	parking *parking.Query
}

// parkingCard is a parking list's card: q's radius, limit and kind, and what
// else its query asks in pairs.
func parkingCard(name string, q parking.Query, pairs ...string) placeCard {
	pairs = append(pairs, "radius_m", strconv.Itoa(q.RadiusM), "limit", strconv.Itoa(q.Limit))
	if q.Kind != "" {
		pairs = append(pairs, "kind", q.Kind)
	}
	return placeCard{name: name, op: "listParkingOptions", path: "/v1/parking-options", query: atQuery(pairs...), parking: &q}
}

// cardParking are the parking lists the cards ask at a position.
func cardParking(at geo.Point) []parking.Query {
	var asks []parking.Query
	for _, c := range placeCards {
		if c.parking != nil {
			asks = append(asks, parking.Query{At: at, RadiusM: c.parking.RadiusM, Limit: c.parking.Limit, Kind: c.parking.Kind})
		}
	}
	return asks
}

// placeNeeds are the categories of the place page's nearby card: the
// junctions, the three nearest motorways with their catalogue lamp (the
// place page's motorways card), and the everyday needs.
const placeNeeds = "junction,motorways,groceries,health,money,food,lodging,garage,police,toilets"

// cardRules is the topic of the driving rules' card: the low-emission zones.
const cardRules = "lez"

func atQuery(pairs ...string) func(string, *PlaceCardsInput) url.Values {
	return func(at string, _ *PlaceCardsInput) url.Values {
		q := url.Values{"at": {at}}
		for i := 0; i+1 < len(pairs); i += 2 {
			q.Set(pairs[i], pairs[i+1])
		}
		return q
	}
}

// placeCards are the cards of a place page, in the page's order, each with
// the query the site asks it with. The radii, limits, kinds and needs are
// the place page's own queries, and the site's place page (its reads as of
// its release 0.9) is their source: a change there is made here with it, or
// the bundle stops answering the cards the page shows.
var placeCards = []placeCard{
	{name: "roads", op: "listRoadConditions", path: "/v1/road-conditions", query: func(at string, in *PlaceCardsInput) url.Values {
		// The town's name is the road card's place, as the place page asks
		// it: a situation's translation names that place, and its key is the
		// one the page's own read made. include lorry: the page shows each
		// lorry network's facts beside the road status, in the same read.
		// horizon_days: a night's works are the town's news on the day before;
		// each row says by its validity whether it has begun.
		q := atQuery("radius_m", "5000", "limit", "20", "include", "lorry", "horizon_days", "1")(at, in)
		if in.City != "" {
			q.Set("place", in.City)
		}
		return q
	}},
	{name: "weather", op: "getWeatherRisk", path: "/v1/weather-risk", query: atQuery()},
	parkingCard("parking", parking.Query{RadiusM: 5000, Limit: 20}, "include", "nearest_charging,forecast"),
	parkingCard("lorryParks", parking.Query{RadiusM: 15000, Limit: 3, Kind: "truck"}),
	parkingCard("restAreas", parking.Query{RadiusM: 15000, Limit: 3, Kind: "rest_area"}),
	{name: "charging", op: "listChargingOptions", path: "/v1/charging-options", query: atQuery("radius_m", "5000", "limit", "5")},
	{name: "nearby", op: "listNearby", path: "/v1/nearby", query: atQuery("radius_m", "15000", "categories", placeNeeds)},
	{name: "stops", op: "listStopBoards", path: "/v1/stop-boards", query: atQuery("radius_m", "5000", "include", "facilities,sharing,survey")},
	{name: "speed", op: "listSpeedCameras", path: "/v1/speed-cameras", query: atQuery("radius_m", "5000", "limit", "50")},
	{name: "bays", op: "listParkingBays", path: "/v1/parking-bays", query: atQuery("kind", "disabled", "radius_m", "1000", "limit", "3")},
	{name: "cityTraffic", late: true, op: "listCityTraffic", path: "/v1/city-traffic", query: atQuery("radius_m", "2000", "limit", "5")},
	{name: "roadContext", late: true, op: "listRoadContext", path: "/v1/road-context", query: atQuery("limit", "3")},
	{name: "coaches", late: true, op: "listCoachDepartures", path: "/v1/coach-departures", query: atQuery("radius_m", "5000", "limit", "5")},
	{name: "rules", op: "getDrivingRules", path: "/v1/driving-rules", query: func(at string, in *PlaceCardsInput) url.Values {
		q := url.Values{"topic": {cardRules}, "at": {at}}
		if in.City != "" {
			q.Set("city", in.City)
		}
		return q
	}},
	{name: "neighbours", op: "listNeighbouringPlaces", path: "/v1/places/{placeId}/neighbours", place: true, query: func(string, *PlaceCardsInput) url.Values { return url.Values{} }},
}

// cardOperations are the operations the cards are answered by.
func cardOperations() []string {
	var ids []string
	for _, c := range placeCards {
		if !slices.Contains(ids, c.op) {
			ids = append(ids, c.op)
		}
	}
	return ids
}

// PlaceCardsInput is the input of listPlaceCards.
type PlaceCardsInput struct {
	AtPosition
	Place string `query:"place" maxLength:"80" pattern:"^[A-Za-z0-9_.-]+$" example:"koeln" doc:"The place whose page it is: its id, as listPlaces answers it, or its place page slug. Adds the neighbouring towns card (listNeighbouringPlaces). Without it, the cards of a position."`
	City  string `query:"city" minLength:"2" maxLength:"60" example:"Köln" doc:"The town's name: the road card asks listRoadConditions with it as place, and the driving rules card asks getDrivingRules for the low-emission zone (topic lez) with it. A city outside 2 to 60 characters is refused with 400 invalid-parameter for the whole request, so a client leaves such a name out: the refusal answers no card."`
	// TimeBudgetMs is 0 when not given: the schema refuses a 0 sent.
	TimeBudgetMs int `query:"time_budget_ms" minimum:"100" maximum:"2000" example:"1200" doc:"The time the caller has left for the answer, in whole milliseconds, counted from when the service receives the request: the answer goes out within it with the cards that are ready, each other one a 503 deadline-exhausted. From compose.cards_time_min plus deadline.reserve (200 by default) to deadline.request (2000 by default); outside them 400 invalid-parameter. Without it the answer waits for its cards up to deadline.request."`
}

// cardsWait is how long listPlaceCards waits for its cards when the request
// says what time its caller has left (time_budget_ms): until then counted from
// the request's start, less deadline.reserve to write the answer. ok is false
// without the parameter, and p refuses one outside the settings' bounds.
func (s *server) cardsWait(ctx context.Context, in *PlaceCardsInput) (until time.Time, ok bool, p *Problem) {
	if in.TimeBudgetMs == 0 {
		return time.Time{}, false, nil
	}
	budget, least, most := time.Duration(in.TimeBudgetMs)*time.Millisecond, s.cfg.Compose.CardsTimeMin+s.cfg.Deadline.Reserve, s.cfg.Deadline.Request
	if budget < least || budget > most {
		return time.Time{}, false, outOfBounds(ctx, "query.time_budget_ms", fmt.Sprintf("must be from %d to %d", least.Milliseconds(), most.Milliseconds()))
	}
	end, _ := ctx.Deadline() // every request has one (withDeadline)
	return end.Add(budget - most - s.cfg.Deadline.Reserve), true, nil
}

// PlaceCard is one card's answer: the status and the body its own
// operation answers the same request with.
type PlaceCard struct {
	Status int `json:"status" doc:"The status the card's own operation answers with: 200, or the status of its problem. A 403 (the key's plan, its sources or terms not yet accepted do not give it the card) and a 404 (the operation is switched off here, or it knows no such place) mean that the card is not offered for this request: they never stand for a passing failure, and asking again gives the same until the key, the settings or the data change. A passing failure is a 5xx, 408 or 429."`
	Answer any `json:"answer" doc:"The body the card's own operation answers with, the same JSON, compacted: its envelope (data, meta with the card's own attribution and freshness, links) on a 200, its problem otherwise."`
}

// PlaceCardsData are the cards; a card whose operation failed carries its
// problem, and the others are answered all the same.
type PlaceCardsData struct {
	Roads       PlaceCard  `json:"roads" doc:"listRoadConditions at the position, radius_m 5000, limit 20, include lorry, horizon_days 1, with place set to city when given: what is in force now and what begins within the coming day. A situation whose validity.from is still ahead is not in force now; its lamp and its reports are those of now."`
	Weather     PlaceCard  `json:"weather" doc:"getWeatherRisk at the position."`
	Parking     PlaceCard  `json:"parking" doc:"listParkingOptions at the position, radius_m 5000, limit 20, include nearest_charging and forecast."`
	LorryParks  PlaceCard  `json:"lorryParks" doc:"listParkingOptions at the position, radius_m 15000, limit 3, kind truck."`
	RestAreas   PlaceCard  `json:"restAreas" doc:"listParkingOptions at the position, radius_m 15000, limit 3, kind rest_area."`
	Charging    PlaceCard  `json:"charging" doc:"listChargingOptions at the position, radius_m 5000, limit 5."`
	Nearby      PlaceCard  `json:"nearby" doc:"listNearby at the position, radius_m 15000, the junctions, the motorways (the three nearest with their catalogue lamp) and the everyday needs."`
	Stops       PlaceCard  `json:"stops" doc:"listStopBoards at the position, radius_m 5000, include facilities, sharing and survey: each stop's lifts and escalators with their state, as the place page's transit card shows them, and the bike-sharing stations and free-floating vehicles around the position (data.sharing, within transit.sharing_radius_m, at most transit.sharing_limit stations), as its stations card lists them."`
	Speed       PlaceCard  `json:"speed" doc:"listSpeedCameras at the position, radius_m 5000, limit 50."`
	Bays        PlaceCard  `json:"bays" doc:"listParkingBays at the position, kind disabled, radius_m 1000, limit 3."`
	CityTraffic PlaceCard  `json:"cityTraffic" doc:"listCityTraffic at the position, radius_m 2000, limit 5."`
	RoadContext PlaceCard  `json:"roadContext" doc:"listRoadContext at the position, limit 3."`
	Coaches     PlaceCard  `json:"coaches" doc:"listCoachDepartures at the position, radius_m 5000, limit 5."`
	Rules       PlaceCard  `json:"rules" doc:"getDrivingRules, topic lez, at the position, with city when given."`
	Neighbours  *PlaceCard `json:"neighbours,omitempty" doc:"With place: listNeighbouringPlaces of the place."`
	// CardTexts is additive: the stops card is one for every page language but
	// German, and the road context's for the languages its kinds have no names
	// in; their publishers' texts are here in the page's own. So are the
	// driving rules', curated in the languages of rules.TextLanguages.
	CardTexts []CardText `json:"cardTexts,omitempty" doc:"The texts of the cards that are the same for several page languages, in the language asked (lang), each once by its card: the stops card's service alerts' headlines (header) and where its lifts and escalators are (position), the road context's detail, and the driving rules' title, text, basisNote and unconfirmed. A client shows translation where the card named by card (data.stops, data.roadContext, data.rules) has the text original, not the card's own translation, which may be another language's. A text that may not be translated is not here, nor one that a source of the same card publishes too and does not let translate: it stays as published. The driving rules are held in ru, bg, uk, ro and tr by the service itself (machine false; no translator takes part): original is the text as the card gives it, English on a page that is not German; none says that the wording is not held yet. Absent when lang is German or not asked, or when none may be."`
}

// CardText is one text of a card and its translation.
type CardText struct {
	Card string `json:"card" enum:"stops,roadContext,rules" doc:"The card that gives the text: a field of data."`
	TranslatedText
}

// TranslatedText is one text of an answer and its translation.
type TranslatedText struct {
	Original    string              `json:"original" doc:"The text as published, as the answer gives it."`
	Translation *MessageTranslation `json:"translation" doc:"It in the language asked, names as published: done, pending or none. A machine translation is marked as one, with the German text at hand; under a share-alike licence it is passed on under the same licence, with the same credit."`
}

// PlaceCardsMeta is the meta member of listPlaceCards: the request's, and
// every source family the answered cards credit, once.
type PlaceCardsMeta struct {
	ResponseMeta
	Attribution []Attribution `json:"attribution" doc:"Every source family an answered card credits in its own meta.attribution, once, in the order of the cards: the credits a client shows when it shows the cards together. Each card's own meta keeps its attribution, notes and freshness."`
	// NotesByFamily is additive: the cards' licence notes beside the credits.
	NotesByFamily map[string]Notes `json:"notesByFamily" doc:"The licence notes of the families meta.attribution lists, each family's own as an answered card's meta.notesByFamily states it (the first card to state it), so a client prints a note beside that family's credit; one entry per family that has a note, empty when none has. A note a card itself adds (a dated caveat of that answer) stays in that card's meta.notes."`
}

// PlaceCardsEnvelope is the enveloped answer of listPlaceCards.
type PlaceCardsEnvelope struct {
	Data  PlaceCardsData `json:"data"`
	Meta  PlaceCardsMeta `json:"meta"`
	Links Links          `json:"links"`
}

// PlaceCardsOutput is the response of listPlaceCards.
type PlaceCardsOutput struct {
	Status       int
	ETag         string `header:"ETag"`
	CacheControl string `header:"Cache-Control"`
	Vary         string `header:"Vary"`
	Body         *PlaceCardsEnvelope
}

// cardAnswer is a card's answer as its operation wrote it.
type cardAnswer struct {
	status int
	header http.Header
	body   []byte
	// texts are the card's in the page's language (cardTexts); awaited
	// is set until they are read.
	texts   []CardText
	awaited bool
	// changed are the credits that say a text was translated, by family.
	changed map[string]string
}

// cardWriter records a card's answer.
type cardWriter struct {
	header http.Header
	status int
	body   bytes.Buffer
}

func (w *cardWriter) Header() http.Header { return w.header }

func (w *cardWriter) WriteHeader(code int) {
	if w.status == 0 {
		w.status = code
	}
}

func (w *cardWriter) Write(b []byte) (int, error) {
	w.WriteHeader(http.StatusOK)
	return w.body.Write(b)
}

func registerPlaceCards(api huma.API, s *server, op huma.Operation) {
	op.Summary = "The cards of a place page, in one read"
	op.Description = "Every card of the site's place page in one request: each card is the answer its own operation gives the query the page asks it with (named on each card), status and body the same JSON, compacted, with its own attribution and freshness. A card that fails carries its problem and the others are answered: the request answers 200 whenever its input is valid. With place, the neighbouring towns card too. The cards' storage reads take their admission permits one by one, at most admission.cards_inflight at once (cityTraffic, roadContext and coaches as many apart from the others, behind every other waiting read), and read the sources' attribution once for all of them. Cache-Control max-age is the shortest of the answered cards' remaining ones, and at most cache.cards_failed_max_age while a card failed for a passing cause (5xx, 429, 408); a card refused for good (another 4xx) does not shorten it. The ETag stands for every card's own and each failed card's status. An answered card with no validator (an unversioned answer), or every card failing, makes the answer no-store. meta.attribution lists every family the answered cards credit, once, and meta.notesByFamily the licence notes of those families; what a source says of its own data (meta.statements) stands in the answer of each card that uses the source, not here. With time_budget_ms the answer goes out within that time: a card not ready then is a 503 deadline-exhausted, as one the request's own deadline cuts is. An answer cut so that misses only cityTraffic, roadContext or coaches keeps its ETag, with a max-age of at most cache.cards_failed_max_age; one that misses any other card is no-store without an ETag. The parameter changes no card's answer and no kept one. Needs the scope site."
	featureResponses(api, &op, featureOffDoc)
	op.Middlewares = append(op.Middlewares, cardsHeaders)
	huma.Register(api, op, func(ctx context.Context, in *PlaceCardsInput) (*PlaceCardsOutput, error) {
		if err := s.featuresOff(ctx); err != nil {
			return nil, err
		}
		until, bounded, refused := s.cardsWait(ctx, in)
		if refused != nil {
			return nil, refused
		}
		answers, short := s.readCards(ctx, in, until, bounded)
		var data PlaceCardsData
		for i, c := range placeCards {
			a := answers[i]
			if a == nil {
				continue
			}
			pc := PlaceCard{Status: a.status, Answer: rawJSON(a.body)}
			data.CardTexts = append(data.CardTexts, a.texts...)
			switch c.name {
			case "roads":
				data.Roads = pc
			case "weather":
				data.Weather = pc
			case "parking":
				data.Parking = pc
			case "lorryParks":
				data.LorryParks = pc
			case "restAreas":
				data.RestAreas = pc
			case "charging":
				data.Charging = pc
			case "nearby":
				data.Nearby = pc
			case "stops":
				data.Stops = pc
			case "speed":
				data.Speed = pc
			case "bays":
				data.Bays = pc
			case "cityTraffic":
				data.CityTraffic = pc
			case "roadContext":
				data.RoadContext = pc
			case "coaches":
				data.Coaches = pc
			case "rules":
				data.Rules = pc
			default:
				data.Neighbours = &pc
			}
		}
		etag, cc := cardsValidator(answers, int(s.cfg.Cache.CardsFailedMaxAge.Seconds()))
		if short {
			// Cut to one caller's time: nobody keeps it, nor its validator.
			// Without a last card alone it is kept as one with a failed card.
			etag, cc = "", noStore
		}
		out := &PlaceCardsOutput{Status: http.StatusOK, ETag: etag, CacheControl: cc, Vary: varyOn}
		if etag != "" && etagMatch(ifNoneMatch(ctx), etag) {
			out.Status = http.StatusNotModified
			return out, nil
		}
		credits, notes := cardsCredits(answers)
		meta := PlaceCardsMeta{ResponseMeta: s.envelopeMeta(ctx), Attribution: credits, NotesByFamily: notes}
		out.Body = &PlaceCardsEnvelope{Data: data, Meta: meta, Links: s.selfLink(ctx)}
		return out, nil
	})
}

// cardsCredits are every family the answered cards credit, once, in the
// order of the cards and of each card's meta.attribution, and the licence
// notes of those families, each as the first answered card stating it
// does (never nil).
func cardsCredits(answers []*cardAnswer) ([]Attribution, map[string]Notes) {
	out, notes := []Attribution{}, map[string]Notes{}
	seen := map[string]bool{}
	for _, a := range answers {
		if a == nil || a.status != http.StatusOK {
			continue
		}
		var body struct {
			Meta struct {
				Attribution   []Attribution    `json:"attribution"`
				NotesByFamily map[string]Notes `json:"notesByFamily"`
			} `json:"meta"`
		}
		// A card's 200 is its operation's envelope; a body that is not one
		// credits nothing.
		_ = json.Unmarshal(a.body, &body)
		for _, at := range body.Meta.Attribution {
			if !seen[at.Family] {
				seen[at.Family] = true
				out = append(out, at)
			}
		}
		for fam, n := range body.Meta.NotesByFamily {
			if _, ok := notes[fam]; !ok {
				notes[fam] = n
			}
		}
	}
	for i := range out {
		for _, a := range answers {
			if a != nil && a.changed[out[i].Family] != "" {
				out[i].Text = a.changed[out[i].Family]
			}
		}
	}
	return out, notes
}

// rawJSON is a card's body as JSON, unchanged; a body that is empty (a
// HEAD, never asked) is null.
type rawJSON []byte

// MarshalJSON writes the body as it is.
func (r rawJSON) MarshalJSON() ([]byte, error) {
	if len(r) == 0 {
		return []byte("null"), nil
	}
	return r, nil
}

type inmKey struct{}

// ifNoneMatch is the If-None-Match of the request under ctx (cardsHeaders).
func ifNoneMatch(ctx context.Context) string {
	v, _ := ctx.Value(inmKey{}).(string)
	return v
}

// cardsHeaders keeps the request's If-None-Match, Accept and
// Accept-Language for listPlaceCards: its cards are asked with the same
// representation, so each shares its operation's stored answers.
func cardsHeaders(ctx huma.Context, next func(huma.Context)) {
	c := context.WithValue(ctx.Context(), inmKey{}, ctx.Header("If-None-Match"))
	c = context.WithValue(c, cardHeadersKey{}, http.Header{"Accept": {ctx.Header("Accept")}, "Accept-Language": {ctx.Header("Accept-Language")}})
	next(huma.WithContext(ctx, c))
}

type cardHeadersKey struct{}

// readCards asks every card of in at once, the late ones (placeCard.late)
// below its tier and within a bound of their own, so a late read that waits
// holds no other card back, through the cards' own operations under this
// request's key, its admission (at most admission.cards_inflight permits held
// at once, and as many by the late ones), one shared read of the sources'
// attribution and one of the three parking lists. The cards share the
// request's deadline unchanged:
// admission takes deadline.reserve off it once, for each storage read, as
// for any request's read, and that is the time left to write the answer.
// nil is a card not asked.
//
// Bounded, it waits for them until the instant given and answers those not
// ready then as the deadline's own problem; short says that one was not that
// is not a late one (placeCard.late), which are missing first by design. The
// reads themselves are never cut to that time: a card's read may be the one
// identical requests wait for, and what it keeps is kept for all of them, so
// each goes on to its end within the request's deadline.
func (s *server) readCards(ctx context.Context, in *PlaceCardsInput, until time.Time, bounded bool) (got []*cardAnswer, short bool) {
	asked := ctx
	ctx, over := cardsLife(ctx, bounded)
	ctx = provenance.WithShared(admission.WithBound(ctx, s.cfg.CardsBound()))
	ctx = features.WithParkingTogether(ctx, cardParking(in.point)...)
	hdr, _ := ctx.Value(cardHeadersKey{}).(http.Header)
	answers, paths := make([]*cardAnswer, len(placeCards)), make([]string, len(placeCards))
	var mu sync.Mutex // guards answers: a card may end after the wait for it
	put := func(i int, a cardAnswer) {
		mu.Lock()
		defer mu.Unlock()
		answers[i] = &a
	}
	answered := func(i int, w *cardWriter) {
		put(i, cardAnswer{status: w.status, header: w.header, body: w.body.Bytes()})
	}
	pageLanguage, _ := features.MessageLanguageOf(ctx)
	var wg sync.WaitGroup
	late := admission.WithBound(admission.Below(ctx, admission.TierNamed(s.cfg.Admission.LateCardsTier), s.cfg.Admission.LateCardsInflight), s.cfg.CardsBound())
	for i, c := range placeCards {
		if c.place && in.Place == "" {
			continue
		}
		q := c.query(in.At, in)
		if l, ok := features.LanguageOf(ctx); ok {
			q.Set(langParameter, l)
		}
		// a card of provider messages is asked in the page's own language
		if l, ok := features.MessageLanguageOf(ctx); ok && ownPageLanguage(c.op, l) {
			q.Set(langParameter, l)
		}
		path := strings.Replace(c.path, "{placeId}", in.Place, 1)
		paths[i] = path
		ctx := ctx
		if c.late {
			ctx = late
		}
		wg.Go(func() {
			// A route context of its own: the request's is listPlaceCards'.
			rctx := context.WithValue(cardContext(ctx, path), chi.RouteCtxKey, chi.NewRouteContext())
			r, _ := http.NewRequestWithContext(rctx, http.MethodGet, path+"?"+q.Encode(), nil)
			r.RequestURI = r.URL.RequestURI()
			for k, v := range hdr {
				if v[0] != "" {
					r.Header[k] = v
				}
			}
			// The card runs on this goroutine, outside the server's
			// recoverPanics, where a panic would end the process: it is
			// the card's own 500, logged with its stack. Its answer is
			// buffered, so a 500 is always possible, even after the card
			// started writing; nothing is raised again (not even
			// http.ErrAbortHandler).
			defer func() {
				if v := recover(); v != nil {
					s.log.ErrorContext(rctx, "panic", "requestId", RequestIDFrom(rctx), "card", c.name, "panic", v, "stack", string(debug.Stack()))
					fw := &cardWriter{header: http.Header{}}
					writeProblem(fw, newProblem(rctx, SlugInternal, "An unexpected fault occurred; quote the request id.", 0))
					answered(i, fw)
				}
			}()
			w := &cardWriter{header: http.Header{}}
			s.cards.ServeHTTP(w, r)
			texts := s.textsOf(c.name)
			if texts == nil || w.status != http.StatusOK || pageLanguage == "" || pageLanguage == "de" {
				answered(i, w)
				return
			}
			// The card is ready before its texts: these hold no card back.
			a := cardAnswer{status: w.status, header: w.header, body: w.body.Bytes(), awaited: true}
			put(i, a)
			a.texts, a.changed = texts(rctx, a.body)
			a.awaited = false
			put(i, a)
		})
	}
	if bounded {
		waitUntil(asked, &wg, until, over)
	} else {
		wg.Wait()
		over()
	}
	mu.Lock()
	got = slices.Clone(answers)
	mu.Unlock()
	for i, path := range paths {
		if path != "" && got[i] == nil {
			w := &cardWriter{header: http.Header{}}
			writeProblem(w, newProblem(cardContext(ctx, path), SlugDeadlineExhausted, "The card was not ready within time_budget_ms.", 1))
			got[i] = &cardAnswer{status: w.status, header: w.header, body: w.body.Bytes()}
			short = short || !placeCards[i].late
		}
	}
	s.logFailedCards(ctx, got)
	return got, short
}

// textsOf is how the texts of the card name are given in the page's own
// language beside it, one card for several languages: by its publishers'
// translations (cardTexts), or from the curated table of the driving rules
// (ruleTexts); nil for a card that is asked in the page's language itself.
func (s *server) textsOf(name string) func(context.Context, []byte) ([]CardText, map[string]string) {
	switch name {
	case "stops", "roadContext":
		return func(ctx context.Context, card []byte) ([]CardText, map[string]string) {
			return s.cardTexts(ctx, name, card)
		}
	case "rules":
		return func(ctx context.Context, _ []byte) ([]CardText, map[string]string) {
			return s.ruleTexts(ctx, name), nil
		}
	}
	return nil
}

// ruleTexts are the texts of the driving rules' card as it gives them, each
// once, in the page's language: what getDrivingRules states beside them
// (rules.Topic.Translate), from the release itself, so no translator is asked
// and no credit changes. None in a language the rules are not held in.
func (s *server) ruleTexts(ctx context.Context, name string) []CardText {
	t, _, err := s.features.DrivingRules(ctx, principalFrom(ctx).Key, cardRules)
	if err != nil {
		s.log.WarnContext(ctx, "the driving rules' card is not given in the page's language: they could not be read", "kind", "card_texts_failed", "err", err.Error())
		return nil
	}
	var out []CardText
	add := func(original *string, in *translation.Result) {
		if original != nil && in != nil && !slices.ContainsFunc(out, func(h CardText) bool { return h.Original == *original }) {
			out = append(out, CardText{Card: name, TranslatedText: TranslatedText{Original: *original, Translation: messageTranslation(in)}})
		}
	}
	add(&t.Title, t.TitleTranslation)
	for i := range t.Rules {
		r := &t.Rules[i]
		add(&r.Text, r.TextTranslation)
		add(r.LegalBasisNote, r.NoteTranslation)
		add(r.ToVerify, r.VerifyTranslation)
	}
	return out
}

// cardTexts are the German texts of a card that is one for several page
// languages, each once, in the page's own: one read of the translation cache,
// no alert, no lift and no departure read again. A text that may not be
// translated is left out. With them the credits that say so, by family, where
// a licence asks it.
func (s *server) cardTexts(ctx context.Context, name string, card []byte) ([]CardText, map[string]string) {
	var body struct {
		Data struct {
			Stops []struct {
				Name     string
				Location geo.Point
				Alerts   []struct {
					Header         string
					SourceFamilies []string
				}
				Facilities *struct {
					Facilities []struct {
						Position                           *string
						SourceFamily, PositionSourceFamily string
						DescriptionShown                   bool
					}
				}
			}
			Kinds []struct {
				Kind  string
				Items []struct {
					Detail       *string
					SourceFamily string
					Location     geo.Point
				}
			}
		}
	}
	// a card's 200 is its operation's envelope
	_ = json.Unmarshal(card, &body)
	var asks []features.CardText
	// equal texts of other authors are asked too: each has to permit it
	add := func(t features.CardText) {
		if !slices.ContainsFunc(asks, func(q features.CardText) bool {
			return q.Text == t.Text && slices.Equal(q.By, t.By) && q.Lift == t.Lift && q.Kind == t.Kind
		}) {
			asks = append(asks, t)
		}
	}
	for _, st := range body.Data.Stops {
		for _, a := range st.Alerts {
			add(features.CardText{Text: a.Header, By: a.SourceFamilies, Stop: st.Name, At: &st.Location})
		}
		if st.Facilities == nil {
			continue
		}
		for _, f := range st.Facilities.Facilities {
			if f.Position != nil && f.DescriptionShown {
				add(features.CardText{Text: *f.Position, By: []string{cmp.Or(f.PositionSourceFamily, f.SourceFamily)}, Lift: true, At: &st.Location})
			}
		}
	}
	for _, k := range body.Data.Kinds {
		for _, e := range k.Items {
			if e.Detail != nil {
				add(features.CardText{Text: *e.Detail, By: []string{e.SourceFamily}, Kind: k.Kind, At: &e.Location})
			}
		}
	}
	if len(asks) == 0 {
		return nil, nil
	}
	results, credits, err := s.features.CardTexts(ctx, asks)
	if err != nil {
		s.log.WarnContext(ctx, "a card's texts are not given in the page's language: their credits could not be read", "kind", "card_texts_failed", "err", err.Error())
		return nil, nil
	}
	changed := map[string]string{}
	for _, f := range credits {
		changed[f.Source.Family] = f.Source.AttributionText
	}
	var out []CardText
	for i, r := range results {
		if r != nil && !slices.ContainsFunc(out, func(h CardText) bool { return h.Original == asks[i].Text }) {
			out = append(out, CardText{Card: name, TranslatedText: TranslatedText{Original: asks[i].Text, Translation: messageTranslation(r)}})
		}
	}
	return out, changed
}

// cardsLife is the context the cards are read under, and its end: the
// request's own, or, bounded, one that ends at the request's deadline though
// the request is answered before.
func cardsLife(ctx context.Context, bounded bool) (context.Context, context.CancelFunc) {
	if !bounded {
		return ctx, func() {}
	}
	end, _ := ctx.Deadline()
	return context.WithDeadline(context.WithoutCancel(ctx), end)
}

// waitUntil waits for wg until the instant given, or until the request ends;
// over is called when wg is done, however long after.
func waitUntil(ctx context.Context, wg *sync.WaitGroup, until time.Time, over func()) {
	done := make(chan struct{})
	go func() {
		defer over()
		wg.Wait()
		close(done)
	}()
	timer := time.NewTimer(time.Until(until))
	defer timer.Stop()
	select {
	case <-done:
	case <-timer.C:
	case <-ctx.Done():
	}
}

// cardContext is ctx for the card at path: its links and problems name its
// operation's path, as on its own.
func cardContext(ctx context.Context, path string) context.Context {
	rc := requestFrom(ctx)
	rc.path = path
	return context.WithValue(ctx, ctxKey{}, rc)
}

// logFailedCards logs each card that did not answer 200, with its
// operation, status and problem type: the request's own line says 200
// whenever its input is valid, so a card shed, cut at its deadline or
// refused is seen here or nowhere. A card that may answer otherwise on the
// next ask (transientCard) is a warning; one refused for good is info.
func (s *server) logFailedCards(ctx context.Context, answers []*cardAnswer) {
	for i, a := range answers {
		if a == nil || a.status == http.StatusOK {
			continue
		}
		var p struct {
			Type   string `json:"type"`
			Detail string `json:"detail"`
		}
		// A card's failure is its operation's problem; a body that is not
		// one names no type.
		_ = json.Unmarshal(a.body, &p)
		level := slog.LevelInfo
		if transientCard(a.status) {
			level = slog.LevelWarn
		}
		s.log.Log(ctx, level, "a place card did not answer", "requestId", RequestIDFrom(ctx), "card", placeCards[i].name,
			"operation", placeCards[i].op, "status", a.status, "problem", p.Type[strings.LastIndex(p.Type, "/")+1:], "detail", p.Detail)
	}
}

// cardsValidator is the ETag and Cache-Control of the cards' answers. The
// ETag stands for every card's own and, for a card that failed, its
// status. Max-age is the shortest remaining one (max-age less Age) of the
// answered cards, and at most failedMaxAge while a card failed for a
// passing cause (transientCard), so it is asked again soon; a card refused
// for good (another 4xx: not found, switched off, not in the key's scope)
// stays refused until its input or the instance changes, and does not
// shorten it. An answered card with no validator (an unversioned answer)
// makes the answer no-store, as that card is on its own; so does a bundle
// whose every card failed, which has no answer to keep.
func cardsValidator(answers []*cardAnswer, failedMaxAge int) (etag, cacheControl string) {
	h := sha256.New()
	maxAge, answered := -1, false
	shorten := func(n int) {
		if maxAge < 0 || n < maxAge {
			maxAge = n
		}
	}
	for i, a := range answers {
		if a == nil {
			continue
		}
		h.Write([]byte(placeCards[i].name))
		h.Write([]byte{0})
		if a.status != http.StatusOK {
			h.Write([]byte("status:" + strconv.Itoa(a.status)))
			h.Write([]byte{0})
			if transientCard(a.status) {
				shorten(failedMaxAge)
			}
			continue
		}
		tag := a.header.Get("ETag")
		left, ok := remainingMaxAge(a.header)
		if tag == "" || !ok {
			return "", "no-store"
		}
		answered = true
		h.Write([]byte(tag))
		h.Write([]byte{0})
		if a.awaited {
			shorten(failedMaxAge)
		}
		if len(a.texts) > 0 {
			said, _ := json.Marshal(a.texts) // plain values: it cannot fail
			h.Write(said)
			h.Write([]byte{0})
		}
		shorten(left)
	}
	if !answered {
		return "", "no-store"
	}
	return `W/"` + base64.RawURLEncoding.EncodeToString(h.Sum(nil)[:18]) + `"`, "private, max-age=" + strconv.Itoa(maxAge)
}

// transientCard is a card status that may answer otherwise on the next
// ask: a server error, too many requests, or a request timeout.
func transientCard(status int) bool {
	return status >= 500 || status == http.StatusTooManyRequests || status == http.StatusRequestTimeout
}

// remainingMaxAge is a stored answer's max-age less its Age, at least 0;
// false when its Cache-Control states no max-age.
func remainingMaxAge(h http.Header) (int, bool) {
	cc := h.Get("Cache-Control")
	i := strings.Index(cc, "max-age=")
	if i < 0 {
		return 0, false
	}
	n, err := strconv.Atoi(strings.TrimSpace(strings.SplitN(cc[i+len("max-age="):], ",", 2)[0]))
	if err != nil {
		return 0, false
	}
	age, _ := strconv.Atoi(h.Get("Age"))
	return max(n-age, 0), true
}

// cardsRouter serves the cards' operations to listPlaceCards only, in
// process: they run as they do on their own paths (the strict query, the
// scope, the stored answers and the language), under the request's key
// already authenticated and gated once, metered and counted once, as the
// one request it is.
func (s *server) cardsRouter(ops []operation, disabled map[string]bool, hc huma.Config) http.Handler {
	router := chi.NewRouter()
	api := humachi.New(router, huma.Config{
		OpenAPI: &huma.OpenAPI{OpenAPI: hc.OpenAPI.OpenAPI, Info: hc.Info, Components: &huma.Components{
			Schemas: huma.NewMapRegistry("#/components/schemas/", huma.DefaultSchemaNamer),
		}},
		Formats: hc.Formats, DefaultFormat: hc.DefaultFormat,
	})
	api.UseMiddleware(strictQuery(api), cardScope(api), s.cache)
	ids := cardOperations()
	for _, op := range ops {
		if !slices.Contains(ids, op.id) {
			continue
		}
		if disabled[op.id] {
			router.Method(op.method, op.path, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				writeProblem(w, newProblem(r.Context(), SlugFeatureDisabled, "This operation is switched off.", 0))
			}))
			continue
		}
		op.register(api, s, huma.Operation{
			OperationID: op.id, Method: op.method, Path: op.path, Tags: []string{op.tag},
			Responses: keyedResponses(api), Middlewares: huma.Middlewares{languageMiddleware(api, op.id)},
			Metadata: map[string]any{scopeExtension: op.scope}, Extensions: map[string]any{scopeExtension: string(op.scope)},
		})
		documentLanguage(api.OpenAPI().Paths[op.path].Get, op.id)
	}
	return router
}

// cardScope checks a card's operation's scope against the request's key,
// as authenticate does on the operation's own path; the key was
// authenticated, gated and metered once, for listPlaceCards. A card's
// refusal stays its own (the request is metered as the one it is).
func cardScope(api huma.API) func(huma.Context, func(huma.Context)) {
	return func(ctx huma.Context, next func(huma.Context)) {
		scope, _ := ctx.Operation().Metadata[scopeExtension].(access.Scope)
		if !principalFrom(ctx.Context()).Key.Plan.Has(scope) {
			p := newProblem(ctx.Context(), SlugScopeDenied, "The key's plan does not include the scope "+string(scope)+".", 0)
			_ = huma.WriteErr(api, ctx, p.Status, p.Detail, p)
			return
		}
		next(huma.WithContext(ctx, context.WithValue(ctx.Context(), outcomeKey{}, &outcome{})))
	}
}
