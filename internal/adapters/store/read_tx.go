package store

import (
	"context"
	"errors"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
)

// readTx is the transaction of one read, begun with its first statement: the
// begin, the read's settings and the statement go out in one message, so the
// connection does not stand in an open transaction while an answer that says
// nothing comes back and the read is woken for it. On production, 2026-12-30
// under full load, four fifths of the time the reads held their connections
// was such waiting, a third of it between the begin and the first statement,
// 22 ms a read.
//
// Only a statement asked for by its rows (Query, SendBatch) takes the begin
// along, and only with pipelined; whatever else a read asks first opens the
// transaction on its own.
type readTx struct {
	conn     *pgxpool.Conn
	settings []any // setRead's arguments
	// pipelined: the statements are prepared by their names and sent as
	// messages of their own (db.query_exec_mode cache_statement).
	pipelined bool
	pgx.Tx    // the transaction, nil until begun
	// last: what is sent next is the last the read asks, so the commit goes
	// out with it when the begin does; ended once it has.
	last, ended bool
}

// errReadEnded is a statement asked after the read's last (runLast).
var errReadEnded = errors.New("store: a statement after the read's last one")

// endsWith says that what tx sends next is the last its read asks.
func endsWith(tx pgx.Tx) {
	if r, ok := tx.(*readTx); ok {
		r.last = true
	}
}

// beginRead begins the read-only transaction of a read. The isolation is
// repeatable read, so every statement of a read sees one snapshot (under read
// committed each statement takes its own): a page and the lamp over its scope
// cannot disagree.
const beginRead = "begin transaction isolation level repeatable read read only"

// setRead sets a read's settings (readSettings) for its transaction, each
// value a parameter, so the statement is prepared once a connection.
const setRead = `select set_config('jit', '` + jitSetting + `', true), set_config('max_parallel_workers_per_gather', '` + parallelSetting + `', true), set_config('statement_timeout', $1, true),
       set_config('` + ownKeySetting + `', $2, true), set_config('` + strategiesSetting + `', $3, true), set_config('` + rulingsSetting + `', $4, true)`

// open begins the transaction on its own, unless it is begun.
func (r *readTx) open(ctx context.Context) (pgx.Tx, error) {
	if r.ended {
		return nil, errReadEnded
	}
	if r.Tx != nil {
		return r.Tx, nil
	}
	tx, err := r.conn.Conn().BeginTx(ctx, pgx.TxOptions{BeginQuery: beginRead})
	if err != nil {
		return nil, err
	}
	r.Tx = tx
	_, err = tx.Exec(ctx, setRead, r.settings...)
	return tx, err
}

// SendBatch sends b, with the begin before it when the transaction is not
// begun.
func (r *readTx) SendBatch(ctx context.Context, b *pgx.Batch) pgx.BatchResults {
	if r.Tx == nil && r.pipelined {
		whole := &pgx.Batch{}
		whole.BeginTx(pgx.TxOptions{BeginQuery: beginRead})
		whole.Queue(setRead, r.settings...)
		whole.QueuedQueries = append(whole.QueuedQueries, b.QueuedQueries...)
		if r.last {
			whole.Queue("commit")
		}
		br := r.conn.Conn().SendBatch(ctx, whole)
		if _, err := br.Exec(); err != nil {
			_ = br.Close()
			return failedBatch{err}
		}
		r.Tx, r.ended = br.Tx(), r.last
		// Settings that fail end the batch: b's first statement answers why.
		_, _ = br.Exec()
		return br
	}
	tx, err := r.open(ctx)
	if err != nil {
		return failedBatch{err}
	}
	return tx.SendBatch(ctx, b)
}

// Query runs one statement, the read's first one together with the begin.
func (r *readTx) Query(ctx context.Context, sql string, args ...any) (pgx.Rows, error) {
	if r.Tx == nil && r.pipelined {
		b := &pgx.Batch{}
		b.Queue(sql, args...)
		br := r.SendBatch(ctx, b)
		rows, err := br.Query()
		if err != nil {
			_ = br.Close()
		}
		return lastRows{Rows: rows, batch: br}, err
	}
	tx, err := r.open(ctx)
	if err != nil {
		return failedRows{err: err}, err
	}
	return tx.Query(ctx, sql, args...)
}

// lastRows are the rows of the last statement of a batch: closed, they close
// it, so the connection is free for the next statement. A connection lost
// only then fails that statement; a commit of nothing written has no other
// failure.
type lastRows struct {
	pgx.Rows
	batch pgx.BatchResults
}

func (r lastRows) Next() bool {
	if r.Rows.Next() {
		return true
	}
	r.Close()
	return false
}

func (r lastRows) Close() {
	r.Rows.Close()
	_ = r.batch.Close()
}

// failedBatch is a batch that could not be sent, or whose transaction could
// not be begun.
type failedBatch struct{ err error }

func (b failedBatch) Exec() (pgconn.CommandTag, error) { return pgconn.CommandTag{}, b.err }
func (b failedBatch) Query() (pgx.Rows, error)         { return failedRows(b), b.err }
func (b failedBatch) QueryRow() pgx.Row                { return oneRow{failedRows(b)} }
func (b failedBatch) Close() error                     { return b.err }
func (failedBatch) Tx() pgx.Tx                         { return nil }

// simple runs sql, which a prepared statement cannot be, in the read's
// transaction, begun for it if need be, as a simple query.
func simple(ctx context.Context, tx pgx.Tx, sql string) ([]*pgconn.Result, error) {
	if r, ok := tx.(*readTx); ok {
		if _, err := r.open(ctx); err != nil {
			return nil, err
		}
	}
	return tx.Conn().PgConn().Exec(ctx, sql).ReadAll()
}

// Conn is the connection the read holds: to prepare a statement on and to ask
// its state, never to run one, which would run outside the read's transaction
// (TestNoStatementGoesPastTheReadsTransaction).
func (r *readTx) Conn() *pgx.Conn { return r.conn.Conn() }

// Begin begins a savepoint.
func (r *readTx) Begin(ctx context.Context) (pgx.Tx, error) {
	tx, err := r.open(ctx)
	if err != nil {
		return nil, err
	}
	return tx.Begin(ctx)
}

// Exec runs a statement that answers no rows.
func (r *readTx) Exec(ctx context.Context, sql string, args ...any) (pgconn.CommandTag, error) {
	tx, err := r.open(ctx)
	if err != nil {
		return pgconn.CommandTag{}, err
	}
	return tx.Exec(ctx, sql, args...)
}

// QueryRow runs a statement that answers one row.
func (r *readTx) QueryRow(ctx context.Context, sql string, args ...any) pgx.Row {
	rows, _ := r.Query(ctx, sql, args...)
	return oneRow{rows}
}

// Commit ends the transaction, unless it went out with the last statement.
func (r *readTx) Commit(ctx context.Context) error {
	if r.ended {
		return nil
	}
	return r.Tx.Commit(ctx)
}

// Rollback ends the transaction, if it is begun and has not ended, and gives
// the connection back.
func (r *readTx) Rollback(ctx context.Context) error {
	defer r.conn.Release()
	if r.Tx == nil || r.ended && r.Conn().PgConn().TxStatus() == 'I' {
		return nil
	}
	return r.Tx.Rollback(ctx)
}

// call is a statement with its arguments.
type call struct {
	stmt stmt
	args []any
}

// runAll runs calls, none of which needs another's rows, and hands the rows of
// each to read, in their order: sent together where the connection takes them
// so (readTx.pipelined), so they cost one wait instead of one each. It ends at
// the first statement that fails and at the first error of read. With last they
// are the last the read asks.
func runAll(ctx context.Context, tx pgx.Tx, calls []call, last bool, read func(i int, rows pgx.Rows) error) error {
	if len(calls) == 0 {
		return nil
	}
	r, _ := tx.(*readTx)
	if r == nil || !r.pipelined {
		for i, a := range calls {
			rows, _ := run(ctx, tx, a.stmt, a.args...)
			if err := read(i, rows); err != nil {
				return err
			}
		}
		return nil
	}
	b := &pgx.Batch{}
	for _, a := range calls {
		noteRunning(ctx, a.stmt)
		if err := prepare(ctx, tx, a.stmt, a.args); err != nil {
			return err
		}
		b.Queue(a.stmt.Name, a.args...)
	}
	if last {
		endsWith(tx)
	}
	// Sending waits for the answer to the begin, which comes with the first
	// statement's: a deadline there cuts that one.
	noteRunning(ctx, calls[0].stmt)
	br := tx.SendBatch(ctx, b)
	for i, a := range calls {
		noteRunning(ctx, a.stmt)
		rows, _ := br.Query()
		err := read(i, rows)
		rows.Close()
		if err != nil {
			_ = br.Close()
			return err
		}
	}
	return br.Close()
}
