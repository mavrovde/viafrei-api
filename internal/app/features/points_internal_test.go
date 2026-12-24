package features

import (
	"slices"
	"testing"

	"github.com/mavrovde/viafrei-api/internal/domain/geo"
	"github.com/mavrovde/viafrei-api/internal/domain/now"
	"github.com/mavrovde/viafrei-api/internal/domain/roads"
	"github.com/mavrovde/viafrei-api/internal/domain/transit"
	"github.com/mavrovde/viafrei-api/internal/domain/translation"
)

// TestATextIsQueuedWithItsPoint (#551 B): whatever answer shows a text, the
// fill is told the text's own point, near which it looks up the names in it.
func TestATextIsQueuedWithItsPoint(t *testing.T) {
	relays(t)
	const words = "Hang abgerutscht"
	lat, lon := 53.55, 9.96
	at := geo.Point{Lat: lat, Lon: lon}
	var r *translation.Result
	lift := []transit.Facility{{Family: "permits", Position: text(words)}}
	for name, texts := range map[string][]freeText{
		"an alert":      {alertText(text(words), []string{"permits"}, "Dom", &at, &r)},
		"a lift":        liftTexts(lift, &at),
		"road context":  {contextText("pedestrian_zone_access", []string{"permits"}, text(words), &at, &r)},
		"a lorry sign":  lorryTexts("permits", nil, nil, text(words), nil, nil, &at, &roads.LorryTexts{}),
		"a road status": roadStatusTexts(english(), &roads.RoadStatusAnswer{Items: []roads.RoadStatusItem{{Family: "permits", Title: text(words), Lat: &lat, Lon: &lon}}}),
		"a plan":        planTexts(english(), &roads.MotorwayPlans{Plans: []roads.Plan{{Family: "permits", Title: text(words), At: &roads.LatLon{Lat: lat, Lon: lon}}}}),
		"a bridge":      bridgeTexts(&roads.Bridges{Items: []roads.Bridge{{Family: "permits", Text: words, At: &at}}}),
		"a report":      nowTexts([]NowTile{{Reports: &now.ReportsFigures{Items: []now.Report{{Family: "permits", What: text(words), Lat: &lat, Lon: &lon}}}}}),
		"a jam":         nowTexts([]NowTile{{Jams: &now.JamsFigures{Longest: []now.JamShown{{Line: now.JamLine{Family: "permits", Text: text(words), Lat: lat, Lon: lon}}}}}}),
	} {
		f := &fillFake{}
		translating(&cacheFake{}, f).translateTexts(english(), nil, texts)
		if len(f.jobs) != 1 || f.jobs[0].At == nil || *f.jobs[0].At != translation.Point(at) {
			t.Errorf("%s: %+v", name, f.jobs)
		}
	}
	f := &fillFake{}
	s := translating(&cacheFake{}, f)
	s.translateAlong(english(), &roads.Messages{Items: []roads.AlongMessage{{Family: "permits", Detail: text(words), At: &at}}, Detours: []roads.Detour{{Family: "permits", Title: words + " hier", At: &at}}}, nil)
	s.translateSituations(english(), []roads.Situation{{ID: "message:permits:1", Family: "permits", Description: text(words + " da"), Location: &at}}, "")
	if _, _, err := s.CardTexts(english(), []CardText{{Text: words + " dort", By: []string{"permits"}, At: &at}, {Text: words + " oben", By: []string{"permits"}, Lift: true, At: &at}}); err != nil {
		t.Fatal(err)
	}
	if len(f.jobs) != 5 || slices.ContainsFunc(f.jobs, func(j translation.Job) bool { return j.At == nil || *j.At != translation.Point(at) }) {
		t.Errorf("%+v", f.jobs)
	}
	if pointAt(&lat, nil) != nil || pointAt(nil, &lon) != nil {
		t.Error("half a point is none")
	}
}
