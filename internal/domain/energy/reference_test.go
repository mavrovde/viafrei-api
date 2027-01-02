package energy

import "testing"

// The road operator's charging sites keep their references whatever the name
// their source is read under; every other source is named as it is read.
func TestTheReferenceOfASiteKeepsItsPublicName(t *testing.T) {
	for _, c := range []struct{ got, want string }{
		{SiteRef("autobahn", "29804"), "autobahn:29804"},
		{SiteRef("autobahn_charging", "29804"), "autobahn:29804"},
		{SiteRef("bnetza_lsr", "a:b"), "bnetza_lsr:a:b"},
		{PublicRef("autobahn_charging:29804"), "autobahn:29804"},
		{PublicRef("autobahn:29804"), "autobahn:29804"},
		{PublicRef("bnetza_lsr:a:b"), "bnetza_lsr:a:b"},
		{PublicRef("no-site"), "no-site"},
		{PublicRef(""), ""},
		{ChargingKeyedSlug("autobahn_charging", "29804", sp("X"), nil, nil, nil), ChargingKeyedSlug("autobahn", "29804", sp("X"), nil, nil, nil)},
	} {
		if c.got != c.want {
			t.Errorf("%q, want %q", c.got, c.want)
		}
	}
}
