//go:build integration

package store_test

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/mavrovde/viafrei-api/internal/adapters/store"
	"github.com/mavrovde/viafrei-api/internal/app/admission"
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
		if err := st.Read(bounded(t), func(ctx context.Context, tx pgx.Tx) error { return store.RunAll(ctx, tx, true, nil) }); err != nil {
			t.Errorf("%s: no statements together: %v", mode, err)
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
			"a simple query": func(ctx context.Context, tx pgx.Tx) error { _, err := store.Simple(ctx, tx, "select 1"); return err },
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
			t.Run(mode+", "+name, func(t *testing.T) {
				b := breaker.New(breaker.Settings{FailureThreshold: 1, Window: time.Minute, OpenFor: time.Minute, HalfOpenProbes: 1}, nil, nil)
				err := st.WithBreaker(b).Read(bounded(t), func(ctx context.Context, tx pgx.Tx) error {
					_ = tx.Conn().Close(ctx)
					return ask(ctx, tx)
				})
				if !errors.Is(err, store.ErrUnavailable) || b.State() != breaker.Open {
					t.Errorf("%s: %s over a lost connection: %v, breaker %v", mode, name, err, b.State())
				}
			})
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
// against the breaker, unless storage answered another read meanwhile,
// whichever statement takes the begin along: the read's own first one, the
// check of the connection's plans when it is due, or the slot of the shared
// budget. The read says which statement was cut.
func TestASilentStorageCountsUnlessItAnswersOthers(t *testing.T) {
	const silent = 200 * time.Millisecond // the time of the read of a silent storage
	for name, c := range map[string]struct {
		env []string
		cut string
	}{
		"the first statements":   {nil, "api_family_rulings"},
		"a due check of plans":   {[]string{"VFAPI_DB_PLAN_HISTORY_CHECK=1ms"}, "api_plan_drifted"},
		"a slot":                 {[]string{"VFAPI_DB_SHARED_BUDGET_SLOTS=4"}, ""},
		"a slot and a due check": {[]string{"VFAPI_DB_SHARED_BUDGET_SLOTS=4", "VFAPI_DB_PLAN_HISTORY_CHECK=1ms"}, ""},
	} {
		for _, others := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s, others answered %v", name, others), func(t *testing.T) {
				st, p, _ := slowStore(t, bounded(t), c.env...)
				// Twice: the first read on a connection books its check of plans.
				for range 2 {
					if err := st.Read(bounded(t), selectOne); err != nil {
						t.Fatal(err)
					}
					time.Sleep(2 * time.Millisecond)
				}
				// One failure before: a success would set the count back.
				b := breaker.New(breaker.Settings{FailureThreshold: 2, Window: time.Minute, OpenFor: time.Minute, HalfOpenProbes: 1}, nil, nil)
				before, err := b.Allow()
				if err != nil {
					t.Fatal(err)
				}
				before.Done(breaker.Failure)
				st.WithBreaker(b)
				ctx, cancel := context.WithTimeout(admission.WithTally(bounded(t)), silent)
				p.delay.Store(int64(2 * silent))
				if others {
					time.AfterFunc(silent/3, st.Heard)
				}
				err = st.Read(ctx, func(ctx context.Context, tx pgx.Tx) error {
					return store.RunAll(ctx, tx, false, func(_ int, rows pgx.Rows) error { rows.Close(); return rows.Err() }, "api_family_rulings", "api_register_probe")
				})
				cancel()
				p.delay.Store(0) // the pool opens a connection again, and the store waits for it as it closes
				if !errors.Is(err, store.ErrDeadlineExhausted) {
					t.Fatalf("%s: a read of a silent storage: %v", name, err)
				}
				if cut := admission.TallyOf(ctx).Cut(); cut != c.cut {
					t.Errorf("%s: the deadline is said to cut %q, want %q", name, cut, c.cut)
				}
				// The outcome is reported on the read's goroutine, a moment after.
				for until := time.Now().Add(2 * silent); b.State() != breaker.Open && time.Now().Before(until); {
					time.Sleep(5 * time.Millisecond)
				}
				want := breaker.Open
				if others {
					want = breaker.Closed
				}
				if b.State() != want {
					t.Errorf("%s: storage answers others %v: breaker %v, want %v", name, others, b.State(), want)
				}
				// Ignored, not a success: one more failure still opens it.
				if others {
					after, err := b.Allow()
					if err != nil {
						t.Fatal(err)
					}
					if after.Done(breaker.Failure); b.State() != breaker.Open {
						t.Errorf("%s: a silence that says nothing set the failures back", name)
					}
				}
			})
		}
	}
}

// The plan statistics explain a statement as the reads plan it: in a read's
// transaction, with its settings and its time.
func TestAnExplainRunsInTheReadsTransaction(t *testing.T) {
	for _, mode := range readModes {
		if err := openStore(t, bounded(t), mode).Read(bounded(t), func(ctx context.Context, tx pgx.Tx) error {
			res, err := store.Simple(ctx, tx, settingsOfARead)
			if err != nil {
				return err
			}
			var got []string
			for _, v := range res[0].Rows[0] {
				got = append(got, string(v))
			}
			if want := []string{"repeatable read", "on", "off", "0", "t", "off"}; !slices.Equal(got, want) {
				t.Errorf("%s: an explain runs under %v, want %v", mode, got, want)
			}
			return nil
		}); err != nil {
			t.Error(err)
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
