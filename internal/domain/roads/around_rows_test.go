package roads

import (
	"errors"
	"slices"
	"testing"
	"time"

	"github.com/mavrovde/viafrei-api/internal/domain/ampel"
	"github.com/mavrovde/viafrei-api/internal/domain/geo"
	"github.com/mavrovde/viafrei-api/internal/domain/weather"
)

func TestAroundLayerRows(t *testing.T) {
	op, name := "Op", "Site"
	stops := AroundStops([]ExitStop{{Kind: StopCharging, ID: "c", Name: &name, Operator: &op, Family: "f1"},
		{Kind: StopCharging, ID: "d", Name: &name}, {Kind: StopParking, ID: "p"}})
	if *stops[0].Name != "Op" || *stops[1].Name != "Site" || stops[2].Name != nil || !slices.Equal(stops[0].Credits, []string{"f1"}) {
		t.Fatalf("stop names %+v", stops)
	}
	cams := AroundCameraRows(Webcams{Items: []Webcam{{WebcamRow: WebcamRow{Family: "hh_verkehrskameras", ID: "k1", Label: "Cam", Location: geo.Point{Lat: 50, Lon: 9}}}}})
	if len(cams) != 1 || cams[0].Kind != AroundCamera || *cams[0].Name != "Cam" || cams[0].Credits[0] != "hh_verkehrskameras" {
		t.Fatalf("cameras %+v", cams)
	}
	cls := func(c int) *int { return &c }
	past, now1, next := aroundNow.Add(-time.Hour), aroundNow, aroundNow.Add(time.Hour)
	st := func(id string, hours ...weather.RoadHour) PlacedStation {
		return PlacedStation{RoadStation: weather.RoadStation{ID: id, Name: id, Family: "rs", ForecastFamily: "rf", Location: geo.Point{Lat: 50, Lon: 9}, Hours: hours}}
	}
	rows, slip := AroundStationRows(RoadWeather{Stations: []PlacedStation{
		st("now-slippery", weather.RoadHour{ValidAt: now1, Class: cls(4)}),
		st("later-slippery", weather.RoadHour{ValidAt: past, Class: cls(6)}, weather.RoadHour{ValidAt: now1, Class: cls(1)}, weather.RoadHour{ValidAt: next, Class: cls(3)}),
		st("dry", weather.RoadHour{ValidAt: now1}),
		st("over", weather.RoadHour{ValidAt: past, Class: cls(5)}),
	}}, aroundNow)
	if len(rows) != 3 || rows[0].Signal == nil || rows[0].Signal.Kind != ampel.SignalSlippery || rows[1].Signal != nil || rows[2].Signal != nil ||
		len(slip) != 2 || !slices.Equal(rows[0].Credits, []string{"rs", "rf"}) || rows[0].Kind != AroundRoadWeather {
		t.Fatalf("stations %+v %v", rows, slip)
	}
	d := 600
	place := "bei X"
	msgs := AroundMessageRows(Messages{Items: []AlongMessage{
		{Kind: "jam", Title: "Stau", DelayS: &d, Place: &place, At: &geo.Point{Lat: 50, Lon: 9}, ByCode: true, Credits: []string{"pol"}},
		{Kind: "closure", Title: "Sperrung", At: &geo.Point{Lat: 50, Lon: 9}},
		{Kind: "jam", Title: "unplaced"},
		{Kind: "recommendation", Title: "Umleitung", At: &geo.Point{Lat: 50, Lon: 9}},
	}}, Bridges{Items: []Bridge{
		{Family: "br", Name: "Brücke", State: string(ampel.BridgeClosed), At: &geo.Point{Lat: 50, Lon: 9}, ByCode: true},
		{Family: "br", Name: "Offen", At: &geo.Point{Lat: 50, Lon: 9}},
		{Family: "br", Name: "unplaced"},
	}})
	if len(msgs) != 5 || msgs[0].Kind != AroundMessage || msgs[0].Signal.Kind != ampel.SignalJam || msgs[1].Signal.Kind != ampel.SignalClosure ||
		msgs[2].Kind != AroundMessage || msgs[2].Signal != nil || msgs[3].Kind != AroundBridge || msgs[3].Signal.Kind != ampel.SignalBridgeWind || msgs[4].Signal != nil || msgs[0].Credits[0] != "pol" {
		t.Fatalf("messages %+v", msgs)
	}
	if !msgs[0].ByCode || msgs[1].ByCode || !msgs[3].ByCode || msgs[4].ByCode {
		t.Errorf("placed by a code: %+v", msgs)
	}
	for _, k := range []string{AroundClosure, AroundRoadworks, AroundJam, AroundWarning} {
		if !AroundOperatorKind(k) {
			t.Errorf("%s is the operator's", k)
		}
	}
	if AroundOperatorKind(AroundMessage) {
		t.Error("a message is not the operator's")
	}
	ended := aroundNow.Add(-time.Minute)
	if ws := AroundDWDRows([]AroundDWDWarning{{Event: "NEBEL", To: &ended}, {Event: "NEBEL", To: &next}}, aroundNow); ws[0].Signal != nil || ws[1].Signal == nil {
		t.Fatalf("ended warning %+v", ws)
	}
}

func TestAroundSightAndLands(t *testing.T) {
	reg := exitWorld()
	he, by := "06", "09"
	reg.Junctions[1].Land, reg.Junctions[2].Land, reg.Junctions[3].Land = &he, &he, &by
	road := []string{"05"}
	cases := []struct {
		a    Around
		want []string
	}{
		{Around{Stretch: &Span{Lo: 1, Hi: 3}}, []string{"06", "09"}},
		{Around{Stretch: &Span{Lo: 0, Hi: 0}}, road},
		{Around{Entry: &AroundReach{J: 3}}, []string{"09"}},
		{Around{Entry: &AroundReach{J: 0}}, road},
		{Around{}, road},
	}
	for _, c := range cases {
		if got := AroundLands(reg, c.a, road); !slices.Equal(got, c.want) {
			t.Errorf("lands %+v: %v, want %v", c.a, got, c.want)
		}
	}
	s := AroundSight(ampel.SightFresh, true, []PoliceSight{{Land: "06", Sight: ampel.SightFresh}}, []string{"06", "09"})
	if len(s) != 4 || s[1].State != ampel.SightFresh || s[2] != (ampel.SightEntry{Group: ampel.GroupMessages, State: ampel.SightFresh, Land: "06"}) || s[3].State != ampel.SightMissing {
		t.Fatalf("sight %+v", s)
	}
	if s := AroundSight(ampel.SightStale, false, nil, nil); len(s) != 3 || s[0].State != ampel.SightStale || s[1].State != ampel.SightMissing || s[2].State != ampel.SightMissing || s[2].Land != "" {
		t.Fatalf("no lands %+v", s)
	}
	read, old := aroundNow.Add(-time.Minute), aroundNow.Add(-time.Hour)
	live := ExitLiveInput{Summary: &ExitSummary{ReadAt: &read, Tick: &read, Closures: 1}}
	quiet := ExitLiveInput{Summary: &ExitSummary{ReadAt: &read}}
	stale := ExitLiveInput{Summary: &ExitSummary{ReadAt: &old}}
	for _, c := range []struct {
		ok   bool
		err  error
		in   ExitLiveInput
		want ampel.Sight
	}{
		{true, nil, live, ampel.SightFresh}, {true, nil, quiet, ampel.SightFresh}, {true, nil, stale, ampel.SightStale},
		{true, nil, ExitLiveInput{}, ampel.SightMissing}, {false, nil, live, ampel.SightMissing}, {true, errors.New("x"), live, ampel.SightMissing},
	} {
		if got := OperatorSight(c.ok, c.err, c.in, aroundNow, 30*time.Minute); got != c.want {
			t.Errorf("operator %+v: %s, want %s", c, got, c.want)
		}
	}
}

func TestMotorwayAroundOfIPArea(t *testing.T) {
	// 1.5 km off the line: on the road as a point, off it as an IP area.
	in := aroundIn(LatLon{50.1, 9.021}, 25000)
	if a, _ := MotorwayAroundOf(in); !a.OnRoad {
		t.Fatalf("point %+v", a.Nearest)
	}
	in.AreaM = in.Set.IPAreaM
	if a, _ := MotorwayAroundOf(in); a.OnRoad {
		t.Fatalf("ip area %+v", a.Nearest)
	}
}
