package httpapi

import (
	"testing"
	"time"

	"github.com/mavrovde/viafrei-api/internal/domain/roads"
	"github.com/mavrovde/viafrei-api/internal/testkit/req"
)

// TestRoadStatusBlock: the road status is carried member for member, every
// list a list, and no status is no block.
func TestRoadStatusBlock(t *testing.T) {
	req.Covers(t, "FR-ROAD-003")
	if roadStatusBlock(nil, nil) != nil {
		t.Fatal("nil")
	}
	// The store reads instants in the process's zone: every one is stated
	// in UTC whatever that zone is.
	berlin, err := time.LoadLocation("Europe/Berlin")
	if err != nil {
		t.Fatal(err)
	}
	at := time.Date(2026, 11, 25, 10, 0, 0, 0, time.UTC).In(berlin)
	via := "A92"
	a := &roads.RoadStatusAnswer{WindowEnd: at, Counts: roads.RoadStatusCounts{Closed: 1, Total: 2, CurrentFamilies: []string{"roadworks_bast"}},
		Items: []roads.RoadStatusItem{{Status: "closed", Term: "closure", Family: "autobahn", Road: "A9", ID: "x", Description: []string{"d"}, From: &at, DetourVia: &via,
			WindowStarts: []*time.Time{&at, nil}, ClosureFrom: &at}},
		Hidden: 1, HiddenClosed: 0, CanRaise: true,
		Answered: []roads.SourceAnswered{{Family: "autobahn", AsOf: &at}}, Strategies: []roads.Strategy{{Road: "A9", Family: "routing_bab", ID: "s#1", Kind: "detour", Via: &via, Since: &at}},
		StrategiesStale: []roads.SourceCheck{{Family: "routing_dvl_ni", CheckedAt: &at}}}
	b := roadStatusBlock(a, []string{"unread"})
	if !b.WindowEnd.Equal(at) || b.Counts.Closed != 1 || b.Counts.Total != 2 || b.Counts.CurrentFamilies[0] != "roadworks_bast" || b.Hidden != 1 || !b.CanRaise || !b.PlannedNoCoords {
		t.Errorf("%+v", b)
	}
	if i := b.Items[0]; i.ID != "x" || i.Status != "closed" || *i.DetourVia != via || !i.From.Equal(at) || len(i.Description) != 1 || i.WindowStarts == nil || i.WindowEnds == nil {
		t.Errorf("%+v", i)
	}
	if b.SourcesAnswered[0].Family != "autobahn" || len(b.MissingSources) != 1 || b.MissingSources[0] != "unread" || b.Guidance[0].Kind != "detour" || *b.Guidance[0].Via != via || b.GuidanceNotRead[0].Family != "routing_dvl_ni" {
		t.Errorf("%+v", b)
	}
	i := b.Items[0]
	for name, v := range map[string]*time.Time{"windowEnd": &b.WindowEnd, "from": i.From, "windowStart": i.WindowStarts[0], "closureFrom": i.ClosureFrom,
		"asOf": b.SourcesAnswered[0].AsOf, "since": b.Guidance[0].Since, "lastChecked": b.GuidanceNotRead[0].CheckedAt} {
		if v == nil || v.Location() != time.UTC || !v.Equal(at) {
			t.Errorf("%s %v is not the instant in UTC", name, v)
		}
	}
	if i.WindowStarts[1] != nil || i.To != nil {
		t.Errorf("an unstated instant: %v %v", i.WindowStarts[1], i.To)
	}
	if e := roadStatusBlock(&roads.RoadStatusAnswer{}, nil); e.Items == nil || e.SourcesAnswered == nil || e.Guidance == nil || e.MissingSources == nil || e.GuidanceNotRead == nil || e.Counts.CurrentFamilies == nil {
		t.Errorf("empty %+v", e)
	}
}
