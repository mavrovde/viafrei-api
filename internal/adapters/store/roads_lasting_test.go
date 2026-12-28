package store

import (
	"bytes"
	"errors"
	"fmt"
	"log/slog"
	"math"
	"strings"
	"testing"
	"time"

	"github.com/mavrovde/viafrei-api/internal/domain/catalogue"
)

// The lasting roads are kept at their own cadence and never dropped as
// idle, each read under their own bound; no keeper without WithKeeper or
// with a cadence of 0.
func TestTheLastingRoadsAreKeptAtTheirOwnCadence(t *testing.T) {
	if s := (&Store{}).WithRoadsKeeper(24*time.Hour, 72*time.Hour, 30*time.Second, 90); s.lastingKept != nil {
		t.Fatal("a store without a keeper keeps the lasting roads")
	}
	s := (&Store{nowFn: time.Now}).WithKeeper(time.Minute, 5*time.Minute, 10*time.Minute, 8*time.Second, 2)
	if s.WithRoadsKeeper(0, time.Hour, time.Minute, 90); s.lastingKept != nil {
		t.Fatal("a cadence of 0 keeps the lasting roads")
	}
	for _, c := range []struct{ stale, want time.Duration }{{72 * time.Hour, 72 * time.Hour}, {time.Hour, 24 * time.Hour}} {
		set := s.WithRoadsKeeper(24*time.Hour, c.stale, 30*time.Second, 90).lastingKept.set
		if set.refreshAt != 24*time.Hour || set.staleFor != c.want || set.idle != math.MaxInt64 || set.timeout != 30*time.Second || set.slots != s.nowKept.set.slots {
			t.Errorf("stale for %v: %+v", c.stale, set)
		}
	}
	if set := s.nowKept.set; set.refreshAt != time.Minute || set.timeout != 8*time.Second {
		t.Errorf("another keeper's cadence moved: %+v", set)
	}
}

// A read that succeeds and misses more of the held roads than the setting
// allows keeps the held ones and logs an error that says what to do; one that
// misses fewer, that failed, or that has nothing to replace is kept as read,
// and so is one of other families, with an error naming those that left. The
// first read logs its number of roads.
func TestAShorterReadDoesNotReplaceTheLastingRoads(t *testing.T) {
	part := func(families string, n int) lastingPart {
		p := lastingPart{families: families}
		for i := range n {
			p.roads = append(p.roads, catalogue.LastingRoad{Slug: fmt.Sprintf("b%d", i+1)})
		}
		return p
	}
	for _, c := range []struct {
		name        string
		held, read  lastingPart
		least, want int
		err         error
		logged      string
	}{
		{"nine tenths", part("a", 10), part("a", 9), 90, 9, nil, ""},
		{"fewer", part("a", 10), part("a", 8), 90, 10, nil, "restart or lower db.kept_roads_least_percent"},
		{"none", part("a", 10), part("a", 0), 90, 10, nil, "read=0 held=10 lost=10"},
		{"none, taken by the setting", part("a", 10), part("a", 0), 0, 0, nil, ""},
		{"other families", part("a,b,c", 10), part("b", 1), 90, 1, nil, "lost=9 least_percent=90 families_left=\"[a c]\""},
		{"other families, enough roads", part("a,b", 10), part("b", 9), 90, 9, nil, ""},
		{"a failed read", part("a", 10), part("a", 0), 90, 0, errors.New("boom"), ""},
	} {
		var log bytes.Buffer
		s := (&Store{nowFn: time.Now, log: slog.New(slog.NewTextHandler(&log, nil))}).WithKeeper(time.Minute, 5*time.Minute, 10*time.Minute, 8*time.Second, 2).
			WithRoadsKeeper(24*time.Hour, 72*time.Hour, 30*time.Second, c.least)
		if got := s.lastingRead("B", c.read, nil); len(got.roads) != len(c.read.roads) || !strings.Contains(log.String(), fmt.Sprintf("level=INFO msg=\"kept: lasting roads read for the first time since the start\" key=B read=%d\n", len(c.read.roads))) {
			t.Errorf("%s: the first read keeps %d, log %q", c.name, len(got.roads), log.String())
		}
		log.Reset()
		s.lastingKept.entries["B"] = &keptEntry[keptValue[lastingPart]]{has: true, value: keptValue[lastingPart]{v: c.held}}
		if got := s.lastingRead("B", c.read, c.err); len(got.roads) != c.want || strings.Contains(log.String(), "level=ERROR") != (c.logged != "") || !strings.Contains(log.String(), c.logged) {
			t.Errorf("%s: %d roads, want %d, log %q", c.name, len(got.roads), c.want, log.String())
		}
	}
}
