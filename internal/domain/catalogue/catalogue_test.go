package catalogue_test

import (
	"slices"
	"testing"
	"time"

	"github.com/mavrovde/viafrei-api/internal/domain/catalogue"
)

// TestExitSlugIsTheSitesSegment: the site's exit segments, recorded from its
// exit sitemap: the number when it is one, the German letters spelled out,
// accents dropped, every other run one hyphen, a long name cut at a hyphen.
func TestExitSlugIsTheSitesSegment(t *testing.T) {
	for _, c := range []struct{ no, name, want string }{
		{"145", "Holz", "exit-145-holz"},
		{"92b", "Neubiberg", "exit-92b-neubiberg"},
		{"", "Hamburg-Elbinsel", "exit-hamburg-elbinsel"},
		{"7", "Bonn-Nord", "exit-7-bonn-nord"},
		{"70", "Oberpfälzer Wald", "exit-70-oberpfaelzer-wald"},
		{"12", "Straße (Süd)", "exit-12-strasse-sued"},
		{"1234", "Café Élysée", "exit-cafe-elysee"},
		{"A", "", "exit"},
		{"", "Ein-sehr-langer-Name-einer-Anschlussstelle-die-ueber-achtzig-Zeichen-hinaus-geht-weiter", "exit-ein-sehr-langer-name-einer-anschlussstelle-die-ueber-achtzig-zeichen-hinaus"},
		{"", "Abcdefghijabcdefghijabcdefghijabcdefghijabcdefghijabcdefghijabcdefghijabcdefghij", "exit"},
		{"", "Groß Ein sehr langer Name einer Anschlussstelle die über achtzig Zeichen hinaus geht und weiter", "exit-gross-ein-sehr-langer-name-einer-anschlussstelle-die-ueber-achtzig-zeichen"},
	} {
		if got := catalogue.ExitSlug(c.no, c.name); got != c.want {
			t.Errorf("ExitSlug(%q, %q) = %q, want %q", c.no, c.name, got, c.want)
		}
	}
}

// TestSlugifyCutsALongWordAtEighty: a segment without a hyphen to cut at is
// cut at 80 characters.
func TestSlugifyCutsALongWordAtEighty(t *testing.T) {
	long := ""
	for len(long) < 90 {
		long += "abcdefghij"
	}
	if got := catalogue.Slugify(long); got != long[:80] {
		t.Errorf("%q", got)
	}
}

// TestExitEntriesAreOnePageEach: one entry per motorway and segment, in slug
// order, its lastModified the newest stated start; each page with its own
// rows' families.
func TestExitEntriesAreOnePageEach(t *testing.T) {
	a, b := time.Date(2026, 11, 1, 7, 0, 0, 0, time.UTC), time.Date(2026, 11, 20, 7, 0, 0, 0, time.UTC)
	es, fams := catalogue.ExitEntries([]catalogue.ExitRow{
		{Road: "A7", No: "3", Name: "Flensburg", Families: []string{"autobahn"}},
		{Road: "A1", No: "145", Name: "Holz", Since: &a, Families: []string{"autobahn"}},
		{Road: "A1", No: "145", Name: "Holz", Since: &b, Families: []string{"truckpark_static"}},
		{Road: "A1", No: "145", Name: "Holz"},
	})
	if len(es) != 2 || es[0].Slug != "a1/exit-145-holz" || !es[0].LastModified.Equal(b) || es[1].Slug != "a7/exit-3-flensburg" || es[1].LastModified != nil {
		t.Errorf("%+v", es)
	}
	if es[0].Name == nil || *es[0].Name != "Holz" || es[1].Name == nil || *es[1].Name != "Flensburg" {
		t.Errorf("names %v, %v", es[0].Name, es[1].Name)
	}
	if unnamed, _ := catalogue.ExitEntries([]catalogue.ExitRow{{Road: "A1", No: "2"}}); unnamed[0].Name != nil {
		t.Errorf("a junction without a name: %q", *unnamed[0].Name)
	}
	if !slices.Equal(fams["a1/exit-145-holz"], []string{"autobahn", "truckpark_static"}) || !slices.Equal(fams["a7/exit-3-flensburg"], []string{"autobahn"}) {
		t.Errorf("families %v", fams)
	}
}

// TestExitEntriesComeByMotorwayThenInRoadOrder: A2 before A10, junction 9
// before 10 and 10 before 10a, a junction without a number last on its
// motorway.
func TestExitEntriesComeByMotorwayThenInRoadOrder(t *testing.T) {
	es, _ := catalogue.ExitEntries([]catalogue.ExitRow{
		{Road: "A10", No: "10a", Name: "Ost"}, {Road: "A10", Name: "Dreieck Nord"}, {Road: "A10", No: "10", Name: "West"},
		{Road: "A2", No: "12", Name: "Zwoelf"}, {Road: "A10", No: "9", Name: "Neun"}, {Road: "A2", No: "3", Name: "Drei"},
	})
	var got []string
	for _, e := range es {
		got = append(got, e.Slug)
	}
	want := []string{"a2/exit-3-drei", "a2/exit-12-zwoelf", "a10/exit-9-neun", "a10/exit-10-west", "a10/exit-10a-ost", "a10/" + catalogue.ExitSlug("", "Dreieck Nord")}
	if !slices.Equal(got, want) {
		t.Errorf("%v, want %v", got, want)
	}
}

// TestExitEntriesOfOnePlaceInRoadOrderComeBySlug: two junctions of one
// motorway the road order cannot tell apart (neither numbered, or the same
// number under two names) come by their slug, whatever the rows' order.
func TestExitEntriesOfOnePlaceInRoadOrderComeBySlug(t *testing.T) {
	es, _ := catalogue.ExitEntries([]catalogue.ExitRow{
		{Road: "A3", No: "7", Name: "Zell"}, {Road: "A3", Name: "Kreuz West"}, {Road: "A3", No: "7", Name: "Aach"}, {Road: "A3", Name: "Dreieck Ost"},
	})
	var got []string
	for _, e := range es {
		got = append(got, e.Slug)
	}
	want := []string{"a3/exit-7-aach", "a3/exit-7-zell", "a3/" + catalogue.ExitSlug("", "Dreieck Ost"), "a3/" + catalogue.ExitSlug("", "Kreuz West")}
	if !slices.Equal(got, want) {
		t.Errorf("%v, want %v", got, want)
	}
}

// TestRoadPageIDKeepsTheRoadKeyRule: a federal road is one page, a Land's
// road its Land's; a key that is no B, L or S road of one to four digits
// and at most one capital letter after them is no page, nor a Land's road
// of an unknown Land.
func TestRoadPageIDKeepsTheRoadKeyRule(t *testing.T) {
	for _, c := range []struct {
		key, land, want string
		ok              bool
	}{
		{"B51", "05", "b51", true}, {"B96N", "12", "b96n", true}, {"L249", "05", "nw/l249", true}, {"S1234", "14", "sn/s1234", true},
		{"L0", "05", "", false}, {"B12345", "05", "", false}, {"S1a", "14", "", false}, {"A1", "05", "", false}, {"", "05", "", false},
		{"L", "05", "", false}, {"B9NN", "05", "", false}, {"L249", "17", "", false},
	} {
		if got, ok := catalogue.RoadPageID(c.key, c.land); got != c.want || ok != c.ok {
			t.Errorf("RoadPageID(%q, %q) = %q, %v; want %q, %v", c.key, c.land, got, ok, c.want, c.ok)
		}
	}
}

// TestRoadIndexableOnBothSides: an active situation lists the road; an
// ended one only when it ended at or after the floor.
func TestRoadIndexableOnBothSides(t *testing.T) {
	floor := time.Date(2026, 11, 24, 0, 0, 0, 0, time.UTC)
	before, at := floor.Add(-time.Second), floor
	for _, c := range []struct {
		active bool
		ended  *time.Time
		want   bool
	}{{true, nil, true}, {false, nil, false}, {false, &at, true}, {false, &before, false}, {true, &before, true}} {
		if got := catalogue.RoadIndexable(c.active, c.ended, floor); got != c.want {
			t.Errorf("RoadIndexable(%v, %v) = %v", c.active, c.ended, got)
		}
	}
}

// TestExitsLeaveAtTheirUntil: a row is listed while its Until is after now
// and not from then on; a row without one is never taken off by the clock;
// the list changes next at the earliest Until kept, and never by the clock
// when no row kept has one.
func TestExitsLeaveAtTheirUntil(t *testing.T) {
	now := time.Date(2026, 12, 4, 12, 0, 0, 0, time.UTC)
	soon, later := now.Add(time.Minute), now.Add(time.Hour)
	rows := []catalogue.ExitRow{{Road: "A1", Until: &later}, {Road: "A2", Until: &now}, {Road: "A3"}, {Road: "A4", Until: &soon}}
	got, changes := catalogue.ExitsAt(rows, now)
	if len(got) != 3 || got[0].Road != "A1" || got[1].Road != "A3" || got[2].Road != "A4" || !changes.Equal(soon) {
		t.Fatalf("at now: %+v, changes %v", got, changes)
	}
	if got, changes := catalogue.ExitsAt(rows, soon); len(got) != 2 || !changes.Equal(later) {
		t.Fatalf("at soon: %+v, changes %v", got, changes)
	}
	if got, changes := catalogue.ExitsAt(rows[2:3], now); len(got) != 1 || !changes.IsZero() {
		t.Fatalf("a facility's row: %+v, changes %v", got, changes)
	}
	if catalogue.ExitListWindow != 2*time.Hour {
		t.Fatalf("the window %v is not the site's EXIT_LIST_HOURS", catalogue.ExitListWindow)
	}
}

// TestARoadLeavesWhenItsEndIsTooOld: a page listed by an ended situation
// alone is listed up to RoadLeavesAt and not from it on.
func TestARoadLeavesWhenItsEndIsTooOld(t *testing.T) {
	ended := time.Date(2026, 3, 20, 9, 0, 0, 0, time.UTC)
	leaves := catalogue.RoadLeavesAt(ended)
	before := leaves.Add(-time.Nanosecond)
	if !catalogue.RoadIndexable(false, &ended, before.AddDate(0, 0, -catalogue.RoadRecentDays)) || catalogue.RoadIndexable(false, &ended, leaves.AddDate(0, 0, -catalogue.RoadRecentDays)) {
		t.Fatalf("listed until %v: rule at %v %v, at %v %v", leaves,
			before, catalogue.RoadIndexable(false, &ended, before.AddDate(0, 0, -catalogue.RoadRecentDays)), leaves, catalogue.RoadIndexable(false, &ended, leaves.AddDate(0, 0, -catalogue.RoadRecentDays)))
	}
}
