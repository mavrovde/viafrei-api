package features_test

import (
	"context"
	"testing"
	"time"

	"github.com/mavrovde/viafrei-api/internal/domain/access"
	"github.com/mavrovde/viafrei-api/internal/domain/national"
	"github.com/mavrovde/viafrei-api/internal/domain/roads"
	"github.com/mavrovde/viafrei-api/internal/domain/transit"
)

// #402: an answer whose provenance a kept read gave is as of that read
// when it is older than the answer's rows, so its freshness and stale
// flags are never judged newer than the provenance it carries; a newer
// provenance read leaves the rows' instant.
func TestAnAnswerIsNeverNewerThanItsKeptProvenance(t *testing.T) {
	ctx := context.Background()
	rowsAt := now.Add(-time.Minute)
	for name, ask := range map[string]func(provAt time.Time) (time.Time, error){
		"motorways": func(provAt time.Time) (time.Time, error) {
			f := &catFake{roadFake: &roadFake{fake: &fake{reg: roadRegister, provAt: provAt}}, ms: []roads.Motorway{{Road: "A1", Family: "ref", Sources: []string{"r1"}}}, counted: []string{"r1"}}
			f.listAt = rowsAt
			a, err := catService(f).Motorways(ctx, key("commercial", []access.Scope{"roads"}, "r1", "r2"), roads.CatalogueQuery{Limit: 3})
			return a.Meta.At, err
		},
		"state alerts": func(provAt time.Time) (time.Time, error) {
			f := &statesFake{alerts: []transit.StateAlertRow{{ID: "a", Header: "A", MessageKey: "a", CarriedBy: []string{"f1"}, Lands: []string{"09"}}}}
			f.fake, f.alertsAt = &fake{provAt: provAt}, rowsAt
			a, err := statesService(f, "transit").StateAlerts(ctx, key("commercial", []access.Scope{"transit"}, "f1"), "09", 1)
			return a.Meta.At, err
		},
		"national": func(provAt time.Time) (time.Time, error) {
			f := &natFake{rows: map[string][]national.Row{"roads": {{Section: national.SectionSituations, Family: "r1"}}}, readAt: map[string]time.Time{"roads": rowsAt}}
			s := natService(f)
			f.provAt = provAt
			a, err := s.National(ctx, key("commercial", []access.Scope{"roads"}, "r1"), time.Hour)
			return a.Meta.At, err
		},
		"a kept Land page": func(provAt time.Time) (time.Time, error) {
			f := &roadFake{fake: &fake{provAt: provAt}, readAt: rowsAt, sits: []roads.Situation{{ID: "a", Family: "r2"}}}
			c, err := roadService(f).RoadConditions(ctx, key("consumer", roadsScope, "r1", "r2"), roads.AreaQuery{State: "09"})
			return c.At, err
		},
	} {
		older := rowsAt.Add(-2 * time.Minute)
		if at, err := ask(older); err != nil || !at.Equal(older) {
			t.Errorf("%s: provenance kept at %v, older than the rows: as of %v (%v)", name, older, at, err)
		}
		if at, err := ask(now.Add(-time.Second)); err != nil || !at.Equal(rowsAt) {
			t.Errorf("%s: provenance kept after the rows: as of %v, want the rows' %v (%v)", name, at, rowsAt, err)
		}
	}
}
