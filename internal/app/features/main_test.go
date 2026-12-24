package features_test

import (
	"os"
	"testing"

	"github.com/mavrovde/viafrei-api/internal/domain/answers"
	"github.com/mavrovde/viafrei-api/internal/testkit/answerseed"
)

// plansOf is a source of planned works read for each of asks.
func plansOf(source, asks string) answers.Registered {
	return answers.Registered{Source: source, Answers: []byte(`{"rank": 1, "planned_for": [` + asks + `]}`)}
}

// TestMain answers by the seeded sources, as a process that has read its
// register, and by three of the tests' own: a motorway and a place read r2,
// a federal road and a Land r1, a state road both (r9 is not in the
// register), one whose words stay as published,
// and one with further credits.
func TestMain(m *testing.M) {
	answerseed.Use(plansOf("r1", `"federal", "state", "land"`), plansOf("r2", `"motorway", "state", "place"`), plansOf("r9", `"motorway", "federal", "place", "land"`),
		answers.Registered{Source: "left_untranslated", MayTranslate: true, Answers: []byte(`{"never_translate": true}`)},
		answers.Registered{Source: "rd", Rows: []string{"lorry:city"}},
		answers.Registered{Source: "credited", Answers: []byte(`{"by_location_code": true, "relayed": [{"id_pattern": "^x", "credit": "absent"}], "database_name": "DB"}`)})
	os.Exit(m.Run())
}
