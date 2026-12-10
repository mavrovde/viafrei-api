package store

import (
	"context"

	"github.com/jackc/pgx/v5"
)

// boundValueLog reads how much of a statement's bound values the session
// would write to the server log: log_parameter_max_length for a logged
// statement, log_parameter_max_length_on_error for a failed one. The
// reader role's own settings answer, as it runs every read; 0 logs none.
var boundValueLog = named("api_bound_value_log", `select current_setting('log_parameter_max_length')::int, current_setting('log_parameter_max_length_on_error')::int`)

// BoundValueLog answers the reader session's log_parameter_max_length and
// log_parameter_max_length_on_error: locateSpot is served only while both
// are 0, so a precise position, a bound value, is never written to the
// server's log (health.Unlogged).
func (s *Store) BoundValueLog(ctx context.Context) (onStatement, onError int, err error) {
	type limits struct{ statement, failed int }
	l, err := ReadValue(ctx, s, func(ctx context.Context, tx pgx.Tx) (limits, error) {
		var l limits
		err := runRow(ctx, tx, boundValueLog).Scan(&l.statement, &l.failed)
		return l, err
	})
	return l.statement, l.failed, err
}
