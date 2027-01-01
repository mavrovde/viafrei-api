package httpapi

import (
	"net/http"
	"slices"
	"strings"

	"github.com/danielgtaylor/huma/v2"

	"github.com/mavrovde/viafrei-api/internal/app/features"
	"github.com/mavrovde/viafrei-api/internal/domain/answers"
)

// The language of an answer's texts, asked per request as the platform's
// tools take their language argument per call (G1): the provenance notes,
// the rules texts and the notices an answer carries.

const langParameter = "lang"

func langParam() *huma.Param {
	enum := make([]any, len(features.Languages))
	for i, l := range features.Languages {
		enum[i] = l
	}
	return &huma.Param{
		Name: langParameter, In: "query", Example: "en",
		Description: "The language of the answer's texts (" + strings.Join(features.Languages, ", ") + "): the source notes, rules texts and notices. Default: the instance's language, German.",
		Schema:      &huma.Schema{Type: huma.TypeString, Enum: enum},
	}
}

// documentLang declares the lang parameter on a keyed read.
func documentLang(o *huma.Operation) {
	if o != nil {
		o.Parameters = append(o.Parameters, langParam())
	}
}

// askLanguage reads the lang parameter into the request's context, and
// refuses a language no answer is written in.
func askLanguage(api huma.API) func(huma.Context, func(huma.Context)) {
	return func(ctx huma.Context, next func(huma.Context)) {
		l := ctx.Query(langParameter)
		if l == "" {
			next(ctx)
			return
		}
		if !slices.Contains(features.Languages, l) {
			_ = huma.WriteErr(api, ctx, http.StatusBadRequest, "invalid parameters",
				&huma.ErrorDetail{Location: "query." + langParameter, Message: "expected one of " + strings.Join(features.Languages, ", "), Value: l})
			return
		}
		next(huma.WithContext(ctx, features.WithLanguage(ctx.Context(), l)))
	}
}

// SiteLanguageOperations are the operations whose answers carry provider
// message texts (police, Land and city traffic messages) the site shows in
// its page language: their lang takes any of the site's languages
// (features.SiteLanguages). The answer's own texts follow the answer
// language (German for de, English for every other); the message language
// is asked of the answer under its context (features.WithMessageLanguage).
// An operation joins by its id.
//
// The two parking lists join although they carry no provider message: they
// offer the terms a person must accept (meta.terms) and give that person
// the figures, so the page asking is in the person's own language, and one
// of the site's languages was refused as no answer language (lang=uk
// answered 400, api#111).
//
// The road context joins too: a source names its kinds of places in the
// languages it likes (nameLanguage says which one is given). So do the
// driving rules, whose texts are curated in some of the site's languages
// (rules.TextLanguages).
var SiteLanguageOperations = []string{
	"listPlaceCards", "listRoadConditions", "getMotorwayConditions", "listMotorwayAlong", "listStateRoadConditions", "listRoadSituations",
	"getMotorwayAround", "listParkingOptions", "listMotorwayParking", "listRoadContext", "listMotorwayPlans",
	"listTransitDisruptions", "listStateServiceAlerts", "getStationPage", "listStopBoards", "listStationFacilities", "getGermanyNow", "listParkingBays", "listLorryRules",
	"getRoadSituation", "getWatch", "listNearby", "getDrivingRules",
}

// ownPageLanguage reports whether the operation's answer to the page language
// l is another one than to l's answer language (features.AnswerLanguageOf), so
// that a card asks it in l. The road context's differs only where a source
// names a kind of places in l: one stored card serves every other page. So
// does the stops' card, whose departures are its cost and are the same in
// every language: the cards give its texts in the page's own language
// beside it (PlaceCardsData.CardTexts). The driving rules' card is one card
// too, for its cost is the zone at the place: its texts are given beside it in
// the same way.
func ownPageLanguage(op, l string) bool {
	return slices.Contains(SiteLanguageOperations, op) && op != "listStopBoards" && op != "getDrivingRules" && (op != "listRoadContext" || answers.Current().NamesKindsIn(l))
}

func siteLanguageParam() *huma.Param {
	enum := make([]any, len(features.SiteLanguages))
	for i, l := range features.SiteLanguages {
		enum[i] = l
	}
	return &huma.Param{
		Name: langParameter, In: "query", Example: "en",
		Description: "The site language of the page asking (" + strings.Join(features.SiteLanguages, ", ") + "): the answer's own texts (source notes, rules texts, notices) are German for de and English for every other; the provider message texts are asked in it. Default: the instance's language, German.",
		Schema:      &huma.Schema{Type: huma.TypeString, Enum: enum},
	}
}

// languageMiddleware is the lang parameter's reader of the operation id:
// a site language for a SiteLanguageOperations member, else an answer
// language.
func languageMiddleware(api huma.API, id string) func(huma.Context, func(huma.Context)) {
	if !slices.Contains(SiteLanguageOperations, id) {
		return askLanguage(api)
	}
	return func(ctx huma.Context, next func(huma.Context)) {
		l := ctx.Query(langParameter)
		if l == "" {
			next(ctx)
			return
		}
		if !slices.Contains(features.SiteLanguages, l) {
			_ = huma.WriteErr(api, ctx, http.StatusBadRequest, "invalid parameters",
				&huma.ErrorDetail{Location: "query." + langParameter, Message: "expected one of " + strings.Join(features.SiteLanguages, ", "), Value: l})
			return
		}
		c := features.WithMessageLanguage(features.WithLanguage(ctx.Context(), features.AnswerLanguageOf(l)), l)
		next(huma.WithContext(ctx, c))
	}
}

// documentLanguage declares the lang parameter of the operation id on o,
// a registered GET.
func documentLanguage(o *huma.Operation, id string) {
	if slices.Contains(SiteLanguageOperations, id) {
		o.Parameters = append(o.Parameters, siteLanguageParam())
		return
	}
	documentLang(o)
}
