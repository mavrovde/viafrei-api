package store

import (
	"context"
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
// read: the traffic messages' branch is cut out (autobahnEventsOf).
//
// A situation the Autobahn GmbH publishes once per motorway section (its
// key ending .de1, .de2, ...) is counted once (autobahnSite).
var stateMotorways = opaqueNamed("api_state_motorways", `select `+canonicalMotorway+` road,
       count(distinct `+autobahnSite+`) filter (where e.event_kind = 'closure')::int,
       count(distinct `+autobahnSite+`) filter (where e.event_kind = 'jam')::int,
       count(distinct `+autobahnSite+`) filter (where e.event_kind = 'hazard')::int,
       count(distinct `+autobahnSite+`) filter (where e.event_kind = 'roadworks')::int
from `+autobahnEventsOf("$3", "$2::timestamptz")+` e
where e.withdrawn_at is null and e.source_ref = any($1) and `+eventPermitted+`
  and e.road_class = 'motorway' and e.road_ref is not null
  and ($3 = 'de' or e.state_code = $3)
  and e.valid_from <= $2 and (e.valid_to is null or e.valid_to > $2) and e.in_force
  and e.event_kind = any(array['closure', 'jam', 'hazard', 'roadworks'])
group by 1
order by 1`, "text[]", "timestamptz", "text")

// autobahnSite is an Autobahn GmbH situation's identity in a count: its
// copies, one per motorway section (the key ending .de1, .de2, ...), are one
// situation, folded by the partition the reports and the motorway pages use
// (now_reports.go, motorway_sql.go): road, kind, key without the section,
// headline and subtitle.
const autobahnSite = `jsonb_build_array(e.road_ref, e.note_type, regexp_replace(e.origin_key, '[.]de[0-9]+$', ''), e.headline, e.subtitle)`

// autobahnEventsOf is trafficEventsOf with the Autobahn GmbH's rows alone:
// the traffic messages' branch and its union are cut out, not kept with no
// row. A union keeps the planner from leaving out the columns the reading
// statement never reads, so each Autobahn row built every one of them; the
// Land's motorway counts over Germany read 361 to 385 ms on prod against
// 428 to 465 ms with the branch kept empty (2026-12-02, same rows and
// buffers).
func autobahnEventsOf(in, at string) string {
	return cutMessagesBranch(trafficEventsOf(in, at))
}

// cutMessagesBranch cuts the traffic messages' branch and its union out of
// the traffic events s, and panics unless s holds that one branch after the
// Autobahn rows: a statement built at start whose text no longer holds
// what it cuts fails the start, never reads more rows than it should.
func cutMessagesBranch(s string) string {
	const last = "\n  from autobahn a"
	from, to := strings.Index(s, last+"\n  union all\n")+len(last), strings.Index(s, ")\nselect b.event_id")
	if from < len(last) || to < from || strings.Count(s, "\n  union all\n") != 1 {
		panic("the traffic events have no single messages branch to cut")
	}
	return s[:from] + s[to:]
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
