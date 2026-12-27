package httpapi

import (
	"context"
	"math"
	"slices"
	"strconv"
	"time"

	"github.com/mavrovde/viafrei-api/internal/domain/answers"

	"github.com/danielgtaylor/huma/v2"

	"github.com/mavrovde/viafrei-api/internal/app/features"
	"github.com/mavrovde/viafrei-api/internal/domain/geo"
	"github.com/mavrovde/viafrei-api/internal/domain/roads"
)

// MotorwayAlongInput asks what lies along a motorway.
type MotorwayAlongInput struct {
	MotorwayRoadInput
	Needs []string `query:"needs" enum:"messages,bridges,borders,detours,lorry_network,webcams" doc:"The parts to answer, comma-separated. Default: every part."`
}

// AlongWebcam is one traffic-view camera along the motorway.
type AlongWebcam struct {
	ID        string            `json:"id" doc:"The camera's id in the publisher's list."`
	Label     string            `json:"label" doc:"Its location label, in the publisher's words (German)."`
	Location  Position          `json:"location"`
	DistanceM int               `json:"distanceM" doc:"Its distance in metres from the nearest point of the motorway's line, rounded."`
	Junction  *MotorwayJunction `json:"junction" doc:"The junction nearest it within 15 km, as the platform's motorway page places it; null when none is."`

	SourceFamily string  `json:"sourceFamily" doc:"The source family of the camera; its attribution is in meta.attribution."`
	ViewOn       *string `json:"viewOn,omitempty" format:"uri" doc:"Where a person views this camera's images: its publisher's page; left out when the source names none."`
}

// AlongWebcams is the webcams part: traffic cameras along the motorway.
type AlongWebcams struct {
	Outcome   string        `json:"outcome" enum:"ok,empty,unavailable,timeout,withheld" doc:"ok: cameras listed; empty: none within 1 km of the line; unavailable: the read failed, or the camera list was not checked within three of its cadences (a paused refresh keeps the cameras it holds); timeout: the read did not finish within the part deadline; withheld: the key may not read the camera list."`
	CheckedAt *time.Time    `json:"lastChecked" nullable:"true" doc:"When the camera list was last checked (UTC); null unless ok or empty."`
	ViewOn    string        `json:"viewOn" format:"uri" doc:"Where a person views the images: the traffic portal of the first source of cameras that names one; each camera states its own. The list holds locations only, no image."`
	Items     []AlongWebcam `json:"items" doc:"The open cameras within 1 km of any point of the motorway's line, nearest first, each once; 20 at most."`
}

// AlongMessage is one police or Land message along the motorway, the
// messages of one site folded into it.
type AlongMessage struct {
	Kind                string              `json:"kind" doc:"The situation kind: closure, accident, jam, roadworks, restriction, warning, other. Open enumeration."`
	SourceFamily        string              `json:"sourceFamily" doc:"The family of the message shown."`
	AuthorFamily        string              `json:"authorFamily" doc:"Who wrote it: the police office a relayed message names, else sourceFamily."`
	CreditedFamilies    []string            `json:"creditedFamilies" doc:"The families credited on it: every folded message's family, the families that carry it, the police office a relay names, and the location register for a message placed by its location codes."`
	Title               *string             `json:"title" nullable:"true" doc:"Its title in the publisher's words; null when it has only its record type."`
	Place               *string             `json:"place" nullable:"true" doc:"Where, in the publisher's words, its internal references taken out; null when none."`
	Detail              *string             `json:"detail" nullable:"true" doc:"The publisher's description as published, white space single; null when none, or when left out: a text that carries a raw exchange-format code and may not be changed is left out as a whole."`
	WordsPhase          *WordsPhase         `json:"wordsPhase,omitempty" doc:"The phase of the works detail is of, when the publisher tells the works in phases with their own times: its start and end, and whether it is in force. Absent when detail is of the whole works: then since and until are its times."`
	DelaySeconds        *int                `json:"delaySeconds" nullable:"true" doc:"The delay the publisher states, in seconds; null when none."`
	Since               *time.Time          `json:"since" nullable:"true"`
	Until               *time.Time          `json:"until" nullable:"true"`
	BothDirections      bool                `json:"bothDirections" doc:"Whether the messages folded into it tell both directions: two directions stated, or one text told once a direction with the ends of its stretch swapped."`
	Copies              int                 `json:"copies" doc:"How many messages of one site it folds (works, closures and restrictions in the same words within 3 km, 250 m off a road), 1 for one."`
	Location            *Position           `json:"location" doc:"Its point; null when the publisher sends none."`
	PositionApproximate bool                `json:"positionApproximate,omitempty" doc:"true when location is the point of the location code (TMC) the publisher gives, not a place it states: the position is approximate. Absent otherwise. Additive."`
	Junction            *MotorwayJunction   `json:"junction" doc:"The junction nearest it within 15 km, as the platform's motorway page places it; null when none is."`
	DetailTranslation   *MessageTranslation `json:"detailTranslation,omitempty" doc:"The detail in the language asked (lang), present only when a language other than German is asked and every family that wrote the message permits a translation: done with the translation, pending while it is made (show the detail, in German, meanwhile), none when no translator serves this instance. Absent: show the detail as published."`
	TitleTranslation    *MessageTranslation `json:"titleTranslation,omitempty" doc:"The title in the language asked (lang), as a road situation's descriptionTranslation: done, pending or none; absent when lang is German or not asked, or the source may not be translated."`
	PlaceTranslation    *MessageTranslation `json:"placeTranslation,omitempty" doc:"The place in the language asked (lang): the connecting words translated, every name as published; absent when it holds names alone, lang is German or not asked, or the source may not be translated: show it as published."`
}

// AlongDetour is a signed detour named along the motorway.
type AlongDetour struct {
	SourceFamily        string              `json:"sourceFamily"`
	Title               *string             `json:"title" nullable:"true" doc:"Its title in the publisher's words; null when it has only its record type."`
	Place               *string             `json:"place" nullable:"true" doc:"Where, in the publisher's words; null when none."`
	Via                 *string             `json:"via" nullable:"true" doc:"The roads the detour runs over, in the publisher's words; null when it names none."`
	VehiclesOnly        bool                `json:"vehiclesOnly" doc:"Whether it is signed for some vehicles only."`
	Location            *Position           `json:"location" doc:"Its point; null when the publisher sends none."`
	PositionApproximate bool                `json:"positionApproximate,omitempty" doc:"true when location is the point of the location code (TMC) the publisher gives, not a place it states: the position is approximate. Absent otherwise. Additive."`
	Junction            *MotorwayJunction   `json:"junction" doc:"The junction nearest it within 15 km; null when none is."`
	TitleTranslation    *MessageTranslation `json:"titleTranslation,omitempty" doc:"The title in the language asked (lang), as a road situation's descriptionTranslation: done, pending or none; absent when lang is German or not asked, or the source may not be translated."`
	PlaceTranslation    *MessageTranslation `json:"placeTranslation,omitempty" doc:"The place in the language asked (lang): the connecting words translated, every name as published; absent when it holds names alone, lang is German or not asked, or the source may not be translated: show it as published."`
	ViaTranslation      *MessageTranslation `json:"viaTranslation,omitempty" doc:"via in the language asked (lang), as placeTranslation; absent when it holds names alone, lang is German or not asked, or the source may not be translated: show it as published."`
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
	SourceFamily        string              `json:"sourceFamily"`
	Name                string              `json:"name" doc:"The bridge, in the publisher's words; or, with nameBy viafrei, ViaFrei's own word."`
	NameBy              *string             `json:"nameBy,omitempty" enum:"viafrei" doc:"viafrei: the name is ViaFrei's own word for a bridge, for the publisher gives none or its name carried a raw exchange-format code and is left out. Absent for the publisher's own."`
	State               string              `json:"state" enum:"closed,restricted" doc:"closed: its words close it and lift no closure; restricted: a wind warning, a speed, weight or vehicle limit."`
	Text                string              `json:"text" doc:"The publisher's state text, its internal references taken out."`
	Location            *Position           `json:"location" doc:"Its point; null when the publisher sends none."`
	PositionApproximate bool                `json:"positionApproximate,omitempty" doc:"true when location is the point of the location code (TMC) the publisher gives, not a place it states: the position is approximate. Absent otherwise. Additive."`
	Junction            *MotorwayJunction   `json:"junction" doc:"The junction nearest it within 15 km; null when none is."`
	TextTranslation     *MessageTranslation `json:"textTranslation,omitempty" doc:"The state text in the language asked (lang), as a road situation's descriptionTranslation: done, pending or none; absent when lang is German or not asked, or the source may not be translated."`
}

// AlongBridges is the bridges part: the bridge states along the motorway.
type AlongBridges struct {
	Outcome string        `json:"outcome" enum:"ok,empty,unavailable,timeout,withheld" doc:"ok: bridges listed; empty: no bridge with a state within 2 km of the line; unavailable: the read failed; timeout: the read did not finish within the part deadline; withheld: the key may not read the bridge states."`
	Items   []AlongBridge `json:"items" doc:"The bridges in force with a state (a record with no state is never here), in the ranking's order."`
}

// AlongContextItem is one road context feature along the motorway: a
// border crossing or a signed motorway detour.
type AlongContextItem struct {
	SourceFamily      string            `json:"sourceFamily"`
	ID                string            `json:"id" doc:"The publisher's id of the feature."`
	Variant           *string           `json:"variant" nullable:"true" doc:"The publisher's variant of the kind (a border crossing's class)."`
	Name              *string           `json:"name" nullable:"true" doc:"Its name in the publisher's words (a detour's route)."`
	Ref               *string           `json:"ref" nullable:"true" doc:"The road reference the publisher gives it."`
	Detail            *string           `json:"detail" nullable:"true" doc:"The publisher's note as published."`
	Facts             map[string]any    `json:"facts" nullable:"true" doc:"The publisher's facts as published (a detour's period, extra distance and time, its limits)."`
	Location          Position          `json:"location" doc:"The point of the feature nearest the motorway's line."`
	DistanceM         int               `json:"distanceM" doc:"Its distance from the motorway's line, in metres."`
	SeenAt            time.Time         `json:"publishedSeenAt" doc:"When the entry was last taken from its source, not a date of the publisher in spite of the name: it stands still while the source answers that nothing has changed. Read lastReadAt."`
	LastReadAt        time.Time         `json:"lastReadAt" doc:"When its source was last read successfully with the entry in the list, also when it answered that nothing had changed; not a date the publisher gives (providerUpdatedAt is that one)."`
	ProviderUpdatedAt *time.Time        `json:"providerUpdatedAt" nullable:"true" doc:"The publisher's own date of the entry, or of the list it stands in; null when the source states none. A day stated without a time is the midnight in Berlin that begins it (2024-04-28T22:00:00Z is 29 April 2024): show the day in Berlin time."`
	Junction          *MotorwayJunction `json:"junction" doc:"The junction nearest it within 15 km; null when none is."`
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

// AlongLorryKind is how many distinct restrictions of one kind a network
// holds on or at the motorway.
type AlongLorryKind struct {
	Kind  string `json:"kind" doc:"The restriction kind as the publisher's database files it (height, weight, width, length, axle_load, ban, ...). Open enumeration."`
	Count int    `json:"count" doc:"How many distinct restrictions of the kind, each counted once however many rows it spans."`
}

// AlongLorryRestriction is one restriction of a network on or at the
// motorway.
type AlongLorryRestriction struct {
	SourceFamily    string   `json:"sourceFamily"`
	ID              string   `json:"id" doc:"The row's id in the network's database."`
	Kind            string   `json:"kind" doc:"The restriction kind as the publisher's database files it. Open enumeration."`
	Sign            *string  `json:"sign" nullable:"true" doc:"The traffic sign number as published; null when none."`
	Value           *float64 `json:"value" nullable:"true" doc:"The limit as published, in unit; null when the publisher states none (a measured limit without a value is not one of zero)."`
	Unit            *string  `json:"unit" nullable:"true" doc:"The unit of value as published; null when none."`
	AdditionalSigns []string `json:"additionalSigns" doc:"The publisher's additional signs (Zusatzzeichen), verbatim."`
	// The translations are additive.
	DaysTranslation  *MessageTranslation `json:"daysTranslation,omitempty" doc:"days in the language asked (lang), from ViaFrei's own table, no machine's (machine false); absent when lang is German or not asked, when days says anything but days and hours, and when the source may not be translated."`
	SignTranslations []TranslatedText    `json:"signTranslations,omitempty" doc:"The additional signs that are words, not a sign's number, in the language asked (lang): original as it stands in additionalSigns. Absent when there is none, when lang is German or not asked, and when the source may not be translated."`
	Times            *string             `json:"times" nullable:"true" doc:"The hours it holds, as published; null when none."`
	Days             *string             `json:"days" nullable:"true" doc:"The days it holds, in the publisher's (German) words; null when none."`
	Street           *string             `json:"street" nullable:"true" doc:"The street it is on, as published (SEVAS's own column); null when none."`
	Municipality     *string             `json:"municipality" nullable:"true" doc:"The municipality it is in, as published; null when none."`
	Location         *Position           `json:"location" doc:"Its point nearest the motorway's line (a map point, never a route); null when it has none."`
	JunctionFrom     *MotorwayJunction   `json:"junctionFrom" doc:"The junction it is placed at, placed by us from its point on the motorway's location codes (the first of the two it lies between); null when the motorway lists no such junction."`
	JunctionTo       *MotorwayJunction   `json:"junctionTo" doc:"The second junction it lies between; the same as junctionFrom when it lies at one; null when the motorway lists no such junction."`
}

// AlongLorryStretch is one network's priority sections joined between
// junctions.
type AlongLorryStretch struct {
	Text         string            `json:"text" doc:"What the stretch is, as the platform words it, in the answer's language: a route the publisher recommends for lorries, neither an obligation nor a permission."`
	Sections     int               `json:"sections" doc:"How many of the network's priority sections it joins (those that overlap or meet at a junction)."`
	Location     Position          `json:"location" doc:"Its map point: its middle junction's."`
	JunctionFrom *MotorwayJunction `json:"junctionFrom" doc:"The junction it starts at, placed by us on the motorway's location codes; null when the motorway lists no such junction."`
	JunctionTo   *MotorwayJunction `json:"junctionTo" doc:"The junction it ends at; the same as junctionFrom for a stretch at one junction; null when the motorway lists no such junction."`
}

// AlongLorryBlock is one ODbL lorry network's block.
type AlongLorryBlock struct {
	Network          string                  `json:"network" enum:"sevas,ivm" doc:"sevas: NRW.Mobidrom's SEVAS; ivm: ivm's Lkw-Vorrangnetz Frankfurt RheinMain."`
	Publisher        string                  `json:"publisher" doc:"The publisher the block names."`
	Kinds            []AlongLorryKind        `json:"kinds" doc:"Its restrictions on or at the motorway by kind, most first."`
	Restrictions     int                     `json:"restrictions" doc:"Its restrictions on or at the motorway, each once: never added to another network's."`
	PrioritySegments int                     `json:"prioritySegments" doc:"Its priority-network sections on the motorway."`
	PriorityRoutes   int                     `json:"priorityRoutes" doc:"The routes those sections belong to."`
	CreditedFamilies []string                `json:"creditedFamilies" doc:"The families of its rows; each one's credit is in meta.attribution."`
	OdblDatabases    []string                `json:"odblDatabases" doc:"The ODbL databases among them, by the name the share-alike offer gives each."`
	Items            []AlongLorryRestriction `json:"items" doc:"Its restrictions, each once, placed on the motorway's junctions, in the road's order: the first 300 along the road (the counts above are never taken from the list)."`
	Stretches        []AlongLorryStretch     `json:"stretches" doc:"Its priority sections joined where they meet, placed on the motorway's junctions, in the road's order (from the first 3000 sections along the road); a stretch of this network never joins another's."`
	ItemsLeftOut     int                     `json:"itemsLeftOut" doc:"Restrictions the list leaves out past its bound; 0 when none."`
	SectionsLeftOut  int                     `json:"sectionsLeftOut" doc:"Priority sections the list leaves out past its bound; 0 when none."`
	Unplaced         int                     `json:"unplaced" doc:"Restrictions and sections the motorway's location codes could not place: counted, never listed as placed."`
}

// AlongLorry is the lorry networks part.
type AlongLorry struct {
	Outcome   string            `json:"outcome" enum:"ok,empty,unavailable,timeout,withheld" doc:"ok: a network holds rows on or at the motorway; empty: neither does (its region is elsewhere: no block says none, and empty is no all-clear); unavailable: both reads failed; timeout: the reads did not finish within the part deadline; withheld: the key may read neither network."`
	Blocks    []AlongLorryBlock `json:"blocks" doc:"One block per ODbL lorry network with a row within 100 m of the motorway's line, SEVAS first, each counted apart. A network whose read failed has no block (the part still answers the other's). Never a signal of the road's state, never a route; not for navigation."`
	Note      string            `json:"note" doc:"What the platform states once under the networks, in the answer's language: for information only, the signs on site bind, the data is not for route guidance."`
	OdblOffer *string           `json:"odblOffer" nullable:"true" doc:"The share-alike offer stated once for every ODbL database with a block, in the answer's language (the page it names is meta.attribution's shareAlikeOffer); null when no block."`
}

// MotorwayAlongData is the answer of listMotorwayAlong.
type MotorwayAlongData struct {
	Road     string              `json:"road" doc:"The motorway without spaces."`
	Messages *AlongMessages      `json:"messages" doc:"The messages part; null when not asked."`
	Bridges  *AlongBridges       `json:"bridges" doc:"The bridges part; null when not asked."`
	Borders  *AlongBorders       `json:"borders" doc:"The borders part; null when not asked."`
	Detours  *AlongSignedDetours `json:"detours" doc:"The detours part; null when not asked."`
	Lorry    *AlongLorry         `json:"lorryNetwork" doc:"The lorry networks part; null when not asked."`
	Webcams  *AlongWebcams       `json:"webcams" doc:"The webcams part; null when not asked, and when no source of cameras names a page on which its images are seen."`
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

// webcamsViewOn is the page the first source of cameras that names one shows
// its images on.
func webcamsViewOn() *string {
	for _, f := range roads.WebcamFamilies() {
		if u := answers.Of(f).ViewURL; u != "" {
			return &u
		}
	}
	return nil
}

func alongWebcams(w *roads.Webcams) *AlongWebcams {
	if w == nil {
		return nil
	}
	view := webcamsViewOn()
	if view == nil {
		return nil // a list of cameras nobody can look through
	}
	out := &AlongWebcams{Outcome: w.Outcome, ViewOn: *view, Items: make([]AlongWebcam, len(w.Items))}
	if w.CheckedAt != nil {
		t := w.CheckedAt.UTC()
		out.CheckedAt = &t
	}
	for i, c := range w.Items {
		out.Items[i] = AlongWebcam{SourceFamily: c.Family, ViewOn: optional(answers.Of(c.Family).ViewURL), ID: c.ID, Label: c.Label, Location: position(c.Location), DistanceM: int(math.Round(c.DistanceM))}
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
			Place: x.Place, Detail: x.Detail, WordsPhase: wordsPhase(x.WordsPhase), DelaySeconds: x.DelayS, Since: utcOf(x.Since), Until: utcOf(x.Until), BothDirections: x.BothDirections,
			Copies: x.Copies, Location: loc, PositionApproximate: x.ByCode, Junction: j, DetailTranslation: messageTranslation(x.Translation),
			TitleTranslation: messageTranslation(x.TitleTranslation), PlaceTranslation: messageTranslation(x.PlaceTranslation)}
	}
	for i, d := range m.Detours {
		loc, j := alongPlace(d.At, d.Junction)
		out.Detours[i] = AlongDetour{SourceFamily: d.Family, Title: titleOf(d.Title), Place: d.Place, Via: d.Via, VehiclesOnly: d.VehiclesOnly, Location: loc, PositionApproximate: d.ByCode, Junction: j,
			TitleTranslation: messageTranslation(d.TitleTranslation), PlaceTranslation: messageTranslation(d.PlaceTranslation), ViaTranslation: messageTranslation(d.ViaTranslation)}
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
			Location: position(x.At), DistanceM: int(math.Round(x.DistanceM)), SeenAt: x.LastSeenAt.UTC(), LastReadAt: x.ReadAt.UTC(), ProviderUpdatedAt: utc(x.ProviderUpdatedAt), Junction: j}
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
		standing[i] = AlongStandingDetour{SourceFamily: x.Family, UNumber: x.UNumber, Direction: x.Direction, Extra: x.Extra,
			FromNumber: x.FromNo, From: x.From, ToNumber: x.ToNo, To: x.To, Route: x.Route, VersionDate: x.VersionDate, FromJunction: from, ToJunction: to, Junction: at}
	}
	return &AlongSignedDetours{Outcome: d.Outcome, Items: alongContextItems(d.Items), Standing: standing}
}

// alongJunctions are a placement's two junctions as the answer names them.
func alongJunctions(from, to *roads.Junction) (*MotorwayJunction, *MotorwayJunction) {
	_, a := alongPlace(nil, from)
	_, b := alongPlace(nil, to)
	return a, b
}

func alongLorry(l *roads.Lorry, language string) *AlongLorry {
	if l == nil {
		return nil
	}
	out := &AlongLorry{Outcome: l.Outcome, Blocks: make([]AlongLorryBlock, len(l.Blocks)), Note: roads.LorryNote(language)}
	var dbs []string
	for i, b := range l.Blocks {
		block := AlongLorryBlock{Network: b.Network.Key, Publisher: b.Network.Publisher, Kinds: make([]AlongLorryKind, len(b.Kinds)),
			Restrictions: b.Restrictions, PrioritySegments: b.PrioritySegments, PriorityRoutes: b.PriorityRoutes, CreditedFamilies: b.Credits,
			OdblDatabases: b.ODbLDatabases, Items: make([]AlongLorryRestriction, len(b.Items)), Stretches: make([]AlongLorryStretch, len(b.Stretches)),
			ItemsLeftOut: b.ItemsLeftOut, SectionsLeftOut: b.SectionsLeftOut, Unplaced: b.Unplaced}
		for k, x := range b.Kinds {
			block.Kinds[k] = AlongLorryKind{Kind: x.Kind, Count: x.N}
		}
		for k, x := range b.Items {
			var loc *Position
			if x.Lat != nil && x.Lon != nil {
				loc = &Position{Lat: *x.Lat, Lon: *x.Lon}
			}
			from, to := alongJunctions(x.From, x.To)
			signs := x.Exceptions
			if signs == nil {
				signs = []string{}
			}
			block.Items[k] = AlongLorryRestriction{SourceFamily: x.Family, ID: strconv.FormatInt(x.ID, 10), Kind: x.Kind, Sign: x.Sign, Value: x.Value, Unit: x.Unit,
				AdditionalSigns: signs, Times: x.Times, Days: x.Days, Street: x.Street, Municipality: x.Municipality, Location: loc, JunctionFrom: from, JunctionTo: to,
				DaysTranslation: messageTranslation(x.DaysTranslation), SignTranslations: signTranslations(x.Signs)}
		}
		for k, x := range b.Stretches {
			from, to := alongJunctions(x.From, x.To)
			block.Stretches[k] = AlongLorryStretch{Text: roads.LorryPriorityPlain(language), Sections: x.Sections, Location: Position{Lat: x.At.Lat, Lon: x.At.Lon},
				JunctionFrom: from, JunctionTo: to}
		}
		for _, d := range b.ODbLDatabases {
			if !slices.Contains(dbs, d) {
				dbs = append(dbs, d)
			}
		}
		out.Blocks[i] = block
	}
	if offer := roads.LorryODbLOffer(dbs, language); offer != "" {
		out.OdblOffer = &offer
	}
	return out
}

func alongBridges(b *roads.Bridges) *AlongBridges {
	if b == nil {
		return nil
	}
	out := &AlongBridges{Outcome: b.Outcome, Items: make([]AlongBridge, len(b.Items))}
	for i, x := range b.Items {
		loc, j := alongPlace(x.At, x.Junction)
		out.Items[i] = AlongBridge{SourceFamily: x.Family, Name: x.Name, NameBy: optional(x.NameBy), State: x.State, Text: x.Text, Location: loc, PositionApproximate: x.ByCode, Junction: j, TextTranslation: messageTranslation(x.Translation)}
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
	op.Description = "What the platform's motorway page shows along one motorway, card by card, each part asked in needs with its own outcome: messages (the police and Land messages of the motorway within 2 km of its line, folded as the page folds them, with the signed detours they name and each Land's police sight), bridges (Schleswig-Holstein's bridge states along it, one read with the messages), borders (the motorway's own border crossings within 3 km of its line), detours (the signed motorway detours within 1 km of it and the standing detours on it, one read with the borders), lorry_network (the two ODbL lorry networks, NRW.Mobidrom's SEVAS and ivm's Lkw-Vorrangnetz, each a block of its own counted apart: their restrictions and priority sections within 100 m of the line, with the share-alike offer; for information, never a route), webcams (Hamburg's traffic-view cameras within 1 km of the motorway's line, while the camera list is current). The parts run side by side, each within its own deadline: one that fails or does not finish answers unavailable or timeout and the others still answer; one whose sources the key may not read answers withheld, named in meta.warnings. Credited are the sources of the parts that list rows. Needs the scope roads."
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
			Borders: alongBorders(a.Borders), Detours: alongSignedDetours(a.Detours), Lorry: alongLorry(a.Lorry, answerLanguage(ctx)), Webcams: alongWebcams(a.Webcams)}
		return &MotorwayAlongOutput{CacheControl: noStore, Body: MotorwayAlongEnvelope{Data: data,
			Meta: s.dataMeta(ctx, a.Meta.Families, a.Meta.At, a.Meta.Partial, alongPartialDetail), Links: s.selfLink(ctx)}}, nil
	})
}
