package features_test

import (
	"context"
	"errors"
	"slices"
	"testing"
	"time"

	"github.com/mavrovde/viafrei-api/internal/app/features"
	"github.com/mavrovde/viafrei-api/internal/domain/access"
	"github.com/mavrovde/viafrei-api/internal/domain/provenance"
	"github.com/mavrovde/viafrei-api/internal/domain/transit"
	"github.com/mavrovde/viafrei-api/internal/testkit/req"
)

// koeln is a register station: its page slug, current and from before a
// rename, its register number and its stop place.
func koeln() *trFake {
	stop := "1:de:05315:11201"
	return &trFake{
		fake:      &fake{reg: slugRegister},
		slugOwner: map[string]string{"koeln-hbf": "8000207", "koeln-hauptbahnhof": "8000207"},
		record:    transit.StationRecord{StationNo: "8000207", StopPlaceID: &stop, Family: "t1"},
		station:   transit.Station{ID: stop, Family: "t1"},
		slugRows:  []transit.StationSlug{{ID: stop, Slug: "koeln-hbf", Family: "db_stada"}},
	}
}

// slugRegister is trRegister with DB's two register families, the second
// consumer only.
var slugRegister = append(slices.Clone(trRegister),
	access.Terms{Family: "db_stada", Domain: "transit", UseClasses: all, Version: "v1"},
	access.Terms{Family: "delfi_static", Domain: "transit", UseClasses: []access.UseClass{"consumer"}, Version: "v1"})

var slugKey = key("commercial", []access.Scope{"transit"}, "t1", "a1", "db_stada", "delfi_static")

// A station whose timetable calls it only "Hauptbahnhof" is named as DB's
// register names it, in the search, at its board and among the stops around a
// place; the register is credited, and a key that may not read it is given the
// timetable's name.
func TestAStationCalledOnlyHauptbahnhofIsNamedByTheRegister(t *testing.T) {
	req.Covers(t, "FR-TRANSIT-001", "FR-TRANSIT-002")
	const stop = "1:de:05315:11201"
	plain := func() *trFake {
		f := koeln()
		f.station.Name = "Hauptbahnhof"
		f.stations = []transit.Station{f.station}
		f.stopBoards = []transit.StopBoard{{Stop: transit.NearStop{StopNear: transit.StopNear{Root: stop, Name: "Hauptbahnhof", Family: "t1"}}}}
		f.slugRows[0].Name = "Köln Hbf"
		return f
	}
	for want, k := range map[string]access.Record{"Köln Hbf": slugKey, "Hauptbahnhof": key("commercial", []access.Scope{"transit"}, "t1")} {
		ss, err := trService(plain()).Stations(context.Background(), k, transit.Query{Text: "köln", Limit: 5})
		if err != nil || len(ss.Items) != 1 || ss.Items[0].Name != want {
			t.Errorf("the search: %+v, %v; want %s", ss.Items, err, want)
		}
		b, err := trService(plain()).Departures(context.Background(), k, boardOf(stop))
		if err != nil || b.Station.Name != want {
			t.Errorf("the board: %q, %v; want %s", b.Station.Name, err, want)
		}
		bs, err := trService(plain()).StopBoards(context.Background(), k, transit.StopBoardsQuery{Limit: 5})
		if err != nil || bs.Items[0].Stop.Name != want {
			t.Errorf("the stops around: %+v, %v; want %s", bs.Items, err, want)
		}
		if credited := slices.ContainsFunc(b.Families, func(f provenance.Family) bool { return f.Source.Family == "db_stada" }); credited != (want == "Köln Hbf") {
			t.Errorf("%s: the register credited %t", want, credited)
		}
	}
}

func boardOf(id string) transit.DepartureQuery {
	return transit.DepartureQuery{StationID: id, From: now, Window: time.Hour, Limit: 5}
}

// TestABoardIsAskedByItsStationsSlug: a station's page slug, current or
// from before a rename, asks the board of its register station's stop
// place, and the board's station names its current slug; a slug no station
// has had, or one of a station with no stop place or the key may not read,
// is not found; a stop place id is never looked up as a slug.
func TestABoardIsAskedByItsStationsSlug(t *testing.T) {
	req.Covers(t, "FR-TRANSIT-002", "SEC-030")
	for _, slug := range []string{"koeln-hbf", "koeln-hauptbahnhof"} {
		f := koeln()
		b, err := trService(f).Departures(context.Background(), slugKey, boardOf(slug))
		if err != nil || f.gotRecordID != "8000207" || f.gotBoard.StationID != "1:de:05315:11201" {
			t.Fatalf("%s: %v, record %q, board of %q", slug, err, f.gotRecordID, f.gotBoard.StationID)
		}
		if b.Station.Slug == nil || *b.Station.Slug != "koeln-hbf" || !slices.Equal(f.gotSlugIDs, []string{"1:de:05315:11201"}) || !slices.Equal(f.gotSlugFams, []string{"db_stada"}) {
			t.Errorf("%s: slug %v, asked %v of %v", slug, b.Station.Slug, f.gotSlugIDs, f.gotSlugFams)
		}
	}
	if _, err := trService(koeln()).Departures(context.Background(), slugKey, boardOf("nirgendwo")); !errors.Is(err, transit.ErrNotFound) {
		t.Errorf("an unknown slug: %v", err)
	}
	f := koeln()
	f.record.StopPlaceID = nil
	if _, err := trService(f).Departures(context.Background(), slugKey, boardOf("koeln-hbf")); !errors.Is(err, transit.ErrNotFound) {
		t.Errorf("a station with no stop place: %v", err)
	}
	f = koeln()
	f.recErr = transit.ErrNotFound
	if _, err := trService(f).Departures(context.Background(), slugKey, boardOf("koeln-hbf")); !errors.Is(err, transit.ErrNotFound) {
		t.Errorf("a station of a family the key may not read: %v", err)
	}
	f = koeln()
	if _, err := trService(f).Departures(context.Background(), slugKey, boardOf("1:de:05315:11201")); err != nil || f.gotRecordID != "" {
		t.Errorf("a stop place id: %v, record %q", err, f.gotRecordID)
	}
}

// TestASlugIsReadUnderTheTransitFamiliesTheKeyMayRead: the register family
// is credited where it names the slug; one the key may not read names none
// and is not credited.
func TestASlugIsReadUnderTheTransitFamiliesTheKeyMayRead(t *testing.T) {
	b, err := trService(koeln()).Departures(context.Background(), slugKey, boardOf("1:de:05315:11201"))
	if err != nil || b.Station.Slug == nil || !slices.Contains(names(b.Families), "db_stada") {
		t.Errorf("the register family is credited: %v %v", err, names(b.Families))
	}
	f := koeln()
	f.slugRows[0].Family = "delfi_static"
	b, err = trService(f).Departures(context.Background(), slugKey, boardOf("1:de:05315:11201"))
	if err != nil || b.Station.Slug != nil || slices.Contains(names(b.Families), "delfi_static") {
		t.Errorf("a consumer-only register family: %v, slug %v, families %v", err, b.Station.Slug, names(b.Families))
	}
}

// TestFacilitiesAreAskedByTheStationsSlug: the lifts of a station asked by
// its page slug are its stop place's; the answer names the station by name
// alone, so no slug is read.
func TestFacilitiesAreAskedByTheStationsSlug(t *testing.T) {
	req.Covers(t, "FR-TRANSIT-003")
	f := koeln()
	a, err := trService(f).Facilities(context.Background(), slugKey, transit.FacilityQuery{StationID: "koeln-hauptbahnhof", Limit: 5})
	if err != nil || f.gotRecordID != "8000207" || f.gotSlugIDs != nil || len(a.Items) != 0 {
		t.Fatalf("%v, record %q, slugs asked %v", err, f.gotRecordID, f.gotSlugIDs)
	}
	if _, err := trService(koeln()).Facilities(context.Background(), slugKey, transit.FacilityQuery{StationID: "nirgendwo", Limit: 5}); !errors.Is(err, transit.ErrNotFound) {
		t.Errorf("an unknown slug: %v", err)
	}
}

// TestStationsAndStopBoardsNameTheirSlugs: the station search and the
// boards around a place name each register station's page slug, crediting
// the register family; a stop the register holds no station of has none.
func TestStationsAndStopBoardsNameTheirSlugs(t *testing.T) {
	req.Covers(t, "FR-TRANSIT-001")
	f := koeln()
	f.stations = []transit.Station{{ID: "1:de:05315:11201", Family: "t1"}, {ID: "1:de:05315:99", Family: "t1"}}
	a, err := trService(f).Stations(context.Background(), slugKey, transit.Query{Text: "koeln", Limit: 8})
	if err != nil || a.Items[0].Slug == nil || *a.Items[0].Slug != "koeln-hbf" || a.Items[1].Slug != nil || !slices.Equal(f.gotSlugIDs, []string{"1:de:05315:11201", "1:de:05315:99"}) {
		t.Fatalf("%v %+v, asked %v", err, a.Items, f.gotSlugIDs)
	}
	f = koeln()
	f.stopBoards = []transit.StopBoard{
		{Stop: transit.NearStop{StopNear: transit.StopNear{Root: "1:de:05315:11201", Family: "t1"}}},
		{Stop: transit.NearStop{StopNear: transit.StopNear{Root: "1:de:05315:99", Family: "t1"}}},
	}
	sb, err := trService(f).StopBoards(context.Background(), slugKey, transit.StopBoardsQuery{Limit: 5, PerStop: 2, From: now, Window: time.Hour})
	if err != nil || sb.Items[0].Slug == nil || *sb.Items[0].Slug != "koeln-hbf" || sb.Items[1].Slug != nil || !slices.Contains(names(sb.Families), "db_stada") {
		t.Fatalf("%v %+v", err, sb.Items)
	}
}

// TestASlugsFailedReadFailsTheAnswer: a failed read of the slugs, or of a
// slug's station, fails each answer that asks it, never an answer without
// them.
func TestASlugsFailedReadFailsTheAnswer(t *testing.T) {
	boom := errors.New("boom")
	slugs := map[string]func(*trFake) error{
		"board": func(f *trFake) error {
			_, err := trService(f).Departures(context.Background(), slugKey, boardOf("koeln-hbf"))
			return err
		},
		"stations": func(f *trFake) error {
			f.stations = []transit.Station{f.station}
			_, err := trService(f).Stations(context.Background(), slugKey, transit.Query{Text: "koeln", Limit: 8})
			return err
		},
		"stop boards": func(f *trFake) error {
			f.stopBoards = []transit.StopBoard{{Stop: transit.NearStop{StopNear: transit.StopNear{Root: f.station.ID, Family: "t1"}}}}
			_, err := trService(f).StopBoards(context.Background(), slugKey, transit.StopBoardsQuery{Limit: 5, PerStop: 2, From: now, Window: time.Hour})
			return err
		},
	}
	for name, call := range slugs {
		f := koeln()
		f.slugsErr = boom
		if err := call(f); !errors.Is(err, boom) {
			t.Errorf("%s, the slugs: %v", name, err)
		}
	}
	owners := map[string]func(*trFake) error{
		"board": slugs["board"],
		"facilities": func(f *trFake) error {
			_, err := trService(f).Facilities(context.Background(), slugKey, transit.FacilityQuery{StationID: "koeln-hbf", Limit: 5})
			return err
		},
		"page": func(f *trFake) error {
			_, err := trService(f).StationPage(context.Background(), pageKey, features.StationPageQuery{StationID: "koeln-hbf", Departures: 10})
			return err
		},
	}
	for name, call := range owners {
		f := koeln()
		f.slugOfErr = boom
		if err := call(f); !errors.Is(err, boom) {
			t.Errorf("%s, the slug's station: %v", name, err)
		}
	}
	f := koeln()
	f.recErr = boom
	if err := slugs["board"](f); !errors.Is(err, boom) {
		t.Errorf("the slug's record: %v", err)
	}
}

// TestAStationPageIsAskedByItsSlug: a station page's slug, current or from
// before a rename, answers its station's page; a slug no station has had,
// or one of a station the key may not read, is no page and never read as a
// stop.
func TestAStationPageIsAskedByItsSlug(t *testing.T) {
	req.Covers(t, "FR-TRANSIT-002")
	f := koeln()
	if _, err := trService(f).StationPage(context.Background(), pageKey, features.StationPageQuery{StationID: "koeln-hauptbahnhof", Departures: 10}); err != nil || f.gotRecordID != "8000207" {
		t.Fatalf("%v, record %q", err, f.gotRecordID)
	}
	if _, err := trService(koeln()).StationPage(context.Background(), pageKey, features.StationPageQuery{StationID: "nirgendwo", Departures: 10}); !errors.Is(err, transit.ErrNotFound) {
		t.Errorf("an unknown slug: %v", err)
	}
	f = koeln()
	f.recErr = transit.ErrNotFound
	if _, err := trService(f).StationPage(context.Background(), pageKey, features.StationPageQuery{StationID: "koeln-hbf", Departures: 10}); !errors.Is(err, transit.ErrNotFound) || f.gotBoard.StationID != "" {
		t.Errorf("a station the key may not read: %v, board of %q", err, f.gotBoard.StationID)
	}
}

// TestTheSlugOfAClosedStationIsGoneOnceItHasBeenClosedLongEnough: a slug
// whose station's record is not found is gone when the register closed the
// station longer than pages.gone_after ago, its last record up to then, and not found when no
// permitted family holds it closed; a station found, an unknown slug and an
// id that is no slug never ask, and a failed read surfaces.
func TestTheSlugOfAClosedStationIsGoneOnceItHasBeenClosedLongEnough(t *testing.T) {
	req.Covers(t, "FR-TRANSIT-002")
	const after = 14 * 24 * time.Hour
	page := func(f *trFake, id string) error {
		f.readAt, f.staleAfter = &now, time.Hour
		f.closedRec = f.record
		f.closedRec.LastReported = &now
		s := features.New(features.Repositories{Register: f, Transit: f},
			features.Settings{Language: "en", AlertsRead: 12, PageLiftLimit: 500, PageBoardLimit: 1000, GoneAfter: after}, func() time.Time { return now })
		_, err := s.StationPage(context.Background(), pageKey, features.StationPageQuery{StationID: id, Departures: 10})
		return err
	}
	ago := func(d time.Duration) *time.Time { t := now.Add(-d); return &t }
	for name, c := range map[string]struct {
		closed *time.Time
		want   error
	}{
		"longer":             {ago(after + time.Second), transit.ErrGone},
		"exactly as long":    {ago(after), nil},
		"a week":             {ago(7 * 24 * time.Hour), nil},
		"later than now":     {ago(-time.Hour), nil},
		"open, or not given": {nil, transit.ErrNotFound},
	} {
		f := koeln()
		f.recErr, f.closedAt = transit.ErrNotFound, c.closed
		if err := page(f, "koeln-hauptbahnhof"); !errors.Is(err, c.want) || !slices.Equal(f.closedAsked, []string{"8000207"}) || len(f.closedFams) == 0 {
			t.Errorf("%s: %v, want %v; asked %v of %v", name, err, c.want, f.closedAsked, f.closedFams)
		}
	}
	f := koeln()
	f.recErr, f.closedErr = transit.ErrNotFound, errStore
	if err := page(f, "koeln-hbf"); !errors.Is(err, errStore) {
		t.Errorf("a failed read: %v", err)
	}
	// Found, or naming no station: nothing more is read.
	f = koeln()
	f.closedAt = ago(2 * after)
	if err := page(f, "koeln-hbf"); err != nil || f.closedAsked != nil {
		t.Errorf("a station found: %v, asked %v", err, f.closedAsked)
	}
	if err := page(f, "nirgendwo"); !errors.Is(err, transit.ErrNotFound) || f.closedAsked != nil {
		t.Errorf("a slug nobody had: %v, asked %v", err, f.closedAsked)
	}
	f.recErr, f.stErr = transit.ErrNotFound, transit.ErrNotFound
	if err := page(f, "8000207"); !errors.Is(err, transit.ErrNotFound) || f.closedAsked != nil {
		t.Errorf("a number: %v, asked %v", err, f.closedAsked)
	}
}

// TestABoardAndFacilitiesAreAskedByARegisterOrEVANumber: DB's register
// number and an EVA number ask the board and the facilities of the register
// station's stop place, as the station page resolves them; a number no
// register station of a permitted family has, or a station with no stop
// place, is not found, and never read as a stop place id.
func TestABoardAndFacilitiesAreAskedByARegisterOrEVANumber(t *testing.T) {
	req.Covers(t, "FR-TRANSIT-002", "FR-TRANSIT-003")
	ops := map[string]func(*trFake, string) error{
		"departures": func(f *trFake, id string) error {
			_, err := trService(f).Departures(context.Background(), slugKey, boardOf(id))
			return err
		},
		"facilities": func(f *trFake, id string) error {
			_, err := trService(f).Facilities(context.Background(), slugKey, transit.FacilityQuery{StationID: id, Limit: 5})
			return err
		},
	}
	for name, call := range ops {
		for _, id := range []string{"1866", "8000207"} {
			f := koeln()
			if err := call(f, id); err != nil || f.gotRecordID != id || f.gotFamilies == nil {
				t.Errorf("%s %s: %v, record %q", name, id, err, f.gotRecordID)
			}
		}
		f := koeln()
		f.recErr = transit.ErrNotFound
		if err := call(f, "99999999"); !errors.Is(err, transit.ErrNotFound) || f.gotBoard.StationID != "" {
			t.Errorf("%s, an unknown number: %v, board of %q", name, err, f.gotBoard.StationID)
		}
		f = koeln()
		f.record.StopPlaceID = nil
		if err := call(f, "8000207"); !errors.Is(err, transit.ErrNotFound) {
			t.Errorf("%s, a station with no stop place: %v", name, err)
		}
	}
	if !transit.IsStationNumber("8000207") || transit.IsStationNumber("1:de:05315:11201") || transit.IsStationNumber("koeln-hbf") || transit.IsStationNumber("1234567890") {
		t.Error("the number's shape")
	}
}

// asOfOf is meta.asOf of the families as a timetable-only answer states
// them: every family a register (a day's threshold), the timetable loaded
// now and every other family a week ago.
func asOfOf(fams []provenance.Family) *time.Time {
	old := now.Add(-7 * 24 * time.Hour)
	fs := make([]provenance.Freshness, len(fams))
	for i, f := range fams {
		f.StaleAfter, f.DataAsOf, f.ReadAt = 24*time.Hour, &old, nil
		if f.Source.Family == "t1" {
			f.DataAsOf = &now
		}
		fs[i] = f.Assess(now)
	}
	return provenance.AsOf(fs)
}

// The register that links a station's page is credited, but labels the
// stations and boards it links: its load date never stands for the
// timetable's in meta.asOf (#305), on the station search, a board and the
// boards around a place.

func TestTheSlugsRegisterLeavesTheStationsAsOfAlone(t *testing.T) {
	req.Covers(t, "ENV-004")
	f := koeln()
	f.stations = []transit.Station{{ID: "1:de:05315:11201", Family: "t1"}}
	a, err := trService(f).Stations(context.Background(), slugKey, transit.Query{Text: "koeln", Limit: 8})
	if at := asOfOf(a.Families); err != nil || !slices.Contains(names(a.Families), "db_stada") || at == nil || !at.Equal(now) {
		t.Errorf("stations: %v, families %v, asOf %v", err, names(a.Families), at)
	}
}

func TestTheSlugsRegisterLeavesTheBoardsAsOfAlone(t *testing.T) {
	req.Covers(t, "ENV-004")
	b, err := trService(koeln()).Departures(context.Background(), slugKey, boardOf("koeln-hbf"))
	if at := asOfOf(b.Families); err != nil || !slices.Contains(names(b.Families), "db_stada") || at == nil || !at.Equal(now) {
		t.Errorf("board: %v, families %v, asOf %v", err, names(b.Families), at)
	}
}

func TestTheSlugsRegisterLeavesTheStopBoardsAsOfAlone(t *testing.T) {
	req.Covers(t, "ENV-004")
	f := koeln()
	f.stopBoards = []transit.StopBoard{{Stop: transit.NearStop{StopNear: transit.StopNear{Root: "1:de:05315:11201", Family: "t1"}}}}
	sb, err := trService(f).StopBoards(context.Background(), slugKey, transit.StopBoardsQuery{Limit: 5, PerStop: 2, From: now, Window: time.Hour})
	if at := asOfOf(sb.Families); err != nil || !slices.Contains(names(sb.Families), "db_stada") || at == nil || !at.Equal(now) {
		t.Errorf("stop boards: %v, families %v, asOf %v", err, names(sb.Families), at)
	}
}
