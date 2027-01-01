package places

import (
	"slices"
	"testing"

	"github.com/mavrovde/viafrei-api/internal/domain/geo"
	"github.com/mavrovde/viafrei-api/internal/testkit/req"
)

func TestPoiKindRead(t *testing.T) {
	req.Covers(t, "FR-PLACE-002")
	at := &geo.Point{Lat: 52, Lon: 9}
	for _, c := range []struct {
		name      string
		q         PoiQuery
		statement string
		values    []string
	}{
		{"a kind in a town", PoiQuery{Name: "trade fair", In: "Köln"}, PoiCategoryByPlace, []string{"exhibition_centre"}},
		{"in German", PoiQuery{Name: " Messe", In: "Köln"}, PoiCategoryByPlace, []string{"exhibition_centre"}},
		{"around a position", PoiQuery{Name: "Pharmacies", At: at, RadiusM: 50000}, PoiCategoryNearest, []string{"pharmacy", "pharmacy"}},
		{"of a category", PoiQuery{Name: "Apotheke", At: at, RadiusM: 2000, Category: "healthcare"}, PoiCategoryNearest, []string{"pharmacy"}},
		{"a category that holds none", PoiQuery{Name: "Apotheke", At: at, Category: "shop"}, "", nil},
		{"a name beside the kind", PoiQuery{Name: "Löwen Apotheke", In: "Köln"}, "", nil},
		{"no kind", PoiQuery{Name: "adesso", In: "Köln"}, "", nil},
		{"the whole country", PoiQuery{Name: "Apotheke"}, "", nil},
	} {
		read, ok := PoiKindRead(c.q)
		if ok != (c.statement != "") || read.Statement != c.statement {
			t.Errorf("%s: %+v %v", c.name, read, ok)
			continue
		}
		if ok && !slices.ContainsFunc(read.Args, func(a any) bool { v, is := a.([]string); return is && slices.Equal(v, c.values) }) {
			t.Errorf("%s: %+v, want the values %v", c.name, read.Args, c.values)
		}
		if c.statement == PoiCategoryNearest && read.Args[4] != min(float64(c.q.RadiusM), categoryRadiusM) {
			t.Errorf("%s: reach %v", c.name, read.Args[4])
		}
	}
}

func TestWithoutLegalForm(t *testing.T) {
	req.Covers(t, "FR-PLACE-002")
	for name, want := range map[string]string{
		"adesso SE": "adesso", "Müller GmbH & Co. KG": "muller", "Turnverein Alsdorf e.V.": "turnverein alsdorf",
		"adesso": "", "AG": "", "XY AG": "", "Bäckerei Segen": "",
	} {
		bare, ok := WithoutLegalForm(name)
		if ok != (want != "") || ok && bare != want {
			t.Errorf("%s: %q %v, want %q", name, bare, ok, want)
		}
	}
	p := func(key int64, name, brand, operator string) Poi {
		return Poi{Key: key, Name: &name, Brand: &brand, Operator: &operator}
	}
	found := []Poi{p(1, "adesso", "", ""), p(2, "Adesso Pizza", "", ""), p(3, "Haus 7", "", "adesso AG"), p(4, "Café", "adesso", ""), {Key: 5}}
	var keys []int64
	for _, v := range SameCompany(found, "adesso") {
		keys = append(keys, v.Key)
	}
	if !slices.Equal(keys, []int64{1, 3, 4}) {
		t.Errorf("the company is at %v", keys)
	}
}

func TestJoinPois(t *testing.T) {
	m := func(v int) *int { return &v }
	keys := func(ps []Poi, beyond bool) (out []int64) {
		for _, p := range ps {
			out = append(out, p.Key)
		}
		if beyond {
			out = append(out, -1)
		}
		return out
	}
	if got := keys(JoinPois([]Poi{{Key: 1}, {Key: 2}}, []Poi{{Key: 2}, {Key: 3}, {Key: 3}})); !slices.Equal(got, []int64{1, 2, 3}) {
		t.Errorf("in a town %v", got)
	}
	if got := keys(JoinPois([]Poi{{Key: 1, DistanceM: m(5)}, {Key: 2, DistanceM: m(50)}}, []Poi{{Key: 3, DistanceM: m(20)}})); !slices.Equal(got, []int64{1, 3, 2}) {
		t.Errorf("around a position %v", got)
	}
	// Fifty-one nearer places of the kind: the named one stays, the farthest of
	// the kind go.
	many := func(from int64, metres int) (out []Poi) {
		for i := range PoiReach + 1 {
			out = append(out, Poi{Key: from + int64(i), DistanceM: m(metres + i)})
		}
		return out
	}
	got := keys(JoinPois([]Poi{{Key: 1, DistanceM: m(4000)}}, many(100, 10)))
	if len(got) != PoiReach+1 || got[0] != 100 || got[PoiReach-1] != 1 || got[PoiReach] != -1 {
		t.Errorf("a named place behind its kind: %v", got)
	}
	// More named than an answer holds: the nearest of them.
	if got = keys(JoinPois(many(100, 100), []Poi{{Key: 1, DistanceM: m(5)}})); len(got) != PoiReach+1 || got[0] != 100 || got[PoiReach-1] != 100+PoiReach-1 {
		t.Errorf("a common word: %v", got)
	}
	d := 12.6
	ks, far := HitKeys([]PoiHit{{ID: "7", DistanceM: &d}, {ID: "8"}})
	if !slices.Equal(ks, []int64{7, 8}) || *far[7] != 13 || far[8] != nil {
		t.Errorf("keys %v, distances %v", ks, far)
	}
}
