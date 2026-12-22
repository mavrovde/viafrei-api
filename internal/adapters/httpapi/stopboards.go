package httpapi

import (
	"cmp"
	"context"
	"errors"
	"math"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/danielgtaylor/huma/v2"

	"github.com/mavrovde/viafrei-api/internal/app/features"
	"github.com/mavrovde/viafrei-api/internal/domain/access"
	"github.com/mavrovde/viafrei-api/internal/domain/geo"
	"github.com/mavrovde/viafrei-api/internal/domain/provenance"
	"github.com/mavrovde/viafrei-api/internal/domain/transit"
)

// The stops around a position, as today's departures around a place list
// them: within 5 km, eight stops, four departures each, the next hour.
const (
	stopBoardsDefaultStops   = 8
	stopBoardsDefaultPerStop = 4
)

// StopBoardsInput is the input of listStopBoards.
type StopBoardsInput struct {
	AtPosition
	RadiusM     int       `query:"radius_m" minimum:"100" maximum:"5000" doc:"The radius in metres the stops lie within (100 to 5000); default 5000."`
	Limit       int       `query:"limit" minimum:"1" maximum:"20" doc:"Most stops to list; default 8."`
	PerStop     int       `query:"per_stop" minimum:"1" maximum:"15" doc:"Most departures per stop, earliest first; default 4."`
	From        time.Time `query:"from" doc:"Start of the window (RFC 3339 with an offset); default: now."`
	DurationMin int       `query:"duration_min" minimum:"5" maximum:"1440" doc:"Length of the window in minutes; default 60."`
	Modes       []string  `query:"modes" maxItems:"7" doc:"Keep only departures of these modes (comma-separated): rail, sbahn, subway, tram, bus, ferry, other. Default: every mode. The stops listed are the same."`
	Include     []string  `query:"include" uniqueItems:"true" enum:"facilities,sharing,survey" doc:"What else to answer, comma-separated, as the platform's station card shows it beside the departures: facilities (each stop's lifts and escalators with their state and its platforms, as listStationFacilities answers them, in stops[].facilities), sharing (the sharing stations and free-floating vehicles around the position, as listSharingOptions answers them by default: within transit.sharing_radius_m, at most transit.sharing_limit stations, in data.sharing), survey (what a step-free survey counted at each stop, in stops[].survey). Each credited in meta."`
	modes       []transit.Mode
}

// Resolve reads the position and the modes (huma calls it after the schema
// checks).
func (in *StopBoardsInput) Resolve(ctx huma.Context) []error {
	if errs := in.AtPosition.Resolve(ctx); errs != nil {
		return errs
	}
	d := DeparturesInput{Modes: in.Modes}
	errs := d.Resolve(ctx)
	in.modes = d.modes
	return errs
}

// StopBoard is one stop listed around the position with its departures.
type StopBoard struct {
	ID         string                 `json:"id" doc:"The stop family's id, as listStations answers a station's."`
	Name       string                 `json:"name"`
	StopID     string                 `json:"stopId" doc:"The stop id as the timetable spells it, without the prefix of the timetable it is read from: listStationDepartures takes id, and the timetable stop id is what a passenger information system prints."`
	DistanceM  int                    `json:"distanceM"`
	Location   Position               `json:"location"`
	Departures []Departure            `json:"departures" doc:"Its departures as its board (listStationDepartures) shows them, at most per_stop; empty when none leaves in the window."`
	Slug       *string                `json:"slug" nullable:"true" example:"koeln-hbf" doc:"The page slug of the DB station the stop is (DB StaDa): its current one, as the station page is reached by it (getStationPage, listStationDepartures and listStationFacilities take it as stationId); null for a stop that is no DB station."`
	Lines      []StopLine             `json:"lines" doc:"The lines that call at the stop, as the timetable's stop index lists them, in German order with numbers by their value (2 before 10); whatever the window and modes asked."`
	Alerts     []StopAlert            `json:"alerts" doc:"The service alerts in force the stop is told, as the platform's stations card matches them: those naming one of the stop's own stops, then those naming one of its lines where the alert is placed in the stop's Kreis (a line name is not unique across the country); one per message (a message several sources carry listed once, every carrying source credited, in sourceFamilies); empty when none. The answer reads at most transit.alerts_read alerts (12 by default), those naming a stop first; data.alertsTotal counts every matching message."`
	Facilities *StationFacilitiesData `json:"facilities,omitempty" doc:"With include=facilities: the stop's lifts and escalators and its platforms, as listStationFacilities answers them by default; absent otherwise, and for a stop the key may read no facility family of."`
	Survey     *StopSurvey            `json:"survey,omitempty" doc:"With include=survey: what the step-free survey that speaks for the stop counted there; absent otherwise, and where no survey the key may read counts anything at the stop (the survey is then silent, never \"no lift\")."`
}

// StopSurvey is what a step-free survey counted at a stop: a count, never
// a statement that a lift works.
type StopSurvey struct {
	Source    string              `json:"source" example:"vbb_haltestellenzugaenge" doc:"The survey's source family (in meta.attribution): bfrk_spnv, bfrk_oepnv, dresden_bf_haltestellen, muenster_bf_haltestellen, vbb_haltestellenzugaenge. Of several surveys listing the stop, a railway station's survey speaks before a stop's, then the city surveys in this order; every survey listing it is credited. Open enumeration."`
	Validated *bool               `json:"validated" nullable:"true" doc:"Whether the publisher checked the stop's row; null when it states no data status (the city surveys)."`
	Lifts     int                 `json:"lifts" minimum:"0" doc:"The lifts the survey counted."`
	Ramps     int                 `json:"ramps" minimum:"0" doc:"The ramps the survey counted."`
	Guidance  int                 `json:"guidance" minimum:"0" doc:"The platforms with a tactile guidance strip."`
	Boarding  *StopSurveyBoarding `json:"boarding,omitempty" doc:"The platforms by the publisher's boarding class; absent when it classed none."`
	StepFree  *string             `json:"stepFree" nullable:"true" enum:"yes,partial" doc:"The publisher's statement for the whole stop: yes or partial; null when it states none."`
}

// StopSurveyBoarding are a stop's platforms by boarding class.
type StopSurveyBoarding struct {
	Level   int `json:"level" minimum:"0" doc:"Step-free boarding: level, or with the vehicle's ramp."`
	Limited int `json:"limited" minimum:"0" doc:"Limited step-free boarding."`
	None    int `json:"none" minimum:"0" doc:"No step-free boarding."`
}

// stopSurvey is v as the answer carries it; nil when v is.
func stopSurvey(v *transit.Survey) *StopSurvey {
	if v == nil {
		return nil
	}
	out := &StopSurvey{Source: v.Source, Validated: v.Validated, Lifts: v.Lifts, Ramps: v.Ramps, Guidance: v.Guidance, StepFree: v.StepFree}
	if b := v.Boarding; b != nil {
		out.Boarding = &StopSurveyBoarding{Level: b.Level, Limited: b.Limited, None: b.None}
	}
	return out
}

// StopLine is one line calling at a stop.
type StopLine struct {
	Line string `json:"line"`
	Mode string `json:"mode" doc:"Its mode: that of a departure of it in the window, else the stop's first mode. Open enumeration (rail, sbahn, subway, tram, bus, ferry, other); treat an unknown value as other."`
}

// StopAlert is one service alert a stop is told.
type StopAlert struct {
	Header         string     `json:"header" doc:"The publisher's headline, verbatim (German)."`
	Lines          []string   `json:"lines" doc:"The stop's lines the alert names; empty when it names none of them."`
	Until          *time.Time `json:"until" nullable:"true" doc:"When it ends, as published; null when open-ended."`
	NamesStop      bool       `json:"namesStop" doc:"True when the alert names one of the stop's own stops; false when it is told the stop only by one of its lines within its Kreis."`
	SourceFamilies []string   `json:"sourceFamilies" example:"[\"delfi_rt_sa\"]" doc:"The source families that carry the message, sorted, each in meta.attribution with its licence notes in meta.notesByFamily."`
}

// StopBoardsWindow is the window the boards cover.
type StopBoardsWindow struct {
	From       time.Time `json:"from"`
	FromLocal  string    `json:"fromLocal" format:"date-time"`
	Until      time.Time `json:"until" doc:"End of the window (excluded)."`
	UntilLocal string    `json:"untilLocal" format:"date-time"`
}

// StopBoardsData is the data of listStopBoards.
type StopBoardsData struct {
	Location    Position         `json:"location" doc:"The position asked."`
	Window      StopBoardsWindow `json:"window"`
	Sharing     *SharingData     `json:"sharing,omitempty" doc:"With include=sharing: the sharing stations and vehicles around the position, as listSharingOptions answers them by default (within transit.sharing_radius_m, at most transit.sharing_limit stations); absent otherwise, and for a key that may read no sharing family."`
	AlertsTotal int              `json:"alertsTotal" minimum:"0" doc:"How many service-alert messages the stops are told, each once however many stops it is told, before the read's limit (transit.alerts_read): more than the stops list when the limit keeps some."`
	Stops       []StopBoard      `json:"stops" doc:"The stops, as today's departures around a place pick them: the nearest railway or S-Bahn station first wherever it lies in the radius, then the nearest stops by distance; a stop filed twice under one name within 300 m listed once. Empty when no stop lies in the radius."`
}

// StopBoardsEnvelope is the enveloped answer of listStopBoards.
type StopBoardsEnvelope struct {
	Data  StopBoardsData `json:"data"`
	Meta  DataMeta       `json:"meta"`
	Links Links          `json:"links"`
}

// StopBoardsOutput is the response of listStopBoards.
type StopBoardsOutput struct {
	CacheControl string `header:"Cache-Control"`
	Body         StopBoardsEnvelope
}

func registerStopBoards(api huma.API, s *server, op huma.Operation) {
	op.Summary = "The stops around a position with their next departures"
	op.Description = "The stops around the position, as the platform's departures around a place list them, each with its lines, its next departures as its departure board shows them and the service alerts it is told (naming it, or one of its lines in its Kreis), all in one read. Needs the scope transit."
	featureResponses(api, &op, "Not used by this operation.")
	op.Extensions[counterpartExtension] = "departures around a place"
	huma.Register(api, op, func(ctx context.Context, in *StopBoardsInput) (*StopBoardsOutput, error) {
		if err := s.featuresOff(ctx); err != nil {
			return nil, err
		}
		q := transit.StopBoardsQuery{At: in.point, RadiusM: cmp.Or(in.RadiusM, transit.StopsRadiusM), Limit: cmp.Or(in.Limit, stopBoardsDefaultStops),
			PerStop: cmp.Or(in.PerStop, stopBoardsDefaultPerStop), From: in.From, Window: time.Duration(cmp.Or(in.DurationMin, boardDefaultMinutes)) * time.Minute,
			Modes: in.modes, Survey: slices.Contains(in.Include, "survey")}
		if q.From.IsZero() {
			q.From = s.at()
		}
		a, err := s.features.StopBoards(ctx, principalFrom(ctx).Key, q)
		if err != nil {
			return nil, s.featureProblem(ctx, err)
		}
		until := q.From.Add(q.Window)
		data := StopBoardsData{Location: position(q.At),
			Window: StopBoardsWindow{From: q.From.UTC(), FromLocal: local(q.From), Until: until.UTC(), UntilLocal: local(until)},
			Stops:  make([]StopBoard, len(a.Items)), AlertsTotal: a.AlertsTotal}
		for i, b := range a.Items {
			st := StopBoard{ID: b.Stop.Root, Name: b.Stop.Name, StopID: b.Stop.Root[strings.Index(b.Stop.Root, ":")+1:],
				DistanceM: int(math.Round(b.Stop.Metres)), Location: position(b.Stop.At), Departures: make([]Departure, len(b.Board.Rows)), Slug: b.Slug}
			st.Survey = stopSurvey(b.Survey)
			for j, d := range b.Board.Rows {
				st.Departures[j] = departureRow(d)
			}
			st.Lines, st.Alerts = make([]StopLine, len(b.Lines)), make([]StopAlert, len(b.Alerts))
			for j, l := range b.Lines {
				st.Lines[j] = StopLine{Line: l.Line, Mode: string(l.Mode)}
			}
			for j, a := range b.Alerts {
				st.Alerts[j] = StopAlert{Header: a.Header, Lines: nonNil(a.Lines), Until: utc(a.Until), NamesStop: a.AtStation, SourceFamilies: nonNil(a.CarriedBy)}
			}
			data.Stops[i] = st
		}
		fams, partial, err := s.stopBoardsIncluded(ctx, in.Include, q.At, a.Families, a.Partial, &data)
		if err != nil {
			return nil, s.featureProblem(ctx, err)
		}
		return &StopBoardsOutput{CacheControl: noStore, Body: StopBoardsEnvelope{Data: data,
			Meta: s.dataMeta(ctx, fams, a.At, partial, partialDetail), Links: s.selfLink(ctx)}}, nil
	})
}

// stopBoardsIncluded answers what include asks beside the boards into data:
// each stop's facilities, the sharing around at. It returns the families
// to credit (the boards' fams and those of what it added, each once) and
// whether any part is partial. A stop the key may read no facility family
// of, or that no facility read knows, has none; a key that may read no
// sharing family gets no sharing block.
func (s *server) stopBoardsIncluded(ctx context.Context, include []string, at geo.Point, fams []provenance.Family, partial bool, data *StopBoardsData) ([]provenance.Family, bool, error) {
	fams = slices.Clone(fams)
	add := func(more []provenance.Family, p bool) {
		for _, f := range more {
			if !slices.ContainsFunc(fams, func(g provenance.Family) bool { return g.Source.Family == f.Source.Family }) {
				fams = append(fams, f)
			}
		}
		partial = partial || p
	}
	key := principalFrom(ctx).Key
	found := make([]*features.StationFacilities, len(data.Stops))
	errs := make([]error, len(data.Stops))
	var wg sync.WaitGroup
	if slices.Contains(include, "facilities") {
		// Each stop's facilities are read at once, not one stop after
		// another: their storage reads take their permits as any read does,
		// so admission bounds them (a bundled card's at
		// admission.cards_inflight, else the key's tiers.per_key_inflight),
		// and the stops are at most the board's validated limit.
		for i := range data.Stops {
			// A stop of a timetable no facility read knows is not read:
			// its read would answer no facility.
			if !transit.FacilitiesKnowable(data.Stops[i].ID) {
				continue
			}
			wg.Go(func() {
				f, err := s.features.Facilities(ctx, key, transit.FacilityQuery{StationID: data.Stops[i].ID, Limit: facilitiesDefaultLimit})
				switch {
				case errors.Is(err, access.ErrNonePermitted) || errors.Is(err, transit.ErrNotFound):
				case err != nil:
					errs[i] = err
				default:
					found[i] = &f
				}
			})
		}
	}
	// The sharing asks the position alone, nothing of the stops, so it is
	// read beside their facilities, not behind the last of them.
	var (
		sh    features.SharingAnswer
		shErr error
	)
	sharing, q := slices.Contains(include, "sharing"), s.sharingQuery(at, 0, 0, true)
	if sharing {
		sh, shErr = s.features.Sharing(ctx, key, q)
	}
	wg.Wait()
	// The facilities first, in the stops' order, then the sharing, so the
	// credits and the first failure are the same whatever read ends first.
	for i, f := range found {
		if errs[i] != nil {
			return nil, false, errs[i]
		}
		if f != nil {
			d := facilitiesData(*f)
			data.Stops[i].Facilities = &d
			add(f.Families, f.Partial)
		}
	}
	if sharing {
		switch {
		case errors.Is(shErr, access.ErrNonePermitted):
		case shErr != nil:
			return nil, false, shErr
		default:
			d := sharingData(sh, q.RadiusM)
			data.Sharing = &d
			add(sh.Meta.Families, sh.Meta.Partial)
		}
	}
	return fams, partial, nil
}
