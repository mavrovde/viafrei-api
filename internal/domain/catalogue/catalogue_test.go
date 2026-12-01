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
	if !slices.Equal(fams["a1/exit-145-holz"], []string{"autobahn", "truckpark_static"}) || !slices.Equal(fams["a7/exit-3-flensburg"], []string{"autobahn"}) {
		t.Errorf("families %v", fams)
	}
}
