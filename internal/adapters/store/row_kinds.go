package store

import (
	"context"
	"errors"
	"log/slog"
	"slices"
	"strings"

	"github.com/jackc/pgx/v5"

	"github.com/mavrovde/viafrei-api/internal/domain/access"
)

// rowTable is a table whose rows let an answer read their source, and the
// kinds those rows are (access.Terms.Rows).
type rowTable struct {
	name  string
	kinds []string
	// arm selects, of the family s.source_ref, the kinds of the rows it has.
	arm string
	// alone reads the arm of every family.
	alone stmt
}

// rowTables are the tables of the kinds of rows. A large one is asked for the
// family's first row by its key's order, so its index answers: as an exists,
// a table of one source is scanned whole for every other family (lorry_sevas,
// 246 MB on prod: past 5 s, 2026-12-23). A small one is read once for all
// families: as an exists the surveyed stops, which few sources have, were
// scanned whole for every other source, 1.36 of the read's 1.48 s
// (2026-12-31; 0.09 s since).
var rowTables = []rowTable{
	rowsOfTable("road_events", access.RowsRoadEvents, `exists (select from road_events e where e.source_feed = s.source_ref and e.deleted_at is null)`),
	rowsOfTable("opendata_roadworks", access.RowsCityWorks, firstRowOf("opendata_roadworks", "site_id")),
	rowsOfTable("domains.road_works", access.RowsCityWorks, `s.source_ref in (select w.source_id from domains.road_works w)`),
	rowsOfTable("bfrk_stops", access.RowsStopSurvey, sourceIn("bfrk_stops")),
	rowsOfTable("lorry_sevas", access.RowsLorry+"sevas", openRowOf("lorry_sevas")),
	rowsOfTable("lorry_ivm", access.RowsLorry+"ivm", openRowOf("lorry_ivm")),
	rowsOfTable("lorry_hb", access.RowsLorry+"hb", openRowOf("lorry_hb")),
	rowsOfTable("lorry_city", access.RowsLorry+"city", openRowOf("lorry_city")),
	rowsOfTable("lorry_long_network", access.RowsLongLorry, openRowOf("lorry_long_network")),
	newRowTable("road_context_features", []string{access.RowsBorderCrossing, access.RowsMotorwayDetour, access.RowsRoadContext}, `select k.kind from (select c.source_feed, array_append(array_agg(distinct c.kind::text) filter (where c.kind in ('`+access.RowsBorderCrossing+`', '`+access.RowsMotorwayDetour+`')), '`+access.RowsRoadContext+`') kinds
                 from road_context_features c where c.closed_at is null group by c.source_feed) c cross join lateral unnest(c.kinds) k(kind)
                where c.source_feed = s.source_ref`),
	rowsOfTable("bw_detours", access.RowsMotorwayDetour, sourceIn("bw_detours")),
	rowsOfTable("hh_cameras", access.RowsWebcam, sourceIn("hh_cameras")),
	rowsOfTable("los_sites", access.RowsMeasured, sourceIn("los_sites")),
	rowsOfTable("los_state", access.RowsMeasured, sourceIn("los_state")),
	rowsOfTable("los_lane_sites", access.RowsMeasuredLanes, sourceIn("los_lane_sites")),
	rowsOfTable("los_lane_state", access.RowsMeasuredLanes, sourceIn("los_lane_state")),
	rowsOfTable("station_accessibility", access.RowsPlatform, sourceIn("station_accessibility")),
	rowsOfTable("road_weather_stations", access.RowsRoadStation, sourceIn("road_weather_stations")),
}

func firstRowOf(table, key string) string {
	return `(select r.` + key + ` from ` + table + ` r where r.source_feed = s.source_ref order by r.` + key + ` limit 1) is not null`
}

// openRowOf is a row of a lorry network that is not closed: closed rows are
// kept in these tables, and a network that has no other is answered by none.
func openRowOf(table string) string {
	return `(select r.feature_key from ` + table + ` r where r.source_feed = s.source_ref and r.closed_at is null order by r.feature_key limit 1) is not null`
}

func sourceIn(table string) string {
	return `s.source_ref in (select r.source_feed from ` + table + ` r)`
}

func rowsOfTable(name, kind, where string) rowTable {
	return newRowTable(name, []string{kind}, `select '`+kind+`'::text where `+where)
}

func newRowTable(name string, kinds []string, arm string) rowTable {
	return rowTable{name: name, kinds: kinds, arm: arm, alone: named("api_register_rows_"+strings.ReplaceAll(name, ".", "_"), rowKindsSQL(arm))}
}

func rowKindsSQL(arms string) string {
	return `select s.source_ref, k.kind from contract_sources s cross join lateral (` + arms + `) k(kind)`
}

// rowKindsRead is every table's kinds in one statement (rowTables).
var rowKindsRead = named("api_register_rows", func() string {
	arms := make([]string, len(rowTables))
	for i, t := range rowTables {
		arms[i] = t.arm
	}
	return rowKindsSQL(strings.Join(arms, "\n  union all "))
}())

// readRowKinds puts the kinds of rows each family has into items. A table
// that cannot be read costs its own kinds and nothing else: the tables are
// then read one by one, and the families that had rows in the unread one at
// the last read keep them; at the first read they have none, so an answer
// read by them leaves the source out. It is logged, and the register is not
// refreshed (RegisterRefreshed). Only a read cut by its deadline fails.
func (s *Store) readRowKinds(ctx context.Context, tx pgx.Tx, items []access.Terms) error {
	kinds := map[string][]string{}
	unread := false
	if err := addRowKinds(ctx, tx, rowKindsRead, kinds); err != nil {
		if ctx.Err() != nil {
			return err
		}
		s.regKept.mu.Lock()
		before := s.regKept.items
		s.regKept.mu.Unlock()
		for _, t := range rowTables {
			err := addRowKinds(ctx, tx, t.alone, kinds)
			if err == nil {
				continue
			}
			if ctx.Err() != nil {
				return err
			}
			unread = true
			s.log.Error("store: a table that says which sources an answer reads could not be read; the sources known to have rows in it are kept, a new one is not found",
				slog.String("table", t.name), slog.String("error", err.Error()))
			for _, f := range before {
				for _, k := range f.Rows {
					if slices.Contains(t.kinds, k) {
						kinds[f.Family] = append(kinds[f.Family], k)
					}
				}
			}
		}
	}
	for i := range items {
		rows := kinds[items[i].Family]
		slices.Sort(rows)
		items[i].Rows = slices.Compact(rows)
	}
	s.rowsUnread.Store(unread)
	return nil
}

// addRowKinds adds what q answers to kinds, under a savepoint: a statement
// that fails adds nothing and leaves the read's other statements theirs.
func addRowKinds(ctx context.Context, tx pgx.Tx, q stmt, kinds map[string][]string) error {
	sp, err := tx.Begin(ctx)
	if err != nil {
		return err
	}
	type row struct{ Source, Kind string }
	rows, _ := run(ctx, sp, q) // a failed query surfaces through CollectRows
	read, err := pgx.CollectRows(rows, pgx.RowToStructByPos[row])
	if err != nil {
		return errors.Join(err, sp.Rollback(ctx))
	}
	for _, r := range read {
		kinds[r.Source] = append(kinds[r.Source], r.Kind)
	}
	return sp.Commit(ctx)
}
