package features_test

import (
	"context"
	"errors"
	"reflect"
	"slices"
	"testing"
	"time"

	"github.com/mavrovde/viafrei-api/internal/app/features"
	"github.com/mavrovde/viafrei-api/internal/domain/access"
	"github.com/mavrovde/viafrei-api/internal/domain/energy"
)

// A former fuel address answers the present one and nothing else of the
// station (ruling 2026-12-28, C2, C5), also when the address ends with the
// key the station can be read by.
func TestAFormerFuelAddressAnswersThePresentOneAlone(t *testing.T) {
	present, past, recent := "aral-koeln-ring-1", now.Add(-30*24*time.Hour), now.Add(-24*time.Hour)
	name := "Aral"
	f := &fuFake{stations: []energy.FuelStation{{ID: "a", Name: &name, Family: "f1"}, {ID: "n", Name: &name, Family: "f1"}},
		owners: map[string]string{present: "a", "old-abcdefghij": "a", "keyed-abcdefghij": "a", "old-of-no-page": "n"}, slugs: map[string]string{"a": present},
		former: map[string]energy.Former{
			"old-ring-1":     {ID: "a", Family: "f1", LastSlug: &present},
			"old-abcdefghij": {ID: "a", Family: "f1", LastSlug: &present},
			"closed":         {ID: "b", Family: "f1", ClosedAt: &past},
			"just-closed":    {ID: "b", Family: "f1", ClosedAt: &recent},
			"closed-old":     {ID: "b", Family: "f1", ClosedAt: &past, LastSlug: &present},
			"no-row":         {ID: "c"},
			"no-page":        {ID: "d", Family: "f1"},
			"old-of-no-page": {ID: "n", Family: "f1"},
			"itself":         {ID: "e", Family: "f1", LastSlug: ptrTo("itself")},
		}}
	f.fake = &fake{neverStale: true, readAt: &now}
	f.reg = fuRegister
	s := features.New(features.Repositories{Register: f, Fuel: f}, features.Settings{Language: "en", GoneAfter: 14 * 24 * time.Hour}, func() time.Time { return now })
	k := key("commercial", []access.Scope{"energy"}, "f1", "f2")
	alone := energy.FuelStationPage{FuelStation: energy.FuelStation{Family: "f1", Slug: &present}}
	for _, slug := range []string{"old-ring-1", "old-abcdefghij"} {
		st, a, err := s.FuelStation(context.Background(), k, slug, time.Hour)
		if err != nil || !reflect.DeepEqual(st, alone) || !slices.Equal(names(a.Families), []string{"f1"}) || !slices.Equal(f.formFams, []string{"f1"}) {
			t.Errorf("%s: %+v %+v %v, families %v", slug, st, a, err, f.formFams)
		}
	}
	// An address read by its key alone, which the station's page never had in
	// the store, is answered as before.
	if st, _, err := s.FuelStation(context.Background(), k, "keyed-abcdefghij", time.Hour); err != nil || st.ID != "a" || *st.Slug != present {
		t.Errorf("keyed: %+v %v", st, err)
	}
	for slug, want := range map[string]error{
		"closed": energy.ErrGone, "just-closed": features.ErrUnsure, "closed-old": energy.ErrGone, "no-row": features.ErrUnsure,
		"no-page": energy.ErrNotFound, "old-of-no-page": energy.ErrNotFound, "itself": energy.ErrNotFound, "nobody": energy.ErrNotFound,
	} {
		if st, _, err := s.FuelStation(context.Background(), k, slug, time.Hour); !errors.Is(err, want) || st.ID != "" || st.Slug != nil {
			t.Errorf("%s: %+v %v, want %v", slug, st, err, want)
		}
	}
	// The present address asks no earlier one.
	f.formFams, f.formErr = nil, errors.New("boom")
	if _, _, err := s.FuelStation(context.Background(), k, present, time.Hour); err != nil || f.formFams != nil {
		t.Errorf("present: %v, asked %v", err, f.formFams)
	}
	// Nor does an id, also of a station with another address or with none.
	for _, id := range []string{"a", "n"} {
		if st, _, err := s.FuelStation(context.Background(), k, id, time.Hour); err != nil || st.ID != id || f.formFams != nil {
			t.Errorf("id %s: %+v %v, asked %v", id, st, err, f.formFams)
		}
	}
	if _, _, err := s.FuelStation(context.Background(), k, "old-ring-1", time.Hour); !errors.Is(err, f.formErr) {
		t.Errorf("read error: %v", err)
	}
	// C4: a key that may read no fuel is told the same of a former address as
	// of one nobody had, and neither is looked up.
	f.formFams = nil
	none := key("commercial", []access.Scope{"energy"}, "nothing")
	_, _, had := s.FuelStation(context.Background(), none, "old-ring-1", time.Hour)
	_, _, never := s.FuelStation(context.Background(), none, "nobody", time.Hour)
	if had == nil || never == nil || had.Error() != never.Error() || f.formFams != nil {
		t.Errorf("no fuel: %v / %v, asked %v", had, never, f.formFams)
	}
}

// A withdrawn station's page does not switch between 410 and 503 with the
// traffic of the moment: its source is read when a person asks, so its last
// read after the closing counts whatever its age.
func TestAClosedFuelPageIsJudgedByTheLastReadNotItsAge(t *testing.T) {
	closed := now.Add(-30 * 24 * time.Hour)
	after, before := closed.Add(time.Second), closed.Add(-time.Second)
	for name, c := range map[string]struct {
		readAt *time.Time
		want   error
	}{
		"read now":                  {&now, energy.ErrGone},
		"stale, read since closing": {&after, energy.ErrGone},
		"read as it closed":         {&closed, features.ErrUnsure},
		"not read since":            {&before, features.ErrUnsure},
		"never read":                {nil, features.ErrUnsure},
	} {
		f := &fuFake{fake: &fake{readAt: c.readAt, staleAfter: 15 * time.Minute}, former: map[string]energy.Former{"closed": {ID: "b", Family: "f1", ClosedAt: &closed}}}
		f.reg = fuRegister
		s := features.New(features.Repositories{Register: f, Fuel: f}, features.Settings{Language: "en", GoneAfter: 14 * 24 * time.Hour}, func() time.Time { return now })
		if _, _, err := s.FuelStation(context.Background(), key("commercial", []access.Scope{"energy"}, "f1"), "closed", time.Hour); !errors.Is(err, c.want) {
			t.Errorf("%s: %v, want %v", name, err, c.want)
		}
	}
}

// A withdrawn station's address answers its last facts for the whole wait and
// not a moment longer; an address it had before leads to the present one, with
// nothing else of the station (ruling 2026-12-28, F3, F8, C2).
func TestAWithdrawnFuelStationAnswersItsLastFactsInTheWait(t *testing.T) {
	const wait = 14 * 24 * time.Hour
	name, seen := "Aral", now.Add(-20*24*time.Hour)
	last := energy.FuelStationPage{FuelStation: energy.FuelStation{ID: "b", Name: &name, Family: "f1"}, LastReported: &seen}
	read := func(slug string, closed time.Time, present *string, change func(*fuFake)) (energy.FuelStationPage, features.Answer[struct{}], *fuFake, error) {
		f := &fuFake{fake: &fake{neverStale: true, readAt: &now}, owners: map[string]string{"now": "b"}, withdrawn: map[string]energy.FuelStationPage{"b": last},
			former: map[string]energy.Former{slug: {ID: "b", Family: "f1", ClosedAt: &closed, LastSlug: present}}}
		f.reg = fuRegister
		if change != nil {
			change(f)
		}
		s := features.New(features.Repositories{Register: f, Fuel: f}, features.Settings{Language: "en", GoneAfter: wait}, func() time.Time { return now })
		st, a, err := s.FuelStation(context.Background(), key("commercial", []access.Scope{"energy"}, "f1"), slug, time.Hour)
		return st, a, f, err
	}
	for name, c := range map[string]struct {
		slug    string
		closed  time.Time
		present *string
	}{
		"just now, its present address":           {"now", now, ptrTo("now")},
		"at the end of the wait":                  {"now", now.Add(-wait), ptrTo("now")},
		"its address already among the past ones": {"past", now.Add(-time.Hour), nil},
	} {
		want := last
		want.Slug = &c.slug
		st, a, f, err := read(c.slug, c.closed, c.present, nil)
		if err != nil || !reflect.DeepEqual(st, want) || !slices.Equal(names(a.Families), []string{"f1"}) || !slices.Equal(f.withFams, []string{"f1"}) {
			t.Errorf("%s: %+v %+v %v", name, st, a, err)
		}
	}
	if st, _, f, err := read("now", now.Add(-wait-time.Nanosecond), ptrTo("now"), nil); !errors.Is(err, energy.ErrGone) || !reflect.DeepEqual(st, energy.FuelStationPage{}) || f.withFams != nil {
		t.Errorf("after the wait: %+v %v, read %v", st, err, f.withFams)
	}
	alone := energy.FuelStationPage{FuelStation: energy.FuelStation{Family: "f1", Slug: ptrTo("now")}}
	if st, _, f, err := read("past", now, ptrTo("now"), nil); err != nil || !reflect.DeepEqual(st, alone) || f.withFams != nil {
		t.Errorf("a former address: %+v %v, read %v", st, err, f.withFams)
	}
	// Listed again between the two reads: told by the next one.
	if st, _, _, err := read("now", now, ptrTo("now"), func(f *fuFake) { f.withdrawn = nil }); !errors.Is(err, features.ErrUnsure) || st.Slug != nil {
		t.Errorf("listed again: %+v %v", st, err)
	}
	boom := errors.New("boom")
	if st, _, _, err := read("now", now, ptrTo("now"), func(f *fuFake) { f.withErr = boom }); !errors.Is(err, boom) || st.Slug != nil {
		t.Errorf("read error: %+v %v", st, err)
	}
}

func ptrTo(s string) *string { return &s }
