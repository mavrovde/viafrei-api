package features_test

import (
	"context"
	"errors"
	"fmt"
	"reflect"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/mavrovde/viafrei-api/internal/app/features"
	"github.com/mavrovde/viafrei-api/internal/domain/access"
	"github.com/mavrovde/viafrei-api/internal/domain/transit"
	"github.com/mavrovde/viafrei-api/internal/testkit/req"
)

// trRegister: two accessibility families, two transit families, one
// consumer only.
var trRegister = []access.Terms{
	{Family: "a1", Domain: "accessibility", UseClasses: all, Version: "v1"},
	{Family: "a2", Domain: "accessibility", UseClasses: all, Version: "v1"},
	{Family: "t1", Domain: "transit", UseClasses: all, Version: "v1"},
	{Family: "t2", Domain: "transit", UseClasses: []access.UseClass{"consumer"}, Version: "v1"},
}

type trFake struct {
	*fake
	// mu guards the recordings: the station page reads its parts on goroutines of their own (LCP 3)
	mu sync.Mutex
	// colourErr fails LineColours; colourReads counts its reads.
	colourErr   error
	colourReads int
	stations    []transit.Station
	more        bool
	readErr     error
	gotQuery    transit.Query
	gotFamilies []string
	stopBoards  []transit.StopBoard
	platforms   []transit.PlatformRow
	platErr     error
	gotEvas     []string
	stopErr     error
	gotStops    transit.StopBoardsQuery
	gotStopFams []string
	station     transit.Station
	stErr       error
	calls       []transit.Departure
	depErr      error
	gotBoard    transit.DepartureQuery
	facilities  []transit.Facility
	facErr      error
	gotFacFams  []string
	gotFacIDs   []string
	missing     []string
	reach       transit.Reach
	reachErr    error
	record      transit.StationRecord
	recErr      error
	link        *transit.StopLink
	linkErr     error
	slugOwner   map[string]string
	slugOfErr   error
	slugRows    []transit.StationSlug
	slugsErr    error
	gotSlugIDs  []string
	gotSlugFams []string
	gotSlugAsks []transit.SlugAsk
	gotRecordID string
	alertRows   []transit.StationAlertRow
	alertErr    error
	gotAlerts   transit.StationAlertsQuery
	surveyRows  []transit.SurveyRow
	surveyErr   error
	gotDHIDs    []string
	gotSurFams  []string
	// closedAt is when ClosedStation says the station closed, closedRec
	// its last record.
	closedRec   transit.StationRecord
	closedAt    *time.Time
	closedErr   error
	closedAsked []string
	closedFams  []string
}

func (f *trFake) StationRecord(_ context.Context, id string, _ []string) (transit.StationRecord, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.gotRecordID = id
	return f.record, f.recErr
}

func (f *trFake) StationOfSlug(_ context.Context, slug string) (string, error) {
	if f.slugOfErr != nil {
		return "", f.slugOfErr
	}
	if no, ok := f.slugOwner[slug]; ok {
		return no, nil
	}
	return "", transit.ErrNotFound
}

func (f *trFake) ClosedStation(_ context.Context, no string, fams []string) (transit.StationRecord, *time.Time, error) {
	f.closedAsked = append(f.closedAsked, no)
	f.closedFams = fams
	return f.closedRec, f.closedAt, f.closedErr
}

func (f *trFake) StationSlugs(_ context.Context, stops []transit.SlugAsk, fams []string) ([]transit.StationSlug, error) {
	ids := make([]string, len(stops))
	for i, st := range stops {
		ids[i] = st.ID
	}
	f.gotSlugIDs, f.gotSlugFams, f.gotSlugAsks = ids, fams, stops
	var out []transit.StationSlug
	for _, r := range f.slugRows {
		if slices.Contains(ids, r.ID) && slices.Contains(fams, r.Family) {
			out = append(out, r)
		}
	}
	return out, f.slugsErr
}

func (f *trFake) StopStation(context.Context, string, []string) (*transit.StopLink, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.link, f.linkErr
}

func (f *trFake) StationAlerts(_ context.Context, q transit.StationAlertsQuery, _ []string) ([]transit.StationAlertRow, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.gotAlerts = q
	return f.alertRows, f.alertErr
}

func (f *trFake) StopSurveys(_ context.Context, dhids, fams []string) ([]transit.SurveyRow, error) {
	f.gotDHIDs, f.gotSurFams = dhids, fams
	return f.surveyRows, f.surveyErr
}

// LineColours colours every departure it is given red on white.
func (f *trFake) LineColours(_ context.Context, boards ...[]transit.Departure) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.colourReads++
	red, white := "#FF0000", "#FFFFFF"
	for _, b := range boards {
		for i := range b {
			b[i].LineColor, b[i].LineTextColor = &red, &white
		}
	}
	return f.colourErr
}

func (f *trFake) TimetableReach(context.Context) (transit.Reach, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.reach, f.reachErr
}

func (f *trFake) Facilities(_ context.Context, _ string, fams []string, _ time.Time) ([]transit.Facility, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.gotFacFams = fams
	return f.facilities, f.facErr
}

// StopFacilities answers each stop its station and facilities, a stop of
// missing none.
func (f *trFake) StopFacilities(_ context.Context, ids, stations, permitted []string, _ time.Time) ([]*transit.StopFacilities, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.gotFamilies, f.gotFacFams, f.gotFacIDs = stations, permitted, ids
	out := make([]*transit.StopFacilities, len(ids))
	for i, id := range ids {
		if !slices.Contains(f.missing, id) {
			out[i] = &transit.StopFacilities{Station: f.station, Facilities: f.facilities}
		}
	}
	return out, f.facErr
}

func (f *trFake) Station(_ context.Context, id string, fams []string) (transit.Station, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.gotFamilies = fams
	return f.station, f.stErr
}

func (f *trFake) Platforms(_ context.Context, evas, _ []string) ([]transit.PlatformRow, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.gotEvas = evas
	return f.platforms, f.platErr
}

func (f *trFake) StopBoards(_ context.Context, q transit.StopBoardsQuery, fams []string) ([]transit.StopBoard, error) {
	f.gotStops, f.gotStopFams = q, fams
	return f.stopBoards, f.stopErr
}

func (f *trFake) Departures(_ context.Context, q transit.DepartureQuery, _ []string) ([]transit.Departure, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.gotBoard = q
	return f.calls, f.depErr
}

func (f *trFake) Stations(_ context.Context, q transit.Query, fams []string) ([]transit.Station, bool, error) {
	f.gotQuery, f.gotFamilies = q, fams
	return f.stations, f.more, f.readErr
}

func trService(f *trFake) *features.Service {
	if f.fake == nil {
		f.fake = &fake{}
	}
	if f.reg == nil {
		f.reg = trRegister
	}
	return features.New(features.Repositories{Register: f, Transit: f},
		features.Settings{Language: "en", AlertsRead: 12, PageLiftLimit: 500, PageBoardLimit: 1000}, func() time.Time { return now })
}

func TestStationsAreGatedAndAttributed(t *testing.T) {
	req.Covers(t, "FR-TRANSIT-001", "SEC-030")
	f := &trFake{stations: []transit.Station{{ID: "a", Family: "t1"}, {ID: "b", Family: "t1"}}, more: true}
	q := transit.Query{Text: "koeln", Limit: 8}
	a, err := trService(f).Stations(context.Background(), key("commercial", []access.Scope{"transit"}, "t1", "t2"), q)
	if err != nil {
		t.Fatal(err)
	}
	if f.gotQuery != q || !slices.Equal(f.gotFamilies, []string{"t1"}) {
		t.Errorf("asked %+v of %v", f.gotQuery, f.gotFamilies)
	}
	if !a.Partial || !a.HasMore || len(a.Items) != 2 || !a.At.Equal(now) || !slices.Equal(names(a.Families), []string{"t1"}) {
		t.Errorf("answer %+v", a)
	}
	f = &trFake{}
	a, err = trService(f).Stations(context.Background(), key("consumer", []access.Scope{"transit"}, "t1", "t2"), q)
	if err != nil || a.Partial || len(a.Items) != 0 || !slices.Equal(names(a.Families), []string{"t1", "t2"}) {
		t.Errorf("an empty answer names the consulted families: %+v %v", a, err)
	}
}

func TestANameSeveralStationsAnswerCreditsTheirPlacement(t *testing.T) {
	req.Covers(t, "FR-TRANSIT-001")
	p, g := "p1", "g1"
	two := []transit.Station{{ID: "a", Family: "t1", PlacedBy: &p}, {ID: "b", Family: "t1"}}
	consumer := key("commercial", []access.Scope{"transit"}, "t1")
	for _, c := range []struct {
		name     string
		stations []transit.Station
		q        transit.Query
		want     []string
	}{
		{"a name two stations answer", two, transit.Query{Text: "nam", Limit: 5}, []string{"p1", "t1"}},
		{"a name one station answers", two[:1], transit.Query{Text: "nam", Limit: 5}, []string{"t1"}},
		{"a position", two, transit.Query{Limit: 5}, []string{"t1"}},
		// One station found in the town the text names: its district
		// placed it there.
		{"one station in the town", []transit.Station{{ID: "a", Family: "t1", PlacedBy: &p, InTown: true}}, transit.Query{Text: "town nam", Limit: 5}, []string{"p1", "t1"}},
		// A town a Gemeinde of the gazetteer named: the gazetteer is credited.
		{"a town the gazetteer named", []transit.Station{{ID: "a", Family: "t1", PlacedBy: &p, InTown: true, TownBy: &g}}, transit.Query{Text: "town nam", Limit: 5}, []string{"g1", "p1", "t1"}},
	} {
		a, err := trService(&trFake{stations: c.stations}).Stations(context.Background(), consumer, c.q)
		if err != nil || !slices.Equal(names(a.Families), c.want) {
			t.Errorf("%s: %v %v", c.name, names(a.Families), err)
		}
	}
}

func TestStationsRefusals(t *testing.T) {
	req.Covers(t, "SEC-030", "SEC-033")
	full := key("commercial", []access.Scope{"transit"}, "t1")
	for name, c := range map[string]struct {
		f    *trFake
		k    access.Record
		want error
	}{
		"register":   {&trFake{fake: &fake{regErr: errStore}}, full, errStore},
		"none":       {&trFake{}, key("commercial", []access.Scope{"transit"}, "t2"), access.ErrNonePermitted},
		"read":       {&trFake{readErr: errStore}, full, errStore},
		"post-check": {&trFake{stations: []transit.Station{{Family: "t2"}}}, full, features.ErrGateViolation},
		"provenance": {&trFake{fake: &fake{provErr: errStore}}, full, errStore},
	} {
		if _, err := trService(c.f).Stations(context.Background(), c.k, transit.Query{}); !errors.Is(err, c.want) {
			t.Errorf("%s: %v, want %v", name, err, c.want)
		}
	}
}

func TestDeparturesAreTheBoardGatedAndAttributed(t *testing.T) {
	req.Covers(t, "FR-TRANSIT-002", "SEC-030")
	at := now.Add(time.Minute)
	f := &trFake{station: transit.Station{ID: "1:s", Family: "t1"}, reach: transit.Reach{Until: &at}, calls: []transit.Departure{
		{JourneyID: "a", PlannedAt: at, Mode: "bus", RouteType: 3, Family: "t1", Families: []string{"t1"}},
		{JourneyID: "b", PlannedAt: at.Add(time.Minute), Mode: "bus", RouteType: 3, Family: "t1", Families: []string{"t1"}},
		{JourneyID: "c", StopPointID: "p2", PlannedAt: at, Mode: "tram", RouteType: 0, Family: "t1", Families: []string{"t1"}},
	}}
	q := transit.DepartureQuery{StationID: "1:s", From: now, Window: time.Hour, Modes: []transit.Mode{"bus"}, Limit: 1}
	b, err := trService(f).Departures(context.Background(), key("commercial", []access.Scope{"transit"}, "t1", "t2"), q)
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(f.gotFamilies, []string{"t1"}) || f.gotBoard.StationID != "1:s" {
		t.Errorf("asked %+v of %v", f.gotBoard, f.gotFamilies)
	}
	if b.Station.ID != "1:s" || len(b.Items) != 1 || b.Items[0].JourneyID != "a" || !b.HasMore || !b.Partial || b.Matched != 2 ||
		b.MatchedAll != 3 || b.Dropped[0] != 1 || !b.At.Equal(now) || b.Reach.Until != &at || !slices.Equal(names(b.Families), []string{"t1"}) {
		t.Errorf("board %+v", b)
	}
	// The answered rows carry their lines' colours, read once.
	if d := b.Items[0]; f.colourReads != 1 || d.LineColor == nil || *d.LineColor != "#FF0000" || d.LineTextColor == nil || *d.LineTextColor != "#FFFFFF" {
		t.Errorf("colours %d: %+v", f.colourReads, d)
	}
}

// A board answers the Trip Updates' family whatever domain the register
// files it under (its calls carry that family beside the timetable's), still
// under the licence gate.
func TestABoardAnswersTheTripUpdatesFamily(t *testing.T) {
	req.Covers(t, "FR-TRANSIT-002")
	at := now.Add(time.Minute)
	f := &trFake{station: transit.Station{ID: "1:s", Family: "t1", StopIDs: []string{"1:s", "1:s:1"}}, calls: []transit.Departure{
		{JourneyID: "a", StopPointID: "1:s:1", PlannedAt: at, Mode: "bus", RouteType: 3, Family: "t1", Families: []string{"t1", transit.TripUpdatesFamily},
			Live: true, Source: ptr(transit.TripUpdatesFamily)},
		{JourneyID: "b", StopPointID: "1:s:1", PlannedAt: at.Add(time.Minute), Mode: "bus", RouteType: 3, Family: "t1", Families: []string{"t1", transit.TripUpdatesFamily},
			Live: true, Source: ptr(transit.TripUpdatesFamily)},
	}}
	svc := trService(f)
	f.reg = append(slices.Clone(trRegister), access.Terms{Family: transit.TripUpdatesFamily, Domain: "roads", UseClasses: all, Version: "v1"})
	b, err := svc.Departures(context.Background(), key("commercial", []access.Scope{"transit"}, "t1", transit.TripUpdatesFamily),
		transit.DepartureQuery{StationID: "1:s", From: now, Window: time.Hour, Limit: 5})
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(f.gotFamilies, []string{"t1", transit.TripUpdatesFamily}) || len(b.Items) != 2 {
		t.Errorf("asked %+v of %v: %+v", f.gotBoard, f.gotFamilies, b)
	}
	// The realtime source is live in meta.asOf, the timetable is not (#305).
	for _, fam := range b.Families {
		if fam.AnsweredLive != (fam.Source.Family == transit.TripUpdatesFamily) {
			t.Errorf("family %s answeredLive %v", fam.Source.Family, fam.AnsweredLive)
		}
	}
	// Filed under transit, it is answered once.
	f.reg = append(slices.Clone(trRegister), access.Terms{Family: transit.TripUpdatesFamily, Domain: "transit", UseClasses: all, Version: "v1"})
	if _, err := svc.Departures(context.Background(), key("commercial", []access.Scope{"transit"}, "t1", transit.TripUpdatesFamily),
		transit.DepartureQuery{StationID: "1:s", From: now, Window: time.Hour, Limit: 5}); err != nil || !slices.Equal(f.gotFamilies, []string{"t1", transit.TripUpdatesFamily}) {
		t.Errorf("filed under transit: %v %v", f.gotFamilies, err)
	}
}

func TestDeparturesRefusals(t *testing.T) {
	req.Covers(t, "SEC-030", "SEC-033")
	full := key("commercial", []access.Scope{"transit"}, "t1")
	st := transit.Station{ID: "1:s", Family: "t1"}
	for name, c := range map[string]struct {
		f    *trFake
		k    access.Record
		want error
	}{
		"register":   {&trFake{fake: &fake{regErr: errStore}}, full, errStore},
		"none":       {&trFake{}, key("commercial", []access.Scope{"transit"}, "t2"), access.ErrNonePermitted},
		"station":    {&trFake{stErr: transit.ErrNotFound}, full, transit.ErrNotFound},
		"read":       {&trFake{station: st, depErr: errStore}, full, errStore},
		"reach":      {&trFake{station: st, reachErr: errStore}, full, errStore},
		"colours":    {&trFake{station: st, colourErr: errStore}, full, errStore},
		"post-check": {&trFake{station: st, calls: []transit.Departure{{Families: []string{"t2"}}}}, full, features.ErrGateViolation},
		"provenance": {&trFake{fake: &fake{provErr: errStore}, station: st}, full, errStore},
	} {
		if _, err := trService(c.f).Departures(context.Background(), c.k, transit.DepartureQuery{Limit: 5}); !errors.Is(err, c.want) {
			t.Errorf("%s: %v, want %v", name, err, c.want)
		}
	}
}

// The boards are told when the key may not read the Trip Updates, so their
// first departures are not read to be refused; where none are registered,
// nobody's right to them is missing.
func TestStopBoardsKnowAKeyWithoutTheTripUpdates(t *testing.T) {
	timetable := access.Terms{Family: "t1", Domain: "transit", UseClasses: all, Version: "v1"}
	updates := access.Terms{Family: transit.TripUpdatesFamily, Domain: "roads", UseClasses: all, Version: "v1"}
	for name, c := range map[string]struct {
		reg     []access.Terms
		sources []string
		want    bool
	}{
		"it may":          {[]access.Terms{timetable, updates}, []string{"t1", transit.TripUpdatesFamily}, false},
		"it may not":      {[]access.Terms{timetable, updates}, []string{"t1"}, true},
		"none registered": {[]access.Terms{timetable}, []string{"t1"}, false},
	} {
		f := &trFake{fake: &fake{reg: c.reg}}
		if _, err := trService(f).StopBoards(context.Background(), key("commercial", []access.Scope{"transit"}, c.sources...), transit.StopBoardsQuery{Limit: 8, PerStop: 4}); err != nil || f.gotStops.NoTripUpdates != c.want {
			t.Errorf("%s: the boards are asked with NoTripUpdates %v, want %v (%v)", name, f.gotStops.NoTripUpdates, c.want, err)
		}
	}
}

// The stops around a position are read of the board's families, gated on
// every stop's family and every departure's, and credited.
func TestStopBoardsAreGatedAndAttributed(t *testing.T) {
	req.Covers(t, "FR-TRANSIT-002", "SEC-030")
	f := &trFake{stopBoards: []transit.StopBoard{{Stop: transit.NearStop{StopNear: transit.StopNear{Root: "1:a", Family: "t1"}},
		Board: transit.BoardAnswer{Rows: []transit.Departure{{Families: []string{"t1"}}, {Live: true, Family: "t1", Families: []string{"t1"}}}}}}}
	q := transit.StopBoardsQuery{RadiusM: 5000, Limit: 8, PerStop: 4}
	a, err := trService(f).StopBoards(context.Background(), key("commercial", []access.Scope{"transit"}, "t1", "t2"), q)
	if err != nil || f.gotStops.Limit != 8 || !slices.Equal(f.gotStopFams, []string{"t1"}) || len(a.Items) != 1 || !a.Partial ||
		!a.At.Equal(now) || !slices.Equal(names(a.Families), []string{"t1"}) || !a.Families[0].AnsweredLive {
		t.Errorf("%+v %v of %v: %v", a, f.gotStops, f.gotStopFams, err)
	}
	// Every board's rows carry their lines' colours, in one read.
	if d := a.Items[0].Board.Rows[1]; f.colourReads != 1 || d.LineColor == nil || *d.LineColor != "#FF0000" {
		t.Errorf("colours %d: %+v", f.colourReads, d)
	}
	full := key("commercial", []access.Scope{"transit"}, "t1")
	for name, c := range map[string]struct {
		f    *trFake
		k    access.Record
		want error
	}{
		"register":   {&trFake{fake: &fake{regErr: errStore}}, full, errStore},
		"none":       {&trFake{}, key("commercial", []access.Scope{"transit"}, "t2"), access.ErrNonePermitted},
		"read":       {&trFake{stopErr: errStore}, full, errStore},
		"colours":    {&trFake{colourErr: errStore}, full, errStore},
		"post-check": {&trFake{stopBoards: []transit.StopBoard{{Stop: transit.NearStop{StopNear: transit.StopNear{Family: "t2"}}}}}, full, features.ErrGateViolation},
		"provenance": {&trFake{fake: &fake{provErr: errStore}}, full, errStore},
		"alerts":     {&trFake{alertErr: errStore, stopBoards: []transit.StopBoard{{Stop: transit.NearStop{StopNear: transit.StopNear{Family: "t1", StopIDs: []string{"s1"}}}}}}, full, errStore},
	} {
		if _, err := trService(c.f).StopBoards(context.Background(), c.k, q); !errors.Is(err, c.want) {
			t.Errorf("%s: %v, want %v", name, err, c.want)
		}
	}
}

func TestStopBoardsCreditMergedStopsWithoutDepartures(t *testing.T) {
	stops := transit.PickStops([]transit.StopNear{
		{Root: "1:a", Name: "Stop", Family: "t1", Modes: []string{"bus"}, Lines: []string{"1"}, Metres: 10},
		{Root: "2:b", Name: "Stop", Family: "t2", Modes: []string{"bus"}, Lines: []string{"2"}, Metres: 20},
	}, transit.StopsRadiusM, 1)
	if len(stops) != 1 {
		t.Fatalf("stops: %+v", stops)
	}
	board := transit.StopBoard{Stop: stops[0], Lines: transit.StopLines(stops[0], nil)}
	f := &trFake{stopBoards: []transit.StopBoard{board}}
	q := transit.StopBoardsQuery{Limit: 1}
	a, err := trService(f).StopBoards(context.Background(), key("consumer", []access.Scope{"transit"}, "t1", "t2"), q)
	if err != nil {
		t.Fatal(err)
	}
	if len(a.Items) != 1 || len(a.Items[0].Board.Rows) != 0 || len(a.Items[0].Lines) != 2 ||
		a.Items[0].Lines[1].Line != "2" || !slices.Equal(names(a.Families), []string{"t1", "t2"}) {
		t.Fatalf("merged board and credits: %+v", a)
	}
	for _, family := range a.Families {
		if family.Labels {
			t.Errorf("contributing family %s marked as label", family.Source.Family)
		}
	}
	if _, err := trService(f).StopBoards(context.Background(), key("commercial", []access.Scope{"transit"}, "t1"), q); !errors.Is(err, features.ErrGateViolation) {
		t.Errorf("disallowed merged family: %v", err)
	}

	stops = transit.PickStops([]transit.StopNear{
		{Root: "1:a", Name: "Stop", Family: "t1", Modes: []string{"bus"}, Metres: 10},
		{Root: "2:b", Name: "Stop", Family: "delfi_static", Modes: []string{"bus"}, Lines: []string{"2"}, Metres: 20},
	}, transit.StopsRadiusM, 1)
	f = &trFake{
		fake:       &fake{reg: append(slices.Clone(trRegister), access.Terms{Family: "delfi_static", Domain: "transit", UseClasses: all, Version: "v1"})},
		stopBoards: []transit.StopBoard{{Stop: stops[0]}},
		slugRows:   []transit.StationSlug{{ID: "1:a", Slug: "stop", Family: "delfi_static"}},
	}
	a, err = trService(f).StopBoards(context.Background(), key("consumer", []access.Scope{"transit"}, "t1", "delfi_static"), q)
	if err != nil {
		t.Fatal(err)
	}
	if a.Items[0].Slug == nil || !slices.Equal(names(a.Families), []string{"delfi_static", "t1"}) || a.Families[0].Labels {
		t.Errorf("merged family also naming slug: %+v", a)
	}
}

// Each stop is told the alerts naming one of its own stops, then those
// naming one of its lines where the alert is placed in its Kreis (as the
// platform's stations card matches them), read once for every stop's ids,
// lines and Kreise at transit.alerts_read; their families are credited and
// the messages matching before the limit counted, each once.
func TestStopBoardsListTheAlertsEachStopIsTold(t *testing.T) {
	req.Covers(t, "FR-TRANSIT-002")
	stop := func(root string, ids, lines []string) transit.StopBoard {
		return transit.StopBoard{Stop: transit.NearStop{StopNear: transit.StopNear{Root: root, Family: "t1", StopIDs: ids, Lines: lines}}}
	}
	f := &trFake{stopBoards: []transit.StopBoard{
		stop("1:a", []string{"de:05315:2", "de:05315:1"}, []string{"5", "RE9"}),
		stop("1:b", []string{"x3", "de:05315:1"}, nil),
		stop("1:c", []string{"de:05334:9"}, []string{"RE9", "S1"}),
		stop("1:d", nil, nil)},
		alertRows: []transit.StationAlertRow{
			{ID: "a1", MessageKey: "a1", Header: "Umleitung", StopIDs: []string{"de:05315:2"}, Lines: []string{"5", "7"}, Kreise: []string{"09162"}, CarriedBy: []string{"t2"}, Family: "t2", Messages: 5},
			{ID: "a2", MessageKey: "a2", Header: "Aufzug", StopIDs: []string{"de:05315:1"}, CarriedBy: []string{"t2"}, Family: "t2", Messages: 5},
			// Names no stop: the RE9 in Köln's Kreis is a's, not c's.
			{ID: "a3", MessageKey: "a3", Header: "RE9 fällt aus", Lines: []string{"RE9"}, Kreise: []string{"05315"}, CarriedBy: []string{"t2", "t1"}, Family: "t2", Messages: 5},
			// S1 in another Kreis than c's: no stop is told it.
			{ID: "a4", MessageKey: "a4", Header: "S1 anderswo", Lines: []string{"S1"}, Kreise: []string{"14612"}, CarriedBy: []string{"t2"}, Family: "t2", Messages: 5},
		}}
	a, err := trService(f).StopBoards(context.Background(), key("consumer", []access.Scope{"transit"}, "t1", "t2"), transit.StopBoardsQuery{Limit: 8})
	if err != nil {
		t.Fatal(err)
	}
	if q := f.gotAlerts; !slices.Equal(q.IDs, []string{"de:05315:1", "de:05315:2", "de:05334:9", "x3"}) || !slices.Equal(q.Lines, []string{"5", "RE9", "S1"}) ||
		!slices.Equal(q.Kreis, []string{"05315", "05334"}) || q.Limit != 12 || !q.Now.Equal(now) {
		t.Errorf("asked %+v", q)
	}
	// Each stop is counted by its own lines within its own Kreis: a's 5 and
	// RE9 in 05315, c's RE9 and S1 in 05334; never the crossings a union of
	// lines and Kreise holds (S1 in 05315, 5 in 05334).
	if want := []transit.KreisLine{{Kreis: "05315", Line: "5"}, {Kreis: "05315", Line: "RE9"}, {Kreis: "05334", Line: "RE9"}, {Kreis: "05334", Line: "S1"}}; !slices.Equal(f.gotAlerts.Told, want) {
		t.Errorf("told %v", f.gotAlerts.Told)
	}
	heads := func(as []transit.StationAlert) (out []string) {
		for _, x := range as {
			out = append(out, fmt.Sprintf("%s:%s:%v:%s", x.Header, strings.Join(x.Lines, ","), x.AtStation, strings.Join(x.CarriedBy, ",")))
		}
		return out
	}
	// A stop-named alert keeps the stop's lines it names, whatever its Kreise.
	if got := heads(a.Items[0].Alerts); !slices.Equal(got, []string{"Umleitung:5:true:t2", "Aufzug::true:t2", "RE9 fällt aus:RE9:false:t1,t2"}) {
		t.Errorf("a: %v", got)
	}
	if got := heads(a.Items[1].Alerts); !slices.Equal(got, []string{"Aufzug::true:t2"}) {
		t.Errorf("b: %v", got)
	}
	if a.Items[2].Alerts == nil || len(a.Items[2].Alerts) != 0 || a.Items[3].Alerts == nil || len(a.Items[3].Alerts) != 0 {
		t.Errorf("c, d: %v %v", a.Items[2].Alerts, a.Items[3].Alerts)
	}
	if !slices.Equal(names(a.Families), []string{"t1", "t2"}) {
		t.Errorf("credits %v", names(a.Families))
	}
	// The total is the statement's count over the stops' own rules.
	if a.AlertsTotal != 5 {
		t.Errorf("total %d", a.AlertsTotal)
	}
	// No stop id: nothing asked.
	g := &trFake{stopBoards: []transit.StopBoard{stop("1:d", nil, nil)}, alertErr: errStore}
	if a, err := trService(g).StopBoards(context.Background(), key("commercial", []access.Scope{"transit"}, "t1"), transit.StopBoardsQuery{Limit: 8}); err != nil || a.Items[0].Alerts != nil || a.AlertsTotal != 0 {
		t.Errorf("no ids: %+v %v", a, err)
	}
	// No row: none told, none counted.
	h := &trFake{stopBoards: []transit.StopBoard{stop("1:a", []string{"de:05315:1"}, nil)}}
	if a, err := trService(h).StopBoards(context.Background(), key("commercial", []access.Scope{"transit"}, "t1"), transit.StopBoardsQuery{Limit: 8}); err != nil || a.AlertsTotal != 0 || len(a.Items[0].Alerts) != 0 {
		t.Errorf("no rows: %+v %v", a, err)
	}
}

// The facilities of a list of stops are one read, each stop's answer the one
// Facilities gives it; a stop no station answers for has none.
func TestStopFacilitiesAnswerEachStopAsFacilitiesDoes(t *testing.T) {
	req.Covers(t, "FR-TRANSIT-003", "SEC-030")
	f := &trFake{station: transit.Station{ID: "1:s", Family: "t1"}, missing: []string{"1:none"}, facilities: []transit.Facility{
		{ID: "x", State: "active", Family: "a1"}, {ID: "y", State: "inactive", Family: "a1", Listing: "a2"},
	}}
	k := key("commercial", []access.Scope{"transit"}, "t1", "t2", "a1", "a2")
	want, err := trService(f).Facilities(context.Background(), k, transit.FacilityQuery{StationID: "1:s", Limit: 1})
	if err != nil {
		t.Fatal(err)
	}
	got, err := trService(f).StopFacilities(context.Background(), k, []string{"1:none", "1:s"}, 1)
	if err != nil || len(got) != 2 || got[0] != nil || got[1] == nil || !reflect.DeepEqual(*got[1], want) ||
		!slices.Equal(f.gotFacIDs, []string{"1:none", "1:s"}) || !slices.Equal(f.gotFacFams, []string{"a1", "a2"}) {
		t.Errorf("%+v, %v; want none and %+v", got, err, want)
	}
	full := key("commercial", []access.Scope{"transit"}, "t1", "a1")
	st := transit.Station{ID: "1:s", Family: "t1"}
	for name, c := range map[string]struct {
		f    *trFake
		k    access.Record
		want error
	}{
		"register":   {&trFake{fake: &fake{regErr: errStore}}, full, errStore},
		"no access":  {&trFake{}, key("commercial", []access.Scope{"transit"}, "t1"), access.ErrNonePermitted},
		"read":       {&trFake{station: st, facErr: errStore}, full, errStore},
		"post-check": {&trFake{station: st, facilities: []transit.Facility{{Family: "t2"}}}, full, features.ErrGateViolation},
	} {
		if _, err := trService(c.f).StopFacilities(context.Background(), c.k, []string{"1:s"}, 5); !errors.Is(err, c.want) {
			t.Errorf("%s: %v, want %v", name, err, c.want)
		}
	}
}

func TestFacilitiesAreListedGatedAndAttributed(t *testing.T) {
	req.Covers(t, "FR-TRANSIT-003", "SEC-030")
	f := &trFake{station: transit.Station{ID: "1:s", Family: "t1"}, facilities: []transit.Facility{
		{ID: "x", State: "active", Family: "a1"}, {ID: "y", State: "inactive", Family: "a1", Listing: "a2"},
	}}
	a, err := trService(f).Facilities(context.Background(), key("commercial", []access.Scope{"transit"}, "t1", "t2", "a1", "a2"), transit.FacilityQuery{StationID: "1:s", Limit: 1})
	if err != nil {
		t.Fatal(err)
	}
	// the unit's listing family is credited beside its state's
	if !slices.Equal(f.gotFacFams, []string{"a1", "a2"}) || len(a.Items) != 1 || a.Items[0].ID != "y" || !a.HasMore || !a.Partial ||
		a.Active != 1 || a.Inactive != 1 || !slices.Equal(names(a.Families), []string{"a1", "a2", "t1"}) {
		t.Errorf("answer %+v", a)
	}
	// A DB station's platforms are DB's inventory's, credited, with its
	// newest publication.
	at := now.Add(-time.Hour)
	pf := &trFake{station: transit.Station{ID: "1:s", Family: "t1", EVANumbers: []string{"8000001"}}, platforms: []transit.PlatformRow{
		{ElementID: "q1", StopPlaceID: "x", Family: "a2", UpdatedAt: &at}, {ElementID: "q2", StopPlaceID: "x", Family: "a2"}}}
	a, err = trService(pf).Facilities(context.Background(), key("commercial", []access.Scope{"transit"}, "t1", "a1", "a2"), transit.FacilityQuery{StationID: "1:s", Limit: 1})
	if err != nil || !slices.Equal(pf.gotEvas, []string{"8000001"}) || len(a.Platforms) != 1 || len(a.Platforms[0].Platforms) != 2 ||
		a.PlatformsAt != &at || !slices.Equal(names(a.Families), []string{"a2", "t1"}) {
		t.Errorf("platforms %+v: %v", a, err)
	}
	full := key("commercial", []access.Scope{"transit"}, "t1", "a1")
	st := transit.Station{ID: "1:s", Family: "t1"}
	for name, c := range map[string]struct {
		f    *trFake
		k    access.Record
		want error
	}{
		"register":   {&trFake{fake: &fake{regErr: errStore}}, full, errStore},
		"no transit": {&trFake{}, key("commercial", []access.Scope{"transit"}, "a1"), access.ErrNonePermitted},
		"no access":  {&trFake{}, key("commercial", []access.Scope{"transit"}, "t1"), access.ErrNonePermitted},
		"station":    {&trFake{stErr: transit.ErrNotFound}, full, transit.ErrNotFound},
		"read":       {&trFake{station: st, facErr: errStore}, full, errStore},
		"post-check": {&trFake{station: st, facilities: []transit.Facility{{Family: "t2"}}}, full, features.ErrGateViolation},
		"provenance": {&trFake{fake: &fake{provErr: errStore}, station: st}, full, errStore},
		"platforms":  {&trFake{station: transit.Station{ID: "1:s", Family: "t1", EVANumbers: []string{"8000001"}}, platErr: errStore}, full, errStore},
	} {
		if _, err := trService(c.f).Facilities(context.Background(), c.k, transit.FacilityQuery{Limit: 5}); !errors.Is(err, c.want) {
			t.Errorf("%s: %v, want %v", name, err, c.want)
		}
	}
}

// A railway station is named as DB's register names it where the key may
// read the register, which is then credited; else, and off railway, the
// stop's name stands.
func TestARailwayStationIsNamedAsTheRegisterNamesIt(t *testing.T) {
	req.Covers(t, "FR-TRANSIT-001")
	reg, other, nm := "t1", "t2", "Frankfurt (Main) Hbf"
	k := key("commercial", []access.Scope{"transit"}, "t1")
	for _, c := range []struct {
		name    string
		by      *string
		railway bool
		want    string
	}{
		{"railway", &reg, true, nm},
		{"register not readable", &other, true, "Frankfurt Hbf"},
		{"no register family", nil, true, "Frankfurt Hbf"},
		{"not railway", &reg, false, "Frankfurt Hbf"},
	} {
		f := &trFake{stations: []transit.Station{{ID: "a", Name: "Frankfurt Hbf", Family: "t1", RegisterName: &nm, RegisterBy: c.by}}}
		a, err := trService(f).Stations(context.Background(), k, transit.Query{Railway: c.railway, Limit: 5})
		if err != nil || a.Items[0].Name != c.want {
			t.Errorf("%s: %v %v", c.name, a.Items, err)
		}
	}
}

// A DB station's board places its rows on the station's track register and
// counts the step-free tracks, crediting the accessibility families read; a
// key without them still answers the board, unplaced.
func TestDeparturesArePlacedOnTheTrackRegister(t *testing.T) {
	req.Covers(t, "FR-TRANSIT-002")
	at := now.Add(time.Minute)
	f := &trFake{station: transit.Station{ID: "1:s", Family: "t1", EVANumbers: []string{"8000001"}}, calls: []transit.Departure{
		{JourneyID: "a", PlannedAt: at, Mode: "rail", RouteType: 106, Platform: ptr("1"), Family: "t1", Families: []string{"t1"}},
		{JourneyID: "b", PlannedAt: at.Add(time.Minute), Mode: "rail", RouteType: 106, Platform: ptr("85"), Family: "t1", Families: []string{"t1"}},
	}, platforms: []transit.PlatformRow{{ElementID: "q1", StopPlaceID: "x", PlateCode: ptr("1"), HasAssessment: true, StepFree: ptr("true"), Family: "a2"}}}
	q := transit.DepartureQuery{StationID: "1:s", From: now, Window: time.Hour, Limit: 5, Filter: transit.BoardFilter{Platform: "b85"}}
	b, err := trService(f).Departures(context.Background(), key("commercial", []access.Scope{"transit"}, "t1", "a1", "a2"), q)
	if err != nil {
		t.Fatal(err)
	}
	if len(b.Items) != 1 || b.Items[0].JourneyID != "b" || b.Choices.Total != 2 || len(b.Choices.Places) != 2 ||
		b.Choices.Places[0].Kind != transit.PlaceTrack || b.Choices.StepFree == nil || !slices.Contains(names(b.Families), "a2") {
		t.Errorf("board %+v", b)
	}
	if !slices.Equal(f.gotEvas, []string{"8000001"}) {
		t.Errorf("evas %v", f.gotEvas)
	}
	f.gotEvas = nil
	b, err = trService(f).Departures(context.Background(), key("commercial", []access.Scope{"transit"}, "t1"), q)
	if err != nil || f.gotEvas != nil || b.Choices.StepFree != nil || slices.Contains(names(b.Families), "a2") {
		t.Errorf("without accessibility %+v: %v", b, err)
	}
	f.platErr = errors.New("down")
	if _, err := trService(f).Departures(context.Background(), key("commercial", []access.Scope{"transit"}, "t1", "a2"), q); err == nil {
		t.Error("platform read error swallowed")
	}
	// a board asking no choices and no filter a place decides reads no
	// placement and credits none; each such filter, or the choices, reads it
	f.platErr = nil
	full := key("commercial", []access.Scope{"transit"}, "t1", "a1", "a2")
	for _, c := range []struct {
		q    transit.DepartureQuery
		read bool
	}{
		{transit.DepartureQuery{}, false}, {transit.DepartureQuery{Filter: transit.BoardFilter{To: "x", Line: "re5"}}, false},
		{transit.DepartureQuery{Choices: true}, true}, {transit.DepartureQuery{Filter: transit.BoardFilter{Travel: "sev"}}, true},
		{transit.DepartureQuery{Filter: transit.BoardFilter{Platform: "1"}}, true}, {transit.DepartureQuery{Filter: transit.BoardFilter{Issues: true}}, true},
		{transit.DepartureQuery{Filter: transit.BoardFilter{StepFree: true}}, true},
	} {
		f.gotEvas = nil
		c.q.StationID, c.q.From, c.q.Window, c.q.Limit = "1:s", now, time.Hour, 5
		b, err := trService(f).Departures(context.Background(), full, c.q)
		if err != nil || (f.gotEvas != nil) != c.read || slices.Contains(names(b.Families), "a2") != c.read {
			t.Errorf("%+v: read %v credited %v, want %v (%v)", c.q, f.gotEvas != nil, names(b.Families), c.read, err)
		}
	}
	// a stop that is no DB station (no EVA number) has no placement to read
	f.gotEvas, f.station.EVANumbers = nil, nil
	b, err = trService(f).Departures(context.Background(), full, transit.DepartureQuery{StationID: "1:s", From: now, Window: time.Hour, Limit: 5, Choices: true})
	if err != nil || f.gotEvas != nil || b.Choices.StepFree != nil {
		t.Errorf("no DB station %+v: %v", b.Choices, err)
	}
	// the lifts read for the step-free tracks are credited; their read's
	// failure fails the board
	f.station.EVANumbers = []string{"8000001"}
	f.facilities = []transit.Facility{{ID: "l1", Family: "a1"}}
	if b, err = trService(f).Departures(context.Background(), full, transit.DepartureQuery{StationID: "1:s", From: now, Window: time.Hour, Limit: 5, Choices: true}); err != nil || !slices.Contains(names(b.Families), "a1") {
		t.Errorf("lifts not credited %v: %v", names(b.Families), err)
	}
	f.facErr = errStore
	if _, err = trService(f).Departures(context.Background(), full, transit.DepartureQuery{StationID: "1:s", From: now, Window: time.Hour, Limit: 5, Choices: true}); !errors.Is(err, errStore) {
		t.Errorf("lift read error %v", err)
	}
}

// Asked, each stop carries the step-free survey that speaks for it, read
// once for every stop's DHIDs of the survey families the gate permits; the
// surveys shown are credited, a refused survey family makes the answer
// partial, and a key the gate permits no survey family of gets none.
func TestStopBoardsCarryTheirSurvey(t *testing.T) {
	req.Covers(t, "FR-TRANSIT-002", "SEC-030")
	reg := append(slices.Clone(trRegister),
		access.Terms{Family: "bfrk_spnv", Domain: "accessibility", UseClasses: all, Version: "v1", Rows: []string{access.RowsStopSurvey}},
		access.Terms{Family: "vbb_haltestellenzugaenge", Domain: "accessibility", UseClasses: all, Version: "v1", Rows: []string{access.RowsStopSurvey}})
	stop := func(root string, ids ...string) transit.StopBoard {
		return transit.StopBoard{Stop: transit.NearStop{StopNear: transit.StopNear{Root: root, Family: "t1", StopIDs: ids}, Roots: []string{root}}}
	}
	boards := func() []transit.StopBoard {
		return []transit.StopBoard{stop("1:de:11000:900100001", "de:11000:900100001:1"), stop("1:de:11000:900003201")}
	}
	f := &trFake{fake: &fake{reg: reg}, stopBoards: boards(), surveyRows: []transit.SurveyRow{{Family: "vbb_haltestellenzugaenge", DHID: "de:11000:900100001", Lifts: 3}}}
	q := transit.StopBoardsQuery{Limit: 8, Survey: true}
	a, err := trService(f).StopBoards(context.Background(), key("consumer", []access.Scope{"transit"}, "t1", "t2", "bfrk_spnv", "vbb_haltestellenzugaenge"), q)
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(f.gotDHIDs, []string{"de:11000:900003201", "de:11000:900100001", "de:11000:900100001:1"}) ||
		!slices.Equal(f.gotSurFams, []string{"bfrk_spnv", "vbb_haltestellenzugaenge"}) {
		t.Errorf("asked %v of %v", f.gotDHIDs, f.gotSurFams)
	}
	if s := a.Items[0].Survey; s == nil || s.Source != "vbb_haltestellenzugaenge" || s.Lifts != 3 || a.Items[1].Survey != nil {
		t.Errorf("surveys %+v %+v", a.Items[0].Survey, a.Items[1].Survey)
	}
	if !slices.Equal(names(a.Families), []string{"t1", "vbb_haltestellenzugaenge"}) || a.Partial {
		t.Errorf("credits %v partial %v", names(a.Families), a.Partial)
	}
	// A key that may not read vbb: bfrk is read, the answer is partial.
	f = &trFake{fake: &fake{reg: reg}, stopBoards: boards()}
	a, err = trService(f).StopBoards(context.Background(), key("consumer", []access.Scope{"transit"}, "t1", "t2", "bfrk_spnv"), q)
	if err != nil || !slices.Equal(f.gotSurFams, []string{"bfrk_spnv"}) || !a.Partial || a.Items[0].Survey != nil {
		t.Errorf("refused survey: %v %+v %v", f.gotSurFams, a, err)
	}
	// No survey family permitted, or none asked: no read, no survey.
	for name, c := range map[string]struct {
		k access.Record
		q transit.StopBoardsQuery
	}{
		"none permitted": {key("consumer", []access.Scope{"transit"}, "t1", "t2"), q},
		"not asked":      {key("consumer", []access.Scope{"transit"}, "t1", "t2", "bfrk_spnv"), transit.StopBoardsQuery{Limit: 8}},
	} {
		f = &trFake{fake: &fake{reg: reg}, stopBoards: boards(), surveyErr: errStore}
		if a, err := trService(f).StopBoards(context.Background(), c.k, c.q); err != nil || f.gotDHIDs != nil || a.Items[0].Survey != nil || a.Partial {
			t.Errorf("%s: %+v %v", name, a, err)
		}
	}
	// No stop: nothing asked.
	f = &trFake{fake: &fake{reg: reg}, surveyErr: errStore}
	if _, err := trService(f).StopBoards(context.Background(), key("consumer", []access.Scope{"transit"}, "t1", "bfrk_spnv"), q); err != nil || f.gotDHIDs != nil {
		t.Errorf("no stop: %v %v", f.gotDHIDs, err)
	}
	// A failed read fails the answer.
	f = &trFake{fake: &fake{reg: reg}, stopBoards: boards(), surveyErr: errStore}
	if _, err := trService(f).StopBoards(context.Background(), key("consumer", []access.Scope{"transit"}, "t1", "bfrk_spnv"), q); !errors.Is(err, errStore) {
		t.Errorf("failed read: %v", err)
	}
}

// A long-distance train the timetable gives a number alone has its kind from
// the railway's boards, credited to them, and the category filter keeps it; a
// key that may not read the boards is told none, and a failed read is one.
func TestALongDistanceTrainHasItsKind(t *testing.T) {
	req.Covers(t, "FR-TRANSIT-002")
	fam := transit.TrainBoardFamily()
	at := now.Add(time.Minute)
	f := &trFake{station: transit.Station{ID: "1:s", Family: "t1"}, fake: &fake{}}
	b := &boards{kinds: []transit.NamedTrain{{Number: "377", Category: "ICE", PlannedAt: at.Add(-time.Hour)}}}
	svc := func() *features.Service {
		f.calls = []transit.Departure{
			{JourneyID: "a", PlannedAt: at, Mode: "rail", RouteType: 101, Line: ptr("12"), TrainNumber: ptr("000377"), Family: "t1", Families: []string{"t1"}},
			{JourneyID: "b", PlannedAt: at, Mode: "rail", RouteType: 102, Line: ptr("43"), TrainNumber: ptr("000999"), Family: "t1", Families: []string{"t1"}},
		}
		f.reg = append(slices.Clone(trRegister), access.Terms{Family: fam, Domain: "transit", UseClasses: all, Version: "v1"})
		return features.New(features.Repositories{Register: f, Transit: f, TrainBoards: b}, features.Settings{Language: "en"}, func() time.Time { return now })
	}
	q := transit.DepartureQuery{StationID: "1:s", From: now, Window: time.Hour, Categories: []string{"ICE"}, Limit: 5}
	got, err := svc().Departures(context.Background(), key("commercial", []access.Scope{"transit"}, "t1", fam), q)
	if err != nil || len(got.Items) != 1 || got.Items[0].Category == nil || *got.Items[0].Category != "ICE" || !slices.Contains(names(got.Families), fam) {
		t.Errorf("with the boards: %+v %v", got, err)
	}
	if !slices.Equal(b.gotNumbers, []string{"377", "999"}) {
		t.Errorf("asked %v", b.gotNumbers)
	}
	q.Categories = nil
	if got, err = svc().Departures(context.Background(), key("commercial", []access.Scope{"transit"}, "t1"), q); err != nil || len(got.Items) != 2 || got.Items[0].Category != nil {
		t.Errorf("without the boards: %+v %v", got, err)
	}
	k := svc()
	f.stopBoards = []transit.StopBoard{{Stop: transit.NearStop{StopNear: transit.StopNear{Root: "1:a", Family: "t1"}}, Board: transit.BoardAnswer{Rows: f.calls}}}
	stops, err := k.StopBoards(context.Background(), key("commercial", []access.Scope{"transit"}, "t1", fam), transit.StopBoardsQuery{Limit: 8, PerStop: 4})
	if err != nil || stops.Items[0].Board.Rows[0].Category == nil || !slices.Contains(names(stops.Families), fam) {
		t.Errorf("the stops around: %+v %v", stops, err)
	}
	b.kindsErr = errStore
	if _, err = svc().Departures(context.Background(), key("commercial", []access.Scope{"transit"}, "t1", fam), q); !errors.Is(err, errStore) {
		t.Errorf("a failed read: %v", err)
	}
	k = svc()
	f.stopBoards[0].Board.Rows = f.calls
	if _, err = k.StopBoards(context.Background(), key("commercial", []access.Scope{"transit"}, "t1", fam), transit.StopBoardsQuery{Limit: 8, PerStop: 4}); !errors.Is(err, errStore) {
		t.Errorf("a failed read of the stops around: %v", err)
	}
}
