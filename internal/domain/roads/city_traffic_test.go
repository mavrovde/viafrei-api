package roads_test

import (
	"slices"
	"testing"
	"time"

	"github.com/mavrovde/viafrei-api/internal/domain/geo"
	"github.com/mavrovde/viafrei-api/internal/domain/roads"
	"github.com/mavrovde/viafrei-api/internal/domain/rules"
	"github.com/mavrovde/viafrei-api/internal/testkit/req"
)

// cityNow is a Wednesday, 07:40 in Berlin.
var cityNow = time.Date(2026, 12, 23, 6, 40, 0, 0, time.UTC)

var citySet = roads.CityTrafficSettings{StateMaxAge: 30 * time.Minute, CountMaxAge: 45 * time.Minute, HistoryDays: 28, MinDays: 5, ProfileMonths: 24}

func inHamburg(at time.Time) string { return rules.DayKindOf(at, "02") }

func TestALevelIsReadFromTheStoredWord(t *testing.T) {
	req.Covers(t, "FR-ROAD-001")
	for stored, want := range map[string]string{"freeFlow": roads.LevelFree, "heavy": roads.LevelHeavy, "congested": roads.LevelCongested,
		"impossible": roads.LevelStandstill, "new": roads.LevelUnknown} {
		if got := roads.CityLevelOf(&stored); got != want {
			t.Errorf("%s: %s, want %s", stored, got, want)
		}
	}
	if roads.CityLevelOf(nil) != roads.LevelUnknown {
		t.Error("none")
	}
}

func TestPastStartsAreTheSameLocalIntervalOnDaysOfTheSameKind(t *testing.T) {
	req.Covers(t, "FR-ROAD-001")
	start := time.Date(2026, 12, 23, 6, 15, 0, 0, time.UTC)
	got := roads.PastStarts(start, 9, inHamburg)
	// 22, 21, 18, 17, 16, 15, 14 December: no weekend day
	var days []int
	for _, at := range got {
		days = append(days, at.Day())
		if at.Hour() != 6 || at.Minute() != 15 {
			t.Errorf("%s is no 07:15 in Berlin", at)
		}
	}
	if !slices.Equal(days, []int{22, 21, 18, 17, 16, 15, 14}) {
		t.Errorf("days %v", days)
	}
	// Across the clock change the local time stays: 07:15 is 05:15 UTC in summer.
	after := time.Date(2026, 10, 26, 6, 15, 0, 0, time.UTC)
	if got := roads.PastStarts(after, 3, inHamburg); len(got) != 1 || !got[0].Equal(time.Date(2026, 10, 23, 5, 15, 0, 0, time.UTC)) {
		t.Errorf("over the change %v", got)
	}
}

func count(vehicles int, start time.Time) *roads.SiteCount {
	return &roads.SiteCount{Family: "counts", Start: start, End: start.Add(15 * time.Minute), Vehicles: vehicles}
}

func recorded(vehicles int) roads.CountPast {
	return roads.CountPast{Family: "recorded", Vehicles: vehicles}
}

// hamburgSection is a cross-section with a site of its own for the whole of
// it and one per direction.
func hamburgSection(start time.Time) []roads.CountSite {
	whole := roads.CountSite{ID: 1, Family: "sites", Section: "0274:2", Whole: true, Name: "Zählstelle 0274920", At: geo.Point{Lat: 53.5, Lon: 9.9}, DistanceM: 470.4, Count: count(64, start)}
	whole.Count.Heavy = ptr(5)
	south := roads.CountSite{ID: 2, Family: "sites", Section: "0274:2", Name: "Zählstelle 0274921", Direction: ptr("Nord nach Süd"), DistanceM: 460.6, Count: count(29, start)}
	north := roads.CountSite{ID: 3, Family: "sites", Section: "0274:2", Name: "Zählstelle 0274922", Direction: ptr("Süd nach Nord"), DistanceM: 480, Count: count(35, start)}
	return []roads.CountSite{whole, south, north}
}

func TestACountIsComparedWithItsOwnRecordedCounts(t *testing.T) {
	req.Covers(t, "FR-ROAD-001")
	start := time.Date(2026, 12, 23, 6, 15, 0, 0, time.UTC)
	sites := hamburgSection(start)
	past := map[int64]map[time.Time]roads.CountPast{1: {}, 2: {}}
	for i, v := range []int{90, 85, 105, 105, 94, 126} {
		past[1][roads.PastStarts(start, 28, inHamburg)[i]] = recorded(v)
	}
	for i, v := range []int{46, 50, 60, 52} {
		past[2][roads.PastStarts(start, 28, inHamburg)[i]] = recorded(v)
	}
	got := roads.SectionOf(sites, past, cityNow, citySet, inHamburg, true)
	u := got.Usual
	if got.ID != "0274:2" || got.Name != "Zählstelle 0274920" || got.DistanceM != 461 || *got.Vehicles != 64 || got.Summed || *got.Heavy != 5 ||
		!got.Start.Equal(start) || !got.End.Equal(start.Add(15*time.Minute)) || !slices.Equal(got.Families, []string{"counts", "recorded", "sites"}) {
		t.Fatalf("section %+v", got)
	}
	// the median of six: (94+105)/2 = 99.5, rounded up; 64 of 100
	if u == nil || *u.Vehicles != 100 || u.Basis != roads.UsualRecordedCounts || u.DayKind != rules.DayWorkday || !u.HolidaysKnown || u.Days != 6 ||
		u.From != "07:15" || u.To != "07:30" || *u.FirstDay != "2026-12-15" || *u.LastDay != "2026-12-22" || u.Month != nil || *got.Percent != 64 || got.UsualWhy != "" {
		t.Fatalf("usual %+v, percent %v", u, got.Percent)
	}
	// four days are too few for the direction
	if d := got.Directions; len(d) != 2 || *d[0].Vehicles != 29 || d[0].Usual != nil || *d[1].Vehicles != 35 || d[1].Usual != nil {
		t.Errorf("directions %+v", d)
	}
}

func TestTooFewDaysOfTheSameKindAreNoUsualCount(t *testing.T) {
	req.Covers(t, "FR-ROAD-001")
	start := time.Date(2026, 12, 23, 6, 15, 0, 0, time.UTC)
	past := map[int64]map[time.Time]roads.CountPast{1: {}}
	for _, at := range roads.PastStarts(start, 28, inHamburg)[:4] {
		past[1][at] = recorded(90)
	}
	got := roads.SectionOf(hamburgSection(start), past, cityNow, citySet, inHamburg, true)
	if got.Usual != nil || got.UsualWhy != roads.UsualTooLittleHistory || got.Percent != nil || !slices.Equal(got.Families, []string{"counts", "sites"}) {
		t.Fatalf("%+v", got)
	}
}

func TestDirectionsAloneAreSummedOnlyWhenEveryOneCounts(t *testing.T) {
	req.Covers(t, "FR-ROAD-001")
	start := time.Date(2026, 12, 23, 6, 15, 0, 0, time.UTC)
	ways := hamburgSection(start)[1:]
	ways[0].Count.Heavy, ways[1].Count.Heavy = ptr(1), ptr(2)
	past := map[int64]map[time.Time]roads.CountPast{2: {}, 3: {}}
	for i, at := range roads.PastStarts(start, 28, inHamburg)[:5] {
		past[2][at], past[3][at] = recorded(20+i), recorded(30)
	}
	got := roads.SectionOf(ways, past, cityNow, citySet, inHamburg, false)
	if *got.Vehicles != 64 || !got.Summed || *got.Heavy != 3 || *got.Usual.Vehicles != 52 || got.Usual.HolidaysKnown || *got.Directions[0].Usual != 22 || *got.Percent != 123 {
		t.Fatalf("both: %+v %+v", got, got.Usual)
	}
	// one direction not counted in the newest interval: no total, and its
	// own usual count alone
	ways[1].Count = count(35, start.Add(-15*time.Minute))
	delete(past, 3)
	got = roads.SectionOf(ways, past, cityNow, citySet, inHamburg, false)
	if got.Vehicles != nil || got.Heavy != nil || got.Directions[1].Vehicles != nil || got.Usual.Vehicles != nil || got.Usual.Days != 5 || *got.Directions[0].Usual != 22 || got.Percent != nil {
		t.Fatalf("one: %+v %+v", got, got.Usual)
	}
	// a cross-section of one direction has no total
	if got = roads.SectionOf(ways[:1], past, cityNow, citySet, inHamburg, false); got.Vehicles != nil || *got.Directions[0].Vehicles != 29 {
		t.Fatalf("single: %+v", got)
	}
	// the whole's site without a count now: the directions' sum
	all := hamburgSection(start)
	all[0].Count = nil
	if got = roads.SectionOf(all, nil, cityNow, citySet, inHamburg, false); *got.Vehicles != 64 || !got.Summed {
		t.Fatalf("whole silent: %+v", got)
	}
	// heavy vehicles from other sites than the total are not stated
	all = hamburgSection(start)
	all[0].Count.Heavy, all[1].Count.Heavy, all[2].Count.Heavy = nil, ptr(1), ptr(2)
	if got = roads.SectionOf(all, nil, cityNow, citySet, inHamburg, false); got.Heavy != nil || got.Summed {
		t.Fatalf("heavy: %+v", got)
	}
}

func TestAMonthlyProfileIsTheUsualCountWhereNothingIsCountedNow(t *testing.T) {
	req.Covers(t, "FR-ROAD-001")
	june := time.Date(2025, 6, 1, 0, 0, 0, 0, time.UTC)
	may := june.AddDate(0, -1, 0)
	site := func(id int64, m *time.Time, p *roads.SiteProfile) roads.CountSite {
		return roads.CountSite{ID: id, Family: "detectors", Section: "TE351", Street: ptr("Grunerstraße"), ProfileMonth: m, Profile: p}
	}
	both := []roads.CountSite{site(1, &june, &roads.SiteProfile{Family: "profiles", Vehicles: 704, Days: 17}), site(2, &june, &roads.SiteProfile{Family: "profiles", Vehicles: 773, Days: 16})}
	got := roads.SectionOf(both, nil, cityNow, citySet, inHamburg, false)
	u := got.Usual
	if u == nil || *u.Vehicles != 1477 || u.Basis != roads.UsualMonthlyProfile || u.Days != 16 || *u.Month != "2025-06" || u.From != "07:00" || u.To != "08:00" ||
		u.FirstDay != nil || got.Vehicles != nil || got.Start != nil || got.Percent != nil || *got.Directions[1].Usual != 773 || *got.Street != "Grunerstraße" || !slices.Equal(got.Families, []string{"detectors", "profiles"}) {
		t.Fatalf("%+v %+v", got, u)
	}
	// a site whose newest month is an older one, and one without a value
	// for the hour, have none
	mixed := []roads.CountSite{both[0], site(2, &may, &roads.SiteProfile{Family: "profiles", Vehicles: 5, Days: 1}), site(3, nil, nil)}
	if got = roads.SectionOf(mixed, nil, cityNow, citySet, inHamburg, false); got.Usual.Vehicles != nil || got.Directions[1].Usual != nil || got.Usual.Days != 17 {
		t.Fatalf("mixed %+v", got)
	}
	if got = roads.SectionOf([]roads.CountSite{site(1, &june, nil)}, nil, cityNow, citySet, inHamburg, false); got.Usual != nil || got.UsualWhy != roads.UsualNoValue {
		t.Fatalf("no value %+v", got)
	}
	// 24 months back from December 2026 is December 2024
	old := time.Date(2024, 11, 1, 0, 0, 0, 0, time.UTC)
	if got = roads.SectionOf([]roads.CountSite{site(1, &old, &roads.SiteProfile{Family: "profiles", Vehicles: 5, Days: 9})}, nil, cityNow, citySet, inHamburg, false); got.Usual != nil || got.UsualWhy != roads.UsualTooOld || !slices.Equal(got.Families, []string{"detectors"}) {
		t.Fatalf("too old %+v", got)
	}
	oldest := time.Date(2024, 12, 1, 0, 0, 0, 0, time.UTC)
	if got = roads.SectionOf([]roads.CountSite{site(1, &oldest, &roads.SiteProfile{Family: "profiles", Vehicles: 0, Days: 9})}, nil, cityNow, citySet, inHamburg, false); got.Usual == nil {
		t.Fatalf("the oldest month allowed %+v", got)
	}
}

func TestSitesAreGroupedByCrossSectionInTheirOrder(t *testing.T) {
	req.Covers(t, "FR-ROAD-001")
	got := roads.Sections([]roads.CountSite{{ID: 1, Family: "a", Section: "x"}, {ID: 2, Family: "a", Section: "y"}, {ID: 3, Family: "a", Section: "x"}, {ID: 4, Family: "b", Section: "x"}})
	if len(got) != 3 || len(got[0]) != 2 || got[0][1].ID != 3 || got[1][0].ID != 2 || got[2][0].ID != 4 {
		t.Fatalf("%+v", got)
	}
}

func TestTheAnswerChangesAtItsFirstAgeOrTheHoursEnd(t *testing.T) {
	req.Covers(t, "FR-ROAD-001")
	hour := time.Date(2026, 12, 23, 7, 0, 0, 0, time.UTC)
	if got := (roads.CityTraffic{}).NextChange(cityNow, citySet); !got.Equal(hour) {
		t.Errorf("empty: %s", got)
	}
	measured := time.Date(2026, 12, 23, 6, 25, 0, 0, time.UTC)
	c := roads.CityTraffic{States: []roads.CityState{{MeasuredAt: measured}}, Counts: []roads.CountSection{{}, {End: ptr(time.Date(2026, 12, 23, 6, 5, 0, 0, time.UTC))}}}
	if got := c.NextChange(cityNow, citySet); !got.Equal(time.Date(2026, 12, 23, 6, 50, 0, 0, time.UTC)) {
		t.Errorf("count: %s", got)
	}
	c.Counts = nil
	if got := c.NextChange(cityNow, citySet); !got.Equal(measured.Add(30 * time.Minute)) {
		t.Errorf("state: %s", got)
	}
}

func TestAStreetClassAndADirectionHaveCodes(t *testing.T) {
	req.Covers(t, "FR-ROAD-001")
	said := func(s *string) string {
		if s == nil {
			return ""
		}
		return *s
	}
	for word, code := range map[string]string{"Autobahn": "motorway", "Hauptverkehrsstraße": "main_road", "Verbindungsstraße": "connecting_road", "Anliegerstraße": "residents_road", "Sammelstraße": ""} {
		if c, w := roads.StreetClassOf(&word); said(c) != code || said(w) != word {
			t.Errorf("%s: %q %q", word, said(c), said(w))
		}
	}
	for _, none := range []*string{nil, ptr("unbekannt")} {
		if c, w := roads.StreetClassOf(none); c != nil || w != nil {
			t.Errorf("%q: %q %q", said(none), said(c), said(w))
		}
	}
	for words, code := range map[string]string{"Nord nach Süd": "south", "Südwest nach Nordost": "northeast", "Ost": "east", "Nord nach Altona": "", "Altona nach Nord": "", "stadteinwärts": ""} {
		if got := roads.HeadingOf(&words); said(got) != code {
			t.Errorf("%s: %q", words, said(got))
		}
	}
	if roads.HeadingOf(nil) != nil {
		t.Error("no words have a heading")
	}
}

// The earlier counts are asked once per length of interval, each start
// once; a site silent in its section's newest interval, a section not
// counted now and one without an earlier day of its kind are not asked.
func TestPastAsksOneQuestionPerLength(t *testing.T) {
	req.Covers(t, "FR-ROAD-001")
	start := time.Date(2026, 12, 23, 6, 15, 0, 0, time.UTC)
	site := func(id int64, start time.Time, length time.Duration) roads.CountSite {
		return roads.CountSite{ID: id, Count: &roads.SiteCount{Start: start, End: start.Add(length)}}
	}
	sections := [][]roads.CountSite{{site(1, start, 15*time.Minute), site(2, start.Add(-15*time.Minute), 15*time.Minute), {ID: 3}}, {site(4, start, 15*time.Minute)}, {site(5, start, time.Hour)}, {{ID: 6}}}
	every := func(time.Time) string { return "day" }
	got := roads.PastAsks(sections, 3, every)
	if len(got) != 2 || !slices.Equal(got[0].Sites, []int64{1, 4}) || len(got[0].Starts) != 3 || !got[0].Starts[0].Equal(start.AddDate(0, 0, -1)) || got[0].Length != 15*time.Minute ||
		!slices.Equal(got[1].Sites, []int64{5}) || got[1].Length != time.Hour {
		t.Errorf("%+v", got)
	}
	if got := roads.PastAsks(sections, 0, every); got != nil {
		t.Errorf("no day in reach: %+v", got)
	}
	if h := roads.BerlinHour(start); h != 7 {
		t.Errorf("hour %d", h)
	}
}
