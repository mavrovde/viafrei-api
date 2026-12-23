package httpapi

import (
	"slices"
	"testing"

	"github.com/mavrovde/viafrei-api/internal/domain/access"
	"github.com/mavrovde/viafrei-api/internal/domain/provenance"
	"github.com/mavrovde/viafrei-api/internal/domain/roads"
	"github.com/mavrovde/viafrei-api/internal/domain/transit"
)

// stated is an invented source that states every fact an answer's rows show.
const stated = "invented_stated"

func text(s string) *string { return &s }

// A row says what its source's facts state, and a source without facts gets
// the defaults: no name of a source decides either.
func TestRowsStateTheFactsOfTheirSource(t *testing.T) {
	r := roadSituation(roads.Situation{Family: stated})
	if r.Scope != "national" || r.Precedence != 3 || !r.MotorwayOperator || !r.PlannedOnly {
		t.Errorf("stated: %+v", r)
	}
	if r = roadSituation(roads.Situation{Family: "invented_bare"}); r.Scope != "city" || r.Precedence != 1000 || r.MotorwayOperator || r.PlannedOnly {
		t.Errorf("bare: %+v", r)
	}
	if g := roadStatusGuidance(roads.Strategy{Family: stated}); *g.Publisher != "City of Example" || !slices.Equal(g.LocatedBy, []string{"bast_lcl"}) {
		t.Errorf("guidance: %+v", g)
	}
	if g := roadStatusGuidance(roads.Strategy{Family: "invented_bare"}); g.Publisher != nil || g.LocatedBy == nil || len(g.LocatedBy) != 0 {
		t.Errorf("bare guidance: %+v", g)
	}
	if !roadStatusStaleCheck(roads.SourceCheck{Family: stated}).Strategy || roadStatusStaleCheck(roads.SourceCheck{Family: "invented_bare"}).Strategy {
		t.Error("strategy marker")
	}
	if s := stopSurvey(&transit.Survey{Source: "invented_second"}); *s.PublisherName != "Second" {
		t.Errorf("survey: %+v", s)
	}
	for _, c := range []struct{ kind, family, want string }{
		{"fixed", "invented_bare", "list"}, {"mobile_announced", "invented_bare", "announcement"}, {"mobile_announced", stated, "check_log"}, {"fixed", "speed_konstanz", "yearly_statistic"},
	} {
		if got := basisOf(c.kind, c.family); got != c.want {
			t.Errorf("%s of %s rests on %s", c.kind, c.family, got)
		}
	}
	if by, named := lorryPublisher([]string{stated, "invented_second", stated, "invented_bare"}); *by != "City of Example, Second" || !named {
		t.Errorf("network: %v %v", *by, named)
	}
	if by, named := lorryPublisher(nil); by != nil || named {
		t.Errorf("no network: %v %v", by, named)
	}
	if y := sinceYear(stated); y == nil || *y != 2015 || sinceYear("invented_bare") != nil {
		t.Errorf("since: %v", y)
	}
}

func TestAUnitIsCalledByItsNumber(t *testing.T) {
	for _, c := range []struct {
		id       string
		position *string
		want     string
	}{
		{"equipment:x:081-51", text("Aufzug 7"), "081-51"}, {"u1", text(" Fahrtreppe 51 - Ausgang"), "51"}, {"u1", text("zu Gleis 2"), ""}, {"u1", nil, ""},
	} {
		got := unitLabel(c.id, c.position)
		if got == nil && c.want != "" || got != nil && *got != c.want {
			t.Errorf("%s %v: %v", c.id, c.position, got)
		}
	}
}

func TestARoleIsStatedOrFollowsFromTheInterval(t *testing.T) {
	of := func(name string, never bool) string {
		return roleOf(provenance.Family{Source: access.Source{Family: name}, NeverStale: never})
	}
	if of(stated, true) != "sweep" || of("invented_bare", true) != "reference" || of("invented_bare", false) != "source" || of("dwd_warnings", false) != "warnings" {
		t.Error("roles")
	}
}
