package store

import (
	"testing"

	"github.com/mavrovde/viafrei-api/internal/domain/transit"
)

// A question reads its boards' first calls alone, unless it names modes or
// its key may not read the Trip Updates; another figure's source is judged by
// the calls read.
func TestWhichBoardsAreReadWholeAtOnce(t *testing.T) {
	timetable, updates, region := transit.TimetableFamily, transit.TripUpdatesFamily, "region_siri"
	for _, c := range []struct {
		modes    []transit.Mode
		families []string
		want     bool
	}{
		{nil, []string{timetable, updates, region}, false},
		{nil, []string{timetable, updates}, false},
		{nil, []string{timetable, region}, true},
		{[]transit.Mode{"bus"}, []string{timetable, updates, region}, true},
	} {
		if got := wholeBoards(transit.StopBoardsQuery{Modes: c.modes}, c.families); got != c.want {
			t.Errorf("modes %v of %v: whole %v, want %v", c.modes, c.families, got, c.want)
		}
	}
}
