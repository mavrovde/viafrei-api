package roads

import (
	"encoding/json"
	"fmt"
	"math"
	"os"
	"testing"
	"time"
)

// aroundGolden is test/parity/around/golden.json: the platform's own around
// analysis on its synthetic motorway (test/parity/around/gen.mjs writes it;
// its header says how to regenerate it).
type aroundGolden struct {
	Fixture struct {
		Now  time.Time `json:"now"`
		Line []struct {
			Code     int     `json:"code"`
			Lat      float64 `json:"lat"`
			Lon      float64 `json:"lon"`
			Junction *int    `json:"junction"`
			Service  bool    `json:"service"`
			Name     string  `json:"name"`
		} `json:"line"`
		Junctions []struct {
			Code int     `json:"code"`
			Type string  `json:"type"`
			No   string  `json:"no"`
			Name string  `json:"name"`
			Land string  `json:"land"`
			Lat  float64 `json:"lat"`
			Lon  float64 `json:"lon"`
		} `json:"junctions"`
	} `json:"fixture"`
	Cases []struct {
		Name     string  `json:"name"`
		Pos      LatLon  `json:"pos"`
		RadiusKm float64 `json:"radiusKm"`
		How      string  `json:"how"`
		Dir      *string `json:"dir"`
		Parking  []struct {
			Name string  `json:"name"`
			Lat  float64 `json:"lat"`
			Lon  float64 `json:"lon"`
		} `json:"parking"`
		Jams []struct {
			Tail, Head LatLon
			LengthM    float64 `json:"lengthM"`
		} `json:"jams"`
		Around struct {
			OnRoad      bool    `json:"onRoad"`
			NearestOffM float64 `json:"nearestOffM"`
			Entry       *struct {
				J      int     `json:"j"`
				Metres float64 `json:"metres"`
			} `json:"entry"`
			Stretch, Piece *struct{ Lo, Hi int }
			Trip           *struct {
				Dir       string
				End, Jams int
				DelayS    int `json:"delayS"`
			}
			Items []struct {
				Kind   string  `json:"kind"`
				Name   *string `json:"name"`
				Along  float64 `json:"along"`
				Metres float64 `json:"metres"`
				Side   *string `json:"side"`
				J      *int    `json:"j"`
				Jam    *struct {
					Where    *string  `json:"where"`
					ToEndM   *float64 `json:"toEndM"`
					ToEndMin *int     `json:"toEndMin"`
					LastExit *int     `json:"lastExit"`
					LastRest *string  `json:"lastRest"`
					Dark     bool     `json:"dark"`
				} `json:"jam"`
			} `json:"items"`
		} `json:"around"`
	} `json:"cases"`
}

// parityM is how far a distance of the API may lie from the platform's: the
// two compute the same rule in float64, so only rounding differs.
const parityM = 0.01

// The around block answers the platform's figures on its own fixture: the
// placement, the entry, the stretch and the trip, and every item in its
// order with its kind, name, distances, side, junction and jam facts.
func TestMotorwayAroundOfMatchesThePlatform(t *testing.T) {
	raw, err := os.ReadFile("../../../test/parity/around/golden.json")
	if err != nil {
		t.Fatal(err)
	}
	var g aroundGolden
	if err := json.Unmarshal(raw, &g); err != nil {
		t.Fatal(err)
	}
	var reg Register
	for _, j := range g.Fixture.Junctions {
		no, land := j.No, j.Land
		reg.Junctions = append(reg.Junctions, RegisterJunction{Code: j.Code, No: &no, Name: j.Name, Type: j.Type, Lat: j.Lat, Lon: j.Lon, Land: &land})
	}
	var chain []RegisterPoint
	for _, p := range g.Fixture.Line {
		j := -1
		if p.Junction != nil {
			j = *p.Junction
		}
		chain = append(chain, RegisterPoint{Code: p.Code, Lat: p.Lat, Lon: p.Lon, Junction: j})
		if p.Service {
			reg.Services = append(reg.Services, ServicePoint{Code: p.Code, Name: p.Name, Lat: p.Lat, Lon: p.Lon})
		}
	}
	reg.Line = [][]RegisterPoint{chain}
	if len(g.Cases) != 5 {
		t.Fatalf("%d cases", len(g.Cases))
	}
	for _, c := range g.Cases {
		t.Run(c.Name, func(t *testing.T) {
			in := AroundInput{Register: reg, At: c.Pos, RadiusM: c.RadiusKm * 1000, Now: g.Fixture.Now, Set: DefaultAroundSettings()}
			if c.How == "ip" {
				in.AreaM = in.Set.IPAreaM
			}
			if c.Dir != nil {
				in.Dir = *c.Dir
			}
			for _, p := range c.Parking {
				in.Rows = append(in.Rows, AroundRow{Kind: AroundParking, Name: refOf(p.Name), Points: []LatLon{{p.Lat, p.Lon}}})
			}
			for k, j := range c.Jams {
				tail, head, l := j.Tail, j.Head, j.LengthM
				sig := jamRow("", nil, nil, 0).Signal
				in.Rows = append(in.Rows, AroundRow{Kind: AroundJam, ID: refOf(fmt.Sprint("j", k)), Points: []LatLon{tail}, Signal: sig,
					Jam: &AroundJamFacts{Tail: &tail, Head: &head, LengthM: &l}})
			}
			in.Rows = append(in.Rows, AroundServices(reg)...)
			a, ok := MotorwayAroundOf(in)
			if !ok {
				t.Fatal("not placed")
			}
			w := c.Around
			if a.OnRoad != w.OnRoad || math.Abs(a.Nearest.OffM-w.NearestOffM) > parityM {
				t.Errorf("placement: onRoad %v offM %.3f, platform %v %.3f", a.OnRoad, a.Nearest.OffM, w.OnRoad, w.NearestOffM)
			}
			switch {
			case (a.Entry == nil) != (w.Entry == nil):
				t.Errorf("entry %+v, platform %+v", a.Entry, w.Entry)
			case a.Entry != nil && (a.Entry.J != w.Entry.J || math.Abs(a.Entry.Metres-w.Entry.Metres) > parityM):
				t.Errorf("entry %+v, platform %+v", *a.Entry, *w.Entry)
			}
			spanEq := func(name string, got *Span, want *struct{ Lo, Hi int }) {
				if (got == nil) != (want == nil) || got != nil && (got.Lo != want.Lo || got.Hi != want.Hi) {
					t.Errorf("%s %+v, platform %+v", name, got, want)
				}
			}
			spanEq("stretch", a.Stretch, w.Stretch)
			spanEq("piece", a.Piece, w.Piece)
			if (a.Trip == nil) != (w.Trip == nil) || a.Trip != nil && (a.Trip.Dir != w.Trip.Dir || a.Trip.End != w.Trip.End || a.Trip.Jams != w.Trip.Jams || a.Trip.DelayS != w.Trip.DelayS) {
				t.Errorf("trip %+v, platform %+v", a.Trip, w.Trip)
			}
			if len(a.Items) != len(w.Items) {
				t.Fatalf("%d items, platform %d", len(a.Items), len(w.Items))
			}
			for n, i := range a.Items {
				x := w.Items[n]
				side := ""
				if x.Side != nil {
					side = *x.Side
				}
				j := -1
				if x.J != nil {
					j = *x.J
				}
				name := ""
				if i.Row.Name != nil && i.Row.Kind != AroundJam {
					name = *i.Row.Name
				}
				wantName := ""
				if x.Name != nil {
					wantName = *x.Name
				}
				if i.Row.Kind != x.Kind || name != wantName || math.Abs(i.Along-x.Along) > parityM || math.Abs(i.Metres-x.Metres) > parityM || i.Side != side || i.Junction != j {
					t.Errorf("item %d: %s %q along %.3f metres %.3f side %q j %d; platform %s %q %.3f %.3f %q %d",
						n, i.Row.Kind, name, i.Along, i.Metres, i.Side, i.Junction, x.Kind, wantName, x.Along, x.Metres, side, j)
				}
				if (i.Jam == nil) != (x.Jam == nil) {
					t.Errorf("item %d jam %+v, platform %+v", n, i.Jam, x.Jam)
					continue
				}
				if i.Jam == nil {
					continue
				}
				wj := x.Jam
				where, lastExit := "", -1
				if wj.Where != nil {
					where = *wj.Where
				}
				if wj.LastExit != nil {
					lastExit = *wj.LastExit
				}
				if i.Jam.Where != where || i.Jam.LastExit != lastExit || i.Jam.Dark != wj.Dark || (i.Jam.ToEndM == nil) != (wj.ToEndM == nil) ||
					i.Jam.ToEndM != nil && math.Abs(*i.Jam.ToEndM-*wj.ToEndM) > parityM || (i.Jam.ToEndMin == nil) != (wj.ToEndMin == nil) ||
					i.Jam.ToEndMin != nil && *i.Jam.ToEndMin != *wj.ToEndMin || (i.Jam.LastRest == nil) != (wj.LastRest == nil) ||
					i.Jam.LastRest != nil && *i.Jam.LastRest != *wj.LastRest {
					t.Errorf("item %d jam %+v, platform %+v", n, *i.Jam, *wj)
				}
			}
		})
	}
}
