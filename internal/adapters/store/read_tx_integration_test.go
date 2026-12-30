//go:build integration

package store_test

import (
	"context"
	"errors"
	"slices"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/mavrovde/viafrei-api/internal/adapters/store"
	"github.com/mavrovde/viafrei-api/internal/app/breaker"
)

// readModes open a store whose reads send their begin with the first
// statement, and one whose reads send it on its own.
var readModes = []string{"VFAPI_DB_QUERY_EXEC_MODE=cache_statement", "VFAPI_DB_QUERY_EXEC_MODE=exec"}

const settingsOfARead = `select current_setting('transaction_isolation'), current_setting('transaction_read_only'), current_setting('jit'),
	current_setting('max_parallel_workers_per_gather'), current_setting('statement_timeout') <> '0', current_setting('viafrei_api.own_key')`

// Whatever a read asks first, its transaction is the read-only one with the
// read's settings, and the statements after the first run in it.
func TestAReadsFirstStatementRunsInItsTransaction(t *testing.T) {
	want := []string{"repeatable read", "on", "off", "0", "true", "off"}
	for _, mode := range readModes {
		st := openStore(t, bounded(t), mode)
		settings := func(ctx context.Context, tx pgx.Tx) error {
			got := make([]string, len(want))
			var timed bool
			err := tx.QueryRow(ctx, settingsOfARead).Scan(&got[0], &got[1], &got[2], &got[3], &timed, &got[5])
			if got[4] = "false"; timed {
				got[4] = "true"
			}
			if err != nil || !slices.Equal(got, want) {
				t.Errorf("%s: a read runs under %v, want %v (%v)", mode, got, want, err)
			}
			return err
		}
		for name, first := range map[string]func(context.Context, pgx.Tx) error{
			"nothing": func(context.Context, pgx.Tx) error { return nil },
			"a query": settings,
			"rows closed before their end": func(ctx context.Context, tx pgx.Tx) error {
				rows, err := tx.Query(ctx, "select generate_series(1, 3)")
				if err == nil && !rows.Next() {
					t.Errorf("%s: no row", mode)
				}
				rows.Close()
				return err
			},
			"a statement without rows": func(ctx context.Context, tx pgx.Tx) error { _, err := tx.Exec(ctx, "select 1"); return err },
			"a savepoint": func(ctx context.Context, tx pgx.Tx) error {
				sp, err := tx.Begin(ctx)
				if err != nil {
					return err
				}
				return sp.Commit(ctx)
			},
			"a batch": func(ctx context.Context, tx pgx.Tx) error {
				b := &pgx.Batch{}
				b.Queue("select 1")
				b.Queue("select 2")
				return tx.SendBatch(ctx, b).Close()
			},
		} {
			if err := st.Read(bounded(t), func(ctx context.Context, tx pgx.Tx) error {
				if err := first(ctx, tx); err != nil {
					return err
				}
				return settings(ctx, tx)
			}); err != nil {
				t.Errorf("%s: %s first: %v", mode, name, err)
			}
		}
		// A read that asks nothing answers, and one whose first statement
		// fails says why, as storage answered it.
		if err := st.Read(bounded(t), func(context.Context, pgx.Tx) error { return nil }); err != nil {
			t.Errorf("%s: a read that asks nothing: %v", mode, err)
		}
		b := breaker.New(breaker.Settings{FailureThreshold: 1, Window: time.Minute, OpenFor: time.Minute, HalfOpenProbes: 1}, nil, nil)
		err := st.WithBreaker(b).Read(bounded(t), func(ctx context.Context, tx pgx.Tx) error {
			rows, _ := tx.Query(ctx, "select 1/(random()*0)::int")
			_, err := pgx.CollectRows(rows, pgx.RowTo[int])
			return err
		})
		if sqlState(err) != "22012" || b.State() != breaker.Closed {
			t.Errorf("%s: a first statement that fails: %v, breaker %v", mode, err, b.State())
		}
	}
}

// A read whose connection is lost before its transaction is begun answers
// that whatever it asks first, and counts against the breaker.
func TestAReadThatCannotBeginFails(t *testing.T) {
	for _, mode := range readModes {
		st := openStore(t, bounded(t), mode)
		for name, ask := range map[string]func(context.Context, pgx.Tx) error{
			"nothing":                  func(context.Context, pgx.Tx) error { return nil },
			"a query":                  selectOne,
			"a statement without rows": func(ctx context.Context, tx pgx.Tx) error { _, err := tx.Exec(ctx, "select 1"); return err },
			"a savepoint":              func(ctx context.Context, tx pgx.Tx) error { _, err := tx.Begin(ctx); return err },
			"statements together": func(ctx context.Context, tx pgx.Tx) error {
				return store.RunAll(ctx, tx, false, func(_ int, rows pgx.Rows) error { rows.Close(); return rows.Err() }, "api_family_rulings")
			},
			"a batch": func(ctx context.Context, tx pgx.Tx) error {
				b := &pgx.Batch{}
				b.Queue("select 1")
				br := tx.SendBatch(ctx, b)
				_, xerr := br.Exec()
				rows, qerr := br.Query()
				rows.Close()
				var one int
				if rerr := br.QueryRow().Scan(&one); xerr == nil || qerr == nil || rerr == nil || br.Tx() != nil {
					t.Errorf("%s: a batch that was not sent answers %v, %v, %v", mode, xerr, qerr, rerr)
				}
				return br.Close()
			},
		} {
			b := breaker.New(breaker.Settings{FailureThreshold: 1, Window: time.Minute, OpenFor: time.Minute, HalfOpenProbes: 1}, nil, nil)
			err := st.WithBreaker(b).Read(bounded(t), func(ctx context.Context, tx pgx.Tx) error {
				_ = tx.Conn().Close(ctx)
				return ask(ctx, tx)
			})
			if !errors.Is(err, store.ErrUnavailable) || b.State() != breaker.Open {
				t.Errorf("%s: %s over a lost connection: %v, breaker %v", mode, name, err, b.State())
			}
		}
	}
}

// Statements sent together answer in their order, and end at the first that
// is not read.
func TestStatementsSentTogetherAnswerInTheirOrder(t *testing.T) {
	names := []string{"api_family_rulings", "api_register_probe", "api_family_rulings"}
	stop := errors.New("not read")
	for _, mode := range readModes {
		st := openStore(t, bounded(t), mode)
		for _, end := range []int{len(names), 1} {
			var columns []int
			err := st.Read(bounded(t), func(ctx context.Context, tx pgx.Tx) error {
				err := store.RunAll(ctx, tx, false, func(i int, rows pgx.Rows) error {
					defer rows.Close()
					if i == end {
						return stop
					}
					columns = append(columns, len(rows.FieldDescriptions()))
					return nil
				}, names...)
				if oerr := selectOne(ctx, tx); oerr != nil {
					t.Errorf("%s: the connection is not free after them: %v", mode, oerr)
				}
				return err
			})
			if len(columns) != end || end == len(names) && (err != nil || columns[0] != columns[2] || columns[0] == columns[1]) || end < len(names) && !errors.Is(err, stop) {
				t.Errorf("%s: ended at %d: %v, %v", mode, end, columns, err)
			}
		}
	}
}

// A begin that storage leaves unanswered past the read's deadline counts
// against the breaker, unless storage answered another read meanwhile.
func TestASilentStorageCountsUnlessItAnswersOthers(t *testing.T) {
	for _, others := range []bool{false, true} {
		st, p, _ := slowStore(t, bounded(t))
		if err := st.Read(bounded(t), selectOne); err != nil {
			t.Fatal(err)
		}
		b := breaker.New(breaker.Settings{FailureThreshold: 1, Window: time.Minute, OpenFor: time.Minute, HalfOpenProbes: 1}, nil, nil)
		st.WithBreaker(b)
		ctx, cancel := context.WithTimeout(bounded(t), 300*time.Millisecond)
		reported := make(chan struct{})
		err := st.Read(ctx, func(ctx context.Context, tx pgx.Tx) error {
			defer close(reported)
			p.delay.Store(int64(time.Second))
			if others {
				st.Heard()
			}
			return selectOne(ctx, tx)
		})
		cancel()
		<-reported
		if !errors.Is(err, store.ErrDeadlineExhausted) {
			t.Fatalf("a read of a silent storage: %v", err)
		}
		// The outcome is reported on the read's goroutine, a moment after.
		want := breaker.Open
		if others {
			want = breaker.Closed
		}
		for until := time.Now().Add(2 * time.Second); b.State() != breaker.Open && time.Now().Before(until); {
			time.Sleep(5 * time.Millisecond)
		}
		if b.State() != want {
			t.Errorf("storage answers others %v: breaker %v, want %v", others, b.State(), want)
		}
	}
}

// What a read asks last ends its transaction with it: the read answers its
// rows, a statement after them is refused, not run outside a transaction, and
// the connection is free of one for the next read, whether the last statement
// answered, failed or was not read to its end.
func TestAReadsLastStatementEndsItsTransaction(t *testing.T) {
	stop := errors.New("not read")
	for _, mode := range readModes {
		pipelined := mode == readModes[0]
		st := openStore(t, bounded(t), mode)
		read := func(name string, wantErr error, fn func(context.Context, pgx.Tx) error) {
			err := st.Read(bounded(t), fn)
			if !errors.Is(err, wantErr) || (err == nil) != (wantErr == nil) {
				t.Errorf("%s: %s: %v, want %v", mode, name, err, wantErr)
			}
		}
		rulings := func(ctx context.Context, tx pgx.Tx, first error) error {
			return store.RunAll(ctx, tx, true, func(_ int, rows pgx.Rows) error {
				rows.Close()
				if err := rows.Err(); err != nil {
					return err
				}
				return first
			}, "api_family_rulings", "api_register_probe")
		}
		read("both read", nil, func(ctx context.Context, tx pgx.Tx) error { return rulings(ctx, tx, nil) })
		read("the first not read", stop, func(ctx context.Context, tx pgx.Tx) error { return rulings(ctx, tx, stop) })
		read("one more statement", nil, func(ctx context.Context, tx pgx.Tx) error {
			if err := rulings(ctx, tx, nil); err != nil {
				return err
			}
			// A hook that asked something before them (the parity's) has begun
			// the transaction, which then ends as any other.
			if ended, err := store.Ended(tx), selectOne(ctx, tx); ended != (err != nil) || ended && !pipelined {
				t.Errorf("%s: a statement after the last: ended %v, %v", mode, ended, err)
			}
			return nil
		})
		if err := st.Read(bounded(t), func(ctx context.Context, tx pgx.Tx) error {
			store.EndsWith(tx)
			rows, _ := tx.Query(ctx, "select 1/(random()*0)::int")
			_, err := pgx.CollectRows(rows, pgx.RowTo[int])
			return err
		}); sqlState(err) != "22012" {
			t.Errorf("%s: a last statement that fails: %v", mode, err)
		}
		read("the read after", nil, func(ctx context.Context, tx pgx.Tx) error {
			store.EndsWith(tx)
			if err := selectOne(ctx, tx); err != nil {
				return err
			}
			if ended, err := store.Ended(tx), selectOne(ctx, tx); ended != pipelined || ended != (err != nil) {
				t.Errorf("%s: a statement after the last: ended %v, %v", mode, ended, err)
			}
			return nil
		})
	}
}
