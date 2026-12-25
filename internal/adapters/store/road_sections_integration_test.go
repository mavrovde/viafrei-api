//go:build integration

package store_test

import (
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/mavrovde/viafrei-api/internal/domain/answers"
	"github.com/mavrovde/viafrei-api/internal/domain/geo"
	"github.com/mavrovde/viafrei-api/internal/domain/roads"
	"github.com/mavrovde/viafrei-api/internal/testkit/answerseed"
	"github.com/mavrovde/viafrei-api/internal/testkit/req"
)

// TestAWorkOfSeveralSectionsIsToldOnce: a publisher that draws one work in
// several rows of the same words (each stretch, and each direction of it) is
// answered with one situation, the gravest and nearest row, and every row
// beside it with its own times, length, lanes, place and parties. The same
// words farther off, of another publisher, on another road, or naming neither
// a road nor a place stay works of their own.
func TestAWorkOfSeveralSectionsIsToldOnce(t *testing.T) {
	req.Covers(t, "FR-ROAD-006")
	before := answers.Use(answerseed.Set(
		answers.Registered{Source: "invented_land", Answers: []byte(`{"works": {"length_m": "Laenge", "lanes_total": "Spuren", "lanes_closed": "Gesperrt", "remaining_width_m": "Breite"}, "parties": {"responsible": "Amt"}}`)},
		answers.Registered{Source: "invented_town", Answers: []byte(`{}`)}))
	t.Cleanup(func() { answers.Use(before) })
	var rows []string
	for _, f := range []string{"invented_land", "invented_town"} {
		rows = append(rows, `insert into vf_seed.source (source_ref, domain, licence_code, attribution_text, terms_url, use_classes, freshness_target_s, stale_after_s, register_version)
			values ('`+f+`', 'roads', 'CC BY 4.0', 'Synthetic works of `+f+`.', 'https://example.org/`+f+`', '{consumer,non_commercial,commercial}', 900, 2700, current_date)`)
	}
	const tomorrow = `now() + interval '1 day'`
	const older = `now() - interval '9 days'`
	for _, w := range []struct {
		source, id, road, place string
		lon0, lon1              float64
		closed                  bool
		from, props             string
	}{
		// one work: two stretches that touch, each drawn in both directions
		{"invented_land", "a1", "L96", "Musterdorf, 700 m", 9.200, 9.210, true, older, `{"Laenge": 700, "Spuren": 1, "Gesperrt": 1, "Amt": "DB Regio AG"}`},
		{"invented_land", "a2", "L96", "Musterdorf, 700 m", 9.210, 9.200, true, older, `{"Laenge": 700, "Spuren": 1, "Gesperrt": 1}`},
		{"invented_land", "b1", "L96", "Musterdorf, 280 m", 9.210, 9.214, false, yesterday, `{"Laenge": 280, "Spuren": 1, "Gesperrt": 0, "Breite": 3}`},
		// the same point and words, still to come: the smaller id must not stand for the work in force
		{"invented_land", "a0", "L96", "Musterdorf, 700 m", 9.200, 9.210, true, tomorrow, `{"Laenge": 700, "Spuren": 1, "Gesperrt": 1}`},
		// the same words 1.4 km on, on another road, and of another publisher
		{"invented_land", "far", "L96", "Musterdorf, 100 m", 9.234, 9.235, false, older, `{}`},
		{"invented_land", "road", "L97", "Musterdorf, 700 m", 9.200, 9.210, false, older, `{}`},
		{"invented_town", "other", "L96", "Musterdorf, 700 m", 9.200, 9.210, false, older, `{}`},
		// no road: one place is one work, no place is none
		{"invented_town", "p1", "", "Ahornweg", 9.200, 9.201, false, older, `{}`},
		{"invented_town", "p2", "", "Ahornweg", 9.201, 9.202, false, older, `{}`},
		{"invented_town", "n1", "", "", 9.200, 9.201, false, older, `{}`},
		{"invented_town", "n2", "", "", 9.201, 9.202, false, older, `{}`},
	} {
		line := fmt.Sprintf("st_setsrid(st_makeline(st_makepoint(%g, 51.2), st_makepoint(%g, 51.2)), 4326)", w.lon0, w.lon1)
		rows = append(rows, fmt.Sprintf(`insert into opendata_roadworks (source_feed, source_publisher, site_id, kind, title, detail_text, road_number, place_text, closure, props, geom, anchor, content_hash, first_seen_at, last_seen_at, starts_at, ends_at)
			values ('%s', 'Synthetic', '%s', 'roadworks', 'Leitungsarbeiten', 'Leitungsarbeiten im Ort', nullif('%s', ''), nullif('%s', ''), %v, '%s', %s, st_centroid(%s), md5('%s'), %s, now(), %s, %s)`,
			w.source, w.id, w.road, w.place, w.closed, w.props, line, line, w.id, older, w.from, nextWeek))
	}
	st, _ := private(t, rows...)
	svc, k := domainService(t, st)
	at := geo.Point{Lat: 51.2, Lon: 9.2}
	answer := func(apart, limit int, ahead ...time.Duration) (map[string]roads.Situation, bool, int) {
		t.Helper()
		f := roads.Filter{MinSeverity: roads.SeverityInfo}
		if len(ahead) > 0 {
			f.Until = time.Now().Add(ahead[0])
		}
		c, err := svc.RoadConditions(bounded(t), k, roads.AreaQuery{At: at, RadiusM: 3000, SectionsM: apart, Filter: f, Limit: limit})
		if err != nil {
			t.Fatal(err)
		}
		got := map[string]roads.Situation{}
		for _, s := range c.Items {
			if strings.Contains(s.ID, "invented_") {
				got[s.ID[strings.LastIndex(s.ID, ":")+1:]] = s
			}
		}
		return got, c.HasMore, c.Counts["invented_land"]
	}
	ids := func(got map[string]roads.Situation) []string {
		var out []string
		for id := range got {
			out = append(out, id)
		}
		slices.Sort(out)
		return out
	}
	got, _, counted := answer(100, 50)
	if want := []string{"a1", "far", "n1", "n2", "other", "p1", "road"}; !slices.Equal(ids(got), want) || counted != 3 {
		t.Fatalf("listed %v, want %v; %d counted of the first publisher, want 3", ids(got), want, counted)
	}
	for id, s := range got {
		if n := map[string]int{"a1": 3, "p1": 2}[id]; len(s.Sections) != n {
			t.Errorf("%s: %d sections, want %d", id, len(s.Sections), n)
		}
	}
	work := got["a1"]
	if work.Kind != roads.KindClosure || len(work.Works) != 1 || work.LanesClosed == nil || *work.LanesClosed != 1 {
		t.Errorf("the work %+v", work)
	}
	var told []string
	for _, s := range work.Sections {
		width := "-"
		if s.WorkFacts != nil && s.WorkFacts.RemainingWidthM != nil {
			width = fmt.Sprint(*s.WorkFacts.RemainingWidthM)
		}
		told = append(told, fmt.Sprintf("%s %s %s %dm %d/%d %s old=%v", s.OriginKey, s.Kind, *s.PlaceText, *s.LengthM, *s.LanesClosed, *s.LanesTotal, width, s.From.Before(work.Sections[2].From)))
	}
	if want := []string{"a1 closure Musterdorf, 700 m 700m 1/1 - old=true", "a2 closure Musterdorf, 700 m 700m 1/1 - old=true", "b1 roadworks Musterdorf, 280 m 280m 0/1 3 old=false"}; !slices.Equal(told, want) {
		t.Errorf("sections %q, want %q", told, want)
	}
	// The page is of works, not of rows: three works, and more behind them.
	if page, more, _ := answer(100, 3); len(page) != 3 || !more {
		t.Errorf("a page of 3: %v, more %v", ids(page), more)
	}
	// With days ahead, the row still to come is a work of its own and the one
	// in force stands as before.
	if ahead, _, n := answer(100, 50, 7*24*time.Hour); len(ahead["a1"].Sections) != 3 || !ahead["a1"].From.Before(time.Now()) || ahead["a0"].ID == "" || ahead["a0"].Sections != nil || n != 4 {
		t.Errorf("days ahead: %v, %d counted", ids(ahead), n)
	}
	if n := len(work.Sections[0].Works); n != 1 || work.Sections[1].Works != nil {
		t.Errorf("the parties of each section: %+v, %+v", work.Sections[0].Works, work.Sections[1].Works)
	}
	// Switched off, every row is listed as before.
	if got, _, counted = answer(0, 50); len(got) != 10 || counted != 5 || got["a1"].Sections != nil {
		t.Errorf("off: %v, %d counted, sections %v", ids(got), counted, got["a1"].Sections)
	}
}
