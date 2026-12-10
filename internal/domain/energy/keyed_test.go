package energy

import "testing"

// TestKeyedSlugsAreThePlatformsOwn: the keyed slugs of fuel stations and
// charging sites, as the platform's page-slug builder makes them (values
// taken from it): brand or operator else name, town, street; digit runs
// dropped; repeats dropped; cut at a word so the key fits; the key alone
// when nothing describes the row.
func TestKeyedSlugsAreThePlatformsOwn(t *testing.T) {
	for _, c := range []struct{ got, want string }{
		{FuelKeyedSlug("00000000-0000-4000-8000-000000000002", sp("Belnan"), sp("Belnan Namüningen"), nil, nil), "belnan-kwbwmntvtr"},
		{FuelKeyedSlug("a1", sp("  "), sp("Straßen-Tank Müller"), sp("Köln"), sp("Aachener Straße 12345")), "strassen-tank-mueller-koeln-aachener-strasse-gciwiuekil"},
		{FuelKeyedSlug("a2", sp("ARAL"), nil, sp("aral"), nil), "aral-fjldnharpw"},
		{FuelKeyedSlug("a3", nil, sp("12345678"), nil, nil), "njyuuozrns"},
		{FuelKeyedSlug("a4", sp("Shell Deutschland Oil GmbH Tankstelle mit sehr langem Namen"), nil, sp("Frankfurt am Main Niederrad Süd"), sp("Hahnstraße")), "shell-deutschland-oil-gmbh-tankstelle-mit-sehr-langem-namen-frankfurt-blochpnkqc"},
		// full-width digits survive the digit-run cut and fold into an id: the key alone
		{FuelKeyedSlug("w", sp("Tank \uFF11\uFF12\uFF13\uFF14\uFF15"), nil, nil, nil), "uozobymzmp"},
		{ChargingKeyedSlug("bnetza_lsr", "77", sp("EnBW"), sp("x"), sp("Ulm"), sp("Hauptstraße 1")), "enbw-ulm-hauptstrasse-1-fgpfsmkarb"},
		{ChargingKeyedSlug("ocpi_x", "S-1", nil, sp("Parkhaus Zentrum"), nil, sp("Ölweg")), "parkhaus-zentrum-oelweg-cdejtgrdhj"},
	} {
		if c.got != c.want {
			t.Errorf("%q, want %q", c.got, c.want)
		}
	}
}

// TestPageSlugOrKeepsAUsableStoredSlug: a stored slug of the slug shape
// and no internal id is the page's; any other falls back to the keyed one.
func TestPageSlugOrKeepsAUsableStoredSlug(t *testing.T) {
	keyed := func() string { return "keyed" }
	for _, c := range []struct {
		stored *string
		want   string
	}{{sp("aral-koeln"), "aral-koeln"}, {nil, "keyed"}, {sp(""), "keyed"}, {sp("Aral"), "keyed"}, {sp("tank-1234567"), "keyed"}} {
		if got := PageSlugOr(c.stored, keyed); got != c.want {
			t.Errorf("%v: %q, want %q", c.stored, got, c.want)
		}
	}
}

// TestLeaderIsNoneOfBlanks: a blank brand and no name lead nothing.
func TestLeaderIsNoneOfBlanks(t *testing.T) {
	if got := leader(sp(" "), nil); got != nil {
		t.Errorf("blank brand and no name: %v", got)
	}
}
