package httpapi

import (
	"context"
	"errors"
	"net/http"

	"github.com/danielgtaylor/huma/v2"

	"github.com/mavrovde/viafrei-api/internal/app/features"
	"github.com/mavrovde/viafrei-api/internal/domain/spot"
)

// SpotBody is the body of locateSpot: the precise position, in the body so
// no address carries it.
type SpotBody struct {
	Lat  float64 `json:"lat" minimum:"-90" maximum:"90" example:"50.94301" doc:"Latitude (WGS 84) of the person's position; inside Germany (47.2 to 55.1)."`
	Lon  float64 `json:"lon" minimum:"-180" maximum:"180" example:"6.95876" doc:"Longitude (WGS 84) of the person's position; inside Germany (5.8 to 15.1)."`
	Acc  float64 `json:"acc" minimum:"0" maximum:"200" example:"20" doc:"The position's accuracy in metres, as the device states it, 0 to 200; a fix vaguer than the vaguest spot.*_max_acc_m (150 m by default) matches no object (204)."`
	Lang string  `json:"lang,omitempty" required:"false" enum:"de,en,ru,bg,uk,ro,tr,fr,es,nl,pl,it,lt,cs,hu,sk,da,pt,hr,sr,el,lv" example:"de" doc:"The site language of the page asking; the answer's own texts are German for de, English for any other. Default: the instance's language."`
}

// SpotInput is the request of locateSpot.
type SpotInput struct {
	Body SpotBody
}

// SpotData is the object a position is at.
type SpotData struct {
	Kind  string  `json:"kind" enum:"station,fuel,charging,motorway" doc:"The kind of object: a railway station, a fuel station, a charging site, or a motorway service or rest area (motorway), whose page is its motorway's."`
	Slug  string  `json:"slug" example:"koeln-hbf" doc:"The page slug: the station's, the fuel station's or the charging site's own (the slug table's, else its keyed slug, which resolves), or for a service or rest area its motorway's (a7)."`
	Road  *string `json:"road" nullable:"true" example:"A7" doc:"The motorway of a service or rest area; null for every other kind."`
	Label string  `json:"label" example:"Köln Hbf" doc:"A label for the place bar: the station's name; the brand (else the name) and street of a fuel station, the operator (else the name) and street of a charging site; the service area's name and motorway."`
}

// SpotEnvelope is the enveloped answer of locateSpot.
type SpotEnvelope struct {
	Data  SpotData `json:"data"`
	Meta  DataMeta `json:"meta"`
	Links Links    `json:"links"`
}

// SpotOutput is the response of locateSpot: 200 with the object, 204 with
// no body when the position is at none.
type SpotOutput struct {
	Status       int
	CacheControl string `header:"Cache-Control"`
	Body         *SpotEnvelope
}

// spotNoStore keeps the answer out of every cache, shared or private.
const spotNoStore = "private, no-store"

func registerSpot(api huma.API, s *server, op huma.Operation) {
	op.Summary = "Find the object a person stands at"
	op.Description = "\"Use my location\" at an object: the page of the railway station, fuel station, charging site or motorway service or rest area a PRECISE position is at. The position is in the body, never in an address, and is never stored, cached or logged: the answer is private, no-store, and the database role reading it writes no bound value of a statement to its log: the operation is switched off (feature-disabled, a 404 as on every switched-off operation) unless that session's log_parameter_max_length and log_parameter_max_length_on_error both read 0, checked at boot and with readiness (its detail bound_values_unlogged). Each kind reaches from its stored point by its own radius, wider for a vaguer fix and never past its cap, settings of the service (spot.*; by default a fuel station 40 m to 75 m, a charging site 25 m to 50 m, a station by its category 80 m to 300 m, a service or rest area 200 m to 300 m); a fix vaguer than a kind's limit (by default 50 m for a charging site, 75 m for a fuel station, 150 m for the rest) matches nothing of it. When several kinds qualify, a fuel station comes first, then a station, a charging site and a service area; within a kind the nearest. 204 with no body when the position is at none or the fix is vaguer than every kind's limit (150 m by default); 400 for a position outside Germany or an accuracy over 200 m, with nothing read; a 400 never echoes the values. Stations are read with the scope transit, fuel stations and charging sites with the scope energy, service areas with the scope roads; a charging site is a candidate only when it is on the site's charging page list. Needs the scope site."
	featureResponses(api, &op, "The operation is switched off on this instance (feature-disabled): the database session may log a statement's bound values.")
	op.Responses["204"] = &huma.Response{Description: "The position is at no object with a page.",
		Headers: map[string]*huma.Param{"Cache-Control": {Schema: &huma.Schema{Type: huma.TypeString}}}}
	huma.Register(api, op, func(ctx context.Context, in *SpotInput) (*SpotOutput, error) {
		if err := s.featuresOff(ctx); err != nil {
			return nil, err
		}
		// The position is a bound value of the read: never read while the
		// reader session could write it to the log.
		if s.spotGuard == nil || !s.spotGuard.BoundValuesUnlogged() {
			return nil, newProblem(ctx, SlugFeatureDisabled, "This operation is switched off while the database session may log a statement's bound values.", 0)
		}
		a := spot.Ask{Lat: in.Body.Lat, Lon: in.Body.Lon, Acc: in.Body.Acc}
		if !a.InGermany() {
			// the problem names the fields, never their values: the position is not echoed
			return nil, huma.Error400BadRequest("validation failed",
				&huma.ErrorDetail{Location: "body", Message: "the position must lie in Germany (lat 47.2 to 55.1, lon 5.8 to 15.1)"})
		}
		if in.Body.Lang != "" {
			ctx = features.WithLanguage(ctx, features.AnswerLanguageOf(in.Body.Lang))
		}
		h, ok, ans, err := s.features.Spot(ctx, principalFrom(ctx).Key, a)
		if errors.Is(err, features.ErrScopeDenied) {
			return nil, newProblem(ctx, SlugScopeDenied, "The key's plan does not include the scope site.", 0)
		}
		if err != nil {
			return nil, s.featureProblem(ctx, err)
		}
		if !ok {
			return &SpotOutput{Status: http.StatusNoContent, CacheControl: spotNoStore}, nil
		}
		return &SpotOutput{Status: http.StatusOK, CacheControl: spotNoStore, Body: &SpotEnvelope{
			Data: SpotData{Kind: string(h.Kind), Slug: h.Slug, Road: h.Road, Label: h.Label},
			Meta: s.dataMeta(ctx, ans.Families, ans.At, ans.Partial, partialDetail), Links: s.selfLink(ctx)}}, nil
	})
}
