package roads

import (
	"slices"
	"testing"
	"time"

	"github.com/mavrovde/viafrei-api/internal/domain/ampel"
	"github.com/mavrovde/viafrei-api/internal/domain/geo"
)

// The cameras are named only while the camera list was checked within three
// of its cadences (a paused refresh keeps them), never without a cadence;
// each at the junction nearest it within reach.
func TestWebcamsOf(t *testing.T) {
	now := time.Date(2026, 12, 6, 12, 0, 0, 0, time.UTC)
	fresh, old := now.Add(-10*time.Minute), now.Add(-2*time.Hour)
	f := func(x float64) *float64 { return &x }
	rows := []WebcamRow{
		{Family: "cams", ID: "a", Label: "near", Location: geo.Point{Lat: 53.5, Lon: 10.0}, DistanceM: 5},
		{Family: "cams", ID: "b", Label: "far", Location: geo.Point{Lat: 48.0, Lon: 11.0}, DistanceM: 900},
	}
	exits := []Junction{{ID: "j1", Name: "Moorfleet", Lat: 53.51, Lon: 10.0}}
	for _, c := range []struct {
		name  string
		check *ampel.Confirmation
		rows  []WebcamRow
		want  string
	}{
		{"fresh", &ampel.Confirmation{At: &fresh, IntervalS: f(600)}, rows, OutcomeOK},
		{"none listed", &ampel.Confirmation{At: &fresh, IntervalS: f(600)}, nil, OutcomeEmpty},
		{"old", &ampel.Confirmation{At: &old, IntervalS: f(600)}, rows, OutcomeUnavailable},
		{"old but paused", &ampel.Confirmation{At: &old, IntervalS: f(600), Paused: true}, rows, OutcomeOK},
		{"no cadence", &ampel.Confirmation{At: &fresh}, rows, OutcomeUnavailable},
		{"zero cadence", &ampel.Confirmation{At: &fresh, IntervalS: f(0)}, rows, OutcomeUnavailable},
		{"never checked", &ampel.Confirmation{IntervalS: f(600)}, rows, OutcomeUnavailable},
		{"no ledger", nil, rows, OutcomeUnavailable},
	} {
		w := WebcamsOf(WebcamsRead{Rows: append(slices.Clone(c.rows), WebcamRow{Family: "unchecked", ID: "u"}),
			Checks: map[string]*ampel.Confirmation{"cams": c.check, "unchecked": nil}, Exits: exits}, now)
		if w.Outcome != c.want || w.Items == nil {
			t.Errorf("%s: %+v", c.name, w)
			continue
		}
		if c.want == OutcomeUnavailable && (len(w.Items) != 0 || w.CheckedAt != nil) {
			t.Errorf("%s: names cameras %+v", c.name, w)
		}
		if c.want == OutcomeOK && (len(w.Items) != 2 || w.Items[0].Junction == nil || w.Items[0].Junction.Name != "Moorfleet" || w.Items[1].Junction != nil || w.CheckedAt != c.check.At) {
			t.Errorf("%s: placed %+v", c.name, w.Items)
		}
	}
	// of two sources the one checked longest ago says when the list was checked
	older := now.Add(-20 * time.Minute)
	w := WebcamsOf(WebcamsRead{Rows: rows, Checks: map[string]*ampel.Confirmation{"cams": {At: &fresh, IntervalS: f(600)}, "more": {At: &older, IntervalS: f(600)}}}, now)
	if len(w.Items) != 2 || *w.CheckedAt != older || !slices.Equal(w.Families, []string{"cams", "more"}) {
		t.Errorf("two sources: %+v", w)
	}
}
