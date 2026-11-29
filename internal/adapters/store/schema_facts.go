package store

import (
	"context"
	"strings"
	"sync/atomic"
	"time"

	"github.com/jackc/pgx/v5"
)

// schemaFacts are what the store reads of the database's own schema, to
// take a read that a newer viafrei-database release serves faster where
// its object is there, and the read every release serves where it is not:
// the stops' stored search fold (stops.search_fold, with its trigram
// index; mcp #210, #211, #213). They are read again after
// db.reference_versions_ttl, so a migration is taken without a restart.
type schemaFacts struct {
	// at is when folded was read, in Unix nanoseconds; 0 never.
	at     atomic.Int64
	folded atomic.Bool
}

// schemaFactsRead reads whether the stops carry their stored search fold.
var schemaFactsRead = named("api_schema_facts", `select exists (
  select 1 from pg_attribute a
  where a.attrelid = to_regclass('public.stops') and a.attname = 'search_fold' and not a.attisdropped)`)

// stopsFolded reports whether the stops carry their stored search fold,
// read in tx when the last read is older than db.reference_versions_ttl.
func (s *Store) stopsFolded(ctx context.Context, tx pgx.Tx) (bool, error) {
	now := s.nowFn()
	if at := s.facts.at.Load(); at != 0 && now.Sub(time.Unix(0, at)) < s.refs.ttl {
		return s.facts.folded.Load(), nil
	}
	var folded bool
	if err := runRow(ctx, tx, schemaFactsRead).Scan(&folded); err != nil {
		return false, err
	}
	s.facts.folded.Store(folded)
	s.facts.at.Store(now.UnixNano())
	return folded, nil
}

// foldedStops is a read of the stops that takes their stored search fold
// for the fold the read works out a stop at a time: the same text
// (viafrei-database generates the column from contract_search_fold(name)),
// read from the row and its trigram index.
func foldedStops(sql string) string {
	return strings.ReplaceAll(sql, "contract_search_fold(s.name)", "s.search_fold")
}

// pick is folded when the stops carry their fold, else plain.
func (s *Store) pick(ctx context.Context, tx pgx.Tx, plain, folded stmt) (stmt, error) {
	ok, err := s.stopsFolded(ctx, tx)
	if err != nil || !ok {
		return plain, err
	}
	return folded, nil
}
