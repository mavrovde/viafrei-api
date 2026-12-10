package vg250_test

import (
	"testing"

	"github.com/mavrovde/viafrei-api/internal/domain/vg250"
)

// FuzzParsePath (TEST-006, TST-016): an SVG path of the generated asset is
// read by ParsePath, as the platform's parsePath: any string reads without
// a crash, every run holding a point (a lone point is cut away by Runs).
func FuzzParsePath(f *testing.F) {
	for _, s := range []string{"M0 0L1 1", "M1,2 3,4M5 6L7 8", "", "L1 1", "M1e400 0L0 0", "M-1.5-2.5L.5.5"} {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, d string) {
		for _, run := range vg250.ParsePath(d) {
			if len(run) == 0 {
				t.Fatalf("%q: an empty run", d)
			}
		}
	})
}
