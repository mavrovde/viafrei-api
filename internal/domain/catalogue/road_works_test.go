package catalogue_test

import (
	"slices"
	"testing"
	"time"

	"github.com/mavrovde/viafrei-api/internal/domain/catalogue"
)

// workRow is a roadwork at lat, lon with its words and start.
func workRow(id string, lat, lon float64, detail string, start time.Time) catalogue.RoadSituationRow {
	return catalogue.RoadSituationRow{Family: "works", PublicationID: id, WorkKind: "roadworks", DetailText: &detail, Lat: &lat, Lon: &lon, Start: &start}
}

func publications(rows []catalogue.RoadSituationRow) (out []string) {
	for _, r := range rows {
		out = append(out, r.PublicationID)
	}
	return out
}

// The roadworks stand among the readings in their order: open ones first, the
// latest start first, one without a start last; ties keep the readings' order.
func TestRoadWorksStandAmongTheReadings(t *testing.T) {
	day := func(d int) time.Time { return time.Date(2026, 12, d, 0, 0, 0, 0, time.UTC) }
	d4, d9 := day(4), day(9)
	readings := []catalogue.RoadSituationRow{{PublicationID: "z", Start: &d9}, {PublicationID: "a", Start: &d9}, {PublicationID: "none"}, {PublicationID: "over", Start: &d9, ClosedAt: &d9}}
	works := []catalogue.RoadSituationRow{workRow("w12", 54, 9, "a", day(12)), workRow("w9", 54, 9, "b", d9), workRow("w4", 54, 9, "c", d4), {Family: "works", PublicationID: "wnone"}}
	out, told := catalogue.WithRoadWorks(readings, works)
	if got, want := publications(out), []string{"w12", "z", "a", "w9", "w4", "none", "wnone", "over"}; !slices.Equal(got, want) || told != nil {
		t.Errorf("%v, want %v; told %v", got, want, told)
	}
}

// A roadwork a listed message tells is not listed again, and its source is
// named; one whose message is not listed stays.
func TestARoadWorkAMessageTellsIsListedOnce(t *testing.T) {
	at := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
	twice, alone := workRow("twice", 54, 9, "a", at), workRow("alone", 54, 9, "b", at)
	twice.Twin, alone.Twin = &catalogue.RoadTwin{Family: "traffic", PublicationID: "m"}, &catalogue.RoadTwin{Family: "other", PublicationID: "m"}
	out, told := catalogue.WithRoadWorks([]catalogue.RoadSituationRow{{Family: "traffic", PublicationID: "m", Start: &at}}, []catalogue.RoadSituationRow{twice, alone})
	if got := publications(out); !slices.Equal(got, []string{"m", "alone"}) || !slices.Equal(told, []string{"works"}) {
		t.Errorf("%v, told by a message %v", got, told)
	}
}

// Two rows of a source that say the same at one spot are one roadwork; any
// other word, date, effect or place keeps both.
func TestARoadWorkDrawnTwiceIsListedOnce(t *testing.T) {
	at := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
	later := at.Add(time.Hour)
	text := "x"
	for name, c := range map[string]struct {
		change func(*catalogue.RoadSituationRow)
		n      int
	}{
		"the same":           {func(*catalogue.RoadSituationRow) {}, 1},
		"100 m on":           {func(r *catalogue.RoadSituationRow) { *r.Lat += 0.0009 }, 1},
		"200 m north":        {func(r *catalogue.RoadSituationRow) { *r.Lat += 0.0018 }, 2},
		"200 m east":         {func(r *catalogue.RoadSituationRow) { *r.Lon += 0.0031 }, 2},
		"no latitude":        {func(r *catalogue.RoadSituationRow) { r.Lat = nil }, 2},
		"no longitude":       {func(r *catalogue.RoadSituationRow) { r.Lon = nil }, 2},
		"another source":     {func(r *catalogue.RoadSituationRow) { r.Family = text }, 2},
		"another kind":       {func(r *catalogue.RoadSituationRow) { r.WorkKind = text }, 2},
		"a closure":          {func(r *catalogue.RoadSituationRow) { r.Closes = true }, 2},
		"a place":            {func(r *catalogue.RoadSituationRow) { r.PlaceText = &text }, 2},
		"other words":        {func(r *catalogue.RoadSituationRow) { r.DetailText = &text }, 2},
		"another start":      {func(r *catalogue.RoadSituationRow) { r.Start = &later }, 2},
		"an end of one only": {func(r *catalogue.RoadSituationRow) { r.End = &later }, 2},
	} {
		second := workRow("b", 54, 9, "a", at)
		c.change(&second)
		if out, _ := catalogue.WithRoadWorks(nil, []catalogue.RoadSituationRow{workRow("a", 54, 9, "a", at), second}); len(out) != c.n {
			t.Errorf("%s: %v listed, want %d", name, publications(out), c.n)
		}
	}
}
