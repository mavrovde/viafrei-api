package httpapi_test

import (
	"bytes"
	"context"
	"errors"
	"net/http"
	"strings"
	"testing"

	"github.com/mavrovde/viafrei-api/internal/adapters/httpapi"
	"github.com/mavrovde/viafrei-api/internal/app/features"
	"github.com/mavrovde/viafrei-api/internal/domain/access"
	"github.com/mavrovde/viafrei-api/internal/domain/spot"
	"github.com/mavrovde/viafrei-api/internal/runtime/config"
)

// spotFake is the fake's state of locateSpot.
type spotFake struct {
	hit    spot.Hit
	found  bool
	asked  *spot.Ask
	lang   string
	called int
}

func (f *fakeFeatures) Spot(ctx context.Context, _ access.Record, a spot.Ask) (spot.Hit, bool, features.Answer[struct{}], error) {
	l, _ := features.LanguageOf(ctx)
	f.record(func() { f.spot.asked, f.spot.lang = &a, l; f.spot.called++ })
	return f.spot.hit, f.spot.found, f.sourcesMeta, f.err
}

// TestSpotAnswersTheObjectOrNoContent: a position at an object is answered
// with its kind, slug, road and label, private and no-store; at none 204
// with no body; the site language picks the answer language.
func TestSpotAnswersTheObjectOrNoContent(t *testing.T) {
	road := "A7"
	f := everyAnswer()
	f.spot = spotFake{hit: spot.Hit{Kind: spot.Rest, Slug: "a7", Road: &road, Label: "Allertal, A7"}, found: true}
	var log bytes.Buffer
	h := featureHandler(t, config.Defaults(), f, &log)
	w := post(t, h, "/v1/spot", `{"lat":52.7171,"lon":9.6283,"acc":12,"lang":"ru"}`, bearer)
	if w.Code != http.StatusOK || w.Header().Get("Cache-Control") != "private, no-store" {
		t.Fatalf("%d %q: %s", w.Code, w.Header().Get("Cache-Control"), w.Body.String())
	}
	data, _ := decode(t, w)["data"].(map[string]any)
	if data["kind"] != "motorway" || data["slug"] != "a7" || data["road"] != "A7" || data["label"] != "Allertal, A7" {
		t.Errorf("data %v", data)
	}
	if f.spot.asked == nil || *f.spot.asked != (spot.Ask{Lat: 52.7171, Lon: 9.6283, Acc: 12}) || f.spot.lang != "en" {
		t.Errorf("asked %+v in %q", f.spot.asked, f.spot.lang)
	}
	post(t, h, "/v1/spot", `{"lat":52.7171,"lon":9.6283,"acc":12,"lang":"de"}`, bearer)
	if f.spot.lang != "de" {
		t.Errorf("de asked in %q", f.spot.lang)
	}
	if strings.Contains(log.String(), "52.7171") || strings.Contains(log.String(), "9.6283") {
		t.Errorf("the position reached the log: %s", log.String())
	}

	station := spot.Hit{Kind: spot.Station, Slug: "koeln-hbf", Label: "Köln Hbf"}
	f.spot = spotFake{hit: station, found: true}
	data, _ = decode(t, post(t, h, "/v1/spot", `{"lat":50.943,"lon":6.959,"acc":20}`, bearer))["data"].(map[string]any)
	if data["kind"] != "station" || data["road"] != nil {
		t.Errorf("station %v", data)
	}
	if f.spot.lang != "" {
		t.Errorf("no lang asked, %q set", f.spot.lang)
	}

	f.spot = spotFake{}
	w = post(t, h, "/v1/spot", `{"lat":50.943,"lon":6.959,"acc":160}`, bearer)
	if w.Code != http.StatusNoContent || w.Body.Len() != 0 || w.Header().Get("Cache-Control") != "private, no-store" {
		t.Errorf("none: %d %q %q", w.Code, w.Header().Get("Cache-Control"), w.Body.String())
	}
}

// TestSpotRefusesAPositionItDoesNotLookUp: outside Germany, an accuracy over
// 200 m, a missing field, or no scope site is refused before any read, and
// the refusal never echoes the position.
func TestSpotRefusesAPositionItDoesNotLookUp(t *testing.T) {
	f := everyAnswer()
	h := featureHandler(t, config.Defaults(), f, nil)
	for _, body := range []string{
		`{"lat":48.8566,"lon":2.3522,"acc":10}`,
		`{"lat":50.943,"lon":6.959,"acc":250}`,
		`{"lat":50.943,"lon":6.959,"acc":-1}`,
		`{"lat":50.943,"acc":10}`,
		`{"lat":50.943,"lon":6.959,"acc":10,"lang":"xx"}`,
		// Out of the schema's range: refused by the schema check, whose
		// problem must not echo the position either.
		`{"lat":95.12345,"lon":6.959,"acc":10}`,
	} {
		w := post(t, h, "/v1/spot", body, bearer)
		if w.Code != http.StatusBadRequest {
			t.Errorf("%s: %d", body, w.Code)
		}
		if b := w.Body.String(); strings.Contains(b, "48.8566") || strings.Contains(b, "2.3522") || strings.Contains(b, "95.12345") || strings.Contains(b, "6.959") {
			t.Errorf("%s echoed: %s", body, w.Body.String())
		}
	}
	if f.spot.called != 0 {
		t.Errorf("read %d times", f.spot.called)
	}
	assertProblem(t, post(t, featureHandlerAs(t, config.Defaults(), f, nil, noSiteScopes()), "/v1/spot", `{"lat":50.943,"lon":6.959,"acc":10}`, bearer), 403, "scope-denied")
	f.err = features.ErrScopeDenied
	assertProblem(t, post(t, h, "/v1/spot", `{"lat":50.943,"lon":6.959,"acc":10}`, bearer), 403, "scope-denied")
	f.err = errors.New("boom")
	if w := post(t, h, "/v1/spot", `{"lat":50.943,"lon":6.959,"acc":10}`, bearer); w.Code < 500 {
		t.Errorf("a failed read: %d", w.Code)
	}
}

// TestSpotRefusedWithTheFeaturesOff: an instance with the features off
// answers feature-disabled.
func TestSpotRefusedWithTheFeaturesOff(t *testing.T) {
	assertProblem(t, post(t, featureHandler(t, config.Defaults(), nil, nil), "/v1/spot", `{"lat":50.943,"lon":6.959,"acc":10}`, bearer), 404, "feature-disabled")
}

// TestMessageOperationsTakeTheSiteLanguages: an operation of provider
// messages takes any of the 22 site languages, answers its own texts in
// German for de and English for the others, and asks the messages in the
// site language; the place cards hand it to their roads card; any other
// operation keeps de and en; a language of neither list is refused.
func TestMessageOperationsTakeTheSiteLanguages(t *testing.T) {
	f := everyAnswer()
	h := featureHandler(t, config.Defaults(), f, nil)
	for _, c := range []struct{ lang, answer string }{{"ru", "en"}, {"de", "de"}, {"lv", "en"}} {
		if w := do(t, h, http.MethodGet, "/v1/road-conditions?at=48.7,9.1&lang="+c.lang, bearer); w.Code != http.StatusOK || f.gotLang != c.answer || f.gotMsgLang != c.lang {
			t.Errorf("%s: %d answered %q, messages %q", c.lang, w.Code, f.gotLang, f.gotMsgLang)
		}
	}
	f.gotLang, f.gotMsgLang = "", ""
	do(t, h, http.MethodGet, "/v1/place-cards?at=52.52,13.405&lang=uk", bearer)
	if f.gotLang != "en" || f.gotMsgLang != "uk" {
		t.Errorf("roads card answered %q, messages %q", f.gotLang, f.gotMsgLang)
	}
	assertProblem(t, do(t, h, http.MethodGet, "/v1/road-conditions?at=48.7,9.1&lang=xx", bearer), 400, "invalid-parameter")
	assertProblem(t, do(t, h, http.MethodGet, "/v1/sharing-options?at=48.7,9.1&lang=ru", bearer), 400, "invalid-parameter")
}

// unloggedGuard is a SpotGuard that holds ok.
type unloggedGuard bool

func (g unloggedGuard) BoundValuesUnlogged() bool { return bool(g) }

// TestSpotIsOffWhileBoundValuesMayBeLogged: while the reader session may
// log a statement's bound values, or with no guard at all, locateSpot is
// switched off (feature-disabled) and reads nothing.
func TestSpotIsOffWhileBoundValuesMayBeLogged(t *testing.T) {
	for name, guard := range map[string]httpapi.SpotGuard{"logging": unloggedGuard(false), "no guard": nil} {
		f := everyAnswer()
		h := featureHandlerGuarded(t, config.Defaults(), f, nil, featureScopes(), guard)
		w := post(t, h, "/v1/spot", `{"lat":50.943,"lon":6.959,"acc":10}`, bearer)
		assertProblem(t, w, http.StatusNotFound, "feature-disabled")
		if strings.Contains(w.Body.String(), "50.943") || f.spot.called != 0 {
			t.Errorf("%s: echoed or read (%d): %s", name, f.spot.called, w.Body.String())
		}
	}
}
