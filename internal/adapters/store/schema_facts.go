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
// index; mcp #210, #211, #213) and the places' two-letter index
// (contract_bigrams and its GIN index; mcp #196), and the families each
// dataset holds (control.family_holdings; #169). They are read again after
// db.reference_versions_ttl, so a migration is taken without a restart.
type schemaFacts struct {
	// at is when the facts were read, in Unix nanoseconds; 0 never.
	at       atomic.Int64
	folded   atomic.Bool
	bigrams  atomic.Bool
	holdings atomic.Bool
	// holdingsParts are the holdings' parts last read (table, grant,
	// counts, one bit each), so a change of why they are not taken is
	// logged once.
	holdingsParts atomic.Int32
}

// The names viafrei-database gives the objects (its migrations 0359, 0362
// and 0363, for mcp #196, #210, #211, #213 and #169; the pinned release runs
// them all): a fact holds only when each is there and its
// index is built (valid and ready), so an index still being built
// concurrently is not taken.
const (
	stopsFoldColumn = "search_fold"
	stopsFoldIndex  = "public.stops_search_fold_trgm"
	bigramsFunction = "public.contract_bigrams(text,text)"
	bigramsIndex    = "public.osm_pois_bigrams_gin"
	holdingsTable   = "control.family_holdings"
	holdingsCounted = "control.family_holdings_datasets"
)

// schemaFactsRead reads whether the stops carry their stored search fold
// with its trigram index, and whether the places' two-letter index is there
// (its function and the index over it), and whether the families' holdings
// are kept and the reader may read them: the holdings and when each
// dataset was counted (its checked_at), each granted to the reader (no
// index to wait for). Each part of the holdings is read on its own, so a
// missing grant is told apart from a missing table.
var schemaFactsRead = named("api_schema_facts", `select
  exists (select from pg_attribute a
           where a.attrelid = to_regclass('public.stops') and a.attname = '`+stopsFoldColumn+`' and not a.attisdropped)
  and exists (select from pg_index i where i.indexrelid = to_regclass('`+stopsFoldIndex+`') and i.indisvalid and i.indisready),
  to_regprocedure('`+bigramsFunction+`') is not null
  and exists (select from pg_index i where i.indexrelid = to_regclass('`+bigramsIndex+`') and i.indisvalid and i.indisready),
  to_regclass('`+holdingsTable+`') is not null and to_regclass('`+holdingsCounted+`') is not null,
  coalesce(has_table_privilege(to_regclass('`+holdingsTable+`'), 'select'), false),
  case when exists (select from pg_attribute a
                     where a.attrelid = to_regclass('`+holdingsCounted+`') and a.attname = 'checked_at' and not a.attisdropped)
       then has_column_privilege(to_regclass('`+holdingsCounted+`'), 'dataset', 'select')
            and has_column_privilege(to_regclass('`+holdingsCounted+`'), 'checked_at', 'select')
       else false end`)

// readFacts reads the schema's facts in tx when the last read is older
// than db.reference_versions_ttl.
func (s *Store) readFacts(ctx context.Context, tx pgx.Tx) error {
	now := s.nowFn()
	if at := s.facts.at.Load(); at != 0 && now.Sub(time.Unix(0, at)) < s.refs.ttl {
		return nil
	}
	var folded, bigrams, kept, granted, counted bool
	if err := runRow(ctx, tx, schemaFactsRead).Scan(&folded, &bigrams, &kept, &granted, &counted); err != nil {
		return err
	}
	first := s.facts.at.Load() == 0
	s.noteFact(first, &s.facts.folded, folded, "stops.search_fold", "api_stations_page_NN_folded, api_places_page_folded, api_lookup_eva_folded", "api_stations_page_NN, api_places_page, api_lookup_eva")
	s.noteFact(first, &s.facts.bigrams, bigrams, "osm_pois_bigrams_gin", "api_poi_match_bigrams, api_place_poi_near_two, api_place_poi_anywhere_two", "api_poi_match, api_place_poi_near, api_place_poi_anywhere")
	holdings := kept && granted && counted
	s.noteFact(first, &s.facts.holdings, holdings, holdingsTable, "api_feeding_holdings", "api_feeding")
	parts := bit(kept) | bit(granted)<<1 | bit(counted)<<2
	if was := s.facts.holdingsParts.Swap(parts); (first || was != parts) && kept && !holdings {
		s.log.Warn("store: the families' holdings are kept but not read: the reader may not read them, or no dataset states when it was counted; the credits are read from the rows",
			"holdings_granted", granted, "checked_at_readable", counted)
	}
	s.facts.at.Store(now.UnixNano())
	return nil
}

// bit is 1 for true.
func bit(b bool) int32 {
	if b {
		return 1
	}
	return 0
}

// noteFact keeps a schema fact's new value and logs, at its first read and
// whenever it changes, which statements serve the reads it picks for.
func (s *Store) noteFact(first bool, fact *atomic.Bool, now bool, name, twin, plain string) {
	if was := fact.Swap(now); !first && was == now {
		return
	}
	serves := plain
	if now {
		serves = twin
	}
	s.log.Info("store: a schema fact was read", "fact", name, "present", now, "serves", serves)
}

// foldedStops is a read of the stops that takes their stored search fold
// for the fold the read works out a stop at a time: the same text
// (a viafrei-database trigger fills the column with contract_search_fold(name)),
// read from the row and its trigram index.
func foldedStops(sql string) string {
	return strings.ReplaceAll(sql, "contract_search_fold(s.name)", "s.search_fold")
}

// pick is folded when the stops carry their fold, else plain.
func (s *Store) pick(ctx context.Context, tx pgx.Tx, plain, folded stmt) (stmt, error) {
	return s.pickBy(ctx, tx, &s.facts.folded, plain, folded)
}

// pickBy is twin when the fact holds, else plain.
func (s *Store) pickBy(ctx context.Context, tx pgx.Tx, fact *atomic.Bool, plain, twin stmt) (stmt, error) {
	if err := s.readFacts(ctx, tx); err != nil {
		return plain, err
	}
	if fact.Load() {
		return twin, nil
	}
	return plain, nil
}
