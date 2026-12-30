package store

import (
	"context"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/mavrovde/viafrei-api/internal/domain/parking"
)

// parkingForecast reads the publisher's forecast bands of the facilities $1
// for the day type $2, of the families $3 whose source was checked within
// three of its cadences before $4 (or is paused with its rows held): the
// current rows of the editions in force on the Berlin day of $4.
var parkingForecast = named("api_parking_forecast", `
select 'p:' || p.facility_id, p.source_feed, p.class, p.band_start::int, p.band_end::int, to_char(p.valid_from, 'YYYY-MM-DD')
  from parking_forecast_profiles p
 where p.facility_id = any((select $1::bigint[])::bigint[])
   and p.day_type = (select $2::text)
   and p.superseded_at is null and p.deleted_at is null
   and p.valid_from <= ((select $4::timestamptz) at time zone 'Europe/Berlin')::date
   and p.source_feed = any((`+openFamilies("(select $3::text[])")+`)::text[])
   and exists (select 1 from feed_checks c
                where c.feed_key = p.source_feed
                  and (c.checked_at > (select $4::timestamptz) - make_interval(secs => 3 * coalesce(c.cadence_s, 86400)) or (c.paused and c.checked_at is not null)))
 order by p.facility_id, p.valid_from desc, p.band_start`, "bigint[]", "text", "text[]", "timestamptz")

// facilityIDs are the row ids of the sites of the platform's own table
// among ids: a forecast is published for those alone.
func facilityIDs(ids []string) []int64 {
	var out []int64
	for _, id := range ids {
		if raw, own := strings.CutPrefix(id, "p:"); own {
			if n, err := strconv.ParseInt(raw, 10, 64); err == nil {
				out = append(out, n)
			}
		}
	}
	return out
}

// ParkingForecast reads the forecast bands of the sites ids for the
// forecast day type, of the families given (features.Parking); none is read
// when no site can have one.
func (s *Store) ParkingForecast(ctx context.Context, ids []string, dayType string, families []string, now time.Time) ([]parking.ForecastRow, error) {
	facilities := facilityIDs(ids)
	if len(facilities) == 0 {
		return nil, nil
	}
	return ReadValue(ctx, s, func(ctx context.Context, tx pgx.Tx) ([]parking.ForecastRow, error) {
		rows, _ := runLast(ctx, tx, parkingForecast, facilities, dayType, families, now)
		return pgx.CollectRows(rows, func(r pgx.CollectableRow) (parking.ForecastRow, error) {
			var v parking.ForecastRow
			err := r.Scan(&v.Site, &v.Family, &v.Class, &v.FromHour, &v.ToHour, &v.ValidFrom)
			return v, err
		})
	})
}
