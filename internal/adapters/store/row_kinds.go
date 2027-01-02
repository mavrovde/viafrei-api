package store

import (
	"context"
	"errors"
	"log/slog"
	"slices"
	"strings"
	"time"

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

// rowTables are the tables of the kinds of rows. A table whose key begins with
// the source is asked for the family's first row by that key's order, so its
// index answers whatever it holds. Every other is read once, for its distinct
// sources: asked with an exists for each family, a table of few sources is
// scanned whole for every family that has no row in it, by what PostgreSQL
// expects of it (lorry_sevas past 5 s, 2026-12-23; the surveyed stops 1.36 of the
// read's 1.48 s, 2026-12-31), and with more rows than fit its memory it is
// scanned so without the distinct too
// (TestNoTableOfTheKindsIsScannedForEachSource).
var rowTables = []rowTable{
	rowsOfTable("road_events", access.RowsRoadEvents, `s.source_ref in (select distinct e.source_feed from road_events e where e.deleted_at is null and `+notOperators("e")+`)`),
	rowsOfTable("opendata_roadworks", access.RowsCityWorks, firstRowOf("opendata_roadworks", "site_id")),
	rowsOfTable("domains.road_works", access.RowsCityWorks, `s.source_ref in (select distinct w.source_id from domains.road_works w)`),
	rowsOfTable("bfrk_stops", access.RowsStopSurvey, sourceIn("bfrk_stops")),
	rowsOfTable("lorry_sevas", access.RowsLorry+"sevas", openRowOf("lorry_sevas")),
	rowsOfTable("lorry_ivm", access.RowsLorry+"ivm", openRowOf("lorry_ivm")),
	rowsOfTable("lorry_hb", access.RowsLorry+"hb", openRowOf("lorry_hb")),
	rowsOfTable("lorry_city", access.RowsLorry+"city", openRowOf("lorry_city")),
	rowsOfTable("lorry_long_network", access.RowsLongLorry, openRowOf("lorry_long_network")),
	newRowTable("road_context_features", []string{access.RowsBorderCrossing, access.RowsMotorwayDetour, access.RowsRoadContext}, contextKinds()),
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

// contextKinds asks the open road context once for all sources, for its
// sources and then for those with a row of each kind answered on its own.
func contextKinds() string {
	open := func(kind, where string) string {
		return `select '` + kind + `'::text where s.source_ref in (select distinct c.source_feed from road_context_features c where c.closed_at is null` + where + `)`
	}
	return open(access.RowsRoadContext, "") + "\n  union all " + open(access.RowsBorderCrossing, ` and c.kind::text = '`+access.RowsBorderCrossing+`'`) +
		"\n  union all " + open(access.RowsMotorwayDetour, ` and c.kind::text = '`+access.RowsMotorwayDetour+`'`)
}

// sourceIn asks a table once for all sources.
func sourceIn(table string) string {
	return `s.source_ref in (select distinct r.source_feed from ` + table + ` r)`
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

// readRowKinds reads the kinds of rows each family has, for the register of
// probe, and keeps them (registerKept), with the sources that have rows and
// are not listed (readUnlisted). A table
// that cannot be read costs its own kinds and nothing else: the tables are
// then read one by one, and the families that had rows in the unread one at
// the last read keep them; at the first read they have none, so an answer
// read by them leaves the source out. It is logged, and the register is not
// refreshed (RegisterRefreshed). Only a read cut by its deadline fails.
func (s *Store) readRowKinds(ctx context.Context, tx pgx.Tx, probe string, at time.Time) error {
	kinds := map[string][]string{}
	unread := false
	if err := addRowKinds(ctx, tx, rowKindsRead, kinds); err != nil {
		if ctx.Err() != nil {
			return err
		}
		s.regKept.mu.Lock()
		before := s.regKept.kinds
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
			for f, rows := range before {
				for _, k := range rows {
					if slices.Contains(t.kinds, k) {
						kinds[f] = append(kinds[f], k)
					}
				}
			}
		}
	}
	for f, rows := range kinds {
		slices.Sort(rows)
		kinds[f] = slices.Compact(rows)
	}
	if err := s.readUnlisted(ctx, tx); err != nil {
		return err
	}
	s.rowsUnread.Store(unread)
	k := &s.regKept
	k.mu.Lock()
	k.kinds, k.kindsProbe, k.kindsAt = kinds, probe, at
	k.mu.Unlock()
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
