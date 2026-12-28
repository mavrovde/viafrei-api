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
	f := &fuFake{stations: []energy.FuelStation{{ID: "a", Name: &name, Family: "f1"}},
		owners: map[string]string{present: "a", "old-abcdefghij": "a", "keyed-abcdefghij": "a"}, slugs: map[string]string{"a": present},
		former: map[string]energy.Former{
			"old-ring-1":     {ID: "a", Family: "f1", LastSlug: &present},
			"old-abcdefghij": {ID: "a", Family: "f1", LastSlug: &present},
			"closed":         {ID: "b", Family: "f1", ClosedAt: &past},
			"just-closed":    {ID: "b", Family: "f1", ClosedAt: &recent},
			"no-row":         {ID: "c"},
			"no-page":        {ID: "d", Family: "f1"},
			"itself":         {ID: "e", Family: "f1", LastSlug: ptrTo("itself")},
		}}
	f.fake = &fake{neverStale: true}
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
		"closed": energy.ErrGone, "just-closed": features.ErrUnsure, "no-row": features.ErrUnsure,
		"no-page": energy.ErrNotFound, "itself": energy.ErrNotFound, "nobody": energy.ErrNotFound,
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

func ptrTo(s string) *string { return &s }
