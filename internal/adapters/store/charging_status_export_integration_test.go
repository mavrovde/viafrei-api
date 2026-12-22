//go:build integration

package store

import (
	"context"
	"fmt"
	"strings"

	"github.com/jackc/pgx/v5"
)

// legacyChargeStatus is each point's status at $8 and the next report
// after it as the charging reads took them before chargeStatus: from the
// point's ticks, every daily partition probed, under the point's keys
// (chargeStatusKeys).
var legacyChargeStatus = chargeStatusTwins + `left join lateral (
  select ` + chargeAvailability + ` availability, o.observed_at, coalesce(o.feed_ts, o.last_updated) stated_at, o.source_feed source_ref
  from ` + chargeStatusKeys + `
  join charging_point_status o on o.evse_id = sk.match_key and (sk.only_feed is null or o.source_feed = sk.only_feed)
  where o.source_feed = any((` + ruledFamilies("$3") + `)::text[]) and o.observed_at <= $8
    and coalesce(o.confidentiality, 'noRestriction') = 'noRestriction'
  order by o.observed_at desc, sk.ord, o.source_feed
  limit 1) o on true
left join lateral (
  select min(o.observed_at) next_at
  from ` + chargeStatusKeys + `
  join charging_point_status o on o.evse_id = sk.match_key and (sk.only_feed is null or o.source_feed = sk.only_feed)
  where o.source_feed = any((` + ruledFamilies("$3") + `)::text[]) and o.observed_at > $8
    and coalesce(o.confidentiality, 'noRestriction') = 'noRestriction') nx on true`

// ChargingRows runs the charging read (chargingNear) with args and
// returns every row's values; legacy reads the points' status as before
// chargeStatus, for the integration test that compares the two.
func ChargingRows(ctx context.Context, s *Store, legacy bool, args ...any) ([][]any, error) {
	st := chargingNear
	q := st.SQL
	if legacy {
		now := opaqued(fromFams(chargeStatus), st.Types...)
		if strings.Count(q, now) != 1 {
			return nil, fmt.Errorf("%s: the status laterals are not in the statement", st.Name)
		}
		q = strings.Replace(q, now, opaqued(fromFams(legacyChargeStatus), st.Types...), 1)
	}
	return ReadValue(ctx, s, func(ctx context.Context, tx pgx.Tx) ([][]any, error) {
		rows, err := tx.Query(ctx, q, args...)
		if err != nil {
			return nil, err
		}
		defer rows.Close()
		var out [][]any
		for rows.Next() {
			v, err := rows.Values()
			if err != nil {
				return nil, err
			}
			out = append(out, v)
		}
		return out, rows.Err()
	})
}
