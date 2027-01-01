//go:build integration

package store_test

import (
	"testing"
	"time"

	"github.com/mavrovde/viafrei-api/internal/domain/roads"
)

// frozenRules lets the made-up families edge_a, edge_b and edge_c through as a
// public one is, and excludes edge_x.
const frozenRules = `do $rule$ declare d text; begin
  select pg_get_viewdef('public.contract_source_rules'::regclass) into d;
  execute 'create or replace view public.contract_source_rules as
    select * from (values (0, ''^edge_x$'', true, ''public'', ''open'', null::text, null::text, null::text),
                          (0, ''^edge_[abc]$'', false, ''public'', ''open'', null::text, null::text, null::text))
      t(priority, pattern, excluded, audience, display_class, terms_gate, hold_reason, origin_restriction)
    union all ' || rtrim(trim(d), ';');
end $rule$`

// frozenFamilies are the families of the made-up messages.
var frozenFamilies = []string{"edge_a", "edge_b", "edge_c", "edge_x"}

// frozenLands are a town of each of four Länder, 60 km apart: a message's Land
// is written with it, the nearest town's within 20 km.
const frozenLands = `insert into public.gazetteer_places (kind, name, name_norm, source_id, external_id, admin_code, population, geom)
  select 'city', 'Ort ' || l, 'ort ' || l, 'bkg_gvisys', 'edge-' || l, l || '999001', 5000, st_setsrid(st_makepoint(-19.25 + 2 * (n - 1), 74), 4326)::geography
    from unnest(array['01', '05', '09', '16']) with ordinality u(l, n)`

// frozenMessages are traffic messages of three families in four Länder and in
// none, on motorways, federal roads and none, running, over, ahead, closed,
// deleted and confidential: each of these by its own share of g, and each with
// words of its own, as a list of messages folds those that say the same.
const frozenMessages = `insert into public.road_events (feed_key, source_id, publication_id, version, payload, event_type, road_number, geom,
    overall_start, overall_end, source_feed, confidentiality, feed_ts, first_seen_at, updated_at, last_seen_at, closed_at, deleted_at)
  select 'edge', 'edge', 'e' || g, 1, '{}', (array['MaintenanceWorks', 'RoadOrCarriagewayOrLaneClosure', 'Accident', 'WeatherRelatedRoadConditions'])[1 + g % 4] || ' ' || g,
    (array['A801', 'A802', 'A803', 'A804', 'B80', null])[1 + g % 6], st_setsrid(st_makepoint(-19.5 + 2 * ((g / 3) % 5) + 0.01 * (g % 50), 74 + 0.002 * (g / 50)), 4326),
    now() - interval '3 days' + (g % 5) * interval '1 day', case when g % 7 = 0 then now() - interval '1 hour' when g % 7 < 4 then now() + interval '2 days' end,
    (array['edge_a', 'edge_b', 'edge_x'])[1 + (g / 15) % 3],
    case when g % 11 = 0 then 'internalUse' end, now(), now() - interval '4 days', now(), now(), case when g % 13 = 0 then now() end, case when g % 17 = 0 then now() end
  from generate_series(1, 1500) g`

// frozenRestricted are the messages of edge_c: an open one in the Land 01, and
// in 05 and 09 confidential ones alone, so a read that lets those through
// answers what it did not.
const frozenRestricted = `insert into public.road_events (feed_key, source_id, publication_id, version, payload, event_type, road_number, geom,
    overall_start, source_feed, confidentiality, feed_ts, first_seen_at, updated_at, last_seen_at)
  select 'edge', 'edge', 'c' || g, 1, '{}', 'Accident c' || g, 'A801', st_setsrid(st_makepoint(-19.25 + 2 * (g % 3), 74), 4326), now() - interval '3 days', 'edge_c',
    case when g % 3 > 0 then 'internalUse' end, now(), now() - interval '4 days', now(), now()
  from generate_series(0, 5) g`

// The Land of a place with no junction near it is the same when the junction
// is looked for no farther than the nearest in metres lies on the plane: far
// north, where a degree of longitude is a third of one of latitude, so that
// the two nearest are seldom one, between points at one distance, and at two
// points of one place.
func TestTheLandOfAPlaceFarFromAJunctionIsTheSame(t *testing.T) {
	grid := `from generate_series(0, 63) g cross join lateral (select st_setsrid(st_makepoint(-20 + 0.75 * (g % 8), 72 + 0.5 * (g / 8)), 4326)::geography p) p`
	_, cp := private(t,
		`insert into public.tmc_locations (cid, tabcd, lcd, lcl_version, class, tcd, stcd, road_number, junction_no, name, geom)
		 select 58, 1, 800000 + g, '22.0', 'P', 1, 3, 'A801', g::text, 'Punkt ' || g, p.p `+grid,
		`insert into public.tmc_locations (cid, tabcd, lcd, lcl_version, class, tcd, stcd, road_number, junction_no, name, geom)
		 select 58, 1, 799000 + g, '22.0', 'P', 1, 3, 'A802', g::text, 'Punkt ' || g, p.p `+grid+` where g % 5 = 0`,
		`insert into public.gazetteer_places (kind, name, name_norm, source_id, external_id, admin_code, population, geom)
		 select 'city', 'Ort ' || g, 'ort ' || g, 'bkg_gvisys', 'edge-' || g, lpad((1 + (g * 5) % 16)::text, 2, '0') || '999' || lpad(g::text, 3, '0'), 5000, p.p `+grid)
	var grids, cases [][]any
	for i := range 24 {
		for k := range 14 { // the radius says only whether a junction is near
			grids = append(grids, []any{71.6 + 0.19*float64(i), -20.6 + 0.47*float64(k), 9000.0 * float64(k%2)})
		}
	}
	for i := range 7 { // halfway between two points and among four
		cases = append(cases, []any{72.0, -19.625 + 0.75*float64(i), 1000.0}, []any{72.25 + 0.5*float64(i), -20.0, 1000.0}, []any{72.25, -19.625 + 0.75*float64(i), 1000.0})
	}
	cases = append(cases, []any{0.0, 0.0, 1000.0}, []any{-60.0, 170.0, 1000.0}, []any{52.5, 13.4, 100000.0})
	t.Run("all around", func(t *testing.T) { sameAsFrozen(t, cp, "api_states_near", grids, 300) })
	t.Run("between junctions and far off", func(t *testing.T) { sameAsFrozen(t, cp, "api_states_near", cases, 21) })
}

// The lists, the messages and the placements of a Land are the same when its
// messages are read by their index: for four Länder, for de, for a Land with
// none and for no families, now, before and later, with messages of no Land,
// of an excluded family, closed, deleted and confidential beside them.
func TestTheMessagesOfALandAreTheSameReadByTheirLand(t *testing.T) {
	_, cp := private(t, frozenRules, frozenLands, frozenMessages, frozenRestricted, `analyse public.road_events`)
	classes := strs(roads.Classes[:len(roads.Classes)-1])
	now := time.Now()
	var messages [][]any
	for _, l := range []struct {
		land    string
		atLeast int
	}{{"de", 6}, {"01", 6}, {"05", 6}, {"09", 6}, {"16", 6}, {"12", 0}, {"zz", 0}} {
		land := l.land
		var situations [][]any
		for _, families := range [][]string{frozenFamilies, {"edge_a"}, {"edge_c"}, {"edge_x"}, {}} {
			for _, at := range []time.Time{now, now.Add(-36 * time.Hour), now.Add(36 * time.Hour)} {
				messages = append(messages, []any{families, at, land})
				for _, filter := range filters(families, at) {
					// every class, and a page of the motorways
					situations = append(situations, with(filter, land, classes, false, classes, int64(2000), at, at, int64(0), int32(0), int32(0), false, []string{}),
						with(filter, land, []string{"motorway"}, false, classes, int64(21), at, at, int64(0), int32(0), int32(0), false, []string{}))
				}
			}
		}
		t.Run("api_state_situations/"+land, func(t *testing.T) {
			sameAsFrozen(t, cp, "api_state_situations", situations, l.atLeast, []string{}, []string{}, []string{}, []string{})
		})
	}
	t.Run("api_state_messages", func(t *testing.T) { sameAsFrozen(t, cp, "api_state_messages", messages, 30) })
	t.Run("api_state_placed", func(t *testing.T) { sameAsFrozen(t, cp, "api_state_placed", messages, 24) })
}

// The motorway list is the same when the register is read once and only its
// roads' situations are: roads one register holds, both or neither, with and
// without junctions, a federal road's and roadless messages, one road, the
// roads of a Land, a limit and a road of none.
func TestTheMotorwayListIsTheSameReadFromItsRegister(t *testing.T) {
	_, cp := private(t, frozenRules, frozenLands, frozenMessages,
		`insert into public.tmc_locations (cid, tabcd, lcd, lcl_version, class, tcd, stcd, road_number, junction_no, name, geom)
		 select 58, 1, 810000 + g, '22.0', 'P', 1 + (g % 3) / 2, 3, (array['A801', 'A803', 'A805', 'B80'])[1 + g % 4], g::text, case when g % 5 > 0 then 'Punkt ' || g end,
		        st_setsrid(st_makepoint(-19.5 + 0.1 * g, 74), 4326)::geography from generate_series(1, 90) g`,
		`insert into public.tmc_locations (cid, tabcd, lcd, lcl_version, class, tcd, stcd, road_number, geom) values (58, 1, 820000, '22.0', 'P', 1, 3, 'A806', st_setsrid(st_makepoint(-19, 74), 4326)::geography)`,
		`insert into public.autobahn_roads (road) values ('A802'), ('A803'), ('A807') on conflict do nothing`)
	var cases [][]any
	now := time.Now()
	for _, families := range [][]string{frozenFamilies, {"edge_b"}, {}} {
		for _, at := range []time.Time{now, now.Add(-36 * time.Hour), now.Add(36 * time.Hour)} {
			for _, road := range []string{"", "A801", "A802", "A803", "A804", "A806", "A807", "B80", "A0"} {
				cases = append(cases, []any{families, "", road, int64(200), at, []string{}})
			}
			cases = append(cases, []any{families, "", "", int64(3), at, []string{}}, []any{families, "05", "", int64(200), at, []string{"A801", "A804", "A807"}},
				[]any{families, "zz", "", int64(200), at, []string{}})
		}
	}
	for _, name := range []string{"api_motorways", "api_motorways_live_land"} {
		t.Run(name, func(t *testing.T) {
			sameAsFrozen(t, cp, name, cases, 100, []string{}, []string{}, []string{}, []string{})
		})
	}
}
