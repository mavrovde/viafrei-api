package features

import (
	"context"
	"errors"
	"regexp"
	"slices"
	"sync"
	"time"

	"github.com/mavrovde/viafrei-api/internal/domain/access"
	"github.com/mavrovde/viafrei-api/internal/domain/transit"
)

// StationPageQuery asks for the page of the station StationID names (a stop
// place id, DB's register number or an EVA number) with Departures rows.
type StationPageQuery struct {
	StationID  string
	Departures int
}

// PageSection is one section's instant (nil when its read had no data) and
// the families it was read from.
type PageSection struct {
	At      *time.Time
	Sources []string
}

// StationPage is a station's page as today's describe_station builds it,
// section by section in the page's order. A stop DB's register does not
// hold is paged from its own data (Stop): its name, point, departures and
// facilities, with its page under the nearest station page that lists it
// (Link, nil when none does).
type StationPage struct {
	Meta   Answer[struct{}]
	Record transit.StationRecord
	Stop   bool
	Link   *transit.StopLink
	// Sections holds each section's instant and sources by section id.
	Sections   map[string]PageSection
	Ampel      transit.RailAmpel
	StepFree   []transit.StepFreePlatform
	Blocked    []transit.StepFreePlatform
	Lifts      []transit.Facility
	Platforms  []transit.StationPlatforms
	Departures []transit.Departure
	Alerts     []transit.StationAlert
}

// PageSections are the sections of a station page, in its order.
var PageSections = []string{"header", "rail_ampel", "step_free_now", "lifts", "platforms", "departures", "service_alerts", "parking_charging"}

var feedPrefix = regexp.MustCompile(`^[0-9]+:`)

// StationPage answers "tell me about this station" for key: the register's
// record, then each section from the reads the page takes. A section whose
// families the key may not read is empty, not dropped.
func (s *Service) StationPage(ctx context.Context, key access.Record, q StationPageQuery) (StationPage, error) {
	reg, gate, err := s.gate(ctx, key)
	if err != nil {
		return StationPage{}, err
	}
	stations, partial, err := gate.Answer(access.Answering(reg, "transit"))
	if err != nil {
		return StationPage{}, err
	}
	now := s.now()
	window := transit.DepartureQuery{From: now, Window: time.Duration(transit.RailWindowMin) * time.Minute, Limit: s.set.PageBoardLimit}
	var (
		board  Board
		read   bool
		stop   bool
		link   *transit.StopLink
		facil  StationFacilities
		hasFac bool
	)
	// A page slug names its station's page, the slug it had before a
	// rename too; a slug no station has had is no page.
	bySlug := transit.IsStationSlug(q.StationID)
	if q.StationID, err = s.stationOfID(ctx, q.StationID); err != nil {
		return StationPage{}, err
	}
	rec, err := s.repos.Transit.StationRecord(ctx, q.StationID, stations)
	if errors.Is(err, transit.ErrNotFound) && bySlug {
		// the slug's station is closed, or of a register family the key may
		// not read
		if rec, err = s.closedStation(ctx, q.StationID, stations, now); err != nil {
			return StationPage{}, err
		}
	}
	if errors.Is(err, transit.ErrNotFound) {
		// A stop the register does not hold: its board names and places it.
		window.StationID = q.StationID
		if board, err = s.Departures(ctx, key, window); err != nil {
			return StationPage{}, err
		}
		if link, err = s.repos.Transit.StopStation(ctx, q.StationID, stations); err != nil {
			return StationPage{}, err
		}
		at := board.Station.Location
		rec = transit.StationRecord{Name: board.Station.Name, StopPlaceID: &q.StationID, At: &at, SeenAt: board.At,
			Family: board.Station.Family, Municipality: board.Station.RegionCode}
		read, stop = true, true
	} else if err != nil {
		return StationPage{}, err
	}
	out := StationPage{Record: rec, Stop: stop, Link: link, Sections: map[string]PageSection{}}
	// The register's row stands at its last sighting, never after the answer.
	seen := rec.SeenAt
	if seen.After(now) {
		seen = now
	}
	// The register's record is credited to the zHV that keys it when it is
	// the timetable's, as the site's station page credits it; a stop the
	// register does not hold is named by its board and keeps that credit.
	recCredit := rec.Family
	if !stop {
		recCredit = transit.StationRecordCredit(rec.Family)
	}
	header := []string{recCredit}
	if rec.OSMDecided {
		// the page exists only because of the OpenStreetMap match: its
		// header credits the match (ODbL 1.0), as today's sources card does
		header = append(header, transit.OSMStationsFamily)
	}
	out.Sections["header"] = PageSection{At: &seen, Sources: header}
	flags := []string{}
	if len(rec.Flags)+len(rec.Lacks) > 0 || rec.Service.Stated() {
		flags = []string{recCredit}
	}
	out.Sections["parking_charging"] = PageSection{At: &seen, Sources: flags}
	// readOf is, for a section whose slot credits the record, its sources
	// with that slot naming the family the record was read from: the
	// gate's post-check is on the families read.
	readHeader, readFlags := slices.Clone(header), slices.Clone(flags)
	readHeader[0] = rec.Family
	if len(readFlags) > 0 {
		readFlags[0] = rec.Family
	}
	readOf := map[string][]string{"header": readHeader, "parking_charging": readFlags}
	contributed, readFams := slices.Clone(header), slices.Clone(readHeader)
	// The board, the lifts and DB's board each take the record alone, so they
	// are read together (LCP 3: one after the other they were most of the
	// page's time, and the page is read before a station page's first byte),
	// at most Settings.ReadsAtOnce at once: each read takes one admission
	// permit. Their failures are judged in the order they were read in
	// before, so the answer's error is the same.
	var (
		boardErr, facilErr, dbErr error
		db                        *transit.TrainBoard
	)
	// 0 runs them all at once (no slots).
	var slots chan struct{}
	if n := s.set.ReadsAtOnce; n > 0 {
		slots = make(chan struct{}, n)
	}
	var wg sync.WaitGroup
	parts := partPanics{log: s.log, answer: "station_page"}
	part := func(name string, fn func()) {
		parts.do(&wg, name, func() {
			if slots != nil {
				slots <- struct{}{}
				defer func() { <-slots }()
			}
			fn()
		})
	}
	if rec.StopPlaceID != nil {
		stopPlace := *rec.StopPlaceID
		if !stop {
			window.StationID = stopPlace
			part("departures", func() { board, boardErr = s.Departures(ctx, key, window) })
		}
		part("facilities", func() {
			facil, facilErr = s.facilities(ctx, key, transit.FacilityQuery{StationID: stopPlace, Limit: s.set.PageLiftLimit})
		})
	}
	// DB's board of the station speaks for the trains it lists, as the
	// platform's station page reads it, where the key reads DB Timetables.
	trainBoard := rec.EVANo != nil && slices.Contains(stations, transit.TrainBoardFamily())
	if trainBoard {
		eva := *rec.EVANo
		part("train_board", func() { db, _, dbErr = s.freshTrainBoard(ctx, eva, now) })
	}
	wg.Wait()
	parts.raise()
	if rec.StopPlaceID != nil {
		if !stop {
			read = boardErr == nil
			if boardErr != nil && !errors.Is(boardErr, access.ErrNonePermitted) && !errors.Is(boardErr, transit.ErrNotFound) {
				return StationPage{}, boardErr
			}
		}
		hasFac = facilErr == nil
		if facilErr != nil && !errors.Is(facilErr, access.ErrNonePermitted) && !errors.Is(facilErr, transit.ErrNotFound) {
			return StationPage{}, facilErr
		}
	}
	if trainBoard {
		if dbErr != nil {
			return StationPage{}, dbErr
		}
		var spoke bool
		if board.Items, spoke = transit.WithTrainBoard(board.Items, db, now, now.Add(time.Duration(transit.RailWindowMin)*time.Minute)); spoke {
			if !read {
				board.At, board.Station.Family = now, rec.Family
			}
			read = true
		}
	}
	boardFams := []string{}
	if read {
		boardFams = append(boardFams, board.Station.Family)
		out.Departures = board.Items[:min(q.Departures, len(board.Items))]
		for _, d := range board.Items {
			boardFams = appendNew(boardFams, d.Families...)
		}
		partial = partial || board.Partial
		at := board.At
		out.Sections["departures"] = PageSection{At: &at, Sources: boardFams}
	} else {
		out.Sections["departures"] = PageSection{Sources: []string{}}
	}
	alerts, alertFams, alertsAt, err := s.stationAlerts(ctx, stations, rec, board, now)
	if err != nil {
		return StationPage{}, err
	}
	out.Alerts = alerts
	out.Sections["service_alerts"] = PageSection{At: alertsAt, Sources: alertFams}
	var lines [][]string
	if alertsAt != nil {
		lines = make([][]string, len(alerts))
		for i, a := range alerts {
			lines[i] = a.Lines
		}
	}
	out.Ampel = transit.RailAmpelOf(now, board.Items, read, lines)
	if read {
		at := board.At
		out.Sections["rail_ampel"] = PageSection{At: &at, Sources: appendNew(slices.Clone(boardFams), alertFams...)}
	} else {
		out.Sections["rail_ampel"] = PageSection{Sources: []string{}}
	}
	out.Lifts, out.StepFree, out.Blocked = []transit.Facility{}, []transit.StepFreePlatform{}, []transit.StepFreePlatform{}
	out.Platforms = []transit.StationPlatforms{}
	for _, id := range []string{"lifts", "platforms", "step_free_now"} {
		out.Sections[id] = PageSection{Sources: []string{}}
	}
	if hasFac {
		partial = partial || facil.Partial
		out.Lifts, out.Platforms = facil.Items, facil.Platforms
		out.StepFree, out.Blocked = transit.StepFreeNow(facil.Platforms, facil.Items)
		liftFams, platFams := []string{}, []string{}
		for _, f := range facil.Items {
			liftFams = appendNew(liftFams, f.Family)
			if f.Listing != "" {
				liftFams = appendNew(liftFams, f.Listing)
			}
		}
		at := facil.At
		if len(facil.Items) > 0 {
			out.Sections["lifts"] = PageSection{At: &at, Sources: liftFams}
		}
		if len(facil.Platforms) > 0 {
			for _, p := range facil.Platforms {
				platFams = appendNew(platFams, p.Family)
			}
			out.Sections["platforms"] = PageSection{At: facil.PlatformsAt, Sources: platFams}
		}
		step := slices.Clone(platFams)
		if len(out.Blocked) > 0 || slices.ContainsFunc(out.StepFree, func(p transit.StepFreePlatform) bool { return p.Lift != "none" }) {
			step = appendNew(step, liftFams...)
		}
		readStep := slices.Clone(step)
		if len(platFams) == 0 {
			step = appendNew(step, recCredit)
			readStep = appendNew(readStep, rec.Family)
		}
		readOf["step_free_now"] = readStep
		out.Sections["step_free_now"] = PageSection{At: &at, Sources: step}
	}
	for id, sec := range out.Sections {
		contributed = append(contributed, sec.Sources...)
		if read, ok := readOf[id]; ok {
			readFams = append(readFams, read...)
		} else {
			readFams = append(readFams, sec.Sources...)
		}
	}
	if err := gate.Check(readFams); err != nil {
		return StationPage{}, err
	}
	fams, err := s.creditsOf(ctx, contributed)
	if err != nil {
		return StationPage{}, err
	}
	texts := make([]freeText, len(alerts))
	for i := range alerts {
		texts[i] = alertText(&alerts[i].Header, alerts[i].CarriedBy, rec.Name, rec.At, &alerts[i].Translation)
	}
	texts = append(texts, liftTexts(out.Lifts, rec.At)...)
	s.translateTexts(ctx, fams, texts)
	out.Meta = Answer[struct{}]{Families: fams, Partial: partial, At: now}
	return out, nil
}

// stationAlerts reads the alerts in force near the station, as the page's
// second round asks them: its stops and DHID, the board's lines within its
// Kreis.
func (s *Service) stationAlerts(ctx context.Context, permitted []string, rec transit.StationRecord, board Board, now time.Time) ([]transit.StationAlert, []string, *time.Time, error) {
	var err error
	q := transit.StationAlertsQuery{Now: now, IDs: []string{}, Lines: []string{}, Kreis: []string{}, Limit: s.set.AlertsRead}
	for _, id := range board.Station.StopIDs {
		q.IDs = appendNew(q.IDs, feedPrefix.ReplaceAllString(id, ""))
	}
	for _, d := range board.Items {
		if d.Line != nil {
			q.Lines = appendNew(q.Lines, *d.Line)
		}
	}
	slices.Sort(q.IDs)
	slices.Sort(q.Lines)
	if m := rec.Municipality; m != nil && len(*m) >= 5 {
		q.Kreis = []string{(*m)[:5]}
	}
	q.Told = transit.KreisLines(q.Kreis, q.Lines)
	rows := []transit.StationAlertRow{}
	if len(q.IDs) > 0 || len(q.Lines) > 0 {
		if rows, err = s.repos.Transit.StationAlerts(ctx, q, permitted); err != nil {
			return nil, nil, nil, err
		}
	}
	alerts := transit.StationAlerts(rows, q.IDs, q.Lines)
	fams := []string{}
	for _, a := range alerts {
		fams = appendNew(fams, a.CarriedBy...)
	}
	return alerts, fams, &now, nil
}

// appendNew appends each of vs not yet in out.
func appendNew(out []string, vs ...string) []string {
	for _, v := range vs {
		if !slices.Contains(out, v) {
			out = append(out, v)
		}
	}
	return out
}
