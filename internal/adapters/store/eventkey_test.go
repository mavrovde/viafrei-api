package store

import "testing"

func TestEventKeyIsThePlatformsKeyOfTheEvent(t *testing.T) {
	for _, c := range []struct {
		id, fam, origin, want string
	}{
		{autobahnPrefix + "Uk9BRF9X", "autobahn", "Uk9BRF9X", "autobahn:autobahn#Uk9BRF9X"},
		{messagePrefix + "mdm-nrw:pub:7", "nrw_traffic", "7", "nrw_traffic:mdm-nrw:pub#7"},
		{"roadworks:hh:1", "hh", "1", ""},
		{messagePrefix + ":7", "f", "7", ""},
		{autobahnPrefix + "x", "autobahn", "", ""},
		{autobahnPrefix + "x", "", "x", ""},
		{messagePrefix + "a:8", "f", "7", ""},
	} {
		got := eventKey(c.id, c.fam, c.origin)
		if (got == nil) != (c.want == "") || got != nil && *got != c.want {
			t.Errorf("%+v: %v, want %q", c, got, c.want)
		}
	}
}
