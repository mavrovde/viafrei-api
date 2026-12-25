package httpapi

import (
	"context"
	"strconv"
	"time"

	"github.com/danielgtaylor/huma/v2"

	"github.com/mavrovde/viafrei-api/internal/app/features"
	"github.com/mavrovde/viafrei-api/internal/domain/answers"
	"github.com/mavrovde/viafrei-api/internal/domain/roads"
)

// The speed-camera search, as the platform's: an area, not an order, 5 km
// around the position by default and at most 25 km; 20 locations per block
// by default and at most 200, as many as the platform's place page reads.
const (
	speedDefaultRadiusM = 5000
	speedDefaultLimit   = 20
)

// SpeedInput is the input of listSpeedCameras.
type SpeedInput struct {
	AtPosition
	RadiusM int    `query:"radius_m" minimum:"1000" maximum:"25000" doc:"The area around the position in metres (1000 to 25000); default 5000. An area, not an order: the lists are never sorted by distance."`
	Limit   int    `query:"limit" minimum:"1" maximum:"200" doc:"Most locations of each block (1 to 200); default 20. The platform's place page reads 200. Each block's total says how many the area holds."`
	Cursor  string `query:"cursor" pattern:"^[0-9]{1,5}$" doc:"The meta.page.nextCursor of the page before; omit for the first page. It moves the official block alone: officialTotal, officialWithoutPoint and the osm block are the same on every page."`
	AGS     string `query:"ags" pattern:"^[0-9]{8}$" doc:"A Gemeinde's eight-digit official key. With it, the official block also holds that Gemeinde's locations that have no point (a street of its town's list, location null), as the platform's place page lists its Gemeinde's; they are ordered and counted with the rest. Without it, only located rows in the area are read."`
}

// SpeedCamera is a published speed check location.
type SpeedCamera struct {
	ID             string       `json:"id"`
	Kind           string       `json:"kind" doc:"fixed, section_control, mobile_announced or measuring_site."`
	Enforces       *string      `json:"enforces" nullable:"true" doc:"What is enforced (speed, red light); null when not published."`
	Street         *string      `json:"street" nullable:"true" doc:"The street; null when not published."`
	LocationText   *string      `json:"locationLabel" nullable:"true" doc:"The published location text, or OpenStreetMap's name; null when none."`
	Municipality   *string      `json:"municipality" nullable:"true" doc:"The town of an official list; null for OpenStreetMap's cameras."`
	Direction      *string      `json:"direction" nullable:"true" doc:"The direction checked; null when not published."`
	MaxSpeedKmh    *int         `json:"limitKmh" nullable:"true" doc:"The limit enforced in km/h; null when not published."`
	MaxSpeedHGVKmh *int         `json:"lorryLimitKmh" nullable:"true" doc:"The limit enforced for lorries in km/h; null when not published."`
	ValidFrom      *string      `json:"firstDay" nullable:"true" doc:"An announced check's first day (YYYY-MM-DD); null otherwise."`
	ValidTo        *string      `json:"lastDay" nullable:"true" doc:"An announced check's last day (YYYY-MM-DD); null otherwise."`
	DataAsOf       *string      `json:"dataAsOf" nullable:"true" doc:"The day the list was published (YYYY-MM-DD); null when not known."`
	StaleYear      *int         `json:"staleYear" nullable:"true" doc:"The year of a publication over twelve months old; null otherwise."`
	Location       *Position    `json:"location" doc:"The position; null for a street of a town list."`
	Reason         *string      `json:"reason" nullable:"true" doc:"Why the town checks there, in its own words (a school, noise); null when not published."`
	Counts         *SpeedCounts `json:"counts" doc:"What the town counted at this place, always with its period; null when nothing is published. It tells of that period alone and does not say that a camera stands there now."`
	Office         *SpeedOffice `json:"office" doc:"The office of the town that answers questions about the location; null when not published. The locations of one list often name the same one: show it once."`
	Link           *string      `json:"publisherUrl" nullable:"true" doc:"The publisher's page about its checks; null when not published."`
	SourceFamily   string       `json:"sourceFamily"`
	Basis          string       `json:"basis" enum:"list,yearly_statistic,check_log,announcement" doc:"What the row rests on: list, a list kept up to date; yearly_statistic, the statistic of a past year, which does not say that the place is checked today; check_log, the record of checks made; announcement, a check announced for a time. Open enumeration."`
}

// SpeedCounts are what a town counted at a location in a period.
type SpeedCounts struct {
	From       string `json:"from" format:"date" doc:"The first day of the period: the first check, else the first day of the statistic."`
	To         string `json:"to" format:"date" doc:"The last day of the period: the last check, else the last day of the statistic."`
	Cases      *int   `json:"cases" nullable:"true" doc:"Cases opened in the period; null when not published."`
	Checks     *int   `json:"checks" nullable:"true" doc:"Checks made in the period; null when not published."`
	Vehicles   *int   `json:"vehicles" nullable:"true" doc:"Vehicles measured in the period; null when not published."`
	Violations *int   `json:"violations" nullable:"true" doc:"Violations found in the period; null when not published."`
}

// SpeedOffice is the contact of the office responsible for a list.
type SpeedOffice struct {
	Phone *string `json:"phone" nullable:"true" doc:"Its telephone number as published; null when none."`
	Email *string `json:"email" nullable:"true" doc:"Its e-mail address as published; null when none."`
}

// basisOf is what a location of the source family rests on.
func basisOf(kind, family string) string {
	list := answers.Of(family).ListKind
	switch {
	case list == answers.ListCurrent && kind == "mobile_announced":
		return answers.ListAnnouncement
	case list == answers.ListCurrent:
		return "list"
	}
	return list
}

// SpeedData is the data of listSpeedCameras.
type SpeedData struct {
	Official             []SpeedCamera `json:"official" doc:"The towns' official lists, by kind (fixed, section control, announced, measuring site), then first day, the cases counted (most first) and street; an announced check only until its last day."`
	OfficialTotal        int           `json:"officialTotal" doc:"Official locations in the area before the limit."`
	OfficialWithoutPoint int           `json:"officialWithoutPoint" doc:"Those of officialTotal with no point: a street of a municipality's list, which no map can show."`
	OSM                  []SpeedCamera `json:"osm" doc:"Fixed cameras OpenStreetMap maps, by name; none in a municipality (the nearest official municipality point) whose fixed cameras an official list holds."`
	OSMTotal             int           `json:"osmTotal" doc:"OpenStreetMap's cameras kept in the area before the limit."`
}

// SpeedPage describes the returned page of official locations.
type SpeedPage struct {
	Page
	NextCursor *string `json:"nextCursor" nullable:"true" doc:"The cursor of the next page of official locations; null on the last. hasMore is also true while the osm block, which has no pages, holds more than limit."`
}

// SpeedMeta is the meta object of listSpeedCameras.
type SpeedMeta struct {
	DataMeta
	Page SpeedPage `json:"page"`
}

// SpeedEnvelope is the enveloped answer of listSpeedCameras.
type SpeedEnvelope struct {
	Data  SpeedData `json:"data"`
	Meta  SpeedMeta `json:"meta"`
	Links Links     `json:"links"`
}

// SpeedOutput is the response of listSpeedCameras.
type SpeedOutput struct {
	CacheControl string `header:"Cache-Control"`
	Body         SpeedEnvelope
}

func day(t *time.Time) *string {
	if t == nil {
		return nil
	}
	s := t.Format(time.DateOnly)
	return &s
}

func speedCameras(cs []roads.SpeedCamera) []SpeedCamera {
	out := make([]SpeedCamera, len(cs))
	for i, c := range cs {
		out[i] = SpeedCamera{Basis: basisOf(c.Kind, c.Family), ID: c.ID, Kind: c.Kind, Enforces: c.Enforces, Street: c.Street, LocationText: c.LocationText,
			Municipality: c.Municipality, Direction: c.Direction, MaxSpeedKmh: c.MaxSpeedKmh, MaxSpeedHGVKmh: c.MaxSpeedHGVKm,
			ValidFrom: day(c.ValidFrom), ValidTo: day(c.ValidTo), DataAsOf: day(c.DataAsOf), StaleYear: c.StaleYear, SourceFamily: c.Family,
			Reason: c.Reason, Link: c.Link}
		if n := c.Counts; n != nil {
			out[i].Counts = &SpeedCounts{From: n.From, To: n.To, Cases: n.Cases, Checks: n.Checks, Vehicles: n.Vehicles, Violations: n.Violations}
		}
		if c.OfficePhone != nil || c.OfficeEmail != nil {
			out[i].Office = &SpeedOffice{Phone: c.OfficePhone, Email: c.OfficeEmail}
		}
		if c.Location != nil {
			p := position(*c.Location)
			out[i].Location = &p
		}
	}
	return out
}

func registerSpeed(api huma.API, s *server, op huma.Operation) {
	op.Summary = "Published speed check locations in an area"
	op.Description = "For planning only (§ 23 Abs. 1c StVO): the towns' official lists and OpenStreetMap's fixed cameras in the area, by kind and street, never by distance. Needs the scope roads."
	featureResponses(api, &op, "Not used by this operation.")
	op.Extensions[counterpartExtension] = "speed camera search"
	huma.Register(api, op, func(ctx context.Context, in *SpeedInput) (*SpeedOutput, error) {
		if err := s.featuresOff(ctx); err != nil {
			return nil, err
		}
		q := roads.SpeedQuery{At: in.point, RadiusM: in.RadiusM, Limit: in.Limit, AGS: in.AGS}
		q.Offset, _ = strconv.Atoi(in.Cursor)
		if q.RadiusM == 0 {
			q.RadiusM = speedDefaultRadiusM
		}
		if q.Limit == 0 {
			q.Limit = speedDefaultLimit
		}
		a, err := s.features.SpeedCameras(ctx, principalFrom(ctx).Key, q)
		if err != nil {
			return nil, s.featureProblem(ctx, err)
		}
		body := speedEnvelope(s, ctx, a, q)
		noteEmpty(ctx, "roads", a.Meta.Families, body.Data)
		return &SpeedOutput{CacheControl: noStore, Body: body}, nil
	})
}

func speedEnvelope(s *server, ctx context.Context, a features.SpeedAnswer, q roads.SpeedQuery) SpeedEnvelope {
	data := SpeedData{Official: speedCameras(a.Official), OfficialTotal: a.OfficialTotal, OfficialWithoutPoint: a.OfficialWithoutPoint, OSM: speedCameras(a.OSM), OSMTotal: a.OSMTotal}
	page := SpeedPage{Page: Page{Limit: q.Limit, HasMore: a.OSMTotal > len(a.OSM)}}
	if next := q.Offset + len(a.Official); len(a.Official) > 0 && next < a.OfficialTotal {
		cursor := strconv.Itoa(next)
		page.NextCursor, page.HasMore = &cursor, true
	}
	m := s.dataMeta(ctx, a.Meta.Families, a.Meta.At, a.Meta.Partial, partialDetail)
	if a.Notice != "" {
		// The § 23 Abs. 1c StVO notice is a condition of every answer.
		m.Notes.Condition = append(m.Notes.Condition, a.Notice)
	}
	return SpeedEnvelope{Data: data,
		Meta:  SpeedMeta{DataMeta: m, Page: page},
		Links: s.selfLink(ctx)}
}

// MotorwaySpeedInput is the input of listMotorwaySpeedCameras.
type MotorwaySpeedInput struct {
	MotorwayRoadInput
	Limit int `query:"limit" minimum:"1" maximum:"200" doc:"Most locations of each block; default 200, as the platform's motorway page reads them. Each block's total says how many the corridor holds."`
}

// MotorwaySpeedCamera is a published speed check location along a motorway.
type MotorwaySpeedCamera struct {
	SpeedCamera
	Junction *MotorwayJunction `json:"junction" doc:"The junction nearest the location within 15 km, where the platform's page places it; null when none is, the location has no point, or the key may not read the junctions' register."`
}

// MotorwaySpeedData is the data of listMotorwaySpeedCameras.
type MotorwaySpeedData struct {
	Road          string                `json:"road" doc:"The motorway, as the register names it."`
	Official      []MotorwaySpeedCamera `json:"official" doc:"The towns' official lists, as listSpeedCameras orders them."`
	OfficialTotal int                   `json:"officialTotal" doc:"Official locations along the motorway before the limit."`
	OSM           []MotorwaySpeedCamera `json:"osm" doc:"Fixed cameras OpenStreetMap maps (ODbL; its credit is in meta.attribution), by name; none in a municipality (the nearest official municipality point) whose fixed cameras an official list holds."`
	OSMTotal      int                   `json:"osmTotal" doc:"OpenStreetMap's cameras kept along the motorway before the limit."`
}

// MotorwaySpeedEnvelope is the enveloped answer of listMotorwaySpeedCameras.
type MotorwaySpeedEnvelope struct {
	Data  MotorwaySpeedData `json:"data"`
	Meta  PagedMeta         `json:"meta"`
	Links Links             `json:"links"`
}

// MotorwaySpeedOutput is the response of listMotorwaySpeedCameras.
type MotorwaySpeedOutput struct {
	CacheControl string `header:"Cache-Control"`
	Body         MotorwaySpeedEnvelope
}

func placedCameras(cs []roads.PlacedCamera) []MotorwaySpeedCamera {
	plain := make([]roads.SpeedCamera, len(cs))
	for i, c := range cs {
		plain[i] = c.SpeedCamera
	}
	out := make([]MotorwaySpeedCamera, len(cs))
	for i, c := range speedCameras(plain) {
		out[i].SpeedCamera = c
		if j := cs[i].Junction; j != nil {
			mj := motorwayJunction(*j)
			out[i].Junction = &mj
		}
	}
	return out
}

func registerMotorwaySpeed(api huma.API, s *server, op huma.Operation) {
	op.Summary = "Published speed check locations along a motorway"
	op.Description = "For planning only (§ 23 Abs. 1c StVO): the speed check locations along one motorway, as the platform's motorway page lists them: listSpeedCameras' blocks, kinds and order with its area replaced by the motorway's corridor, every location within 500 m of a segment of the motorway's location-code line (two consecutive points of one chain), each placed at its nearest junction within 15 km. Needs the scope roads."
	featureResponses(api, &op, motorwayNotFoundDoc)
	huma.Register(api, op, func(ctx context.Context, in *MotorwaySpeedInput) (*MotorwaySpeedOutput, error) {
		if err := s.featuresOff(ctx); err != nil {
			return nil, err
		}
		q := roads.SpeedAlongQuery{Road: in.road, Limit: in.Limit}
		if q.Limit == 0 {
			q.Limit = roads.SpeedAlongMax
		}
		a, err := s.features.SpeedAlong(ctx, principalFrom(ctx).Key, q)
		if err != nil {
			return nil, s.featureProblem(ctx, err)
		}
		data := MotorwaySpeedData{Road: a.Road, Official: placedCameras(a.Official), OfficialTotal: a.OfficialTotal, OSM: placedCameras(a.OSM), OSMTotal: a.OSMTotal}
		m := s.dataMeta(ctx, a.Meta.Families, a.Meta.At, a.Meta.Partial, partialDetail)
		// The § 23 Abs. 1c StVO notice is a condition of every answer.
		m.Notes.Condition = append(m.Notes.Condition, a.Notice)
		return &MotorwaySpeedOutput{CacheControl: noStore, Body: MotorwaySpeedEnvelope{Data: data,
			Meta:  PagedMeta{DataMeta: m, Page: Page{Limit: q.Limit, HasMore: a.OfficialTotal > len(a.Official) || a.OSMTotal > len(a.OSM)}},
			Links: s.selfLink(ctx)}}, nil
	})
}
