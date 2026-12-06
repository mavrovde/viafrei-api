package roads

import (
	"slices"
	"testing"
	"time"
)

// The description's stated windows: each phase line, else the Beginn and
// Ende lines as one window; Berlin wall clock, 24:00 the next midnight, a
// bound out of range not stated; nothing stated is none.
func TestStatedWindowsOfReadsThePublishersLines(t *testing.T) {
	at := func(s string) *time.Time {
		v, err := time.ParseInLocation("2006-01-02 15:04", s, berlin)
		if err != nil {
			t.Fatal(err)
		}
		u := v.UTC()
		return &u
	}
	same := func(a, b *time.Time) bool { return a == nil && b == nil || a != nil && b != nil && a.Equal(*b) }
	for _, c := range []struct {
		name  string
		lines []*string
		want  []StatedWindow
	}{
		{"phases", []*string{strp("29.10.26 20:00 bis zum 30.10.26 05:00 Uhr. 31.10.2026 um 22:00 Uhr bis 01.11.26 24:00"), nil},
			[]StatedWindow{{at("2026-10-29 20:00"), at("2026-10-30 05:00")}, {at("2026-10-31 22:00"), at("2026-11-02 00:00")}}},
		{"begin and end", []*string{strp("Beginn: 31.10.26 um 20:00 Uhr"), strp("Ende: 01.11.26 um 11:00 Uhr")},
			[]StatedWindow{{at("2026-10-31 20:00"), at("2026-11-01 11:00")}}},
		{"begin only", []*string{strp("Beginn: 1.3.27 07:00")}, []StatedWindow{{at("2027-03-01 07:00"), nil}}},
		{"out of range", []*string{strp("Beginn: 31.13.26 um 20:00"), strp("Ende: 32.1.26 um 20:00"), strp("Ende: 1.1.26 25:00"), strp("Ende: 1.1.26 20:60"), strp("Ende: 0.1.26 20:00")}, []StatedWindow{}},
		{"phases win", []*string{strp("Beginn: 1.3.27 07:00"), strp("1.3.27 08:00 bis 1.3.27 09:00")}, []StatedWindow{{at("2027-03-01 08:00"), at("2027-03-01 09:00")}}},
		{"none", []*string{strp("Sperrung")}, []StatedWindow{}},
	} {
		got := StatedWindowsOf(c.lines)
		if len(got) != len(c.want) {
			t.Errorf("%s: %+v", c.name, got)
			continue
		}
		for i := range got {
			if !same(got[i].From, c.want[i].From) || !same(got[i].To, c.want[i].To) {
				t.Errorf("%s: window %d %v–%v, want %v–%v", c.name, i, got[i].From, got[i].To, c.want[i].From, c.want[i].To)
			}
		}
	}
}

func TestDirectionOfEntry(t *testing.T) {
	for in, want := range map[string][2]string{
		"Nord → Süd":                   {"toward", "Süd"},
		"  in   beiden Richtungen ":    {"both", ""},
		"A3 Richtung Köln, zwischen x": {"toward", "Köln"},
		"":                             {"unknown", ""},
		"Nord → Süd Süd Süd Süd Süd Süd Süd Süd Süd Süd Süd Süd Süd Süd Süd Süd": {"unknown", ""},
	} {
		if k, to := directionOfEntry(in); k != want[0] || to != want[1] {
			t.Errorf("%q: %s %q, want %v", in, k, to, want)
		}
	}
}

// Rows a reader sees as one entry fold, whatever their titles: placed on
// the same stretch by their points, the same way, the same words, flag,
// scope and windows. A row placed elsewhere, turned the other way, stated
// for another window, or placed by its title's ends rather than its point
// stays its own; copies naming two directions are both ways.
func TestFoldSeenFoldsWhatAReaderSeesAlike(t *testing.T) {
	r := reg()
	ev := func(id, section string, lat, lon float64, dirs ...string) ExitEvent {
		e := ExitEvent{Kind: "closure", ID: id, IDs: []string{id}, Directions: dirs, Points: []LatLon{}}
		if section != "" {
			e.Section = strp(section)
		}
		if lat != 0 {
			e.At = &LatLon{lat, lon}
			e.Points = []LatLon{*e.At}
		}
		return e
	}
	a := ev("a", "Nord - Mitte", 50, 9.1, "Nord → Süd")
	b := ev("b", "AS Nord - AK Mitte", 50, 9.11, "Nord → Süd")
	c := ev("c", "Nord - Mitte", 50, 9.1, "Süd → Nord")
	d := ev("d", "Nord - Mitte", 50, 9.25, "Nord → Süd")
	e := ev("e", "Nord - Mitte", 0, 0, "Nord → Süd")
	f := ev("f", "Nord - Mitte", 50, 9.1, "Nord → Süd")
	f.Stated = []StatedWindow{{From: &time.Time{}}}
	g := ev("g", "Irgendwo", 0, 0)
	h := ev("h", " Irgendwo ", 0, 0)
	i := ev("i", "", 0, 0)
	j := ev("j", "", 0, 0)
	k := ev("k", "Mitte - Mitte", 50, 9.2, "Nord → Süd", "Süd → Nord")
	l := ev("l", "", 50, 9.2, "beide Richtungen")
	got := FoldSeen(r, []ExitEvent{a, b, c, d, e, f, g, h, i, j, k, l})
	var ids [][]string
	for _, x := range got {
		ids = append(ids, x.IDs)
	}
	want := [][]string{{"a", "b"}, {"c"}, {"d"}, {"e"}, {"f"}, {"g", "h"}, {"i", "j"}, {"k", "l"}}
	if !slices.EqualFunc(ids, want, slices.Equal) {
		t.Fatalf("folded %v, want %v", ids, want)
	}
	if !slices.Equal(got[0].Points, []LatLon{{50, 9.1}, {50, 9.11}}) || !slices.Equal(got[0].Directions, []string{"Nord → Süd"}) ||
		!slices.Equal(got[7].Directions, []string{"Nord → Süd", "Süd → Nord", "beide Richtungen"}) {
		t.Errorf("gathered %+v %+v", got[0], got[7])
	}
	if len(a.IDs) != 1 || len(k.Directions) != 2 {
		t.Error("the fold changed its input")
	}
	// the key: by its point, ours, at the stretch's junctions; by its ends,
	// the publisher's; turned against the register's order for a way back
	if ka, kc, ke := seenKeyOf(r, a), seenKeyOf(r, c), seenKeyOf(r, e); ka == kc || ka == ke {
		t.Errorf("keys %s %s %s", ka, kc, ke)
	}
	if again := FoldSeen(r, []ExitEvent{a, a}); len(again) != 1 || !slices.Equal(again[0].Points, []LatLon{{50, 9.1}}) || !slices.Equal(again[0].Directions, []string{"Nord → Süd"}) {
		t.Errorf("a copy of itself: %+v", again)
	}
}
