package features_test

import (
	"context"
	"slices"
	"testing"
	"time"

	"github.com/mavrovde/viafrei-api/internal/app/features"
	"github.com/mavrovde/viafrei-api/internal/domain/roads"
)

// The catalogue's search lists what the platform's motorway index lists for
// it: a number search the motorways of that number with no hit, a name
// search the motorways with a junction it matches, best first, each with
// those junctions, and the names nearest a name that matches none. The
// search reads every motorway (a name search with its junctions), cuts to
// the limit after, and leaves the kept read's exits as they were.
func TestTheCatalogueSearchListsWhatTheIndexLists(t *testing.T) {
	ord := func(n int) *int { return &n }
	kn := roads.Junction{ID: "lcl:1", Name: "Kassel-Nord", Type: "AS", Order: ord(2)}
	km := roads.Junction{ID: "lcl:2", Name: "Kassel-Mitte", Type: "AK", Order: ord(1)}
	unplaced := roads.Junction{ID: "lcl:9", Name: "Kassel-Platz"}
	kw := roads.Junction{ID: "lcl:3", Name: "Kassel-West", Type: "AS", Order: ord(1)}
	ks := roads.Junction{ID: "lcl:4", Name: "Kassel", Type: "AD", Order: ord(1)}
	fs := roads.Junction{ID: "lcl:5", Name: "Frankfurt-Süd", Type: "AS", Order: ord(1)}
	ms := []roads.Motorway{
		{Road: "A3", Family: "ref", Exits: []roads.Junction{fs}},
		{Road: "A7", Family: "ref", Exits: []roads.Junction{kn, km, unplaced}},
		{Road: "A44", Family: "ref", Exits: []roads.Junction{kw}},
		{Road: "A49", Family: "ref", Exits: []roads.Junction{ks}},
		{Road: "A70", Family: "ref"},
		{Road: "A71", Family: "ref"},
	}
	kept := slices.Clone(ms[1].Exits)
	f := &catFake{roadFake: &roadFake{fake: &fake{reg: roadRegister}}, ms: ms}
	set := features.Settings{Language: "en", MotorwaySearch: roads.SearchLimits{NumberMax: 12, NameMax: 40, QueryMax: 60, HitsPerRoad: 6, Suggestions: 5}}
	s := features.New(features.Repositories{Register: f, Roads: f, Catalogue: f}, set, func() time.Time { return now })
	k := key("commercial", roadsScope, "r1")
	list := func(q roads.CatalogueQuery) features.MotorwaysAnswer {
		t.Helper()
		a, err := s.Motorways(context.Background(), k, q)
		if err != nil {
			t.Fatal(err)
		}
		return a
	}
	refs := func(a features.MotorwaysAnswer) []string {
		out := []string{}
		for _, m := range a.Motorways {
			out = append(out, m.Road)
		}
		return out
	}

	a := list(roads.CatalogueQuery{Limit: 2, Search: "A 7"})
	if !slices.Equal(refs(a), []string{"A7", "A70"}) || a.Motorways[0].Hits == nil || len(a.Motorways[0].Hits) != 0 || a.Suggestions != nil ||
		f.gotQ.Limit != roads.CatalogueDefaultLimit || f.gotQ.WithExits || f.gotQ.Search != "" {
		t.Errorf("number: %v %+v (read %+v)", refs(a), a.Motorways, f.gotQ)
	}
	a = list(roads.CatalogueQuery{Limit: 200, Search: "Kassel"})
	if !slices.Equal(refs(a), []string{"A49", "A7", "A44"}) || !f.gotQ.WithExits {
		t.Errorf("name: %v (read %+v)", refs(a), f.gotQ)
	}
	if h := a.Motorways[1].Hits; len(h) != 2 || h[0].Name != "Kassel-Mitte" || h[1].Name != "Kassel-Nord" || a.Motorways[1].Exits != nil {
		t.Errorf("A7: %+v", a.Motorways[1])
	}
	if !slices.Equal(ms[1].Exits, kept) {
		t.Errorf("the kept exits changed: %+v", ms[1].Exits)
	}
	a = list(roads.CatalogueQuery{Limit: 1, WithExits: true, Search: "Kassel"})
	if !slices.Equal(refs(a), []string{"A49"}) || len(a.Motorways[0].Exits) != 1 {
		t.Errorf("with exits, one: %+v", a.Motorways)
	}
	a = list(roads.CatalogueQuery{Limit: 200, Search: "Kasel-Nord"})
	if len(a.Motorways) != 0 || a.Motorways == nil || len(a.Suggestions) == 0 || a.Suggestions[0] != "Kassel-Nord" {
		t.Errorf("misspelt: %+v %v", a.Motorways, a.Suggestions)
	}
	a = list(roads.CatalogueQuery{Limit: 200, Search: "!!"})
	if len(a.Motorways) != 6 || a.Motorways[0].Hits != nil || f.gotQ.WithExits {
		t.Errorf("nothing searched: %+v", a.Motorways)
	}
}
