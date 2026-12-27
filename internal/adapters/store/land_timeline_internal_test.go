package store

import (
	"context"
	"errors"
	"testing"
	"time"
)

// A keep that arrives after another read moved the places to the next day
// is dropped: the next day holds none of the day before's places.
func TestAKeepOfADayPastIsDropped(t *testing.T) {
	var p jamPlaces
	d1 := time.Date(2026, 3, 28, 23, 0, 0, 0, time.UTC)
	d2 := d1.Add(24 * time.Hour)
	k := jamKey{"A9", "A9 | Stau", ""}
	p.known(d1)
	p.known(d2)
	p.keep(d1, map[jamKey]string{k: "09"})
	if got, ok := p.known(d2)[k]; ok {
		t.Fatalf("the next day holds the day before's place %q", got)
	}
	p.keep(d2, map[jamKey]string{k: "16"})
	if got := p.known(d2)[k]; got != "16" {
		t.Fatalf("the day's own place %q", got)
	}
}

// One read places at a time: a second waits until the first is done, and
// gives up when its own time ends first.
func TestOneReadPlacesJamsAtATime(t *testing.T) {
	var p jamPlaces
	done, err := p.place(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Millisecond)
	defer cancel()
	if _, err := p.place(ctx); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("a second placing read while the first places: %v", err)
	}
	done()
	again, err := p.place(context.Background())
	if err != nil {
		t.Fatalf("after the first is done: %v", err)
	}
	again()
}

// A read whose time ends while it waits for its turn to place jams ends with
// that error.
func TestPlacingJamsEndsWithTheTimeOfItsRead(t *testing.T) {
	var s Store
	done, err := s.jamPlaces.place(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	defer done()
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if got, err := s.placedJams(ctx, time.Time{}, nil, 0); got != nil || !errors.Is(err, context.Canceled) {
		t.Fatalf("%v, %v", got, err)
	}
}
