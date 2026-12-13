//go:build integration

package store_test

import (
	"context"
	"slices"
	"testing"
	"time"

	"github.com/mavrovde/viafrei-api/internal/domain/roads"
)

// The motorway list carries each motorway's two ends from the location code
// list, and its counts and worst delay from the motorway summary while the
// summary is current and its families may be read.
func TestMotorwaysCarryTheirEndsAndTheSummarysCounts(t *testing.T) {
	st := seeded(t)
	// Each read is held to its own bound (TST-012): one clock over every
	// read ran out under load and refused the later ones before they began.
	ctx := func() context.Context { return bounded(t) }
	fams := families(t, st, "roads")
	if !slices.Contains(fams, "autobahn") {
		t.Fatalf("the roads families hold no autobahn: %v", fams)
	}
	now := time.Now()
	all, _, _, err := st.Motorways(ctx(), roads.CatalogueQuery{Limit: 500, SummaryFresh: 30 * time.Minute}, fams, now)
	if err != nil || len(all) < 2 {
		t.Fatalf("%d motorways: %v", len(all), err)
	}
	// Every end is a named junction of its own road, the two differ, and a
	// road with two differently named junctions has ends.
	ended := 0
	for _, m := range all {
		var names []string
		owner(t, `select coalesce(array_agg(distinct btrim(name)), '{}') from tmc_locations
where cid = 58 and tabcd = 1 and tcd = 1 and road_number = '`+m.Road+`' and geom is not null and btrim(coalesce(name, '')) <> ''`, &names)
		switch {
		case m.Ends == nil && len(names) >= 2:
			t.Errorf("%s: no ends from %d junction names", m.Road, len(names))
		case m.Ends != nil && (m.Ends.From == m.Ends.To || !slices.Contains(names, m.Ends.From) || !slices.Contains(names, m.Ends.To)):
			t.Errorf("%s: ends %+v of %v", m.Road, m.Ends, names)
		case m.Ends != nil:
			ended++
		}
		if m.Counts != nil || m.WorstDelayS != nil {
			t.Errorf("%s: counted without a summary: %+v %v", m.Road, m.Counts, m.WorstDelayS)
		}
	}
	if ended == 0 {
		t.Error("no motorway of the fixture has ends")
	}

	// A summary of two roads, read a minute ago: one with a jam's delay,
	// one whose worst item states none.
	a, b := all[0].Road, all[1].Road
	change(t, `insert into motorway_summary (road, refreshed_at, read_at, tick, closures, jams, warnings, roadworks, worst, sources)
values ($1, now(), now() - interval '1 minute', now() - interval '1 minute', 12, 1, 0, 79, '{"kind": "warning", "delay_s": 1080}', '{autobahn}'),
       ($2, now(), now() - interval '1 minute', now() - interval '1 minute', 3, 0, 2, 5, '{"kind": "closure"}', '{autobahn}')`, a, b)
	t.Cleanup(func() { change(t, `delete from motorway_summary where road = any($1)`, []string{a, b}) })
	read := func(fams []string, at time.Time) map[string]roads.Motorway {
		t.Helper()
		ms, _, _, err := st.Motorways(bounded(t), roads.CatalogueQuery{Limit: 500, SummaryFresh: 30 * time.Minute}, fams, at)
		if err != nil {
			t.Fatal(err)
		}
		out := map[string]roads.Motorway{}
		for _, m := range ms {
			out[m.Road] = m
		}
		return out
	}
	got := read(fams, time.Now())
	if c := got[a].Counts; c == nil || *c != (roads.SituationCounts{Closures: 12, Jams: 1, Warnings: 0, Roadworks: 79}) || got[a].WorstDelayS == nil || *got[a].WorstDelayS != 1080 {
		t.Errorf("%s: %+v %v", a, c, got[a].WorstDelayS)
	}
	if c := got[b].Counts; c == nil || *c != (roads.SituationCounts{Closures: 3, Jams: 0, Warnings: 2, Roadworks: 5}) || got[b].WorstDelayS != nil {
		t.Errorf("%s: %+v %v", b, c, got[b].WorstDelayS)
	}
	// One road asked for is counted the same.
	one, _, _, err := st.Motorways(ctx(), roads.CatalogueQuery{Road: a, Limit: 1, SummaryFresh: 30 * time.Minute}, fams, time.Now())
	if err != nil || len(one) != 1 || one[0].Counts == nil || one[0].Counts.Closures != 12 {
		t.Errorf("one road: %+v %v", one, err)
	}
	// A summary older than its freshness, one read in the future of the
	// instant, or one the key may not read counts nothing.
	without := slices.DeleteFunc(slices.Clone(fams), func(f string) bool { return f == "autobahn" })
	for name, m := range map[string]map[string]roads.Motorway{
		"stale":       read(fams, time.Now().Add(31*time.Minute)),
		"future":      read(fams, time.Now().Add(-time.Hour)),
		"no autobahn": read(without, time.Now()),
	} {
		if m[a].Counts != nil || m[a].WorstDelayS != nil {
			t.Errorf("%s: %+v %v", name, m[a].Counts, m[a].WorstDelayS)
		}
	}
	// No freshness counts nothing.
	if ms, _, _, err := st.Motorways(ctx(), roads.CatalogueQuery{Road: a, Limit: 1}, fams, time.Now()); err != nil || len(ms) != 1 || ms[0].Counts != nil {
		t.Errorf("no freshness: %+v %v", ms, err)
	}
	// A summary crediting a family the key may not read counts nothing.
	change(t, `update motorway_summary set sources = '{autobahn,no-such-family}' where road = $1`, a)
	if m := read(fams, time.Now()); m[a].Counts != nil || m[b].Counts == nil {
		t.Errorf("an unread source: %+v %+v", m[a].Counts, m[b].Counts)
	}
}
