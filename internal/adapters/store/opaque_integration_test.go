//go:build integration

package store_test

import (
	"context"
	"fmt"
	"strings"
	"testing"

	"github.com/mavrovde/viafrei-api/internal/adapters/store"
	"github.com/mavrovde/viafrei-api/internal/testkit/pgtest"
)

// Each statement opaque rewrote declares the types Postgres infers for it as
// written, so the rewrite changes no parameter's type, and pgx encodes every
// value as before.
//
// The twins a schema fact picks read what viafrei-database adds (the stops'
// stored fold, 0359; the places' two-letter index, 0362), which the pinned
// release carries.
//
// wantOpaque is the count of statements the package rewrites opaquely: the
// 60 of 2.1.0 with the station pages' twins over the stored fold (mcp #210),
// the place search over the two-letter index (mcp #196), an area's
// previous punctuality window (#227) and both windows' Kreis twins, and the site's reads: a motorway's
// summary, the catalogue's stations, places, charging sites and Land ticks,
// Germany now's punctuality, main stations and motorway jams, the
// arrivals board, the live map's rail delays, and a road's switched
// strategies and plans (#338). Since #507 an area's punctuality is one
// statement over the platform's snapshot, its age a second; the two former
// window statements stay, in the tests alone, as the snapshot's parity
// reference (punctuality_definition_test.go). The sitemaps' catalogue adds
// two: the fuel pages and the stop pages' stations; the
// stop lists' stations and facilities (StopFacilities) add two, and the
// checks of a road's plan sources the last.
const wantOpaque = 127

func TestEveryOpaqueReadDeclaresTheTypesPostgresInfers(t *testing.T) {
	// The private copy and its migration are set-up, bounded as set-up is;
	// testBound bounds each read's prepare and type lookup alone. One
	// testBound over the copy, the migration and all 186 prepares was a sum
	// that ran out at a load average of 30, though no step hung.
	setup, cancel := context.WithTimeout(context.Background(), pgtest.SetupBound)
	defer cancel()
	_, pdb := private(t)
	conn, err := pdb.Owner(setup)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = conn.Close(context.Background()) }()
	reads := store.OpaqueReads()
	if len(reads) != wantOpaque {
		t.Fatalf("%d opaque reads, want the %d the package rewrites", len(reads), wantOpaque)
	}
	for i, r := range reads {
		for j, text := range []string{r.SQL, r.Sent} {
			ctx := bounded(t)
			d, err := conn.Prepare(ctx, fmt.Sprintf("opaque_types_%d_%d", i, j), text)
			if err != nil {
				t.Fatalf("prepare %.80q: %v", text, err)
			}
			// one round trip names every parameter's type, in order
			var got []string
			if err := conn.QueryRow(ctx, `select coalesce(array_agg(format_type(p.o, null) order by p.n), '{}') from unnest($1::oid[]) with ordinality as p(o, n)`, d.ParamOIDs).Scan(&got); err != nil {
				t.Fatal(err)
			}
			// a declared type is read by its Postgres name (timestamptz is
			// timestamp with time zone, int integer, float8 double precision)
			var declared []string
			if err := conn.QueryRow(ctx, `select coalesce(array_agg(format_type(p.t::regtype, null) order by p.n), '{}') from unnest($1::text[]) with ordinality as p(t, n)`, r.Types).Scan(&declared); err != nil {
				t.Fatal(err)
			}
			if strings.Join(got, ",") != strings.Join(declared, ",") {
				t.Errorf("%.80q: Postgres infers %v, declared %v", text, got, r.Types)
			}
		}
	}
}
