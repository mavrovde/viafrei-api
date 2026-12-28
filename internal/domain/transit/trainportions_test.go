package transit

import (
	"slices"
	"testing"
	"time"
)

// The 04:08 night train to Wien stood five times under five numbers on the
// board of Nürnberg Hbf (#599): it is one departure, and the limit counts it
// once.
func TestATrainOfSeveralNumbersIsOneDeparture(t *testing.T) {
	from := time.Date(2026, 12, 28, 3, 0, 0, 0, time.UTC)
	p := func(s string) *string { return &s }
	dep := func(cat, number, platform, to string, min int) TrainDeparture {
		return TrainDeparture{Category: p(cat), Number: p(number), Line: p(cat + " " + number), Platform: p(platform), Destination: p(to),
			PlannedAt: from.Add(time.Duration(min) * time.Minute)}
	}
	late := dep("NJ", "497", "8", "Wien Hbf", 8)
	c := late.PlannedAt.Add(5 * time.Minute)
	late.ChangedAt = &c
	noPlatform := dep("NJ", "499", "8", "Wien Hbf", 8)
	noPlatform.Platform = nil
	b := TrainBoard{Departures: []TrainDeparture{
		dep("NJ", "2825", "8", "Wien Hbf", 8), dep("NJ", "2889", "8", "Wien Hbf", 8), dep("NJ", "40421", "8", "Wien Hbf", 8),
		dep("NJ", "491", "8", "Wien Hbf", 8), dep("NJ", "493", "8", "Wien Hbf", 8), dep("NJ", "493", "8", "Wien Hbf", 8),
		// other trains: another town, platform, category or time, a delay of its own, no stated platform
		dep("NJ", "421", "8", "Innsbruck Hbf", 8), dep("NJ", "495", "9", "Wien Hbf", 8), dep("ICE", "21", "8", "Wien Hbf", 8),
		dep("NJ", "401", "8", "Wien Hbf", 9), late, noPlatform,
	}}
	shown, cut := BoardWindow(b, from, 60, 50)
	var lines []string
	for _, d := range shown {
		lines = append(lines, *d.Line)
	}
	if want := []string{"NJ 491", "NJ 421", "NJ 495", "ICE 21", "NJ 499", "NJ 497", "NJ 401"}; !slices.Equal(lines, want) || cut != nil {
		t.Fatalf("the board lists %v (cut %v), want %v", lines, cut, want)
	}
	if want := []string{"NJ 493", "NJ 2825", "NJ 2889", "NJ 40421"}; !slices.Equal(shown[0].OtherNames, want) || *shown[0].Number != "491" {
		t.Errorf("the night train is %s with %v, want 491 with %v", *shown[0].Number, shown[0].OtherNames, want)
	}
	if shown[1].OtherNames != nil {
		t.Errorf("a train of one number has others: %v", shown[1].OtherNames)
	}
	if shown, cut = BoardWindow(b, from, 60, 2); len(shown) != 2 || *shown[1].Line != "NJ 421" || cut == nil || cut.More != 5 {
		t.Errorf("two of the board: %d, %+v", len(shown), cut)
	}
}
