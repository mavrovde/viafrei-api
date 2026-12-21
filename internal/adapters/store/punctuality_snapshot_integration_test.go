//go:build integration

package store_test

import (
	"bytes"
	"context"
	_ "embed"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/mavrovde/viafrei-api/internal/adapters/store"
	"github.com/mavrovde/viafrei-api/internal/domain/transit"
)

// derivePunctuality is the statement the platform computes the areas'
// punctuality snapshot with (testdata/transit-punctuality.sql).
//
//go:embed testdata/transit-punctuality.sql
var derivePunctuality string

// plantPunctualitySnapshot writes a snapshot of every area's punctuality
// as the platform does, at the instant it runs (now() cut to the
// millisecond), from the delays the copy holds.
func plantPunctualitySnapshot() string {
	return `insert into domains.transit_punctuality (source_id, external_id, time_window, area_level, area_code, area_name, trips_observed,
	   trips_late, trips_skipped_stop, trips_untimed, median_worst_delay_s, stops_seen, newest_at, source_ref, snapshot_at)
	 select 'delfi-punctuality', d.external_id, d.time_window, d.area_level, d.area_code, d.area_name, d.trips_observed, d.trips_late,
	        d.trips_skipped_stop, d.trips_untimed, d.median_worst_delay_s, d.stops_seen, d.newest_at, d.source_ref, d.snapshot_at
	   from (` + strings.TrimRight(strings.TrimSpace(derivePunctuality), ";") + `) d`
}

// punctualityDelays are Trip Updates delays of two Länder, in both windows,
// the source owning its licence's row (areaTripDelays, whose Kreise 09162
// and 09184 they add to): Köln (a kreisfreie Stadt) and the Rhein-Erft-Kreis
// in Nordrhein-Westfalen, Starnberg in Bayern, trips that call in several
// Kreise, skipped stops, untimed calls and delays on the windows' edges, so
// every Land and Kreis row of the definition has something to count.
func punctualityDelays() []string {
	return append(areaTripDelays(),
		`insert into public.gazetteer_places (kind, name, name_norm, admin_code, source_id, external_id, rank, geom)
		 values ('city', 'Testköln', 'testkoln', '05315000', 'bkg_gvisys', 'p507-c1', 1, vf_test.point(null)),
		        ('district', 'Test-Erft-Kreis', 'testerftkreis', '05362', 'bkg_gvisys', 'p507-d1', 1, vf_test.point(null)),
		        ('district', 'Testköln', 'testkoln', '05315', 'bkg_gvisys', 'p507-d2', 1, vf_test.point(null)),
		        ('district', 'Teststarnberg', 'teststarnberg', '09188', 'bkg_gvisys', 'p507-d3', 1, vf_test.point(null))
		 on conflict do nothing`,
		`insert into public.transit_delays (observed_at, feed_ts, trip_id, stop_id, stop_sequence, delay_s, schedule_relationship, source)
		 select now() - (g % 70) * interval '1 minute' - (g % 7) * interval '1 second', now(), 'p507-t' || (g % 97),
		        (array['de:05315:1', 'de:05315:2', 'de:05362:7', 'de:09162:3', 'de:09188:4', 'de:05:9', 'de:05362', 'x:1'])[1 + g % 8] || ':' || (g % 13),
		        g % 9, case when g % 11 = 0 then null else (g * 37) % 900 - 60 end,
		        case when g % 11 = 0 then 'SKIPPED' else 'SCHEDULED' end, 'delfi_rt_tu'
		   from generate_series(1, 3000) g`,
		`insert into public.transit_delays (observed_at, feed_ts, trip_id, stop_id, stop_sequence, delay_s, schedule_relationship, source)
		 values (now() - interval '30 minutes', now(), 'p507-edge', 'de:05315:1', 1, 400, 'SCHEDULED', 'delfi_rt_tu'),
		        (now() - interval '60 minutes', now(), 'p507-edge3', 'de:09188:4', 1, 10, 'SCHEDULED', 'delfi_rt_tu')`,
	)
}

// definitionRow is the area punctuality definition's row of a window.
type definitionRow struct {
	level, code    string
	name           *string
	observed, late int
	skipping, unt  int
	median         *int
	stops          int
	newest         *time.Time
	family         string
}

// atInstant is the definition with its now() replaced by the instant at.
func atInstant(def string, at time.Time) string {
	return strings.ReplaceAll(def, "now()", "'"+at.UTC().Format(time.RFC3339Nano)+"'::timestamptz")
}

// TestTheSnapshotAnswersAsTheDefinitionAtItsInstant (#507): for every area
// the snapshot holds (Germany, every Land, every kreisfreie Stadt and Kreis),
// an area's answer read from the snapshot is the area punctuality
// definition's at the snapshot's instant, current window and the window
// before, every figure the same.
func TestTheSnapshotAnswersAsTheDefinitionAtItsInstant(t *testing.T) {
	st, cp := private(t, append(punctualityDelays(), plantPunctualitySnapshot())...)
	fams := registerFamilies(t, st)
	conn, err := pgx.Connect(bounded(t), cp.ReaderURL)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = conn.Close(context.WithoutCancel(bounded(t))) }()
	var (
		at    time.Time
		areas []string
	)
	if err := conn.QueryRow(bounded(t), `select max(snapshot_at), array_agg(distinct area_code order by area_code)
		from domains.transit_punctuality where closed_at is null`).Scan(&at, &areas); err != nil {
		t.Fatal(err)
	}
	var lands, kreise, answered, before int
	for _, area := range areas {
		switch {
		case area == "de":
		case len(area) == 2:
			lands++
		case len(area) == 5:
			kreise++
		}
		want, err := definitionAt(bounded(t), conn, area, fams, at)
		if err != nil {
			t.Fatalf("%s: the definition: %v", area, err)
		}
		d, err := st.Disruptions(bounded(t), transit.DisruptionQuery{Area: area, Limit: 1, Now: time.Now()}, fams)
		if err != nil {
			t.Fatalf("%s: %v", area, err)
		}
		if d.Punctuality != nil {
			answered++
			if d.Punctuality.Previous != nil {
				before++
			}
		}
		if got := answerOf(d.Punctuality); got != want {
			t.Errorf("%s: the snapshot answers\n  %s\nthe definition at %s answers\n  %s", area, got, at.Format(time.RFC3339Nano), want)
		}
	}
	// Germany and the sixteen Länder are rows of every snapshot; the planted
	// delays reach four Kreise and cities, and every area with a trip
	// answers figures (Germany, two Länder, four Kreise), each with its
	// window before.
	if lands != 16 || kreise < 4 || answered < 7 || before < 7 {
		t.Fatalf("the snapshot holds %d Länder and %d Kreise, %d answered, %d with the window before: %v", lands, kreise, answered, before, areas)
	}
}

// definitionAt is the answer the definition gives for area at the instant
// at: its current row, and the previous window's counts when it observed a
// trip; "none" when the current window has no row.
func definitionAt(ctx context.Context, conn *pgx.Conn, area string, fams []string, at time.Time) (string, error) {
	var r definitionRow
	err := conn.QueryRow(ctx, atInstant(store.PunctualityDefinition(area, false), at), area, fams).Scan(&r.level, &r.code, &r.name,
		&r.observed, &r.late, &r.skipping, &r.unt, &r.median, &r.stops, &r.newest, &r.family)
	if errors.Is(err, pgx.ErrNoRows) {
		return answerOf(nil), nil
	}
	if err != nil {
		return "", err
	}
	p := &transit.Punctuality{AreaLevel: r.level, AreaCode: r.code, AreaName: r.name, TripsObserved: r.observed, TripsLate: r.late,
		TripsSkipping: r.skipping, TripsUntimed: r.unt, MedianWorstDelay: r.median, StopsSeen: r.stops, ObservedAt: r.newest, Family: r.family}
	var w transit.PunctualityWindow
	switch err := conn.QueryRow(ctx, atInstant(store.PunctualityDefinition(area, true), at), area, fams).Scan(&w.TripsObserved, &w.TripsLate); {
	case errors.Is(err, pgx.ErrNoRows):
	case err != nil:
		return "", err
	case w.TripsObserved > 0:
		p.Previous = &w
	}
	return answerOf(p), nil
}

// answerOf is an area's punctuality as one comparable line.
func answerOf(p *transit.Punctuality) string {
	if p == nil {
		return "none"
	}
	line := fmt.Sprintf("%s|%s|%v|%d|%d|%d|%d|%v|%d|%v|%s", p.AreaLevel, p.AreaCode, deref(p.AreaName), p.TripsObserved, p.TripsLate,
		p.TripsSkipping, p.TripsUntimed, deref(p.MedianWorstDelay), p.StopsSeen, deref(p.ObservedAt), p.Family)
	if p.Previous != nil {
		line += fmt.Sprintf("|previous %d/%d", p.Previous.TripsObserved, p.Previous.TripsLate)
	}
	return line
}

// TestAStaleOrMissingSnapshotAnswersNoFigures (#507): a snapshot older than
// db.punctuality_snapshot_max_age answers the area as one with no figures,
// logs its age and reads stale; an open row of an older snapshot than the
// newest never answers; no snapshot at all answers no figures and reads as
// not held.
func TestAStaleOrMissingSnapshotAnswersNoFigures(t *testing.T) {
	st, cp := private(t, append(punctualityDelays(), plantPunctualitySnapshot())...)
	var logged bytes.Buffer
	st.WithLogger(slog.New(slog.NewTextHandler(&logged, nil)))
	fams := registerFamilies(t, st)
	owner, err := cp.Owner(bounded(t))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = owner.Close(context.WithoutCancel(bounded(t))) }()
	ask := func(area string) *transit.Punctuality {
		t.Helper()
		d, err := st.Disruptions(bounded(t), transit.DisruptionQuery{Area: area, Limit: 1, Now: time.Now()}, fams)
		if err != nil {
			t.Fatal(err)
		}
		return d.Punctuality
	}
	exec := func(sql string) {
		t.Helper()
		if _, err := owner.Exec(bounded(t), sql); err != nil {
			t.Fatal(err)
		}
	}
	if p := ask("05315"); p == nil || p.AreaLevel != "city" || p.Previous == nil {
		t.Fatalf("a fresh snapshot answers the city with both windows: %+v", p)
	}
	if fresh, age, err := st.PunctualitySnapshot(bounded(t)); err != nil || !fresh || age > time.Minute {
		t.Fatalf("a fresh snapshot: %v %v %v", fresh, age, err)
	}

	// An open row of an older snapshot (a run that could not close it) is
	// not the newest snapshot's, and never answers.
	exec(`insert into domains.transit_punctuality (source_id, external_id, time_window, area_level, area_code, area_name, trips_observed,
	        trips_late, trips_skipped_stop, trips_untimed, stops_seen, source_ref, snapshot_at)
	      values ('delfi-punctuality', 'current:09999', 'current', 'kreis', '09999', 'Altkreis', 3, 1, 0, 0, 2, 'tripupdates',
	              now() - interval '1 minute')`)
	if p := ask("09999"); p != nil {
		t.Fatalf("an older snapshot's row answered: %+v", p)
	}

	// Ten minutes old, past the default 180 s: no figures, a logged age,
	// and the readiness detail reads it stale.
	exec(`update domains.transit_punctuality set snapshot_at = snapshot_at - interval '10 minutes'`)
	if p := ask("05315"); p != nil {
		t.Fatalf("a stale snapshot answered: %+v", p)
	}
	if line := logged.String(); !strings.Contains(line, "the snapshot is stale") || !strings.Contains(line, "age_s=6") ||
		!strings.Contains(line, "max_age_s=180") || !strings.Contains(line, "area=05315") {
		t.Fatalf("the stale snapshot is not logged with its age: %s", line)
	}
	if fresh, age, err := st.PunctualitySnapshot(bounded(t)); err != nil || fresh || age < 10*time.Minute {
		t.Fatalf("a stale snapshot: %v %v %v", fresh, age, err)
	}

	// No snapshot: no figures, logged, and not held.
	logged.Reset()
	exec(`update domains.transit_punctuality set closed_at = now()`)
	if p := ask("05"); p != nil {
		t.Fatalf("no snapshot answered: %+v", p)
	}
	if !strings.Contains(logged.String(), "no snapshot is held") {
		t.Fatalf("a missing snapshot is not logged: %s", logged.String())
	}
	if fresh, age, err := st.PunctualitySnapshot(bounded(t)); err != nil || fresh || age != 0 {
		t.Fatalf("no snapshot: %v %v %v", fresh, age, err)
	}
}
