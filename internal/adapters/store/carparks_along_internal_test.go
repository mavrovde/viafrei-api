package store

import "testing"

// lcdOf parses the last field of a junction id within int32, the element type
// the car-parks statement binds; anything else is 0, which no junction carries.
func TestLcdOf(t *testing.T) {
	for id, want := range map[string]int32{
		"DE:17:12345":      12345,
		"DE:1:7":           7,
		"12345":            12345,
		"DE:17:":           0,
		"DE:17:x1":         0,
		"DE:17:2147483647": 2147483647,
		"DE:17:2147483648": 0,
		"DE:17:-1":         -1,
	} {
		if got := lcdOf(id); got != want {
			t.Errorf("lcdOf(%q) = %d, want %d", id, got, want)
		}
	}
}
