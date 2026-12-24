package roads_test

import (
	"slices"
	"testing"

	"github.com/mavrovde/viafrei-api/internal/domain/roads"
	"github.com/mavrovde/viafrei-api/internal/testkit/req"
)

func TestTheContextRulesTakeEachKindsRadius(t *testing.T) {
	req.Covers(t, "FR-ROAD-001")
	got := map[string]float64{}
	var kinds []string
	for _, r := range roads.ContextNearRules(roads.ContextRadii{WinterService: 1, LoadingZone: 2, PedestrianZone: 3, TrafficSignal: 4, BorderCrossing: 5, WorksDetour: 6, MotorwayDetour: 7}) {
		got[r.Kind] = r.RadiusM
		kinds = append(kinds, r.Kind)
	}
	want := map[string]float64{roads.ContextWinterService: 1, roads.ContextLoadingZone: 2, roads.ContextPedestrianZone: 3, roads.ContextTrafficSignal: 4,
		roads.ContextSignalInstalled: 4, roads.ContextBorderCrossing: 5, roads.ContextWorksDetour: 6, roads.ContextMotorwayDetour: 7}
	for k, v := range want {
		if got[k] != v {
			t.Errorf("%s: %v, want %v", k, got[k], v)
		}
	}
	if len(got) != len(want) || kinds[0] != roads.ContextWorksDetour || kinds[7] != roads.ContextBorderCrossing {
		t.Errorf("kinds %v", kinds)
	}
}

func TestOnlyTheKindsOfTheRulesAreRuled(t *testing.T) {
	req.Covers(t, "FR-ROAD-001")
	if !roads.ContextRuled(roads.ContextBorderCrossing) || roads.ContextRuled("invented_rank") || roads.ContextRuled("") {
		t.Error("which kinds have a rule")
	}
}

// A detour is never said to be in force: a motorway's is a standby route, a
// works detour one with dates.
func TestADetourIsStandbyOrDated(t *testing.T) {
	req.Covers(t, "FR-ROAD-001")
	for kind, want := range map[string]string{roads.ContextMotorwayDetour: roads.DetourStandby, roads.ContextWorksDetour: roads.DetourDated, roads.ContextWinterService: ""} {
		if got := roads.DetourStateOf(kind); got != want {
			t.Errorf("%s: %q, want %q", kind, got, want)
		}
	}
}

func TestContextEntriesAreGroupedByKind(t *testing.T) {
	req.Covers(t, "FR-ROAD-001")
	got := roads.ContextGroups([]roads.ContextEntry{{Kind: "a", ID: "1", Total: 9, Variants: map[string]int{"x": 9}}, {Kind: "a", ID: "2", Total: 9}, {Kind: "b", ID: "3", Total: 1}})
	if len(got) != 2 || got[0].Total != 9 || got[0].Variants["x"] != 9 || got[1].Kind != "b" ||
		!slices.EqualFunc(got[0].Items, []string{"1", "2"}, func(e roads.ContextEntry, id string) bool { return e.ID == id }) {
		t.Fatalf("%+v", got)
	}
	if got := roads.ContextGroups(nil); got == nil || len(got) != 0 {
		t.Errorf("none: %v", got)
	}
	e := roads.ContextEntry{Facts: map[string]any{"valid_from": "2026-12-21", "empty": "", "extra_km": 9.1}}
	if v := e.Fact("valid_from"); v == nil || *v != "2026-12-21" || e.Fact("empty") != nil || e.Fact("extra_km") != nil || e.Fact("none") != nil {
		t.Error("facts")
	}
}
