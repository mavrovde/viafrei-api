package store

import (
	"context"
	"regexp"
	"time"

	"github.com/jackc/pgx/v5"
)

// planHistory renews, once per every (db.plan_history_check) on each
// connection, the prepared statements whose plan history has drifted.
//
// Under plan_cache_mode auto Postgres keeps, per prepared statement, the
// average cost of every custom plan it made, and compares the generic plan
// with that average each time the generic plan is made again (after an
// ANALYZE or other invalidation of a table it reads). A statement whose
// parameters are all read opaque (opaque) costs the same custom or generic
// at any one time, so a fresh statement settles on the generic plan after
// its first five; but the average is of every plan since the statement was
// prepared, and on a table that grows through the day (a day's partition,
// a hot table re-analysed) the generic plan made again costs more than the
// average of the cheaper plans before it: auto then plans every call afresh
// for the rest of the connection's life (#338: on prod, connections hours
// old planned such statements on every call while the same statement
// prepared fresh in another session took its generic plan; reproduced on
// Postgres 16 by growing and analysing a table under a prepared statement).
// Deallocating such a statement drops the stale average: the next run
// prepares it again, plans five times and settles on its generic plan.
//
// Only statements whose every parameter is opaque (settles) are renewed:
// one with a bare parameter may be custom-planned by design (its values
// pick the plan), and renewing it would only cost a generic plan more.
type planHistory struct {
	every time.Duration
}

// newPlanHistory checks each connection's statements every every; 0 never.
func newPlanHistory(every time.Duration) *planHistory {
	return &planHistory{every: every}
}

// nextCheck is the key of a connection's next check in its custom data.
const nextCheck = "viafrei_api.plan_history_next"

// due is whether the statements of the connection whose custom data is
// data are to be checked at now, and if so books its next check, kept with
// the connection (one read uses it at a time): the first read on a connection books it, the check itself waits a
// whole interval (a fresh connection has no history).
func (p *planHistory) due(data map[string]any, now time.Time) bool {
	if p.every <= 0 {
		return false
	}
	next, ok := data[nextCheck].(time.Time)
	if ok && now.Before(next) {
		return false
	}
	data[nextCheck] = now.Add(p.every)
	return ok
}

// planDrifted lists the statements of a connection that Postgres planned
// custom after their first five.
var planDrifted = named("api_plan_drifted", `select name from pg_prepared_statements where custom_plans > 5`)

// prepared is a connection's prepared statements: those Postgres planned
// custom after their first five, and how one is deallocated.
type prepared interface {
	drifted(ctx context.Context) ([]string, error)
	Deallocate(ctx context.Context, name string) error
}

// txPrepared is the prepared statements of a read's connection.
type txPrepared struct{ tx pgx.Tx }

func (p txPrepared) drifted(ctx context.Context) ([]string, error) {
	rows, _ := run(ctx, p.tx, planDrifted)
	return pgx.CollectRows(rows, pgx.RowTo[string])
}

func (p txPrepared) Deallocate(ctx context.Context, name string) error {
	return p.tx.Conn().Deallocate(ctx, name)
}

// renew deallocates, when the connection whose custom data is data is due,
// each of its statements that settles and has drifted, so its next run
// prepares it afresh; it answers how many it deallocated.
func (p *planHistory) renew(ctx context.Context, c prepared, data map[string]any, now time.Time, settles func(string) bool) (int, error) {
	if !p.due(data, now) {
		return 0, nil
	}
	names, err := c.drifted(ctx)
	if err != nil {
		return 0, err
	}
	n := 0
	for _, name := range names {
		if !settles(name) {
			continue
		}
		if err := c.Deallocate(ctx, name); err != nil {
			return n, err
		}
		n++
	}
	return n, nil
}

// anyParam is a parameter; opaqueParam one read opaque, as opaque writes it.
var (
	anyParam    = regexp.MustCompile(`\$[0-9]+`)
	opaqueParam = regexp.MustCompile(`\(select \$[0-9]+::`)
)

// settlesOn is whether sql, a named statement's text, has parameters and
// reads every one opaque: its custom plans cost what its generic plan
// does, so auto settles on the generic plan (planHistory).
func settlesOn(sql string) bool {
	n := len(anyParam.FindAllStringIndex(sql, -1))
	return n > 0 && len(opaqueParam.FindAllStringIndex(sql, -1)) == n
}

// settles is whether the named statement name settles on its generic plan
// (settlesOn); a name no statement has does not.
func settles(name string) bool {
	namedMu.Lock()
	s, ok := namedStmts[name]
	namedMu.Unlock()
	return ok && settlesOn(s.SQL)
}

// PlanHistoryCheck is how often each connection renews its drifted plans
// (db.plan_history_check); 0 never.
func (s *Store) PlanHistoryCheck() time.Duration { return s.plans.every }
