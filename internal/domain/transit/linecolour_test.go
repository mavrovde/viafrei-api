package transit_test

import (
	"testing"

	"github.com/mavrovde/viafrei-api/internal/domain/transit"
)

func TestALineColourIsAnsweredAsHashAndSixUpperDigits(t *testing.T) {
	str := func(s string) *string { return &s }
	for raw, want := range map[string]string{"ff0000": "#FF0000", " 1A2b3C ": "#1A2B3C", "": "", "red": "", "#FF0000": "", "FF00": "", "FF00000": "", "GG0000": ""} {
		got := transit.LineColour(str(raw))
		if want == "" && got != nil || want != "" && (got == nil || *got != want) {
			t.Errorf("%q: %v, want %q", raw, got, want)
		}
	}
	if transit.LineColour(nil) != nil {
		t.Error("none is no colour")
	}
}

func TestAJourneyIsSplitIntoItsFeedAndTrip(t *testing.T) {
	for id, want := range map[string][2]string{"1:trip-1:20260330": {"1", "trip-1"}, "12:a:b:c:20260330": {"12", "a:b:c"}} {
		feed, trip, ok := transit.TripOfJourney(id)
		if !ok || feed != want[0] || trip != want[1] {
			t.Errorf("%s: %s %s %v", id, feed, trip, ok)
		}
	}
	for _, id := range []string{"", "1", "1:20260330", ":t:20260330", "1::20260330"} {
		if _, _, ok := transit.TripOfJourney(id); ok {
			t.Errorf("%q split", id)
		}
	}
}
