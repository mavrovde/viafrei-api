package germany_test

import (
	"fmt"
	"strings"
	"testing"

	"github.com/mavrovde/viafrei-api/internal/domain/germany"
)

// The sixteen stand in the order of their keys, each whole and each unlike
// the others in everything that tells one.
func TestTheSixteenLaenderAreWholeAndTellApart(t *testing.T) {
	if len(germany.Laender) != 16 {
		t.Fatalf("%d Länder", len(germany.Laender))
	}
	spelled := strings.NewReplacer("ä", "ae", "ö", "oe", "ü", "ue")
	seen := map[string]string{}
	for i, l := range germany.Laender {
		if l.Key != fmt.Sprintf("%02d", i+1) || len(l.ISO) != 2 || l.NameEn == "" || l.Slug != spelled.Replace(strings.ToLower(l.Name)) {
			t.Errorf("%+v", l)
		}
		for what, v := range map[string]string{"key": l.Key, "ISO": l.ISO, "name": l.Name, "slug": l.Slug} {
			if by, ok := seen[what+v]; ok {
				t.Errorf("%s %s of %s and %s", what, v, by, l.Name)
			}
			seen[what+v] = l.Name
		}
		if got, ok := germany.LandOf(func(x germany.Land) bool { return x.ISO == l.ISO }); !ok || got.Key != l.Key {
			t.Errorf("%s: %+v", l.Name, got)
		}
	}
	if l, ok := germany.LandOf(func(germany.Land) bool { return false }); ok || l.Key != "" {
		t.Errorf("none meant: %+v", l)
	}
}

// Every one-word name of a town in another language is read as the German
// one's first word, in any case; every other word stays as it is.
func TestAWordIsReadInGerman(t *testing.T) {
	n := 0
	for _, town := range germany.Towns {
		if len(town.Others) == 0 {
			t.Errorf("%s has no other name", town.Name)
		}
		for _, o := range town.Others {
			want := strings.ToLower(strings.Fields(town.Name)[0])
			if strings.ContainsAny(o, " -") {
				want = o
			} else {
				n++
			}
			if got := germany.InGerman(o); got != want {
				t.Errorf("%s: %q, want %q", o, got, want)
			}
			if got := germany.InGerman(strings.ToUpper(o)); !strings.ContainsAny(o, " -") && got != want {
				t.Errorf("%s in capitals: %q", o, got)
			}
		}
		if got := germany.InGerman(town.Name); got != town.Name {
			t.Errorf("%s: %q", town.Name, got)
		}
	}
	if n < 15 || germany.InGerman("Hafen") != "Hafen" {
		t.Errorf("%d one-word names", n)
	}
}
