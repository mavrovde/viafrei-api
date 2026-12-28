package httpapi_test

import (
	"errors"
	"fmt"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/mavrovde/viafrei-api/internal/app/features"
	"github.com/mavrovde/viafrei-api/internal/domain/access"
	"github.com/mavrovde/viafrei-api/internal/domain/geo"
	"github.com/mavrovde/viafrei-api/internal/domain/provenance"
	"github.com/mavrovde/viafrei-api/internal/domain/transit"
	"github.com/mavrovde/viafrei-api/internal/runtime/config"
	"github.com/mavrovde/viafrei-api/internal/testkit/req"
)

func TestStopBoardsAnswer(t *testing.T) {
	req.Covers(t, "FR-TRANSIT-002")
	until := time.Date(2026, 3, 30, 2, 0, 0, 0, time.FixedZone("CEST", 7200))
	f := everyAnswer()
	f.stops = features.StopBoards{Answer: features.Answer[transit.StopBoard]{Items: []transit.StopBoard{
		{Stop: transit.NearStop{StopNear: transit.StopNear{Root: "1:de:05315:11201", Name: "Köln Hbf", Metres: 612.4, At: geo.Point{Lat: 50.943, Lon: 6.959}, Family: "src-alpha-transit"},
			Roots: []string{"1:de:05315:11201", "1:de:05315:11201:1:2", "1:de:05315:11299"}},
			Board:  transit.BoardAnswer{Rows: []transit.Departure{{JourneyID: "t1@2026-03-29", Mode: "rail", PlannedAt: fixedNow, Family: "src-alpha-transit"}}},
			Lines:  []transit.StopLine{{Line: "RE1", Mode: "rail"}},
			Alerts: []transit.StationAlert{{Header: "Aufzug defekt", AtStation: true, Until: &until}, {Header: "Umleitung", Lines: []string{"RE1"}, CarriedBy: []string{"src-alpha-transit"}}}},
		{Stop: transit.NearStop{StopNear: transit.StopNear{Root: "1:de:05315:1", Name: "Dom", Family: "src-alpha-transit"}}},
	}, Families: []provenance.Family{transitFamily}, At: fixedNow}, AlertsTotal: 7}
	h := featureHandler(t, config.Defaults(), f, nil)
	w := do(t, h, http.MethodGet, "/v1/stop-boards?at=50.94,6.96&radius_m=100&limit=2&per_stop=15&duration_min=1440&modes=rail&from=2026-03-29T03:00:00%2B02:00", bearer)
	if w.Code != http.StatusOK {
		t.Fatalf("status %d: %s", w.Code, w.Body)
	}
	g := f.gotStops
	if g.RadiusM != 100 || g.Limit != 2 || g.PerStop != 15 || g.Window != 24*time.Hour || len(g.Modes) != 1 || !g.From.Equal(time.Date(2026, 3, 29, 1, 0, 0, 0, time.UTC)) {
		t.Errorf("asked %+v", g)
	}
	data, _ := decode(t, w)["data"].(map[string]any)
	stops, _ := data["stops"].([]any)
	win, _ := data["window"].(map[string]any)
	s0, _ := stops[0].(map[string]any)
	s1, _ := stops[1].(map[string]any)
	if len(stops) != 2 || s0["stopId"] != "de:05315:11201" || s0["id"] != "1:de:05315:11201" || s0["distanceM"] != 612.0 ||
		len(s0["departures"].([]any)) != 1 || s1["departures"] == nil || len(s1["departures"].([]any)) != 0 || win["until"] != "2026-03-30T01:00:00Z" {
		t.Errorf("data %v", data)
	}
	// The keys of the stop places each holds, its own first; none an empty list.
	if k0, _ := s0["pageKeys"].([]any); len(k0) != 2 || k0[0] != "de-05315-11201" || k0[1] != "de-05315-11299" || s1["pageKeys"] == nil || len(s1["pageKeys"].([]any)) != 0 {
		t.Errorf("page keys %v / %v", s0["pageKeys"], s1["pageKeys"])
	}
	if g.Key != "" {
		t.Errorf("asked by the key %q", g.Key)
	}
	// Each stop's lines and the alerts naming it; none is an empty list.
	l0, _ := s0["lines"].([]any)
	a0, _ := s0["alerts"].([]any)
	if len(l0) != 1 || l0[0].(map[string]any)["line"] != "RE1" || l0[0].(map[string]any)["mode"] != "rail" || len(a0) != 2 ||
		a0[0].(map[string]any)["until"] != "2026-03-30T00:00:00Z" || len(a0[0].(map[string]any)["lines"].([]any)) != 0 ||
		a0[1].(map[string]any)["until"] != nil || a0[1].(map[string]any)["lines"].([]any)[0] != "RE1" ||
		s1["lines"] == nil || len(s1["lines"].([]any)) != 0 || s1["alerts"] == nil || len(s1["alerts"].([]any)) != 0 {
		t.Errorf("lines and alerts %v / %v", s0, s1)
	}
	// Whether the alert names the stop itself, the families carrying it
	// (none an empty list), and the messages matching before the read's
	// limit.
	if x, y := a0[0].(map[string]any), a0[1].(map[string]any); x["namesStop"] != true || y["namesStop"] != false ||
		x["sourceFamilies"] == nil || len(x["sourceFamilies"].([]any)) != 0 || len(y["sourceFamilies"].([]any)) != 1 ||
		y["sourceFamilies"].([]any)[0] != "src-alpha-transit" || data["alertsTotal"] != 7.0 {
		t.Errorf("alert shapes %v %v total %v", x, y, data["alertsTotal"])
	}
	if w := do(t, h, http.MethodGet, "/v1/stop-boards?at=50.94,6.96&stop_key=de-05315-11299", bearer); w.Code != http.StatusOK || f.gotStops.Key != "de-05315-11299" {
		t.Errorf("by its key: %d %+v", w.Code, f.gotStops)
	}
	// Defaults: 5 km, eight stops, four each, the next hour from now.
	w = do(t, h, http.MethodGet, "/v1/stop-boards?at=50.94,6.96", bearer)
	if g := f.gotStops; w.Code != http.StatusOK || g.RadiusM != 5000 || g.Limit != 8 || g.PerStop != 4 || g.Window != time.Hour || !g.From.Equal(fixedNow) {
		t.Errorf("defaults %d %+v", w.Code, g)
	}
	for _, q := range []string{"", "?at=50.94,6.96&radius_m=99", "?at=50.94,6.96&radius_m=5001", "?at=50.94,6.96&duration_min=4",
		"?at=50.94,6.96&duration_min=1441", "?at=50.94,6.96&modes=rail,bike", "?at=50.94,6.96&stop_key=de:05315:1", "?at=x"} {
		if w := do(t, h, http.MethodGet, "/v1/stop-boards"+q, bearer); w.Code != http.StatusBadRequest {
			t.Errorf("%s: %d", q, w.Code)
		}
	}
	f.err = transit.ErrNotFound
	if w := do(t, h, http.MethodGet, "/v1/stop-boards?at=50.94,6.96", bearer); w.Code == http.StatusOK {
		t.Errorf("an error answered %d", w.Code)
	}
}

// With include=facilities each stop the facility read knows carries its
// lifts and platforms (a stop it does not know, or the key may read no
// facility family of, none), and a stop of a timetable no facility read
// knows is not read at all; with include=sharing the answer carries the
// sharing around the position at listSharingOptions' defaults; each
// credited in meta once; without include, neither; a key that may read no
// sharing family gets no block; a fault of either read is the answer's.
func TestStopBoardsInclude(t *testing.T) {
	f := everyAnswer()
	f.stops = features.StopBoards{Answer: features.Answer[transit.StopBoard]{Items: []transit.StopBoard{
		{Stop: transit.NearStop{StopNear: transit.StopNear{Root: "1:de:05315:11201", Name: "Köln Hbf", Family: "src-alpha-transit"}}},
		{Stop: transit.NearStop{StopNear: transit.StopNear{Root: "1:de:05315:1", Name: "Dom", Family: "src-alpha-transit"}}},
		{Stop: transit.NearStop{StopNear: transit.StopNear{Root: "1:de:05315:2", Name: "Rhein", Family: "src-alpha-transit"}}},
		{Stop: transit.NearStop{StopNear: transit.StopNear{Root: "7:de:05315:3", Name: "Ufer", Family: "src-alpha-transit"}}},
	}, Families: []provenance.Family{transitFamily}, At: fixedNow}}
	f.facilities.Families = []provenance.Family{transitFamily, fresh}
	f.facilErr = map[string]error{"1:de:05315:1": transit.ErrNotFound, "1:de:05315:2": access.ErrNonePermitted}
	f.sharing.Meta = features.Answer[struct{}]{Families: []provenance.Family{place}, Partial: true, At: fixedNow}
	h := featureHandler(t, config.Defaults(), f, nil)
	w := do(t, h, http.MethodGet, "/v1/stop-boards?at=50.94,6.96&include=facilities,sharing", bearer)
	if w.Code != http.StatusOK {
		t.Fatalf("status %d: %s", w.Code, w.Body)
	}
	body := decode(t, w)
	data, _ := body["data"].(map[string]any)
	stops, _ := data["stops"].([]any)
	s0, _ := stops[0].(map[string]any)
	s1, _ := stops[1].(map[string]any)
	if _, ok := s0["facilities"].(map[string]any); !ok {
		t.Errorf("facilities of a known stop: %v", s0)
	}
	if _, ok := s1["facilities"]; ok {
		t.Errorf("facilities of an unknown stop: %v", s1["facilities"])
	}
	if s3, _ := stops[3].(map[string]any); f.facilCalls != 3 || s3["facilities"] != nil {
		t.Errorf("%d facility reads; the other timetable's stop %v", f.facilCalls, s3["facilities"])
	}
	if sh, ok := data["sharing"].(map[string]any); !ok || sh["radiusM"] != float64(1000) || f.gotSharing.RadiusM != 1000 || !f.gotSharing.OnlyAvailable {
		t.Errorf("sharing %v, asked %+v", data["sharing"], f.gotSharing)
	}
	att := fmt.Sprint(meta(t, body)["attribution"])
	if strings.Count(att, transitFamily.Source.Family) != 1 || !strings.Contains(att, fresh.Source.Family) || !strings.Contains(att, place.Source.Family) {
		t.Errorf("attribution %s", att)
	}
	plain, _ := decode(t, do(t, h, http.MethodGet, "/v1/stop-boards?at=50.94,6.96", bearer))["data"].(map[string]any)
	if _, ok := plain["sharing"]; ok {
		t.Errorf("sharing without include")
	}
	f.sharingErr = access.ErrNonePermitted
	none, _ := decode(t, do(t, h, http.MethodGet, "/v1/stop-boards?at=50.94,6.96&include=sharing", bearer))["data"].(map[string]any)
	if _, ok := none["sharing"]; ok {
		t.Errorf("sharing of a key that may read none")
	}
	f.sharingErr = errors.New("store down")
	if w := do(t, h, http.MethodGet, "/v1/stop-boards?at=50.94,6.96&include=sharing", bearer); w.Code < 500 {
		t.Errorf("sharing fault: %d", w.Code)
	}
	f.sharingErr, f.facilErr["1:de:05315:11201"] = nil, errors.New("store down")
	if w := do(t, h, http.MethodGet, "/v1/stop-boards?at=50.94,6.96&include=facilities", bearer); w.Code < 500 {
		t.Errorf("facilities fault: %d", w.Code)
	}
}

// The stops' facilities are read at once, but taken in the stops' order:
// when the first stop's read fails slowly and the second's fails fast, the
// answer is the first's failure; when both answer, the first's families
// are credited before the second's, whichever read ends first.
func TestStopBoardsFacilitiesKeepTheStopsOrder(t *testing.T) {
	f := everyAnswer()
	first, second := "1:de:05315:11201", "1:de:05315:1"
	f.stops = features.StopBoards{Answer: features.Answer[transit.StopBoard]{Items: []transit.StopBoard{
		{Stop: transit.NearStop{StopNear: transit.StopNear{Root: first, Name: "Köln Hbf", Family: "src-alpha-transit"}}},
		{Stop: transit.NearStop{StopNear: transit.StopNear{Root: second, Name: "Dom", Family: "src-alpha-transit"}}},
	}, Families: []provenance.Family{transitFamily}, At: fixedNow}}
	f.facilDelay = map[string]time.Duration{first: 50 * time.Millisecond}
	f.facilErr = map[string]error{first: access.ErrTermsNotAccepted, second: errors.New("store down")}
	h := featureHandler(t, config.Defaults(), f, nil)
	w := do(t, h, http.MethodGet, "/v1/stop-boards?at=50.94,6.96&include=facilities", bearer)
	if w.Code != http.StatusForbidden || !strings.Contains(w.Body.String(), "terms-not-accepted") {
		t.Errorf("the first stop's failure is the answer's: %d %s", w.Code, w.Body)
	}
	f.facilErr = nil
	f.facilBy = map[string]features.StationFacilities{
		first:  {Families: []provenance.Family{fresh}},
		second: {Families: []provenance.Family{place}},
	}
	w = do(t, h, http.MethodGet, "/v1/stop-boards?at=50.94,6.96&include=facilities", bearer)
	att := fmt.Sprint(meta(t, decode(t, w))["attribution"])
	if i, j := strings.Index(att, fresh.Source.Family), strings.Index(att, place.Source.Family); w.Code != http.StatusOK || i < 0 || j < i {
		t.Errorf("credits in the stops' order: %d %s", w.Code, att)
	}
}

// With include=survey the read is asked for each stop's step-free survey
// and a stop carries what it counted, its boarding classes only where the
// survey classed any; a stop no survey speaks for, and every stop without
// include=survey, carries none.
func TestStopBoardsAnswerTheSurvey(t *testing.T) {
	req.Covers(t, "FR-TRANSIT-002")
	yes, checked := "yes", true
	f := everyAnswer()
	f.stops = features.StopBoards{Answer: features.Answer[transit.StopBoard]{Items: []transit.StopBoard{
		{Stop: transit.NearStop{StopNear: transit.StopNear{Root: "1:de:11000:900100001", Name: "S+U Friedrichstr.", Family: "src-alpha-transit"}},
			Survey: &transit.Survey{Source: "bfrk_spnv", Validated: &checked, Lifts: 3, Ramps: 1, Guidance: 2, Boarding: &transit.SurveyBoarding{Level: 4, Limited: 1}, StepFree: &yes}},
		{Stop: transit.NearStop{StopNear: transit.StopNear{Root: "1:de:11000:900100002", Name: "Unter den Linden", Family: "src-alpha-transit"}},
			Survey: &transit.Survey{Source: "vbb_haltestellenzugaenge", Lifts: 3}},
		{Stop: transit.NearStop{StopNear: transit.StopNear{Root: "1:de:11000:900100003", Name: "Dorotheenstr.", Family: "src-alpha-transit"}}},
	}, Families: []provenance.Family{transitFamily}, At: fixedNow}}
	h := featureHandler(t, config.Defaults(), f, nil)
	w := do(t, h, http.MethodGet, "/v1/stop-boards?at=52.52,13.39&include=survey", bearer)
	if w.Code != http.StatusOK || !f.gotStops.Survey {
		t.Fatalf("status %d, asked %+v: %s", w.Code, f.gotStops, w.Body)
	}
	stops, _ := decode(t, w)["data"].(map[string]any)["stops"].([]any)
	s0, _ := stops[0].(map[string]any)["survey"].(map[string]any)
	s1, _ := stops[1].(map[string]any)["survey"].(map[string]any)
	_, s2 := stops[2].(map[string]any)["survey"]
	b0, _ := s0["boarding"].(map[string]any)
	if s0["source"] != "bfrk_spnv" || s0["validated"] != true || s0["lifts"] != 3.0 || s0["ramps"] != 1.0 || s0["guidance"] != 2.0 || s0["stepFree"] != "yes" ||
		b0["level"] != 4.0 || b0["limited"] != 1.0 || b0["none"] != 0.0 {
		t.Errorf("survey %v", s0)
	}
	if _, boarded := s1["boarding"]; s1["source"] != "vbb_haltestellenzugaenge" || s1["lifts"] != 3.0 || s1["validated"] != nil || s1["stepFree"] != nil || boarded || s2 {
		t.Errorf("surveys %v / %v", s1, stops[2])
	}
	w = do(t, h, http.MethodGet, "/v1/stop-boards?at=52.52,13.39&include=facilities", bearer)
	if w.Code != http.StatusOK || f.gotStops.Survey {
		t.Errorf("not asked: %d %+v", w.Code, f.gotStops)
	}
}
