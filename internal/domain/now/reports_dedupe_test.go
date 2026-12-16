package now

import (
	"fmt"
	"math/rand/v2"
	"reflect"
	"slices"
	"testing"
	"time"
)

// topReportsScan is TopReports as it was before the events were bucketed by
// road and band: each event compared with every kept event, in kept order.
// It is the reference the bucketed read must equal, row for row.
func topReportsScan(rows []ReportRow) []Event {
	events := make([]Event, len(rows))
	for i, r := range rows {
		events[i] = EventOf(r)
	}
	slices.SortStableFunc(events, compareEvents)
	var kept []Event
	for _, e := range events {
		i := slices.IndexFunc(kept, func(k Event) bool { return sameEvent(k, e) })
		if i < 0 {
			kept = append(kept, e)
			continue
		}
		k := kept[i]
		winner, loser := k, e
		if precedenceOf(e.Source) < precedenceOf(k.Source) {
			winner, loser = e, k
		}
		also := append(append(append([]string{}, k.Also...), e.Also...), loser.Source)
		also = slices.DeleteFunc(also, func(s string) bool { return s == winner.Source })
		slices.Sort(also)
		winner.Also = slices.Compact(also)
		kept[i] = winner
	}
	perRoad := map[string]int{}
	out := []Event{}
	for _, e := range kept {
		if e.Road != nil {
			perRoad[*e.Road]++
			if perRoad[*e.Road] > ReportsPerRoad {
				continue
			}
		}
		if out = append(out, e); len(out) == ReportCount {
			break
		}
	}
	return out
}

// dupeRows are n reports crowded onto a few roads, kinds, starts, words and
// points, so that copies of one event, near misses and roads without a name
// all occur: the cases the buckets must keep apart and join as the scan did.
func dupeRows(r *rand.Rand, n int) []ReportRow {
	base := time.Date(2026, 12, 16, 12, 0, 0, 0, time.UTC)
	sources := []string{"autobahn", "nms_events", "roadworks_bast", "ald_14d", "bab_messages"}
	kinds := []string{"roadworks", "closure", "accident", "jam", "warning"}
	words := []string{"Sperrung", "Baustelle", "Stau", "Unfall", " Sperrung "}
	out := make([]ReportRow, n)
	for i := range out {
		row := ReportRow{Origin: "road_event", Source: sources[r.IntN(len(sources))], SourceID: "s", SourceKey: fmt.Sprint(i), LastSeen: base}
		if r.IntN(8) > 0 {
			road := fmt.Sprintf("A%d", 1+r.IntN(4))
			row.Road = &road
		}
		et := kinds[r.IntN(len(kinds))]
		row.EventType = &et
		if r.IntN(5) > 0 {
			w := words[r.IntN(len(words))]
			row.Title = &w
		}
		if r.IntN(6) > 0 {
			since := base.Add(time.Duration(r.IntN(30)) * time.Minute)
			row.Since = &since
		}
		if r.IntN(4) > 0 {
			d := r.IntN(4) * 900
			row.DelayS = &d
		}
		if r.IntN(5) > 0 {
			lat, lon := 50+float64(r.IntN(4))*0.004, 7+float64(r.IntN(4))*0.004
			row.Lat, row.Lon = &lat, &lon
		}
		out[i] = row
	}
	return out
}

func TestTopReportsEqualsTheScanOfEveryKeptEvent(t *testing.T) {
	r := rand.New(rand.NewPCG(7, 11))
	joined := 0
	for round := range 300 {
		rows := dupeRows(r, 1+r.IntN(120))
		got, want := TopReports(rows), topReportsScan(rows)
		if !reflect.DeepEqual(got, want) {
			t.Fatalf("round %d: the bucketed ranking differs from the scan\ngot  %+v\nwant %+v", round, got, want)
		}
		for _, e := range got {
			if len(e.Also) > 0 {
				joined++
			}
		}
	}
	// The rows must join copies, or the equality proves nothing of the joining.
	if joined == 0 {
		t.Fatal("no generated round joined two copies of one event")
	}
}

func TestTopReportsJoinsTheFirstKeptCopyOfItsRoadAndBand(t *testing.T) {
	at := time.Date(2026, 12, 16, 12, 0, 0, 0, time.UTC)
	row := func(source, key, road, title string) ReportRow {
		et := "closure"
		return ReportRow{Origin: "road_event", Source: source, SourceID: "s", SourceKey: key, EventType: &et, Title: &title, Road: &road, Since: &at, LastSeen: at}
	}
	// Two kept closures on A1 with different words; a third copy of the
	// first's words joins the first, never the second, and a closure of
	// the same words on A2 joins nothing.
	got := TopReports([]ReportRow{
		row("nms_events", "1", "A1", "Sperrung"), row("nms_events", "2", "A1", "Vollsperrung"),
		row("autobahn", "3", "A1", "Sperrung"), row("nms_events", "4", "A2", "Sperrung"),
	})
	if len(got) != 3 {
		t.Fatalf("got %d events, want 3: %+v", len(got), got)
	}
	var first *Event
	for i := range got {
		if got[i].What == "Sperrung" && *got[i].Road == "A1" {
			first = &got[i]
		}
	}
	if first == nil || first.Source != "autobahn" || !slices.Equal(first.Also, []string{"nms_events"}) {
		t.Fatalf("the copy did not join the first kept event of its road and band: %+v", got)
	}
	for _, e := range got {
		if *e.Road == "A2" && len(e.Also) > 0 {
			t.Fatalf("an event of another road was joined: %+v", e)
		}
	}
}
