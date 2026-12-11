package store

import (
	"context"
	"strconv"

	"github.com/jackc/pgx/v5"

	"github.com/mavrovde/viafrei-api/internal/domain/transit"
)

// lineColours reads the line colours of trips ($1 their feeds, $2 their
// ids, in step): each trip's route's colour and text colour as the
// timetable states them (the loader keeps a routes file column the table
// has none for in extras), on the trips' and routes' keys. A trip
// the timetable no longer holds answers no row.
var lineColours = named("api_line_colours", `
select j.feed, j.trip, nullif(btrim(r.extras->>'route_color'), ''), nullif(btrim(r.extras->>'route_text_color'), '')
  from unnest($1::smallint[], $2::text[]) j(feed, trip)
  join trips t on t.gtfs_feed_key = j.feed and t.id = j.trip and t.deleted_at is null
  join routes r on r.gtfs_feed_key = t.gtfs_feed_key and r.id = t.route_id and r.deleted_at is null`, "smallint[]", "text[]")

// tripKey is a trip of the timetable: its feed and its id.
type tripKey struct {
	feed int16
	trip string
}

// lineColoursOf are a trip's line colours, as transit.LineColour states
// them.
type lineColoursOf struct{ line, text *string }

// LineColours sets the line colours of each departure of boards
// (lineColours, as transit.LineColour states them), in one read of every
// trip they name; nothing is read when they name none.
func (s *Store) LineColours(ctx context.Context, boards ...[]transit.Departure) error {
	seen := map[tripKey]bool{}
	var (
		feeds []int16
		trips []string
	)
	for _, b := range boards {
		for _, d := range b {
			if k, ok := tripOf(d.JourneyID); ok && !seen[k] {
				seen[k] = true
				feeds, trips = append(feeds, k.feed), append(trips, k.trip)
			}
		}
	}
	if len(trips) == 0 {
		return nil
	}
	of, err := ReadValue(ctx, s, func(ctx context.Context, tx pgx.Tx) (map[tripKey]lineColoursOf, error) {
		of := map[tripKey]lineColoursOf{}
		rows, _ := run(ctx, tx, lineColours, feeds, trips)
		var (
			k          tripKey
			line, text *string
		)
		_, err := pgx.ForEachRow(rows, []any{&k.feed, &k.trip, &line, &text}, func() error {
			of[k] = lineColoursOf{transit.LineColour(line), transit.LineColour(text)}
			return nil
		})
		return of, err
	})
	if err != nil {
		return err
	}
	for _, b := range boards {
		for i := range b {
			if k, ok := tripOf(b[i].JourneyID); ok {
				b[i].LineColor, b[i].LineTextColor = of[k].line, of[k].text
			}
		}
	}
	return nil
}

// tripOf is the trip a journey id names (transit.TripOfJourney), its feed
// as the timetable keys it.
func tripOf(journey string) (tripKey, bool) {
	feed, trip, ok := transit.TripOfJourney(journey)
	if !ok {
		return tripKey{}, false
	}
	f, err := strconv.ParseInt(feed, 10, 16)
	if err != nil {
		return tripKey{}, false
	}
	return tripKey{int16(f), trip}, true
}
