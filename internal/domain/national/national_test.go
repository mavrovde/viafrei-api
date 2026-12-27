package national

import (
	"slices"
	"testing"
)

func TestFamiliesAreListedOnceInOrder(t *testing.T) {
	got := Families([]Row{{Family: "b"}, {Family: "a"}, {Family: "b"}})
	if !slices.Equal(got, []string{"b", "a"}) {
		t.Fatal(got)
	}
	if Families(nil) != nil {
		t.Fatal("no rows, no families")
	}
}

// A figure's lists are credited beside the source of its state, each once
// and only where it may be read.
func TestTheListsAFigureWasCountedFromAreCredited(t *testing.T) {
	rows := []Row{{Family: "faults", Lists: []string{"units", "held", "stations"}}, {Family: "units", Lists: []string{"units"}}}
	got := Credits(rows, func(f string) bool { return f != "held" })
	if !slices.Equal(got, []string{"faults", "units", "stations"}) {
		t.Fatal(got)
	}
}
