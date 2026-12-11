package energy

import (
	"slices"
	"testing"
)

func kw(v float64) *float64 { return &v }

func TestAPowerIsInTheBandThePlatformsFilterNames(t *testing.T) {
	for _, c := range []struct {
		kw   *float64
		band string
	}{{nil, ""}, {kw(0), ""}, {kw(-3), ""}, {kw(11), "ac"}, {kw(22.2), "ac"}, {kw(22.21), "mid"}, {kw(49.9), "mid"},
		{kw(50), "fast"}, {kw(149.9), "fast"}, {kw(150), "hpc"}, {kw(400), "hpc"}} {
		if got := PowerBandOf(c.kw); got != c.band {
			t.Errorf("%v: %q, want %q", c.kw, got, c.band)
		}
	}
}

func heldSites() []PlaceRecord {
	ionity, stadtwerke := "IONITY GmbH", "Stadtwerke GmbH"
	return []PlaceRecord{
		{SiteID: "hpc", Operator: &ionity, Points: []PlacePoint{
			{PointKey: "h1", MaxPowerKw: kw(350), ConnectorTypes: []string{"iec62196T2COMBO"}, Terms: []string{"open247", "card"}},
			{PointKey: "h2", MaxPowerKw: kw(11), ConnectorTypes: []string{"iec62196T2"}, Terms: []string{"free"}},
		}},
		{SiteID: "ac", Operator: &stadtwerke, Points: []PlacePoint{
			{PointKey: "a1", MaxPowerKw: kw(22), ConnectorTypes: []string{"type2"}, Terms: []string{"open247", "public"}},
		}},
		{SiteID: "none", Points: []PlacePoint{{PointKey: "n1"}}},
	}
}

func TestTheHeldFilterKeepsASiteByOneOfItsPoints(t *testing.T) {
	sites := heldSites()
	kept := func(f HeldFilter) (ids []string, points [][]string) {
		for _, r := range sites {
			if k, ok := f.Site(r); ok {
				ids = append(ids, k.SiteID)
				var ps []string
				for _, p := range k.Points {
					ps = append(ps, p.PointKey)
				}
				points = append(points, ps)
			}
		}
		return ids, points
	}
	for _, c := range []struct {
		name   string
		f      HeldFilter
		ids    []string
		points [][]string
	}{
		{"none asked", HeldFilter{}, []string{"hpc", "ac", "none"}, [][]string{{"h1", "h2"}, {"a1"}, {"n1"}}},
		{"an operator key", HeldFilter{Operators: []string{"ionity"}}, []string{"hpc"}, [][]string{{"h1", "h2"}}},
		{"no operator stated, a name of stop words alike", HeldFilter{Operators: []string{NoOperatorKey}}, []string{"ac", "none"}, [][]string{{"a1"}, {"n1"}}},
		{"a band narrows the points", HeldFilter{Bands: []string{"ac"}}, []string{"hpc", "ac"}, [][]string{{"h2"}, {"a1"}}},
		{"bands are OR'ed", HeldFilter{Bands: []string{"hpc", "mid"}}, []string{"hpc"}, [][]string{{"h1"}}},
		{"a plug by its spellings", HeldFilter{Plugs: []string{"type2"}}, []string{"hpc", "ac"}, [][]string{{"h2"}, {"a1"}}},
		{"band and plug on one point", HeldFilter{Bands: []string{"hpc"}, Plugs: []string{"type2"}}, nil, nil},
		{"terms are AND'ed on one point", HeldFilter{Terms: []string{"open247", "card"}}, []string{"hpc"}, [][]string{{"h1"}}},
		{"a term no point holds", HeldFilter{Terms: []string{"open247", "free"}}, nil, nil},
	} {
		ids, points := kept(c.f)
		if !slices.Equal(ids, c.ids) || len(points) != len(c.points) {
			t.Errorf("%s: %v %v, want %v %v", c.name, ids, points, c.ids, c.points)
			continue
		}
		for i := range points {
			if !slices.Equal(points[i], c.points[i]) {
				t.Errorf("%s: points %v, want %v", c.name, points, c.points)
			}
		}
	}
	if len(sites[0].Points) != 2 {
		t.Fatal("the held record was changed")
	}
}

func TestTheHeldFilterDropsAValueNoSiteHolds(t *testing.T) {
	asked := HeldFilter{Operators: []string{"tesla"}, Bands: []string{"mid", "hpc"}, Plugs: []string{"chademo", "ccs2"}, Terms: []string{"public", "free", "card"}, FreeNow: true}
	got := asked.Within(heldSites())
	want := HeldFilter{Operators: []string{}, Bands: []string{"hpc"}, Plugs: []string{"ccs2"}, Terms: []string{"public", "free", "card"}, FreeNow: true}
	if !slices.Equal(got.Operators, want.Operators) || !slices.Equal(got.Bands, want.Bands) || !slices.Equal(got.Plugs, want.Plugs) ||
		!slices.Equal(got.Terms, want.Terms) || !got.FreeNow {
		t.Fatalf("%+v, want %+v", got, want)
	}
	if len(asked.Bands) != 2 {
		t.Fatal("the asked filter was changed")
	}
	if g := (HeldFilter{Operators: []string{"ionity", NoOperatorKey}}).Within(heldSites()); !slices.Equal(g.Operators, []string{"ionity", NoOperatorKey}) {
		t.Fatalf("%v", g.Operators)
	}
	if (HeldFilter{}).Asked() || !(HeldFilter{FreeNow: true}).Asked() || !(HeldFilter{Terms: []string{"card"}}).Asked() {
		t.Fatal("Asked")
	}
}

func TestAPlaceStatesThePlugsItsPointsPublish(t *testing.T) {
	r := PlaceRecord{Points: []PlacePoint{{ConnectorTypes: []string{"mcs", "type2"}}, {ConnectorTypes: []string{"iec62196T2COMBO", "domestic"}}, {}}}
	if got := PlugsOf(r); !slices.Equal(got, []string{"ccs2", "type2", "mcs"}) {
		t.Fatalf("plugs %v", got)
	}
	if got := PlugsOf(PlaceRecord{}); got == nil || len(got) != 0 {
		t.Fatalf("no plug %#v", got)
	}
	if len(Plugs) != len(PlugSpellings) {
		t.Fatalf("every spelled plug is offered: %v", Plugs)
	}
}
