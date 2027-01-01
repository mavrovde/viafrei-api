package httpapi

import (
	"context"
	"fmt"
	"maps"
	"slices"
	"strconv"
	"time"

	_ "time/tzdata" // the Europe/Berlin rendering never depends on the host

	"github.com/danielgtaylor/huma/v2"

	"github.com/mavrovde/viafrei-api/internal/app/features"
	"github.com/mavrovde/viafrei-api/internal/domain/answers"
	"github.com/mavrovde/viafrei-api/internal/domain/provenance"
	"github.com/mavrovde/viafrei-api/internal/domain/roads"
)

// The road-conditions operations: what is happening on a motorway, on the
// roads near a position, and one situation by its id (FR-ROAD).

// berlin is the zone every *Local member is rendered in (CONV-004); the
// zone database is embedded, so loading it cannot fail.
var berlin, _ = time.LoadLocation("Europe/Berlin")

// local renders an instant in Europe/Berlin time, RFC 3339 with its offset.
func local(t time.Time) string { return t.In(berlin).Format(time.RFC3339) }

// TimeWindow is a validity: an instant in UTC and its Europe/Berlin
// rendering (CONV-004); until is null when open-ended.
type TimeWindow struct {
	From       time.Time  `json:"from" doc:"Start of the validity."`
	FromLocal  string     `json:"fromLocal" format:"date-time" doc:"from in Europe/Berlin time."`
	Until      *time.Time `json:"until" nullable:"true" doc:"End of the validity; null when open-ended."`
	UntilLocal *string    `json:"untilLocal" nullable:"true" format:"date-time" doc:"until in Europe/Berlin time; null when until is."`
}

func timeWindow(from time.Time, until *time.Time) TimeWindow {
	w := TimeWindow{From: from.UTC(), FromLocal: local(from)}
	if until != nil {
		u, l := until.UTC(), local(*until)
		w.Until, w.UntilLocal = &u, &l
	}
	return w
}

// Lanes are the closed and total lanes of a carriageway, where published.
type Lanes struct {
	Closed *int `json:"closed" nullable:"true" doc:"Lanes closed; null when not published."`
	Total  *int `json:"total" nullable:"true" doc:"Lanes in total; null when not published."`
}

// RoadPosition is where a situation lies along its road (chainage) and on
// its motorway's junction register.
type RoadPosition struct {
	FromKm             *float64 `json:"fromKm" nullable:"true" doc:"Kilometre of the situation along the road, one decimal. A projection of its location onto the road's line, measured over the road's parts in their order and scaled to the road's published length; not a signed chainage. Null on answers that are not about one road."`
	ToKm               *float64 `json:"toKm" nullable:"true" doc:"Kilometre where the situation ends; null while the service holds no extent along the road."`
	JunctionFrom       *string  `json:"junctionFrom" nullable:"true" doc:"The junction the situation lies after, by its name in the BASt location code list (Nürnberg-Nord), as the platform's motorway page places an entry: on the motorway's named junctions in the order of the road, the situation's point projected onto the road's line (within 2 km; at a junction within 300 m of it), else, for an Autobahn GmbH message, the two ends of the stretch its title names (A3 | X - Y) matched against the register's names. A stretch between two junctions is read in the direction of travel where an Autobahn GmbH message signs a destination the register locates (junctionFrom the junction a driver reaches first), else in the register's order. Equal to junctionTo when the situation lies at one junction. A traffic message other than the Autobahn GmbH's is placed by its point alone. Null when it is placed on no junction, on a road that is no motorway of the register, or for a key that may not read the location code list."`
	JunctionFromNumber *string  `json:"junctionFromNumber" nullable:"true" doc:"The number of junctionFrom in the BASt location code list (85); null when it has none or junctionFrom is null. The platform's entry says bei AS Nürnberg-Nord (85)."`
	JunctionFromKind   *string  `json:"junctionFromKind" nullable:"true" enum:"interchange,triangle,junction" doc:"What junctionFrom is, as MotorwayJunction.kind says it: interchange (Autobahnkreuz, AK), triangle (Autobahndreieck, AD) or junction (Anschlussstelle, AS, and any other point of the list); null when junctionFrom is null."`
	JunctionTo         *string  `json:"junctionTo" nullable:"true" doc:"The junction the situation lies before, as junctionFrom names it; equal to junctionFrom when the situation lies at one junction; null when junctionFrom is."`
	JunctionToNumber   *string  `json:"junctionToNumber" nullable:"true" doc:"The number of junctionTo in the BASt location code list; null when it has none or junctionTo is null."`
	JunctionToKind     *string  `json:"junctionToKind" nullable:"true" enum:"interchange,triangle,junction" doc:"What junctionTo is, as junctionFromKind says it; null when junctionTo is null."`
}

// SituationTown is the town of the stretch a situation is placed on.
type SituationTown struct {
	ID   string  `json:"id" doc:"The place's id, as getPlaceOverview takes it."`
	Name string  `json:"name" doc:"The municipality's name."`
	Slug *string `json:"slug" nullable:"true" doc:"The place's slug (koeln-05315000), as listCatalogue lists it; null when it has no place page."`
}

// NearMunicipality is the municipality near a situation's point.
type NearMunicipality struct {
	ID        string  `json:"id" doc:"The place's id, as getPlaceOverview takes it."`
	Name      string  `json:"name" example:"Musterstadt" doc:"The municipality's name."`
	Slug      *string `json:"slug" nullable:"true" doc:"The place's slug (koeln-05315000), as listCatalogue lists it; null when it has no place page."`
	District  *string `json:"district" nullable:"true" example:"Musterkreis" doc:"The name of the municipality's district (Kreis or district-free city); null when the register names none."`
	Inside    bool    `json:"inside" doc:"True when the nearest address names it as its town; false when its centre is only the nearest: then the situation lies near it, and not necessarily in it."`
	DistanceM int     `json:"distanceM" example:"2400" doc:"Distance of the municipality's centre from location, in metres."`
}

// nearMunicipality is m as answered; nil for none.
func nearMunicipality(m *roads.NearMunicipality) *NearMunicipality {
	if m == nil {
		return nil
	}
	return &NearMunicipality{ID: m.ID, Name: m.Name, Slug: m.Slug, District: m.District, Inside: m.Inside, DistanceM: m.DistanceM}
}

// JamEnd is where a jam ends, in the publisher's words and read apart.
type JamEnd struct {
	Text  string   `json:"text" doc:"The place as the description words it (German, verbatim, at most 80 characters): what a client quotes when km, side and place are null."`
	Km    *float64 `json:"km" nullable:"true" doc:"How far past or before place the jam ends, in kilometres as published; null when not stated."`
	Side  *string  `json:"side" nullable:"true" enum:"past,before,at" doc:"past (hinter) or before (vor) place by km, or at place; null when the text has another shape, and then only text is said."`
	Place *string  `json:"place" nullable:"true" doc:"The place named, verbatim; null when the text has another shape."`
}

// HeadlineWord is a headline of ViaFrei's own in a language asked.
type HeadlineWord struct {
	Language string `json:"language" doc:"The language of text (BCP 47), the language asked."`
	Text     string `json:"text" doc:"The headline in that language."`
}

// RoadSituation is anything that affects travel on a road.
type RoadSituation struct {
	ID                     string              `json:"id"`
	Kind                   string              `json:"kind" enum:"closure,roadworks,jam,accident,hazard,restriction,weather,recommendation,other" doc:"What it is. recommendation: a strategy a traffic centre has switched, its recommendation of a route; it restricts nobody, gives the lamp no signal and is counted as no restriction. Open enumeration; treat an unknown value as other."`
	Severity               string              `json:"severity" enum:"info,minor,lane_closed,major,road_closed,other" doc:"Effect on traffic, ordered info < minor < lane_closed < major < road_closed; other when it cannot be graded. Open enumeration."`
	Road                   *string             `json:"road" nullable:"true" doc:"The road reference without spaces (A8); null when the situation is on no numbered road."`
	RoadType               string              `json:"roadType" enum:"motorway,federal,state,urban,other" doc:"The class of the road. Open enumeration; treat an unknown value as other."`
	Direction              string              `json:"direction" enum:"north,east,south,west,both,unknown" doc:"The affected carriageway."`
	DirectionText          *string             `json:"directionText" nullable:"true" doc:"The signed destination of the carriageway, as published; for the Autobahn GmbH, which publishes none, the destination its subtitle signs (Frankfurt -> Köln is Köln), as the platform's motorway page says Richtung Köln. Null when none is signed."`
	Location               *Position           `json:"location" doc:"Where it is; null when not published."`
	PositionApproximate    bool                `json:"positionApproximate,omitempty" doc:"true when location is the point of a location code (TMC): the position is approximate. Absent otherwise. Additive."`
	Validity               TimeWindow          `json:"validity" doc:"When it is in force. from is still ahead for one that is not in force now: the start of its next window where the publisher states windows (the nights of a works), else its own start."`
	StartUnknown           bool                `json:"startUnknown,omitempty" doc:"true when the publisher announces the situation as still to come and states no start ahead that can be read: it is not in force now, and validity.from is the past start it states, or the instant it was seen where it states none. Say that it is announced and that when it starts is not known. Absent otherwise."`
	Lanes                  *Lanes              `json:"lanes" doc:"Closed and total lanes; null when neither is published."`
	DelayMin               *int                `json:"delayMin" nullable:"true" doc:"The published delay in minutes; null when not published."`
	LengthM                *int                `json:"lengthM" nullable:"true" doc:"The published length in metres; null when not published."`
	Headline               string              `json:"headline" doc:"Plain text, in textLanguage: the publisher's title, or ViaFrei's own word for its kind (headlineBy), for a traffic message (stored without one) and for a title left out because it carries a raw exchange-format code the data terms do not let ViaFrei write out. Empty when no title is held and the data terms do not allow ViaFrei a word of its own: a client then shows its own name of kind, never an empty line. Never a record type or another code."`
	HeadlineBy             *string             `json:"headlineBy" nullable:"true" enum:"publisher,viafrei" doc:"Who worded headline: publisher, or viafrei for a word of ViaFrei's own fixed table; null when headline is empty. Open enumeration."`
	HeadlineTranslation    *HeadlineWord       `json:"headlineTranslation,omitempty" doc:"A headline worded by viafrei in the language asked (lang, on the operations that take the site's languages), from the same fixed table: en, ru, bg, uk, ro or tr. Absent for German, for any other language and for a publisher's headline: show headline."`
	Description            *string             `json:"description" nullable:"true" doc:"Plain text, in textLanguage; null when not published, or when left out: a text that carries a raw exchange-format code and may not be changed is left out as a whole."`
	WordsPhase             *WordsPhase         `json:"wordsPhase,omitempty" doc:"The phase of the works description is of, when the publisher tells the works in phases with their own times: its start and end, and whether it is in force. Absent when description is of the whole works: then validity's from and until are its times."`
	TextLanguage           string              `json:"textLanguage" doc:"The language of headline and description (BCP 47)."`
	Subtitle               *string             `json:"subtitle" nullable:"true" doc:"The publisher's second line, in textLanguage (on Autobahn GmbH messages the carriageway's direction); null when not published."`
	Blocked                bool                `json:"blocked" doc:"Whether the publisher states the carriageway is blocked; false when it does not say."`
	ClosureScope           *string             `json:"closureScope" nullable:"true" enum:"ramp,carriageway" doc:"For a closure, what it closes where the publisher says: ramp, a junction's entry or exit (the Autobahn GmbH's closures of an Anschlussstelle), or carriageway, the road itself. Null for any other kind, and for a closure whose publisher does not say (a traffic message's closure). Open enumeration."`
	UpdatedAt              time.Time           `json:"updatedAt" doc:"When the situation last changed."`
	UpdatedAtLocal         string              `json:"updatedAtLocal" format:"date-time" doc:"updatedAt in Europe/Berlin time."`
	Position               *RoadPosition       `json:"position" doc:"Where it lies along its road: its chainage on the answers about one road, and the junctions of its motorway it lies between on every answer. Null when it has neither."`
	DistanceM              *int                `json:"distanceM,omitempty" doc:"Distance from the asked position in metres. Present on the conditions near a position."`
	SourceFamily           string              `json:"sourceFamily" doc:"The source family of the item; its attribution is in meta.attribution."`
	AlsoFrom               []string            `json:"alsoFrom,omitempty" doc:"The other source families that state this same situation, listed once: a city's roadworks a road administration publishes too, or a motorway's works two planning lists hold. Name each beside sourceFamily; each one's attribution is in meta.attribution. Absent when one family states it."`
	Place                  *string             `json:"place,omitempty" doc:"A city roadwork's place in its publisher's own words, German: a street, a stretch or a whole sentence, with the house number where it is published, up to a word that names a client, a firm or a contact. Present on the conditions near a position, where the publisher states one; show it as published, never translated."`
	Works                  []WorksParty        `json:"works,omitempty" doc:"Who a city roadwork is done for or by, as its publisher names them: public bodies and companies alone, from a reviewed list. A name not on the list is left out and not marked, so an absent field does not say the publisher names nobody. Present on the conditions near a position."`
	WorkFacts              *WorkFacts          `json:"workFacts,omitempty" doc:"What a city's or a Land's own roadwork states of the road beside its length (lengthM) and lanes, as its publisher gives it. Present on the conditions near a position, where these works are answered; absent when none of it is published."`
	Sections               []RoadSection       `json:"sections,omitempty" doc:"The sections of a city's or a Land's own roadwork whose publisher states one work in several rows of the same words (a stretch each, or each direction of the road): the work is listed and counted once, and here is every row of it, this one's own among them, nearest first, with what differs between them. The situation itself is ONE of these rows, the gravest, then the nearest: its own validity, location, distanceM, place, lanes, lengthM and workFacts are that row's alone and not the whole work's, whose period, stretch and distance are read from the sections; its works names every section's parties. Two rows are one work when source, road, headline and description are the same (without a road, the place too), both are in force now or both are still to come, and they lie within roads.work_sections_m of one another. Present on the conditions near a position; absent for a work of one row."`
	EventKey               *string             `json:"eventKey" nullable:"true" doc:"The platform's own key of the event, stable across ticks: its source, the source record and the publisher's key (source:sourceId#sourceKey), as the platform keys its road events. A client that keeps a permalink to an event hashes it. Null for a situation of no such record (a city's roadworks)."`
	JamEnd                 *JamEnd             `json:"jamEnd" doc:"For a jam, where it ends as the publisher's description words it: the first place of its line \"zwischen X und Y\", as the platform's motorway page says it; null for any other kind, or when no line says it."`
	Town                   *SituationTown      `json:"town" doc:"The town of the stretch the situation is placed on, as the platform's motorway page names it in an entry's where line: the town of junctionFrom or junctionTo in the register's order (the earlier one's when it has one), a junction's town being the nearest municipality of 10,000 people or more within 10 km of it (BKG). Null when the situation is placed on no junction, when neither junction has a town, or for a key that may not read the municipalities."`
	NearMunicipality       *NearMunicipality   `json:"nearMunicipality,omitempty" doc:"The municipality of location (BKG), for a situation that is placed on no junction: what to say of where it is when its publisher gives a road and a point alone. As getLocation chooses it: the town of the nearest address (inside true: say the town), else the municipality of the situation's own Land whose centre is nearest (inside false: say near it, as the register holds centres and no boundaries). Absent without a location, when position names a junction, when neither is found, for a situation beyond the first roads.municipality_reads of an answer, and for a key that may not read the municipalities."`
	DescriptionTranslation *MessageTranslation `json:"descriptionTranslation,omitempty" doc:"The description in the language asked (lang, on the operations that take the site's languages), present only when a language other than German is asked and the publisher's licence permits a translation: done with the translation, pending while it is made (show the description, in German, meanwhile), none when no translator serves this instance (show the German). Absent: show the description as published."`
	TitleTranslation       *MessageTranslation `json:"titleTranslation,omitempty" doc:"A city roadwork's headline, its publisher's title, in the language asked, as descriptionTranslation: done, pending or none. Absent for any other situation (a traffic message's headline is ViaFrei's own word, given in the language by headlineTranslation), when lang is German or not asked, and when the source may not be translated."`
	AutobahnList           *string             `json:"autobahnList" nullable:"true" enum:"warning,roadworks,closure,closure_entry_exit" doc:"For a situation of the Autobahn GmbH (sourceFamily autobahn), the list the Autobahn GmbH published the item in: warning, roadworks, closure (the carriageway's closures, those roadWide.closures counts) or closure_entry_exit (a junction's entry or exit closed). It differs from kind where the publisher marks a warning or roadworks blocked: kind and severity say what the situation is, autobahnList where it was listed. Null for any other publisher. Open enumeration."`
	Scope                  string              `json:"scope" enum:"national,land,city" doc:"How far the source (sourceFamily) reaches: national, one Land, or a city or district. Open enumeration."`
	Precedence             int                 `json:"precedence" doc:"Which source's row to keep when two of an answer state one event: the lowest number; equal numbers have no order. 1000 for a source without a rank of its own."`
	MotorwayOperator       bool                `json:"motorwayOperator" doc:"True when the source is the motorways' own operator."`
	PlannedOnly            bool                `json:"plannedOnly" doc:"True when the source publishes plans only: its row says that works are planned for the time, never that they are under way."`
	State                  *string             `json:"state" nullable:"true" doc:"The two-digit key of the Land the situation lies in: the Land the platform placed it in from its point (the nearest municipality centre, as listStateRoadConditions places them), stored with the situation, or looked up on a Land's answer. Null when it is placed in none."`
}

// RoadSection is one section of a roadwork told once.
type RoadSection struct {
	ID        string       `json:"id" doc:"The section's own id, as the situation's."`
	Kind      string       `json:"kind" doc:"As the situation's kind."`
	Severity  string       `json:"severity" doc:"As the situation's severity."`
	Validity  TimeWindow   `json:"validity" doc:"When the section is in force."`
	Location  Position     `json:"location"`
	DistanceM int          `json:"distanceM" doc:"Distance of the section from the asked position in metres."`
	Place     *string      `json:"place" nullable:"true" doc:"The section's place, as the situation's place; null when not published."`
	Lanes     *Lanes       `json:"lanes" doc:"Closed and total lanes of the section; null when neither is published."`
	LengthM   *int         `json:"lengthM" nullable:"true" doc:"The section's published length in metres; null when not published."`
	WorkFacts *WorkFacts   `json:"workFacts,omitempty" doc:"As the situation's workFacts; absent when none of it is published for the section."`
	Works     []WorksParty `json:"works,omitempty" doc:"Who this section is done for or by, as the situation's works; absent when no party of it is answered."`
}

// roadSections are the sections of a situation as answered; nil for none.
func roadSections(sections []roads.Situation) []RoadSection {
	var out []RoadSection
	for _, v := range sections {
		out = append(out, RoadSection{ID: v.PublicID(), Kind: string(v.Kind), Severity: string(v.Severity), Validity: timeWindow(v.From, v.Until),
			Location: position(*v.Location), DistanceM: *v.DistanceM, Place: v.PlaceText, Lanes: lanesOf(v), LengthM: v.LengthM, WorkFacts: workFacts(v.WorkFacts), Works: worksParties(v.Works)})
	}
	return out
}

// lanesOf are a situation's lanes; nil when none is published.
func lanesOf(v roads.Situation) *Lanes {
	if v.LanesClosed == nil && v.LanesTotal == nil {
		return nil
	}
	return &Lanes{Closed: v.LanesClosed, Total: v.LanesTotal}
}

// WorksParty is a public body or a company a city roadwork names.
type WorksParty struct {
	Role string `json:"role" enum:"client,contractor,responsible,requester" example:"client" doc:"What the publisher names it as: client (who commissions the works), contractor (who carries them out), responsible (who answers for them) or requester (at whose request they are done). Open enumeration."`
	Name string `json:"name" example:"Stadt Musterstadt" doc:"The name as published; never translated."`
	Kind string `json:"kind" enum:"public,company" example:"public" doc:"public: an authority or another public body; company: a company or a utility. Open enumeration."`
}

// worksParties are the parties of a situation as answered; nil for none.
func worksParties(parties []roads.WorksParty) []WorksParty {
	var out []WorksParty
	for _, p := range parties {
		out = append(out, WorksParty{Role: string(p.Role), Name: p.Name, Kind: string(p.Kind)})
	}
	return out
}

// WorkFacts are what a publisher states of a roadwork; null is not published.
type WorkFacts struct {
	RemainingWidthM        *float64            `json:"remainingWidthM" nullable:"true" example:"3" doc:"The width left for vehicles, in metres. A published 0 is no width and is null here."`
	MaxWeightT             *float64            `json:"maxWeightT" nullable:"true" example:"3.5" doc:"The weight limit at the works, in tonnes."`
	SpeedLimitKmh          *int                `json:"speedLimitKmh" nullable:"true" example:"30" doc:"The speed limit at the works, in km/h."`
	HoursText              *string             `json:"hoursText" nullable:"true" example:"Mo,Di,Mi,Do,Fr: 6:00-18:00" doc:"The days and hours of the work in the publisher's words, Berlin time. It says when people work there, not whether the road is closed now."`
	HoursTextTranslation   *MessageTranslation `json:"hoursTextTranslation,omitempty" doc:"hoursText in the language asked (lang), as descriptionTranslation: done, pending or none; absent when lang is German or not asked, or the source may not be translated."`
	From                   *string             `json:"from" nullable:"true" doc:"Where the stretch begins: a street, a cross street, or a house number of the street in place."`
	To                     *string             `json:"to" nullable:"true" doc:"Where the stretch ends, as from."`
	ClosedPaths            []string            `json:"closedPaths" nullable:"true" enum:"carriageway,footway,cycleway" doc:"The parts of the road the publisher says are closed. A half-side, partial or passing closure is not among them. Open enumeration."`
	Explanation            *string             `json:"explanation" nullable:"true" doc:"What is built and why, in the publisher's words, German; it can be long."`
	ExplanationTranslation *MessageTranslation `json:"explanationTranslation,omitempty" doc:"The explanation in the language asked (lang), as descriptionTranslation: done, pending or none; absent when lang is German or not asked, or the source may not be translated."`
	PublisherPage          *string             `json:"publisherPage" nullable:"true" doc:"The publisher's page of this very work; null when it links none, or only a start page."`
}

func workFacts(f *roads.WorkFacts) *WorkFacts {
	if f == nil {
		return nil
	}
	out := &WorkFacts{RemainingWidthM: f.RemainingWidthM, MaxWeightT: f.MaxWeightT, SpeedLimitKmh: f.SpeedLimitKmh, HoursText: f.Hours, HoursTextTranslation: messageTranslation(f.HoursTranslation),
		From: f.From, To: f.To, Explanation: f.Explanation, ExplanationTranslation: messageTranslation(f.ExplanationTranslation), PublisherPage: f.Page}
	for _, p := range f.Closed {
		out.ClosedPaths = append(out.ClosedPaths, string(p))
	}
	return out
}

// WordsPhase is the phase of the works a message's words are of.
type WordsPhase struct {
	From  *time.Time `json:"from" nullable:"true" doc:"The start of the phase; null when the publisher states none."`
	Until *time.Time `json:"until" nullable:"true" doc:"The end of the phase; null when the publisher states none."`
	State string     `json:"state" enum:"in_force,not_begun,ended" doc:"The phase at the time of the answer. not_begun: the works are between two phases, or all of them are ahead, and the words tell the next one; ended: the last phase is over. Words of a phase not in force say nothing about the road now."`
}

func wordsPhase(p *roads.WordsPhase) *WordsPhase {
	if p == nil {
		return nil
	}
	return &WordsPhase{From: utc(p.From), Until: utc(p.Until), State: p.State}
}

func roadSituation(v roads.Situation) RoadSituation {
	out := RoadSituation{
		ID: v.PublicID(), Kind: string(v.Kind), Severity: string(v.Severity), Road: v.Road, RoadType: string(v.Class),
		Direction: string(v.Direction), DirectionText: v.Towards, Validity: timeWindow(v.From, v.Until), StartUnknown: v.StartUnknown,
		DelayMin: v.DelayMin, LengthM: v.LengthM, Headline: v.Headline, Description: v.Description, WordsPhase: wordsPhase(v.WordsPhase),
		TextLanguage: v.TextLanguage, Subtitle: v.Subtitle, Blocked: v.Blocked, ClosureScope: optional(string(v.ClosureScope)),
		UpdatedAt: v.UpdatedAt.UTC(), UpdatedAtLocal: local(v.UpdatedAt),
		PositionApproximate: v.ByCode, DistanceM: v.DistanceM, SourceFamily: v.Family, AlsoFrom: v.AlsoFrom, Place: v.PlaceText, Works: worksParties(v.Works), WorkFacts: workFacts(v.WorkFacts), NearMunicipality: nearMunicipality(v.Near), Sections: roadSections(v.Sections), EventKey: v.EventKey, State: v.State, AutobahnList: v.AutobahnList, DescriptionTranslation: messageTranslation(v.Translation), TitleTranslation: messageTranslation(v.TitleTranslation),
	}
	how := answers.Of(v.Family)
	out.Scope, out.Precedence, out.MotorwayOperator, out.PlannedOnly = how.Scope, how.DuplicateRank, how.MotorwayOperator, how.Plan == answers.PlansOnly
	if v.Headline != "" {
		by := roads.HeadlineByPublisher
		if v.HeadlineBy != "" {
			by = v.HeadlineBy
		}
		out.HeadlineBy = &by
	}
	if h := v.HeadlineIn; h != nil {
		out.HeadlineTranslation = &HeadlineWord{Language: h.Lang, Text: h.Text}
	}
	if v.AtKm != nil || v.Place.Placed() {
		out.Position = &RoadPosition{FromKm: v.AtKm}
	}
	if p := v.Place; p.Placed() {
		from, to := *p.From, *p.To
		out.Position.JunctionFrom, out.Position.JunctionFromNumber, out.Position.JunctionFromKind = &from.Name, from.No, junctionKind(from.Type)
		out.Position.JunctionTo, out.Position.JunctionToNumber, out.Position.JunctionToKind = &to.Name, to.No, junctionKind(to.Type)
		if t := p.Town; t != nil {
			out.Town = &SituationTown{ID: t.ID, Name: t.Name, Slug: t.Slug}
		}
	}
	if v.Location != nil {
		p := position(*v.Location)
		out.Location = &p
	}
	out.Lanes = lanesOf(v)
	if e := v.JamEnd; e != nil {
		out.JamEnd = &JamEnd{Text: e.Text, Km: e.Km, Side: e.Side, Place: e.Place}
	}
	return out
}

// SourceStamp is one source family's Stand.
type SourceStamp struct {
	Family         string     `json:"family" doc:"The source family; its attribution is in meta.attribution."`
	CheckedAt      time.Time  `json:"lastCheckedAt" doc:"When the family was last checked: its newest confirmation, or its data's instant when that is newer or it was never confirmed."`
	UnchangedSince *time.Time `json:"unchangedSince" nullable:"true" doc:"The instant of the family's data (meta.freshness dataAsOf); null when unknown."`
	PossiblyStale  bool       `json:"possiblyStale" doc:"True when checkedAt is more than three of the family's own cycles before the answer's instant, as the platform judges a source; never for a family whose cycle no register states."`
}

// sourceStamps states the Stand of each stamp at the answer's instant.
func sourceStamps(stamps []roads.Stamp, at time.Time) []SourceStamp {
	out := make([]SourceStamp, len(stamps))
	for i, s := range stamps {
		out[i] = SourceStamp{Family: s.Family, CheckedAt: s.CheckedAt.UTC(), UnchangedSince: utcOrNil(s.UnchangedSince), PossiblyStale: s.PossiblyStale(at)}
	}
	return out
}

// utcOrNil is t in UTC, nil for nil.
func utcOrNil(t *time.Time) *time.Time {
	if t == nil {
		return nil
	}
	u := t.UTC()
	return &u
}

func roadSituations(list []roads.Situation) []RoadSituation {
	out := make([]RoadSituation, len(list))
	for i, v := range list {
		out[i] = roadSituation(v)
	}
	return out
}

// noteLamp tells the cache what a conditions answer rests on besides the
// families it attributes: every family the lamp read, with its
// confirmation; the lamp's reference rows; the lamp and its reason, which
// the clock alone can change; and the earliest instant it does.
func noteLamp(ctx context.Context, c features.Conditions) {
	noteSight(ctx, "roads", c.Read.Roads)
	noteSight(ctx, "weather", c.Read.Weather)
	reason := ""
	if c.Reason != nil {
		reason = string(*c.Reason)
	}
	shown := "lamp " + string(c.Lamp) + " " + reason
	for _, r := range c.Reasons {
		shown += fmt.Sprintf(" %s=%d", r.Reason, r.Count)
	}
	for _, g := range c.Sight {
		shown += " " + g.Group + ":" + g.Family + ":" + g.Land + "=" + string(g.State)
	}
	noteShown(ctx, shown)
	noteChanges(ctx, c.ChangesAt)
}

// LampReason is one reason of a lamp and how many give it.
type LampReason struct {
	Reason string `json:"reason" enum:"road_closed,ramp_closed,safety,bridge_closed,long_jam,jam,weather_warning,slippery,warning,narrowing,limited_sight" example:"narrowing" doc:"The reason, as lampReason names it. Open enumeration."`
	Lamp   string `json:"lamp" enum:"red,amber" doc:"The colour this reason gives on its own."`
	Count  int    `json:"count" minimum:"1" example:"3" doc:"How many give it: situations or weather warnings, or, for limited_sight, the groups of sight that are not fresh."`
}

// LampSight is the sight of one group the lamp read.
type LampSight struct {
	Group  string  `json:"group" example:"roads" doc:"The group: roads (one entry per roads family read, and one without a family for the roads families the key may not read), weather (the official weather warnings, judged as a whole) or messages (the traffic messages of one Land). Open enumeration."`
	State  string  `json:"state" enum:"fresh,stale,missing" doc:"fresh: current; stale: past its freshness threshold; missing: no data, not readable with the key, or no source covers it. Any state but fresh is a limited_sight reason."`
	Family *string `json:"family" nullable:"true" example:"autobahn" doc:"The roads family judged; null for any other group and for the roads families the key may not read."`
	Land   *string `json:"land" nullable:"true" example:"09" doc:"The Land of the traffic messages judged; null for any other group, and for messages when no Land is in scope."`
}

// lampReasons are the reasons of a conditions answer, empty for green.
func lampReasons(c features.Conditions) []LampReason {
	out := make([]LampReason, len(c.Reasons))
	for i, r := range c.Reasons {
		out[i] = LampReason{Reason: string(r.Reason), Lamp: string(r.Lamp), Count: r.Count}
	}
	return out
}

// lampSight is the sight of a conditions answer.
func lampSight(c features.Conditions) []LampSight {
	out := make([]LampSight, len(c.Sight))
	for i, g := range c.Sight {
		out[i] = LampSight{Group: g.Group, State: string(g.State), Family: optional(g.Family), Land: optional(g.Land)}
	}
	return out
}

// optional is s, or nil when empty.
func optional(s string) *string {
	if s == "" {
		return nil
	}
	return &s
}

// noteChanges records the instant an answer changes with the clock alone,
// when there is one.
func noteChanges(ctx context.Context, t *time.Time) {
	if t != nil {
		noteChangesAt(ctx, *t)
	}
}

func lampReason(r *roads.Reason) *string {
	if r == nil {
		return nil
	}
	s := string(*r)
	return &s
}

// SituationFilters are the filters of the conditions operations.
type SituationFilters struct {
	Kinds       []string `query:"kinds" enum:"closure,roadworks,jam,accident,hazard,restriction,weather,recommendation,other" doc:"Only these kinds, comma-separated; other keeps the kinds that cannot be mapped. Default: every kind. A work that closes its road is a closure; around a position and over a window ahead, roadworks alone keeps a city's works that close their road too, each under its own kind, closure. A city's events and notices that close no road are no roadworks: ask restriction or other for them."`
	MinSeverity string   `query:"min_severity" enum:"info,minor,lane_closed,major,road_closed" default:"info" doc:"Only situations at or above this severity; info also keeps those that cannot be graded."`
}

// SituationWindow asks for the situations whose validity overlaps a window
// instead of those in force now.
type SituationWindow struct {
	HorizonDays int    `query:"horizon_days" minimum:"0" maximum:"14" doc:"Also the situations that start within this many days from now: the window is now to now plus the days, and every situation in force now is kept and every one that begins in it. 0, the default, keeps those in force now. Not with from or to."`
	From        string `query:"from" format:"date" doc:"The first day of a window of German calendar days (Europe/Berlin), YYYY-MM-DD: a situation is kept when it is stated to last until the window or to begin before its end; a window that holds the present keeps every situation in force now too, one with no stated end is in no window that begins later. Default: today, when to is given."`
	To          string `query:"to" format:"date" doc:"The last day of the window, inclusive, YYYY-MM-DD. Default: 7 days after from. The window spans at most 92 days."`
}

// check refuses a window that cannot be read.
func (w SituationWindow) check() []error {
	if _, _, err := roads.DayWindow(time.Now(), w.HorizonDays, w.From, w.To); err != nil {
		return []error{&huma.ErrorDetail{Location: "query.from", Message: err.Error(), Value: w.From + ".." + w.To}}
	}
	return nil
}

// asked reports whether a window was asked for.
func (w SituationWindow) asked() bool { return w.HorizonDays > 0 || w.From != "" || w.To != "" }

func (f SituationFilters) filter() roads.Filter {
	out := roads.Filter{MinSeverity: roads.Severity(f.MinSeverity)}
	for _, k := range f.Kinds {
		out.Kinds = append(out.Kinds, roads.Kind(k))
	}
	return out
}

// windowed is the filter with the window at now: an answer over a window
// moves with the clock. One of calendar days changes at its read; the far end
// of a horizon moves in steps of the roads' max-age, never short of the days
// asked for, so its answer is kept and found unchanged within a step as one
// about now is (what starts or ends meanwhile ends it: Page.ChangesAt).
func (s *server) windowed(ctx context.Context, f roads.Filter, w SituationWindow) roads.Filter {
	if !w.asked() {
		return f
	}
	now := s.at()
	f.From, f.Until, _ = roads.DayWindow(now, w.HorizonDays, w.From, w.To)
	f.Horizon = time.Duration(w.HorizonDays) * 24 * time.Hour
	f.Ahead = true
	if step := s.cfg.Cache.MaxAge.Roads; w.HorizonDays > 0 && step > 0 {
		next := now.Truncate(step).Add(step)
		f.Until = next.Add(f.Horizon)
		noteChangesAt(ctx, next)
		return f
	}
	noteChangesAt(ctx, now)
	return f
}

// FilterQuery is the filter part of meta.query of a conditions answer.
type FilterQuery struct {
	Kinds       []string   `json:"kinds" doc:"The kinds asked for; empty for every kind."`
	MinSeverity string     `json:"minSeverity"`
	WindowFrom  *time.Time `json:"windowFrom,omitempty" doc:"The start of the window asked for (horizon_days, or from and to); absent for the situations in force now."`
	WindowUntil *time.Time `json:"windowUntil,omitempty" doc:"The end of the window asked for; that of horizon_days is the days after the next whole step of the roads' max-age, a minute by default. Absent for the situations in force now."`
}

func filterQuery(f roads.Filter) FilterQuery {
	out := FilterQuery{Kinds: []string{}, MinSeverity: string(f.MinSeverity)}
	if !f.Until.IsZero() {
		from, until := f.From.UTC(), f.Until.UTC()
		out.WindowFrom, out.WindowUntil = &from, &until
	}
	for _, k := range f.Kinds {
		out.Kinds = append(out.Kinds, string(k))
	}
	return out
}

// ------------------------------------------------------- motorway conditions

// MotorwayInput is the input of getMotorwayConditions.
type MotorwayInput struct {
	Road      string `path:"road" maxLength:"6" pattern:"^[AaBbLlSs] ?[0-9]{1,4}$" example:"A8" doc:"The road reference, case-insensitive, with an optional space (A8, a 8): a motorway (A), a federal road (B), a Landesstraße (L) or a Staatsstraße (S). A Kreisstraße (K) is no reference, its number repeating in every Kreis."`
	Direction string `query:"direction" enum:"north,east,south,west,both" default:"both" doc:"The carriageway; both keeps every situation. A direction keeps that carriageway's situations, those on both and those whose direction is unknown."`
	FromExit  string `query:"from_exit" pattern:"^58:1:[0-9]{1,6}$" example:"58:1:10520" doc:"An end of a stretch of a motorway the road register holds: one of its exits, by the id listMotorways gives it. With to_exit the stretch runs between the two in the road's order, whichever is named first; alone, to the road's last junction (to_exit alone: from its first). The situations listed and counted, and the lamp's messages, weather warnings and Länder, are those of the stretch: a situation is in it when the named junction nearest its point, within 15 km, lies in it, as the platform's motorway page places a row; one placed at no junction is in none. A stretch of the whole road is the road. data.motorway, data.roadWide and data.roadStatus stay the whole road's. An id that is no junction of the road is a 400."`
	ToExit    string `query:"to_exit" pattern:"^58:1:[0-9]{1,6}$" example:"58:1:10531" doc:"The other end of the stretch, as from_exit."`
	SituationFilters
	SituationWindow
	Limit  int    `query:"limit" minimum:"1" maximum:"100" doc:"Most situations to return. Default: pagination.default_limit."`
	Cursor string `query:"cursor" pattern:"^[0-9]{1,4}$" doc:"The meta.page.nextCursor of the page before; omit for the first page."`
	road   string
	offset int
}

// Resolve reads the road reference into its canonical form (CONV-011; huma
// calls it after the schema checks).
func (in *MotorwayInput) Resolve(huma.Context) []error {
	road, err := roads.ParseAnyRoad(in.Road)
	if err != nil {
		return []error{&huma.ErrorDetail{Location: "path.road", Message: err.Error(), Value: in.Road}}
	}
	in.road = road
	in.offset, _ = strconv.Atoi(in.Cursor)
	return in.check()
}

// Corridor is the road a conditions answer is about.
type Corridor struct {
	Road      string   `json:"road" doc:"The road reference without spaces."`
	RoadType  string   `json:"roadType" enum:"motorway,federal,state,urban,other" doc:"Open enumeration; treat an unknown value as other."`
	Direction string   `json:"direction" enum:"north,east,south,west,both"`
	States    []string `json:"states" doc:"The ISO 3166-2 codes of the states the road crosses."`
}

// MotorwayData is the answer of getMotorwayConditions.
type MotorwayData struct {
	Corridor    Corridor         `json:"corridor"`
	Lamp        string           `json:"lamp" enum:"green,amber,red" doc:"The lamp over the question's scope (the road and direction, or the radius), whatever kinds and min_severity keep in the list, by the platform's motorway Ampel (amber is its yellow). It reads every situation in the scope as its record is read (the motorway operator's event, any other traffic message, a bridge's state) and every official weather warning in force in an area the road crosses, or within the radius. Red: a closure of the carriageway; a safety message by its words on any kind (a wrong-way driver, an object, a person or an animal on the road, an accident with the road closed); a closed bridge; a jam with a delay of 30 minutes or more; a weather warning of level 3 or 4. Amber: a closed entry, exit or junction link; a shorter jam or one with no delay; a weather warning of level 1 or 2; any other message (an accident without a closure, a restricted bridge, a situation that cannot be mapped); roadworks or a lane restriction on the carriageway (works on a ramp give no colour); or limited sight: a roads family stale or without data, a roads family the key may not read (meta.partial), the weather warnings not readable with the key or their source not current, or a state in scope whose traffic messages no current roads family the key may read covers. A situation's severity does not colour the lamp. Green when nothing gives a colour and every group read is current, which is no guarantee that the road is free."`
	LampReason  *string          `json:"lampReason" nullable:"true" enum:"road_closed,ramp_closed,safety,bridge_closed,long_jam,jam,weather_warning,slippery,warning,narrowing,limited_sight" doc:"Why the lamp has its colour: the first of its reasons, a red one before any amber one, and inside a colour in the platform's order, which is this enumeration's order; null for green. slippery is never given while the read contract holds no road-weather forecast. Open enumeration."`
	LampReasons []LampReason     `json:"lampReasons" doc:"Every reason of the lamp with how many give it, in lampReason's order (lampReason is the first); empty for green."`
	Sight       []LampSight      `json:"sight" doc:"The sight of every group the lamp read; any group not fresh keeps the lamp from green (limited_sight)."`
	Counts      []FamilyCount    `json:"counts" doc:"How many situations the filters keep, by source family, before limit and cursor (the platform's counts per publisher), in family order; empty when none."`
	Stamps      []SourceStamp    `json:"sourceStamps" doc:"The Stand of every attributed source family, as the platform's road status states each source's beside its credit, in family order: when it was last checked, when its data last changed, and whether it is possibly out of date. A family with neither instant has none."`
	Coverage    *RoadCoverage    `json:"coverage" doc:"Null for a road the road register holds. For a road it does not hold (a federal or Land road, or a motorway it lacks), the answer is read from the situations whose reference names the road, none placed along a line and no state named; coverage then says what was read, as the platform's roadworks-ahead answer says it: an empty list is no sites on what the named families publish, never a road with no works."`
	Situations  []RoadSituation  `json:"situations" doc:"In the platform's motorway status order: jams, closures, the other reports, then roadworks; within each, by traffic type (queuing, stationary, heavy, slow), delay descending, headline, then the publisher's id."`
	RoadWide    *RoadWide        `json:"roadWide" doc:"The whole road's figures as the platform's road-wide headline states them, on every page whatever limit and cursor ask: the road operator's counts at its newest sweep (as data.motorway.roadWide), the police and Land messages the lamp read in the scope by kind, the announced entries and the measured state. Null exactly when data.motorway is."`
	Motorway    *MotorwayBlock   `json:"motorway" doc:"The platform's motorway traffic answer for a motorway the road register holds, asked now, with a sweep of the road operator in the last 30 minutes: the road-wide counts, the measured state, the plan's works in force and the operator's entries with each jam's detail. Null for any other road, a window ahead, or a key that may not read the operator's events."`
	RoadStatus  *RoadStatusBlock `json:"roadStatus" doc:"The platform's road status by road number: the totals by bucket, the entries listed and hidden, the sources that answered with when each was last seen current, and on a motorway the road operator's switched strategies. Null when the key may read none of its sources."`
}

// RoadCoverage is what a conditions answer about a road the road register
// does not hold read.
type RoadCoverage struct {
	Registered bool     `json:"registered" doc:"Always false: the road register (the motorways of the Autobahn GmbH) does not hold the road."`
	RoadType   string   `json:"roadType" enum:"motorway,federal,state,urban,other" doc:"The class the reference names by its letter: A motorway, B federal, L and S state."`
	Families   []string `json:"families" doc:"The roads families read (those the key may read) that hold a situation on a road of this class, in name order; meta.attribution names their publishers. Empty when none does: no source read covers roads of this class."`
}

// MotorwayQuery is meta.query of getMotorwayConditions.
type MotorwayQuery struct {
	Road      string  `json:"road"`
	Direction string  `json:"direction"`
	FromExit  *string `json:"fromExit,omitempty" doc:"The from_exit asked for; absent when none."`
	ToExit    *string `json:"toExit,omitempty" doc:"The to_exit asked for; absent when none."`
	FilterQuery
}

// CursorPage is a page that a cursor continues.
type CursorPage struct {
	Page
	NextCursor *string `json:"nextCursor" nullable:"true" doc:"The cursor of the next page; null on the last."`
}

// cursorPage is the page of n situations read past offset, limit at most.
func cursorPage(limit, offset int, more bool, n int) CursorPage {
	out := CursorPage{Page: Page{Limit: limit, HasMore: more}}
	if more {
		next := strconv.Itoa(offset + n)
		out.NextCursor = &next
	}
	return out
}

// MotorwayMeta is the meta member of getMotorwayConditions.
type MotorwayMeta struct {
	DataMeta
	Page  CursorPage    `json:"page"`
	Query MotorwayQuery `json:"query"`
}

// MotorwayEnvelope is the enveloped answer of getMotorwayConditions.
type MotorwayEnvelope struct {
	Data  MotorwayData `json:"data"`
	Meta  MotorwayMeta `json:"meta"`
	Links Links        `json:"links"`
}

// MotorwayOutput is the response of getMotorwayConditions.
type MotorwayOutput struct {
	CacheControl string `header:"Cache-Control"`
	Body         MotorwayEnvelope
}

func registerMotorwayConditions(api huma.API, s *server, op huma.Operation) {
	op.Summary = "What is happening on a motorway"
	op.Description = "The active situations on one road, in the platform's motorway status order (jams, closures, the other reports, roadworks), with the lamp over every situation on the road in the asked direction and every official weather warning in force in an area the road crosses. MCP counterpart: road status, and, with a window (from, to), roadworks ahead on one road. A federal road, a Landesstraße or a Staatsstraße, or a motorway the road register lacks, is answered from the situations that name it, with data.coverage stating which families hold situations on roads of its class: no sites is a 200 with an empty list, never a 404. Needs the scope roads; the weather warnings are public and read for every key that may read the weather families, which the answer then credits; without them the lamp says its sight is limited."
	featureResponses(api, &op, "The operation is switched off on this instance (feature-disabled). A well-formed road the road register does not hold is no 404: it is answered with data.coverage.")
	huma.Register(api, op, func(ctx context.Context, in *MotorwayInput) (*MotorwayOutput, error) {
		if err := s.featuresOff(ctx); err != nil {
			return nil, err
		}
		q := roads.CorridorQuery{Road: in.road, Direction: roads.Direction(in.Direction), Filter: s.windowed(ctx, in.filter(), in.SituationWindow), Limit: s.limit(in.Limit), Offset: in.offset}
		if in.FromExit != "" || in.ToExit != "" {
			q.Stretch = &roads.StretchQuery{From: in.FromExit, To: in.ToExit}
		}
		c, err := s.features.MotorwayConditions(ctx, principalFrom(ctx).Key, q)
		if err != nil {
			return nil, s.featureProblem(ctx, err)
		}
		noteLamp(ctx, c)
		return &MotorwayOutput{CacheControl: noStore, Body: MotorwayEnvelope{
			Data: MotorwayData{
				Corridor:    Corridor{Road: c.Road.Ref, RoadType: string(c.Road.Class), Direction: string(q.Direction), States: append([]string{}, c.Road.States...)},
				Lamp:        string(c.Lamp),
				LampReason:  lampReason(c.Reason),
				LampReasons: lampReasons(c),
				Sight:       lampSight(c),
				Coverage:    roadCoverage(c),
				Counts:      familyCounts(c.Counts),
				Stamps:      sourceStamps(c.Stamps, c.At),
				Situations:  roadSituations(c.Items),
				Motorway:    motorwayBlock(c.Motorway),
				RoadWide:    roadWide(c),
				RoadStatus:  roadStatusBlock(c.RoadStatus, c.Missing),
			},
			Meta: MotorwayMeta{
				DataMeta: withoutSources(ctx, s.dataMeta(ctx, c.Families, c.At, c.Partial, partialDetail), c.Missing),
				Page:     cursorPage(q.Limit, q.Offset, c.HasMore, len(c.Items)),
				Query:    MotorwayQuery{Road: c.Road.Ref, Direction: string(q.Direction), FromExit: optional(in.FromExit), ToExit: optional(in.ToExit), FilterQuery: filterQuery(q.Filter)},
			},
			Links: s.selfLink(ctx),
		}}, nil
	})
}

// roadCoverage is data.coverage of a conditions answer: nil for a road the
// register holds.
func roadCoverage(c features.Conditions) *RoadCoverage {
	if c.Covering == nil {
		return nil
	}
	return &RoadCoverage{RoadType: string(c.Road.Class), Families: append([]string{}, c.Covering...)}
}

// ------------------------------------------------------------ area conditions

// RoadConditionsInput is the input of listRoadConditions.
type RoadConditionsInput struct {
	Near
	SituationFilters
	SituationWindow
	RoadClass []string `query:"road_class" enum:"motorway,federal,state,urban,other" doc:"Only situations on roads of these classes, comma-separated; other keeps the classes that cannot be mapped. Default: every class held."`
	Cursor    string   `query:"cursor" pattern:"^[0-9]{1,4}$" doc:"The meta.page.nextCursor of the page before; omit for the first page."`
	Place     string   `query:"place" maxLength:"80" example:"Köln" doc:"The name of the place whose page asks, as the platform's road card on a place page states it: a situation's translation (situations[].translation) names that place as the card's note does on that page. Without it, the card of a position, which names no page's place. It changes no situation, count or lamp."`
	Include   []string `query:"include" uniqueItems:"true" enum:"lorry,permits" doc:"What else to answer in data, comma-separated: lorry (data.lorry: each lorry network's restrictions and priority sections within 5 km and the long-lorry roads within 25 km, as the platform's road card shows them beside the road status; credited in meta like the situations), permits (data.permitFamilies: the families of the answer whose rows are permits a city has granted, not works observed under way, as the platform's road status marks them)."`
	offset    int
}

// Resolve reads the position and the cursor and refuses a window that
// cannot be read.
func (in *RoadConditionsInput) Resolve(ctx huma.Context) []error {
	in.offset, _ = strconv.Atoi(in.Cursor)
	return append(in.AtPosition.Resolve(ctx), in.check()...)
}

// Area is the area a conditions answer is about.
type Area struct {
	At      Position `json:"at"`
	RadiusM int      `json:"radiusM" doc:"The radius applied, in metres."`
}

// RoadConditionsData is the answer of listRoadConditions. Its lamp and
// lampReason are API-only: the platform's road status around a position
// states none, and the /v1 contract keeps both (VER-001), so the parity
// harness leaves them out (parity.Default).
type RoadConditionsData struct {
	Area           Area            `json:"area"`
	Counts         []FamilyCount   `json:"counts" doc:"How many situations the filters keep, by source family, before limit and cursor (the platform's counts per publisher), in family order; empty when none."`
	Stamps         []SourceStamp   `json:"sourceStamps" doc:"The Stand of every attributed source family, as the platform's road status states each source's beside its credit, in family order: when it was last checked, when its data last changed, and whether it is possibly out of date. A family with neither instant has none."`
	Lamp           string          `json:"lamp" enum:"green,amber,red" doc:"The lamp over the question's scope (the road and direction, or the radius), whatever kinds and min_severity keep in the list, by the platform's motorway Ampel (amber is its yellow). It reads every situation in the scope as its record is read (the motorway operator's event, any other traffic message, a bridge's state) and every official weather warning in force in an area the road crosses, or within the radius. Red: a closure of the carriageway; a safety message by its words on any kind (a wrong-way driver, an object, a person or an animal on the road, an accident with the road closed); a closed bridge; a jam with a delay of 30 minutes or more; a weather warning of level 3 or 4. Amber: a closed entry, exit or junction link; a shorter jam or one with no delay; a weather warning of level 1 or 2; any other message (an accident without a closure, a restricted bridge, a situation that cannot be mapped); roadworks or a lane restriction on the carriageway (works on a ramp give no colour); or limited sight: a roads family stale or without data, a roads family the key may not read (meta.partial), the weather warnings not readable with the key or their source not current, or a state in scope whose traffic messages no current roads family the key may read covers. A situation's severity does not colour the lamp. Green when nothing gives a colour and every group read is current, which is no guarantee that the road is free."`
	LampReason     *string         `json:"lampReason" nullable:"true" enum:"road_closed,ramp_closed,safety,bridge_closed,long_jam,jam,weather_warning,slippery,warning,narrowing,limited_sight" doc:"Why the lamp has its colour: the first of its reasons, a red one before any amber one, and inside a colour in the platform's order, which is this enumeration's order; null for green. slippery is never given while the read contract holds no road-weather forecast. Open enumeration."`
	LampReasons    []LampReason    `json:"lampReasons" doc:"Every reason of the lamp with how many give it, in lampReason's order (lampReason is the first); empty for green."`
	Sight          []LampSight     `json:"sight" doc:"The sight of every group the lamp read; any group not fresh keeps the lamp from green (limited_sight)."`
	Lorry          *RoadLorry      `json:"lorry,omitempty" doc:"With include=lorry: what holds for a lorry around the position; absent otherwise."`
	PermitFamilies []string        `json:"permitFamilies,omitempty" doc:"With include=permits: the families credited in meta whose rows are permits a city has granted (genehmigte Arbeiten), so a listed site may not be under way; empty when none; absent without include=permits."`
	Situations     []RoadSituation `json:"situations" doc:"What the platform's road status lists around a position: the closures, the roadworks and lane restrictions, and the jams, whatever kinds asks beyond them (a hazard, an accident or a weather report is not listed). Ordered by severity descending, then distance, then id. Over a window that holds the present, those in force now come first, then those that begin in it. distanceM is rounded to 100 m, as the platform states it in tenths of a kilometre."`
}

// RoadConditionsQuery is meta.query of listRoadConditions.
type RoadConditionsQuery struct {
	NearQuery
	FilterQuery
	RoadClasses []string `json:"roadClasses" doc:"The road classes asked for; empty for every class."`
}

// RoadConditionsMeta is the meta member of listRoadConditions.
type RoadConditionsMeta struct {
	DataMeta
	Page  CursorPage          `json:"page"`
	Query RoadConditionsQuery `json:"query"`
}

// RoadConditionsEnvelope is the enveloped answer of listRoadConditions.
type RoadConditionsEnvelope struct {
	Data  RoadConditionsData `json:"data"`
	Meta  RoadConditionsMeta `json:"meta"`
	Links Links              `json:"links"`
}

// RoadConditionsOutput is the response of listRoadConditions.
type RoadConditionsOutput struct {
	CacheControl string `header:"Cache-Control"`
	Body         RoadConditionsEnvelope
}

func registerRoadConditions(api huma.API, s *server, op huma.Operation) {
	op.Summary = "What is happening on the roads near a position"
	op.Description = "The active closures, roadworks, lane restrictions and jams within the radius of a position on every road class held, what the platform's road status lists there (a hazard, an accident or a weather report is not listed), by severity descending, then distance, then id. With the lamp over every situation within the radius and every official weather warning in force in an area within it (API-only: the platform's road status states no lamp around a position). MCP counterpart: road status (area form). Needs the scope roads; the weather warnings are public and read for every key that may read the weather families, which the answer then credits; without them the lamp says its sight is limited."
	featureResponses(api, &op, featureOffDoc)
	huma.Register(api, op, func(ctx context.Context, in *RoadConditionsInput) (*RoadConditionsOutput, error) {
		if err := s.featuresOff(ctx); err != nil {
			return nil, err
		}
		f := in.filter()
		f.Listed = roads.AreaKinds
		q := roads.AreaQuery{At: in.point, RadiusM: s.radius(in.RadiusM), Filter: s.windowed(ctx, f, in.SituationWindow), Limit: s.limit(in.Limit), Offset: in.offset, Place: in.Place,
			SectionsM: s.cfg.Roads.WorkSectionsM}
		types := []string{}
		for _, c := range in.RoadClass {
			q.Classes = append(q.Classes, roads.Class(c))
			types = append(types, c)
		}
		// The lorry networks ask the position alone, nothing of the
		// situations: they are read beside them, not behind them.
		var (
			c features.Conditions
			l features.PlaceLorryAnswer
		)
		key, askLorry := principalFrom(ctx).Key, slices.Contains(in.Include, "lorry")
		reads := []features.SideRead{{Name: "conditions", Read: func(ctx context.Context) (err error) {
			c, err = s.features.RoadConditions(ctx, key, q)
			return err
		}}}
		if askLorry {
			reads = append(reads, features.SideRead{Name: "lorry", Read: func(ctx context.Context) (err error) {
				l, err = s.features.PlaceLorry(ctx, key, q.At)
				return err
			}})
		}
		if err := features.SideBySide(ctx, s.log, "road_conditions", s.cfg.ReadsAtOnce(), reads...); err != nil {
			return nil, s.featureProblem(ctx, err)
		}
		noteLamp(ctx, c)
		fams, partial := c.Families, c.Partial
		var lorry *RoadLorry
		if askLorry {
			lorry = roadLorry(l, answerLanguage(ctx))
			// A family both reads credit is credited once, as
			// stopBoardsIncluded credits it.
			fams = slices.Clone(fams)
			for _, f := range l.Meta.Families {
				if !slices.ContainsFunc(fams, func(g provenance.Family) bool { return g.Source.Family == f.Source.Family }) {
					fams = append(fams, f)
				}
			}
			partial = partial || l.Meta.Partial
		}
		var permits []string
		if slices.Contains(in.Include, "permits") {
			permits = permitFamilies(fams)
		}
		listed := roadSituations(c.Items)
		for i := range listed {
			if listed[i].DistanceM != nil {
				d := tenthKm(*listed[i].DistanceM)
				listed[i].DistanceM = &d
			}
		}
		return &RoadConditionsOutput{CacheControl: noStore, Body: RoadConditionsEnvelope{
			Data: RoadConditionsData{
				Area:           Area{At: position(q.At), RadiusM: q.RadiusM},
				Lamp:           string(c.Lamp),
				LampReason:     lampReason(c.Reason),
				LampReasons:    lampReasons(c),
				Sight:          lampSight(c),
				Counts:         familyCounts(c.Counts),
				Stamps:         sourceStamps(c.Stamps, c.At),
				Situations:     listed,
				Lorry:          lorry,
				PermitFamilies: permits,
			},
			Meta: RoadConditionsMeta{
				DataMeta: withoutSources(ctx, s.dataMeta(ctx, fams, c.At, partial, partialDetail), c.Missing),
				Page:     cursorPage(q.Limit, q.Offset, c.HasMore, len(c.Items)),
				Query:    RoadConditionsQuery{NearQuery: NearQuery{At: position(q.At), RadiusM: q.RadiusM}, FilterQuery: filterQuery(q.Filter), RoadClasses: types},
			},
			Links: s.selfLink(ctx),
		}}, nil
	})
}

// ------------------------------------------------------------- one situation

// SituationInput is the input of getRoadSituation.
type SituationInput struct {
	// The ids are the ones the list operations hand out, as the sources write
	// them: a city's DATEX id carries spaces and slashes ("datex:SenMVKU
	// Berlin/traffic_berlin:280/2026", percent-encoded in the path) and an
	// Autobahn id runs to about 100 characters (prod 2026-11-26: 36-97). The
	// old pattern ([A-Za-z0-9_.:-], 64) refused every such id with a 400.
	SituationID string `path:"situationId" maxLength:"256" pattern:"^[^\\x00-\\x1F\\x7F]+$" example:"datex:syn:ev-00001" doc:"The situation's id, exactly as a list operation gave it (percent-encoded in the path)."`
}

// SituationEnvelope is the enveloped answer of getRoadSituation.
type SituationEnvelope struct {
	Data  RoadSituation `json:"data"`
	Meta  DataMeta      `json:"meta"`
	Links Links         `json:"links"`
}

// SituationOutput is the response of getRoadSituation.
type SituationOutput struct {
	CacheControl string `header:"Cache-Control"`
	Body         SituationEnvelope
}

func registerRoadSituation(api huma.API, s *server, op huma.Operation) {
	op.Summary = "One road situation"
	op.Description = "One situation by its id, active or ended. A situation that was withdrawn, or that belongs to a source family the key may not read, is not found. Needs the scope roads."
	featureResponses(api, &op, "No situation with this id (not-found), or the operation is switched off on this instance (feature-disabled).")
	huma.Register(api, op, func(ctx context.Context, in *SituationInput) (*SituationOutput, error) {
		if err := s.featuresOff(ctx); err != nil {
			return nil, err
		}
		a, err := s.features.RoadSituation(ctx, principalFrom(ctx).Key, in.SituationID)
		if err != nil {
			return nil, s.featureProblem(ctx, err)
		}
		noteChanges(ctx, a.ChangesAt)
		return &SituationOutput{CacheControl: noStore, Body: SituationEnvelope{
			Data:  roadSituation(a.Items[0]),
			Meta:  s.dataMeta(ctx, a.Families, a.At, a.Partial, partialDetail),
			Links: s.selfLink(ctx),
		}}, nil
	})
}

// ------------------------------------------------------------- one Land

// StateConditionsInput is the input of listStateRoadConditions.
type StateConditionsInput struct {
	State string `path:"state" pattern:"^(0[1-9]|1[0-6]|de)$" example:"09" doc:"The Land's official code, 01 to 16 (09 Bayern), as listPlaces or describeLocation give it; de for the whole country (every situation held)."`
	SituationFilters
	SituationWindow
	RoadClass    []string `query:"road_class" enum:"motorway,federal,state,urban,other" doc:"Only situations on roads of these classes, comma-separated; motorway for a Land's motorways. Default: every class held."`
	Limit        int      `query:"limit" minimum:"1" maximum:"100" doc:"Most situations to return. Default: pagination.default_limit."`
	Cursor       string   `query:"cursor" pattern:"^[0-9]{1,4}$" doc:"The meta.page.nextCursor of the page before; omit for the first page."`
	MinDurationH int      `query:"min_duration_h" minimum:"1" maximum:"8760" doc:"Only the situations whose publisher states an end that is still to come and lies at least this many hours after the earlier of their start and now (after now, when no start is given); an open end (none, or the publishers' 2099 sentinel) is not kept. With state=de, kinds=closure and min_duration_h=24: the long closures with a stated end in all of Germany. Default: every situation, whatever its end."`
	MinAgeH      int      `query:"min_age_h" minimum:"1" maximum:"8760" doc:"Only the situations in force for at least this many hours: a stated start at least this many hours before now; a situation with no stated start is not kept. An Autobahn GmbH situation that states no start as a time is dated by the newest motorway sweep that read it, at most 30 minutes old, so it is not kept either. With kinds=closure, road_class=motorway and min_age_h=24: a Land's full closures in force for more than a day. Default: every situation, whatever its start."`
	Starting     bool     `query:"starting" doc:"With a window (horizon_days, or from and to): only the situations that start in it, those whose start (validFrom: for planned works not in force now, the next of their validity windows) is after now and within the window; none already begun. With kinds=roadworks, road_class=motorway and horizon_days=7: a Land's motorway works starting this week. Refused without a window. Default: every situation the window holds."`
	offset       int
}

// Resolve reads the cursor and refuses a window that cannot be read, and
// starting without a window.
func (in *StateConditionsInput) Resolve(huma.Context) []error {
	in.offset, _ = strconv.Atoi(in.Cursor)
	if in.Starting && !in.asked() {
		return []error{&huma.ErrorDetail{Location: "query.starting", Message: "starting needs a window: horizon_days, or from and to", Value: in.Starting}}
	}
	return in.check()
}

// StateConditionsData is the answer of listStateRoadConditions.
type StateConditionsData struct {
	Counts      []FamilyCount   `json:"counts" doc:"How many situations the filters keep, by source family, before limit and cursor (the platform's counts per publisher), in family order; empty when none."`
	Stamps      []SourceStamp   `json:"sourceStamps" doc:"The Stand of every attributed source family, as the platform's road status states each source's beside its credit, in family order: when it was last checked, when its data last changed, and whether it is possibly out of date. A family with neither instant has none."`
	State       string          `json:"state" doc:"The Land's code."`
	Lamp        string          `json:"lamp" enum:"green,amber,red" doc:"The lamp over every situation of the Land and every official weather warning in force in its areas, by the rules of listRoadConditions."`
	LampReason  *string         `json:"lampReason" nullable:"true" doc:"Why the lamp has its colour, as in listRoadConditions; null for green."`
	LampReasons []LampReason    `json:"lampReasons" doc:"Every reason of the lamp with how many give it, in lampReason's order (lampReason is the first); empty for green."`
	Sight       []LampSight     `json:"sight" doc:"The sight of every group the lamp read; any group not fresh keeps the lamp from green (limited_sight)."`
	Situations  []RoadSituation `json:"situations" doc:"Ordered by severity descending, then road, then id. Over a window that holds the present, those in force now come first, then those that begin in it. A situation is in the Land of the nearest municipality centre (BKG, within 20 km) to its point; near a Land border that can be the neighbouring Land."`
	Elsewhere   []RoadCount     `json:"elsewhere" doc:"For every road the Land's situations are on, how many situations the same filters keep on it outside the Land (in another Land, or placed in none), in road order; only roads with some are listed, empty for de and when none. They are counted, never listed: a Land question names the rest of its roads by count."`
	Roads       []StateRoad     `json:"roads" doc:"Every motorway with an Autobahn GmbH situation in force in the Land (placed by the Land rule of situations), with those situations by kind, in road order; empty when none, and when the key may not read the family autobahn. Their sum is the Land's Autobahn GmbH situations in force. Only the family autobahn is counted, and the request's filters do not change it."`
}

// StateRoad is one motorway's Autobahn GmbH situations in force in a Land,
// by kind.
type StateRoad struct {
	Road      string `json:"road" example:"A1" doc:"The motorway reference without spaces."`
	Closures  int    `json:"closures" doc:"Closures, of the carriageway or of a junction's entry or exit."`
	Jams      int    `json:"jams" doc:"Jams: warnings of queuing, stationary, slow or heavy traffic."`
	Warnings  int    `json:"warnings" doc:"Every other warning."`
	Roadworks int    `json:"roadworks"`
}

// stateRoads are the Land's motorway counts, never nil.
func stateRoads(list []roads.MotorwayCount) []StateRoad {
	out := make([]StateRoad, len(list))
	for i, m := range list {
		out[i] = StateRoad{Road: m.Road, Closures: m.Counts.Closures, Jams: m.Counts.Jams, Warnings: m.Counts.Warnings, Roadworks: m.Counts.Roadworks}
	}
	return out
}

// RoadCount is how many situations one road holds.
type RoadCount struct {
	Road       string `json:"road" example:"A8" doc:"The road reference without spaces."`
	Situations int    `json:"situations" minimum:"1" doc:"How many situations the filters keep on it."`
}

// roadCounts are the counts in road order, never nil.
func roadCounts(m map[string]int) []RoadCount {
	out := make([]RoadCount, 0, len(m))
	for _, r := range slices.Sorted(maps.Keys(m)) {
		out = append(out, RoadCount{Road: r, Situations: m[r]})
	}
	return out
}

// StateConditionsQuery is meta.query of listStateRoadConditions.
type StateConditionsQuery struct {
	State string `json:"state"`
	FilterQuery
	RoadClasses  []string `json:"roadClasses" doc:"The road classes asked for; empty for every class."`
	MinDurationH *int     `json:"minDurationH,omitempty" doc:"The least duration asked for, in hours; absent when none was."`
	MinAgeH      *int     `json:"minAgeH,omitempty" doc:"The least age asked for, in hours; absent when none was."`
	Starting     bool     `json:"starting,omitempty" doc:"True when only the situations starting in the window were asked for; absent otherwise."`
}

// StateConditionsEnvelope is the enveloped answer of listStateRoadConditions.
type StateConditionsEnvelope struct {
	Data StateConditionsData `json:"data"`
	Meta struct {
		DataMeta
		Page  CursorPage           `json:"page"`
		Query StateConditionsQuery `json:"query"`
	} `json:"meta"`
	Links Links `json:"links"`
}

// StateConditionsOutput is the response of listStateRoadConditions.
type StateConditionsOutput struct {
	CacheControl string `header:"Cache-Control"`
	Body         StateConditionsEnvelope
}

func registerStateConditions(api huma.API, s *server, op huma.Operation) {
	op.Summary = "What is happening on the roads of one Land"
	op.Description = "The active situations of one Land (each placed in the Land of the nearest municipality centre to its point, the platform's Land rule), by severity descending, then road, then id, with the lamp over the Land. road_class=motorway answers a Land's motorways. MCP counterpart: motorway traffic (Land form). Needs the scope roads."
	featureResponses(api, &op, featureOffDoc)
	huma.Register(api, op, func(ctx context.Context, in *StateConditionsInput) (*StateConditionsOutput, error) {
		if err := s.featuresOff(ctx); err != nil {
			return nil, err
		}
		q := roads.AreaQuery{State: in.State, Filter: s.windowed(ctx, in.filter(), in.SituationWindow), Limit: s.limit(in.Limit), Offset: in.offset,
			MinDuration: time.Duration(in.MinDurationH) * time.Hour, MinAge: time.Duration(in.MinAgeH) * time.Hour, Starting: in.Starting}
		types := []string{}
		for _, c := range in.RoadClass {
			q.Classes = append(q.Classes, roads.Class(c))
			types = append(types, c)
		}
		c, err := s.features.RoadConditions(ctx, principalFrom(ctx).Key, q)
		if err != nil {
			return nil, s.featureProblem(ctx, err)
		}
		noteLamp(ctx, c)
		out := &StateConditionsOutput{CacheControl: noStore}
		out.Body.Data = StateConditionsData{State: q.State, Lamp: string(c.Lamp), LampReason: lampReason(c.Reason),
			LampReasons: lampReasons(c), Sight: lampSight(c), Counts: familyCounts(c.Counts), Stamps: sourceStamps(c.Stamps, c.At), Situations: roadSituations(c.Items),
			Elsewhere: roadCounts(c.Elsewhere), Roads: stateRoads(c.Motorways)}
		out.Body.Meta.DataMeta = withoutSources(ctx, s.dataMeta(ctx, c.Families, c.At, c.Partial, partialDetail), c.Missing)
		out.Body.Meta.Page = cursorPage(q.Limit, q.Offset, c.HasMore, len(c.Items))
		out.Body.Meta.Query = StateConditionsQuery{State: q.State, FilterQuery: filterQuery(q.Filter), RoadClasses: types, Starting: q.Starting}
		if in.MinDurationH > 0 {
			out.Body.Meta.Query.MinDurationH = &in.MinDurationH
		}
		if in.MinAgeH > 0 {
			out.Body.Meta.Query.MinAgeH = &in.MinAgeH
		}
		out.Body.Links = s.selfLink(ctx)
		return out, nil
	})
}

// FamilyCount is how many situations of one source family an answer's
// filters keep, before the limit.
type FamilyCount struct {
	SourceFamily string `json:"sourceFamily" doc:"The source family; its attribution is in meta.attribution."`
	Situations   int    `json:"situations" minimum:"1" doc:"How many of its situations the filters keep, the listed and those past the limit."`
}

// familyCounts are the counts in family order, never nil.
func familyCounts(m map[string]int) []FamilyCount {
	out := make([]FamilyCount, 0, len(m))
	for _, f := range slices.Sorted(maps.Keys(m)) {
		out = append(out, FamilyCount{SourceFamily: f, Situations: m[f]})
	}
	return out
}

// junctionKind is a register junction's type as MotorwayJunction.kind says
// it: an AK an interchange, an AD a triangle, anything else a junction.
func junctionKind(t string) *string {
	k := "junction"
	switch t {
	case "AK":
		k = "interchange"
	case "AD":
		k = "triangle"
	}
	return &k
}
