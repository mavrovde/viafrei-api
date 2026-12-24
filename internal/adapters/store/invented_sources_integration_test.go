//go:build integration

package store_test

import (
	"context"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/mavrovde/viafrei-api/internal/adapters/store"
	"github.com/mavrovde/viafrei-api/internal/domain/access"
	"github.com/mavrovde/viafrei-api/internal/domain/geo"
	"github.com/mavrovde/viafrei-api/internal/domain/roads"
	"github.com/mavrovde/viafrei-api/internal/testkit/pgtest"
	"github.com/mavrovde/viafrei-api/internal/testkit/req"
)

// invented is a source no code, setting, plan or register row names.
const invented = "invented-source"

// lorryRowOf is an open row of the invented source in a lorry table.
func lorryRowOf(table, layer, columns, values string) string {
	return `insert into public.` + table + ` (source_feed, source_publisher, feature_key, layer, geom, first_seen_at` + columns + `)
 values ('` + invented + `', 'p', 'k1', '` + layer + `', st_setsrid(st_makepoint(4.2, 54.2), 4326)::geography, now()` + values + `)`
}

// lorryTables are the lorry networks' tables, by the kind of their rows. They
// keep the rows that are closed.
var lorryTables = map[string]string{access.RowsLorry + "sevas": "lorry_sevas", access.RowsLorry + "ivm": "lorry_ivm", access.RowsLorry + "hb": "lorry_hb",
	access.RowsLorry + "city": "lorry_city", access.RowsLongLorry: "lorry_long_network"}

// TestASourceNobodyKnowsAnswersByItsRowAlone: for each table a source may
// write into, a source registered with its facts and one row, while the
// service runs, is in the answers that read the table at the next read of the
// register, by the kind of its rows or by its topic; once its facts do not
// show it, or a lorry network's only row is closed, it is in none. A table whose own check names the sources it takes
// (viafrei-database) is asked without that check: this is the API's side.
func TestASourceNobodyKnowsAnswersByItsRowAlone(t *testing.T) {
	store.UnknownToThePlatform(t)
	req.Covers(t, "SEC-030")
	now := time.Now()
	lorry := func(vehicle string) func(context.Context, *store.Store, []string) ([]string, error) {
		return func(ctx context.Context, st *store.Store, families []string) ([]string, error) {
			at := geo.Point{Lat: 54.2, Lon: 4.2}
			rules, err := st.LorryRules(ctx, roads.LorryQuery{Vehicle: vehicle, At: &at, RadiusM: 1000, Limit: 50}, families)
			var out []string
			for _, r := range rules {
				out = append(out, r.Family)
			}
			return out, err
		}
	}
	// measured asks the motorway's measured state of the sites' or the lanes'
	// families; the other half's rows belong to the source as well.
	measured := func(ctx context.Context, st *store.Store, families []string) ([]string, error) {
		r, err := st.Motorway(ctx, roads.MotorwayQuery{Road: "A99", Limit: 10, Now: now, Measured: families, Lanes: families})
		if err != nil || r.Measured == nil {
			return nil, err
		}
		return r.Measured.Families, nil
	}
	standing := func(ctx context.Context, st *store.Store, families []string) ([]string, error) {
		r, err := st.MotorwayContext(access.WithAudience(ctx, access.AudienceOwn), "A101", families, now)
		var out []string
		for _, v := range r.Rows {
			out = append(out, v.Family)
		}
		for _, v := range r.Standing {
			out = append(out, v.Family)
		}
		return out, err
	}
	for name, c := range map[string]struct {
		// kind of rows the source is read by; empty when by its topic.
		kind string
		seed []string
		// was are the sources the seed names, each replaced by the invented one.
		was  []string
		rows func(context.Context, *store.Store, []string) ([]string, error)
	}{
		"traffic cameras": {access.RowsWebcam, webcamsSeed, []string{"hh_verkehrskameras"}, func(ctx context.Context, st *store.Store, families []string) ([]string, error) {
			r, err := st.MotorwayWebcams(ctx, "A101", families)
			var out []string
			for _, v := range r.Rows {
				out = append(out, v.Family)
			}
			return out, err
		}},
		"cameras and context around a place": {"", contextNearSeed, []string{"ctx_near", "hh_verkehrskameras"}, func(ctx context.Context, st *store.Store, families []string) ([]string, error) {
			r, err := st.RoadContext(ctx, contextQuery(now), families)
			var out []string
			if len(r.Rows) > 0 && len(r.Cameras) > 0 {
				out = append(out, r.Rows[0].Family)
			}
			return out, err
		}},
		"border crossings": {access.RowsBorderCrossing, contextSeed(), []string{"bb_grenzuebergaenge"}, standing},
		"signed detours":   {access.RowsMotorwayDetour, contextSeed(), []string{"hh_bedarfsumleitungen"}, standing},
		"detour lists":     {access.RowsMotorwayDetour, contextSeed(), []string{"bw_bedarfsumleitungen"}, standing},
		"measured traffic": {access.RowsMeasured, append([]string{`alter table public.los_state drop constraint if exists los_state_source_registered`}, motorwaySeed...),
			[]string{"los_nrw_sites", "los_nrw"}, measured},
		"measured lanes": {access.RowsMeasuredLanes, append([]string{`alter table public.los_lane_state drop constraint if exists los_lane_state_source_registered`}, motorwaySeed...),
			[]string{"los_nrw_lane_sites", "los_nrw_lanes", "los_nrw_sites"}, measured},
		"stop surveys": {access.RowsStopSurvey, surveySeed, []string{"dresden_bf_haltestellen"}, func(ctx context.Context, st *store.Store, families []string) ([]string, error) {
			r, err := st.StopSurveys(ctx, []string{"de:99998:2"}, families)
			var out []string
			for _, v := range r {
				out = append(out, v.Family)
			}
			return out, err
		}},
		"station platforms": {access.RowsPlatform, []string{`insert into public.station_accessibility (element_id, element_kind, stop_place_id, eva_nos, has_assessment,
		  step_free_access, platform_height_cm, first_seen_at, last_seen_at, source_feed, source_publisher)
		  values ('q1', 'quay', 'sp-9', '{8099001}', true, 'true', 76, now(), now(), '` + invented + `', 'p')`}, nil,
			func(ctx context.Context, st *store.Store, families []string) ([]string, error) {
				r, err := st.Platforms(ctx, []string{"8099001"}, families)
				var out []string
				for _, v := range r {
					out = append(out, v.Family)
				}
				return out, err
			}},
		"speed checks": {"", []string{`insert into public.speed_enforcement (source_feed, source_publisher, external_id, attribution_id, kind, geom, street)
		  values ('` + invented + `', 'p', 'x1', 'a', 'fixed', st_setsrid(st_makepoint(4.2, 54.2), 4326)::geography, 'Ring')`}, nil,
			func(ctx context.Context, st *store.Store, families []string) ([]string, error) {
				r, err := st.SpeedCameras(ctx, roads.SpeedQuery{At: geo.Point{Lat: 54.2, Lon: 4.2}, RadiusM: 1000, Today: now, Limit: 10}, families)
				var out []string
				for _, v := range r.Official {
					out = append(out, v.Family)
				}
				return out, err
			}},
		"road messages": {access.RowsRoadEvents, []string{eventOf(invented)}, nil, func(ctx context.Context, st *store.Store, families []string) ([]string, error) {
			// Which answers read the message is TestTheAnswersOfASource…'s;
			// here, that the source is one of those with messages.
			return families, nil
		}},
		"lorry network, several towns": {access.RowsLorry + "sevas", []string{`alter table public.lorry_sevas drop constraint if exists lorry_sevas_source`,
			lorryRowOf("lorry_sevas", "restriction", ", kind, value, unit", ", 'height', 3.8, 'm'")}, nil, lorry("lorry")},
		"lorry network, a country": {access.RowsLorry + "ivm", []string{`alter table public.lorry_ivm drop constraint if exists lorry_ivm_source, drop constraint if exists lorry_ivm_layer`,
			lorryRowOf("lorry_ivm", "restriction", ", kind", ", 'ban'")}, nil, lorry("lorry")},
		"lorry heights as published": {access.RowsLorry + "hb", []string{`alter table public.lorry_hb drop constraint if exists lorry_hb_source`,
			lorryRowOf("lorry_hb", "restriction", ", kind, published_text, publisher_id", ", 'height', '3,8 m', '1'")}, nil, lorry("lorry")},
		"lorry rules of a city": {access.RowsLorry + "city", []string{lorryRowOf("lorry_city", "restriction", ", kind", ", 'ban'")}, nil, lorry("lorry")},
		"long lorry roads":      {access.RowsLongLorry, []string{lorryRowOf("lorry_long_network", "long_lorry", ", road", ", 'A 1'")}, nil, lorry("long_lorry")},
	} {
		t.Run(name, func(t *testing.T) {
			st, cp := private(t)
			st.WithRegisterSnapshot(0, 0).WithReferenceVersions(0)
			seen := func(when string, want bool) {
				t.Run(when, func(t *testing.T) {
					families := inventedFamilies(t, st, c.kind)
					got, err := c.rows(bounded(t), st, families)
					if err != nil || slices.Contains(got, invented) != want {
						t.Errorf("rows of %v, %v, want the invented source's %t", got, err, want)
					}
				})
			}
			seen("not registered", false)
			// The networks that are share-alike take a source of their licence alone.
			label, alike := "dl-de/by-2-0", c.kind == access.RowsLorry+"sevas" || c.kind == access.RowsLorry+"ivm"
			if alike {
				label = "ODbL 1.0"
			}
			openFor(t, cp, invented, label, alike)
			plantInvented(t, cp, c.seed, c.was)
			seen("registered, with its row", true)
			if table := lorryTables[c.kind]; table != "" {
				ownerExec(t, cp, `update public.`+table+` set closed_at = now() where source_feed = '`+invented+`'`)
				seen("its row closed", false)
				if got := inventedFamilies(t, st, c.kind); slices.Contains(got, invented) {
					t.Errorf("its row closed: still one of the sources of %s, %v", table, got)
				}
				ownerExec(t, cp, `update public.`+table+` set closed_at = null where source_feed = '`+invented+`'`)
				seen("its row open again", true)
			}
			stateFacts(t, cp, invented, "{display,shown}", "false")
			seen("not shown any more", false)
		})
	}
}

// inventedFamilies are the families the site's key may read of those with
// rows of kind, or of the topic roads when kind is empty, by the register as
// it is now.
func inventedFamilies(t *testing.T, st *store.Store, kind string) []string {
	t.Helper()
	reg, err := st.Register(bounded(t))
	if err != nil {
		t.Fatal(err)
	}
	families := access.Answering(reg, "roads")
	if kind != "" {
		families = access.WithRows(nil, reg, kind)
	}
	gate := access.NewGate(reg, access.Plan{Name: "site", UseClass: "consumer", Sources: []string{access.EverySource}}, access.AudienceOwn, nil, nil)
	return slices.DeleteFunc(families, func(f string) bool { return !gate.Permits(f) })
}

// plantInvented writes seed with each source it names in was as the invented
// one; the seed's other sources are open by their facts first, as the
// database asks of a table shown to everybody.
func plantInvented(t *testing.T, cp *pgtest.DB, seed, was []string) {
	t.Helper()
	for _, other := range []string{"bb_grenzuebergaenge", "hh_bedarfsumleitungen", "bw_bedarfsumleitungen", "stale_detours",
		"los_nrw", "los_nrw_sites", "los_nrw_lanes", "los_nrw_lane_sites", "bfrk_spnv", "vbb_haltestellenzugaenge"} {
		if !slices.Contains(was, other) && slices.ContainsFunc(seed, func(q string) bool { return strings.Contains(q, "'"+other+"'") }) {
			openFor(t, cp, other, "", false)
		}
	}
	for _, q := range seed {
		for _, w := range was {
			q = strings.ReplaceAll(q, "'"+w+"'", "'"+invented+"'")
		}
		// Two sources of a seed that become one are named once.
		q = strings.ReplaceAll(q, "array['"+invented+"', '"+invented+"']", "array['"+invented+"']")
		ownerExec(t, cp, q)
	}
}
