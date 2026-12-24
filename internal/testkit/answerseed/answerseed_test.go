package answerseed

import (
	"errors"
	"testing"

	"github.com/mavrovde/viafrei-api/internal/domain/answers"
)

// TestTheSeedIsOfItsForm: every field of the seed is read as it is written,
// and every source a table's rows are stated for is seeded.
func TestTheSeedIsOfItsForm(t *testing.T) {
	if _, wrong := answers.NewSet(Registered()); len(wrong) > 0 {
		t.Errorf("not of their form: %v", wrong)
	}
	all := rows()
	for name := range tableRows {
		if _, ok := all[name]; !ok {
			t.Errorf("%s has rows and no seed", name)
		}
	}
}

func TestASeedThatCannotBeReadStopsTheTest(t *testing.T) {
	defer func() {
		if recover() == nil {
			t.Error("no panic")
		}
	}()
	must(errors.New("no seed"))
}
