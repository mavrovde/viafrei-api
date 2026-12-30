package energy_test

import (
	"errors"
	"slices"
	"testing"
	"time"

	"github.com/mavrovde/viafrei-api/internal/domain/energy"
	"github.com/mavrovde/viafrei-api/internal/domain/geo"
	"github.com/mavrovde/viafrei-api/internal/testkit/req"
)

// at is a point north of 50,8 by km kilometres.
func at(km float64) geo.Point { return geo.Point{Lat: 50 + km/111.195, Lon: 8} }

var indexTowns = []energy.IndexTown{
	{AGS: "00000001", Name: "Neustadt", At: at(0)},
	{AGS: "00000002", Name: "Neustadt am Berg", At: at(5)},
	{AGS: "00000003", Name: "Neustadt", At: at(100)},
	{AGS: "00000004", Name: "Leer", At: at(300)},
}

// points are n points of kw at price per kWh, their terms t.
func points(n int, current energy.Current, kw, price float64, terms ...string) energy.IndexPoints {
	p := priced(current, kw, price)
	p.Terms, p.ConnectorTypes = terms, []string{"iec62196T2COMBO"}
	return energy.IndexPointsOf(p, n, compare, rankNow)
}

func unpricedPoints(n int) energy.IndexPoints {
	return energy.IndexPointsOf(energy.ChargePoint{Current: ptr(energy.CurrentAC)}, n, compare, rankNow)
}

// anIndex holds five places of Neustadt, one of its namesake, one that names no
// town, and four stations.
func anIndex() *energy.Index {
	b := energy.NewIndex(slices.Clone(indexTowns), compare)
	site := func(id, family string, km float64, city *string, ps ...energy.IndexPoints) {
		b.AddSite(energy.IndexSite{Family: family, Records: []string{id}, Slug: "s-" + id, At: at(km), OperatorKey: "op-" + family, Points: ps}, city)
	}
	home := ptr("Neustadt")
	site("a", "f1", 1, home, points(2, energy.CurrentDC, 150, 0.6, "open247"), points(1, energy.CurrentAC, 11, 0.3))
	site("b", "f2", 2, home, points(4, energy.CurrentDC, 300, 0.5))
	site("c", "f1", 3, home, unpricedPoints(8))
	site("d", "f1", 0.5, ptr("Neustadt-Nord"), points(1, energy.CurrentDC, 300, 0.5))
	old := priced(energy.CurrentDC, 300, 0.1)
	old.Prices.UpdatedAt = ptr(rankNow.Add(-100 * 24 * time.Hour))
	site("e", "f1", 4, home, energy.IndexPointsOf(old, 1, compare, rankNow))
	site("far", "f1", 101, home, points(1, energy.CurrentDC, 50, 0.2))
	site("lost", "f1", 2, ptr("Anderswo"), points(1, energy.CurrentDC, 400, 0.1))
	for _, s := range []struct {
		id, family string
		km         float64
		city       *string
	}{{"t1", "g1", 2, home}, {"t2", "g1", 1, home}, {"t3", "g2", 1, home}, {"t4", "g1", 1, nil}} {
		b.AddStation(energy.IndexStation{ID: s.id, Family: s.family, At: at(s.km)}, s.city)
	}
	return b.Index()
}

func anyFamily(string) bool { return true }

func town(t *testing.T, x *energy.Index, ags string) energy.IndexArea {
	t.Helper()
	v, err := x.Town(ags)
	if err != nil {
		t.Fatal(err)
	}
	return energy.IndexArea{AGS: ags, At: v.At, Allows: anyFamily}
}

func idsOf(found []energy.FoundSite) (out []string) {
	for _, f := range found {
		out = append(out, f.Records[0])
	}
	return out
}

// A place belongs to the town its address names: of two of one name the one
// near it, the exact name before a longer one, a part of the town with it; and
// one whose address names none near it is in no town.
func TestAPlaceIsInTheTownItsAddressNames(t *testing.T) {
	req.Covers(t, "FR-ENERGY-004")
	x := anIndex()
	if got := idsOf(x.Find(town(t, x, "00000001"), energy.Query{}, rankNow)); !slices.Equal(got, []string{"d", "a", "b", "c", "e"}) {
		t.Errorf("Neustadt has %v", got)
	}
	if got := idsOf(x.Find(town(t, x, "00000003"), energy.Query{}, rankNow)); !slices.Equal(got, []string{"far"}) {
		t.Errorf("its namesake has %v", got)
	}
	if got := x.Find(town(t, x, "00000002"), energy.Query{}, rankNow); got != nil {
		t.Errorf("Neustadt am Berg has %v", idsOf(got))
	}
	if _, err := x.Town("99999999"); !errors.Is(err, energy.ErrUnknownTown) {
		t.Errorf("an unknown key: %v", err)
	}
	if got := x.Find(energy.IndexArea{AGS: "99999999", Allows: anyFamily}, energy.Query{}, rankNow); got != nil {
		t.Errorf("an unknown key has %v", idsOf(got))
	}
	if !x.Unplaced(town(t, x, "00000001"), true) || !x.Unplaced(town(t, x, "00000001"), false) || x.Unplaced(town(t, x, "00000004"), true) || x.Unplaced(town(t, x, "00000004"), false) {
		t.Error("an object in no town is said near it alone")
	}
	of := town(t, x, "00000001")
	of.Allows = func(f string) bool { return f == "f2" }
	if x.Unplaced(of, true) {
		t.Error("an object of a source the key may not read is told of")
	}
}

// The orders: by distance, by power (then by points), by price with the shown
// and the missing prices after; a filter and a class choose the points.
func TestAnAreaIsFoundInItsOrder(t *testing.T) {
	req.Covers(t, "FR-ENERGY-004")
	x := anIndex()
	in := town(t, x, "00000001")
	for name, c := range map[string]struct {
		area energy.IndexArea
		q    energy.Query
		want []string
	}{
		"power":            {in, energy.Query{Sort: energy.SortPower}, []string{"b", "d", "e", "a", "c"}},
		"price":            {in, energy.Query{Sort: energy.SortPrice}, []string{"a", "d", "b", "e", "c"}},
		"price of a class": {in, energy.Query{Sort: energy.SortPrice, Class: energy.ClassFrom150}, []string{"d", "b", "a", "e"}},
		"least power":      {in, energy.Query{MinKw: 200}, []string{"d", "b", "e"}},
		"that power":       {in, energy.Query{MinKw: 300}, []string{"d", "b", "e"}},
		"at most of one":   {in, energy.Query{Class: energy.ClassFrom150, Filter: energy.Filter{MaxKw: 150}}, []string{"a"}},
		"most power":       {in, energy.Query{Filter: energy.Filter{MaxKw: 150}}, []string{"a"}},
		"plug":             {in, energy.Query{Filter: energy.Filter{Connector: "ccs2"}}, []string{"d", "a", "b"}},
		"terms":            {in, energy.Query{Filter: energy.Filter{Terms: []string{"open247"}}}, []string{"a"}},
		"operator":         {in, energy.Query{Filter: energy.Filter{OperatorKey: "op-f2"}}, []string{"b"}},
		"circle":           {energy.IndexArea{At: at(0), RadiusM: 2100, Allows: anyFamily}, energy.Query{}, []string{"d", "a", "b", "lost"}},
		"a source":         {energy.IndexArea{AGS: in.AGS, At: in.At, Allows: func(f string) bool { return f == "f2" }}, energy.Query{}, []string{"b"}},
	} {
		if got := idsOf(x.Find(c.area, c.q, rankNow)); !slices.Equal(got, c.want) {
			t.Errorf("%s: %v, want %v", name, got, c.want)
		}
	}
	f := x.Find(in, energy.Query{Class: energy.ClassAC}, rankNow)
	if len(f) != 2 || f[0].Records[0] != "a" || f[0].Count != 1 || f[0].Kw != 11 || f[0].PerKwh == nil || *f[0].PerKwh != 0.3 || !f[0].Priced || f[1].PerKwh != nil || f[1].Priced {
		t.Errorf("the points of a class %+v", f)
	}
	// A price is compared through its last second and grows too old between two
	// reads of the index.
	if f := x.Find(in, energy.Query{Class: energy.ClassAC}, rankNow.Add(89*24*time.Hour)); f[0].PerKwh == nil {
		t.Error("a price of the oldest age is not compared")
	}
	if f := x.Find(in, energy.Query{Class: energy.ClassAC}, rankNow.Add(89*24*time.Hour+time.Second)); f[0].PerKwh != nil {
		t.Error("a price a second older is compared")
	}
	// The same of a date after now: the 24 hours it lies back and one more.
	if f := x.Find(in, energy.Query{Class: energy.ClassAC}, rankNow.Add(-25*time.Hour)); f[0].PerKwh == nil || f[0].Points[0].ReasonAt(compare, rankNow.Add(-25*time.Hour)) != "" {
		t.Error("a price dated an hour ahead is not compared")
	}
	if at := rankNow.Add(-25*time.Hour - time.Second); x.Find(in, energy.Query{Class: energy.ClassAC}, at)[0].PerKwh != nil || x.Find(in, energy.Query{Class: energy.ClassAC}, at)[0].Points[0].ReasonAt(compare, at) != energy.PriceNotPlausible {
		t.Error("a price dated a second later is compared")
	}
	if f := x.Find(in, energy.Query{Class: energy.ClassAC}, rankNow.Add(90*24*time.Hour)); f[0].PerKwh != nil || !f[0].Priced {
		t.Errorf("an aged price is still compared: %+v", f[0])
	}
}

// The totals are the whole town's, whatever the filters, their prices by class.
func TestTheTotalsOfATown(t *testing.T) {
	req.Covers(t, "FR-ENERGY-004")
	x := anIndex()
	got := x.Totals(town(t, x, "00000001"), rankNow)
	if got.Sites != 5 || got.Points != 17 || got.MaxPowerKw == nil || *got.MaxPowerKw != 300 || got.OpenAllDay != 1 || !slices.Equal(got.Families, []string{"f1", "f2"}) {
		t.Errorf("totals %+v", got)
	}
	if len(got.Prices) != 3 {
		t.Fatalf("prices %+v", got.Prices)
	}
	ac, dc, fast := got.Prices[0], got.Prices[1], got.Prices[2]
	if ac.Class != energy.ClassAC || ac.Points != 9 || ac.Priced != 1 || ac.Ranked != 1 || ac.Lowest == nil || ac.Lowest.PerKwh != 0.3 || ac.Lowest.Family != "f1" || !ac.Lowest.PricedAt.Equal(rankNow.Add(-24*time.Hour)) || ac.Lowest.VATAdded {
		t.Errorf("ac %+v %+v", ac, ac.Lowest)
	}
	if dc.Class != energy.ClassDC || dc.Points != 0 || dc.Lowest != nil {
		t.Errorf("dc %+v", dc)
	}
	if fast.Points != 8 || fast.Priced != 8 || fast.Ranked != 7 || fast.Lowest == nil || fast.Lowest.PerKwh != 0.5 {
		t.Errorf("fast %+v %+v", fast, fast.Lowest)
	}
	// Of one price the newest date is stated; points of no class are in none.
	b := energy.NewIndex(slices.Clone(indexTowns), compare)
	newer, no := priced(energy.CurrentDC, 300, 0.5), priced(energy.CurrentDC, 300, 0.5)
	newer.Prices.UpdatedAt, no.Current, no.MaxPowerKw = &rankNow, nil, nil
	b.AddSite(energy.IndexSite{Points: []energy.IndexPoints{points(1, energy.CurrentDC, 300, 0.5), energy.IndexPointsOf(newer, 1, compare, rankNow), energy.IndexPointsOf(no, 1, compare, rankNow)}, At: at(0)}, ptr("Neustadt"))
	y := b.Index()
	if p := y.Totals(town(t, y, "00000001"), rankNow); p.Points != 3 || p.Prices[2].Points != 2 || !p.Prices[2].Lowest.PricedAt.Equal(rankNow) {
		t.Errorf("the newest of one price %+v", p)
	}
	if empty := x.Totals(town(t, x, "00000004"), rankNow); empty.Sites != 0 || empty.MaxPowerKw != nil || empty.Families != nil {
		t.Errorf("a town without any %+v", empty)
	}
}

func TestTheStationsAndCountsOfATown(t *testing.T) {
	req.Covers(t, "FR-ENERGY-002")
	x := anIndex()
	ids := func(a energy.IndexArea) (out []string) {
		for _, s := range x.StationsIn(a) {
			out = append(out, s.ID)
		}
		return out
	}
	in := town(t, x, "00000001")
	if got := ids(in); !slices.Equal(got, []string{"t2", "t3", "t1"}) {
		t.Errorf("stations %v", got)
	}
	if got := ids(energy.IndexArea{At: at(0), RadiusM: 1500, Allows: func(f string) bool { return f == "g1" }}); !slices.Equal(got, []string{"t2", "t4"}) {
		t.Errorf("stations of a circle %v", got)
	}
	sites, stations := x.TownCounts("00000001", func(f string) bool { return f != "g2" })
	if sites.N != 5 || !slices.Equal(sites.Families, []string{"f1", "f2"}) || stations.N != 2 || !slices.Equal(stations.Families, []string{"g1"}) {
		t.Errorf("counts %+v %+v", sites, stations)
	}
	if sites, _ = x.TownCounts("00000001", func(f string) bool { return f == "f2" }); sites.N != 1 {
		t.Errorf("counts of one source %+v", sites)
	}
	if sites, stations = x.TownCounts("99999999", anyFamily); sites.N != 0 || stations.N != 0 {
		t.Error("an unknown town has some")
	}
}

// A large or a fast site is strong: either is enough.
func TestStrongSitesMeetEitherFloor(t *testing.T) {
	req.Covers(t, "FR-ENERGY-004")
	x := anIndex()
	for _, c := range []struct {
		kw     float64
		points int
		want   []string
	}{{300, 8, []string{"b", "c", "d", "e", "lost"}}, {300, 0, []string{"b", "d", "e", "lost"}}, {0, 8, []string{"c"}}, {0, 0, nil}} {
		var got []string
		for _, s := range x.Strong(c.kw, c.points, anyFamily) {
			got = append(got, s.Records[0])
		}
		if !slices.Equal(got, c.want) {
			t.Errorf("%v kW or %d points: %v, want %v", c.kw, c.points, got, c.want)
		}
	}
	if got := x.Strong(300, 8, func(f string) bool { return f == "f2" }); len(got) != 1 {
		t.Errorf("of one source %d", len(got))
	}
}

// Points that state the same are counted together.
func TestEqualPointsAreCountedTogether(t *testing.T) {
	ps := energy.AddIndexPoints(nil, points(1, energy.CurrentDC, 50, 0.5))
	ps = energy.AddIndexPoints(ps, points(2, energy.CurrentDC, 50, 0.5))
	ps = energy.AddIndexPoints(ps, points(1, energy.CurrentDC, 50, 0.6))
	if len(ps) != 2 || ps[0].N != 3 || ps[1].N != 1 {
		t.Fatalf("points %+v", ps)
	}
}

// The index holds a price whatever its age and one without a date as not
// compared: its age is judged when it is asked.
func TestTheIndexJudgesAPricesAgeWhenAsked(t *testing.T) {
	aged, undated := priced(energy.CurrentDC, 300, 0.5), priced(energy.CurrentDC, 300, 0.4)
	aged.Prices.UpdatedAt, undated.Prices.UpdatedAt = ptr(rankNow.Add(-100*24*time.Hour)), nil
	b := energy.NewIndex(slices.Clone(indexTowns), compare)
	b.AddSite(energy.IndexSite{Records: []string{"x"}, At: at(0), Points: []energy.IndexPoints{energy.IndexPointsOf(aged, 1, compare, rankNow), energy.IndexPointsOf(undated, 1, compare, rankNow)}}, ptr("Neustadt"))
	x := b.Index()
	in := town(t, x, "00000001")
	if p := x.Totals(in, rankNow).Prices[2]; p.Priced != 2 || p.Ranked != 0 {
		t.Errorf("today %+v", p)
	}
	if p := x.Totals(in, rankNow.Add(-20*24*time.Hour)).Prices[2]; p.Ranked != 1 || p.Lowest == nil || p.Lowest.PerKwh != 0.5 {
		t.Errorf("twenty days before %+v", p)
	}
}

func TestAQuestionOfTheIndex(t *testing.T) {
	for want, qs := range map[bool][]energy.Query{
		false: {{}, {Sort: energy.SortDistance}, {MinKw: 50}},
		true:  {{AGS: "1"}, {Sort: energy.SortPower}, {Class: energy.ClassAC}, {Paged: true}},
	} {
		for _, q := range qs {
			if q.Indexed() != want {
				t.Errorf("%+v: %v", q, !want)
			}
		}
	}
}

func TestTheCoverageOfATownsStations(t *testing.T) {
	req.Covers(t, "FR-ENERGY-002")
	price := func(at time.Time) []energy.FuelPrice {
		return []energy.FuelPrice{{Product: "e5", Price: 1.8, ObservedAt: at}}
	}
	stations := []energy.FuelStation{{Prices: price(rankNow)}, {Prices: price(rankNow.Add(-2 * time.Hour))}, {}}
	if got := energy.CoverageOf(stations, energy.FuelQuery{Fuel: "e5", Fresh: time.Hour}, rankNow); got.StationsInRadius != 3 || got.WithoutCurrent != 2 {
		t.Errorf("coverage %+v", got)
	}
	if got := energy.CoverageOf(stations, energy.FuelQuery{Fresh: time.Hour}, rankNow); got.WithoutCurrent != 0 {
		t.Errorf("of no grade %+v", got)
	}
}

// Each plug and term is told from the others.
func TestAPointIsKeptByItsOwnPlugAndTerms(t *testing.T) {
	b := energy.NewIndex(slices.Clone(indexTowns), compare)
	for i, c := range energy.Connectors {
		p := energy.ChargePoint{ConnectorTypes: energy.PlugSpellings[c][:1], Terms: energy.Terms[i : i+1]}
		b.AddSite(energy.IndexSite{Records: []string{c + energy.Terms[i]}, At: at(float64(i)), Points: []energy.IndexPoints{energy.IndexPointsOf(p, 1, compare, rankNow)}}, ptr("Neustadt"))
	}
	x := b.Index()
	in := town(t, x, "00000001")
	for i, c := range energy.Connectors {
		for _, f := range []energy.Filter{{Connector: c}, {Terms: energy.Terms[i : i+1]}} {
			if got := idsOf(x.Find(in, energy.Query{Filter: f}, rankNow)); !slices.Equal(got, []string{c + energy.Terms[i]}) {
				t.Errorf("%+v keeps %v", f, got)
			}
		}
	}
	if got := x.Find(in, energy.Query{Filter: energy.Filter{Terms: energy.Terms[:2]}}, rankNow); len(got) != 0 {
		t.Errorf("both of two terms: %v", idsOf(got))
	}
	// Without a power there is no highest; without a price the nearer is first.
	if v := x.Totals(in, rankNow); v.Sites != 4 || v.MaxPowerKw != nil {
		t.Errorf("no power %+v", v)
	}
	if got := idsOf(x.Find(in, energy.Query{Sort: energy.SortPrice}, rankNow)); len(got) != 4 || got[0] != "ccs2open247" || got[3] != "mcspublic" {
		t.Errorf("without a price %v", got)
	}
}

// Of two towns of one name near an address the nearer is its town, whatever
// their order; a part of a name means the towns that begin with it.
func TestOfTownsOfOneNameTheNearerIsMeant(t *testing.T) {
	b := energy.NewIndex([]energy.IndexTown{{AGS: "00000011", Name: "Zwilling", At: at(0)}, {AGS: "00000012", Name: "Zwilling", At: at(10)}, {AGS: "00000013", Name: "Bad Ort an der Aue", At: at(5)}}, compare)
	b.AddStation(energy.IndexStation{ID: "a", At: at(3)}, ptr("Zwilling"))
	b.AddStation(energy.IndexStation{ID: "b", At: at(7)}, ptr("Zwilling"))
	b.AddStation(energy.IndexStation{ID: "c", At: at(7)}, ptr("Bad Ort"))
	b.AddStation(energy.IndexStation{ID: "d", At: at(7)}, ptr("Bad Orten"))
	x := b.Index()
	for ags, want := range map[string]string{"00000011": "a", "00000012": "b", "00000013": "c"} {
		if got := x.StationsIn(town(t, x, ags)); len(got) != 1 || got[0].ID != want {
			t.Errorf("%s has %+v, want %s", ags, got, want)
		}
	}
	if got := x.StationsIn(energy.IndexArea{AGS: "99999999", Allows: anyFamily}); len(got) != 0 {
		t.Errorf("an unknown key has %+v", got)
	}
}

// Of one lowest price the newer date stands, whichever was read first.
func TestTheNewerDateOfTheLowestPriceStands(t *testing.T) {
	newer, older := priced(energy.CurrentDC, 300, 0.5), priced(energy.CurrentDC, 300, 0.5)
	newer.Prices.UpdatedAt = &rankNow
	for _, ps := range [][]energy.ChargePoint{{newer, older}, {older, newer}} {
		b := energy.NewIndex(slices.Clone(indexTowns), compare)
		b.AddSite(energy.IndexSite{At: at(0), Points: []energy.IndexPoints{energy.IndexPointsOf(ps[0], 1, compare, rankNow), energy.IndexPointsOf(ps[1], 1, compare, rankNow)}}, ptr("Neustadt"))
		x := b.Index()
		if l := x.Totals(town(t, x, "00000001"), rankNow).Prices[2].Lowest; !l.PricedAt.Equal(rankNow) {
			t.Errorf("dated %v", l.PricedAt)
		}
	}
}

// Sites given together are those added one by one, in their order, but for one
// that has no record.
func TestSitesGivenTogetherAreTheIndexs(t *testing.T) {
	b := energy.NewIndex(slices.Clone(indexTowns), compare)
	given := []energy.IndexSite{{Records: []string{"a"}, At: at(0)}, {}, {Records: []string{"b"}, At: at(1)}, {Records: []string{"c"}, At: at(2)}}
	b.AddSites(given, []*string{ptr("Neustadt"), ptr("Neustadt"), nil, ptr("Neustadt")})
	x := b.Index()
	if got := idsOf(x.Find(town(t, x, "00000001"), energy.Query{}, rankNow)); len(x.Sites) != 3 || x.Sites[1].Records[0] != "b" || !slices.Equal(got, nil) {
		t.Errorf("%d sites, found %v", len(x.Sites), got)
	}
	if sites, _ := x.TownCounts("00000001", anyFamily); sites.N != 2 {
		t.Errorf("the town has %d", sites.N)
	}
	if given[3].Records != nil {
		t.Error("the place of one left out is not given back")
	}
}
