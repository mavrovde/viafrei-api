//go:build integration

package store_test

import (
	"log/slog"
	"slices"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/mavrovde/viafrei-api/internal/adapters/store"
)

// TestTheStartWarmUpPreparesThePlacePagesStatements: once WarmPool has
// opened the pool, every pooled connection holds each statement of the
// place page prepared under its name, so the page's first reads on it parse
// nothing. The list is the place page's, never empty.
func TestTheStartWarmUpPreparesThePlacePagesStatements(t *testing.T) {
	ctx := bounded(t)
	cfg := readerConfig(t)
	pc, err := store.PoolConfig(cfg)
	if err != nil {
		t.Fatal(err)
	}
	pool, err := pgxpool.NewWithConfig(ctx, pc)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	w, err := store.New(pool, cfg).WarmPool(ctx)
	if err != nil {
		t.Fatal(err)
	}
	want := store.PlacePageStatements()
	if len(want) == 0 || !slices.Contains(want, "api_provenance_all") {
		t.Fatalf("the place page's statements are %v; want its reads, api_provenance_all among them", want)
	}
	n := int(pc.MaxConns)
	if w.Conns != n || w.Stmts != len(want) {
		t.Errorf("warmed %+v; want %d connections of %d statements", w, n, len(want))
	}
	if got := int(pool.Stat().TotalConns()); got != n {
		t.Fatalf("the pool holds %d connections after the warm-up, want %d", got, n)
	}
	// Every connection is held at once, so each is a different one.
	var conns []*pgxpool.Conn
	for range n {
		c, err := pool.Acquire(ctx)
		if err != nil {
			t.Fatal(err)
		}
		conns = append(conns, c)
	}
	for i, c := range conns {
		rows, _ := c.Query(ctx, "select name from pg_prepared_statements")
		held, err := pgx.CollectRows(rows, pgx.RowTo[string])
		if err != nil {
			t.Fatal(err)
		}
		for _, n := range want {
			if !slices.Contains(held, n) {
				t.Errorf("pooled connection %d does not hold %s prepared (it holds %d)", i, n, len(held))
			}
		}
	}
	for _, c := range conns {
		c.Release()
	}
}

// TestAStatementTheServerRefusesIsLoggedEachTime: a statement the server
// refuses to prepare leaves the connection's warm-up going and is logged at
// warn with its name and SQLSTATE, each time a connection refuses it.
func TestAStatementTheServerRefusesIsLoggedEachTime(t *testing.T) {
	ctx := bounded(t)
	c, err := pgx.Connect(ctx, readerConfig(t).DB.URL.Reveal())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = c.Close(ctx) })
	var buf syncBuffer
	log := slog.New(slog.NewTextHandler(&buf, &slog.HandlerOptions{Level: slog.LevelWarn}))
	for range 2 {
		if err := store.PrepareLogged(ctx, c, "api_refused_probe", "select * from no_such_relation", log); err != nil {
			t.Fatalf("a refused statement ended the warm-up: %v", err)
		}
	}
	line := `level=WARN msg="store: the server refused to prepare a statement" statement=api_refused_probe sqlstate=42P01`
	if n := strings.Count(buf.String(), line); n != 2 {
		t.Errorf("%d warn lines naming the statement and 42P01, want 2:\n%s", n, buf.String())
	}
	if err := store.PrepareLogged(ctx, c, "api_ok_probe", "select 1", log); err != nil || strings.Count(buf.String(), "level=WARN") != 2 {
		t.Errorf("a prepared statement failed or logged: %v\n%s", err, buf.String())
	}
}
