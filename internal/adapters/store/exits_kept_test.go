package store

import (
	"context"
	"testing"
	"time"

	"github.com/mavrovde/viafrei-api/internal/domain/access"
	"github.com/mavrovde/viafrei-api/internal/domain/catalogue"
)

// #357: the exit catalogue is answered from one kept read per audience and
// family list, every page of it, as of its read; the first question reads
// live and registers the key.
func TestTheExitCatalogueIsAnsweredFromItsKeptRead(t *testing.T) {
	berlin, _ := time.LoadLocation("Europe/Berlin")
	clock := time.Date(2026, 12, 4, 10, 0, 0, 0, berlin)
	s := (&Store{nowFn: func() time.Time { return clock }}).WithKeeper(time.Minute, 5*time.Minute, time.Hour, 8*time.Second, 2)
	reads := 0
	var readFor []access.Audience
	read := func(ctx context.Context, _ time.Time) ([]catalogue.ExitRow, error) {
		reads++
		readFor = append(readFor, access.AudienceOf(ctx))
		return []catalogue.ExitRow{{Road: "A1"}}, nil
	}
	ctx := access.WithAudience(context.Background(), access.AudienceOwn)
	if _, _, ok := s.keptExits(ctx, []string{"b", "a"}, clock, read); ok {
		t.Fatal("the first question answered from a read nobody made")
	}
	s.exitsKept.step(ctx, 10*time.Second)
	rows, at, ok := s.keptExits(ctx, []string{"a", "b"}, clock, read)
	if !ok || len(rows) != 1 || !at.Equal(clock) || reads != 1 || readFor[0] != access.AudienceOwn {
		t.Fatalf("kept: %v %v %t, reads %d for %v", rows, at, ok, reads, readFor)
	}
	if _, _, ok := s.keptExits(context.Background(), []string{"a", "b"}, clock, read); ok {
		t.Fatal("an own key's kept rows answered a public question")
	}
}

// An exit is listed for catalogue.ExitListWindow after the sweep that saw
// it: a kept read is answered without its rows the clock has taken off since,
// and names the earliest Until left as its change.
func TestAKeptExitReadIsCutAtNow(t *testing.T) {
	clock := time.Date(2026, 12, 4, 23, 59, 0, 0, time.UTC)
	s := (&Store{nowFn: func() time.Time { return clock }}).WithKeeper(time.Minute, 5*time.Minute, time.Hour, 8*time.Second, 2)
	soon, later := clock.Add(time.Minute), clock.Add(time.Hour)
	read := func(context.Context, time.Time) ([]catalogue.ExitRow, error) {
		return []catalogue.ExitRow{{Road: "A1", No: "1", Name: "Eins", Until: &soon}, {Road: "A1", No: "2", Name: "Zwei", Until: &later}}, nil
	}
	ctx := context.Background()
	s.keptExits(ctx, nil, clock, read)
	s.exitsKept.step(ctx, 10*time.Second)
	rows, _, ok := s.keptExits(ctx, nil, soon, read)
	if !ok {
		t.Fatal("a kept read younger than staleFor was not answered")
	}
	if p := catalogueExitsPage(rows, catalogue.Query{Kind: catalogue.Exits, Limit: 10}, soon); p.Total != 1 || p.Items[0].Slug != "a1/exit-2-zwei" || !p.ChangesAt.Equal(later) {
		t.Fatalf("cut at %v: %+v", soon, p)
	}
}

// Every page of the kept rows is cut as a live read's is, and names the
// earliest Until as its change.
func TestAKeptExitPageIsCutAsALiveOne(t *testing.T) {
	at := time.Date(2026, 12, 4, 10, 0, 0, 0, time.UTC)
	until := at.Add(catalogue.ExitListWindow)
	rows := []catalogue.ExitRow{
		{Road: "A1", No: "1", Name: "Eins", Families: []string{"f1"}, Until: &until},
		{Road: "A1", No: "2", Name: "Zwei", Families: []string{"f2"}},
	}
	p := catalogueExitsPage(rows, catalogue.Query{Kind: catalogue.Exits, Limit: 1, Offset: 1}, at)
	if p.Total != 2 || len(p.Items) != 1 || !p.ChangesAt.Equal(until) {
		t.Fatalf("page: total %d items %d changes %v", p.Total, len(p.Items), p.ChangesAt)
	}
}
