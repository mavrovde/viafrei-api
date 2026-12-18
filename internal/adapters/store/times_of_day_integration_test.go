//go:build integration

package store_test

import (
	"testing"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/mavrovde/viafrei-api/internal/adapters/store"
	"github.com/mavrovde/viafrei-api/internal/testkit/req"
)

// TestTheTimeOfDayFilterHoldsEveryCallAcrossTheClockChanges: the boards'
// stop-time pre-filter (timesOfDay) holds every call the window holds,
// read through callAt itself, for windows at both of 2026's clock changes
// (29 March, 25 October), in the week after each (a span of mixed
// offsets), across midnight, in plain summer and winter and over a whole
// day; and it reads no more than the window and the hour of a clock
// change (#338). Every service day a call of the window can belong to is
// tried, with every stop time from 0 to 48 h in 5-minute steps. Dropping
// the clock change's widening, or reading a fixed offset, misses calls.
func TestTheTimeOfDayFilterHoldsEveryCallAcrossTheClockChanges(t *testing.T) {
	req.Covers(t, "FR-TRANSIT-001")
	ctx := bounded(t)
	conn, err := pgx.Connect(ctx, db.ReaderURL)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = conn.Close(ctx) }()
	q := `with r as (` + store.TimesOfDay("$1::timestamptz", "$2::timestamptz") + `),
calls as (
  select mod(date_part('epoch', st.departure)::bigint, 86400::bigint) tod, ` + store.CallAt + ` at
  from (select d::date service_date
          from generate_series(($1::timestamptz - interval '9 days')::date, ($2::timestamptz + interval '2 days')::date, interval '1 day') d) sd
  cross join (select make_interval(secs => s) departure from generate_series(0, 172800, 300) s) st)
select count(*) filter (where c.at >= $1::timestamptz and c.at < $2::timestamptz),
       count(*) filter (where c.at >= $1::timestamptz and c.at < $2::timestamptz
                          and not exists (select 1 from r where c.tod >= r.lo and c.tod < r.hi)),
       (select coalesce(sum(r.hi - r.lo), 0) from r)
from calls c`
	day := 24 * time.Hour
	for _, w := range []struct {
		from string
		long time.Duration
		// widened: the span holds a clock change, so the filter reads
		// the window and its hour.
		widened bool
	}{
		{"2026-03-29T00:30:00Z", time.Hour, true},      // the clocks go forward at 01:00 UTC
		{"2026-03-30T21:30:00Z", 4 * time.Hour, true},  // the day after, across midnight
		{"2026-04-03T08:00:00Z", time.Hour, true},      // summer, the change within 8 days
		{"2026-10-25T00:30:00Z", time.Hour, true},      // the clocks go back at 01:00 UTC
		{"2026-10-24T20:30:00Z", 4 * time.Hour, true},  // the evening before, across midnight
		{"2026-10-28T12:00:00Z", 23 * time.Hour, true}, // winter, the change within 8 days
		{"2026-07-15T21:30:00Z", 4 * time.Hour, false}, // summer, across midnight
		{"2026-12-18T22:30:00Z", 2 * time.Hour, false}, // winter, across midnight
		{"2026-12-18T10:00:00Z", day, false},           // a whole day
	} {
		from, err := time.Parse(time.RFC3339, w.from)
		if err != nil {
			t.Fatal(err)
		}
		var in, missed, width int64
		if err := conn.QueryRow(ctx, q, from, from.Add(w.long)).Scan(&in, &missed, &width); err != nil {
			t.Fatalf("%s: %v", w.from, err)
		}
		most := int64(w.long / time.Second)
		if w.widened {
			most += 3600
		}
		most = min(most, 86400)
		if in == 0 || missed != 0 || width > most {
			t.Errorf("%s + %s: %d calls, %d outside the ranges, ranges of %d s (at most %d)", w.from, w.long, in, missed, width, most)
		}
	}
}
