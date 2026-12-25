package store

import (
	"context"
	"log/slog"
	"slices"
	"strings"

	"github.com/jackc/pgx/v5"
)

// oneSource are the tables one source fills (their source_id has a default),
// and mixedSources those that several fill, each read by its key
// (source_id, external_id): the tables the places are read from.
var (
	oneSource    = []string{"osm_addresses", "osm_pois", "osm_boundary_de", "osm_streets", "osm_speed_cameras"}
	mixedSources = []string{"gazetteer_places"}
)

// sourceOfTable is the source that fills the table, one of oneSource: that of
// its first row; null for an empty table.
func sourceOfTable(table string) string {
	return `(select z.source_id from ` + table + ` z order by z.id limit 1)`
}

// ofFamilies is whether the row a of the table, one of oneSource, is of the
// families fams (an expression, text[], of no column of the statement's own
// tables). The source of the table is asked first and once, so a read whose
// families do not hold it answers nothing without touching the table. A
// nearest-neighbour or window read filtered by the row's source alone walks
// its whole index for a row it never finds: for 70 minutes on 2026-12-25 the
// addresses' source was missing from the register, and every description of a
// position read 19.6 million addresses until its deadline.
func ofFamilies(table, a, fams string) string {
	return heldBy(table, fams) + ` and ` + a + `.source_id = any(` + fams + `)`
}

// heldBy is whether the families fams hold the source of the table (ofFamilies).
func heldBy(table, fams string) string {
	return `(select ` + sourceOfTable(table) + ` = any(` + fams + `))`
}

// unlistedSources are the sources that fill a table the places are read from
// (oneSource, mixedSources) and have a register row, while the list of
// sources (contract_sources) names them not: no key can be permitted them, so
// what they hold is left out of every answer.
var unlistedSources = named("api_register_unlisted", func() string {
	var arms []string
	for _, t := range oneSource {
		arms = append(arms, `select g.source_id, '`+t+`' tab from source_register g where g.source_id = `+sourceOfTable(t))
	}
	for _, t := range mixedSources {
		arms = append(arms, `select g.source_id, '`+t+`' from source_register g
   where (select z.external_id from `+t+` z where z.source_id = g.source_id order by z.external_id limit 1) is not null`)
	}
	return `select c.source_id, array_agg(c.tab order by c.tab) from (
  ` + strings.Join(arms, "\n  union all ") + `) c
where not exists (select from contract_sources s where s.source_ref = c.source_id)
group by c.source_id order by c.source_id`
}())

// readUnlisted reads unlistedSources and logs each at error, once a read of
// the register: the answers are poorer for it, and only the source's
// configuration can mend it. While there is one, a description of a position
// is partial (Location). A check that fails is logged and costs the register
// nothing; only one cut by the read's deadline fails it.
func (s *Store) readUnlisted(ctx context.Context, tx pgx.Tx) error {
	type unlisted struct {
		Source string
		Tables []string
	}
	var found []unlisted
	err := pgx.BeginFunc(ctx, tx, func(sp pgx.Tx) (err error) {
		rows, _ := run(ctx, sp, unlistedSources) // a failed query surfaces through CollectRows
		found, err = pgx.CollectRows(rows, pgx.RowToStructByPos[unlisted])
		return err
	})
	if err != nil {
		if ctx.Err() != nil {
			return err
		}
		s.log.Error("store: whether a source with rows is missing from the list of sources could not be read", slog.String("error", err.Error()))
		return nil
	}
	for _, u := range found {
		s.log.Error("store: a registered source has rows and is missing from the list of sources: no answer reads them; a catalogue row that names it as its licence takes it out of the list",
			slog.String("family", u.Source), slog.Any("tables", u.Tables))
	}
	s.unlisted.Store(len(found) > 0)
	return nil
}

// addressSource reads the source that fills the addresses; nil when none is
// held.
var addressSource = named("api_location_address_source", `select `+sourceOfTable("osm_addresses"))

// addressesWithheld reports whether addresses are held and are of none of the
// families: then none near a position says nothing about it.
func addressesWithheld(ctx context.Context, tx pgx.Tx, families []string) (bool, error) {
	var source *string
	err := scanOne(run(ctx, tx, addressSource))(&source)
	return source != nil && !slices.Contains(families, *source), err
}
