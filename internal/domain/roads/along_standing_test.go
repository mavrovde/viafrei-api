package roads

import (
	"slices"
	"testing"
)

// A junction name folds as the platform folds it.
func TestFoldJunction(t *testing.T) {
	for in, want := range map[string]string{
		"AS Rheinfelden Süd":            "rheinfelden süd",
		"Rheinfelden-Süd":               "rheinfelden süd",
		"Ettlingen (A 5)":               "ettlingen",
		"Autobahnkreuz Walldorf":        "walldorf",
		"Kreuz\u00a0Karlsruhe":          "karlsruhe",
		"„Offenbacher Kreuz“":           "offenbacher",
		"AK AD Stuttgart":               "ad stuttgart",
		"  Bad   Säckingen / Wehr ;   ": "bad säckingen wehr",
	} {
		if got := FoldJunction(in); got != want {
			t.Errorf("%q: %q, want %q", in, got, want)
		}
	}
}

// Each standing detour's ends are the register's junctions by number, told
// apart by name when two share one; the detour is placed at its start's
// junction, else its end's; the part credits the register.
func TestContextAlongPlacesTheStandingDetours(t *testing.T) {
	no := func(s string) *string { return &s }
	reg := []RegisterJunction{
		{Code: 11, No: no("47"), Name: "Karlsruhe-Durlach"},
		{Code: 12, No: no(" 52 "), Name: "Offenbach"},
		{Code: 13, No: no("52"), Name: "Offenbacher Kreuz"},
		{Code: 14, No: no("60"), Name: "Bruchsal"},
		{Code: 15, Name: "unnumbered"},
	}
	exits := []Junction{{ID: "58:1:11", Name: "Karlsruhe-Durlach"}, {ID: "58:1:13", Name: "Offenbacher Kreuz"}}
	r := ContextRead{Register: reg, Exits: exits, Standing: []StandingRow{
		{Family: "bw_bedarfsumleitungen", UNumber: "U 1", FromNo: no("47"), ToNo: no("52"), To: no("AK Offenbacher Kreuz")},
		{Family: "bw_bedarfsumleitungen", UNumber: "U 2", FromNo: no("60"), ToNo: no("52"), To: no("Offenbach Mitte")},
		{Family: "bw_bedarfsumleitungen", UNumber: "U 3", FromNo: no(" "), ToNo: no("52")},
		{Family: "bw_bedarfsumleitungen", UNumber: "U 4", FromNo: no("99"), To: no("x")},
		{Family: "bw_bedarfsumleitungen", UNumber: "U 5", ToNo: no("52"), To: no("AK Offenbacher Kreuz")},
	}}
	_, d := ContextAlong(r)
	s := d.Standing
	if d.Outcome != OutcomeOK || len(s) != 5 || !slices.Equal(d.Credits, []string{"bw_bedarfsumleitungen"}) {
		t.Fatalf("part %+v", d)
	}
	if s[0].FromEnd == nil || s[0].FromEnd.ID != "58:1:11" || s[0].ToEnd == nil || s[0].ToEnd.ID != "58:1:13" || s[0].Junction.ID != "58:1:11" {
		t.Errorf("U 1 %+v", s[0])
	}
	// the start is a register junction the road does not list; the end's name matches neither junction numbered 52
	if s[1].FromEnd != nil || s[1].ToEnd != nil || s[1].Junction != nil {
		t.Errorf("U 2 %+v", s[1])
	}
	// no start number; a shared number and no name
	if s[2].FromEnd != nil || s[2].ToEnd != nil {
		t.Errorf("U 3 %+v", s[2])
	}
	if s[3].FromEnd != nil || s[3].ToEnd != nil {
		t.Errorf("U 4 %+v", s[3])
	}
	// placed at its end when its start is none
	if s[4].Junction == nil || s[4].Junction.ID != "58:1:13" {
		t.Errorf("U 5 %+v", s[4])
	}
}
