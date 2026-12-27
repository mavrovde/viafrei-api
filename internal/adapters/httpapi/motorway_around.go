package httpapi

import (
	"cmp"
	"context"
	"math"
	"strconv"
	"strings"

	"github.com/danielgtaylor/huma/v2"

	"github.com/mavrovde/viafrei-api/internal/app/features"
	"github.com/mavrovde/viafrei-api/internal/domain/geo"
	"github.com/mavrovde/viafrei-api/internal/domain/mapframe"
	"github.com/mavrovde/viafrei-api/internal/domain/roads"
)

// MotorwayAroundInput is the request of getMotorwayAround.
type MotorwayAroundInput struct {
	Road      string `path:"road" maxLength:"4" pattern:"^A[1-9][0-9]{0,2}$" example:"A3" doc:"The motorway, as listMotorways names it."`
	At        string `query:"at" required:"true" pattern:"^(ags:[0-9]{8}|-?[0-9]{1,3}(\\.[0-9]+)?,-?[0-9]{1,3}(\\.[0-9]+)?)$" example:"48.985,12.06" doc:"The position: a point on the rounded cell grid (lat,lon; 0.005 degrees of latitude, 0.0075 of longitude), as listMotorways at takes it, or a chosen Gemeinde by its AGS (ags:<8 digits>), answered around its centroid. A finer position is refused. It answers this request only: never stored, never logged."`
	RadiusM   int    `query:"radius_m" minimum:"1000" maximum:"100000" multipleOf:"1000" doc:"The radius in metres, whole kilometres within roads.around_radius_min_m and roads.around_radius_max_m (1 to 100 km by default; outside them a 400): a row belongs to it when it lies within it both along the road from the anchor and as the crow flies from the position. Default roads.around_radius_default_m, 25 km by default."`
	FromExit  string `query:"from_exit" pattern:"^58:1:[0-9]{1,6}$" example:"58:1:10519" doc:"An end of the stretch the address chose, by the id listMotorways gives a junction; the trip ends at it. Alone: the stretch to the road's last junction."`
	ToExit    string `query:"to_exit" pattern:"^58:1:[0-9]{1,6}$" example:"58:1:10522" doc:"The other end of the stretch, as from_exit. Alone: the stretch from the road's first junction."`
	Direction string `query:"direction" enum:"north,east,south,west,both" doc:"The carriageway the address chose, by its compass word: the carriageway towards the road's last junction is the compass of the line from its first junction to its last, by the larger of the two differences, its opposite the other one. A perpendicular word, both, or none: no carriageway (no trip, the lamp counts both sides)."`
	How       string `query:"how" enum:"browser,ip,manual,saved" default:"manual" doc:"How the position was found: browser (the device's location), ip (an IP lookup: an area of roads.around_ip_area_m around the point, 5 km by default, on the road only when all of it lies within roads.around_on_road_m of the line), manual (chosen on the map) or saved. Only ip changes the answer, as the platform's motorway page reads it."`
	road      string
	at        *roads.LatLon
	ags       string
}

// Resolve reads the road and the position.
func (in *MotorwayAroundInput) Resolve(huma.Context) []error {
	in.road = roads.Canonical(in.Road)
	if ags, ok := strings.CutPrefix(in.At, "ags:"); ok {
		in.ags = ags
		return nil
	}
	p, err := geo.ParsePoint(in.At)
	if err == nil && !roads.OnCellGrid(roads.LatLon{Lat: p.Lat, Lon: p.Lon}) {
		err = errOffCellGrid
	}
	if err != nil {
		return []error{&huma.ErrorDetail{Location: "query.at", Message: err.Error(), Value: in.At}}
	}
	in.at = &roads.LatLon{Lat: p.Lat, Lon: p.Lon}
	return nil
}

// AroundPlaceOut is the place the block is answered for.
type AroundPlaceOut struct {
	Name    string `json:"name" doc:"The town of the junction nearest the position, else that junction's name; a chosen Gemeinde's name; empty when none is named."`
	Picked  bool   `json:"picked" doc:"true: asked with an ags: key, a place the visitor chose; false: a cell, the person's own position."`
	Outside bool   `json:"outside" doc:"The position may lie outside Germany (a cell the national boundary does not hold)."`
}

// AroundSpot is the line's nearest point to the position.
type AroundSpot struct {
	Lat  float64 `json:"lat"`
	Lon  float64 `json:"lon"`
	OffM int     `json:"offM" minimum:"0" doc:"Its distance from the position, in metres."`
}

// AroundExitM is a junction and how far it lies, as the crow flies.
type AroundExitM struct {
	ExitID string `json:"exitId" doc:"The junction, by the id listMotorways gives it."`
	Metres int    `json:"metres" minimum:"0"`
}

// AroundExit is a junction.
type AroundExit struct {
	ExitID string `json:"exitId" doc:"The junction, by the id listMotorways gives it."`
}

// AroundSpan is a stretch of junctions.
type AroundSpan struct {
	FromExit string `json:"fromExit"`
	ToExit   string `json:"toExit"`
}

// AroundOther is a different motorway nearer to the position.
type AroundOther struct {
	Road      string `json:"road"`
	DistanceM int    `json:"distanceM" minimum:"0" doc:"Its overview line's distance from the position (2 km simplified lines), in metres."`
}

// AroundTrip is "Ihre Fahrt".
type AroundTrip struct {
	Direction string `json:"direction" doc:"The direction as asked."`
	EndExit   string `json:"endExit" doc:"The end of the asked stretch, or of the road, in that direction."`
	Jams      int    `json:"jams" minimum:"0" doc:"The jams on that carriageway the trip still meets: the one the position is in, and each whose end lies between the anchor and the trip's end."`
	DelayS    int    `json:"delayS" minimum:"0" doc:"Their delays summed, in seconds."`
}

// AroundReason is one reason of the lamp.
type AroundReason struct {
	Reason string `json:"reason" doc:"As getMotorwayConditions names a reason."`
	Lamp   string `json:"lamp" enum:"green,amber,red"`
	Count  int    `json:"count" minimum:"1"`
}

// AroundLamp is the Ampel for the position, radius and direction.
type AroundLamp struct {
	Lamp    string         `json:"lamp" enum:"green,amber,red"`
	Reasons []AroundReason `json:"reasons"`
}

// AroundJamWeather is weather on a jam's stretch.
type AroundJamWeather struct {
	Hazard *string `json:"hazard" nullable:"true" enum:"fog,ice,gusts,rain" doc:"The road hazard named; null when the warning names none."`
	Source string  `json:"source" enum:"dwd,road" doc:"dwd: an official warning whose area holds the stretch; road: a road-weather station forecasting a slippery road on it."`
}

// AroundJam is what a jam means to the position.
type AroundJam struct {
	DelayS   *int              `json:"delayS" nullable:"true" doc:"The delay as published, in seconds."`
	LengthM  *int              `json:"lengthM" nullable:"true" doc:"The length from its extent, in metres."`
	Weather  *AroundJamWeather `json:"weather" doc:"Weather on its stretch: from 2 km before its end to its head."`
	Dark     bool              `json:"dark" doc:"After sunset or before sunrise at its end."`
	Where    *string           `json:"where" nullable:"true" enum:"in,ahead,behind,other" doc:"in: the position lies in it; ahead; behind; other: the opposite carriageway; null when its carriageway cannot be told."`
	LastExit *string           `json:"lastExit" nullable:"true" doc:"Ahead: the last Anschlussstelle before its end."`
	LastRest *string           `json:"lastRest" nullable:"true" doc:"Ahead: the last rest area's name before its end."`
	ToEndM   *int              `json:"toEndM" nullable:"true" doc:"Ahead: metres along the road to its end."`
	ToEndMin *int              `json:"toEndMin" nullable:"true" doc:"Ahead: minutes to its end at 100 km/h, at least 1."`
}

// AroundItemOut is one row around the position.
type AroundItemOut struct {
	Kind                string         `json:"kind" enum:"closure,roadworks,jam,warning,parking,charging,service,camera,roadWeather,dwd,message,bridge"`
	ID                  *string        `json:"id" nullable:"true" doc:"The row's key as the motorway page's own reads name it: the situation id of getMotorwayConditions, the site id of listMotorwayParking and listMotorwayCharging; null for a service area and a DWD warning."`
	Name                *string        `json:"name" nullable:"true" doc:"A service area's name, a DWD warning's event, a message's title (empty when it has none), a bridge's name; else null."`
	NameBy              *string        `json:"nameBy,omitempty" enum:"viafrei" doc:"viafrei: a bridge's name is ViaFrei's own word, as listMotorwayAlong says it. Absent for a publisher's."`
	Along               int            `json:"along" doc:"Signed metres along the road from the anchor: positive towards the road's last junction."`
	DistanceM           int            `json:"distanceM" minimum:"0"`
	Side                *string        `json:"side" nullable:"true" enum:"pos,neg" doc:"null at the anchor."`
	ExitID              *string        `json:"exitId" nullable:"true" doc:"Its nearest junction within 15 km."`
	Location            Position       `json:"location" doc:"The row's own point (of a folded row's copies, the one nearest the anchor); a jam at its end."`
	PositionApproximate bool           `json:"positionApproximate,omitempty" doc:"true when location is the point of the location code (TMC) the publisher gives, not a place it states: the position is approximate. Absent otherwise. Additive."`
	Jam                 *AroundJam     `json:"jam"`
	Situation           *RoadSituation `json:"situation" doc:"A closure, roadworks, jam or warning of the road operator: its situation as getMotorwayConditions states it; null for any other row, or when the situation is no longer held."`
}

// AroundCrossingExit is the other road's junction at an interchange.
type AroundCrossingExit struct {
	ExitID string  `json:"exitId"`
	Number *string `json:"number" nullable:"true"`
	Name   string  `json:"name"`
}

// AroundCrossingOut is one interchange inside the radius.
type AroundCrossingOut struct {
	Road      string              `json:"road" doc:"The other motorway."`
	ExitID    string              `json:"exitId" doc:"This road's junction there."`
	Lamp      *string             `json:"lamp" nullable:"true" enum:"green,amber,red" doc:"The other motorway's lamp at its point there, as listMotorwayCrossings judges it; null unread."`
	Location  Position            `json:"location"`
	OtherExit *AroundCrossingExit `json:"otherExit" doc:"The other road's junction there; null when none is named."`
	LampStale bool                `json:"lampStale" doc:"true when the road operator's reading of the other motorway is not fresh: the platform then shows its lamp grey, no longer current, and lamp is null."`
}

// AroundRelated is a motorway related to the road that it does not cross,
// linked as a crossing is.
type AroundRelated struct {
	Kind      string               `json:"kind" enum:"spur,joins,bridge,bridged" doc:"spur: the other motorway branches off this road here; joins: this road branches off it; bridge: the other carries the traffic across this road's interruption; bridged: this road carries the other's across its interruption."`
	Road      string               `json:"road" doc:"The other motorway."`
	ExitID    string               `json:"exitId" doc:"This road's junction nearest the contact."`
	Lamp      *string              `json:"lamp" nullable:"true" enum:"green,amber,red" doc:"The other motorway's lamp at its junction there, judged as a crossing's; null unread or with no junction there."`
	Location  Position             `json:"location" doc:"The junction here."`
	OtherExit *AroundCrossingExit  `json:"otherExit" doc:"The other motorway's junction nearest the contact; null when it has none named."`
	LampStale bool                 `json:"lampStale" doc:"true when the road operator's reading of the other motorway is not fresh: the platform then shows its lamp grey, no longer current, and lamp is null."`
	Gap       []AroundCrossingExit `json:"gap" nullable:"true" minItems:"2" maxItems:"2" doc:"bridge and bridged: the junctions at the interruption's two ends, as the interrupted motorway names them; null for spur and joins."`
}

// AroundFrameOut is the map's view box in the maps' km frame.
type AroundFrameOut struct {
	X float64 `json:"x"`
	Y float64 `json:"y"`
	W float64 `json:"w"`
	H float64 `json:"h"`
}

// AroundLinePt is a point of the road's line.
type AroundLinePt struct {
	Lat      float64 `json:"lat"`
	Lon      float64 `json:"lon"`
	Junction bool    `json:"junction" doc:"true at a junction's point."`
}

// FramePoint is a point in the maps' km frame.
type FramePoint struct {
	X float64 `json:"x"`
	Y float64 `json:"y"`
}

// AroundTownOut is a Gemeinde in the frame.
type AroundTownOut struct {
	Name string  `json:"name"`
	X    float64 `json:"x"`
	Y    float64 `json:"y"`
	Pop  int     `json:"pop" minimum:"1" doc:"Its rank only, largest first: the count of the towns from it to the last. The population is never answered."`
}

// AroundNetworkOut is another motorway cut to the frame.
type AroundNetworkOut struct {
	Road   string         `json:"road"`
	Chains [][]FramePoint `json:"chains"`
}

// AroundStreetClass is one class of the frame's streets.
type AroundStreetClass struct {
	Cls int    `json:"cls" minimum:"1" maximum:"6" doc:"1 motorway … 6 residential."`
	D   string `json:"d" doc:"Absolute path data in the frame."`
}

// AroundStreets are the frame's streets.
type AroundStreets struct {
	Classes []AroundStreetClass `json:"classes"`
}

// AroundContextOut is the map's context.
type AroundContextOut struct {
	Towns   []AroundTownOut    `json:"towns" doc:"The Gemeinden whose point lies in the frame, largest first."`
	Network []AroundNetworkOut `json:"network" doc:"Every other motorway's chains cut to the frame."`
	Streets *AroundStreets     `json:"streets" doc:"The frame's OpenStreetMap streets; null when the key may not read them."`
}

// AroundBorder is one kind of VG250 border cut to the frame.
type AroundBorder struct {
	Kind string         `json:"kind" enum:"staat,land,kreis"`
	Runs [][]FramePoint `json:"runs"`
}

// AroundMap is the zoomed map.
type AroundMap struct {
	Frame   AroundFrameOut    `json:"frame" doc:"The view box in the maps' frame, km east and south of its origin (EPSG:25832, E 280 km, N 6110 km): the radius around the anchor plus a tenth, grown off the road to hold the position plus a tenth of the radius."`
	Line    [][]AroundLinePt  `json:"line" doc:"The road's location-code chains within 15 km of the frame, a break wherever a chain breaks."`
	Context *AroundContextOut `json:"context" doc:"null when the key may read no town."`
	VG250   []AroundBorder    `json:"vg250" doc:"Below a radius of 25 km: VG250's national, Land and Kreis border lines cut to the frame (credited bkg_vg250); from 25 km empty, where the client draws VG2500."`
}

// MotorwayAroundData is the data of getMotorwayAround.
type MotorwayAroundData struct {
	Place     AroundPlaceOut      `json:"place"`
	At        Position            `json:"at" doc:"The cell's point, or the Gemeinde's."`
	RadiusM   int                 `json:"radiusM"`
	OnRoad    bool                `json:"onRoad" doc:"The position lies on the road's line (within 2 km): the anchor is the position's spot on it; else the anchor is the junction to join."`
	Nearest   AroundSpot          `json:"nearest"`
	Anchor    Position            `json:"anchor"`
	Entry     *AroundExitM        `json:"entry" doc:"Off the road: the Anschlussstelle to join, crow-flies metres."`
	Near      *AroundExit         `json:"near" doc:"The junction nearest the position within 15 km (off the road: the entry)."`
	Next      *AroundExitM        `json:"next" doc:"On the road: the next Anschlussstelle in the asked direction, else the nearest."`
	Piece     *AroundSpan         `json:"piece" doc:"A motorway held in pieces: the piece the anchor lies on."`
	Other     *AroundOther        `json:"other" doc:"A different motorway more than 2 km nearer to the position."`
	Stretch   *AroundSpan         `json:"stretch" doc:"The radius as a stretch: the first and last junction within it."`
	Trip      *AroundTrip         `json:"trip" doc:"Null when no carriageway is asked."`
	Lamp      AroundLamp          `json:"lamp"`
	Items     []AroundItemOut     `json:"items" doc:"Every row within the radius in the block's order (the jam the position is in, jams ahead with weather, jams ahead, other jams with weather, then by distance), at most roads.around_list_max. A parking site never takes the place of a closure, works, a jam or a warning of the road operator."`
	Counts    map[string]int      `json:"counts" doc:"The items of each kind, every one, also past the list's length."`
	Crossings []AroundCrossingOut `json:"crossings"`
	Related   []AroundRelated     `json:"related" doc:"The motorways related to the road that it does not cross (a spur, the road it branches off, a bridge across an interruption), as the platform's motorway page lists them after its crossings: one per other motorway, by kind, then road; every one, inside the radius or not, as the platform sends them."`
	Map       AroundMap           `json:"map"`
}

// MotorwayAroundEnvelope is the enveloped answer of getMotorwayAround.
type MotorwayAroundEnvelope struct {
	Data  MotorwayAroundData `json:"data"`
	Meta  DataMeta           `json:"meta"`
	Links Links              `json:"links"`
}

// MotorwayAroundOutput is the response of getMotorwayAround.
type MotorwayAroundOutput struct {
	CacheControl string `header:"Cache-Control"`
	Body         MotorwayAroundEnvelope
}

func registerMotorwayAround(api huma.API, s *server, op huma.Operation) {
	op.Summary = "Where is a position against a motorway, and what lies around it?"
	op.Description = "The motorway page's \"around you\" block for one position: where it stands against the road (on it, or the Anschlussstelle to join), and every row within the radius both along the road from that anchor and as the crow flies from the position: the road operator's closures, roadworks, jams and warnings, the parking sites and chargers the map may draw, the location code list's service areas and the DWD warnings on the road, with the lamp over those ahead in the asked direction, the road's interchanges inside the radius, and the zoomed map's frame, line, context and VG250 borders. A position is answered private, no-store, and never logged. A road the register does not hold, or a Gemeinde key no Gemeinde holds, is not-found. Needs the scope roads."
	featureResponses(api, &op, "The operation is switched off on this instance (feature-disabled), the road register holds no such motorway, or no German place holds the key (not-found).")
	huma.Register(api, op, func(ctx context.Context, in *MotorwayAroundInput) (*MotorwayAroundOutput, error) {
		if err := s.featuresOff(ctx); err != nil {
			return nil, err
		}
		radius, ok := AroundRadius(s.cfg.Roads, in.RadiusM)
		if lo, hi := s.cfg.Roads.AroundRadiusMinM, s.cfg.Roads.AroundRadiusMaxM; !ok {
			return nil, outOfBounds(ctx, "query.radius_m", "expected radius_m to be within "+strconv.Itoa(lo)+" and "+strconv.Itoa(hi)+" (roads.around_radius_min_m, roads.around_radius_max_m)")
		}
		a, err := s.features.MotorwayAround(ctx, principalFrom(ctx).Key, features.AroundQuery{Road: in.road, At: in.at, AGS: in.ags,
			RadiusM: radius, FromExit: in.FromExit, ToExit: in.ToExit, Direction: in.Direction, IP: in.How == "ip"})
		if err != nil {
			return nil, s.featureProblem(ctx, err)
		}
		if a.LiveFailed != nil {
			s.log.WarnContext(ctx, "the road operator's lists of a motorway's around block did not answer; they read as unread", "requestId", RequestIDFrom(ctx), "road", a.Road, "error", a.LiveFailed)
			noteDegraded(ctx)
		}
		return &MotorwayAroundOutput{CacheControl: noStore, Body: MotorwayAroundEnvelope{Data: aroundData(a),
			Meta: s.answerMeta(ctx, a.Meta), Links: s.selfLink(ctx)}}, nil
	})
}

// exitIDOf is the id of the register's junction at index j; nil for -1.
func exitIDOf(reg roads.Register, j int) *string {
	if j < 0 {
		return nil
	}
	id := "58:1:" + strconv.Itoa(reg.Junctions[j].Code)
	return &id
}

func whole(v float64) int { return int(math.Round(v)) }

func framePts(pts []mapframe.Pt) []FramePoint {
	out := make([]FramePoint, len(pts))
	for i, p := range pts {
		out[i] = FramePoint{X: p.X, Y: p.Y}
	}
	return out
}

func wordOrNil(s string) *string {
	if s == "" {
		return nil
	}
	return &s
}

// aroundData is the answer as served.
func aroundData(a features.MotorwayAroundAnswer) MotorwayAroundData {
	reg, ar := a.Register, a.Around
	span := func(s *roads.Span) *AroundSpan {
		if s == nil {
			return nil
		}
		return &AroundSpan{FromExit: *exitIDOf(reg, s.Lo), ToExit: *exitIDOf(reg, s.Hi)}
	}
	exitM := func(r *roads.AroundReach) *AroundExitM {
		if r == nil {
			return nil
		}
		return &AroundExitM{ExitID: *exitIDOf(reg, r.J), Metres: whole(r.Metres)}
	}
	d := MotorwayAroundData{
		Place: AroundPlaceOut(a.Place), At: Position{Lat: a.At.Lat, Lon: a.At.Lon}, RadiusM: a.RadiusM, OnRoad: ar.OnRoad,
		Nearest: AroundSpot{Lat: ar.Nearest.At.Lat, Lon: ar.Nearest.At.Lon, OffM: whole(ar.Nearest.OffM)},
		Anchor:  Position{Lat: ar.Anchor.At.Lat, Lon: ar.Anchor.At.Lon},
		Entry:   exitM(ar.Entry), Next: exitM(ar.Next), Piece: span(ar.Piece), Stretch: span(ar.Stretch),
		Lamp:  AroundLamp{Lamp: string(a.Account.Lamp), Reasons: []AroundReason{}},
		Items: []AroundItemOut{}, Counts: roads.AroundCounts(ar.Items), Crossings: []AroundCrossingOut{}, Related: []AroundRelated{},
		Map: AroundMap{Frame: AroundFrameOut{X: a.Frame.X, Y: a.Frame.Y, W: a.Frame.W, H: a.Frame.H}, Line: [][]AroundLinePt{}, VG250: []AroundBorder{}},
	}
	if id := exitIDOf(reg, ar.Near); id != nil {
		d.Near = &AroundExit{ExitID: *id}
	}
	if a.Other != nil {
		d.Other = &AroundOther{Road: a.Other.Road, DistanceM: whole(a.Other.Metres)}
	}
	if t := ar.Trip; t != nil {
		d.Trip = &AroundTrip{Direction: a.Dir, EndExit: *exitIDOf(reg, t.End), Jams: t.Jams, DelayS: t.DelayS}
	}
	for _, r := range a.Account.Reasons {
		d.Lamp.Reasons = append(d.Lamp.Reasons, AroundReason{Reason: string(r.Reason), Lamp: string(r.Lamp), Count: r.Count})
	}
	for _, i := range ar.Listed(a.ListMax) {
		item := aroundItem(reg, i)
		if v, ok := a.Situations[*cmp.Or(i.Row.ID, new(string))]; ok {
			sit := roadSituation(v)
			item.Situation = &sit
		}
		d.Items = append(d.Items, item)
	}
	for _, c := range a.Crossings {
		for _, o := range c.Roads {
			if o.Road == a.Road {
				continue
			}
			out := AroundCrossingOut{Road: o.Road, ExitID: c.Junction.ID, Location: Position{Lat: c.Junction.Lat, Lon: c.Junction.Lon}}
			if o.Lamp != nil && !o.Stale {
				l := string(*o.Lamp)
				out.Lamp = &l
			}
			out.LampStale = o.Lamp != nil && o.Stale
			if o.Judged() {
				out.OtherExit = &AroundCrossingExit{ExitID: o.At.ID, Number: o.At.Number, Name: o.At.Name}
			}
			d.Crossings = append(d.Crossings, out)
		}
	}
	d.Related = aroundRelated(a.Related)
	for _, run := range a.Line {
		pts := make([]AroundLinePt, len(run))
		for i, p := range run {
			pts[i] = AroundLinePt(p)
		}
		d.Map.Line = append(d.Map.Line, pts)
	}
	if c := a.Context; c != nil {
		out := &AroundContextOut{Towns: []AroundTownOut{}, Network: []AroundNetworkOut{}}
		for _, t := range c.Towns {
			out.Towns = append(out.Towns, AroundTownOut{Name: t.Name, X: t.At.X, Y: t.At.Y, Pop: t.Rank})
		}
		for _, n := range c.Network {
			chains := make([][]FramePoint, len(n.Chains))
			for i, ch := range n.Chains {
				chains[i] = framePts(ch)
			}
			out.Network = append(out.Network, AroundNetworkOut{Road: n.Road, Chains: chains})
		}
		if c.Streets != nil {
			out.Streets = &AroundStreets{Classes: []AroundStreetClass{}}
			for _, cl := range c.Streets {
				if cl.D != nil {
					out.Streets.Classes = append(out.Streets.Classes, AroundStreetClass{Cls: cl.Class, D: *cl.D})
				}
			}
		}
		d.Map.Context = out
	}
	for _, k := range a.VG250 {
		runs := make([][]FramePoint, len(k.Runs))
		for i, r := range k.Runs {
			runs[i] = framePts(r)
		}
		d.Map.VG250 = append(d.Map.VG250, AroundBorder{Kind: k.Kind, Runs: runs})
	}
	return d
}

// aroundItem is one row as served.
func aroundItem(reg roads.Register, i roads.AroundItem) AroundItemOut {
	out := AroundItemOut{Kind: i.Row.Kind, ID: i.Row.ID, Name: i.Row.Name, NameBy: optional(i.Row.NameBy), Along: whole(i.Along), DistanceM: whole(i.Metres),
		Side: wordOrNil(i.Side), ExitID: exitIDOf(reg, i.Junction), Location: Position{Lat: i.At.Lat, Lon: i.At.Lon}, PositionApproximate: i.Row.ByCode}
	if i.Jam == nil {
		return out
	}
	j := &AroundJam{Dark: i.Jam.Dark, Where: wordOrNil(i.Jam.Where), LastExit: exitIDOf(reg, i.Jam.LastExit), LastRest: i.Jam.LastRest, ToEndMin: i.Jam.ToEndMin}
	if f := i.Row.Jam; f != nil {
		j.DelayS = f.DelayS
		if f.LengthM != nil {
			l := whole(*f.LengthM)
			j.LengthM = &l
		}
	}
	if w := i.Jam.Weather; w != nil {
		j.Weather = &AroundJamWeather{Hazard: wordOrNil(w.Hazard), Source: w.Source}
	}
	if i.Jam.ToEndM != nil {
		m := whole(*i.Jam.ToEndM)
		j.ToEndM = &m
	}
	out.Jam = j
	return out
}

// aroundRelated states the motorways related to a road, as the around
// answer and the crossings card list them; empty, never nil, when none is.
func aroundRelated(rs []roads.Related) []AroundRelated {
	out := []AroundRelated{}
	for _, e := range rs {
		r := AroundRelated{Kind: string(e.Kind), Road: e.Road, ExitID: "58:1:" + strconv.Itoa(e.Here.Code), Location: Position{Lat: e.Here.Lat, Lon: e.Here.Lon}}
		if e.Lamp != nil && !e.Stale {
			l := string(*e.Lamp)
			r.Lamp = &l
		}
		r.LampStale = e.Lamp != nil && e.Stale
		if e.Judged() {
			r.OtherExit = &AroundCrossingExit{ExitID: "58:1:" + strconv.Itoa(e.There.Code), Number: e.There.No, Name: e.There.Name}
		}
		if e.Gap != nil {
			for _, j := range e.Gap {
				r.Gap = append(r.Gap, AroundCrossingExit{ExitID: "58:1:" + strconv.Itoa(j.Code), Number: j.No, Name: j.Name})
			}
		}
		out = append(out, r)
	}
	return out
}
