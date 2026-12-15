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
// point's ticks, every daily partition probed.
var legacyChargeStatus = `left join lateral (
  select ` + chargeAvailability + ` availability, o.observed_at, o.source_feed source_ref
  from charging_point_status o
  where o.evse_id = p.point_id and o.source_feed = any((` + ruledFamilies("$3") + `)::text[]) and o.observed_at <= $8
    and coalesce(o.confidentiality, 'noRestriction') = 'noRestriction'
  order by o.observed_at desc
  limit 1) o on true
left join lateral (
  select min(o.observed_at) next_at
  from charging_point_status o
  where o.evse_id = p.point_id and o.source_feed = any((` + ruledFamilies("$3") + `)::text[]) and o.observed_at > $8
    and coalesce(o.confidentiality, 'noRestriction') = 'noRestriction') nx on true`

// ChargingRows runs the charging read of byID and slugs with args and
// returns every row's values; legacy reads the points' status as before
// chargeStatus, for the integration test that compares the two.
func ChargingRows(ctx context.Context, s *Store, byID, slugs, legacy bool, args ...any) ([][]any, error) {
	st := chargingReads[chargingRead{byID: byID, slugs: slugs}]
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
