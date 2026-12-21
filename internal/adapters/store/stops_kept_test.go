package store

import (
	"context"
	"testing"
	"time"

	"github.com/mavrovde/viafrei-api/internal/domain/access"
	"github.com/mavrovde/viafrei-api/internal/domain/catalogue"
)

// The stop catalogue is answered from one kept read per audience and
// family list, every page of it; the first question reads live and
// registers the key; without a keeper nothing is kept.
func TestTheStopCatalogueIsAnsweredFromItsKeptRead(t *testing.T) {
	clock := time.Date(2026, 12, 21, 10, 0, 0, 0, time.UTC)
	if _, ok := (&Store{nowFn: func() time.Time { return clock }}).keptStops(context.Background(), nil, nil); ok {
		t.Fatal("a store without a keeper answered a kept read")
	}
	s := (&Store{nowFn: func() time.Time { return clock }}).WithKeeper(time.Minute, 5*time.Minute, time.Hour, 8*time.Second, 2)
	reads := 0
	var readFor []access.Audience
	read := func(ctx context.Context) ([]stopPage, error) {
		reads++
		readFor = append(readFor, access.AudienceOf(ctx))
		return []stopPage{{slug: "a-hbf/de-05315-1", families: []string{"f1"}}, {slug: "b-hbf/de-05315-2", families: []string{"f2"}}}, nil
	}
	ctx := access.WithAudience(context.Background(), access.AudienceOwn)
	if _, ok := s.keptStops(ctx, []string{"b", "a"}, read); ok {
		t.Fatal("the first question answered from a read nobody made")
	}
	s.stopsKept.step(ctx, 10*time.Second)
	all, ok := s.keptStops(ctx, []string{"a", "b"}, read)
	if !ok || len(all) != 2 || reads != 1 || readFor[0] != access.AudienceOwn {
		t.Fatalf("kept: %v %t, reads %d for %v", all, ok, reads, readFor)
	}
	if _, ok := s.keptStops(context.Background(), []string{"a", "b"}, read); ok {
		t.Fatal("an own key's kept pages answered a public question")
	}
	p := catalogueStopsPage(all, catalogue.Query{Kind: catalogue.Stops, Limit: 1, Offset: 1})
	if p.Total != 2 || len(p.Items) != 1 || p.Items[0].Slug != "b-hbf/de-05315-2" || p.HasMore || len(p.Families) != 1 || p.Families[0] != "f2" {
		t.Errorf("the second page: %+v", p)
	}
	if p := catalogueStopsPage(all, catalogue.Query{Kind: catalogue.Stops, Limit: 5, Offset: 9}); p.Total != 2 || len(p.Items) != 0 || p.Items == nil {
		t.Errorf("past the end: %+v", p)
	}
}

// The stop catalogue is kept at its own cadence (db.kept_stops_*): read
// again every refreshAt, answered until staleFor (never shorter), and not
// dropped as idle while it can answer; the other keepers keep theirs, and
// it keeps their slots and timeout. A no-op without a keeper or with 0.
func TestTheStopCatalogueIsKeptAtItsOwnCadence(t *testing.T) {
	if s := (&Store{}).WithStopsKeeper(time.Hour, 3*time.Hour, 30*time.Second); s.stopsKept != nil {
		t.Fatal("a store without a keeper keeps the stop catalogue")
	}
	s := (&Store{nowFn: time.Now}).WithKeeper(time.Minute, 5*time.Minute, 10*time.Minute, 8*time.Second, 2)
	before := s.stopsKept
	if s.WithStopsKeeper(0, time.Hour, time.Minute); s.stopsKept != before {
		t.Fatal("a cadence of 0 replaced the stop keeper")
	}
	for _, c := range []struct{ refresh, stale, timeout, wantStale, wantTimeout time.Duration }{
		{time.Hour, 3 * time.Hour, 30 * time.Second, 3 * time.Hour, 30 * time.Second},
		{time.Hour, 30 * time.Minute, 0, time.Hour, 8 * time.Second},
	} {
		set := s.WithStopsKeeper(c.refresh, c.stale, c.timeout).stopsKept.set
		if s.stopsKept.name != "catalogue_stops" || set.refreshAt != c.refresh || set.staleFor != c.wantStale || set.idle != c.wantStale ||
			set.timeout != c.wantTimeout || set.slots != before.set.slots {
			t.Errorf("%v %v: %+v", c.refresh, c.stale, set)
		}
	}
	if set := s.exitsKept.set; set.refreshAt != time.Minute || set.staleFor != 5*time.Minute || set.idle != 10*time.Minute || set.timeout != 8*time.Second {
		t.Errorf("another keeper's cadence moved: %+v", set)
	}
}
