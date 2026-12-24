package provenance_test

import (
	"reflect"
	"testing"
	"time"

	"github.com/mavrovde/viafrei-api/internal/domain/access"
	"github.com/mavrovde/viafrei-api/internal/domain/provenance"
	"github.com/mavrovde/viafrei-api/internal/testkit/req"
)

var now = time.Date(2026, 3, 29, 1, 30, 0, 0, time.UTC)

func at(d time.Duration) *time.Time {
	t := now.Add(-d)
	return &t
}

func TestMapNoteKind(t *testing.T) {
	req.Covers(t, "ENV-051")
	for raw, want := range map[string]provenance.NoteKind{
		"translated_credit": provenance.TranslatedCredit,
		"purpose":           provenance.Purpose, "condition": provenance.Condition, "x_unmapped": provenance.Condition, "": provenance.Condition,
	} {
		if got := provenance.MapNoteKind(raw); got != want {
			t.Errorf("MapNoteKind(%q) = %q, want %q", raw, got, want)
		}
	}
}

func TestAssess(t *testing.T) {
	req.Covers(t, "ENV-003", "FR-ENERGY-004")
	berlin := time.FixedZone("CET", 3600)
	local := now.Add(-90 * time.Second).In(berlin)
	ahead := now.Add(time.Minute)
	cases := []struct {
		name     string
		asOf     *time.Time
		age      *int64
		stale    bool
		wantAsOf *time.Time
	}{
		{"fresh", &local, ptr(int64(90)), false, ptr(now.Add(-90 * time.Second))},
		{"at the threshold", at(300 * time.Second), ptr(int64(300)), false, at(300 * time.Second)},
		{"one second over", at(301 * time.Second), ptr(int64(301)), true, at(301 * time.Second)},
		{"sub-second ages truncate", at(300*time.Second + 999*time.Millisecond), ptr(int64(300)), false, at(300*time.Second + 999*time.Millisecond)},
		{"dated after now", &ahead, ptr(int64(0)), false, &ahead},
		{"never published", nil, nil, true, nil},
	}
	for _, c := range cases {
		f := provenance.Family{Source: access.Source{Family: "f"}, StaleAfter: 300 * time.Second, DataAsOf: c.asOf}
		got := f.Assess(now)
		if got.Family != "f" || got.StaleAfterS == nil || *got.StaleAfterS != 300 || got.Stale != c.stale || !reflect.DeepEqual(got.AgeS, c.age) || !reflect.DeepEqual(got.DataAsOf, c.wantAsOf) {
			t.Errorf("%s: %+v (age %v, asOf %v)", c.name, got, deref(got.AgeS), got.DataAsOf)
		}
		if got.DataAsOf != nil && got.DataAsOf.Location() != time.UTC {
			t.Errorf("%s: dataAsOf is not UTC", c.name)
		}
	}
}

// TestConfirmedUnchangedDataIsNotStale: a family whose data last changed
// long ago but was confirmed unchanged a moment ago is current to its
// confirmation (as the platform judges it): the warnings' copy unchanged
// for 2 848 s, confirmed 169 s ago, at a threshold of 990 s, is fresh. A
// confirmation older than the change does not move the instant back.
func TestConfirmedUnchangedDataIsNotStale(t *testing.T) {
	req.Covers(t, "ENV-003")
	cases := []struct {
		name          string
		changed, read *time.Time
		want          *time.Time
		stale         bool
	}{
		{"confirmed after the change", at(2848 * time.Second), at(169 * time.Second), at(169 * time.Second), false},
		{"confirmation lapsed too", at(2848 * time.Second), at(991 * time.Second), at(991 * time.Second), true},
		{"confirmation before the change", at(100 * time.Second), at(2000 * time.Second), at(100 * time.Second), false},
		{"confirmed, never changed", nil, at(10 * time.Second), at(10 * time.Second), false},
		{"never known", nil, nil, nil, true},
	}
	for _, c := range cases {
		f := provenance.Family{Source: access.Source{Family: "dwd_warnings"}, StaleAfter: 990 * time.Second, DataAsOf: c.changed, ReadAt: c.read}
		if got := f.KnownCurrent(); !reflect.DeepEqual(got, c.want) {
			t.Errorf("%s: KnownCurrent = %v, want %v", c.name, got, c.want)
		}
		got := f.Assess(now)
		if got.Stale != c.stale || !reflect.DeepEqual(got.DataAsOf, c.want) {
			t.Errorf("%s: %+v", c.name, got)
		}
		turns, ok := f.TurnsStale()
		if ok != (c.want != nil) || (ok && !turns.Equal(c.want.Add(991*time.Second))) {
			t.Errorf("%s: TurnsStale = %v %v", c.name, turns, ok)
		}
	}
}

// TestAFamilyWithoutAnIntervalIsNeverStale: the read contract gives a family
// with no fixed interval no threshold; it is never stale, with or without an
// instant, its age is shown, and it never turns stale.
func TestAFamilyWithoutAnIntervalIsNeverStale(t *testing.T) {
	req.Covers(t, "ENV-003")
	old := now.Add(-400 * 24 * time.Hour)
	for _, asOf := range []*time.Time{&old, nil} {
		f := provenance.Family{Source: access.Source{Family: "f"}, NeverStale: true, DataAsOf: asOf}
		got := f.Assess(now)
		if got.Stale || got.StaleAfterS != nil || (asOf != nil) != (got.AgeS != nil) {
			t.Errorf("as of %v: %+v", asOf, got)
		}
		if _, ok := f.TurnsStale(); ok {
			t.Errorf("as of %v: turns stale", asOf)
		}
	}
	f := provenance.Family{StaleAfter: 300 * time.Second, DataAsOf: &old}
	if at, ok := f.TurnsStale(); !ok || !at.Equal(old.Add(301*time.Second)) {
		t.Errorf("TurnsStale = %v %v", at, ok)
	}
	if _, ok := (provenance.Family{StaleAfter: time.Second}).TurnsStale(); ok {
		t.Error("a family with no instant turns stale")
	}
}

func TestAsOfIsTheOldest(t *testing.T) {
	req.Covers(t, "ENV-004")
	a, b, c := at(10*time.Second), at(30*time.Second), at(20*time.Second)
	if got := provenance.AsOf([]provenance.Freshness{{DataAsOf: a}, {DataAsOf: b}, {DataAsOf: c}}); got != b {
		t.Errorf("AsOf = %v, want the oldest %v", got, b)
	}
	if got := provenance.AsOf([]provenance.Freshness{{DataAsOf: b}, {DataAsOf: a}}); got != b {
		t.Errorf("AsOf = %v, want the oldest first entry %v", got, b)
	}
	if got := provenance.AsOf([]provenance.Freshness{{DataAsOf: a}, {}}); got != nil {
		t.Errorf("AsOf with an unknown instant = %v, want nil", got)
	}
	if got := provenance.AsOf(nil); got != nil {
		t.Errorf("AsOf of nothing = %v", got)
	}
}

// A register's load date never stands for an answer carrying live data
// (#297): the oldest of the live families counts, a family read at least
// hourly (threshold up to LiveWithinS, the bound included); without a live
// family, the oldest of all; a live family with no instant is unknown.
func TestAsOfIsTheOldestLiveFamily(t *testing.T) {
	req.Covers(t, "ENV-004")
	s := func(d time.Duration) *int64 { v := int64(d / time.Second); return &v }
	live, bound, daily := s(15*time.Minute), s(provenance.LiveWithinS*time.Second), s((provenance.LiveWithinS+1)*time.Second)
	fresh, older, load, timetable := at(10*time.Second), at(time.Hour), at(30*time.Hour), at(12*time.Hour)
	fs := []provenance.Freshness{{DataAsOf: fresh, StaleAfterS: live}, {DataAsOf: load, StaleAfterS: daily}, {DataAsOf: older, StaleAfterS: bound}, {DataAsOf: timetable}}
	if got := provenance.AsOf(fs); got != older {
		t.Errorf("AsOf = %v, want the oldest live %v", got, older)
	}
	if got := provenance.AsOf(fs[1:2]); got != load {
		t.Errorf("AsOf of a register alone = %v, want its %v", got, load)
	}
	if got := provenance.AsOf([]provenance.Freshness{{DataAsOf: load, StaleAfterS: daily}, {DataAsOf: timetable}}); got != load {
		t.Errorf("AsOf of registers = %v, want the oldest %v", got, load)
	}
	if got := provenance.AsOf([]provenance.Freshness{{DataAsOf: load, StaleAfterS: daily}, {StaleAfterS: live}}); got != nil {
		t.Errorf("AsOf with a live family never read = %v, want nil", got)
	}
	if (provenance.Freshness{}).Live() || !(provenance.Freshness{StaleAfterS: bound}).Live() || (provenance.Freshness{StaleAfterS: daily}).Live() {
		t.Error("Live misjudges the bound")
	}
}

// A board read live from a source the register gives no threshold (DB's
// train boards) beside a 00:57 timetable load states the live read's time,
// not the load's (#305).
func TestAsOfIsTheLiveBoardsNotTheTimetables(t *testing.T) {
	req.Covers(t, "ENV-004")
	board, timetable := at(2*time.Minute), at(9*time.Hour)
	fams := []provenance.Family{
		{Source: access.Source{Family: "db_timetables"}, NeverStale: true, DataAsOf: board},
		{Source: access.Source{Family: "delfi_static"}, NeverStale: true, DataAsOf: timetable},
	}
	assess := func() []provenance.Freshness {
		var fs []provenance.Freshness
		for _, f := range fams {
			fs = append(fs, f.Assess(now))
		}
		return fs
	}
	if got := provenance.AsOf(assess()); got == nil || !got.Equal(*timetable) {
		t.Fatalf("AsOf unmarked = %v, want the oldest %v", got, timetable)
	}
	if got := provenance.MarkLive(fams, []string{"db_timetables", "elsewhere"}); &got[0] != &fams[0] || !fams[0].AnsweredLive || fams[1].AnsweredLive {
		t.Fatalf("MarkLive = %+v", fams)
	}
	fs := assess()
	if !fs[0].Live() || fs[1].Live() || !fs[0].AnsweredLive {
		t.Errorf("Live of the marked board = %v, of the timetable = %v", fs[0].Live(), fs[1].Live())
	}
	if got := provenance.AsOf(fs); got == nil || !got.Equal(*board) {
		t.Errorf("AsOf = %v, want the live board's %v", got, board)
	}
}

// With no live family, meta.asOf is the oldest of the families whose rows
// the answer lists: a family that only labels them (a district's gazetteer)
// keeps its own instant; when every family labels, all count (#305).
func TestAsOfLeavesTheLabelsOut(t *testing.T) {
	req.Covers(t, "ENV-004")
	stops, gazetteer := at(time.Hour), at(9*24*time.Hour)
	fams := []provenance.Family{
		{Source: access.Source{Family: "delfi_static"}, NeverStale: true, DataAsOf: stops},
		{Source: access.Source{Family: "gazetteer"}, NeverStale: true, DataAsOf: gazetteer},
	}
	assess := func() []provenance.Freshness {
		var fs []provenance.Freshness
		for _, f := range fams {
			fs = append(fs, f.Assess(now))
		}
		return fs
	}
	if got := provenance.AsOf(assess()); got == nil || !got.Equal(*gazetteer) {
		t.Fatalf("AsOf unmarked = %v, want the oldest %v", got, gazetteer)
	}
	if got := provenance.MarkLabels(fams, []string{"gazetteer", "delfi_static", "elsewhere"}, []string{"delfi_static"}); &got[0] != &fams[0] || fams[0].Labels || !fams[1].Labels {
		t.Fatalf("MarkLabels = %+v", fams)
	}
	fs := assess()
	if fs[0].Labels || !fs[1].Labels {
		t.Errorf("Labels of the entries %+v", fs)
	}
	if got := provenance.AsOf(fs); got == nil || !got.Equal(*stops) {
		t.Errorf("AsOf = %v, want the stops' %v", got, stops)
	}
	if got := provenance.AsOf(fs[1:]); got == nil || !got.Equal(*gazetteer) {
		t.Errorf("AsOf of labels alone = %v, want %v", got, gazetteer)
	}
}

// The round's answers (#305) on families shaped as production states them
// (read 2026-11-29): each answer's meta.asOf before the labels and the live
// reports were marked, and after.
func TestAsOfOfTheRoundsAnswers(t *testing.T) {
	req.Covers(t, "ENV-004")
	never := func(fam string, asOf *time.Time) provenance.Family {
		return provenance.Family{Source: access.Source{Family: fam}, NeverStale: true, DataAsOf: asOf}
	}
	daily := func(fam string, asOf *time.Time) provenance.Family {
		return provenance.Family{Source: access.Source{Family: fam}, StaleAfter: 72 * time.Hour, DataAsOf: asOf}
	}
	asOf := func(fams []provenance.Family) *time.Time {
		var fs []provenance.Freshness
		for _, f := range fams {
			fs = append(fs, f.Assess(now))
		}
		return provenance.AsOf(fs)
	}
	timetable, register, status := at(23*time.Hour), at(16*24*time.Hour), at(15*time.Hour)
	// A station search: the timetable's stops, placed by a gazetteer with no
	// instant. Unmarked the unknown label made asOf unknown; now the stops'.
	stations := []provenance.Family{never("delfi_static", timetable), never("bkg_gvisys", nil)}
	if got := asOf(stations); got != nil {
		t.Errorf("stations unmarked: %v", got)
	}
	if got := asOf(provenance.MarkLabels(stations, []string{"bkg_gvisys"}, []string{"delfi_static"})); got == nil || !got.Equal(*timetable) {
		t.Errorf("stations: %v, want the timetable's %v", got, timetable)
	}
	// A place search whose listed gazetteer states no instant: asOf stays
	// unknown, as nothing is known of the oldest listed row.
	pl := provenance.MarkLabels([]provenance.Family{never("geonames", nil), never("db_stada", timetable), never("bkg_gvisys", nil)},
		[]string{"bkg_gvisys"}, []string{"geonames", "db_stada"})
	if got := asOf(pl); got != nil {
		t.Errorf("places: %v", got)
	}
	// Charging near a point: the site register's load and a status source
	// whose states are all stale; both list sites, so the register's load
	// stands, honestly. A fresh state makes the status source answer live.
	charging := []provenance.Family{daily("afir_lichtblick_stat", status), daily("bnetza_lsr", register)}
	if got := asOf(charging); got == nil || !got.Equal(*register) {
		t.Errorf("charging, stale states: %v, want the register's %v", got, register)
	}
	if got := asOf(provenance.MarkLive(charging, []string{"afir_lichtblick_stat"})); got == nil || !got.Equal(*status) {
		t.Errorf("charging, a fresh state: %v, want the status source's %v", got, status)
	}
}

func TestNotesAreDistinctAndOrdered(t *testing.T) {
	req.Covers(t, "ENV-003")
	fams := []provenance.Family{
		{Notes: []provenance.Note{{Kind: provenance.Purpose, Text: "p1"}, {Kind: provenance.Condition, Text: "c1"}, {Kind: provenance.Purpose, Text: "p1"}}},
		{Notes: []provenance.Note{{Kind: provenance.Condition, Text: "c2"}, {Kind: provenance.Condition, Text: "c1"}, {Kind: provenance.Purpose, Text: "p2"}}},
	}
	if got := provenance.Notes(fams, provenance.Purpose); !reflect.DeepEqual(got, []string{"p1", "p2"}) {
		t.Errorf("purpose %v", got)
	}
	if got := provenance.Notes(fams, provenance.Condition); !reflect.DeepEqual(got, []string{"c1", "c2"}) {
		t.Errorf("condition %v", got)
	}
	if got := provenance.Notes(nil, provenance.Condition); got == nil || len(got) != 0 {
		t.Errorf("no notes = %#v, want an empty list", got)
	}
}

func TestAnyStale(t *testing.T) {
	req.Covers(t, "FR-ENERGY-004")
	if provenance.AnyStale([]provenance.Freshness{{}, {}}) || provenance.AnyStale(nil) {
		t.Error("fresh entries reported stale")
	}
	if !provenance.AnyStale([]provenance.Freshness{{}, {Stale: true}}) {
		t.Error("a stale entry not reported")
	}
}

func ptr[T any](v T) *T { return &v }

func deref(p *int64) any {
	if p == nil {
		return nil
	}
	return *p
}

func TestWithoutDropsOneKindAndLeavesTheFamily(t *testing.T) {
	c := provenance.Note{Kind: provenance.Condition, Text: "c"}
	p := provenance.Note{Kind: provenance.Purpose, Text: "p"}
	f := provenance.Family{Source: access.Source{Family: "x"}, Notes: []provenance.Note{c, p, c}}
	got := f.Without(provenance.Condition)
	if got.Source.Family != "x" || len(got.Notes) != 1 || got.Notes[0] != p {
		t.Errorf("without conditions: %+v", got)
	}
	if len(f.Notes) != 3 || f.Notes[0] != c {
		t.Errorf("the original was changed: %+v", f.Notes)
	}
	if got := f.Without(provenance.Purpose); len(got.Notes) != 2 || got.Notes[0] != c || got.Notes[1] != c {
		t.Errorf("without purposes: %+v", got)
	}
}

// TestUnconditioned: an answer that states no row carries no condition;
// every other note stays, and the families passed in are not changed.
func TestUnconditioned(t *testing.T) {
	in := []provenance.Family{{Notes: []provenance.Note{{Kind: provenance.Condition, Text: "c"}, {Kind: provenance.Purpose, Text: "p"}}}, {}}
	got := provenance.Unconditioned(in)
	if len(got) != 2 || len(got[0].Notes) != 1 || got[0].Notes[0].Kind != provenance.Purpose || len(got[1].Notes) != 0 {
		t.Errorf("unconditioned: %+v", got)
	}
	if len(in[0].Notes) != 2 {
		t.Errorf("the input was changed: %+v", in[0].Notes)
	}
}
