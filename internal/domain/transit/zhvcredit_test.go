package transit_test

import (
	"slices"
	"testing"

	"github.com/mavrovde/viafrei-api/internal/domain/transit"
)

// The timetable register's station records credit the zHV; any other
// family credits itself; the credits keep their order, each once.
func TestStationRecordCredits(t *testing.T) {
	if transit.TimetableFamily != "delfi_static" || transit.ZHVFamily != "delfi_zhv" {
		t.Errorf("families %q %q", transit.TimetableFamily, transit.ZHVFamily)
	}
	for in, want := range map[string]string{"delfi_static": "delfi_zhv", "db_stada": "db_stada", "": ""} {
		if got := transit.StationRecordCredit(in); got != want {
			t.Errorf("%q: %q, want %q", in, got, want)
		}
	}
	got := transit.StationRecordCredits([]string{"db_stada", "delfi_static", "delfi_zhv", "db_stada"})
	if !slices.Equal(got, []string{"db_stada", "delfi_zhv"}) {
		t.Errorf("credits %v", got)
	}
	if got := transit.StationRecordCredits(nil); got == nil || len(got) != 0 {
		t.Errorf("none: %v", got)
	}
}
