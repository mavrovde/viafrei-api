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
// key ending .de1, .de2, ...) is counted once, by its site key
// (autobahnSiteKey).
var stateMotorways = opaqueNamed("api_state_motorways", `select `+canonicalMotorway+` road,
       count(distinct e.site_key) filter (where e.event_kind = 'closure')::int,
       count(distinct e.site_key) filter (where e.event_kind = 'jam')::int,
       count(distinct e.site_key) filter (where e.event_kind = 'hazard')::int,
       count(distinct e.site_key) filter (where e.event_kind = 'roadworks')::int
from `+autobahnEventsOf("$3", "$2::timestamptz")+` e
where e.withdrawn_at is null and e.source_ref = any($1) and `+eventPermitted+`
  and e.road_class = 'motorway' and e.road_ref is not null
  and ($3 = 'de' or e.state_code = $3)
  and e.valid_from <= $2 and (e.valid_to is null or e.valid_to > $2) and e.in_force
  and e.event_kind = any(array['closure', 'jam', 'hazard', 'roadworks'])
group by 1
order by 1`, "text[]", "timestamptz", "text")

// autobahnSiteKey is an Autobahn GmbH row's site (e, the operator's stored
// row), the key the motorway tiles and tools fold its section copies by:
// the one its writer stored (derived_site_key: the md5 of the database's
// autobahn_site_key of the row under its own road), else that key computed
// from the row's payload. The copies of one situation, one per motorway
// section (the key ending .de1, .de2, ...), share it when they would be
// printed alike: road, kind, key without the section, headline, subtitle,
// traffic type, delay, start and description lead.
const autobahnSiteKey = `coalesce(e.derived_site_key, (select md5(autobahn_site_key(e.road, e.kind, e.ext_id, e.title, e.subtitle, e.extent,
              e.abnormal_traffic_type, e.delay_s, r.raw, s.starts_at, s.future)::text)::uuid
            from (select autobahn_raw_resolve(e.raw, e.raw_hash, e.ext_id, e.observed_at) raw offset 0) r
            cross join lateral autobahn_starts_at(r.raw) s))::text`

// autobahnEventsOf is trafficEventsOf with the Autobahn GmbH's rows alone:
// the traffic messages' branch and its union are cut out, not kept with no
// row. A union keeps the planner from leaving out the columns the reading
// statement never reads, so each Autobahn row built every one of them; the
// Land's motorway counts over Germany read 361 to 385 ms on prod against
// 428 to 465 ms with the branch kept empty (2026-12-02, same rows and
// buffers). Each row carries its site key (site_key, autobahnSiteKey).
func autobahnEventsOf(in, at string) string {
	return withAutobahnSiteKey(cutMessagesBranch(trafficEventsOf(in, at)))
}

// withAutobahnSiteKey adds each Autobahn row's site key to the Autobahn
// rows s, and panics unless s holds each fragment it extends once.
func withAutobahnSiteKey(s string) string {
	for _, r := range [][2]string{
		{"e.geom, e.source, ", "e.geom, e.source, " + autobahnSiteKey + " site_key, "},
		{"null::bigint note_ref\n  from autobahn a", "null::bigint note_ref, a.site_key\n  from autobahn a"},
		{"b.note_ref, ", "b.note_ref, b.site_key, "},
	} {
		if strings.Count(s, r[0]) != 1 {
			panic("the Autobahn rows have no single " + r[0])
		}
		s = strings.Replace(s, r[0], r[1], 1)
	}
	return s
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
