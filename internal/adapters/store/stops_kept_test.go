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
