package parking_test

import (
	"errors"
	"fmt"
	"math"
	"slices"
	"testing"

	"github.com/mavrovde/viafrei-api/internal/domain/geo"
	"github.com/mavrovde/viafrei-api/internal/domain/parking"
	"github.com/mavrovde/viafrei-api/internal/testkit/req"
)

// A car park without a name says a street near it, looked up only where the
// page may show it, and the spaces along one street under one rule are one.
func TestACarParkWithoutANameSaysAStreetNearIt(t *testing.T) {
	req.Covers(t, "FR-PARK-002")
	name, blank, own, hill, dale := "Mitte", " ", "Ring", "Hügelweg", "Talweg"
	residents := parking.Rule{Who: []string{parking.WhoResidents}}
	at := func(lat float64) geo.Point { return geo.Point{Lat: lat, Lon: 9} }
	folded := func() []parking.OSMCarPark {
		return []parking.OSMCarPark{
			{ID: "named", Name: &name, At: at(50)},
			{ID: "own", Name: &blank, Street: &own, At: at(50)},
			{ID: "lot", At: at(50)},
			{ID: "lot2", At: at(50)},
			{ID: "k1", StreetSide: true, At: at(50)},
			{ID: "k2", StreetSide: true, At: at(50.001)},
			{ID: "k3", StreetSide: true, At: at(50.002), Rule: residents},
			{ID: "k4", StreetSide: true, At: at(50.02)},
			{ID: "k5", StreetSide: true, At: at(50), Street: &dale},
			{ID: "k6", StreetSide: true, At: at(50)},
		}
	}
	streets := map[float64]*string{50: &hill, 50.001: &hill, 50.002: &hill, 50.02: &hill}
	ask := func(list []parking.OSMCarPark, offset, limit int) (got []string, asked [][]geo.Point) {
		out, err := parking.OfStreets(list, offset, limit, func(at []geo.Point) ([]*string, error) {
			asked = append(asked, at)
			near := make([]*string, len(at))
			for i, p := range at {
				near[i] = streets[p.Lat]
			}
			return near, nil
		})
		if err != nil {
			t.Fatal(err)
		}
		for _, p := range out {
			got = append(got, fmt.Sprint(p.ID, " ", said(p.NearStreet)))
		}
		return got, asked
	}
	whole := []string{"named -", "own Ring", "lot Hügelweg", "lot2 Hügelweg", "k1 Hügelweg", "k3 Hügelweg", "k4 Hügelweg", "k5 Talweg"}
	for _, c := range []struct {
		offset, limit, asked, steps int
		want                        []string
	}{
		{0, 2, 0, 0, whole[:2]}, {0, 3, 1, 1, whole[:3]}, {2, 2, 1, 1, whole[2:4]}, {3, 1, 1, 1, whole[3:4]}, {4, 2, 4, 2, whole[4:6]}, {0, 50, 4, 1, whole},
	} {
		got, asked := ask(folded(), c.offset, c.limit)
		if n := len(slices.Concat(asked...)); n != c.asked || len(asked) != c.steps || !slices.Equal(got[c.offset:min(len(got), c.offset+c.limit)], c.want) {
			t.Errorf("from %d, %d: %q in %d look-ups, %d steps, want %q", c.offset, c.limit, got, n, len(asked), c.want)
		}
	}
	if _, err := parking.OfStreets(folded(), 0, 5, func([]geo.Point) ([]*string, error) { return nil, errors.New("no street") }); err == nil {
		t.Error("a failed look-up is answered")
	}
}

// A page of 20 asks for no more streets than it lists, and for spaces along
// streets already listed as far as it takes to fill it, in few steps; those
// close together are asked for once.
func TestHowManyStreetsAPageLooksUp(t *testing.T) {
	const page, read = 20, 80
	for name, c := range map[string]struct {
		kerb           bool
		apart          float64 // degrees between two places
		spaces         int     // along each street
		asked, steps   int
		listed, unread int
	}{
		"yards":                        {false, 0.0004, 1, page, 1, page, read - page},
		"spaces, each of a street":     {true, 0.0004, 1, page, 1, page, read - page},
		"spaces, two of each street":   {true, 0.0004, 2, 40, 2, page, read - 40},
		"spaces, four of each street":  {true, 0.0004, 4, read, 3, page, 0},
		"spaces, four close together":  {true, 0.0001, 4, 27, 3, page, 0},
		"spaces, all along one street": {true, 0.0001, read, 27, 3, 1, 0},
	} {
		var rows []parking.OSMCarPark
		for i := range read {
			rows = append(rows, parking.OSMCarPark{ID: fmt.Sprint(i), StreetSide: c.kerb, At: geo.Point{Lat: 50 + float64(i)*c.apart, Lon: 9}})
		}
		asked, steps := 0, 0
		got, err := parking.OfStreets(rows, 0, page, func(at []geo.Point) ([]*string, error) {
			near := make([]*string, len(at))
			for i, p := range at {
				street := fmt.Sprint("Weg ", int(math.Round((p.Lat-50)/c.apart))/c.spaces)
				near[i] = &street
			}
			asked, steps = asked+len(at), steps+1
			return near, nil
		})
		if err != nil || asked != c.asked || steps != c.steps || len(got) != c.listed+c.unread {
			t.Errorf("%s: %d look-ups in %d steps for %d entries (%v), want %+v", name, asked, steps, len(got), err, c)
		}
	}
}
