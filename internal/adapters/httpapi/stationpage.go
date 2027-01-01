package httpapi

import (
	"cmp"
	"context"
	"slices"
	"time"

	"github.com/danielgtaylor/huma/v2"

	"github.com/mavrovde/viafrei-api/internal/app/features"
	"github.com/mavrovde/viafrei-api/internal/domain/germany"
	"github.com/mavrovde/viafrei-api/internal/domain/openinghours"
	"github.com/mavrovde/viafrei-api/internal/domain/transit"
)

// StationPageInput asks for a station's page.
type StationPageInput struct {
	StationID  string `path:"stationId" minLength:"1" maxLength:"120" example:"1:de:02000:10950" doc:"The station: its id as listStations answers it, DB's register number, an EVA number or its station page slug (koeln-hbf), as listStations answers it and listCatalogue kind=stations names it; a slug the station had before a rename answers too, and a slug no station has had is not found."`
	Departures int    `query:"departures" minimum:"1" maximum:"50" doc:"Most departures the departures section lists, earliest first; default 10."`
}

// PageSection is one section of a station page, in the page's order.
type PageSection struct {
	ID      string     `json:"id" enum:"header,rail_ampel,step_free_now,lifts,platforms,departures,service_alerts,parking_charging"`
	AsOf    *time.Time `json:"asOf" nullable:"true" doc:"The instant the section's data stands at (UTC); null when its read had no data, its content then empty."`
	Sources []string   `json:"sources" doc:"The source families the section was read from; each is credited once in meta.attribution."`
	// One of these is set, by id.
	Header     *PageHeader     `json:"header,omitempty"`
	RailAmpel  *PageRailAmpel  `json:"railAmpel,omitempty"`
	StepFree   *PageStepFree   `json:"stepFreeNow,omitempty"`
	Lifts      *[]PageLift     `json:"lifts,omitempty" doc:"The station's lifts and escalators, out of service first."`
	Platforms  *Platforms      `json:"platforms,omitempty"`
	Departures *[]Departure    `json:"departures,omitempty"`
	Alerts     *[]PageAlert    `json:"alerts,omitempty"`
	Facilities *PageFacilities `json:"facilities,omitempty"`
}

// PageHeader is the register's record of the station, or a stop's own
// name where the register holds no station of the id.
type PageHeader struct {
	Name       string   `json:"name"`
	StationNo  *string  `json:"stationNo" nullable:"true" doc:"DB's register number; null for a stop the register does not hold, which is paged from its own name, point, departures and facilities."`
	EVANo      *string  `json:"eva" nullable:"true" doc:"The main EVA number; null when the register gives none."`
	EVANumbers []string `json:"evaNumbers"`
	DS100      *string  `json:"ds100" nullable:"true" doc:"DB's operating-point abbreviation (Betriebsstellenkürzel, DS100/RIL100); null when the register gives none, and for a stop the register does not hold."`
	IFOPT      *string  `json:"ifopt" nullable:"true" doc:"The station's IFOPT (DHID) as the register states it; null when it states none, and for a stop the register does not hold."`
	Slug       *string  `json:"slug" nullable:"true" doc:"The station page's slug on viafrei.de; null for a stop the register does not hold."`
	Street     *string  `json:"street" nullable:"true"`
	Zipcode    *string  `json:"zipcode" nullable:"true"`
	City       *string  `json:"city" nullable:"true"`
	Land       *string  `json:"land" nullable:"true" doc:"The Land, named in the language asked."`
	Category   *int     `json:"category" nullable:"true" doc:"DB's station category, 1 to 7."`
}

// PageRailAmpel is the station's rail lamp.
type PageRailAmpel struct {
	Lamp    string           `json:"lamp" enum:"green,yellow,red,unknown" doc:"Over the next hour's trains (no bus): red when a fifth is cancelled, two fifths are more than 5 minutes late or the median delay is 15 minutes; yellow on a cancellation, a tenth late, three platform changes, an alert or a source not read; green with three trains and none of that; else unknown."`
	Trips   int              `json:"trips"`
	Reasons []PageRailReason `json:"reasons" doc:"Red reasons first."`
	Lines   []PageRailLine   `json:"lines" doc:"The lamp per line, long-distance trains as one, long-distance first, then by name."`
}

// PageRailReason is one reason of a lamp.
type PageRailReason struct {
	Kind    string   `json:"kind" enum:"cancelled,late,median,platform,alert,sight,line"`
	Lamp    string   `json:"lamp" enum:"red,yellow"`
	N       int      `json:"n,omitempty" doc:"How many trains (cancelled, late, platform) or alerts."`
	Of      int      `json:"of,omitempty" doc:"Of how many trains."`
	Side    string   `json:"side,omitempty" enum:"dep,arr" doc:"Which trains the figure counts: dep the departures, arr the arrivals; absent where it counts neither. Open enumeration; without a known value say trains."`
	Min     int      `json:"min,omitempty" doc:"The median delay in minutes."`
	Sources []string `json:"sources,omitempty" doc:"What could not be read (sight)."`
	Line    string   `json:"line,omitempty" doc:"The line whose lamp raised the station's (line)."`
	Long    bool     `json:"long,omitempty"`
}

// PageRailLine is one line's lamp.
type PageRailLine struct {
	Line    string           `json:"line"`
	Long    bool             `json:"long"`
	Lamp    string           `json:"lamp" enum:"green,yellow,red,unknown"`
	Trips   int              `json:"trips"`
	Reasons []PageRailReason `json:"reasons"`
}

// PageStepFree is the step-free platforms now.
type PageStepFree struct {
	Platforms      []PageStepFreePlatform `json:"platforms" doc:"The platforms the inventory calls step-free whose lift is not out of service."`
	Blocked        []PageStepFreePlatform `json:"blocked" doc:"Those whose lift is out of service now."`
	SteplessAccess *string                `json:"steplessAccess" nullable:"true" doc:"The register's stepless access word (yes, no, partial); null when it states none."`
}

// PageStepFreePlatform is one step-free platform.
type PageStepFreePlatform struct {
	Tracks []string `json:"tracks"`
	Name   *string  `json:"name" nullable:"true"`
	Lift   string   `json:"lift" enum:"ok,out,unknown,none" doc:"The state of the lifts serving its tracks; none when no lift names them."`
}

// PageLift is one lift or escalator.
type PageLift struct {
	ID       string  `json:"id"`
	Kind     string  `json:"kind"`
	Position *string `json:"position" nullable:"true"`
	// PositionTranslation is additive.
	PositionTranslation *MessageTranslation `json:"positionTranslation,omitempty" doc:"position in the language asked (lang), as a service alert's headerTranslation: done, pending or none; absent when lang is German or not asked, when the source may not be translated, or asks that its description is not shown."`
	Place               *string             `json:"place" nullable:"true" example:"zu Gleis 2" doc:"Where it is, to say behind the unit's kind: position without the word of its own kind and its own number in front (Aufzug 04 zu Gleis 2 is zu Gleis 2); null when position says nothing else, or is not published, or its source asks that it is not shown."`
	PlaceTranslation    *MessageTranslation `json:"placeTranslation,omitempty" doc:"place in the language asked (lang), as positionTranslation."`
	State               string              `json:"state" enum:"active,inactive,unknown"`
	EquipmentNo         *string             `json:"equipmentNo" nullable:"true"`
}

// PageAlert is one service alert as the station is told it.
type PageAlert struct {
	Header      string              `json:"header" doc:"The publisher's headline, verbatim."`
	Lines       []string            `json:"lines" doc:"The station's lines the alert names."`
	AtStation   bool                `json:"atStation" doc:"It names one of the station's stops, not only one of its lines."`
	Until       *time.Time          `json:"until" nullable:"true"`
	Translation *MessageTranslation `json:"headerTranslation,omitempty" doc:"The headline in the language asked (lang), stops and lines as published: done, pending or none, as a road situation's descriptionTranslation; absent when lang is German or not asked, or the source may not be translated. A machine translation is marked as one, with the German headline at hand; under a share-alike licence it is passed on under the same licence, with the same credit."`
}

// PageFacilities are DB's facility flags and the station's point.
type PageFacilities struct {
	Flags      []string           `json:"flags" enum:"parking,bicycleParking,localPublicTransport,publicFacilities,lockerSystem,taxiRank,travelNecessities,wifi,travelCentre,railwayMission,dbLounge,lostAndFound,carRental" doc:"The facilities DB's register states the station has, as facilities names them."`
	Facilities []RegisterFacility `json:"facilities" doc:"What the register states of the station's facilities, those it has and those it has not, in a fixed order; one that is missing here is not stated."`
	// ServicePhone is never a mobile number.
	ServicePhone    *string        `json:"servicePhone" nullable:"true" doc:"The telephone number of the station's service centre as the register writes it; null when it states none."`
	MobilityService *string        `json:"mobilityService" nullable:"true" doc:"How help with getting on and off is ordered, in the register's own words (German); null when it states nothing, which is not that there is no help."`
	Staff           []StationStaff `json:"staff" doc:"The station's staffed services with their hours; empty when the register states none, which is not that there is no staff."`
	Location        *Position      `json:"location" doc:"The station's point; null when the register gives none."`
}

// RegisterFacility is whether a station has a facility.
type RegisterFacility struct {
	Facility string `json:"facility" enum:"parking,bicycleParking,localPublicTransport,publicFacilities,lockerSystem,taxiRank,travelNecessities,wifi,travelCentre,railwayMission,dbLounge,lostAndFound,carRental" doc:"parking = car park; bicycleParking = bicycle stands; localPublicTransport = buses or trams at the station; publicFacilities = toilets; lockerSystem = luggage lockers; taxiRank = taxi rank; travelNecessities = shop for the journey; wifi = wireless internet; travelCentre = DB travel centre with ticket counters; railwayMission = Bahnhofsmission, help for travellers; dbLounge = DB lounge; lostAndFound = lost property office; carRental = car hire. Open enumeration; leave out an unknown value."`
	Present  bool   `json:"present" doc:"True when the station has it, false when the register states that it has not."`
}

// StationStaff is a staffed service of a station.
type StationStaff struct {
	Service      string        `json:"service" enum:"information_desk,local_service,mobility_service" doc:"information_desk = the DB information desk; local_service = the station's service staff; mobility_service = help with getting on and off trains. Open enumeration; leave out an unknown value."`
	OnSite       *bool         `json:"onSite" nullable:"true" doc:"For mobility_service: whether its staff are at the station, or come to it; null when not stated."`
	MeetingPoint *string       `json:"meetingPoint" nullable:"true" doc:"For mobility_service: where its staff are met, in the register's own words (German); null when not stated."`
	OpeningState string        `json:"openingState" enum:"open,closed,unknown" doc:"Whether it is staffed now by its hours, the public holidays of the station's Land included; unknown when they do not say, and when the register lists the station no more."`
	OpenUntil    *time.Time    `json:"openUntil" nullable:"true" doc:"Until when it is staffed; null when it is not now, always is, or the hours do not say."`
	OpensAt      *time.Time    `json:"opensAt" nullable:"true" doc:"From when it is staffed next; null when it is now or the hours do not say."`
	OpeningHours *OpeningHours `json:"openingHours" doc:"Its hours; null when none are stated."`
}

// stationFacilities are the facilities the record states, in the fixed order.
func stationFacilities(r transit.StationRecord) []RegisterFacility {
	out := []RegisterFacility{}
	for _, f := range transit.FacilityFlags {
		if has := slices.Contains(r.Flags, f); has || slices.Contains(r.Lacks, f) {
			out = append(out, RegisterFacility{Facility: f, Present: has})
		}
	}
	return out
}

// stationStaff states the record's staffed services at the instant of the
// answer.
func stationStaff(ctx context.Context, r transit.StationRecord, at time.Time) []StationStaff {
	out := make([]StationStaff, len(r.Service.Staff))
	for i, v := range r.Service.Staff {
		out[i] = StationStaff{Service: v.Service, OnSite: v.OnSite, MeetingPoint: v.MeetingPoint, OpeningState: openinghours.Unknown, OpeningHours: openingHours(v.Hours, at)}
		if r.LastReported == nil {
			s := v.Hours.StatusAt(at)
			noteOpening(ctx, v.Service, s)
			out[i].OpeningState, out[i].OpenUntil, out[i].OpensAt = s.State, utc(s.Until), utc(s.OpensAt)
		}
	}
	return out
}

// StationPageData is the data of getStationPage.
type StationPageData struct {
	PageURL       *string       `json:"pageUrl" nullable:"true" doc:"The station's page on viafrei.de, in the language asked. For a stop the register does not hold, its page under the nearest station page that lists it among the stops around it (the bus, tram and U-Bahn stops within 400 m of the station, eight at most, the station's own left out), /<lang>/station/<slug>/stop/<key> with key the stop family's id, colons as hyphens; null when no station page lists it."`
	Sections      []PageSection `json:"sections" doc:"header, rail_ampel, step_free_now, lifts, platforms, departures, service_alerts, parking_charging, in this order, each present."`
	OdblDatabases []string      `json:"odblDatabases" doc:"The ODbL databases the page shows data of, by the name the share-alike offer gives each: OpenStreetMap for a station whose page exists only because a stop was matched to an underground OpenStreetMap station (its header then credits osm_underground_stations in meta.attribution); empty otherwise."`
	OdblOffer     *string       `json:"odblOffer" nullable:"true" doc:"The offer of a machine-readable copy of odblDatabases under the ODbL 1.0, in the answer's language, as the station page states it under its credits; null when odblDatabases is empty."`
	Whereabouts   *LocationData `json:"whereabouts,omitempty" required:"false" doc:"The description of the station's point as describeLocation answers it for the same key, in its data shape (gemeinde, municipality, district, state, junction, low-emission zone, address), its sources credited in meta.attribution; absent when the key has no scope places, may read no places family, or the station has no point, and when its read fails, the page then partial with a warning saying so."`
}

// StationPageEnvelope is the enveloped answer of getStationPage.
type StationPageEnvelope struct {
	Data  *StationPageData `json:"data"`
	Meta  PageMeta         `json:"meta"`
	Links Links            `json:"links"`
}

// StationPageOutput is the response of getStationPage.
type StationPageOutput struct {
	CacheControl string `header:"Cache-Control"`
	Body         StationPageEnvelope
}

const stationPageOrigin = "https://viafrei.de/"

func registerStationPage(api huma.API, s *server, op huma.Operation) {
	op.Summary = "A station's page"
	op.Description = "A station's page as the platform's station page shows it, section by section: the register's record, the rail lamp, the step-free platforms now, the lifts, the platforms, the next departures, the service alerts and DB's facility flags. A stop listStations answers that DB's register does not hold is paged from its own name, point, departures, lifts and alerts, with no register number, slug or facility flags. An id that names neither answers 404 not-found; the page slug of a station closed for longer than the service waits, 14 days by default, answers 410 gone, one closed for a shorter time its page with the last facts known, meta.page.lastReportedAt saying since when. Needs the scope transit."
	featureResponses(api, &op, "No station with this id (not-found), or the operation is switched off on this instance (feature-disabled).")
	pageResponses(&op, "The page slug of a station that has been closed for longer than the service waits, 14 days by default (gone): the address names no page any more. A station open again answers its page.")
	op.Extensions[counterpartExtension] = "station page"
	huma.Register(api, op, func(ctx context.Context, in *StationPageInput) (*StationPageOutput, error) {
		if err := s.featuresOff(ctx); err != nil {
			return nil, err
		}
		p, err := s.features.StationPage(ctx, principalFrom(ctx).Key, features.StationPageQuery{StationID: in.StationID, Departures: cmp.Or(in.Departures, transit.PageDepartures)})
		if err != nil {
			return nil, s.featureProblem(ctx, err)
		}
		w := pageWhereabouts{fams: p.Meta.Families, partial: p.Meta.Partial}
		if at := p.Record.At; at != nil {
			w = s.whereabouts(ctx, *at, w)
		}
		lang, _ := features.LanguageOf(ctx)
		lang = cmp.Or(lang, "de")
		data := stationPageData(ctx, p, lang)
		data.Whereabouts = w.data
		return &StationPageOutput{CacheControl: noStore, Body: StationPageEnvelope{Data: data,
			Meta: PageMeta{DataMeta: w.meta(ctx, s, p.Meta.At),
				Page: notedPage(ctx, pageAddress(in.StationID, transit.IsStationSlug(in.StationID), p.Record.Slug, p.Record.LastReported))},
			Links: s.selfLink(ctx)}}, nil
	})
}

func pageReasons(rs []transit.RailReason) []PageRailReason {
	out := make([]PageRailReason, len(rs))
	for i, r := range rs {
		out[i] = PageRailReason{Kind: r.Kind, Lamp: r.Lamp, N: r.N, Of: r.Of, Side: r.Side, Min: r.Min, Sources: r.Sources, Line: r.Line, Long: r.Long}
	}
	return out
}

func stepFreeRows(ps []transit.StepFreePlatform) []PageStepFreePlatform {
	out := make([]PageStepFreePlatform, len(ps))
	for i, p := range ps {
		out[i] = PageStepFreePlatform{Tracks: nonNil(p.Tracks), Name: p.Name, Lift: p.Lift}
	}
	return out
}

func stationPageData(ctx context.Context, p features.StationPage, lang string) *StationPageData {
	r := p.Record
	land := r.Land
	if l, ok := germany.LandOf(func(l germany.Land) bool { return l.Name == strOr(land) }); ok && lang == "en" {
		land = &l.NameEn
	}
	var url, stationNo, slug, ds100, ifopt *string
	switch {
	case !p.Stop:
		sl := strOr(r.Slug)
		u := stationPageOrigin + lang + "/station/" + sl
		url, stationNo, slug = &u, &r.StationNo, &sl
		ds100, ifopt = r.DS100, r.IFOPT
	case p.Link != nil:
		u := stationPageOrigin + lang + "/station/" + p.Link.Slug + "/stop/" + p.Link.Key
		url = &u
	}
	dbs, offer := transit.OSMStationsODbL(r.OSMDecided, lang)
	out := &StationPageData{PageURL: url, OdblDatabases: dbs}
	if offer != "" {
		out.OdblOffer = &offer
	}
	for _, id := range features.PageSections {
		sec := p.Sections[id]
		ps := PageSection{ID: id, AsOf: utc(sec.At), Sources: nonNil(sec.Sources)}
		switch id {
		case "header":
			ps.Header = &PageHeader{Name: r.Name, StationNo: stationNo, EVANo: r.EVANo, EVANumbers: nonNil(r.EVANumbers), DS100: ds100, IFOPT: ifopt, Slug: slug, Street: r.Street,
				Zipcode: r.Zipcode, City: r.City, Land: land, Category: r.Category}
		case "rail_ampel":
			lines := make([]PageRailLine, len(p.Ampel.Lines))
			for i, l := range p.Ampel.Lines {
				lines[i] = PageRailLine{Line: l.Line, Long: l.Long, Lamp: l.Lamp, Trips: l.Trips, Reasons: pageReasons(l.Reasons)}
			}
			ps.RailAmpel = &PageRailAmpel{Lamp: p.Ampel.Lamp, Trips: p.Ampel.Trips, Reasons: pageReasons(p.Ampel.Reasons), Lines: lines}
		case "step_free_now":
			ps.StepFree = &PageStepFree{Platforms: stepFreeRows(p.StepFree), Blocked: stepFreeRows(p.Blocked), SteplessAccess: r.SteplessAccess}
		case "lifts":
			lifts := make([]PageLift, len(p.Lifts))
			ps.Lifts = &lifts
			for i, f := range p.Lifts {
				lifts[i] = PageLift{ID: f.ID, Kind: f.Kind, Position: f.Position, PositionTranslation: messageTranslation(f.PositionTranslation), Place: f.Place, PlaceTranslation: messageTranslation(f.PlaceIn()), State: f.State, EquipmentNo: f.EquipmentNo}
			}
		case "platforms":
			ps.Platforms = platformsOf(p.Platforms, sec.At)
		case "departures":
			deps := make([]Departure, len(p.Departures))
			ps.Departures = &deps
			for i, d := range p.Departures {
				deps[i] = departureRow(d)
			}
		case "service_alerts":
			alerts := make([]PageAlert, len(p.Alerts))
			ps.Alerts = &alerts
			for i, a := range p.Alerts {
				alerts[i] = PageAlert{Header: a.Header, Lines: nonNil(a.Lines), AtStation: a.AtStation, Until: utc(a.Until), Translation: messageTranslation(a.Translation)}
			}
		default:
			f := &PageFacilities{Flags: nonNil(r.Flags), Facilities: stationFacilities(r), ServicePhone: r.Service.Phone,
				MobilityService: r.Service.Mobility, Staff: stationStaff(ctx, r, p.Meta.At)}
			if r.At != nil {
				pos := position(*r.At)
				f.Location = &pos
			}
			ps.Facilities = f
		}
		out.Sections = append(out.Sections, ps)
	}
	return out
}

func strOr(s *string) string {
	if s == nil {
		return ""
	}
	return *s
}

func nonNil(s []string) []string {
	if s == nil {
		return []string{}
	}
	return s
}
