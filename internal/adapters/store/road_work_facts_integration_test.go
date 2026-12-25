//go:build integration

package store_test

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/mavrovde/viafrei-api/internal/domain/answers"
	"github.com/mavrovde/viafrei-api/internal/domain/geo"
	"github.com/mavrovde/viafrei-api/internal/domain/roads"
	"github.com/mavrovde/viafrei-api/internal/testkit/answerseed"
	"github.com/mavrovde/viafrei-api/internal/testkit/req"
)

// TestARoadworksFactsAreReadWhereItsSourceNamesThem: sources nobody knew when
// this was built say by configuration in which property each fact stands, in
// either store; one that names none, and a work of several points, are
// answered too.
func TestARoadworksFactsAreReadWhereItsSourceNamesThem(t *testing.T) {
	req.Covers(t, "FR-ROAD-006")
	before := answers.Use(answerseed.Set(
		answers.Registered{Source: "invented_land", Answers: []byte(`{"works": {"remaining_width_m": "Breite", "max_weight_t": "Last", "lanes_total": "Spuren", "closed_paths": "description"}}`)},
		answers.Registered{Source: "invented_town", Answers: []byte(`{"works": {"from": "von", "to": "nach", "closed_paths": "Art", "explanation": "description"}}`)}))
	t.Cleanup(func() { answers.Use(before) })
	at := geo.Point{Lat: 51.2, Lon: 9.2}
	var rows []string
	for _, f := range []string{"invented_land", "invented_mute", "invented_town"} {
		rows = append(rows, `insert into vf_seed.source (source_ref, domain, licence_code, attribution_text, terms_url, use_classes, freshness_target_s, stale_after_s, register_version)
			values ('`+f+`', 'roads', 'CC BY 4.0', 'Synthetic works of `+f+`.', 'https://example.org/`+f+`', '{consumer,non_commercial,commercial}', 900, 2700, current_date)`)
	}
	for _, w := range [][4]string{
		{"invented_land", `{"Breite": 3, "Last": 3.5, "Spuren": 2, "Breite2": 9}`, "Fußgängerverkehr gesperrt", "Mo,Di: 6:00-18:00"},
		{"invented_mute", `{"Breite": 3}`, "Vollsperrung", ""},
	} {
		rows = append(rows, `insert into opendata_roadworks (source_feed, source_publisher, site_id, kind, title, detail_text, period_text, link, props, geom, anchor, content_hash, first_seen_at, last_seen_at, starts_at, ends_at)
			values ('`+w[0]+`', 'Synthetic', 'one', 'roadworks', 'Leitungsarbeiten', '`+w[2]+`', nullif('`+w[3]+`', ''), 'https://example.org', '`+w[1]+`',
			        st_setsrid(st_makepoint(9.2, 51.2), 4326), st_setsrid(st_makepoint(9.2, 51.2), 4326), md5('`+w[0]+`'), `+yesterday+`, now(), `+yesterday+`, `+nextWeek+`)`)
	}
	rows = append(rows, `insert into public.feed_catalog (feed_key, provider, display_name, licence_id, cadence_s, enabled) values ('invented_town', 'p', 'k', (select licence_id from public.feed_catalog limit 1), 3600, true)
		on conflict (feed_key) do update set enabled = true`)
	for _, w := range [][4]string{
		{"one", "9.2", `{"von": "Ahornweg (01200)", "nach": "Birkenweg (02400)", "Art": "Gesamtsperrung des Verkehrs;"}`, "https://example.org/werk/1"},
		{"two:1", "9.202", `{"von": "4", "nach": null}`, ""},
	} {
		rows = append(rows, work("invented_town", w[0], "Ahornweg", "", w[1], "51.2", yesterday, nextWeek, ", extras, link", ", '"+w[2]+"', nullif('"+w[3]+"', '')"))
	}
	st, _ := private(t, rows...)
	svc, k := domainService(t, st)
	got := map[string]roads.Situation{}
	for _, s := range domainAnswer(t, svc, k, at, false).Items {
		got[strings.TrimPrefix(s.ID, "roadworks:")] = s
	}
	for id, want := range map[string]string{
		"invented_land:one": `{"RemainingWidthM":3,"MaxWeightT":3.5,"SpeedLimitKmh":null,"Hours":"Mo,Di: 6:00-18:00","HoursTranslation":null,"From":null,"To":null,"Closed":["footway"],"Explanation":null,"ExplanationTranslation":null,"Page":null}`,
		"invented_mute:one": `null`,
		"invented_town:one": `{"RemainingWidthM":null,"MaxWeightT":null,"SpeedLimitKmh":null,"Hours":null,"HoursTranslation":null,"From":"Ahornweg","To":"Birkenweg","Closed":["carriageway"],"Explanation":null,"ExplanationTranslation":null,"Page":"https://example.org/werk/1"}`,
		"invented_town:two": `{"RemainingWidthM":null,"MaxWeightT":null,"SpeedLimitKmh":null,"Hours":null,"HoursTranslation":null,"From":"4","To":null,"Closed":null,"Explanation":null,"ExplanationTranslation":null,"Page":null}`,
	} {
		s, ok := got[id]
		b, err := json.Marshal(s.WorkFacts)
		if !ok || err != nil || string(b) != want {
			t.Errorf("%s listed %v: %s, want %s", id, ok, b, want)
		}
	}
	if s := got["invented_land:one"]; s.LanesTotal == nil || *s.LanesTotal != 2 || s.LanesClosed != nil {
		t.Errorf("lanes %v %v", s.LanesTotal, s.LanesClosed)
	}
}
