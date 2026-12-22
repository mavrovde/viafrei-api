//go:build integration

package store_test

import (
	"testing"

	"github.com/mavrovde/viafrei-api/internal/adapters/store"
)

// TestALandsWarningIdsOrderAlikeInBothCollations: the byte-by-byte key a
// Land's warnings are sorted by (store.LampStateOrder) orders warning ids as
// the plain key does under the database's own collation, so the read's rows
// keep their order: every id of one to six digits' start, the turns of each
// further length to nineteen digits, and the largest id.
func TestALandsWarningIdsOrderAlikeInBothCollations(t *testing.T) {
	_, cp := private(t)
	ctx := bounded(t)
	conn, err := cp.Owner(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = conn.Close(ctx) }()
	var same bool
	var n int
	err = conn.QueryRow(ctx, `with w as (
  select i::bigint id from generate_series(1, 30000) i
  union all
  select (10::numeric ^ e)::bigint + d from generate_series(6, 18) e, (values (-1), (0), (1)) v(d)
  union all
  select 9223372036854775807)
select (select array_agg(w.id order by 'dwd:' || w.id) from w) = (select array_agg(w.id order by `+store.LampStateOrder()+`) from w),
       (select count(*) from w)`).Scan(&same, &n)
	if err != nil {
		t.Fatal(err)
	}
	if !same || n != 30040 {
		t.Errorf("the two keys order %d ids alike: %v, want 30040 and true", n, same)
	}
}
