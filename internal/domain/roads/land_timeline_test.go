package roads_test

import (
	"testing"
	"time"

	"github.com/mavrovde/viafrei-api/internal/domain/roads"
)

// A Land's day: every swept hour observed, a repeated swept hour once, with
// the jams placed in the Land in the ledger's order; another Land's, an
// unplaced one and one of an hour not swept are not listed.
func TestALandsTimelineListsTheJamsPlacedInIt(t *testing.T) {
	now := time.Date(2026, 3, 29, 1, 30, 0, 0, time.UTC) // 03:30 Berlin, the day of 23 hours
	h0, h2, h1 := time.Date(2026, 3, 28, 23, 0, 0, 0, time.UTC), time.Date(2026, 3, 29, 1, 0, 0, 0, time.UTC), time.Date(2026, 3, 29, 0, 0, 0, 0, time.UTC)
	read := roads.LandJamHours{
		Swept: []time.Time{h0, h2, h2},
		Jams: []roads.LandJam{
			{Start: h0, Road: "A9", Title: "A9 | Nord", Subtitle: "Nord", Land: "16"},
			{Start: h2, Road: "A71", Title: "A71 | weit"},
			{Start: h2, Road: "A9", Title: "A9 | Nord", Subtitle: "Nord", Land: "16"},
			{Start: h2, Road: "A9", Title: "A9 | Süd", Land: "16"},
			{Start: h2, Road: "A8", Title: "A8 | Bayern", Land: "09"},
			{Start: h1, Road: "A9", Title: "A9 | ungesehen", Land: "16"},
		},
	}
	tl := roads.LandTimelineOf("16", read, now)
	if tl.Road != "16" || tl.Day != "2026-03-29" || len(tl.Hours) != 23 {
		t.Fatalf("day %s %s %d hours", tl.Road, tl.Day, len(tl.Hours))
	}
	if h := tl.Hours[0]; !h.Observed || h.Jams != 1 || h.Items[0].Headline != "A9 | Nord" || *h.Items[0].Subtitle != "Nord" {
		t.Fatalf("00:00 %+v", h)
	}
	if h := tl.Hours[1]; h.Observed || h.Jams != 0 {
		t.Fatalf("01:00 was not swept: %+v", h)
	}
	if h := tl.Hours[2]; h.Hour != 3 || !h.Observed || h.Jams != 2 || h.Items[0].Headline != "A9 | Nord" || h.Items[1].Headline != "A9 | Süd" || h.Items[1].Subtitle != nil {
		t.Fatalf("03:00 %+v", h)
	}
	if h := roads.LandTimelineOf("09", read, now).Hours[2]; h.Jams != 1 || h.Items[0].Headline != "A8 | Bayern" {
		t.Fatalf("Bayern 03:00 %+v", h)
	}
	if h := roads.LandTimelineOf("05", read, now).Hours[0]; !h.Observed || h.Jams != 0 {
		t.Fatalf("a swept hour with none of the Land's jams is observed and quiet: %+v", h)
	}
}
