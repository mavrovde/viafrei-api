//go:build integration

package store_test

import (
	"context"
	"log/slog"
	"slices"
	"strings"
	"testing"

	"github.com/mavrovde/viafrei-api/internal/adapters/store"
	"github.com/mavrovde/viafrei-api/internal/domain/places"
	"github.com/mavrovde/viafrei-api/internal/domain/transit"
)

// TestTheStopsStoredFoldAnswersAsTheFoldWorkedOut (mcp #210, #211, #213):
// on a database without stops.search_fold the station, place and EVA reads
// work out each stop's fold; once viafrei-database adds the stored column
// (0359, which the pinned release runs: on a private copy its trigger and
// index are dropped and the column emptied, then the trigger and index are
// made again and the column filled by 0359's own procedure) they read it
// instead, taken without a restart, with the same answers. The column itself
// stays: the platform's stops_live view reads it (0364).
func TestTheStopsStoredFoldAnswersAsTheFoldWorkedOut(t *testing.T) {
	st, pdb := private(t)
	st.WithRegisterSnapshot(0, 0).WithReferenceVersions(0) // the schema read again on every read
	ctx := bounded(t)
	conn, err := pdb.Owner(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = conn.Close(context.WithoutCancel(ctx)) }()
	// The pinned release's trigger and index are taken away and the column
	// emptied first, so the reads start where an older release stands.
	if _, err := conn.Exec(ctx, droppedFold); err != nil {
		t.Fatal(err)
	}
	fams := families(t, st, "transit")
	var name string
	owner(t, `select name from stops where deleted_at is null and geom is not null and name is not null order by id limit 1`, &name)
	text := transit.Fold(name)[:4]
	type answers struct {
		stations, near, places []string
		eva                    string
	}
	read := func() answers {
		t.Helper()
		var a answers
		ss, _, err := st.Stations(bounded(t), transit.Query{Text: text, Limit: 30}, fams)
		if err != nil {
			t.Fatal(err)
		}
		a.stations = stationIDs(ss)
		if len(ss) > 0 {
			near, _, err := st.Stations(bounded(t), transit.Query{Text: text, At: &ss[0].Location, RadiusM: 50000, Limit: 30}, fams)
			if err != nil {
				t.Fatal(err)
			}
			a.near = stationIDs(near)
		}
		ps, _, err := st.Places(bounded(t), places.Query{Text: name, Limit: 10}, fams, fams, nil)
		if err != nil {
			t.Fatal(err)
		}
		for _, p := range ps {
			a.places = append(a.places, p.ID)
		}
		if a.eva, err = st.Lookup(bounded(t), store.LookupStationEVA, name); err != nil {
			t.Fatal(err)
		}
		return a
	}
	plain := read()
	if len(plain.stations) == 0 || len(plain.places) == 0 {
		t.Fatalf("the fixture answers nothing for %q: %+v", text, plain)
	}
	if store.StopsFolded(st) {
		t.Fatal("folded before the column")
	}
	// The column filled as viafrei-database 0359 fills it (storedFoldTrigger,
	// then its procedure, which commits a chunk at a time: a statement of
	// its own).
	if _, err := conn.Exec(ctx, storedFoldTrigger); err != nil {
		t.Fatal(err)
	}
	if _, err := conn.Exec(ctx, `call public.stops_search_fold_fill(5000)`); err != nil {
		t.Fatal(err)
	}
	// The column without its index built is not taken: an index created
	// concurrently is not valid until it is built.
	if read(); store.StopsFolded(st) {
		t.Fatal("the stored fold taken without its index")
	}
	if _, err := conn.Exec(ctx, storedFoldIndex); err != nil {
		t.Fatal(err)
	}
	if _, err := conn.Exec(ctx, `update pg_index set indisvalid = false where indexrelid = 'public.stops_search_fold_trgm'::regclass`); err != nil {
		t.Fatal(err)
	}
	if read(); store.StopsFolded(st) {
		t.Fatal("the stored fold taken over an index not valid")
	}
	if _, err := conn.Exec(ctx, `update pg_index set indisvalid = true where indexrelid = 'public.stops_search_fold_trgm'::regclass`); err != nil {
		t.Fatal(err)
	}
	folded := read()
	if !store.StopsFolded(st) {
		t.Fatal("the stored fold not taken")
	}
	if !slices.Equal(plain.stations, folded.stations) || !slices.Equal(plain.near, folded.near) || !slices.Equal(plain.places, folded.places) || plain.eva != folded.eva {
		t.Errorf("worked out %+v, stored %+v", plain, folded)
	}
}

// droppedFold takes away what viafrei-database 0359 adds to the stops but
// the column: its trigger (first, so emptying the column fills nothing) and
// its index, and the stored folds. The trigger's function and the fill
// procedure stay, as storedFoldTrigger and the test use them.
const droppedFold = `drop trigger stops_search_fold on public.stops;
drop index public.stops_search_fold_trgm;
update public.stops set search_fold = null`

// storedFoldTrigger is stops.search_fold's trigger as viafrei-database 0359
// makes it, which fills the column with contract_search_fold(name) at
// write time; the procedure stops_search_fold_fill fills the rows already
// there. storedFoldIndex is its index.
const (
	storedFoldTrigger = `create trigger stops_search_fold before insert or update of name, search_fold on public.stops
  for each row execute function public.stops_fill_search_fold()`
	storedFoldIndex = `create index stops_search_fold_trgm on public.stops using gin (search_fold gin_trgm_ops) where deleted_at is null`
)

// droppedBigrams takes away the two-letter index viafrei-database 0362 adds
// to the places: the index, then its function.
const droppedBigrams = `drop index public.osm_pois_bigrams_gin;
drop function public.contract_bigrams(text, text)`

// shortGramsMigration is viafrei-database 0362 (mcp #196) with the index
// built without concurrently, run here on a private copy after
// droppedBigrams.
const shortGramsMigration = `create function public.contract_bigrams(a text, b text) returns text[]
  language sql immutable parallel safe as $$
  select coalesce(array_agg(distinct substr(t, i, 2)), '{}'::text[])
    from unnest(array[a, b]) t, generate_series(1, length(t) - 1) i $$;
create index osm_pois_bigrams_gin on public.osm_pois using gin (public.contract_bigrams(name_norm, lower(brand))) where closed_at is null`

// TestTheTwoLetterIndexAnswersAsTheScan (mcp #196): a place search of a
// two-letter text anywhere reads the whole places table; once
// viafrei-database adds the two-letter index (0362, which the pinned release
// runs: taken away here on a private copy, then added back as
// shortGramsMigration) it reads the index instead, taken without a restart,
// with the same answers, a one-letter text and a longer one too.
func TestTheTwoLetterIndexAnswersAsTheScan(t *testing.T) {
	st, pdb := private(t, poiOrderSeed...)
	var logs syncBuffer
	st.WithRegisterSnapshot(0, 0).WithReferenceVersions(0).WithLogger(slog.New(slog.NewTextHandler(&logs, nil)))
	ctx := bounded(t)
	conn, err := pdb.Owner(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = conn.Close(context.WithoutCancel(ctx)) }()
	if _, err := conn.Exec(ctx, droppedBigrams); err != nil {
		t.Fatal(err)
	}
	read := func() map[string][]string {
		t.Helper()
		out := map[string][]string{}
		for _, text := range []string{"ap", "ot", "a", "apo", "Löwen"} {
			got, err := st.Pois(bounded(t), places.PoiQuery{Name: text}, []string{"osm"})
			if err != nil {
				t.Fatal(err)
			}
			for _, p := range got {
				out[text] = append(out[text], p.ID)
			}
		}
		return out
	}
	scan := read()
	if len(scan["ap"]) != 3 || store.PoisBigrams(st) {
		t.Fatalf("before the index: %v, indexed %v", scan, store.PoisBigrams(st))
	}
	if _, err := conn.Exec(ctx, shortGramsMigration); err != nil {
		t.Fatal(err)
	}
	indexed := read()
	if !store.PoisBigrams(st) {
		t.Fatal("the two-letter index not taken")
	}
	for text, ids := range scan {
		if !slices.Equal(ids, indexed[text]) {
			t.Errorf("%q: scanned %v, indexed %v", text, ids, indexed[text])
		}
	}
	// Logged at the first read and at the change, not at every read.
	got := logs.String()
	if strings.Count(got, "fact=osm_pois_bigrams_gin") != 2 ||
		!strings.Contains(got, "fact=osm_pois_bigrams_gin present=false serves=\"api_poi_match, api_place_poi_near, api_place_poi_anywhere\"") ||
		!strings.Contains(got, "fact=osm_pois_bigrams_gin present=true serves=\"api_poi_match_bigrams, api_place_poi_near_two, api_place_poi_anywhere_two\"") {
		t.Errorf("the schema facts' log:\n%s", got)
	}
}
