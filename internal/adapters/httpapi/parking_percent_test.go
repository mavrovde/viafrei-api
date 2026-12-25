package httpapi_test

import (
	"net/http"
	"testing"
	"time"

	"github.com/mavrovde/viafrei-api/internal/app/features"
	"github.com/mavrovde/viafrei-api/internal/domain/parking"
	"github.com/mavrovde/viafrei-api/internal/domain/provenance"
	"github.com/mavrovde/viafrei-api/internal/runtime/config"
	"github.com/mavrovde/viafrei-api/internal/testkit/req"
)

// TestAParkingReportStatesItsPercentage (api#111 A1): a report states the
// occupancy percentage its source published beside its state and instant,
// null where the report states none; a report without counts keeps free and
// total null, never a figure derived from the percentage. The site's static
// capacity is the site's own member (capacityTruck), outside the report, so
// a site whose report is withheld still states it and no percentage.
func TestAParkingReportStatesItsPercentage(t *testing.T) {
	req.Covers(t, "FR-PARK-002", "FR-PARK-003", "SEC-030")
	pct := 85.0
	at := fixedNow.Add(-5 * time.Minute)
	f := everyAnswer()
	f.parking = features.Answer[parking.Site]{
		Items: []parking.Site{
			{ID: "pk-01-0000", Family: "src-alpha-parking", Kind: parking.KindTruckParking, DistanceM: 10, CapacityTruck: ip(40),
				Occupancy: &parking.Occupancy{Percent: &pct, State: parking.StateFilling, ObservedAt: at, Family: "src-delta-parking"}},
			{ID: "pk-01-0001", Family: "src-alpha-parking", Kind: parking.KindTruckParking, DistanceM: 20,
				Occupancy: &parking.Occupancy{Free: ip(3), Total: ip(40), State: parking.StateFree, ObservedAt: at}},
			{ID: "pk-01-0002", Family: "src-alpha-parking", Kind: parking.KindTruckParking, DistanceM: 30, CapacityTruck: ip(25), TermsRequired: true},
		},
		Families: []provenance.Family{terms}, At: fixedNow,
	}
	h := featureHandler(t, config.Defaults(), f, nil)
	for _, target := range []string{"/v1/parking-options?at=52.52,13.405&kind=truck&accept_terms=sid-terms-1", "/v1/motorways/A7/parking-options?accept_terms=sid-terms-1"} {
		w := do(t, h, http.MethodGet, target, bearer)
		if w.Code != http.StatusOK {
			t.Fatalf("%s: %d %s", target, w.Code, w.Body)
		}
		data, _ := decode(t, w)["data"].([]any)
		if len(data) != 3 {
			t.Fatalf("%s: %s", target, w.Body)
		}
		site := func(i int) (map[string]any, map[string]any) {
			s, _ := data[i].(map[string]any)
			o, _ := s["occupancy"].(map[string]any)
			return s, o
		}
		s, o := site(0)
		if o["percent"] != 85.0 || o["state"] != "filling" || o["observedAt"] != at.Format(time.RFC3339) || s["capacityTruck"] != 40.0 {
			t.Errorf("%s: the report with a percentage: %v", target, s)
		}
		for _, count := range []string{"free", "total"} {
			if v, ok := o[count]; !ok || v != nil {
				t.Errorf("%s: %s of a report without counts: %v (present %v), want null", target, count, v, ok)
			}
		}
		if _, o := site(1); o["free"] != 3.0 || o["total"] != 40.0 {
			t.Errorf("%s: the report with counts: %v", target, o)
		} else if v, ok := o["percent"]; !ok || v != nil {
			t.Errorf("%s: the percentage of a report that states none: %v (present %v), want null", target, v, ok)
		}
		if s, o := site(2); s["occupancy"] != nil || o != nil || s["termsRequired"] != true || s["capacityTruck"] != 25.0 {
			t.Errorf("%s: the withheld site: %v", target, s)
		}
	}
}

// TestARefusedAcceptingRequestIsPersonal (api#111 A4: "The answer is
// no-store, carries noindex"): a request that accepts terms and is refused
// for its query (a repeated acceptance, an unknown parameter) is answered
// before the cache layer, and its 400 is personal as every other answer to
// such a request is. The same refusal of a request that accepts nothing, or
// to an operation the terms do not gate, is not marked.
func TestARefusedAcceptingRequestIsPersonal(t *testing.T) {
	req.Covers(t, "FR-PARK-003", "SEC-030")
	h := featureHandler(t, config.Defaults(), everyAnswer(), nil)
	for _, target := range []string{
		"/v1/parking-options?at=52.52,13.405&accept_terms=sid-terms-1&accept_terms=sid-terms-1",
		"/v1/parking-options?at=52.52,13.405&accept_terms=sid-terms-1&ids=pk-01-0000",
		"/v1/motorways/A7/parking-options?accept_terms=sid-terms-1&ids=pk-01-0000",
		"/v1/parking-options?at=52.52,13.405&accept_terms=sid-terms-1&lang=xx",
	} {
		w := do(t, h, http.MethodGet, target, bearer)
		assertProblem(t, w, http.StatusBadRequest, "invalid-parameter")
		assertPersonal(t, target, w)
	}
	for _, target := range []string{
		"/v1/parking-options?at=52.52,13.405&ids=pk-01-0000",
		"/v1/charging-options?at=52.52,13.405&accept_terms=sid-terms-1&ids=x",
	} {
		w := do(t, h, http.MethodGet, target, bearer)
		assertProblem(t, w, http.StatusBadRequest, "invalid-parameter")
		if w.Header().Get("X-Robots-Tag") != "" {
			t.Errorf("%s: a refusal of no accepting request is sent noindex: %v", target, w.Header())
		}
	}
}

// TestTheParkingListsTakeEverySiteLanguage (api#111): the parking lists
// offer terms to a person and are asked by the page in that person's
// language, so their lang takes each of the site's languages (lang=uk
// answered 400). The answer's own texts are German for de and English for
// every other. So do the reads that hand out translated messages: one
// situation, a watch and what is around. A language the site does not have is still refused.
func TestTheParkingListsTakeEverySiteLanguage(t *testing.T) {
	req.Covers(t, "FR-PARK-002", "FR-PARK-003")
	h := featureHandler(t, config.Defaults(), everyAnswer(), nil)
	for _, route := range []string{"/v1/parking-options?at=52.52,13.405&", "/v1/motorways/A7/parking-options?",
		"/v1/road-situations/ev-1?", "/v1/watch?kind=road&target=A7&", "/v1/nearby?at=52.52,13.405&"} {
		for _, lang := range features.SiteLanguages {
			w := do(t, h, http.MethodGet, route+"lang="+lang, bearer)
			if w.Code != http.StatusOK {
				t.Fatalf("%slang=%s: %d %s", route, lang, w.Code, w.Body)
			}
			if got, want := meta(t, decode(t, w))["language"], features.AnswerLanguageOf(lang); got != want {
				t.Errorf("%slang=%s: the answer's texts are in %v, want %s", route, lang, got, want)
			}
		}
		assertProblem(t, do(t, h, http.MethodGet, route+"lang=xx", bearer), http.StatusBadRequest, "invalid-parameter")
	}
}
