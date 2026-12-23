package store

import (
	"reflect"
	"testing"
	"time"

	"github.com/mavrovde/viafrei-api/internal/domain/answers"
	"github.com/mavrovde/viafrei-api/internal/domain/roads"
	"github.com/mavrovde/viafrei-api/internal/testkit/answerseed"
)

// TestARoadStatusCutKeepsEachClassUpToTheLimit: the cut numbers the rows of
// each class in the answer's order as the statements do (closed or not;
// a planned row's class null when SQL's would be) and keeps the last
// checks of the sources of the rows it keeps.
func TestARoadStatusCutKeepsEachClassUpToTheLimit(t *testing.T) {
	was := answers.Use(answerseed.Set())
	t.Cleanup(func() { answers.Use(was) })
	now := time.Date(2026, 12, 17, 10, 0, 0, 0, time.UTC)
	yes, no, blocked, later := true, false, "true", now.Add(time.Hour)
	live := []roads.RoadStatusLiveRow{
		{ID: "w1", Kind: "roadworks"}, {ID: "c1", Kind: "closure"}, {ID: "w2", Kind: "roadworks"}, {ID: "b1", Kind: "roadworks", Blocked: &blocked},
	}
	planned := []roads.RoadStatusPlannedRow{
		{Family: "a", TypeCloses: &yes, ClosesText: &no},                // closes
		{Family: "b", TypeCloses: &no, ClosesText: &no},                 // in force, not closing
		{Family: "c", TypeCloses: &no, ClosesText: nil},                 // null
		{Family: "d", TypeCloses: &yes, Start: &later},                  // not begun: false
		{Family: "roadworks_akd", TypeCloses: &yes, ClosesText: &yes},   // plans only: false
		{Family: "e", TypeCloses: &yes, Windowed: &yes, WindowNow: &no}, // out of its windows: false
		{Family: "f", ClosesText: &yes},                                 // closes by text
		{Family: "g"},                                                   // null
	}
	r := roads.RoadStatusRead{Live: live, Planned: planned, Checked: map[string]time.Time{"a": now, "b": now, "c": now, "d": now, "z": now}}
	got := cutRoadStatus(r, 1, now)
	ids := func(rows []roads.RoadStatusLiveRow) (out []string) {
		for _, v := range rows {
			out = append(out, v.ID)
		}
		return out
	}
	fams := func(rows []roads.RoadStatusPlannedRow) (out []string) {
		for _, v := range rows {
			out = append(out, v.Family)
		}
		return out
	}
	if g := ids(got.Live); !reflect.DeepEqual(g, []string{"w1", "c1"}) {
		t.Errorf("live cut to %v", g)
	}
	if g := fams(got.Planned); !reflect.DeepEqual(g, []string{"a", "b", "c"}) {
		t.Errorf("planned cut to %v", g)
	}
	if !reflect.DeepEqual(got.Checked, map[string]time.Time{"a": now, "b": now, "c": now}) {
		t.Errorf("checked %v", got.Checked)
	}
	if g := fams(cutRoadStatus(roads.RoadStatusRead{Planned: planned}, 3, now).Planned); !reflect.DeepEqual(g, []string{"a", "b", "c", "d", "roadworks_akd", "f", "g"}) {
		t.Errorf("planned cut at 3 to %v", g)
	}
	if e := cutRoadStatus(roads.RoadStatusRead{}, 1, now); e.Live != nil || e.Planned != nil || e.Checked != nil {
		t.Errorf("an empty read cut to %+v", e)
	}
}
