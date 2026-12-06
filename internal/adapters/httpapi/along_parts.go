package httpapi

import (
	"context"
	"math"
	"time"

	"github.com/danielgtaylor/huma/v2"

	"github.com/mavrovde/viafrei-api/internal/app/features"
	"github.com/mavrovde/viafrei-api/internal/domain/geo"
	"github.com/mavrovde/viafrei-api/internal/domain/roads"
)

// MotorwayAlongInput asks what lies along a motorway.
type MotorwayAlongInput struct {
	MotorwayRoadInput
	Needs []string `query:"needs" enum:"messages,bridges,borders,detours,webcams" doc:"The parts to answer, comma-separated. Default: every part."`
}

// AlongWebcam is one traffic-view camera along the motorway.
type AlongWebcam struct {
	ID        string            `json:"id" doc:"The camera's id in the publisher's list."`
	Label     string            `json:"label" doc:"Its location label, in the publisher's words (German)."`
	Location  Position          `json:"location"`
	DistanceM int               `json:"distanceM" doc:"Its distance in metres from the nearest point of the motorway's line, rounded."`
	Junction  *MotorwayJunction `json:"junction" doc:"The junction nearest it within 15 km, as the platform's motorway page places it; null when none is."`
}

// AlongWebcams is the webcams part: Hamburg's traffic-view cameras along
// the motorway.
type AlongWebcams struct {
	Outcome   string        `json:"outcome" enum:"ok,empty,unavailable,timeout,withheld" doc:"ok: cameras listed; empty: none within 1 km of the line; unavailable: the read failed, or the camera list was not checked within three of its cadences (a paused refresh keeps the cameras it holds); timeout: the read did not finish within the part deadline; withheld: the key may not read the camera list."`
	CheckedAt *time.Time    `json:"lastChecked" nullable:"true" doc:"When the camera list was last checked (UTC); null unless ok or empty."`
	ViewOn    string        `json:"viewOn" format:"uri" doc:"Where a person views the images: the publisher's traffic portal. The list holds locations only, no image."`
	Items     []AlongWebcam `json:"items" doc:"The open cameras within 1 km of any point of the motorway's line, nearest first, each once; 20 at most."`
}

// AlongMessage is one police or Land message along the motorway, the
// messages of one site folded into it.
type AlongMessage struct {
	Kind             string            `json:"kind" doc:"The situation kind: closure, accident, jam, roadworks, restriction, warning, other. Open enumeration."`
	SourceFamily     string            `json:"sourceFamily" doc:"The family of the message shown."`
	AuthorFamily     string            `json:"authorFamily" doc:"Who wrote it: the police office a relayed message names, else sourceFamily."`
	CreditedFamilies []string          `json:"creditedFamilies" doc:"The families credited on it: every folded message's family, the families that carry it, the police office a relay names, and the location register for a message placed by its location codes."`
	Title            *string           `json:"title" nullable:"true" doc:"Its title in the publisher's words; null when it has only its record type."`
	Place            *string           `json:"place" nullable:"true" doc:"Where, in the publisher's words, its internal references taken out; null when none."`
	Detail           *string           `json:"detail" nullable:"true" doc:"The publisher's description as published, white space single; null when none."`
	DelaySeconds     *int              `json:"delaySeconds" nullable:"true" doc:"The delay the publisher states, in seconds; null when none."`
	Since            *time.Time        `json:"since" nullable:"true"`
	Until            *time.Time        `json:"until" nullable:"true"`
	BothDirections   bool              `json:"bothDirections" doc:"Whether the messages folded into it tell both directions: two directions stated, or one text told once a direction with the ends of its stretch swapped."`
	Copies           int               `json:"copies" doc:"How many messages of one site it folds (works, closures and restrictions in the same words within 3 km, 250 m off a road), 1 for one."`
	Location         *Position         `json:"location" doc:"Its point; null when the publisher sends none."`
	Junction         *MotorwayJunction `json:"junction" doc:"The junction nearest it within 15 km, as the platform's motorway page places it; null when none is."`
}

// AlongDetour is a signed detour named along the motorway.
type AlongDetour struct {
	SourceFamily string            `json:"sourceFamily"`
	Title        *string           `json:"title" nullable:"true" doc:"Its title in the publisher's words; null when it has only its record type."`
	Place        *string           `json:"place" nullable:"true" doc:"Where, in the publisher's words; null when none."`
	Via          *string           `json:"via" nullable:"true" doc:"The roads the detour runs over, in the publisher's words; null when it names none."`
	VehiclesOnly bool              `json:"vehiclesOnly" doc:"Whether it is signed for some vehicles only."`
	Location     *Position         `json:"location" doc:"Its point; null when the publisher sends none."`
	Junction     *MotorwayJunction `json:"junction" doc:"The junction nearest it within 15 km; null when none is."`
}

// AlongPoliceSight is how current the police messages of one Land along
// the motorway are.
type AlongPoliceSight struct {
	Land  string `json:"land" doc:"The Land's two-digit official key."`
	Sight string `json:"sight" enum:"fresh,stale,missing" doc:"fresh: the Land's own police source or the national relay was checked within three of its cadences (a source answered only while current caps it); stale: checked, not within; missing: never checked."`
}

// AlongMessages is the messages part: the police and Land messages along
// the motorway, the signed detours they name, and the police sight.
type AlongMessages struct {
	Outcome     string             `json:"outcome" enum:"ok,empty,unavailable,timeout,withheld" doc:"ok: messages or detours listed; empty: none of the motorway's within 2 km of its line; unavailable: the read failed; timeout: the read did not finish within the part deadline; withheld: the key may read none of the message sources."`
	Items       []AlongMessage     `json:"items" doc:"The motorway's messages (filed under its number, or their words start with it) in force, of sources checked within three of their cadences, within 2 km of its line: each relayed copy folded into the row that lists it, one site's messages folded, in the road's order (by their junction, none last)."`
	Detours     []AlongDetour      `json:"detours" doc:"The signed detours of the motorway, or whose roads run over it, in the ranking's order."`
	PoliceSight []AlongPoliceSight `json:"policeSight" doc:"The police sight of each Land the motorway runs through, in the road's order; empty when its junctions name none or the part did not answer."`
	ToldByLand  int                `json:"toldByLand" doc:"Relayed messages left to the Land's own source answering where they lie: not listed, not counted."`
	Truncated   bool               `json:"truncated" doc:"Whether the corridor held more than the 400 rows read."`
}

// AlongBridge is one bridge's state along the motorway.
type AlongBridge struct {
	SourceFamily string            `json:"sourceFamily"`
	Name         string            `json:"name" doc:"The bridge, in the publisher's words."`
	State        string            `json:"state" enum:"closed,restricted" doc:"closed: its words close it and lift no closure; restricted: a wind warning, a speed, weight or vehicle limit."`
	Text         string            `json:"text" doc:"The publisher's state text, its internal references taken out."`
	Location     *Position         `json:"location" doc:"Its point; null when the publisher sends none."`
	Junction     *MotorwayJunction `json:"junction" doc:"The junction nearest it within 15 km; null when none is."`
}

// AlongBridges is the bridges part: the bridge states along the motorway.
type AlongBridges struct {
	Outcome string        `json:"outcome" enum:"ok,empty,unavailable,timeout,withheld" doc:"ok: bridges listed; empty: no bridge with a state within 2 km of the line; unavailable: the read failed; timeout: the read did not finish within the part deadline; withheld: the key may not read the bridge states."`
	Items   []AlongBridge `json:"items" doc:"The bridges in force with a state (a record with no state is never here), in the ranking's order."`
}

// AlongContextItem is one road context feature along the motorway: a
// border crossing or a signed motorway detour.
type AlongContextItem struct {
	SourceFamily string            `json:"sourceFamily"`
	ID           string            `json:"id" doc:"The publisher's id of the feature."`
	Variant      *string           `json:"variant" nullable:"true" doc:"The publisher's variant of the kind (a border crossing's class)."`
	Name         *string           `json:"name" nullable:"true" doc:"Its name in the publisher's words (a detour's route)."`
	Ref          *string           `json:"ref" nullable:"true" doc:"The road reference the publisher gives it."`
	Detail       *string           `json:"detail" nullable:"true" doc:"The publisher's note as published."`
	Facts        map[string]any    `json:"facts" nullable:"true" doc:"The publisher's facts as published (a detour's period, extra distance and time, its limits)."`
	Location     Position          `json:"location" doc:"The point of the feature nearest the motorway's line."`
	DistanceM    int               `json:"distanceM" doc:"Its distance from the motorway's line, in metres."`
	SeenAt       time.Time         `json:"publishedSeenAt" doc:"When the source last published it."`
	Junction     *MotorwayJunction `json:"junction" doc:"The junction nearest it within 15 km; null when none is."`
}

// AlongBorders is the borders part: the motorway's own border crossings.
type AlongBorders struct {
	Outcome    string             `json:"outcome" enum:"ok,empty,unavailable,timeout,withheld" doc:"ok: crossings listed; empty: none within 3 km of the line; unavailable: the read failed; timeout: the read did not finish within the part deadline; withheld: the key may not read the crossings' register."`
	Items      []AlongContextItem `json:"items" doc:"The border crossings on the motorway itself (their road reference is its number) within 3 km of its line whose register was checked within three of its cadences, nearest first, ten at most. A crossing's state or wait is never stated."`
	BorderLand bool               `json:"borderLand" doc:"Whether the motorway runs through a Land with a national border, where the platform's page says that only the listed register's crossings are named."`
}

// AlongStandingDetour is one standing signed detour of the motorway, from
// the register of its Land.
type AlongStandingDetour struct {
	SourceFamily string            `json:"sourceFamily"`
	UNumber      string            `json:"uNumber" doc:"The detour's number as signed (U 86)."`
	Direction    *string           `json:"direction" nullable:"true" doc:"The destination of the direction it serves, as the register gives it."`
	Extra        *string           `json:"extra" nullable:"true" doc:"The register's note on the direction, as published."`
	FromNumber   *string           `json:"fromNumber" nullable:"true" doc:"The number of the junction it starts at, as the register gives it."`
	From         *string           `json:"from" nullable:"true" doc:"The name of the junction it starts at, as the register gives it."`
	ToNumber     *string           `json:"toNumber" nullable:"true" doc:"The number of the junction it ends at, as the register gives it."`
	To           *string           `json:"to" nullable:"true" doc:"The name of the junction it ends at, as the register gives it."`
	Route        *string           `json:"route" nullable:"true" doc:"Its route in the publisher's words."`
	VersionDate  string            `json:"versionDate" format:"date" doc:"The date of the register's version it is read from."`
	FromJunction *MotorwayJunction `json:"fromJunction" doc:"The motorway's junction its start is, found by the register's number (told apart by name when two share it); null when none is."`
	ToJunction   *MotorwayJunction `json:"toJunction" doc:"The motorway's junction its end is, found as its start is; null when none is."`
	Junction     *MotorwayJunction `json:"junction" doc:"The junction it is placed at: its start's, else its end's; null when neither is found."`
}

// AlongSignedDetours is the detours part: the signed motorway detours.
type AlongSignedDetours struct {
	Outcome  string                `json:"outcome" enum:"ok,empty,unavailable,timeout,withheld" doc:"ok: detours listed; empty: none within 1 km of the line and none standing on the motorway; unavailable: the read failed; timeout: the read did not finish within the part deadline; withheld: the key may read none of the detour sources."`
	Standing []AlongStandingDetour `json:"standing" doc:"The standing signed detours of the motorway in its Land's register (Baden-Württemberg's), of the register's newest version while its source was checked within three of its cadences, by number. The platform's page lists the first eight of the whole motorway and says how many more there are; on a stretch it lists every one placed in it."`
	Items    []AlongContextItem    `json:"items" doc:"The signed motorway detours (signs 460/455) within 1 km of the line in force on the Berlin day, whose source was checked within three of its cadences: each route named once (its nearest piece, of equally near ones the one running longest), nearest first, twenty at most."`
}

// MotorwayAlongData is the answer of listMotorwayAlong.
type MotorwayAlongData struct {
	Road     string              `json:"road" doc:"The motorway without spaces."`
	Messages *AlongMessages      `json:"messages" doc:"The messages part; null when not asked."`
	Bridges  *AlongBridges       `json:"bridges" doc:"The bridges part; null when not asked."`
	Borders  *AlongBorders       `json:"borders" doc:"The borders part; null when not asked."`
	Detours  *AlongSignedDetours `json:"detours" doc:"The detours part; null when not asked."`
	Webcams  *AlongWebcams       `json:"webcams" doc:"The webcams part; null when not asked."`
}

// MotorwayAlongEnvelope is the enveloped answer of listMotorwayAlong.
type MotorwayAlongEnvelope struct {
	Data  MotorwayAlongData `json:"data"`
	Meta  DataMeta          `json:"meta"`
	Links Links             `json:"links"`
}

// MotorwayAlongOutput is the response of listMotorwayAlong.
type MotorwayAlongOutput struct {
	CacheControl string `header:"Cache-Control"`
	Body         MotorwayAlongEnvelope
}

const alongPartialDetail = "A part was withheld under the key's licence terms: its outcome is withheld."

func alongWebcams(w *roads.Webcams) *AlongWebcams {
	if w == nil {
		return nil
	}
	out := &AlongWebcams{Outcome: w.Outcome, ViewOn: roads.WebcamsViewOn, Items: make([]AlongWebcam, len(w.Items))}
	if w.CheckedAt != nil {
		t := w.CheckedAt.UTC()
		out.CheckedAt = &t
	}
	for i, c := range w.Items {
		out.Items[i] = AlongWebcam{ID: c.ID, Label: c.Label, Location: position(c.Location), DistanceM: int(math.Round(c.DistanceM))}
		if c.Junction != nil {
			j := motorwayJunction(*c.Junction)
			out.Items[i].Junction = &j
		}
	}
	return out
}

// alongPlace is a row's point and junction as the answer names them.
func alongPlace(at *geo.Point, j *roads.Junction) (*Position, *MotorwayJunction) {
	var p *Position
	if at != nil {
		v := position(*at)
		p = &v
	}
	if j == nil {
		return p, nil
	}
	mj := motorwayJunction(*j)
	return p, &mj
}

// titleOf is a title, null when empty.
func titleOf(t string) *string {
	if t == "" {
		return nil
	}
	return &t
}

func alongMessages(m *roads.Messages) *AlongMessages {
	if m == nil {
		return nil
	}
	out := &AlongMessages{Outcome: m.Outcome, Items: make([]AlongMessage, len(m.Items)), Detours: make([]AlongDetour, len(m.Detours)),
		PoliceSight: make([]AlongPoliceSight, len(m.Sight)), ToldByLand: m.ToldByLand, Truncated: m.Truncated}
	for i, x := range m.Items {
		loc, j := alongPlace(x.At, x.Junction)
		out.Items[i] = AlongMessage{Kind: x.Kind, SourceFamily: x.Family, AuthorFamily: x.Author, CreditedFamilies: x.Credits, Title: titleOf(x.Title),
			Place: x.Place, Detail: x.Detail, DelaySeconds: x.DelayS, Since: utcOf(x.Since), Until: utcOf(x.Until), BothDirections: x.BothDirections,
			Copies: x.Copies, Location: loc, Junction: j}
	}
	for i, d := range m.Detours {
		loc, j := alongPlace(d.At, d.Junction)
		out.Detours[i] = AlongDetour{SourceFamily: d.Family, Title: titleOf(d.Title), Place: d.Place, Via: d.Via, VehiclesOnly: d.VehiclesOnly, Location: loc, Junction: j}
	}
	for i, s := range m.Sight {
		out.PoliceSight[i] = AlongPoliceSight{Land: s.Land, Sight: string(s.Sight)}
	}
	return out
}

func alongContextItems(items []roads.ContextItem) []AlongContextItem {
	out := make([]AlongContextItem, len(items))
	for i, x := range items {
		_, j := alongPlace(nil, x.Junction)
		out[i] = AlongContextItem{SourceFamily: x.Family, ID: x.ID, Variant: x.Variant, Name: x.Name, Ref: x.Ref, Detail: x.Detail, Facts: x.Facts,
			Location: position(x.At), DistanceM: int(math.Round(x.DistanceM)), SeenAt: x.LastSeenAt, Junction: j}
	}
	return out
}

func alongBorders(b *roads.Borders) *AlongBorders {
	if b == nil {
		return nil
	}
	return &AlongBorders{Outcome: b.Outcome, Items: alongContextItems(b.Items), BorderLand: b.BorderLand}
}

func alongSignedDetours(d *roads.SignedDetours) *AlongSignedDetours {
	if d == nil {
		return nil
	}
	standing := make([]AlongStandingDetour, len(d.Standing))
	for i, x := range d.Standing {
		_, from := alongPlace(nil, x.FromEnd)
		_, to := alongPlace(nil, x.ToEnd)
		_, at := alongPlace(nil, x.Junction)
		standing[i] = AlongStandingDetour{SourceFamily: roads.BWDetourFamily, UNumber: x.UNumber, Direction: x.Direction, Extra: x.Extra,
			FromNumber: x.FromNo, From: x.From, ToNumber: x.ToNo, To: x.To, Route: x.Route, VersionDate: x.VersionDate, FromJunction: from, ToJunction: to, Junction: at}
	}
	return &AlongSignedDetours{Outcome: d.Outcome, Items: alongContextItems(d.Items), Standing: standing}
}

func alongBridges(b *roads.Bridges) *AlongBridges {
	if b == nil {
		return nil
	}
	out := &AlongBridges{Outcome: b.Outcome, Items: make([]AlongBridge, len(b.Items))}
	for i, x := range b.Items {
		loc, j := alongPlace(x.At, x.Junction)
		out.Items[i] = AlongBridge{SourceFamily: x.Family, Name: x.Name, State: x.State, Text: x.Text, Location: loc, Junction: j}
	}
	return out
}

// logAlongFailures logs each part that did not answer and marks the answer
// degraded.
func (s *server) logAlongFailures(ctx context.Context, failed []features.AlongFailure) {
	for _, f := range failed {
		s.log.WarnContext(ctx, "a part along a motorway did not answer", "requestId", RequestIDFrom(ctx), "part", f.Part, "error", f.Err)
		noteDegraded(ctx)
	}
}

func registerMotorwayAlong(api huma.API, s *server, op huma.Operation) {
	op.Summary = "What lies along a motorway"
	op.Description = "What the platform's motorway page shows along one motorway, card by card, each part asked in needs with its own outcome: messages (the police and Land messages of the motorway within 2 km of its line, folded as the page folds them, with the signed detours they name and each Land's police sight), bridges (Schleswig-Holstein's bridge states along it, one read with the messages), borders (the motorway's own border crossings within 3 km of its line), detours (the signed motorway detours within 1 km of it and the standing detours on it, one read with the borders), webcams (Hamburg's traffic-view cameras within 1 km of the motorway's line, while the camera list is current). The parts run side by side, each within its own deadline: one that fails or does not finish answers unavailable or timeout and the others still answer; one whose sources the key may not read answers withheld, named in meta.warnings. Credited are the sources of the parts that list rows. Needs the scope roads."
	featureResponses(api, &op, motorwayNotFoundDoc)
	huma.Register(api, op, func(ctx context.Context, in *MotorwayAlongInput) (*MotorwayAlongOutput, error) {
		if err := s.featuresOff(ctx); err != nil {
			return nil, err
		}
		a, err := s.features.MotorwayAlong(ctx, principalFrom(ctx).Key, in.road, features.AlongQuery{Needs: in.Needs})
		if err != nil {
			return nil, s.featureProblem(ctx, err)
		}
		s.logAlongFailures(ctx, a.Failed)
		data := MotorwayAlongData{Road: a.Road, Messages: alongMessages(a.Messages), Bridges: alongBridges(a.Bridges),
			Borders: alongBorders(a.Borders), Detours: alongSignedDetours(a.Detours), Webcams: alongWebcams(a.Webcams)}
		return &MotorwayAlongOutput{CacheControl: noStore, Body: MotorwayAlongEnvelope{Data: data,
			Meta: s.dataMeta(ctx, a.Meta.Families, a.Meta.At, a.Meta.Partial, alongPartialDetail), Links: s.selfLink(ctx)}}, nil
	})
}
