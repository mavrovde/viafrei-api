package features_test

import (
	"context"
	"errors"
	"slices"
	"testing"
	"time"

	"github.com/mavrovde/viafrei-api/internal/app/features"
	"github.com/mavrovde/viafrei-api/internal/domain/access"
	"github.com/mavrovde/viafrei-api/internal/domain/catalogue"
	"github.com/mavrovde/viafrei-api/internal/domain/energy"
	"github.com/mavrovde/viafrei-api/internal/domain/geo"
	"github.com/mavrovde/viafrei-api/internal/domain/openinghours"
	"github.com/mavrovde/viafrei-api/internal/domain/places"
	"github.com/mavrovde/viafrei-api/internal/testkit/req"
)

const (
	eiTown  = "05315000"
	eiEmpty = "05315001"
)

var (
	eiAt      = geo.Point{Lat: 50.94, Lon: 6.96}
	eiCompare = energy.Comparison{Kwh: 30, VATPercent: 19, MaxAge: 90 * 24 * time.Hour, ACKw: 11, DCKw: 50}
)

// eiFake is the index of one town, and the sites and stations read of it.
type eiFake struct {
	*fuFake
	*pagesFake
	x          *energy.Index
	indexErr   error
	famErr     error
	denied     []string
	of         map[string]energy.Site
	ofErr      error
	gotIDs     []string
	gotQ       energy.Query
	next       *time.Time
	fuel       []energy.FuelStation
	fuelErr    error
	places     features.ChargingPlaces
	bays       features.Bays
	gotFuelIDs []string
	gotFuelQ   energy.FuelQuery
}

func (f *eiFake) EnergyIndex(context.Context) (*energy.Index, time.Time, error) {
	return f.x, now, f.indexErr
}

func (f *eiFake) IndexFamilies(_ context.Context, fams []string) ([]string, error) {
	return slices.DeleteFunc(slices.Clone(fams), func(v string) bool { return slices.Contains(f.denied, v) }), f.famErr
}

func (f *eiFake) ChargingOf(_ context.Context, ids []string, q energy.Query, _ []string, _ time.Time) ([]energy.Site, *time.Time, error) {
	f.gotIDs, f.gotQ = ids, q
	var out []energy.Site
	for _, id := range ids {
		if s, ok := f.of[id]; ok {
			s.Points = slices.Clone(s.Points)
			out = append(out, s)
		}
	}
	return out, f.next, f.ofErr
}

func (f *eiFake) FuelOf(_ context.Context, ids []string, q energy.FuelQuery, _ []string) ([]energy.FuelStation, error) {
	f.gotFuelIDs, f.gotFuelQ = ids, q
	return f.fuel, f.fuelErr
}

func eiPoint(id string, kw, price float64, state energy.State) energy.ChargePoint {
	dc, yes, at := energy.CurrentDC, true, now.Add(-time.Hour)
	p := energy.ChargePoint{ID: id, Current: &dc, MaxPowerKw: &kw, Prices: &energy.Prices{PerKwh: &energy.Amount{Value: price, Currency: "EUR", TaxIncluded: &yes}, UpdatedAt: &at}}
	if state != "" {
		p.Availability = &energy.Availability{Family: "e1", State: state, ObservedAt: now}
	}
	return p
}

// eiNew is a town of four places (a the nearest and dearest, b of two records,
// c taken and cheapest, d of a source for consumers alone), three stations and
// one of either in no town.
func eiNew() *eiFake {
	reg := []access.Terms{
		{Family: "e1", Domain: "energy", UseClasses: all, Version: "v1"},
		{Family: "e2", Domain: "energy", UseClasses: []access.UseClass{"consumer"}, Version: "v1"},
		{Family: places.KreisFamily, Domain: "places", UseClasses: all, Version: "v1"},
		{Family: "p1", Domain: "parking", UseClasses: all, Version: "v1"},
	}
	base := &fake{reg: reg}
	f := &eiFake{fuFake: &fuFake{fake: base}, pagesFake: &pagesFake{fake: base}, of: map[string]energy.Site{}}
	b := energy.NewIndex([]energy.IndexTown{{AGS: eiTown, Name: "Köln", At: eiAt}, {AGS: eiEmpty, Name: "Leer", At: eiAt}}, eiCompare)
	city := "Köln"
	for i, s := range []struct {
		family  string
		records []string
		points  []energy.ChargePoint
	}{
		{"e1", []string{"a"}, []energy.ChargePoint{eiPoint("a1", 150, 0.7, energy.StateAvailable), eiPoint("a2", 50, 0.3, "")}},
		{"e1", []string{"b", "b-2"}, []energy.ChargePoint{eiPoint("b1", 150, 0.6, energy.StateAvailable), eiPoint("b2", 150, 0.5, energy.StateAvailable)}},
		{"e1", []string{"c"}, []energy.ChargePoint{eiPoint("c1", 400, 0.4, energy.StateOccupied)}},
		{"e2", []string{"d"}, []energy.ChargePoint{eiPoint("d1", 200, 0.8, "")}},
	} {
		at := geo.Point{Lat: eiAt.Lat + 0.01*float64(i+1), Lon: eiAt.Lon}
		v := energy.IndexSite{Family: s.family, Records: s.records, Slug: "slug-" + s.records[0], At: at, OperatorKey: energy.NoOperatorKey, Day: now}
		for k, p := range s.points {
			v.Points = energy.AddIndexPoints(v.Points, energy.IndexPointsOf(p, 1, eiCompare, now))
			id := s.records[k%len(s.records)]
			r := f.of[id]
			r.ID, r.Family, r.Location, r.Points = id, s.family, at, append(r.Points, p)
			f.of[id] = r
		}
		b.AddSite(v, &city)
	}
	b.AddSite(energy.IndexSite{Family: "e1", Records: []string{"lost"}, At: eiAt, Points: []energy.IndexPoints{energy.IndexPointsOf(eiPoint("l", 400, 1, ""), 1, eiCompare, now)}}, nil)
	for _, id := range []string{"s1", "s2", "s3"} {
		fam := "e1"
		if id == "s3" {
			fam = "e2"
		}
		b.AddStation(energy.IndexStation{ID: id, Family: fam, At: eiAt}, &city)
	}
	f.x = b.Index()
	return f
}

func eiService(f *eiFake) *features.Service {
	return features.New(features.Repositories{Register: f.fuFake.fake, Charging: f.fuFake.fake, Fuel: f.fuFake, Pages: f.pagesFake, ChargingPlaces: f.places, Bays: f.bays, EnergyIndex: f},
		features.Settings{Language: "en", PriceBlock: 2, FuelTownMax: 2}, func() time.Time { return now })
}

var eiSources = []string{"e1", "e2", places.KreisFamily}

func eiCharge(t *testing.T, f *eiFake, use access.UseClass, q energy.Query) features.Answer[energy.Site] {
	t.Helper()
	if q.Limit == 0 {
		q.Limit = 10
	}
	a, err := eiService(f).Charging(context.Background(), key(use, []access.Scope{"energy"}, eiSources...), q)
	if err != nil {
		t.Fatal(err)
	}
	return a
}

func eiIDs(a features.Answer[energy.Site]) (out []string) {
	for _, s := range a.Items {
		out = append(out, s.ID)
	}
	return out
}

// A town's places are one item each, with the points of all their records,
// from the town's point; the totals are the town's, the sources of the figures
// and of the town's name credited.
func TestATownsChargingPlaces(t *testing.T) {
	req.Covers(t, "FR-ENERGY-004")
	f := eiNew()
	f.next = &now
	a := eiCharge(t, f, "consumer", energy.Query{AGS: eiTown, PageSlugs: true, Limit: 2})
	if got := eiIDs(a); !slices.Equal(got, []string{"a", "b"}) || !a.HasMore || a.InRadiusAll != 4 || a.InRadius != nil || a.NextReport != &now {
		t.Fatalf("items %v, answer %+v", got, a)
	}
	if b := a.Items[1]; len(b.Points) != 2 || b.Slug == nil || *b.Slug != "slug-b" || b.Best != nil || b.Points[0].Ranking != nil {
		t.Errorf("the place of two records %+v", b)
	}
	if f.gotQ.At != eiAt || f.gotQ.PageSlugs || !slices.Equal(f.gotIDs, []string{"a", "b", "b-2"}) {
		t.Errorf("read %v with %+v", f.gotIDs, f.gotQ)
	}
	area := a.Area
	if area == nil || area.Town == nil || area.Town.Name != "Köln" || area.Town.At != eiAt || !area.Town.Unplaced || area.Found != 4 || area.Sites != 4 || area.Points != 6 || len(area.Prices) != 3 || area.Compared != eiCompare {
		t.Fatalf("area %+v", area)
	}
	if got := slices.Sorted(slices.Values(names(a.Families))); !slices.Equal(got, []string{places.KreisFamily, "e1", "e2"}) {
		t.Errorf("credits %v", got)
	}
	// A site of an ended source keeps its place in the order, without its slug.
	until := now.Add(time.Hour)
	f.places = &cpFake{fake: f.fuFake.fake, register: &energy.SourceRegister{Sites: []energy.SiteSource{{Key: "e1", AnswersUntil: &until}}}}
	if a = eiCharge(t, f, "consumer", energy.Query{AGS: eiTown, PageSlugs: true, Sort: energy.SortPower}); !slices.Equal(eiIDs(a), []string{"c", "d", "a", "b"}) || a.Items[0].Ended == nil || a.Items[0].Slug != nil || a.Items[1].Slug == nil {
		t.Errorf("of an ended source %v %+v", eiIDs(a), a.Items[0])
	}
	f.places = nil
	// The second page, without the slugs.
	a = eiCharge(t, f, "consumer", energy.Query{AGS: eiTown, Paged: true, Offset: 2, Limit: 2})
	if got := eiIDs(a); !slices.Equal(got, []string{"c", "d"}) || a.HasMore || a.Items[0].Slug != nil {
		t.Errorf("the second page %v %+v", got, a)
	}
	// Past the end nothing is read.
	f.gotIDs = nil
	if a = eiCharge(t, f, "consumer", energy.Query{AGS: eiTown, Paged: true, Offset: 20}); len(a.Items) != 0 || a.Items == nil || a.HasMore || f.gotIDs != nil || a.InRadius == nil || *a.InRadius != 4 {
		t.Errorf("past the end %+v, read %v", a, f.gotIDs)
	}
}

// In a circle the register of towns is not needed, and a place gone since the
// index was read, or left without a point of the class, is left out.
func TestACircleByPower(t *testing.T) {
	f := eiNew()
	delete(f.of, "a")
	c := f.of["c"]
	c.Points = c.Points[:0]
	f.of["c"] = c
	a, err := eiService(f).Charging(context.Background(), key("consumer", []access.Scope{"energy"}, "e1", "e2"), energy.Query{At: eiAt, RadiusM: 20000, Sort: energy.SortPower, Class: energy.ClassFrom150, Limit: 10})
	if err != nil {
		t.Fatal(err)
	}
	if got := eiIDs(a); !slices.Equal(got, []string{"d", "b"}) || a.Area.Town != nil || a.Area.Sites != 5 || a.Area.Found != 5 || slices.Contains(names(a.Families), places.KreisFamily) {
		t.Errorf("items %v of %+v", got, a.Area)
	}
}

// By price the lowest compared stands first; within a block a place with no
// free point yields; only the sources of the page are credited beside the
// area's.
func TestATownByPrice(t *testing.T) {
	req.Covers(t, "FR-ENERGY-004")
	f := eiNew()
	q := energy.Query{AGS: eiTown, Sort: energy.SortPrice, Class: energy.ClassFrom150, Filter: energy.Filter{StatusMaxAge: time.Hour}}
	a := eiCharge(t, f, "consumer", q)
	// c is the cheapest and taken: of its block (c, b) b comes first.
	if got := eiIDs(a); !slices.Equal(got, []string{"b", "c", "a", "d"}) {
		t.Fatalf("order %v", got)
	}
	if b := a.Items[0].Best; b == nil || b.PerKwh != 0.5 || b.PointID != "b2" {
		t.Errorf("best %+v", b)
	}
	if p := a.Items[2].Points; len(p) != 1 || p[0].ID != "a1" || !p[0].Ranking.Ranked() {
		t.Errorf("the points of the class %+v", p)
	}
	if l := a.Area.Prices[2].Lowest; l == nil || l.PerKwh != 0.4 {
		t.Errorf("lowest %+v", l)
	}
	// The second of the block, asked as a page of its own.
	q.Paged, q.Offset, q.Limit = true, 1, 1
	if a = eiCharge(t, f, "consumer", q); !slices.Equal(eiIDs(a), []string{"c"}) || !a.HasMore {
		t.Errorf("the second alone %v", eiIDs(a))
	}
	q.Offset = 9
	if a = eiCharge(t, f, "consumer", q); len(a.Items) != 0 {
		t.Errorf("past the end %v", eiIDs(a))
	}
	// A place gone since the index was read leaves its page short.
	delete(f.of, "d")
	q.Offset = 3
	if a = eiCharge(t, f, "consumer", q); len(a.Items) != 0 {
		t.Errorf("the place gone %v", eiIDs(a))
	}
}

// Prices are neither compared nor summed up for a key whose answers are sold.
func TestAKeyOfCommercialUseGetsNoComparedPrices(t *testing.T) {
	req.Covers(t, "FR-ENERGY-004")
	f := eiNew()
	_, err := eiService(f).Charging(context.Background(), key("commercial", []access.Scope{"energy"}, eiSources...), energy.Query{AGS: eiTown, Sort: energy.SortPrice, Limit: 1})
	if !errors.Is(err, features.ErrCommercialUse) {
		t.Fatalf("by price: %v", err)
	}
	a := eiCharge(t, f, "commercial", energy.Query{AGS: eiTown})
	if a.Area.Prices != nil || a.Area.Sites != 3 || !slices.Equal(eiIDs(a), []string{"a", "b", "c"}) || !a.Partial {
		t.Errorf("answer %+v %+v", eiIDs(a), a.Area)
	}
}

func TestATownsPlacesWithAFreePoint(t *testing.T) {
	f := eiNew()
	a := eiCharge(t, f, "consumer", energy.Query{AGS: eiTown, Limit: 1, Filter: energy.Filter{OnlyAvailable: true, StatusMaxAge: time.Hour}})
	if !slices.Equal(eiIDs(a), []string{"a"}) || !a.HasMore || a.Dropped == nil || a.Dropped.NotFree != 1 || a.Dropped.NoStatus != 1 {
		t.Errorf("free %v, dropped %+v", eiIDs(a), a.Dropped)
	}
}

func TestQuestionsOfTheIndexFail(t *testing.T) {
	town := energy.Query{AGS: eiTown, Limit: 1}
	for name, c := range map[string]struct {
		edit func(*eiFake)
		q    energy.Query
		want error
	}{
		"not computed":  {func(f *eiFake) { f.indexErr = energy.ErrIndexNotComputed }, town, energy.ErrIndexNotComputed},
		"families":      {func(f *eiFake) { f.famErr = errStore }, town, errStore},
		"no such town":  {func(*eiFake) {}, energy.Query{AGS: "99999999"}, energy.ErrUnknownTown},
		"sites":         {func(f *eiFake) { f.ofErr = errStore }, town, errStore},
		"foreign":       {func(f *eiFake) { s := f.of["a"]; s.Family = "x"; f.of["a"] = s }, town, access.ErrForbiddenItem},
		"credits":       {func(f *eiFake) { f.fuFake.provErr = errStore }, town, errStore},
		"more credits":  {func(f *eiFake) { f.fuFake.provErr, f.fuFake.provErrOnCall = errStore, 2 }, town, errStore},
		"ended sources": {func(f *eiFake) { f.places = &cpFake{fake: f.fuFake.fake, regErr: errStore} }, town, errStore},
		"bays beside":   {func(f *eiFake) { f.bays = &baysFake{chErr: errStore} }, town, errStore},
	} {
		f := eiNew()
		c.edit(f)
		if _, err := eiService(f).Charging(context.Background(), key("consumer", []access.Scope{"energy", "parking"}, append(slices.Clone(eiSources), "p1")...), c.q); !errors.Is(err, c.want) {
			t.Errorf("%s: %v, want %v", name, err, c.want)
		}
	}
	if _, err := eiService(eiNew()).Charging(context.Background(), key("consumer", []access.Scope{"energy"}, "e1"), town); !errors.Is(err, access.ErrNonePermitted) {
		t.Errorf("a key without the register of towns: %v", err)
	}
}

// The stations of a town: at most fuel.town_max read, the number whole, its
// sources and the register of towns credited, no OpenStreetMap ones.
func TestATownsFillingStations(t *testing.T) {
	req.Covers(t, "FR-ENERGY-002")
	f := eiNew()
	yes := true
	f.fuel = []energy.FuelStation{{ID: "s1", Family: "e1", Hours: openinghours.Hours{WholeDay: &yes}, Prices: []energy.FuelPrice{{Product: "e5", Price: 1.7, ObservedAt: now}}}, {ID: "s2", Family: "e1"}}
	ask := func(use access.UseClass, q energy.FuelQuery) (features.FuelStations, error) {
		return eiService(f).FuelStations(context.Background(), key(use, []access.Scope{"energy"}, eiSources...), q)
	}
	a, err := ask("consumer", energy.FuelQuery{AGS: eiTown, RadiusM: 5000, Limit: 1, Fuel: "e5", Sort: "price", Fresh: time.Hour, Coverage: true})
	if err != nil {
		t.Fatal(err)
	}
	if len(a.Items) != 1 || a.Items[0].ID != "s1" || a.Town == nil || a.Town.Stations != 3 || a.Town.Name != "Köln" || a.Town.Unplaced || !slices.Equal(a.Town.Families, []string{"e1", "e2"}) {
		t.Fatalf("answer %+v, town %+v", a, a.Town)
	}
	if len(f.gotFuelIDs) != 2 || f.gotFuelQ.At != eiAt || f.gotFuelQ.RadiusM != 0 {
		t.Errorf("read %v with %+v", f.gotFuelIDs, f.gotFuelQ)
	}
	if a.Coverage == nil || a.Coverage.StationsInRadius != 3 || a.Coverage.WithoutCurrent != 1 || f.covered != 0 || a.OSMWithoutPrice != nil || f.osmFams != nil {
		t.Errorf("coverage %+v", a.Coverage)
	}
	if got := slices.Sorted(slices.Values(names(a.Families))); !slices.Equal(got, []string{places.KreisFamily, "e1", "e2"}) {
		t.Errorf("credits %v", got)
	}
	// A town without a station reads none and says what is near its point.
	f.gotFuelIDs = nil
	if a, err = ask("consumer", energy.FuelQuery{AGS: eiEmpty, Limit: 1, Coverage: true}); err != nil || a.Town.Stations != 0 || a.Town.Families != nil || f.gotFuelIDs != nil || f.covered != 1 {
		t.Errorf("an empty town %+v %v", a.Town, err)
	}
	f.fuelErr = errStore
	if _, err = ask("consumer", energy.FuelQuery{AGS: eiTown, Limit: 1}); !errors.Is(err, errStore) {
		t.Errorf("a failed read: %v", err)
	}
	if _, err = ask("consumer", energy.FuelQuery{AGS: "99999999", Limit: 1}); !errors.Is(err, energy.ErrUnknownTown) {
		t.Errorf("no such town: %v", err)
	}
}

// The large and fast sites are listed from the index, by pages, their sources
// credited.
func TestTheCatalogueOfStrongSites(t *testing.T) {
	req.Covers(t, "FR-ENERGY-004")
	f := eiNew()
	page := func(q catalogue.Query) (catalogue.Page, []string, error) {
		q.Kind = catalogue.Charging
		p, a, err := eiService(f).CataloguePage(context.Background(), key("consumer", []access.Scope{"energy"}, eiSources...), q)
		return p, names(a.Families), err
	}
	p, fams, err := page(catalogue.Query{MinKw: 200, MinPoints: 2, Limit: 2})
	if err != nil || p.Total != 5 || !p.HasMore || len(p.Items) != 2 || p.Items[0].Slug != "slug-a" || p.Items[0].LastModified == nil || !slices.Equal(fams, []string{"e1"}) {
		t.Fatalf("page %+v %v %v", p, fams, err)
	}
	p, fams, err = page(catalogue.Query{MinKw: 200, Offset: 1, Limit: 10})
	if err != nil || p.Total != 3 || p.HasMore || len(p.Items) != 2 || p.Items[1].LastModified != nil || !slices.Equal(fams, []string{"e1", "e2"}) {
		t.Fatalf("the second page %+v %v %v", p, fams, err)
	}
	if p, _, err = page(catalogue.Query{MinPoints: 1, Offset: 50, Limit: 10}); err != nil || len(p.Items) != 0 || p.Items == nil {
		t.Errorf("past the end %+v %v", p, err)
	}
	if p, _, err = page(catalogue.Query{Limit: 10}); err != nil || p.Total != 0 {
		t.Errorf("without a floor it is the whole list's %+v %v", p, err)
	}
	f.famErr = errStore
	if _, _, err = page(catalogue.Query{MinKw: 1}); !errors.Is(err, errStore) {
		t.Errorf("families: %v", err)
	}
	f.indexErr = energy.ErrIndexNotComputed
	if _, _, err = page(catalogue.Query{MinKw: 1}); !errors.Is(err, energy.ErrIndexNotComputed) {
		t.Errorf("not computed: %v", err)
	}
}

// The town pages count their charging places and stations, for a key that may
// read energy, and only what is known.
func TestTheTownPagesCountTheirSites(t *testing.T) {
	req.Covers(t, "FR-ENERGY-004")
	ags, none := eiTown, eiEmpty
	list := func(f *eiFake, scopes []access.Scope, sources ...string) (catalogue.Page, []string, error) {
		f.items = []catalogue.Entry{{Slug: "koeln", Municipality: &ags}, {Slug: "leer", Municipality: &none}, {Slug: "x"}}
		p, a, err := eiService(f).CataloguePage(context.Background(), key("consumer", scopes, sources...), catalogue.Query{Kind: catalogue.Places, Limit: 10})
		return p, names(a.Families), err
	}
	both := []access.Scope{"places", "energy"}
	p, fams, err := list(eiNew(), both, eiSources...)
	if err != nil || len(p.Items) != 3 || p.Items[0].ChargingSites == nil || *p.Items[0].ChargingSites != 4 || *p.Items[0].FuelStations != 3 || *p.Items[1].ChargingSites != 0 || p.Items[2].ChargingSites != nil {
		t.Fatalf("page %+v %v", p, err)
	}
	if got := slices.Sorted(slices.Values(fams)); !slices.Equal(got, []string{places.KreisFamily, "e1", "e2"}) {
		t.Errorf("credits %v", got)
	}
	for name, c := range map[string]struct {
		edit    func(*eiFake)
		scopes  []access.Scope
		sources []string
	}{
		"no scope":     {func(*eiFake) {}, both[:1], eiSources},
		"no source":    {func(*eiFake) {}, both, []string{places.KreisFamily}},
		"not computed": {func(f *eiFake) { f.indexErr = energy.ErrIndexNotComputed }, both, eiSources},
	} {
		f := eiNew()
		c.edit(f)
		if p, _, err := list(f, c.scopes, c.sources...); err != nil || p.Items[0].ChargingSites != nil || p.Items[0].FuelStations != nil {
			t.Errorf("%s: %+v %v", name, p, err)
		}
	}
	for name, edit := range map[string]func(*eiFake){
		"index":    func(f *eiFake) { f.indexErr = errStore },
		"families": func(f *eiFake) { f.famErr = errStore },
		"register": func(f *eiFake) { f.pagesFake.regFailAt = 2 },
	} {
		f := eiNew()
		edit(f)
		if _, _, err := list(f, both, eiSources...); !errors.Is(err, errStore) {
			t.Errorf("%s: %v", name, err)
		}
	}
}
