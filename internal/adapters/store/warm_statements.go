package store

import (
	"context"
	"fmt"
	"slices"
	"time"
)

// placePageStatements are the named statements a place page's cards run
// (listPlaceCards) and the sources' provenance: what a new connection
// prepares when db.warm_statements names none, so the site's most asked
// page never pays their parse and analysis on a fresh connection.
// api_provenance and api_provenance_all stay beside the split pair
// (api_provenance_static, api_provenance_fresh): they answer when
// db.provenance_snapshot_ttl is 0s.
var placePageStatements = []string{
	"api_area_messages", "api_area_messages_sweeps", "api_area_situations", "api_area_situations_sweeps", "api_bays_near", "api_charging_bays", "api_charging_feed_register",
	"api_charging_in_radius", "api_charging_near", "api_city_counts_near", "api_city_counts_past", "api_city_states_near", "api_coach_departures", "api_feeding_holdings", "api_lamp_warnings_near",
	"api_location_place", "api_lorry_long_near", "api_lorry_place_city", "api_lorry_place_hb", "api_lorry_place_ivm",
	"api_lorry_place_sevas", "api_motorway_meets", "api_motorway_summary", "api_motorways", "api_nearby_junctions_gazetteer",
	"api_nearby_junctions_osm", "api_nearby_motorways", "api_nearby_need_food", "api_nearby_need_garage",
	"api_nearby_need_groceries", "api_nearby_need_health", "api_nearby_need_lodging", "api_nearby_need_money",
	"api_nearby_need_police", "api_nearby_need_toilets", "api_parking_circles", "api_parking_forecast", "api_parking_lands_address", "api_parking_lands_centroid", "api_parking_near_families", "api_parking_nearby_osm",
	"api_parking_nearest_charging", "api_parking_osm_near", "api_parking_road_context",
	"api_place_by_id", "api_place_neighbours", "api_platform_access", "api_provenance", "api_provenance_all",
	"api_provenance_fresh", "api_provenance_static", "api_provenance_static_probe", "api_register_probe", "api_road", "api_road_context_near", "api_road_coverage",
	"api_road_forecast_near", "api_road_lamp_messages", "api_road_lamp_warnings", "api_road_sources",
	"api_road_stations_loaded", "api_rule_topic", "api_schema_facts", "api_sharing_nearest", "api_sharing_stations_near", "api_sharing_vehicles_near", "api_speed_official", "api_speed_official_cells",
	"api_speed_osm", "api_states_near", "api_stations_by_ids", "api_stop_boards_next", "api_stop_surveys", "api_stops_facilities", "api_stops_near", "api_traffic_cameras_near",
	"api_weather_warnings_here", "api_weather_warnings_page", "api_zone_entries", "api_zones_at",
}

// PlacePageStatements are the names of placePageStatements.
func PlacePageStatements() []string { return slices.Clone(placePageStatements) }

// warmStatements are the statements names (db.warm_statements) stands for:
// the place page's when it names none. A name that is no statement is an
// error, which refuses boot.
func warmStatements(names []string) ([]stmt, error) {
	if len(names) == 0 {
		names = placePageStatements
	}
	namedMu.Lock()
	defer namedMu.Unlock()
	out := make([]stmt, 0, len(names))
	for _, n := range names {
		s, ok := namedStmts[n]
		if !ok {
			return nil, fmt.Errorf("store: db.warm_statements: %q is not a statement of the service", n)
		}
		out = append(out, s)
	}
	return out, nil
}

// WarmSettings are the start warm-up's settings: the connections it opens
// (db.warm_connections, 0 for every one of db.pool_max) and the statements
// each new connection prepares (db.warm_statements).
func (s *Store) WarmSettings() Warmth { return Warmth{Conns: s.warmConns, Stmts: s.warmStmts} }

// WarmPool opens db.warm_connections connections (every one of db.pool_max
// when 0) before the instance is ready, side by side; each prepares
// db.warm_statements as it opens (PoolConfig's AfterConnect). It only
// prepares: a statement's plan is made by its executions, with their
// arguments, which a warm-up does not have. Bounded by deadline.request; a
// connection that cannot be opened is its error, the ones opened counted.
func (s *Store) WarmPool(ctx context.Context) (Warmth, error) {
	n := s.warmConns
	if n == 0 {
		n = int(s.pool.Config().MaxConns)
	}
	ctx, cancel := context.WithTimeout(ctx, s.request)
	defer cancel()
	start := time.Now()
	w, err := s.open(ctx, n, nil)
	w.Stmts = s.warmStmts
	args := []any{"connections", w.Conns, "statements", w.Stmts, "took", time.Since(start).Round(time.Millisecond)}
	if err != nil {
		s.log.Warn("store: the pool's start warm-up ended early", append(args, "err", err)...)
	} else {
		s.log.Info("store: the pool is warm at start", args...)
	}
	return w, err
}
