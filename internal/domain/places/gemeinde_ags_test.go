package places

import "testing"

func TestTheLandOfAnOfficialKeyIsItsTwoDigitPrefix(t *testing.T) {
	l, ok := LandOf("11000000")
	if !ok || l.AGS != "11" || l.Name != "Berlin" {
		t.Fatalf("11000000: %+v %v", l, ok)
	}
	if l, ok := LandOf("09162000"); !ok || l.AGS != "09" {
		t.Fatalf("09162000: %+v %v", l, ok)
	}
	for _, key := range []string{"", "1", "17000000", "00000000"} {
		if l, ok := LandOf(key); ok || l != (AgsLand{}) {
			t.Fatalf("%q names a Land: %+v", key, l)
		}
	}
}
