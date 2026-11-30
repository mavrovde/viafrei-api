//go:build integration

package store_test

import (
	"context"
	"testing"

	"github.com/jackc/pgx/v5"
)

// TestThePoolReplacesAConnectionTheServerClosed: under the default
// connection lifetime (12 hours), a connection the server closes (a restart
// of the database, or an administrator's pg_terminate_backend) is not kept:
// at most one read per pooled connection fails on it, and the next read
// answers on a new backend.
func TestThePoolReplacesAConnectionTheServerClosed(t *testing.T) {
	ctx := bounded(t)
	const app = "vf-pool-recycle"
	st := openStore(t, ctx, "VFAPI_DB_APPLICATION_NAME="+app)
	pidOf := func() (int32, error) {
		var pid int32
		err := st.Read(ctx, func(ctx context.Context, tx pgx.Tx) error {
			return tx.QueryRow(ctx, `select pg_backend_pid()`).Scan(&pid)
		})
		return pid, err
	}
	before, err := pidOf()
	if err != nil {
		t.Fatal(err)
	}
	owner, err := pgx.Connect(ctx, db.OwnerURL)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = owner.Close(context.WithoutCancel(ctx)) }()
	var cut int
	if err := owner.QueryRow(ctx, `select count(*)::int from (select pg_terminate_backend(pid) from pg_stat_activity where application_name = $1) k`, app).Scan(&cut); err != nil || cut < 1 {
		t.Fatalf("terminated %d backends: %v", cut, err)
	}
	// Each pooled connection may fail one read; the pool holds at most four (db.pool_max).
	var after int32
	for try := 0; try < 5; try++ {
		if after, err = pidOf(); err == nil {
			break
		}
	}
	if err != nil {
		t.Fatalf("no read answered after the server closed the pool's connections: %v", err)
	}
	if after == before {
		t.Fatalf("the read answered on the closed backend %d", before)
	}
}
