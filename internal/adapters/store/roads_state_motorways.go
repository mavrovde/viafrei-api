package store

import (
	"context"
	"fmt"
	"slices"
	"strings"

	"github.com/jackc/pgx/v5"

	"github.com/mavrovde/viafrei-api/internal/domain/roads"
)

// autobahnFamily is the Autobahn GmbH's family, the one a Land's motorway
// counts are read of.
const autobahnFamily = "autobahn"

// stateMotorways reads, for the Land $3 (de: every situation), every
// motorway with an Autobahn GmbH situation in force at $2 placed in it (the
// Land rule of the situations), with those situations by kind: closures,
// jams, warnings that are not jams (hazard) and roadworks, in road order.
// $1 is the Autobahn family when the key may read it, else empty. In force
// is the motorway pages' rule: begun, not ended and not announced for later
// or outside its validity windows (in_force). Only the Autobahn rows are
// read: the traffic messages' branch keeps none.
var stateMotorways = opaqueNamed("api_state_motorways", `select `+canonicalMotorway+` road,
       count(*) filter (where e.event_kind = 'closure')::int,
       count(*) filter (where e.event_kind = 'jam')::int,
       count(*) filter (where e.event_kind = 'hazard')::int,
       count(*) filter (where e.event_kind = 'roadworks')::int
from `+replaceOnce(trafficEventsOf("$3", "$2::timestamptz"), "where e.deleted_at is null", "where e.deleted_at is null and false")+` e
where e.withdrawn_at is null and e.source_ref = any($1) and `+eventPermitted+`
  and e.road_class = 'motorway' and e.road_ref is not null
  and ($3 = 'de' or e.state_code = $3)
  and e.valid_from <= $2 and (e.valid_to is null or e.valid_to > $2) and e.in_force
  and e.event_kind = any(array['closure', 'jam', 'hazard', 'roadworks'])
group by 1
order by 1`, "text[]", "timestamptz", "text")

// replaceOnce replaces old in s by repl, and panics unless s holds old
// exactly once: a statement built at start whose text no longer holds what
// it rewrites fails the start, never reads more rows than it should
// (TestTheLandsMotorwaysReadTheAutobahnRowsAlone).
func replaceOnce(s, old, repl string) string {
	if n := strings.Count(s, old); n != 1 {
		panic(fmt.Sprintf("store: %q found %d times, want once", old, n))
	}
	return strings.Replace(s, old, repl, 1)
}

// canonicalMotorway is the situation's road in its canonical form.
const canonicalMotorway = `upper(replace(e.road_ref, ' ', ''))`

// stateMotorwayCounts reads the Land's motorway counts (stateMotorways) for the
// roads families fams; none when the Autobahn family is not among them.
func stateMotorwayCounts(ctx context.Context, tx pgx.Tx, fams []string, at any, state string) ([]roads.MotorwayCount, error) {
	out := []roads.MotorwayCount{}
	if !slices.Contains(fams, autobahnFamily) {
		return out, nil
	}
	res, _ := run(ctx, tx, stateMotorways, []string{autobahnFamily}, at, state)
	var m roads.MotorwayCount
	_, err := pgx.ForEachRow(res, []any{&m.Road, &m.Counts.Closures, &m.Counts.Jams, &m.Counts.Warnings, &m.Counts.Roadworks}, func() error {
		out = append(out, m)
		return nil
	})
	return out, err
}
