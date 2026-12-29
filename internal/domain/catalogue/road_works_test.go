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
	out, told := catalogue.WithRoadWorks(readings, works, d9)
	if got, want := publications(out), []string{"w12", "z", "a", "w9", "w4", "none", "wnone", "over"}; !slices.Equal(got, want) || told != nil {
		t.Errorf("%v, want %v; told %v", got, want, told)
	}
}

// A roadwork a listed message tells is not listed again, and its source is
// named: only when the message is the work's twin, stands in the group the work
// would and is not the milder of the two. An open closure never disappears
// behind a message that is over, stale or silent of it.
func TestARoadWorkAMessageTellsIsListedOnce(t *testing.T) {
	at := time.Date(2026, 12, 9, 0, 0, 0, 0, time.UTC)
	begun, over := at.Add(-48*time.Hour), at.Add(-24*time.Hour)
	for name, c := range map[string]struct {
		message func(*catalogue.RoadSituationRow)
		work    func(*catalogue.RoadSituationRow)
		once    bool
	}{
		"the same, both in force":        {nil, nil, true},
		"both say closed":                {func(m *catalogue.RoadSituationRow) { m.Closes = true }, func(w *catalogue.RoadSituationRow) { w.Closes = true }, true},
		"the message alone says closed":  {func(m *catalogue.RoadSituationRow) { m.Closes = true }, nil, true},
		"both announced":                 {func(m *catalogue.RoadSituationRow) { m.InForce = false }, func(w *catalogue.RoadSituationRow) { w.InForce = false }, true},
		"the message is over":            {func(m *catalogue.RoadSituationRow) { m.InForce, m.EndedAt = false, &over }, nil, false},
		"the message's source is stale":  {func(m *catalogue.RoadSituationRow) { m.Fresh = false }, nil, false},
		"the message is still to come":   {func(m *catalogue.RoadSituationRow) { m.InForce = false }, nil, false},
		"the work alone says closed":     {nil, func(w *catalogue.RoadSituationRow) { w.Closes = true }, false},
		"another source's message":       {func(m *catalogue.RoadSituationRow) { m.Family = "other" }, nil, false},
		"another message of the source":  {func(m *catalogue.RoadSituationRow) { m.PublicationID = "n" }, nil, false},
		"a work no message is found for": {nil, func(w *catalogue.RoadSituationRow) { w.Twin = nil }, false},
	} {
		m := catalogue.RoadSituationRow{Family: "traffic", PublicationID: "m", Start: &begun, InForce: true, Fresh: true}
		w := workRow("w", 54, 9, "a", begun)
		w.InForce, w.Fresh, w.Twin = true, true, &catalogue.RoadTwin{Family: "traffic", PublicationID: "m"}
		if c.message != nil {
			c.message(&m)
		}
		if c.work != nil {
			c.work(&w)
		}
		out, told := catalogue.WithRoadWorks([]catalogue.RoadSituationRow{m}, []catalogue.RoadSituationRow{w}, at)
		if once := len(out) == 1 && slices.Equal(told, []string{"works"}); once != c.once || (!once && (len(out) != 2 || told != nil)) {
			t.Errorf("%s: %v listed, told by a message %v; want once %t", name, publications(out), told, c.once)
		}
	}
}
