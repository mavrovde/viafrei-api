package roads_test

import (
	"fmt"
	"testing"
	"time"

	"github.com/mavrovde/viafrei-api/internal/domain/roads"
)

// TestTheTimelineWalksTodaysBerlinHours: the day runs from Berlin midnight
// to the next by the hour, 23 hours on the spring clock change, each named
// by its wall hour; an hour after now's is not reached, a reached hour with
// no row is not observed, and an hour lists at most ten jams.
func TestTheTimelineWalksTodaysBerlinHours(t *testing.T) {
	now := time.Date(2026, 3, 29, 1, 30, 0, 0, time.UTC) // 03:30 CEST, the day of the spring change
	start, end := roads.TimelineBounds(now)
	if !start.Equal(time.Date(2026, 3, 28, 23, 0, 0, 0, time.UTC)) || end.Sub(start) != 23*time.Hour {
		t.Fatalf("bounds %v %v", start, end)
	}
	titles, subs := make([]string, 12), make([]string, 12)
	for i := range titles {
		titles[i] = fmt.Sprintf("jam %d", i)
	}
	subs[0] = "Köln -> Frankfurt"
	rows := []roads.TimelineRow{
		{Start: start, Titles: titles, Subtitles: subs},
		{Start: start.Add(5 * time.Hour), Titles: []string{"later"}, Subtitles: []string{""}}, // after now: never shown
	}
	tl := roads.TimelineOf("A3", rows, now)
	if tl.Road != "A3" || tl.Day != "2026-03-29" || len(tl.Hours) != 23 {
		t.Fatalf("day %s %s %d", tl.Road, tl.Day, len(tl.Hours))
	}
	h0, h1, h2, h3 := tl.Hours[0], tl.Hours[1], tl.Hours[2], tl.Hours[3]
	if h0.Hour != 0 || !h0.Reached || !h0.Observed || h0.Jams != 12 || len(h0.Items) != roads.TimelineItemsMax ||
		h0.Items[0].Subtitle == nil || *h0.Items[0].Subtitle != "Köln -> Frankfurt" || h0.Items[1].Subtitle != nil {
		t.Errorf("first hour %+v", h0)
	}
	// 01:00 CET, then 03:00 CEST: the wall hour 2 does not exist that day
	if h1.Hour != 1 || !h1.Reached || h1.Observed || h1.Jams != 0 || len(h1.Items) != 0 || h2.Hour != 3 || !h2.Reached {
		t.Errorf("gap %+v %+v", h1, h2)
	}
	if h3.Hour != 4 || h3.Reached || tl.Hours[5].Observed {
		t.Errorf("later %+v %+v", h3, tl.Hours[5])
	}
	if !tl.Hours[22].Start.Equal(end.Add(-time.Hour)) || tl.Hours[22].Hour != 23 {
		t.Errorf("last %+v", tl.Hours[22])
	}
}
