package store

import (
	"testing"
	"time"

	"github.com/mavrovde/viafrei-api/internal/domain/roads"
)

// A frame is kept once the hour after it has begun, never the frame of the
// hour now is in; every frame before the Berlin day of now is dropped when
// a frame is kept, all of them at the day's first hour.
func TestFrameCacheKeepsSettledFramesOfToday(t *testing.T) {
	berlin, err := time.LoadLocation("Europe/Berlin")
	if err != nil {
		t.Fatal(err)
	}
	at := func(d, h, m int) time.Time { return time.Date(2026, 12, d, h, m, 0, 0, berlin) }
	counts := map[string]roads.SituationCounts{"A1": {Jams: 1}}
	var c frameCache
	if _, ok := c.get("x"); ok {
		t.Fatal("an empty cache answered")
	}
	now := at(5, 3, 20)
	c.put("current", at(5, 3, 0), now, counts)
	c.put("next", at(5, 4, 0), now, counts)
	if _, ok := c.get("current"); ok {
		t.Error("the current hour's frame was kept")
	}
	if _, ok := c.get("next"); ok {
		t.Error("a frame to come was kept")
	}
	// Just before the current hour began: settled.
	c.put("settled", at(5, 3, 0).Add(-time.Nanosecond), now, counts)
	c.put("first", at(5, 0, 0), now, counts)
	if got, ok := c.get("settled"); !ok || got["A1"] != counts["A1"] {
		t.Errorf("settled: %v %v", got, ok)
	}
	// Yesterday's last hour, kept from yesterday's now, is dropped by today's
	// next put; today's first hour stays.
	c.put("yesterday", at(4, 23, 0), at(4, 23, 30).Add(time.Hour), counts)
	if _, ok := c.get("yesterday"); !ok {
		t.Fatal("yesterday's frame was not kept at its own day's end")
	}
	c.put("today", at(5, 1, 0), now, counts)
	if _, ok := c.get("yesterday"); ok {
		t.Error("yesterday's frame stayed")
	}
	if _, ok := c.get("first"); !ok {
		t.Error("today's first hour was dropped")
	}
	// At midnight exactly no hour is on offer: every frame is dropped but
	// the one put.
	c.put("late", at(5, 23, 0), at(6, 0, 0), counts)
	if _, ok := c.get("today"); ok {
		t.Error("a frame stayed with no hour on offer")
	}
	if _, ok := c.get("late"); !ok {
		t.Error("the frame put was dropped")
	}
}

// The live map's lines answer as long as the road shapes they are kept with.
func TestTheMapLinesAnswerAsLongAsTheRoadShapes(t *testing.T) {
	s := (&Store{nowFn: time.Now}).WithRoadSnapshot(time.Minute, time.Hour)
	if s.mapLines.staleFor != time.Hour || s.mapLines.staleFor != s.roads.staleFor {
		t.Errorf("lines answer %v, the shapes %v", s.mapLines.staleFor, s.roads.staleFor)
	}
}
