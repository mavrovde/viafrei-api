package streets_test

import (
	"slices"
	"testing"

	"github.com/mavrovde/viafrei-api/internal/domain/streets"
)

// The band follows the frame's larger side, as the platform's streetBand.
func TestTheBandFollowsTheFramesLargerSide(t *testing.T) {
	for side, want := range map[float64]string{11.5: "place", 20: "place", 20.1: "radius", 80: "radius", 81: "stretch", 250: "stretch", 251: "road", 900: "road"} {
		if got := streets.BandOf(streets.Frame{W: side, H: 1}).Name; got != want {
			t.Errorf("%v wide: %s", side, got)
		}
		if got := streets.BandOf(streets.Frame{W: 1, H: side}).Name; got != want {
			t.Errorf("%v high: %s", side, got)
		}
	}
	if c := streets.BandOf(streets.Frame{W: 10, H: 10}).Classes; !slices.Equal(c, []int{2, 3, 4, 5, 6}) {
		t.Errorf("place classes %v", c)
	}
}

// The envelope is the platform's streetsParams: the frame in EPSG:25832
// metres from the VG2500 origin, y running south.
func TestTheEnvelopeIsTheFrameInMetres(t *testing.T) {
	w, s, e, n, tol, oe, on := streets.Frame{X: 100, Y: 200, W: 12, H: 8}.Envelope()
	if w != 380_000 || e != 392_000 || n != 5_910_000 || s != 5_902_000 || tol != 30 || oe != -280 || on != -6110 {
		t.Errorf("%v %v %v %v %v %v %v", w, s, e, n, tol, oe, on)
	}
}

// Drawable: by class, the empty dropped, ended at the first class over the
// cap.
func TestDrawableEndsAtTheFirstClassOverTheCap(t *testing.T) {
	d := func(s string) *string { return &s }
	got := streets.Drawable([]streets.Class{
		{Class: 4, D: d("M3"), Bytes: 2}, {Class: 2, D: d("M1"), Bytes: 2}, {Class: 3, D: d(""), Bytes: 0},
		{Class: 5, D: nil, Bytes: 200_000}, {Class: 6, D: d("M6"), Bytes: 2},
	})
	var cls []int
	for _, c := range got {
		cls = append(cls, c.Class)
	}
	if !slices.Equal(cls, []int{2, 4}) {
		t.Errorf("drawn %v", cls)
	}
	// a class of no ways (no path, no bytes) does not end the list
	if got := streets.Drawable([]streets.Class{{Class: 2}, {Class: 3, D: d("M"), Bytes: 1}}); len(got) != 1 || got[0].Class != 3 {
		t.Errorf("empty class %v", got)
	}
	if got := streets.Drawable(nil); got == nil || len(got) != 0 {
		t.Errorf("none %v", got)
	}
}
