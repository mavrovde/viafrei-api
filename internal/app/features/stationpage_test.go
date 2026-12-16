package features_test

import (
	"context"
	"errors"
	"slices"
	"testing"
	"time"

	"github.com/mavrovde/viafrei-api/internal/app/features"
	"github.com/mavrovde/viafrei-api/internal/domain/access"
	"github.com/mavrovde/viafrei-api/internal/domain/geo"
	"github.com/mavrovde/viafrei-api/internal/domain/transit"
)

func pageFake() *trFake {
	sp, ags, line, gleis := "1:de:1:1", "01001000", "RE1", "Gleis 1"
	until := now.Add(time.Hour)
	return &trFake{
		record:  transit.StationRecord{StationNo: "1", Name: "Nord", StopPlaceID: &sp, Municipality: &ags, SeenAt: now.Add(-time.Hour), Family: "t1", Flags: []string{"wifi"}},
		station: transit.Station{ID: sp, Family: "t1", StopIDs: []string{sp, "1:de:1:1:a"}, EVANumbers: []string{"8000001"}},
		calls: []transit.Departure{
			{JourneyID: "a", PlannedAt: now.Add(time.Minute), RouteType: 106, Line: &line, Family: "t1", Families: []string{"t1"}},
			{JourneyID: "b", PlannedAt: now.Add(2 * time.Minute), RouteType: 106, Line: &line, Family: "t1", Families: []string{"t1"}},
		},
		facilities: []transit.Facility{{ID: "e1", Kind: "elevator", Position: &gleis, State: "active", Family: "a1", Listing: "a1"}},
		platforms:  []transit.PlatformRow{{ElementID: "q1", StopPlaceID: "x", PlateCode: ptr("1"), HasAssessment: true, StepFree: ptr("true"), Family: "a2"}},
		alertRows: []transit.StationAlertRow{{ID: "s:1", MessageKey: "s:1", Header: "Bauarbeiten", Until: &until, Lines: []string{"RE1"},
			StopIDs: []string{"de:1:1"}, CarriedBy: []string{"t1"}, Family: "t1"}},
	}
}

var pageKey = key("commercial", []access.Scope{"transit"}, "t1", "a1", "a2")

func TestStationPageBuildsEverySectionAsToday(t *testing.T) {
	f := pageFake()
	p, err := trService(f).StationPage(context.Background(), pageKey, features.StationPageQuery{StationID: "8000001", Departures: 1})
	if err != nil {
		t.Fatal(err)
	}
	for _, id := range features.PageSections {
		if _, ok := p.Sections[id]; !ok {
			t.Errorf("section %s missing", id)
		}
	}
	if len(p.Departures) != 1 || p.Ampel.Lamp != "yellow" || len(p.Alerts) != 1 || !p.Alerts[0].AtStation || len(p.Lifts) != 1 ||
		len(p.Platforms) != 1 || len(p.StepFree) != 1 || p.StepFree[0].Lift != "ok" || len(p.Blocked) != 0 {
		t.Fatalf("%+v", p)
	}
	if !slices.Equal(f.gotAlerts.IDs, []string{"de:1:1", "de:1:1:a"}) || !slices.Equal(f.gotAlerts.Lines, []string{"RE1"}) || !slices.Equal(f.gotAlerts.Kreis, []string{"01001"}) {
		t.Errorf("asked %+v", f.gotAlerts)
	}
	src := func(id string) []string { return p.Sections[id].Sources }
	if !slices.Equal(src("lifts"), []string{"a1"}) || !slices.Equal(src("platforms"), []string{"a2"}) || !slices.Equal(src("step_free_now"), []string{"a2", "a1"}) ||
		!slices.Equal(src("parking_charging"), []string{"t1"}) || !slices.Equal(src("service_alerts"), []string{"t1"}) || p.Sections["departures"].At == nil {
		t.Errorf("sources %+v", p.Sections)
	}
	if !slices.Equal(names(p.Meta.Families), []string{"a1", "a2", "t1"}) {
		t.Errorf("credits %v", names(p.Meta.Families))
	}
}

// A section whose read has nothing is present and empty: a station with no
// stop place, a key that may not read accessibility, no flags.
func TestStationPageKeepsEmptySections(t *testing.T) {
	f := pageFake()
	f.record.StopPlaceID, f.record.Flags, f.record.SeenAt = nil, nil, now.Add(time.Hour)
	p, err := trService(f).StationPage(context.Background(), pageKey, features.StationPageQuery{StationID: "1", Departures: 10})
	if err != nil || p.Sections["departures"].At != nil || p.Sections["rail_ampel"].At != nil || len(p.Departures) != 0 || p.Ampel.Lamp != "yellow" ||
		len(p.Sections["parking_charging"].Sources) != 0 || p.Sections["lifts"].At != nil || len(f.gotAlerts.IDs) != 0 || !p.Sections["header"].At.Equal(now) {
		t.Errorf("no stop place %+v: %v", p, err)
	}
	f = pageFake()
	f.platforms = nil
	f.facilities = nil
	p, err = trService(f).StationPage(context.Background(), key("commercial", []access.Scope{"transit"}, "t1"), features.StationPageQuery{StationID: "1", Departures: 10})
	if err != nil || len(p.Lifts) != 0 || p.Sections["step_free_now"].At != nil || len(p.Departures) != 2 {
		t.Errorf("no accessibility %+v: %v", p, err)
	}
	p, err = trService(f).StationPage(context.Background(), pageKey, features.StationPageQuery{StationID: "1", Departures: 10})
	if err != nil || p.Sections["lifts"].At != nil || p.Sections["platforms"].At != nil || !slices.Equal(p.Sections["step_free_now"].Sources, []string{"t1"}) {
		t.Errorf("no units %+v: %v", p.Sections, err)
	}
	// No stop and no line to ask about: no alert read.
	f = pageFake()
	f.station.StopIDs, f.calls = nil, nil
	f.alertErr = errStore
	if _, err := trService(f).StationPage(context.Background(), pageKey, features.StationPageQuery{StationID: "1", Departures: 10}); err != nil {
		t.Errorf("nothing to ask: %v", err)
	}
}

func TestStationPageFailsAsItsReads(t *testing.T) {
	errFake := func(set func(*trFake)) *trFake { f := pageFake(); set(f); return f }
	for name, c := range map[string]struct {
		f    *trFake
		k    access.Record
		want error
	}{
		"register":   {errFake(func(f *trFake) { f.fake = &fake{regErr: errStore} }), pageKey, errStore},
		"no transit": {pageFake(), key("commercial", []access.Scope{"transit"}, "a1"), access.ErrNonePermitted},
		"unknown":    {errFake(func(f *trFake) { f.recErr, f.stErr = transit.ErrNotFound, transit.ErrNotFound }), pageKey, transit.ErrNotFound},
		"stop board": {errFake(func(f *trFake) { f.recErr, f.depErr = transit.ErrNotFound, errStore }), pageKey, errStore},
		"stop link":  {errFake(func(f *trFake) { f.recErr, f.linkErr = transit.ErrNotFound, errStore }), pageKey, errStore},
		"record":     {errFake(func(f *trFake) { f.recErr = errStore }), pageKey, errStore},
		"board":      {errFake(func(f *trFake) { f.depErr = errStore }), pageKey, errStore},
		"facilities": {errFake(func(f *trFake) { f.facErr = errStore }), pageKey, errStore},
		"alerts":     {errFake(func(f *trFake) { f.alertErr = errStore }), pageKey, errStore},
		"post-check": {errFake(func(f *trFake) { f.alertRows[0].CarriedBy = []string{"t2"} }), pageKey, features.ErrGateViolation},
		"credits":    {errFake(func(f *trFake) { f.fake, f.record.StopPlaceID = &fake{provErr: errStore}, nil }), pageKey, errStore},
	} {
		// a stop place id: "<source>:<stop id>", never digits alone (a register number)
		if _, err := trService(c.f).StationPage(context.Background(), c.k, features.StationPageQuery{StationID: "1:sp-1", Departures: 10}); !errors.Is(err, c.want) {
			t.Errorf("%s: %v, want %v", name, err, c.want)
		}
	}
	// A station the board does not know is a page without a board.
	f := pageFake()
	f.stErr = transit.ErrNotFound
	if p, err := trService(f).StationPage(context.Background(), pageKey, features.StationPageQuery{StationID: "1", Departures: 10}); err != nil || p.Sections["departures"].At != nil {
		t.Errorf("no board %+v: %v", p, err)
	}
}

// A stop DB's register does not hold is paged from its own board: its
// name, point, district and family, its departures, lifts and alerts, and
// its page under the station page that lists it, read once each.
func TestStationPageOfAStopTheRegisterDoesNotHold(t *testing.T) {
	f := pageFake()
	code := "01001"
	f.recErr = transit.ErrNotFound
	f.station.Name, f.station.Location, f.station.RegionCode = "Markt", geo.Point{Lat: 53.5, Lon: 10}, &code
	f.link = &transit.StopLink{Slug: "nord", Key: "de-1-1"}
	p, err := trService(f).StationPage(context.Background(), pageKey, features.StationPageQuery{StationID: "1:de:1:1", Departures: 10})
	if err != nil {
		t.Fatal(err)
	}
	r := p.Record
	if !p.Stop || p.Link != f.link || r.Name != "Markt" || *r.At != f.station.Location || *r.StopPlaceID != "1:de:1:1" || r.Family != "t1" ||
		!r.SeenAt.Equal(now) || r.StationNo != "" || len(p.Departures) != 2 || len(p.Lifts) != 1 || len(p.Alerts) != 1 ||
		!slices.Equal(f.gotAlerts.Kreis, []string{"01001"}) || f.gotBoard.StationID != "1:de:1:1" {
		t.Fatalf("%+v", p)
	}
	f.link = nil
	if p, err := trService(f).StationPage(context.Background(), pageKey, features.StationPageQuery{StationID: "1:de:1:1", Departures: 10}); err != nil || !p.Stop || p.Link != nil {
		t.Errorf("no station lists it %+v: %v", p, err)
	}
}

// DB's board speaks for the trains it lists on the page, where the key
// reads DB Timetables: the timetable's train it is takes DB's figure, a
// train only DB lists is added, and DB is credited on the departures.
func TestStationPageReadsDBsBoard(t *testing.T) {
	eva, re, s3 := "8000001", "RE1", "S 3"
	late := now.Add(4 * time.Minute)
	db := &transit.TrainBoard{EVA: eva, FetchedAt: now.Add(-10 * time.Second), Departures: []transit.TrainDeparture{
		{PlannedAt: now.Add(time.Minute), ChangedAt: &late, Line: &re},
		{PlannedAt: now.Add(10 * time.Minute), Line: &s3, Cancelled: true},
	}}
	svc := func(f *trFake, b *boards) *features.Service {
		if f.fake == nil {
			f.fake = &fake{}
		}
		f.reg = append(slices.Clone(trRegister), access.Terms{Family: transit.TrainBoardFamily, Domain: "transit", UseClasses: all, Version: "v1"})
		return features.New(features.Repositories{Register: f, Transit: f, TrainBoards: b}, features.Settings{Language: "en", PageLiftLimit: 500, PageBoardLimit: 1000}, func() time.Time { return now })
	}
	k := key("commercial", []access.Scope{"transit"}, "t1", "a1", "a2", transit.TrainBoardFamily)
	f := pageFake()
	f.record.EVANo = &eva
	p, err := svc(f, &boards{board: db}).StationPage(context.Background(), k, features.StationPageQuery{StationID: eva, Departures: 10})
	if err != nil {
		t.Fatal(err)
	}
	if len(p.Departures) != 3 || p.Departures[0].Family != transit.TrainBoardFamily || *p.Departures[0].DelayMin != 3 || p.Departures[1].Family != "t1" ||
		!p.Departures[2].Cancelled || !slices.Contains(p.Sections["departures"].Sources, transit.TrainBoardFamily) || p.Ampel.Trips != 3 {
		t.Errorf("%+v %+v", p.Departures, p.Sections["departures"])
	}
	// A station with no stop place is read by DB's board alone.
	f = pageFake()
	f.record.EVANo, f.record.StopPlaceID = &eva, nil
	p, err = svc(f, &boards{board: db}).StationPage(context.Background(), k, features.StationPageQuery{StationID: eva, Departures: 10})
	if err != nil || len(p.Departures) != 2 || p.Sections["departures"].At == nil || p.Ampel.Trips != 2 {
		t.Errorf("DB alone %+v %+v: %v", p.Departures, p.Sections["departures"], err)
	}
	// A key that may not read DB Timetables is not answered from it.
	f = pageFake()
	f.record.EVANo = &eva
	p, err = svc(f, &boards{board: db}).StationPage(context.Background(), pageKey, features.StationPageQuery{StationID: eva, Departures: 10})
	if err != nil || len(p.Departures) != 2 || slices.Contains(p.Sections["departures"].Sources, transit.TrainBoardFamily) {
		t.Errorf("not permitted %+v: %v", p.Departures, err)
	}
	f = pageFake()
	f.record.EVANo = &eva
	if _, err := svc(f, &boards{err: errStore}).StationPage(context.Background(), k, features.StationPageQuery{StationID: eva, Departures: 10}); !errors.Is(err, errStore) {
		t.Errorf("board read: %v", err)
	}
}

// TestAnOSMDecidedStationPageCreditsTheMatch: the header of a station whose
// page exists only because of the OpenStreetMap match credits the match's
// family beside the register's, and the answer credits it; a key that may
// not read the match is refused as for any family it may not read.
func TestAnOSMDecidedStationPageCreditsTheMatch(t *testing.T) {
	f := pageFake()
	f.record.OSMDecided = true
	f.fake = &fake{}
	f.reg = append(slices.Clone(trRegister), access.Terms{Family: transit.OSMStationsFamily, Domain: "transit", UseClasses: all, Version: "v1"})
	k := key("commercial", []access.Scope{"transit"}, "t1", "a1", "a2", transit.OSMStationsFamily)
	p, err := trService(f).StationPage(context.Background(), k, features.StationPageQuery{StationID: "8000001", Departures: 1})
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(p.Sections["header"].Sources, []string{"t1", transit.OSMStationsFamily}) || !slices.Contains(names(p.Meta.Families), transit.OSMStationsFamily) {
		t.Errorf("header %v credits %v", p.Sections["header"].Sources, names(p.Meta.Families))
	}
	f.record.OSMDecided = false
	if p, err = trService(f).StationPage(context.Background(), k, features.StationPageQuery{StationID: "8000001", Departures: 1}); err != nil ||
		!slices.Equal(p.Sections["header"].Sources, []string{"t1"}) || slices.Contains(names(p.Meta.Families), transit.OSMStationsFamily) {
		t.Errorf("a register station: %v %v %v", p.Sections["header"].Sources, names(p.Meta.Families), err)
	}
}

// A station of the timetable's register is credited to the zHV that keys
// it, in its header and flags, as the site's station page credits it,
// while its departures keep the timetable's credit and the post-check
// stays on the family it was read from (a key not permitted the zHV
// reads the page, while a section contributing the zHV itself is refused
// it); a stop the register does not hold keeps its board's.
func TestATimetableStationPageCreditsTheZHV(t *testing.T) {
	f := pageFake()
	f.record.Family, f.station.Family = transit.TimetableFamily, transit.TimetableFamily
	for i := range f.calls {
		f.calls[i].Family, f.calls[i].Families = transit.TimetableFamily, []string{transit.TimetableFamily}
	}
	f.alertRows = nil
	f.fake = &fake{}
	f.reg = append(slices.Clone(trRegister), access.Terms{Family: transit.TimetableFamily, Domain: "transit", UseClasses: all, Version: "v1"})
	k := key("commercial", []access.Scope{"transit"}, transit.TimetableFamily, "a1", "a2")
	p, err := trService(f).StationPage(context.Background(), k, features.StationPageQuery{StationID: "8000001", Departures: 1})
	if err != nil {
		t.Fatal(err)
	}
	src := func(id string) []string { return p.Sections[id].Sources }
	if !slices.Equal(src("header"), []string{transit.ZHVFamily}) || !slices.Equal(src("parking_charging"), []string{transit.ZHVFamily}) ||
		slices.Contains(src("departures"), transit.ZHVFamily) || !slices.Contains(src("departures"), transit.TimetableFamily) {
		t.Errorf("sources %+v", p.Sections)
	}
	if got := names(p.Meta.Families); !slices.Contains(got, transit.ZHVFamily) || !slices.Contains(got, transit.TimetableFamily) {
		t.Errorf("credits %v", got)
	}
	// only the record's own slots are read as the timetable: a section that
	// itself contributes the zHV is refused for a key not permitted it
	f.facilities[0].Family, f.facilities[0].Listing = transit.ZHVFamily, ""
	if _, err := trService(f).StationPage(context.Background(), k, features.StationPageQuery{StationID: "8000001", Departures: 1}); !errors.Is(err, access.ErrForbiddenItem) {
		t.Errorf("a zHV lift: %v", err)
	}
	f.facilities[0].Family, f.facilities[0].Listing = "a1", "a1"
	f.recErr = transit.ErrNotFound
	if p, err = trService(f).StationPage(context.Background(), k, features.StationPageQuery{StationID: "1:de:1:1", Departures: 1}); err != nil ||
		!slices.Equal(p.Sections["header"].Sources, []string{transit.TimetableFamily}) || slices.Contains(names(p.Meta.Families), transit.ZHVFamily) {
		t.Errorf("a stop: %v %v %v", p.Sections["header"].Sources, names(p.Meta.Families), err)
	}
}

// The page's lamp reads as many departures as transit.page_board_limit
// says, and its lifts list at most transit.page_lift_limit units.
func TestStationPageReadsItsConfiguredBounds(t *testing.T) {
	f := pageFake()
	f.facilities = append(f.facilities, transit.Facility{ID: "e2", Kind: "elevator", State: "active", Family: "a1", Listing: "a1"})
	f.fake = &fake{}
	f.reg = trRegister
	s := features.New(features.Repositories{Register: f, Transit: f},
		features.Settings{Language: "en", AlertsRead: 12, PageLiftLimit: 1, PageBoardLimit: 7}, func() time.Time { return now })
	p, err := s.StationPage(context.Background(), pageKey, features.StationPageQuery{StationID: "8000001"})
	if err != nil {
		t.Fatal(err)
	}
	if f.gotBoard.Limit != 7 {
		t.Errorf("the lamp's board read %d departures, want 7", f.gotBoard.Limit)
	}
	if len(p.Lifts) != 1 {
		t.Errorf("%d lift units listed, want 1: %+v", len(p.Lifts), p.Lifts)
	}
}
