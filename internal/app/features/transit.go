package features

import (
	"cmp"
	"context"
	"slices"
	"time"

	"github.com/mavrovde/viafrei-api/internal/domain/access"
	"github.com/mavrovde/viafrei-api/internal/domain/provenance"
	"github.com/mavrovde/viafrei-api/internal/domain/transit"
)

// Transit is the port to the public-transport store.
type Transit interface {
	// Stations returns up to q.Limit stations of the given families that
	// answer q, and whether more do. A name search (q.Text) keeps the
	// stations whose folded name contains the folded text, those that start
	// with it first; near a position (q.At) keeps those within the radius,
	// nearest first; with both, a name search within the radius, nearest
	// first. Ties go by name, then id.
	Stations(ctx context.Context, q transit.Query, families []string) ([]transit.Station, bool, error)
	// Station returns the station with this id, held by one of the given
	// families, or transit.ErrNotFound.
	Station(ctx context.Context, id string, families []string) (transit.Station, error)
	// Departures returns the departing calls of q's station planned in q's
	// window, of the given families: calls a passenger can board, of trips
	// that call outside the station after them, by planned instant.
	Departures(ctx context.Context, q transit.DepartureQuery, families []string) ([]transit.Departure, error)
	// StopBoards returns the stops around q.At, as today's departures
	// around a place pick them, each with its board.
	StopBoards(ctx context.Context, q transit.StopBoardsQuery, families []string) ([]transit.StopBoard, error)
	// Platforms returns DB's station inventory of the station numbered
	// evas, of the given families.
	Platforms(ctx context.Context, evas, families []string) ([]transit.PlatformRow, error)
	// StationRecord returns DB's register row of the station id names;
	// transit.ErrNotFound when none.
	StationRecord(ctx context.Context, id string, families []string) (transit.StationRecord, error)
	// StationOfSlug returns the register number of the station whose page
	// slug, current or from before a rename, is slug; transit.ErrNotFound
	// when none.
	StationOfSlug(ctx context.Context, slug string) (string, error)
	// ClosedStation returns the last record of the station numbered no of
	// the given families and when it was closed; nil when it is open or none
	// of them holds it.
	ClosedStation(ctx context.Context, no string, families []string) (transit.StationRecord, *time.Time, error)
	// StationSlugs returns the page slug of each stop place of ids that
	// DB's register of the given families holds a station of.
	StationSlugs(ctx context.Context, stops []transit.SlugAsk, families []string) ([]transit.StationSlug, error)
	// StopStation returns the page of the stop id names under the nearest
	// station page of the given families that lists it among the stops
	// around it of those families (the stop catalogue's rule); nil when
	// none does.
	StopStation(ctx context.Context, id string, families []string) (*transit.StopLink, error)
	// StationAlerts returns the alerts in force near a station.
	StationAlerts(ctx context.Context, q transit.StationAlertsQuery, families []string) ([]transit.StationAlertRow, error)
	// StopSurveys returns the step-free survey rows of the given families
	// filed under the stop DHIDs dhids.
	StopSurveys(ctx context.Context, dhids, families []string) ([]transit.SurveyRow, error)
	TimetableReach(ctx context.Context) (transit.Reach, error)
	// LineColours sets the line colours of each departure of boards, as
	// its timetable states them (transit.LineColour).
	LineColours(ctx context.Context, boards ...[]transit.Departure) error
	// Facilities returns the lifts and escalators of a station, of the
	// given families, each with its state at now.
	Facilities(ctx context.Context, station string, families []string, now time.Time) ([]transit.Facility, error)
	// StopFacilities returns, for each stop of ids, its station as Station
	// reads it of the families stations (nil when it is not found) and its
	// facilities as Facilities reads them of the families permitted.
	StopFacilities(ctx context.Context, ids, stations, permitted []string, now time.Time) ([]*transit.StopFacilities, error)
}

// Stations answers "which station is this" and "which stations are near
// here" for key (FR-TRANSIT-001): the station search and the suggestions a
// client shows as the user types.
func (s *Service) Stations(ctx context.Context, key access.Record, q transit.Query) (Answer[transit.Station], error) {
	reg, gate, err := s.gate(ctx, key)
	if err != nil {
		return Answer[transit.Station]{}, err
	}
	permitted, partial, err := gate.Answer(access.Answering(reg, "transit"))
	if err != nil {
		return Answer[transit.Station]{}, err
	}
	stations, more, err := s.repos.Transit.Stations(ctx, q, permitted)
	if err != nil {
		return Answer[transit.Station]{}, err
	}
	contributed := make([]string, len(stations))
	var labels []string
	for i, st := range stations {
		contributed[i] = st.Family
		// A railway station is named as DB's station register names it
		// ("Frankfurt (Main) Hbf"), where the key may read the register.
		if q.Railway && st.RegisterName != nil && st.RegisterBy != nil && slices.Contains(permitted, *st.RegisterBy) {
			stations[i].Name = *st.RegisterName
			contributed = append(contributed, *st.RegisterBy)
			labels = append(labels, *st.RegisterBy)
		}
	}
	asks := make([]transit.SlugAsk, len(stations))
	for i, st := range stations {
		asks[i] = transit.SlugAsk{ID: st.ID, Name: st.Name, At: &st.Location}
	}
	slugs, err := s.slugsOf(ctx, permitted, asks)
	if err != nil {
		return Answer[transit.Station]{}, err
	}
	for i := range stations {
		if f := slugStation(&stations[i], slugs); f != "" {
			contributed = append(contributed, f)
			// The register that links a station's page labels it: its load
			// date does not stand for the station's own (#305).
			labels = append(labels, f)
		}
	}
	if err := gate.Check(contributed); err != nil {
		return Answer[transit.Station]{}, err
	}
	// A name that more than one station answers is told apart by the
	// district and Land each lies in, as the platform's name search labels
	// its candidates with their town and Land: the family that placed them
	// is credited.
	// So is a station found in the town the text names: the district
	// placed it there.
	if q.Text != "" {
		for _, st := range stations {
			if st.PlacedBy != nil && (len(stations) > 1 || st.InTown) {
				contributed = append(contributed, *st.PlacedBy)
				labels = append(labels, *st.PlacedBy)
			}
			// the gazetteer whose Gemeinde named the town
			if st.TownBy != nil {
				contributed = append(contributed, *st.TownBy)
				labels = append(labels, *st.TownBy)
			}
		}
	}
	fams, err := s.provenanceOf(ctx, contributed, permitted)
	if err != nil {
		return Answer[transit.Station]{}, err
	}
	// The register that names a station and the gazetteer that places it
	// label the timetable's stations: their loads do not stand for the
	// stations' own (#305).
	listed := make([]string, len(stations))
	for i, st := range stations {
		listed[i] = st.Family
	}
	fams = provenance.MarkLabels(fams, labels, listed)
	return Answer[transit.Station]{Items: stations, HasMore: more, Families: fams, Partial: partial, At: s.now()}, nil
}

// Board is a station's departure board (FR-TRANSIT-002).
type Board struct {
	Answer[transit.Departure]
	Station transit.Station
	// Matched and MatchedAll count the departures of the window of the
	// asked modes and categories, and of every one; Dropped counts what the
	// filter left out, per route type.
	Matched    int
	MatchedAll int
	Dropped    map[int]int
	// Reach is how far the loaded timetable reaches.
	Reach transit.Reach
	// Choices are what each choice of the board's filters would keep.
	Choices transit.BoardChoices
}

// Departures answers "what leaves this station" for key: the departures
// planned in the window, as the platform's departure board shows them
// (transit.Board). An id no permitted family holds is transit.ErrNotFound.
func (s *Service) Departures(ctx context.Context, key access.Record, q transit.DepartureQuery) (Board, error) {
	reg, gate, err := s.gate(ctx, key)
	if err != nil {
		return Board{}, err
	}
	permitted, partial, err := gate.Answer(boardFamilies(reg))
	if err != nil {
		return Board{}, err
	}
	if q.StationID, err = s.stopOfID(ctx, permitted, q.StationID); err != nil {
		return Board{}, err
	}
	st, err := s.repos.Transit.Station(ctx, q.StationID, permitted)
	if err != nil {
		return Board{}, err
	}
	slugs, err := s.slugsOf(ctx, permitted, []transit.SlugAsk{{ID: st.ID, Name: st.Name, At: &st.Location}})
	if err != nil {
		return Board{}, err
	}
	calls, err := s.repos.Transit.Departures(ctx, q, permitted)
	if err != nil {
		return Board{}, err
	}
	reach, err := s.repos.Transit.TimetableReach(ctx)
	if err != nil {
		return Board{}, err
	}
	var place transit.Placement
	var placedBy []string
	if q.NeedsPlacement() {
		if place, placedBy, err = s.placementOf(ctx, gate, reg, st); err != nil {
			return Board{}, err
		}
	}
	if err := s.nameTrains(ctx, permitted, calls); err != nil {
		return Board{}, err
	}
	b := transit.PlacedBoard(calls, q, place)
	// The lines' colours of the departures the board answers.
	if err := s.repos.Transit.LineColours(ctx, b.Rows); err != nil {
		return Board{}, err
	}
	contributed := append([]string{st.Family}, placedBy...)
	listed := slices.Clone(contributed)
	var labels []string
	if f := slugStation(&st, slugs); f != "" {
		contributed = append(contributed, f)
		labels = append(labels, f)
	}
	for _, d := range b.Rows {
		contributed = append(contributed, d.Families...)
		listed = append(listed, d.Families...)
	}
	if err := gate.Check(contributed); err != nil {
		return Board{}, err
	}
	fams, err := s.provenanceOf(ctx, contributed, permitted)
	if err != nil {
		return Board{}, err
	}
	// The register that links the station's page labels the board: its
	// load date does not stand for the board's own (#305).
	fams = provenance.MarkLabels(fams, labels, listed)
	fams = provenance.MarkLive(fams, liveSources(b.Rows))
	return Board{
		Answer:  Answer[transit.Departure]{Items: b.Rows, HasMore: b.Matched > len(b.Rows), Families: fams, Partial: partial, At: s.now()},
		Station: st, Matched: b.Matched, MatchedAll: b.MatchedAll, Dropped: b.Dropped, Reach: reach, Choices: b.Choices,
	}, nil
}

// nameTrains names the kind of the long-distance trains of boards that have
// none (transit.NameTrains), from the railway's boards when the key may read
// them; nothing is read when every train has its kind.
func (s *Service) nameTrains(ctx context.Context, permitted []string, boards ...[]transit.Departure) error {
	var numbers []string
	for _, b := range boards {
		numbers = appendNew(numbers, transit.TrainsWithoutKind(b)...)
	}
	if len(numbers) == 0 || !slices.Contains(permitted, transit.TrainBoardFamily()) {
		return nil
	}
	named, err := s.repos.TrainBoards.TrainKinds(ctx, numbers, permitted)
	if err != nil {
		return err
	}
	for _, b := range boards {
		transit.NameTrains(b, named)
	}
	return nil
}

// placementOf reads what the board's places and step-free filter read of
// a DB station (one with EVA numbers), as today's station board does: the
// track register of its platforms in DB's station inventory, and the tracks
// reachable step-free now by its platforms and lifts; with the families
// they were read from. Nothing for a stop that is no DB station, or for a
// key that may read no accessibility family (none permitted, or none whose
// terms it accepted, the gate's two refusals): the placement is a part of
// the board, never its condition.
func (s *Service) placementOf(ctx context.Context, gate access.Gate, reg []access.Terms, st transit.Station) (transit.Placement, []string, error) {
	if len(st.EVANumbers) == 0 {
		return transit.Placement{}, nil, nil
	}
	permitted, _, err := gate.Answer(access.Answering(reg, "accessibility"))
	if err != nil {
		return transit.Placement{}, nil, nil
	}
	plat, err := s.repos.Transit.Platforms(ctx, st.EVANumbers, permitted)
	if err != nil {
		return transit.Placement{}, nil, err
	}
	stops := transit.PlatformsOf(plat)
	p := transit.Placement{Tracks: transit.TrackRegister(stops)}
	var by []string
	if p.Tracks != nil {
		for _, r := range plat {
			by = append(by, r.Family)
		}
		units, err := s.repos.Transit.Facilities(ctx, st.ID, permitted, s.now())
		if err != nil {
			return transit.Placement{}, nil, err
		}
		p.StepFree = transit.StepFreeTracks(stops, units)
		for _, u := range units {
			by = append(by, u.Family)
		}
	}
	return p, by, nil
}

// StopBoards is the stops around a position with their next departures.
type StopBoards struct {
	Answer[transit.StopBoard]
	// AlertsTotal is how many messages match the stops before the read's
	// limit (transit.alerts_read), each once however many stops it is
	// told: those the read matched less those no stop is told.
	AlertsTotal int
}

// StopBoards answers "what leaves near here" for key: the stops around
// q.At as today's departures around a place pick them, each with its
// departures as its board shows them, in one read of all their calls.
func (s *Service) StopBoards(ctx context.Context, key access.Record, q transit.StopBoardsQuery) (StopBoards, error) {
	reg, gate, err := s.gate(ctx, key)
	if err != nil {
		return StopBoards{}, err
	}
	answering := boardFamilies(reg)
	permitted, partial, err := gate.Answer(answering)
	if err != nil {
		return StopBoards{}, err
	}
	q.NoTripUpdates = slices.Contains(answering, transit.TripUpdatesFamily) && !slices.Contains(permitted, transit.TripUpdatesFamily)
	bs, err := s.repos.Transit.StopBoards(ctx, q, permitted)
	if err != nil {
		return StopBoards{}, err
	}
	// What is read about the boards is read side by side: each read asks the
	// stops and their departures alone, none what another answers. Each sets a
	// field of its own: the departures' colours, their trains' kinds, the stops'
	// alerts, their surveys.
	var (
		slugs                 map[string]transit.StationSlug
		alertFams, surveyFams []string
		alertsTotal           int
		surveyPartial         bool
	)
	rows := make([][]transit.Departure, len(bs))
	for i := range bs {
		rows[i] = bs[i].Board.Rows
	}
	reads := []SideRead{
		{"line_colours", func(ctx context.Context) error {
			// The kinds of the trains and the lines' colours, each in one read and
			// one after the other: both are written into the same departures.
			if err := s.nameTrains(ctx, permitted, rows...); err != nil {
				return err
			}
			return s.repos.Transit.LineColours(ctx, rows...)
		}},
		{"slugs", func(ctx context.Context) (err error) {
			asks := make([]transit.SlugAsk, len(bs))
			for i := range bs {
				st := &bs[i].Stop
				asks[i] = transit.SlugAsk{ID: st.Root, Name: st.Name, At: &st.At}
			}
			slugs, err = s.slugsOf(ctx, permitted, asks)
			return err
		}},
		{"alerts", func(ctx context.Context) (err error) {
			alertFams, alertsTotal, err = s.stopAlerts(ctx, permitted, bs)
			return err
		}},
	}
	if q.Survey {
		reads = append(reads, SideRead{"surveys", func(ctx context.Context) (err error) {
			surveyFams, surveyPartial, err = s.stopSurveys(ctx, reg, gate, bs)
			return err
		}})
	}
	if err := SideBySide(ctx, s.log, "stop_boards", s.set.ReadsAtOnce, reads...); err != nil {
		return StopBoards{}, err
	}
	contributed := append(alertFams, surveyFams...)
	partial = partial || surveyPartial
	var labels, listed []string
	for i, b := range bs {
		if sl, ok := slugs[b.Stop.Root]; ok {
			v := sl.Slug
			bs[i].Slug, bs[i].Stop.Name = &v, sl.NameOf(b.Stop.Name)
			contributed = append(contributed, sl.Family)
			labels = append(labels, sl.Family)
		}
		contributed = append(contributed, b.Stop.Family)
		listed = append(listed, b.Stop.Family)
		contributed = append(contributed, b.Stop.Families...)
		listed = append(listed, b.Stop.Families...)
		for _, d := range b.Board.Rows {
			contributed = append(contributed, d.Families...)
			listed = append(listed, d.Families...)
		}
	}
	if err := gate.Check(contributed); err != nil {
		return StopBoards{}, err
	}
	fams, err := s.provenanceOf(ctx, contributed, permitted)
	if err != nil {
		return StopBoards{}, err
	}
	var live []string
	for _, b := range bs {
		live = append(live, liveSources(b.Board.Rows)...)
	}
	// The register that links a stop's page labels the boards (#305).
	fams = provenance.MarkLabels(fams, labels, listed)
	fams = provenance.MarkLive(fams, live)
	var texts []freeText
	for i := range bs {
		for j := range bs[i].Alerts {
			a := &bs[i].Alerts[j]
			texts = append(texts, alertText(&a.Header, a.CarriedBy, bs[i].Stop.Name, &bs[i].Stop.At, &a.Translation))
		}
	}
	s.translateTexts(ctx, fams, texts)
	return StopBoards{Answer: Answer[transit.StopBoard]{Items: bs, Families: fams, Partial: partial, At: s.now()}, AlertsTotal: alertsTotal}, nil
}

// StationFacilities is a station's lifts and escalators (FR-TRANSIT-003).
type StationFacilities struct {
	Answer[transit.Facility]
	Station                   transit.Station
	Active, Inactive, Unknown int
	// Platforms are the station's platforms as DB's inventory states them
	// and PlatformsAt its newest publication; none for a station with no
	// EVA number or none listed.
	Platforms   []transit.StationPlatforms
	PlatformsAt *time.Time
}

// stopAlerts gives each of bs the service alerts in force of the families
// permitted it is told, as the platform's stations card matches them: one
// read for every stop's ids, lines and Kreise (the station page's
// statement, at most transit.alerts_read rows, those naming a stop
// first), then each stop's messages (transit.StopAlerts: naming one of its
// ids, or one of its lines within its Kreis). It returns the families that
// carry an alert listed and how many messages some stop is told before the
// read's limit, counted by the statement over each stop's own lines within
// its own Kreise.
func (s *Service) stopAlerts(ctx context.Context, permitted []string, bs []transit.StopBoard) ([]string, int, error) {
	q := transit.StationAlertsQuery{Now: s.now(), IDs: []string{}, Lines: []string{}, Kreis: []string{}, Limit: s.set.AlertsRead, Told: []transit.KreisLine{}}
	for i := range bs {
		b := &bs[i]
		kreise := transit.StopKreise(b.Stop)
		q.IDs = appendNew(q.IDs, b.Stop.StopIDs...)
		q.Lines = appendNew(q.Lines, b.Stop.Lines...)
		q.Kreis = appendNew(q.Kreis, kreise...)
		for _, p := range transit.KreisLines(kreise, b.Stop.Lines) {
			if !slices.Contains(q.Told, p) {
				q.Told = append(q.Told, p)
			}
		}
	}
	fams := []string{}
	if len(q.IDs) == 0 {
		return fams, 0, nil
	}
	slices.Sort(q.IDs)
	slices.Sort(q.Lines)
	slices.Sort(q.Kreis)
	slices.SortFunc(q.Told, func(a, b transit.KreisLine) int {
		return cmp.Or(cmp.Compare(a.Kreis, b.Kreis), cmp.Compare(a.Line, b.Line))
	})
	rows, err := s.repos.Transit.StationAlerts(ctx, q, permitted)
	if err != nil {
		return nil, 0, err
	}
	total := 0
	for _, r := range rows {
		total = r.Messages
	}
	for i := range bs {
		bs[i].Alerts = transit.StopAlerts(rows, bs[i].Stop)
		for _, a := range bs[i].Alerts {
			fams = appendNew(fams, a.CarriedBy...)
		}
	}
	return fams, total, nil
}

// stopSurveys gives each of bs the step-free survey that speaks for it
// (transit.StopSurvey), as the platform's stations card shows it: one read
// for every stop's DHIDs, of the survey families of the register the gate
// permits. It returns the surveys credited for a stop shown, and whether
// the gate refused a survey family of the register. A key the gate
// permits no survey family of gets no survey, and its answer is whole.
func (s *Service) stopSurveys(ctx context.Context, reg []access.Terms, gate access.Gate, bs []transit.StopBoard) ([]string, bool, error) {
	var answering, dhids []string
	for _, t := range reg {
		if slices.Contains(t.Rows, access.RowsStopSurvey) {
			answering = append(answering, t.Family)
		}
	}
	permitted, partial, err := gate.Answer(answering)
	if err != nil {
		return nil, false, nil
	}
	for i := range bs {
		dhids = appendNew(dhids, transit.StopDHIDs(bs[i].Stop)...)
	}
	if len(dhids) == 0 {
		return nil, partial, nil
	}
	slices.Sort(dhids)
	rows, err := s.repos.Transit.StopSurveys(ctx, dhids, permitted)
	if err != nil {
		return nil, false, err
	}
	var fams []string
	for i := range bs {
		v, credited := transit.StopSurvey(transit.StopDHIDs(bs[i].Stop), rows)
		bs[i].Survey = v
		fams = appendNew(fams, credited...)
	}
	return fams, partial, nil
}

// facilityGate is what a facility read of a key runs under: the families of
// the stations and of the facilities it may read.
type facilityGate struct {
	gate                access.Gate
	stations, permitted []string
	partial             bool
}

// facilityGate judges the families of a facility read for key: facilities
// are read under the accessibility domain, the station under transit.
func (s *Service) facilityGate(ctx context.Context, key access.Record) (facilityGate, error) {
	reg, gate, err := s.gate(ctx, key)
	if err != nil {
		return facilityGate{}, err
	}
	stations, stPartial, err := gate.Answer(access.Answering(reg, "transit"))
	if err != nil {
		return facilityGate{}, err
	}
	permitted, partial, err := gate.Answer(access.Answering(reg, "accessibility"))
	return facilityGate{gate: gate, stations: stations, permitted: permitted, partial: partial || stPartial}, err
}

// Facilities answers "do the lifts work at this station" for key, as
// transit.ListFacilities lists them, where each is in the message language
// asked too.
func (s *Service) Facilities(ctx context.Context, key access.Record, q transit.FacilityQuery) (StationFacilities, error) {
	a, err := s.facilities(ctx, key, q)
	if err == nil {
		s.translateTexts(ctx, a.Families, liftTexts(a.Items, &a.Station.Location))
	}
	return a, err
}

// facilities is Facilities in German alone.
func (s *Service) facilities(ctx context.Context, key access.Record, q transit.FacilityQuery) (StationFacilities, error) {
	g, err := s.facilityGate(ctx, key)
	if err != nil {
		return StationFacilities{}, err
	}
	if q.StationID, err = s.stopOfID(ctx, g.stations, q.StationID); err != nil {
		return StationFacilities{}, err
	}
	st, err := s.repos.Transit.Station(ctx, q.StationID, g.stations)
	if err != nil {
		return StationFacilities{}, err
	}
	now := s.now()
	all, err := s.repos.Transit.Facilities(ctx, q.StationID, g.permitted, now)
	if err != nil {
		return StationFacilities{}, err
	}
	return s.facilitiesOf(ctx, g, transit.StopFacilities{Station: st, Facilities: all}, q, now)
}

// StopFacilities answers Facilities for each of the stops ids (stop place
// ids), at most limit units each, from one read of them all; a stop no
// station answers for is nil.
func (s *Service) StopFacilities(ctx context.Context, key access.Record, ids []string, limit int) ([]*StationFacilities, error) {
	g, err := s.facilityGate(ctx, key)
	if err != nil {
		return nil, err
	}
	now := s.now()
	read, err := s.repos.Transit.StopFacilities(ctx, ids, g.stations, g.permitted, now)
	if err != nil {
		return nil, err
	}
	out := make([]*StationFacilities, len(read))
	for i, v := range read {
		if v == nil {
			continue
		}
		a, err := s.facilitiesOf(ctx, g, *v, transit.FacilityQuery{StationID: ids[i], Limit: limit}, now)
		if err != nil {
			return nil, err
		}
		out[i] = &a
	}
	// All stops' lifts are one read of the cache, and each stop's answer
	// keeps its own credits.
	var fams []provenance.Family
	var texts []freeText
	for _, a := range out {
		if a == nil {
			continue
		}
		texts = append(texts, liftTexts(a.Items, &a.Station.Location)...)
		for _, f := range a.Families {
			if !slices.ContainsFunc(fams, func(k provenance.Family) bool { return k.Source.Family == f.Source.Family }) {
				fams = append(fams, f)
			}
		}
	}
	s.translateTexts(ctx, fams, texts)
	for _, a := range out {
		if a != nil {
			creditTexts(a.Families, liftTexts(a.Items, nil))
		}
	}
	return out, nil
}

// facilitiesOf is the answer of the station and the facilities v read under
// g at now, with the station's platforms.
func (s *Service) facilitiesOf(ctx context.Context, g facilityGate, v transit.StopFacilities, q transit.FacilityQuery, now time.Time) (StationFacilities, error) {
	st, l := v.Station, transit.ListFacilities(v.Facilities, q)
	contributed := []string{st.Family}
	var plat []transit.PlatformRow
	if len(st.EVANumbers) > 0 {
		var err error
		if plat, err = s.repos.Transit.Platforms(ctx, st.EVANumbers, g.permitted); err != nil {
			return StationFacilities{}, err
		}
	}
	var platAt *time.Time
	for _, p := range plat {
		contributed = append(contributed, p.Family)
		if p.UpdatedAt != nil && (platAt == nil || p.UpdatedAt.After(*platAt)) {
			platAt = p.UpdatedAt
		}
	}
	for _, f := range l.Rows {
		contributed = append(contributed, f.Family)
		if f.Listing != "" {
			contributed = append(contributed, f.Listing)
		}
	}
	if err := g.gate.Check(contributed); err != nil {
		return StationFacilities{}, err
	}
	fams, err := s.provenanceOf(ctx, contributed, g.permitted)
	if err != nil {
		return StationFacilities{}, err
	}
	return StationFacilities{
		Answer:  Answer[transit.Facility]{Items: l.Rows, HasMore: l.Active+l.Inactive+l.Unknown > len(l.Rows), Families: fams, Partial: g.partial, At: now},
		Station: st, Active: l.Active, Inactive: l.Inactive, Unknown: l.Unknown,
		Platforms: transit.PlatformsOf(plat), PlatformsAt: platAt,
	}, nil
}

// liveSources are the realtime sources whose figures stand for rows (the
// row's named source, else the family it is credited to while live): the
// families meta.asOf is taken over (#305), not the timetable they overlay.
func liveSources(rows []transit.Departure) []string {
	var out []string
	for _, d := range rows {
		if !d.Live {
			continue
		}
		src := d.Family
		if d.Source != nil {
			src = *d.Source
		}
		if !slices.Contains(out, src) {
			out = append(out, src)
		}
	}
	return out
}

// boardFamilies are the families a departure board answers from: the
// transit families, and the Trip Updates' family where the register holds
// it, whatever domain the register files it under. This is a bridge: the
// source domains send tripupdates to roads through their catch-all pattern,
// and the root fix is tripupdates in the transit pattern, in the database
// (viafrei-database#110); once that ships, this union adds nothing. A board's call carries
// the Trip Updates' family beside the timetable's (transit.TripUpdatesFamily),
// and a call carrying a family the board did not ask is left out: filed under
// another domain, every call with a Trip Updates figure was left out of
// every board. The licence gate still decides whether the key may read it.
func boardFamilies(reg []access.Terms) []string {
	out := access.Answering(reg, "transit")
	for _, t := range reg {
		if t.Family == transit.TripUpdatesFamily && !slices.Contains(out, t.Family) {
			out = append(out, t.Family)
		}
	}
	slices.Sort(out)
	return out
}

// stationOfID is the station id names: the register number of the station
// whose page slug it is (transit.IsStationSlug), as today's station page
// resolves its path, else id itself. A slug no station has had is
// transit.ErrNotFound.
func (s *Service) stationOfID(ctx context.Context, id string) (string, error) {
	if !transit.IsStationSlug(id) {
		return id, nil
	}
	return s.repos.Transit.StationOfSlug(ctx, id)
}

// stopOfID is the stop place id names: the stop place of the register
// station whose page slug, register number or EVA number it is (as the
// station page resolves its id), read under the families the gate permitted
// the answer, else id itself. A slug no station has had, a number no
// register station of a permitted family has, or a station with no stop
// place, is transit.ErrNotFound.
func (s *Service) stopOfID(ctx context.Context, permitted []string, id string) (string, error) {
	no := id
	switch {
	case transit.IsStationSlug(id):
		var err error
		if no, err = s.repos.Transit.StationOfSlug(ctx, id); err != nil {
			return "", err
		}
	case !transit.IsStationNumber(id):
		return id, nil
	}
	rec, err := s.repos.Transit.StationRecord(ctx, no, permitted)
	if err != nil {
		return "", err
	}
	if rec.StopPlaceID == nil {
		return "", transit.ErrNotFound
	}
	return *rec.StopPlaceID, nil
}

// slugsOf reads the station page slug of each stop of stops, under the
// register families (transit.RegisterFamilies) the gate permitted the
// answer, as the site links a stop to its station's page: by id, with the
// family each was read from (one of them). No register family permitted
// reads none.
func (s *Service) slugsOf(ctx context.Context, permitted []string, stops []transit.SlugAsk) (map[string]transit.StationSlug, error) {
	register := slices.DeleteFunc(slices.Clone(permitted), func(f string) bool { return !slices.Contains(transit.RegisterFamilies, f) })
	if len(stops) == 0 || len(register) == 0 {
		return nil, nil
	}
	rows, err := s.repos.Transit.StationSlugs(ctx, stops, register)
	if err != nil {
		return nil, err
	}
	out := make(map[string]transit.StationSlug, len(rows))
	for _, r := range rows {
		out[r.ID] = r
	}
	return out, nil
}

// slugStation sets st's page slug from slugs, and its name where its own says
// only that it is a station (transit.StationSlug.NameOf), and returns the
// family to credit for them; "" when it has none.
func slugStation(st *transit.Station, slugs map[string]transit.StationSlug) string {
	sl, ok := slugs[st.ID]
	if !ok {
		return ""
	}
	v := sl.Slug
	st.Slug, st.Name = &v, sl.NameOf(st.Name)
	return sl.Family
}
