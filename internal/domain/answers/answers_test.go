package answers_test

import (
	"slices"
	"strings"
	"testing"

	"github.com/mavrovde/viafrei-api/internal/domain/answers"
	"github.com/mavrovde/viafrei-api/internal/testkit/answerseed"
)

// names is a list as the code held it.
func names(s string) []string { return strings.Fields(strings.ReplaceAll(s, ",", " ")) }

// same reports whether a and b hold the same names in any order.
func same(a, b []string) bool {
	return slices.Equal(slices.Sorted(slices.Values(a)), slices.Sorted(slices.Values(b)))
}

// TestTheSeedGivesTheListsTheCodeHeld: each list the code held before,
// written out, is what the seeded sources give, in its order where the order
// was the answer's.
func TestTheSeedGivesTheListsTheCodeHeld(t *testing.T) {
	s := answerseed.Set()
	status := names(`autobahn roadworks_bast ald_14d bab_messages nms_events roadworks_ald_ni roadworks_ald_sn
		roadworks_ald_th roadworks_nlstbv traffic_bw traffic_sh traffic_berlin traffic_koeln_events traffic_hannover
		roadworks_bremen traffic_ruesselsheim traffic_kassel traffic_leipzig bridges_sh bemas_bw hh_bauweiser
		kiel_baustellen sh_baustellen bb_baustellen freiburg_baustellen stuttgart_baustellen karlsruhe_baustellen
		karlsruhe_veranstaltungen frankfurt_verkehr berlin_planb duisburg_baustellen aachen_baustellen ingolstadt_baustellen
		koeln_baustellen muenster_baustellen dortmund_baustellen muenchen_baustellen roadworks_bayern roadworks_mv
		detours_nrw traffic_lms_berlin viz_berlin sperrinfosys_sn roadworks_nrw_lvz roadworks_mv_planned traffic_nrw
		traffic_hamburg roadworks_akd roadworks_he roadworks_he_gesammelt`)
	if got := s.Reading(answers.ReadRoadStatus); !slices.Equal(got, status) {
		t.Errorf("road status: %v", got)
	}
	strategies := names("routing_bab routing_bayern routing_dvl_ni")
	if got := s.Which(func(f answers.Facts) bool { return f.Strategy }); !slices.Equal(got, strategies) {
		t.Errorf("strategies: %v", got)
	}
	textual := names(`nms_events bab_messages traffic_bw traffic_berlin viz_berlin traffic_koeln_events
		traffic_sh traffic_hannover roadworks_bremen traffic_ruesselsheim traffic_kassel traffic_leipzig bridges_sh
		roadworks_bayern detours_nrw traffic_lms_berlin traffic_nrw traffic_nrw_einzel traffic_hamburg`)
	land := names(`roadworks_ald_sn sperrinfosys_sn roadworks_ald_th roadworks_nlstbv bemas_bw roadworks_bayern roadworks_mv detours_nrw
		roadworks_mv_planned roadworks_nrw_lvz roadworks_he roadworks_he_gesammelt`)
	federal := names(`roadworks_ald_ni roadworks_nlstbv roadworks_ald_sn sperrinfosys_sn roadworks_ald_th bemas_bw roadworks_bayern
		roadworks_mv roadworks_mv_planned roadworks_nrw_lvz roadworks_he roadworks_he_gesammelt`)
	planned := func(answer string) func(answers.Facts) bool {
		return func(f answers.Facts) bool { return slices.Contains(f.PlannedFor, answer) }
	}
	for what, c := range map[string]struct {
		got  []string
		want string
	}{
		"motorway messages": {s.Reading(answers.ReadMotorwayMessages), `nms_events bab_messages traffic_bw traffic_sh traffic_berlin traffic_lms_berlin viz_berlin
			traffic_koeln_events traffic_hannover roadworks_bremen traffic_ruesselsheim traffic_kassel traffic_leipzig bridges_sh`},
		"national": {s.Reading(answers.ReadNational), "autobahn roadworks_bast ald_14d nms_events bab_messages"},
		"jams":     {s.Reading(answers.ReadJams), "nms_events traffic_bw traffic_sh"},
		"road pages": {s.Reading(answers.ReadRoadPages), `roadworks_ald_ni roadworks_ald_sn roadworks_ald_th roadworks_nlstbv traffic_bw traffic_sh bemas_bw
			roadworks_bayern roadworks_mv traffic_lms_berlin sperrinfosys_sn roadworks_nrw_lvz roadworks_mv_planned roadworks_he roadworks_he_gesammelt`},
		"place in text":       {s.Which(func(f answers.Facts) bool { return f.PlaceInText }), strings.Join(textual, " ")},
		"closure in text":     {s.Which(func(f answers.Facts) bool { return f.ClosureInText }), strings.Join(append(textual, "bemas_bw"), " ")},
		"plans":               {s.Which(func(f answers.Facts) bool { return f.Plan != answers.PlanNone }), "roadworks_bast ald_14d roadworks_akd"},
		"plans only":          {s.Which(func(f answers.Facts) bool { return f.Plan == answers.PlansOnly }), "roadworks_akd"},
		"programmes":          {s.Which(func(f answers.Facts) bool { return f.Programme }), "roadworks_ald_ni"},
		"heartbeat ends":      {s.Which(func(f answers.Facts) bool { return f.EndIsNextRead }), "routing_bayern"},
		"publication times":   {s.Which(func(f answers.Facts) bool { return f.TimeIsPublication }), "bemas_bw"},
		"location codes":      {s.Which(func(f answers.Facts) bool { return f.ByLocationCode }), "routing_bab bab_messages"},
		"own headlines":       {s.Which(func(f answers.Facts) bool { return f.OwnHeadline }), "ald_14d roadworks_akd traffic_hamburg traffic_hannover traffic_sh"},
		"bridges":             {s.Which(func(f answers.Facts) bool { return f.Block == answers.BlockBridges }), "bridges_sh"},
		"detours":             {s.Which(func(f answers.Facts) bool { return f.Block == answers.BlockDetours }), "detours_nrw"},
		"permits":             {s.Which(func(f answers.Facts) bool { return f.Permit }), "koeln_baustellen"},
		"land police":         {s.Which(func(f answers.Facts) bool { return f.Police == answers.PoliceLand }), "traffic_lms_berlin traffic_bw traffic_sh"},
		"relay":               {s.Which(func(f answers.Facts) bool { return f.Police == answers.PoliceRelay }), "nms_events"},
		"current only":        {s.Which(func(f answers.Facts) bool { return f.CurrentOnly }), "traffic_bw"},
		"land messages":       {s.Which(func(f answers.Facts) bool { return f.Scope == answers.ScopeLand }), "traffic_bw traffic_sh traffic_berlin traffic_lms_berlin viz_berlin"},
		"never translated":    {s.Which(func(f answers.Facts) bool { return f.NeverTranslate }), "traffic_bw"},
		"live caveat":         {s.Which(func(f answers.Facts) bool { return f.LiveCaveat }), "hh_parkhaeuser park_dortmund_portal"},
		"yearly statistic":    {s.Which(func(f answers.Facts) bool { return f.ListKind == answers.ListYearlyStatistic }), "speed_konstanz"},
		"planned on motorway": {s.Which(planned("motorway")), "roadworks_bast ald_14d roadworks_akd"},
		"planned on federal":  {s.Which(planned("federal")), strings.Join(federal, " ")},
		"planned on state":    {s.Which(planned("state")), strings.Join(federal, " ")},
		"planned in a Land":   {s.Which(planned("land")), strings.Join(land, " ")},
		"planned around a place": {s.Which(planned("place")), strings.Join(land, " ") + ` hh_bauweiser kiel_baustellen sh_baustellen bb_baustellen freiburg_baustellen
			stuttgart_baustellen karlsruhe_baustellen karlsruhe_veranstaltungen frankfurt_verkehr berlin_planb duisburg_baustellen aachen_baustellen ingolstadt_baustellen
			koeln_baustellen muenster_baustellen dortmund_baustellen muenchen_baustellen bochum-baustellen norderstedt-baustellen rostock-baustellen`},
	} {
		if want := names(c.want); !same(c.got, want) {
			t.Errorf("%s: %v, want %v", what, c.got, want)
		}
	}
	for source, land := range map[string]string{"traffic_bw": "08", "traffic_sh": "01", "traffic_berlin": "11", "roadworks_he": "06", "roadworks_nrw_lvz": "05", "park_nrw_pr": "05"} {
		if got := s.Of(source).Land; got != land {
			t.Errorf("%s: Land %q", source, got)
		}
	}
	for source, c := range map[string]answers.Copy{
		"traffic_berlin": {"traffic_lms_berlin", answers.ByID}, "viz_berlin": {"traffic_berlin", answers.ByNode}, "roadworks_mv_planned": {"roadworks_mv", answers.ByNode},
		"ald_14d": {"roadworks_bast", answers.ByNode}, "roadworks_akd": {"roadworks_bast", answers.ByNode}, "sperrinfosys_sn": {"roadworks_ald_sn", answers.ByPlace},
		"roadworks_he_gesammelt": {"roadworks_he", answers.ByNode}, "traffic_nrw": {"nms_events", answers.ByNode}, "traffic_nrw_einzel": {"nms_events", answers.ByNode}, "traffic_hamburg": {"nms_events", answers.ByNode},
	} {
		if got := s.Of(source).Copies; !slices.Equal(got, []answers.Copy{c}) {
			t.Errorf("%s copies %v", source, got)
		}
	}
	if got := s.Which(func(f answers.Facts) bool { return f.Copies != nil }); len(got) != 10 {
		t.Errorf("copies: %v", got)
	}
}

func TestASourceIsAnsweredByWhatIsRegisteredOrTheDefaults(t *testing.T) {
	s, wrong := answers.NewSet([]answers.Registered{{Source: "a", Answers: []byte(`{"rank": 7, "states_change": true}`), MayTranslate: true, Rows: []string{answers.RowsRoadEvents}}, {Source: "b"}})
	if len(wrong) != 0 {
		t.Errorf("wrong: %v", wrong)
	}
	if s.Of("a").Rank != 7 || s.Of("a").PublicName != "a" || s.Of("b").Rank != answers.DefaultRank || s.Of("unheard").PublicName != "unheard" {
		t.Errorf("a %+v, b %+v", s.Of("a"), s.Of("b"))
	}
	if !s.MayTranslate("a") || !s.Of("a").StatesChange || s.MayTranslate("b") || s.Of("b").StatesChange || s.MayTranslate("unheard") {
		t.Error("translation")
	}
}

// TestANewSourceIsReadByItsRows: a source whose facts name no answer is
// read by the answers of its rows' kind.
func TestANewSourceIsReadByItsRows(t *testing.T) {
	events, works := []string{answers.RowsRoadEvents}, []string{answers.RowsCityWorks}
	s, _ := answers.NewSet([]answers.Registered{
		{Source: "bare", Rows: events}, {Source: "city", Rows: works}, {Source: "rowless"},
		{Source: "message", Rows: events, Answers: []byte(`{"place_in_text": true, "scope": "national", "police": "land", "land": "05"}`)},
		{Source: "strategy", Rows: events, Answers: []byte(`{"strategy": true, "land": "05"}`)},
		{Source: "none", Rows: events, Answers: []byte(`{"reads": []}`)},
	})
	for answer, want := range map[string][]string{
		answers.ReadRoadStatus: {"bare", "city", "message"}, answers.ReadMotorwayMessages: {"message"}, answers.ReadRoadPages: {"message"}, answers.ReadNational: {"message"}, answers.ReadJams: {"message"},
	} {
		got := s.Reading(answer)
		if !slices.Equal(got, want) {
			t.Errorf("%s reads %v, want %v", answer, got, want)
		}
	}
}

// TestAWrongFieldIsNamedAndHidesNothing walks every field: a value of
// another type, or one that is not known, is named and has its default, or
// the value that hides no closure and no warning.
func TestAWrongFieldIsNamedAndHidesNothing(t *testing.T) {
	hides := map[string]func(answers.Facts) bool{
		"closure_in_text": func(f answers.Facts) bool { return f.ClosureInText }, "live_caveat": func(f answers.Facts) bool { return f.LiveCaveat }, "never_translate": func(f answers.Facts) bool { return f.NeverTranslate }, "states_change": func(f answers.Facts) bool { return f.StatesChange },
	}
	for field, values := range map[string][]string{
		"rank": {`"1"`, `1.5`}, "land": {`"17"`, `5`}, "scope": {`"world"`}, "reads": {`["everything"]`, `"road_status"`}, "own_headline": {`"yes"`}, "never_translate": {`1`}, "states_change": {`1`},
		"public_name": {`""`, `7`}, "copies": {`[{"source": "s", "by": "id"}]`, `[{"source": "x", "by": "luck"}]`, `[{"by": "id"}]`, `"x"`},
		"planned_for": {`["moon"]`}, "plan": {`"maybe"`, `true`}, "programme": {`1`}, "permit": {`"x"`}, "strategy": {`[]`}, "block": {`"tunnels"`}, "place_in_text": {`{}`}, "closure_in_text": {`"no"`},
		"end_is_next_read": {`1`}, "time_is_publication": {`1`}, "by_location_code": {`1`}, "police": {`"army"`}, "current_only": {`"x"`},
		"relayed":       {`[{"id_pattern": "(", "credit": "c"}]`, `[{"id_pattern": "", "credit": "c"}]`, `[{"id_pattern": "x"}]`, `[{"id_pattern": "x", "credit": "c", "land": "99"}]`},
		"parties":       {`{"owner": "x"}`, `{"client": ""}`, `[]`},
		"parking_twins": {`[{"source": "x"}]`, `[{"within_m": 5}]`, `[{"source": "x", "within_m": 5, "same_name_within_m": -1}]`}, "yields_within_m": {`-1`, `"3"`}, "reading_max_age_s": {`0`, `"3"`},
		"live_caveat": {`"x"`}, "network": {`""`}, "list_kind": {`"weekly"`}, "no_such_field": {`1`},
	} {
		for _, v := range values {
			f, wrong := answers.Read("s", []byte(`{"`+field+`": `+v+`}`))
			if !slices.Equal(wrong, []string{field}) {
				t.Errorf("%s = %s: named %v", field, v, wrong)
			}
			if on := hides[field]; on != nil && !on(f) {
				t.Errorf("%s = %s hides something", field, v)
			} else if on == nil && (f.Rank != answers.DefaultRank || f.Plan != answers.PlanNone || f.Strategy || f.CurrentOnly || f.PublicName != "s" || f.Copies != nil || f.ParkingTwins != nil || f.Reads != nil || f.ReadingMaxAgeS != 0) {
				t.Errorf("%s = %s: %+v", field, v, f)
			}
		}
		if _, wrong := answers.Read("s", []byte(`{"`+field+`": null}`)); field != "no_such_field" && wrong != nil {
			t.Errorf("%s null: %v", field, wrong)
		}
	}
	if _, wrong := answers.Read("s", []byte(`[]`)); !slices.Equal(wrong, []string{"answers"}) {
		t.Errorf("no object: %v", wrong)
	}
	if _, wrong := answers.NewSet([]answers.Registered{{Source: "s", Answers: []byte(`{"rank": "x"}`)}}); len(wrong["s"]) != 1 {
		t.Errorf("the set names %v", wrong)
	}
}

func TestUseReplacesTheSetTheProcessAnswersBy(t *testing.T) {
	s, _ := answers.NewSet([]answers.Registered{{Source: "one", Answers: []byte(`{"permit": true}`)}})
	before := answers.Use(s)
	defer answers.Use(before)
	if !answers.Of("one").Permit || answers.Current() != s {
		t.Error("the set in use is not the one given")
	}
}
