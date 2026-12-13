//go:build integration

package store_test

import (
	"context"
	"reflect"
	"testing"

	"github.com/mavrovde/viafrei-api/internal/adapters/store"
	"github.com/mavrovde/viafrei-api/internal/domain/transit"
)

// surveySeed: one stop the VBB survey and the BFRK station survey both list
// (the station's checked, with boarding classes and a stop-level
// statement), a second the VBB survey and a city survey list, and a row of
// a survey since closed.
var surveySeed = []string{`insert into public.bfrk_stops (source_feed, source_publisher, dhid, name, validated, lifts, ramps, platforms,
  platforms_guidance, platforms_level_boarding, platforms_ramp_boarding, platforms_limited_boarding, platforms_no_step_free, step_free,
  first_seen_at, last_seen_at, closed_at) values
 ('vbb_haltestellenzugaenge', 'VBB', 'de:99998:1', 'S Seeort', null, 3, 0, 0, 0, 0, 0, 0, 0, null, now(), now(), null),
 ('bfrk_spnv', 'NVBW', 'de:99998:1', 'Seeort', true, 2, 1, 4, 2, 1, 1, 1, 1, 'partial', now(), now(), null),
 ('vbb_haltestellenzugaenge', 'VBB', 'de:99998:2', 'Seeort Markt', null, 1, 0, 0, 0, 0, 0, 0, 0, null, now(), now(), null),
 ('vbb_haltestellenzugaenge', 'VBB', 'de:99998:3', 'Seeort Alt', null, 1, 0, 0, 0, 0, 0, 0, 0, null, now(), now(), now()),
 ('dresden_bf_haltestellen', 'Dresden', 'de:99998:2', 'Seeort Markt', null, 5, 0, 0, 0, 0, 0, 0, 0, 'yes', now(), now(), null)`}

// The survey rows of the stops asked, of the families asked, open only, by
// DHID then family, each with what it counted.
func TestStopSurveysReadTheOpenRowsOfTheStops(t *testing.T) {
	st, pdb := private(t, surveySeed...)
	fams := []string{"bfrk_spnv", "vbb_haltestellenzugaenge"}
	got, err := st.StopSurveys(bounded(t), []string{"de:99998:1", "de:99998:2", "de:99998:3", "de:99998:9"}, fams)
	partial, checked := "partial", true
	want := []transit.SurveyRow{
		{Family: "bfrk_spnv", DHID: "de:99998:1", Validated: &checked, Lifts: 2, Ramps: 1, Guidance: 2, Level: 1, RampBoarding: 1, Limited: 1, NoBoard: 1, StepFree: &partial},
		{Family: "vbb_haltestellenzugaenge", DHID: "de:99998:1", Lifts: 3},
		{Family: "vbb_haltestellenzugaenge", DHID: "de:99998:2", Lifts: 1},
	}
	if err != nil || !reflect.DeepEqual(got, want) {
		t.Errorf("read %+v %v", got, err)
	}
	if got, err := st.StopSurveys(bounded(t), []string{}, fams); err != nil || len(got) != 0 {
		t.Errorf("no stop %+v %v", got, err)
	}
	fst, f := faultyOn(t, pdb.ReaderURL)
	failEach(t, fst, f, "StopSurveys", func(ctx context.Context, s *store.Store) error {
		_, err := s.StopSurveys(ctx, []string{"de:99998:1"}, fams)
		return err
	})
}
