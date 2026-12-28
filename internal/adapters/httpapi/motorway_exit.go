package httpapi

import (
	"context"
	"errors"
	"math"
	"strconv"

	"github.com/danielgtaylor/huma/v2"

	pagecat "github.com/mavrovde/viafrei-api/internal/domain/catalogue"
	"github.com/mavrovde/viafrei-api/internal/domain/roads"
)

// MotorwayExitInput is the request of getMotorwayExit.
type MotorwayExitInput struct {
	MotorwayRoadInput
	ExitID string `path:"exitId" maxLength:"12" pattern:"^58:1:[0-9]{1,6}$" example:"58:1:10520" doc:"The junction, by the id listMotorways gives it."`
}

// ExitJunctionRef names a junction of the road.
type ExitJunctionRef struct {
	ID     string  `json:"id" doc:"Its id, as listMotorways gives it."`
	Number *string `json:"number" nullable:"true" doc:"The junction number as signed."`
	Name   string  `json:"name"`
	Kind   string  `json:"kind" enum:"junction,interchange,triangle"`
}

// ExitWaySituation is one of the road operator's situations on a
// carriageway near the junction.
type ExitWaySituation struct {
	ID        string   `json:"id" doc:"The situation's id (the first of its copies)."`
	Copies    []string `json:"copies" doc:"Every id the row stands for: a closure or roadworks message the publisher sends once per direction or point is one row, as the platform's page folds it (same kind, blocking, stretch, words and scope)."`
	Kind      string   `json:"kind" enum:"closure,roadworks,jam,warning" doc:"Roadworks the publisher marks as blocking the road are roadworks with blocked true, listed with the closures."`
	Title     *string  `json:"title" nullable:"true" doc:"The publisher's title, as sent, in German: the road operator permits no translation, so kind says in the page language what it is."`
	Blocked   bool     `json:"blocked" doc:"Roadworks the publisher marks as blocking the road."`
	AheadM    int      `json:"aheadM" doc:"Where it lies along the road from the junction in this carriageway's direction of travel, in metres: positive ahead of the junction, negative before it."`
	DistanceM int      `json:"distanceM" minimum:"0" doc:"The same distance without its sign."`
	At        Position `json:"at" doc:"The point it was placed by: a jam's end when its extent is sent, else the point (of the row's copies, the one nearest the junction)."`
	Near      *string  `json:"nearExitId" nullable:"true" doc:"The junction nearest that point within 15 km; null when none is."`
}

// ExitWayStop is the next place to stop on a carriageway.
type ExitWayStop struct {
	Kind         string   `json:"kind" enum:"service,parking,charging" doc:"service: a Tank- und Rastanlage of the location code list; parking: a parking site of a source the map may draw; charging: a charging site whose licence the map may draw."`
	ID           string   `json:"id" doc:"The location code point's id (service), else the site's id within its source family."`
	Name         *string  `json:"name" nullable:"true"`
	SourceFamily string   `json:"sourceFamily" doc:"Its source family; its attribution is in meta.attribution."`
	MaxPowerKw   *float64 `json:"maxPowerKw" nullable:"true" doc:"A charging site's highest power in kW; null otherwise or when none is published."`
	AheadM       int      `json:"aheadM" doc:"Where it lies along the road from the junction in this carriageway's direction of travel, in metres (0 or more; one at the junction counts both ways)."`
	DistanceM    int      `json:"distanceM" minimum:"0"`
	At           Position `json:"at"`
}

// ExitWay is one carriageway at the junction.
type ExitWay struct {
	Direction  string             `json:"direction" enum:"pos,neg" doc:"pos runs towards the road's last junction in the register's order, neg towards its first."`
	Towards    *ExitJunctionRef   `json:"towards" doc:"The road's last (pos) or first (neg) named junction; null when the register names none."`
	Situations []ExitWaySituation `json:"situations" doc:"The road operator's situations on this carriageway within aroundM of the junction along the road, nearest first (then the one further back); one whose carriageway cannot be told is listed under both. Empty unless live is live."`
	Next       *ExitWayStop       `json:"next" doc:"The nearest stop ahead within nextWithinM along the road and as the crow flies; null when none is."`
}

// ExitInterchangeRoad is one motorway's point of an interchange.
type ExitInterchangeRoad struct {
	Road   string  `json:"road" doc:"The motorway, as the register names it."`
	ExitID string  `json:"exitId" doc:"Its point of the interchange, by the id listMotorways gives that motorway's junctions; getMotorwayExit answers it under that road."`
	Number *string `json:"number" nullable:"true" doc:"The junction number as signed."`
	Name   string  `json:"name" doc:"The point's name in the location code list."`
}

// ExitInterchange is the interchange or triangle a junction is.
type ExitInterchange struct {
	Kind  string                `json:"kind" enum:"interchange,triangle"`
	Name  string                `json:"name" doc:"The location code list's name at the canonical point."`
	Roads []ExitInterchangeRoad `json:"roads" minItems:"2" doc:"Every motorway's named point of it, by the motorways' number, then by location code; the first is the canonical point, the one address the interchange is listed under. The asked junction is among them."`
}

// MotorwayExitData is the data of getMotorwayExit.
type MotorwayExitData struct {
	Road        string           `json:"road" doc:"The motorway, as the register names it."`
	Exit        ExitJunctionRef  `json:"exit"`
	Live        string           `json:"live" enum:"live,quiet,unread" doc:"Whether the road operator's live lists were read: live (situations listed), quiet (read, nothing on the road), unread (stale, not read in the last half hour, or the key may not read them)."`
	AroundM     int              `json:"aroundM" doc:"How far along the road either side of the junction situations are listed, in metres."`
	NextWithinM int              `json:"nextWithinM" doc:"How far the next stop is looked for, in metres."`
	Ways        []ExitWay        `json:"ways" minItems:"2" maxItems:"2" doc:"Both carriageways: pos, then neg."`
	Whereabouts *LocationData    `json:"whereabouts,omitempty" required:"false" doc:"The description of the junction's point as describeLocation answers it, for a key with the scope places that may read a places family: the Gemeinde, district and Land it lies in, the nearest motorway junction and the low-emission zone verdict. Its source families are credited in meta.attribution. Left out for any other key, and when its read failed (meta.partial is then true and a warning says so)."`
	Interchange *ExitInterchange `json:"interchange" doc:"The interchange (Autobahnkreuz) or triangle (Autobahndreieck) the junction is, as one place of every motorway it joins: points of two motorways with the same name within 3 km, or within 200 m whatever their names, are one. Null for any other junction, an unnamed one, or one that joins no other motorway."`
}

// MotorwayExitEnvelope is the enveloped answer of getMotorwayExit.
type MotorwayExitEnvelope struct {
	Data  MotorwayExitData `json:"data"`
	Meta  PageMeta         `json:"meta"`
	Links Links            `json:"links"`
}

// MotorwayExitOutput is the response of getMotorwayExit.
type MotorwayExitOutput struct {
	CacheControl string `header:"Cache-Control"`
	Body         MotorwayExitEnvelope
}

// exitRef is the junction at index i of the register; nil for -1.
func exitRef(reg roads.Register, i int) *ExitJunctionRef {
	if i < 0 {
		return nil
	}
	j := reg.Junctions[i]
	return &ExitJunctionRef{ID: "58:1:" + strconv.Itoa(j.Code), Number: j.No, Name: j.Name, Kind: *junctionKind(j.Type)}
}

// exitWay is a carriageway as answered.
func exitWay(reg roads.Register, w roads.ExitWay) ExitWay {
	sign := 1.0
	if w.Sense == roads.SenseNeg {
		sign = -1
	}
	ahead := func(p roads.ExitPlaced) int { return int(math.Round(sign * p.AlongM)) }
	out := ExitWay{Direction: w.Sense, Towards: exitRef(reg, w.Towards), Situations: make([]ExitWaySituation, len(w.Events))}
	for i, e := range w.Events {
		v := ExitWaySituation{ID: e.ID, Copies: append([]string{}, e.IDs...), Kind: e.Kind, Title: e.Title, Blocked: e.Blocked,
			AheadM: ahead(e.ExitPlaced), DistanceM: int(math.Round(e.DistanceM)), At: Position{Lat: e.By.Lat, Lon: e.By.Lon}}
		if r := exitRef(reg, e.Junction); r != nil {
			v.Near = &r.ID
		}
		out.Situations[i] = v
	}
	if n := w.Next; n != nil {
		out.Next = &ExitWayStop{Kind: n.Kind, ID: n.ID, Name: n.Name, SourceFamily: n.Family, MaxPowerKw: n.MaxPowerKw,
			AheadM: max(0, ahead(n.ExitPlaced)), DistanceM: int(math.Round(n.DistanceM)), At: Position{Lat: n.At.Lat, Lon: n.At.Lon}}
	}
	return out
}

func registerMotorwayExit(api huma.API, s *server, op huma.Operation) {
	op.Summary = "A motorway exit's both directions"
	op.Description = "One junction of a motorway in both directions of travel, as the platform's exit page shows it first: for each carriageway the road operator's situations within 10 km of the junction along the road (closures, roadworks, jams, other warnings: a jam on the carriageway its extent runs on, another situation on the carriageways the directions it names run on, both when that cannot be told), and the next stop ahead within 100 km (a Tank- und Rastanlage of the location code list, a parking site of a source the map may draw, a charging site whose licence the map may draw). The situations are those of the road operator's sweep the page reads: the motorway summary's, else the last half hour's. A key that may not read the road operator reads live unread and the answer is partial; one that may not read the location code list is refused. Needs the scope roads."
	featureResponses(api, &op, "The operation is switched off on this instance (feature-disabled), or the road register holds no such motorway or no such junction of it (not-found).")
	huma.Register(api, op, func(ctx context.Context, in *MotorwayExitInput) (*MotorwayExitOutput, error) {
		if err := s.featuresOff(ctx); err != nil {
			return nil, err
		}
		a, err := s.features.MotorwayExit(ctx, principalFrom(ctx).Key, in.road, in.ExitID)
		if errors.Is(err, roads.ErrUnknownExit) {
			return nil, newProblem(ctx, SlugNotFound, "No junction of this motorway with this id; listMotorways gives a road's exits.", 0)
		}
		if err != nil {
			return nil, s.featureProblem(ctx, err)
		}
		if a.LiveFailed != nil {
			s.log.WarnContext(ctx, "the road operator's lists of a motorway exit did not answer; they read as unread", "requestId", RequestIDFrom(ctx), "road", a.Road, "error", a.LiveFailed)
			noteDegraded(ctx)
		}
		page := pageWhereabouts{fams: a.Meta.Families, partial: a.Meta.Partial}
		if a.Meta.Unanswered {
			page.silent = []string{unansweredDetail}
		}
		w := s.whereaboutsRead(ctx, page, a.Whereabouts, a.WhereaboutsFailed)
		return &MotorwayExitOutput{CacheControl: noStore, Body: MotorwayExitEnvelope{
			Data: MotorwayExitData{Road: a.Road, Exit: *exitRef(a.Register, a.Exit), Live: string(a.Ways.Live), AroundM: roads.ExitAroundM, NextWithinM: roads.ExitNextM,
				Ways: []ExitWay{exitWay(a.Register, a.Ways.Pos), exitWay(a.Register, a.Ways.Neg)}, Whereabouts: w.data, Interchange: exitInterchange(a.Interchange)},
			Meta: PageMeta{DataMeta: w.meta(ctx, s, a.Meta.At), Page: exitPage(a.Road, a.Register.Junctions[a.Exit])}, Links: s.selfLink(ctx)}}, nil
	})
}

// exitPage is the address of the page of junction j of road: its number and
// name as listCatalogue spells them.
func exitPage(road string, j roads.RegisterJunction) *PageAddress {
	return fixedPage(pagecat.RoadMotorway{Road: road, No: strOr(j.No), Name: j.Name}.Slug())
}

// exitInterchange is the interchange as answered; nil for none.
func exitInterchange(x *roads.Interchange) *ExitInterchange {
	if x == nil {
		return nil
	}
	out := &ExitInterchange{Kind: *junctionKind(x.Kind), Name: x.Name, Roads: make([]ExitInterchangeRoad, len(x.Points))}
	for i, p := range x.Points {
		out.Roads[i] = ExitInterchangeRoad{Road: p.Road, ExitID: "58:1:" + strconv.Itoa(p.Code), Number: p.No, Name: p.Name}
	}
	return out
}
