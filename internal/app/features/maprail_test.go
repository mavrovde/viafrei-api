package features_test

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/mavrovde/viafrei-api/internal/app/features"
	"github.com/mavrovde/viafrei-api/internal/domain/access"
	"github.com/mavrovde/viafrei-api/internal/domain/transit"
)

func (m *mapFake) MapRailDelays(_ context.Context, fams []string, chunk int) (transit.MapDelayBoard, error) {
	m.layerCalls++
	m.gotLayerFams, m.gotChunk = fams, chunk
	return transit.MapDelayBoard{Stations: m.delays}, m.layerErr
}

// The rail delay layer draws the stations the platform's map draws (a late
// or bad state), in the store's order, credits the register and the
// realtime families of those alone, and states the share-alike notice in
// the asked language, then the families' credits; drawing none it credits
// none and states no line.
func TestMapRailDelaysDrawTheLateAndBadStations(t *testing.T) {
	m, _ := newMap(t)
	m.reg = append(slices.Clone(layerRegister), access.Terms{Family: "delfi_siri_et_zz", Domain: "transit", UseClasses: all, Version: "v1"},
		access.Terms{Family: "delfi_siri_et_yy", Domain: "transit", UseClasses: all, Version: "v1"})
	siri := "Echtzeitdaten: DELFI e.V. via Mobilithek, Datensätze „DELFI-Realtime SIRI ET“ (Bahndaten), CC BY-SA, bearbeitet"
	m.texts = map[string]string{"delfi_siri_et_zz": siri, transit.MapStationFamily: "DB InfraGO AG"}
	m.delays = []transit.MapDelayStation{
		{Slug: "hamburg-hbf", Name: "Hamburg Hbf", Counts: transit.MapDelayCounts{Departures: 10, Cancelled: 3}, Families: []string{"delfi_siri_et_zz"}},
		{Slug: "fine-hbf", Name: "Fine Hbf", Counts: transit.MapDelayCounts{Departures: 40, Late: 3}, Families: []string{"delfi_siri_et_yy"}},
		{Slug: "quiet", Name: "Quiet"},
		{Slug: "koeln-hbf", Name: "Köln Hbf", Counts: transit.MapDelayCounts{Departures: 40, Late: 4}, Families: []string{"delfi_siri_et_zz"}},
	}
	s := features.New(features.Repositories{Register: m, MapLayers: m}, features.Settings{Language: "de", MapDelayChunk: 7}, func() time.Time { return now })
	ctx := context.Background()
	k := key("commercial", []access.Scope{"transit"}, transit.MapStationFamily, "delfi_siri_et_zz", "delfi_siri_et_yy")
	a, err := s.MapRailDelays(ctx, k, "en")
	want := []transit.MapDelayItem{{Slug: "hamburg-hbf", State: transit.MapDelayBad, Label: "Hamburg Hbf"}, {Slug: "koeln-hbf", State: transit.MapDelayLate, Label: "Köln Hbf"}}
	if err != nil || !slices.Equal(a.Items, want) || m.gotChunk != 7 ||
		!slices.Equal(m.gotLayerFams, []string{transit.MapStationFamily, "delfi_siri_et_yy", "delfi_siri_et_zz"}) ||
		!slices.Equal(famNames(a.Meta.Families), []string{transit.MapStationFamily, "delfi_siri_et_zz"}) {
		t.Fatalf("%+v %v %v", a, m.gotLayerFams, err)
	}
	if lines := strings.Split(a.Lines, "\n"); len(lines) != 3 || !strings.HasPrefix(lines[0], "The rail layer with delay colours") ||
		!strings.Contains(lines[0], "data from DELFI-Realtime SIRI ET licensed") || !strings.HasSuffix(lines[0], "under CC BY-SA 4.0.") ||
		lines[1] != "DB InfraGO AG" || lines[2] != siri {
		t.Errorf("lines %q", a.Lines)
	}
	// The instance's language when none is asked; a dataset no text quotes
	// is the platform's fallback.
	m.texts = nil
	if a, err = s.MapRailDelays(ctx, k, ""); err != nil || !strings.HasPrefix(a.Lines, "Die Bahn-Ebene") || !strings.Contains(a.Lines, "Daten aus DELFI-Realtime SIRI ET, die") {
		t.Fatalf("de: %q %v", a.Lines, err)
	}
	// None drawn: none credited, no line, an empty list.
	m.delays = m.delays[1:3]
	if a, err = s.MapRailDelays(ctx, k, "en"); err != nil || a.Items == nil || len(a.Items) != 0 || len(a.Meta.Families) != 0 || a.Lines != "" {
		t.Fatalf("none: %+v %v", a, err)
	}
	m.layerErr = errStore
	if _, err = s.MapRailDelays(ctx, k, "en"); !errors.Is(err, errStore) {
		t.Fatalf("store: %v", err)
	}
	m.layerErr, m.layerCalls = nil, 0
	if _, err = s.MapRailDelays(ctx, key("commercial", []access.Scope{"roads"}, "w1"), "en"); !errors.Is(err, access.ErrNonePermitted) || m.layerCalls != 0 {
		t.Fatalf("not permitted: %v after %d reads", err, m.layerCalls)
	}
}
