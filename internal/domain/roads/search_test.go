package roads

import (
	"encoding/json"
	"os"
	"slices"
	"testing"
)

// searchLimits are the platform's limits, the settings' defaults.
var searchLimits = SearchLimits{NumberMax: 12, NameMax: 40, QueryMax: 60, HitsPerRoad: 6, Suggestions: 5}

// searchParity is testdata/search_parity.json: what the platform's own
// motorway index search (indexQueryOf, searchMotorways, searchCatalogue and
// suggestions, run by Node over the digest's source) answers for each text
// over a register of motorway junctions.
type searchParity struct {
	Register [][2]json.RawMessage `json:"register"`
	Cases    []struct {
		Raw         string              `json:"raw"`
		Q           string              `json:"q"`
		Kind        string              `json:"kind"`
		Roads       []string            `json:"roads"`
		Hits        map[string][]string `json:"hits"`
		Suggestions []string            `json:"suggestions"`
	} `json:"cases"`
}

func TestTheIndexSearchAnswersAsThePlatformsDoes(t *testing.T) {
	b, err := os.ReadFile("testdata/search_parity.json")
	if err != nil {
		t.Fatal(err)
	}
	var p searchParity
	if err := json.Unmarshal(b, &p); err != nil {
		t.Fatal(err)
	}
	var (
		rs    []SearchRoad
		refs  []string
		names []string
	)
	for _, e := range p.Register {
		var road string
		var js []struct {
			Type *string `json:"type"`
			Name string  `json:"name"`
		}
		if json.Unmarshal(e[0], &road) != nil || json.Unmarshal(e[1], &js) != nil {
			t.Fatalf("register %s", e[0])
		}
		r := SearchRoad{Road: road}
		for _, j := range js {
			typ := ""
			if j.Type != nil {
				typ = *j.Type
			}
			r.Junctions = append(r.Junctions, Junction{Name: j.Name, Type: typ})
			names = append(names, j.Name)
		}
		rs, refs = append(rs, r), append(refs, road)
	}
	kinds := map[SearchKind]string{SearchNone: "none", SearchNumber: "number", SearchName: "name"}
	if len(p.Cases) < 100 {
		t.Fatalf("%d cases", len(p.Cases))
	}
	for _, c := range p.Cases {
		s := IndexSearchOf(c.Raw, searchLimits)
		if s.Text != c.Q || kinds[s.Kind] != c.Kind {
			t.Errorf("%q: read %q as %s, the platform %q as %s", c.Raw, s.Text, kinds[s.Kind], c.Q, c.Kind)
			continue
		}
		switch s.Kind {
		case SearchNumber:
			if got := NumberHits(refs, s.Text, searchLimits.NumberMax); !slices.Equal(got, c.Roads) {
				t.Errorf("%q: %v, the platform %v", c.Raw, got, c.Roads)
			}
		case SearchName:
			got := NameHits(rs, s.Text, searchLimits)
			roads := make([]string, len(got))
			for i, h := range got {
				roads[i] = h.Road
				var hits []string
				for _, j := range h.Hits {
					hits = append(hits, j.Name)
				}
				if !slices.Equal(hits, c.Hits[h.Road]) {
					t.Errorf("%q on %s: %v, the platform %v", c.Raw, h.Road, hits, c.Hits[h.Road])
				}
			}
			if !slices.Equal(roads, c.Roads) {
				t.Errorf("%q: %v, the platform %v", c.Raw, roads, c.Roads)
			}
			if len(got) == 0 {
				if sg := Suggestions(s.Text, names, searchLimits.Suggestions); !slices.Equal(sg, c.Suggestions) {
					t.Errorf("%q suggests %v, the platform %v", c.Raw, sg, c.Suggestions)
				}
			}
		}
	}
}

// The platform's own unit cases of its matcher (motorway-links.test.ts).
func TestTheMatcherKeepsThePlatformsCases(t *testing.T) {
	if got := FoldSearch("Würzburg-Süd"); got != "wuerzburg sued" {
		t.Errorf("fold %q", got)
	}
	if got := FoldSearch("Straße"); got != "strasse" {
		t.Errorf("fold %q", got)
	}
	score := func(q, typ, name string) int { return junctionScore(queryOf(q, 60), typ+" "+name) }
	if score("wuerzburg sued", "AS", "Würzburg-Süd") == 0 || score("WÜRZBURG", "AS", "Würzburg-Süd") == 0 {
		t.Error("the folded spellings")
	}
	for _, raw := range []string{"33", "AS 33", "Anschlussstelle 33", "33a"} {
		if !queryOf(raw, 60).number {
			t.Errorf("%q is a junction number", raw)
		}
	}
	if got := NameHits([]SearchRoad{{Road: "A7", Junctions: []Junction{{Name: "Kassel 33", Type: "AS"}}}}, "AS 33", searchLimits); len(got) != 0 {
		t.Error("a junction number is no name search")
	}
	if score("Kreuz Kassel", "AK", "Kassel-Mitte") == 0 || score("Kreuz Kassel", "AS", "Kassel-Nord") != 0 ||
		score("Dreieck Kassel", "AD", "Kassel-Süd") == 0 || score("Anschlussstelle Kassel", "AS", "Kassel-Nord") == 0 {
		t.Error("the type words")
	}
	if score("AS", "AS", "Kassel") != 0 || score("Kreuz", "", "Kreuz") != 0 {
		t.Error("a type word alone")
	}
	exact, prefix, inner, within := score("Kassel", "AS", "Kassel"), score("Kassel", "AS", "Kassel-Nord"), score("Kassel", "AD", "Lohfelden Kassel"), score("assel", "AS", "Kassel-Nord")
	if exact != 1000 || prefix != 800 || inner != 600 || within != 600 {
		t.Errorf("ranks %d %d %d %d", exact, prefix, inner, within)
	}
	if score("as", "AS", "Kassel-Nord") != 0 || score("ka", "", "") != 0 || score("xyz", "AS", "Kassel") != 0 {
		t.Error("no match")
	}
	if editDistance("kasel nord", "kassel nord", 99) != 1 || editDistance("abc", "abcdefgh", 2) != 3 || editDistance("abcd", "wxyz", 2) != 3 {
		t.Error("edit distance")
	}
	if got := Suggestions("Kasel-Nord", []string{"Göttingen", "Kassel-Nord", "Kassel-Mitte", "Kassel-Nord"}, 5); len(got) == 0 || got[0] != "Kassel-Nord" || len(got) != 1 {
		t.Errorf("suggests %v", got)
	}
	if got := Suggestions("Zzzzzz", []string{"Göttingen", "Kassel-Nord"}, 5); len(got) != 0 {
		t.Errorf("suggests %v", got)
	}
	if got := Suggestions("x", []string{"X"}, 5); len(got) != 0 {
		t.Errorf("a letter suggests %v", got)
	}
	if got := Suggestions("Kassl", []string{"Kassel-Nord", "Kassel", "Kassel-Ost"}, 1); !slices.Equal(got, []string{"Kassel"}) {
		t.Errorf("at most one: %v", got)
	}
	rs := []SearchRoad{
		{Road: "A7", Junctions: []Junction{{Type: "AS", Name: "Kassel-Nord"}, {Type: "AK", Name: "Kassel-Mitte"}}},
		{Road: "A44", Junctions: []Junction{{Type: "AS", Name: "Kassel-West"}}},
		{Road: "A49", Junctions: []Junction{{Type: "AS", Name: "Kassel-Auestadion"}}},
		{Road: "A3", Junctions: []Junction{{Type: "AS", Name: "Frankfurt-Süd"}}},
	}
	got := NameHits(rs, "Kassel", searchLimits)
	if len(got) != 3 || got[0].Road != "A7" || got[1].Road != "A44" || got[2].Road != "A49" || len(got[0].Hits) != 2 || got[0].Hits[1].Name != "Kassel-Mitte" {
		t.Errorf("Kassel: %+v", got)
	}
	if got := NameHits(rs, "Kassel", SearchLimits{QueryMax: 60, HitsPerRoad: 1}); got[0].Hits[0].Name != "Kassel-Nord" || len(got[0].Hits) != 1 {
		t.Errorf("one hit a road: %+v", got)
	}
	if got := NameHits(rs, " - ", searchLimits); len(got) != 0 {
		t.Errorf("no word: %+v", got)
	}
	if got := NumberHits([]string{"A10", "A1", "A11"}, "1", 12); !slices.Equal(got, []string{"A1", "A10", "A11"}) {
		t.Errorf("1: %v", got)
	}
	if got := NumberHits([]string{"A7", "A70"}, "abcdefghijkl7", 12); len(got) != 0 {
		t.Errorf("past the cut: %v", got)
	}
	if got := NumberHits([]string{"A70"}, "7", 12); !slices.Equal(got, []string{"A70"}) {
		t.Errorf("no exact: %v", got)
	}
	if got := cutUnits("a😀b", 2); got != "a" {
		t.Errorf("a split pair: %q", got)
	}
}
