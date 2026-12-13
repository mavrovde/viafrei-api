//go:build integration

package store_test

import (
	"context"
	"errors"
	"fmt"
	"testing"

	"github.com/jackc/pgx/v5"

	"github.com/mavrovde/viafrei-api/internal/domain/transit"
)

// colouredTrip is the first trip of the shared timetable, whose route
// lineColourSeed colours.
const colouredTrip = `(select t.gtfs_feed_key, t.id, t.route_id from public.trips t where t.deleted_at is null order by t.gtfs_feed_key, t.id limit 1)`

// lineColourSeed colours the first trip's route as a timetable states it: its
// colour in lower case, its text colour no colour.
//
//nolint:misspell // route_color and route_text_color are the timetable's keys
var lineColourSeed = []string{`update public.routes r set extras = r.extras || '{"route_color": " e3000f ", "route_text_color": "white"}'
	where (r.gtfs_feed_key, r.id) = (select c.gtfs_feed_key, c.route_id from ` + colouredTrip + ` c)`}

// A board's departures carry their lines' colours as the timetable states
// them, #RRGGBB; none where it states none, no colour, or the journey names
// no trip it holds.
func TestADepartureCarriesItsLinesColours(t *testing.T) {
	st, pdb := private(t, lineColourSeed...)
	ctx := bounded(t)
	c, err := pgx.Connect(ctx, pdb.ReaderURL)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = c.Close(context.WithoutCancel(ctx)) }()
	var (
		set                int16
		coloured, plain, r string
	)
	if err := c.QueryRow(ctx, `select c.gtfs_feed_key, c.id, c.route_id from `+colouredTrip+` c`).Scan(&set, &coloured, &r); err != nil {
		t.Fatal(err)
	}
	if err := c.QueryRow(ctx, `select t.id from public.trips t where t.deleted_at is null and t.gtfs_feed_key = $1 and t.route_id <> $2 order by t.id limit 1`,
		set, r).Scan(&plain); err != nil {
		t.Fatal(err)
	}
	journey := func(trip string) string { return fmt.Sprintf("%d:%s:20260330", set, trip) }
	one := []transit.Departure{{JourneyID: journey(coloured)}, {JourneyID: journey(plain)}, {JourneyID: journey("no-such-trip")}}
	two := []transit.Departure{{JourneyID: journey(coloured), CallOrder: 2}, {JourneyID: "no journey"}, {JourneyID: "99999:x:20260330"}}
	if err := st.LineColours(ctx, one, two); err != nil {
		t.Fatal(err)
	}
	for _, d := range []transit.Departure{one[0], two[0]} {
		if d.LineColor == nil || *d.LineColor != "#E3000F" || d.LineTextColor != nil {
			t.Errorf("coloured %s: %v %v", d.JourneyID, d.LineColor, d.LineTextColor)
		}
	}
	for _, d := range []transit.Departure{one[1], one[2], two[1], two[2]} {
		if d.LineColor != nil || d.LineTextColor != nil {
			t.Errorf("uncoloured %s: %v %v", d.JourneyID, d.LineColor, d.LineTextColor)
		}
	}
	// No trip named: nothing is read (a cancelled read would fail).
	gone, cancel := context.WithCancel(ctx)
	cancel()
	if err := st.LineColours(gone, []transit.Departure{{JourneyID: "x"}}); err != nil {
		t.Errorf("none named: %v", err)
	}
	if err := st.LineColours(gone, one); !errors.Is(err, context.Canceled) {
		t.Errorf("a failed read: %v, want context.Canceled", err)
	}
}
