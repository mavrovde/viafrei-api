package store

import (
	"context"
	"testing"
	"time"

	"github.com/mavrovde/viafrei-api/internal/domain/access"
	"github.com/mavrovde/viafrei-api/internal/domain/provenance"
	"github.com/mavrovde/viafrei-api/internal/domain/roads"
	"github.com/mavrovde/viafrei-api/internal/domain/transit"
)

// keptStore is a store with its keepers and a fixed clock.
func keptStore(clock time.Time) *Store {
	return (&Store{nowFn: func() time.Time { return clock }}).WithKeeper(time.Minute, 5*time.Minute, time.Hour, 8*time.Second, 2)
}

// #402: the motorway catalogue every Land page reads is answered from one
// kept read per audience, list and family set, as of its read; the first
// question reads live and registers the key; one road's catalogue (its
// junctions) is never kept.
func TestTheMotorwayCatalogueIsAnsweredFromItsKeptRead(t *testing.T) {
	clock := time.Date(2026, 12, 5, 10, 0, 0, 0, time.UTC)
	s := keptStore(clock)
	var asked []roads.CatalogueQuery
	var readFor []access.Audience
	read := func(ctx context.Context, q roads.CatalogueQuery, _ []string, _ time.Time) (motorwayList, error) {
		asked, readFor = append(asked, q), append(readFor, access.AudienceOf(ctx))
		return motorwayList{ms: []roads.Motorway{{Road: "A1"}}, counted: []string{"f1"}}, nil
	}
	ctx := access.WithAudience(context.Background(), access.AudienceOwn)
	q := roads.CatalogueQuery{Limit: 200, SummaryFresh: 30 * time.Minute}
	if _, ok := s.keptMotorways(ctx, q, []string{"b", "a"}, read); ok {
		t.Fatal("the first question answered from a read nobody made")
	}
	s.motorwaysKept.step(ctx, 10*time.Second)
	r, ok := s.keptMotorways(ctx, q, []string{"a", "b"}, read)
	if !ok || len(r.v.ms) != 1 || r.v.counted[0] != "f1" || !r.at.Equal(clock) || len(asked) != 1 || asked[0] != q || readFor[0] != access.AudienceOwn {
		t.Fatalf("kept: %+v %t, asked %v for %v", r, ok, asked, readFor)
	}
	if _, ok := s.keptMotorways(context.Background(), q, []string{"a", "b"}, read); ok {
		t.Fatal("an own key's kept catalogue answered a public question")
	}
	if _, ok := s.keptMotorways(ctx, q, []string{"a"}, read); ok {
		t.Fatal("families {a} were answered from the kept read of {a,b}")
	}
	for _, other := range []roads.CatalogueQuery{{Limit: 100, SummaryFresh: q.SummaryFresh}, {State: "09", Limit: 200, SummaryFresh: q.SummaryFresh},
		{Limit: 200, WithExits: true, SummaryFresh: q.SummaryFresh}, {Limit: 200}} {
		if _, ok := s.keptMotorways(ctx, other, []string{"a", "b"}, read); ok {
			t.Fatalf("%+v was answered from the kept read of %+v", other, q)
		}
	}
	one := roads.CatalogueQuery{Road: "A1", Limit: 1}
	s.keptMotorways(ctx, one, nil, read)
	s.motorwaysKept.step(ctx, 10*time.Second)
	if _, ok := s.keptMotorways(ctx, one, nil, read); ok {
		t.Fatal("one road's catalogue was kept")
	}
}

// #402: the catalogue's lamps are answered from one kept read per audience,
// road set and family set, as of its read.
func TestTheCatalogueLampsAreAnsweredFromTheirKeptRead(t *testing.T) {
	clock := time.Date(2026, 12, 5, 10, 0, 0, 0, time.UTC)
	s := keptStore(clock)
	reads := 0
	var gotRefs []string
	read := func(ctx context.Context, refs []string, _ roads.Families, _ time.Time) (map[string]roads.Page, error) {
		reads++
		gotRefs = refs
		if access.AudienceOf(ctx) != access.AudienceOwn {
			t.Errorf("read for %s", access.AudienceOf(ctx))
		}
		return map[string]roads.Page{"A1": {States: []string{"05"}}}, nil
	}
	ctx := access.WithAudience(context.Background(), access.AudienceOwn)
	fams := roads.Families{Roads: []string{"r2", "r1"}, Weather: []string{"w"}}
	if _, ok := s.keptLamps(ctx, []string{"A2", "A1"}, fams, read); ok {
		t.Fatal("the first question answered from a read nobody made")
	}
	s.lampsKept.step(ctx, 10*time.Second)
	r, ok := s.keptLamps(ctx, []string{"A1", "A2"}, roads.Families{Roads: []string{"r1", "r2"}, Weather: []string{"w"}}, read)
	if !ok || reads != 1 || len(gotRefs) != 2 || r.v["A1"].States[0] != "05" || !r.at.Equal(clock) {
		t.Fatalf("kept: %+v %t, reads %d of %v", r, ok, reads, gotRefs)
	}
	for name, c := range map[string]struct {
		ctx  context.Context
		refs []string
		fams roads.Families
	}{
		"public":     {context.Background(), []string{"A1", "A2"}, fams},
		"roads":      {ctx, []string{"A1"}, fams},
		"weather":    {ctx, []string{"A1", "A2"}, roads.Families{Roads: fams.Roads}},
		"plans":      {ctx, []string{"A1", "A2"}, roads.Families{Roads: fams.Roads, Weather: fams.Weather, MotorwayPlans: []string{"p"}}},
		"road famil": {ctx, []string{"A1", "A2"}, roads.Families{Roads: []string{"r1"}, Weather: fams.Weather}},
	} {
		if _, ok := s.keptLamps(c.ctx, c.refs, c.fams, read); ok {
			t.Errorf("%s: answered from another key's kept lamps", name)
		}
	}
}

// #402: every Land's service alerts are answered from one kept read per
// audience and family set, without the rows whose end has passed since.
func TestTheServiceAlertsAreAnsweredFromTheirKeptRead(t *testing.T) {
	clock := time.Date(2026, 12, 5, 10, 0, 0, 0, time.UTC)
	s := keptStore(clock)
	soon, later := clock.Add(time.Minute), clock.Add(time.Hour)
	reads := 0
	read := func(ctx context.Context, _ time.Time) ([]transit.StateAlertRow, error) {
		reads++
		return []transit.StateAlertRow{{ID: "a", Until: &soon, Lands: []string{"09"}}, {ID: "b", Until: &later, Lands: []string{"05"}}, {ID: "c", Lands: []string{"09"}}}, nil
	}
	ctx := access.WithAudience(context.Background(), access.AudienceOwn)
	if _, ok := s.keptStateAlerts(ctx, []string{"b", "a"}, read); ok {
		t.Fatal("the first question answered from a read nobody made")
	}
	s.alertsKept.step(ctx, 10*time.Second)
	r, ok := s.keptStateAlerts(ctx, []string{"a", "b"}, read)
	if !ok || reads != 1 || len(r.v) != 3 || !r.at.Equal(clock) {
		t.Fatalf("kept: %+v %t, reads %d", r, ok, reads)
	}
	if _, ok := s.keptStateAlerts(context.Background(), []string{"a", "b"}, read); ok {
		t.Fatal("an own key's kept alerts answered a public question")
	}
	if _, ok := s.keptStateAlerts(ctx, []string{"a"}, read); ok {
		t.Fatal("families {a} were answered from the kept read of {a,b}")
	}
	if got := alertsInForce(r.v, soon); len(got) != 2 || got[0].ID != "b" || got[1].ID != "c" {
		t.Fatalf("in force at %v: %+v", soon, got)
	}
	if got := alertsInForce(r.v, clock); len(got) != 3 {
		t.Fatalf("in force at the read: %+v", got)
	}
	// Each Land's messages are picked from the rows of every Land.
	if got := transit.StateAlertsOf(alertsInForce(r.v, clock), "05"); len(got) != 1 {
		t.Fatalf("Land 05: %+v", got)
	}
}

// #402: the provenance of a marked answer (provenance.WithKept) is answered
// from one kept read per audience, language and family set; an unmarked
// read is never kept nor registered.
func TestAMarkedProvenanceReadIsAnsweredFromItsKeptRead(t *testing.T) {
	clock := time.Date(2026, 12, 5, 10, 0, 0, 0, time.UTC)
	s := keptStore(clock)
	reads := 0
	read := func(ctx context.Context, fams []string, lang string) ([]provenance.Family, error) {
		reads++
		if access.AudienceOf(ctx) != access.AudienceOwn || lang != "de" {
			t.Errorf("read for %s in %s", access.AudienceOf(ctx), lang)
		}
		return []provenance.Family{{Source: access.Source{Family: fams[0]}}}, nil
	}
	own := access.WithAudience(context.Background(), access.AudienceOwn)
	if _, ok := s.keptProvenance(own, []string{"a"}, "de", read); ok {
		t.Fatal("an unmarked read was answered from a kept read")
	}
	s.provKept.step(own, 10*time.Second)
	if reads != 0 {
		t.Fatalf("an unmarked read was registered: %d reads", reads)
	}
	marked := provenance.WithKept(own)
	if _, ok := s.keptProvenance(marked, []string{"b", "a"}, "de", read); ok {
		t.Fatal("the first question answered from a read nobody made")
	}
	s.provKept.step(own, 10*time.Second)
	got, ok := s.keptProvenance(marked, []string{"a", "b"}, "de", read)
	if !ok || reads != 1 || len(got) != 1 {
		t.Fatalf("kept: %+v %t, reads %d", got, ok, reads)
	}
	// The answer carrying it is as of its read, never newer.
	if at := provenance.KeptReadAt(marked); !at.Equal(clock) {
		t.Fatalf("the kept read's instant noted %v, want %v", at, clock)
	}
	if _, ok := s.keptProvenance(marked, []string{"a"}, "de", read); ok {
		t.Fatal("families {a} were answered from the kept read of {a,b}")
	}
	got[0].Labels = true
	if again, _ := s.keptProvenance(marked, []string{"a", "b"}, "de", read); again[0].Labels {
		t.Fatal("a caller's change reached the kept read")
	}
	for name, ctx := range map[string]context.Context{"public": provenance.WithKept(context.Background()), "unmarked": own} {
		if _, ok := s.keptProvenance(ctx, []string{"a", "b"}, "de", read); ok {
			t.Errorf("%s: answered from the own marked kept read", name)
		}
	}
	if _, ok := s.keptProvenance(marked, []string{"a", "b"}, "en", read); ok {
		t.Error("another language answered from the kept read")
	}
}

// Without WithKeeper nothing is kept: every question reads live.
func TestNoKeptCatalogueWithoutTheKeeper(t *testing.T) {
	s := &Store{nowFn: time.Now}
	if _, ok := s.keptMotorways(context.Background(), roads.CatalogueQuery{Limit: 200}, nil, nil); ok {
		t.Fatal("motorways")
	}
	if _, ok := s.keptLamps(context.Background(), nil, roads.Families{}, nil); ok {
		t.Fatal("lamps")
	}
	if _, ok := s.keptStateAlerts(context.Background(), nil, nil); ok {
		t.Fatal("alerts")
	}
	if _, ok := s.keptProvenance(provenance.WithKept(context.Background()), nil, "de", nil); ok {
		t.Fatal("provenance")
	}
}

// #402: a Land's alerts from the kept read are those still in force at the
// question, not at the read: an alert that ended since is not answered.
func TestKeptServiceAlertsAnswerOnlyThoseStillInForce(t *testing.T) {
	clock := time.Date(2026, 12, 5, 10, 0, 0, 0, time.UTC)
	s := keptStore(clock)
	soon := clock.Add(time.Minute)
	read := func(context.Context, time.Time) ([]transit.StateAlertRow, error) {
		return []transit.StateAlertRow{{ID: "a", Until: &soon, Lands: []string{"09"}}, {ID: "c", Lands: []string{"09"}}}, nil
	}
	ctx := access.WithAudience(context.Background(), access.AudienceOwn)
	fams := []string{"a"}
	s.keptStateAlerts(ctx, fams, read)
	s.alertsKept.step(ctx, 10*time.Second)
	rows, at, err := s.StateAlerts(ctx, "09", fams, soon)
	if err != nil || !at.Equal(clock) || len(rows) != 1 || rows[0].ID != "c" {
		t.Fatalf("at %v: %+v (read at %v, %v)", soon, rows, at, err)
	}
}

// keptNewReads registers one key in each of the kept reads #402 added.
func keptNewReads(s *Store, ctx context.Context) {
	s.keptStateAlerts(ctx, []string{"a"}, func(context.Context, time.Time) ([]transit.StateAlertRow, error) { return nil, nil })
	s.keptProvenance(provenance.WithKept(ctx), []string{"a"}, "de", func(context.Context, []string, string) ([]provenance.Family, error) { return nil, nil })
	s.keptMotorways(ctx, roads.CatalogueQuery{}, []string{"a"}, func(context.Context, roads.CatalogueQuery, []string, time.Time) (motorwayList, error) {
		return motorwayList{}, nil
	})
	s.keptLamps(ctx, []string{"A1"}, roads.Families{}, func(context.Context, []string, roads.Families, time.Time) (map[string]roads.Page, error) {
		return nil, nil
	})
}

// keptNewHeld names the kept reads #402 added that hold no read.
func keptNewHeld(s *Store, ctx context.Context) []string {
	var cold []string
	if _, ok := s.keptStateAlerts(ctx, []string{"a"}, nil); !ok {
		cold = append(cold, "state_alerts")
	}
	if _, ok := s.keptProvenance(provenance.WithKept(ctx), []string{"a"}, "de", nil); !ok {
		cold = append(cold, "provenance")
	}
	if _, ok := s.keptMotorways(ctx, roads.CatalogueQuery{}, []string{"a"}, nil); !ok {
		cold = append(cold, "motorways")
	}
	if _, ok := s.keptLamps(ctx, []string{"A1"}, roads.Families{}, nil); !ok {
		cold = append(cold, "road_lamps")
	}
	return cold
}

// #402: the start lap warms every kept read it added, and the keeper keeps
// each of them.
func TestTheStartLapWarmsAndTheKeeperKeepsTheNewKeptReads(t *testing.T) {
	ctx := access.WithAudience(context.Background(), access.AudienceOwn)
	warmed := keptStore(time.Date(2026, 12, 5, 10, 0, 0, 0, time.UTC))
	keptNewReads(warmed, ctx)
	if cold := warmed.WarmKept(ctx); len(cold) != 0 {
		t.Fatalf("cold after the lap: %v", cold)
	}
	if cold := keptNewHeld(warmed, ctx); len(cold) != 0 {
		t.Fatalf("not warmed by the lap: %v", cold)
	}
	kept := keptStore(time.Date(2026, 12, 5, 10, 0, 0, 0, time.UTC))
	keptNewReads(kept, ctx)
	kctx, cancel := context.WithCancel(ctx)
	done := make(chan struct{})
	go func() { kept.Keep(kctx, 5*time.Millisecond); close(done) }()
	deadline := time.Now().Add(5 * time.Second)
	cold := keptNewHeld(kept, ctx)
	for len(cold) > 0 && time.Now().Before(deadline) {
		time.Sleep(5 * time.Millisecond)
		cold = keptNewHeld(kept, ctx)
	}
	cancel()
	<-done
	if len(cold) != 0 {
		t.Fatalf("not kept by the keeper: %v", cold)
	}
}
