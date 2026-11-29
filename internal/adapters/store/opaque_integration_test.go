//go:build integration

package store_test

import (
	"fmt"
	"strings"
	"testing"

	"github.com/mavrovde/viafrei-api/internal/adapters/store"
)

// Each statement opaque rewrote declares the types Postgres infers for it as
// written, so the rewrite changes no parameter's type, and pgx encodes every
// value as before.
//
// The twins a schema fact picks read what a newer viafrei-database release
// adds (the stops' stored fold, the places' two-letter index), so the reads
// are prepared on a private copy that has them.
//
// wantOpaque is the count of statements the package rewrites opaquely: the
// 60 of 2.1.0 with the station pages' twins over the stored fold (mcp #210),
// the place search over the two-letter index (mcp #196) and an area's
// previous punctuality window (#227).
const wantOpaque = 93

func TestEveryOpaqueReadDeclaresTheTypesPostgresInfers(t *testing.T) {
	ctx := bounded(t)
	_, pdb := private(t)
	conn, err := pdb.Owner(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = conn.Close(ctx) }()
	if _, err := conn.Exec(ctx, `alter table public.stops add column search_fold text;
`+shortGramsMigration); err != nil {
		t.Fatal(err)
	}
	reads := store.OpaqueReads()
	if len(reads) != wantOpaque {
		t.Fatalf("%d opaque reads, want the %d the package rewrites", len(reads), wantOpaque)
	}
	for i, r := range reads {
		for j, text := range []string{r.SQL, r.Sent} {
			d, err := conn.Prepare(ctx, fmt.Sprintf("opaque_types_%d_%d", i, j), text)
			if err != nil {
				t.Fatalf("prepare %.80q: %v", text, err)
			}
			got := make([]string, len(d.ParamOIDs))
			for k, oid := range d.ParamOIDs {
				if err := conn.QueryRow(ctx, `select format_type($1, null)`, oid).Scan(&got[k]); err != nil {
					t.Fatal(err)
				}
			}
			if strings.Join(got, ",") != strings.Join(r.Types, ",") {
				t.Errorf("%.80q: Postgres infers %v, declared %v", text, got, r.Types)
			}
		}
	}
}
