package store

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"testing"
	"time"

	"github.com/mavrovde/viafrei-api/internal/domain/access"
	"github.com/mavrovde/viafrei-api/internal/domain/energy"
	"github.com/mavrovde/viafrei-api/internal/domain/provenance"
	"github.com/mavrovde/viafrei-api/internal/domain/roads"
)

// motorwayKeeperAt is the keeper's clock in the motorway keeper's tests.
var motorwayKeeperAt = time.Date(2026, 12, 8, 10, 24, 0, 0, time.UTC)

// motorwayKeeper is a store whose keepers read at motorwayKeeperAt, the
// motorway's page every five minutes and answered for ten.
func motorwayKeeper() *Store {
	return (&Store{nowFn: func() time.Time { return motorwayKeeperAt }}).
		WithKeeper(time.Minute, 5*time.Minute, time.Hour, 8*time.Second, 2).
		WithMotorwayKeeper(5*time.Minute, 10*time.Minute)
}

// The motorway keeper reads at its own cadence and answers through its own
// stale bound, never shorter than its cadence, and shares the other
// keepers' slots, idle and timeout; without a keeper, or with no cadence,
// there is none.
func TestTheMotorwayKeeperKeepsItsOwnCadence(t *testing.T) {
	s := motorwayKeeper()
	set := s.motorwayKept.set
	if set.refreshAt != 5*time.Minute || set.staleFor != 10*time.Minute || set.idle != time.Hour || set.timeout != 8*time.Second || set.slots != s.nowKept.set.slots {
		t.Fatalf("motorway keeper settings %+v", set)
	}
	if short := (&Store{}).WithKeeper(time.Minute, 5*time.Minute, time.Hour, 8*time.Second, 2).WithMotorwayKeeper(5*time.Minute, time.Minute); short.motorwayKept.set.staleFor != 5*time.Minute {
		t.Errorf("stale bound %v, want at least the cadence", short.motorwayKept.set.staleFor)
	}
	if none := (&Store{}).WithMotorwayKeeper(5*time.Minute, 10*time.Minute); none.motorwayKept != nil {
		t.Error("a motorway keeper without the keepers")
	}
	if none := (&Store{}).WithKeeper(0, 0, 0, 0, 2).WithMotorwayKeeper(5*time.Minute, 10*time.Minute); none.motorwayKept != nil {
		t.Error("a motorway keeper with the keepers off")
	}
	if none := (&Store{}).WithKeeper(time.Minute, 5*time.Minute, time.Hour, 8*time.Second, 2).WithMotorwayKeeper(0, 10*time.Minute); none.motorwayKept != nil {
		t.Error("a motorway keeper with no cadence")
	}
}

// Without the motorway keeper a read of a motorway's page is read live, at
// the request's instant, and answers no read instant.
func TestAMotorwayReadWithoutAKeeperIsReadLive(t *testing.T) {
	s := (&Store{nowFn: time.Now}).WithKeeper(time.Minute, 5*time.Minute, time.Hour, 8*time.Second, 2)
	at := time.Date(2026, 12, 8, 10, 25, 0, 0, time.UTC)
	var gotAt []time.Time
	v, readAt, err := motorwayKeptRead(context.Background(), s, "motorway_places", []string{"A8"}, at, func(_ context.Context, at time.Time) ([]string, error) {
		gotAt = append(gotAt, at)
		return []string{"live"}, nil
	}, slices.Clone[[]string])
	if err != nil || !slices.Equal(v, []string{"live"}) || !readAt.IsZero() || !slices.Equal(gotAt, []time.Time{at}) {
		t.Fatalf("value %v read at %v err %v, reads %v", v, readAt, err, gotAt)
	}
}

// A road's first question, read live, answers the failure of its read.
func TestAMotorwaysFirstReadThatFailsIsAnError(t *testing.T) {
	failed := errors.New("no storage")
	if v, _, err := motorwayKeptRead(context.Background(), motorwayKeeper(), "motorway_places", []string{"A8"}, motorwayKeeperAt, func(context.Context, time.Time) ([]string, error) {
		return nil, failed
	}, slices.Clone[[]string]); !errors.Is(err, failed) || v != nil {
		t.Errorf("answered %v, %v", v, err)
	}
}

// A road is kept from its first question on: that question reads live and
// registers the road; the keeper reads it at its own instant for the
// audience that asked, and from then on it is answered from that read, as
// of it (the instant is answered and noted on the request), as the caller's
// own copy, and for no other audience, read or input. Every five minutes it
// is read again, not every minute.
func TestAMotorwayReadIsKeptOffTheRequestPath(t *testing.T) {
	s := motorwayKeeper()
	asked := motorwayKeeperAt.Add(time.Minute)
	own := access.WithAudience(context.Background(), access.AudienceOwn)
	type call struct {
		aud access.Audience
		at  time.Time
	}
	var calls []call
	read := func(ctx context.Context, at time.Time) ([]string, error) {
		calls = append(calls, call{access.AudienceOf(ctx), at})
		return []string{"row"}, nil
	}
	ask := func(ctx context.Context, name string, inputs ...string) ([]string, time.Time) {
		v, readAt, err := motorwayKeptRead(ctx, s, name, inputs, asked, read, slices.Clone[[]string])
		if err != nil {
			t.Fatal(err)
		}
		return v, readAt
	}
	if _, readAt := ask(own, "motorway_places", "A8", "roads=a"); !slices.Equal(calls, []call{{access.AudienceOwn, asked}}) || !readAt.IsZero() {
		t.Fatalf("first question read %v (read instant %v), want one live read at the request's instant", calls, readAt)
	}
	s.motorwayKept.step(context.Background(), 10*time.Second)
	if !slices.Equal(calls[1:], []call{{access.AudienceOwn, motorwayKeeperAt}}) {
		t.Fatalf("keeper read %v, want one read for the own audience at the keeper's instant", calls[1:])
	}
	ctx := provenance.WithKept(own)
	v, readAt := ask(ctx, "motorway_places", "A8", "roads=a")
	if len(calls) != 2 || !slices.Equal(v, []string{"row"}) || !readAt.Equal(motorwayKeeperAt) {
		t.Fatalf("kept question read %v, answered %v as of %v", calls[2:], v, readAt)
	}
	if got := provenance.KeptReadAt(ctx); !got.Equal(motorwayKeeperAt) {
		t.Fatalf("noted read instant %v, want the kept read's %v", got, motorwayKeeperAt)
	}
	v[0] = "written"
	if again, _ := ask(own, "motorway_places", "A8", "roads=a"); again[0] != "row" {
		t.Fatal("a caller wrote into the kept value")
	}
	for name, other := range map[string]func(){
		"a public request": func() { ask(context.Background(), "motorway_places", "A8", "roads=a") },
		"another read":     func() { ask(own, "motorway_crossings", "A8", "roads=a") },
		"another road":     func() { ask(own, "motorway_places", "A9", "roads=a") },
		"other families":   func() { ask(own, "motorway_places", "A8", "roads=b") },
	} {
		n := len(calls)
		other()
		if len(calls) != n+1 || calls[n].at != asked {
			t.Errorf("%s shares the kept read: reads %v", name, calls[n:])
		}
	}
	// A minute on, the keepers' own cadence, the road is not read again;
	// five minutes on it is.
	defer func() { motorwayKeeperAt = time.Date(2026, 12, 8, 10, 24, 0, 0, time.UTC) }()
	first := motorwayKeeperAt
	s.motorwayKept.mu.Lock()
	held := s.motorwayKept.entries[string(access.AudienceOwn)+"|motorway_places|A8|roads=a"]
	s.motorwayKept.mu.Unlock()
	if held == nil || !held.has {
		t.Fatal("the asked road is not held")
	}
	motorwayKeeperAt = first.Add(time.Minute)
	s.motorwayKept.step(context.Background(), 10*time.Second)
	if !held.at.Equal(first) {
		t.Errorf("the road was read again a minute after its read (held as of %v)", held.at)
	}
	motorwayKeeperAt = first.Add(5 * time.Minute)
	s.motorwayKept.step(context.Background(), 10*time.Second)
	if !held.at.Equal(motorwayKeeperAt) {
		t.Errorf("the road was not read again five minutes after its read (held as of %v)", held.at)
	}
}

// Only the question of a motorway's page is kept: a registered road, whole,
// every situation in force, from the first one; any other is read on its
// request.
func TestOnlyAMotorwaysPageQuestionIsKept(t *testing.T) {
	page := roads.CorridorQuery{Road: "A8", Direction: roads.DirectionBoth, Limit: 20}
	if !onePageQuestion(page) {
		t.Fatal("the page's question is not kept")
	}
	at := time.Date(2026, 12, 8, 0, 0, 0, 0, time.UTC)
	for name, change := range map[string]func(*roads.CorridorQuery){
		"an unregistered road": func(q *roads.CorridorQuery) { q.Unregistered = true },
		"a stretch":            func(q *roads.CorridorQuery) { q.Stretch = &roads.StretchQuery{} },
		"a later page":         func(q *roads.CorridorQuery) { q.Offset = 20 },
		"some kinds":           func(q *roads.CorridorQuery) { q.Kinds = []roads.Kind{roads.KindJam} },
		"a severity":           func(q *roads.CorridorQuery) { q.MinSeverity = "high" },
		"a window from":        func(q *roads.CorridorQuery) { q.From = at },
		"a window until":       func(q *roads.CorridorQuery) { q.Until = at },
		"a horizon":            func(q *roads.CorridorQuery) { q.Horizon = time.Hour },
		"the days ahead":       func(q *roads.CorridorQuery) { q.Ahead = true },
		"listed kinds":         func(q *roads.CorridorQuery) { q.Listed = []roads.Kind{} },
	} {
		q := page
		change(&q)
		if onePageQuestion(q) {
			t.Errorf("%s is kept", name)
		}
	}
}

// A kept page, a kept read of the towns along a road and of its crossings
// are handed out as the caller's own lists: the lamps an answer sets on a
// road of a town or a crossing never reach the kept read.
func TestKeptMotorwayReadsAreCopied(t *testing.T) {
	p := roads.Page{Items: []roads.Situation{{ID: "a"}}, Counts: map[string]int{"jam": 1}, States: []string{"08"}}
	c := clonePage(p)
	c.Items[0].ID, c.Counts["jam"], c.States[0] = "b", 2, "09"
	if p.Items[0].ID != "a" || p.Counts["jam"] != 1 || p.States[0] != "08" {
		t.Errorf("the page was written through its copy: %+v", p)
	}
	along := roads.AlongRead{Places: []roads.AlongPlace{{Roads: []roads.NeighbourRoad{{Road: "A8"}}}}}
	ac := cloneAlong(along)
	lamp := roads.Lamp("red")
	ac.Places[0].Roads[0].Lamp = &lamp
	if along.Places[0].Roads[0].Lamp != nil {
		t.Error("a town's road was written through its copy")
	}
	cross := roads.CrossingsRead{Crossings: []roads.Crossing{{Roads: []roads.CrossingRoad{{Road: "A8"}}}}}
	cc := cloneCrossings(cross)
	cc.Crossings[0].Roads[0].Lamp = &lamp
	if cross.Crossings[0].Roads[0].Lamp != nil {
		t.Error("a crossing's road was written through its copy")
	}
}

// The charging along a motorway is kept under its register's content; a
// register that cannot be encoded (an answers-until past the year 9999,
// beyond what time.Time encodes) gives no key, and the read fails with that
// encoding error itself, before any kept or live read.
func TestAChargingRegisterWithNoKeyFailsTheCorridorRead(t *testing.T) {
	never := time.Date(10000, 1, 1, 0, 0, 0, 0, time.UTC)
	reg := energy.SourceRegister{Sites: []energy.SiteSource{{Key: "op", AnswersUntil: &never}}}
	recs, exits, err := motorwayKeeper().ChargingCorridor(context.Background(), "A8", 1000, 250, reg, motorwayKeeperAt)
	var enc *json.MarshalerError
	if !errors.As(err, &enc) || recs != nil || exits != nil {
		t.Fatalf("read %v %v with no key: %v, want the register's encoding error", recs, exits, err)
	}
}

// A kept motorway answer and road status are handed out as the caller's
// own lists.
func TestKeptMotorwayAnswersAreCopied(t *testing.T) {
	m := roads.MotorwayRead{Counts: []roads.MotorwayCountRow{{Kind: "a"}}, Events: []roads.MotorwayEventRow{{ID: "a"}}, Lamp: []roads.MotorwayEventRow{{ID: "a"}},
		Plans: []roads.PlanNow{{}}, JamTicks: []roads.JamTickRow{{}}, JamUsual: []roads.JamUsualRow{{}}}
	c := cloneMotorway(m)
	c.Counts[0].Kind, c.Events[0].ID, c.Lamp[0].ID = "b", "b", "b"
	if m.Counts[0].Kind != "a" || m.Events[0].ID != "a" || m.Lamp[0].ID != "a" ||
		&c.Plans[0] == &m.Plans[0] || &c.JamTicks[0] == &m.JamTicks[0] || &c.JamUsual[0] == &m.JamUsual[0] {
		t.Errorf("the motorway read was written through its copy: %+v", m)
	}
	r := roads.RoadStatusRead{Live: []roads.RoadStatusLiveRow{{ID: "a"}}, Planned: []roads.RoadStatusPlannedRow{{Family: "a"}}, Checked: map[string]time.Time{"a": {}},
		Strategies: []roads.StrategyRow{{}}, StrategiesStale: []roads.SourceCheck{{}}}
	d := cloneRoadStatus(r)
	d.Live[0].ID, d.Planned[0].Family, d.Checked["a"] = "b", "b", time.Unix(1, 0)
	if r.Live[0].ID != "a" || r.Planned[0].Family != "a" || !r.Checked["a"].IsZero() ||
		&d.Strategies[0] == &r.Strategies[0] || &d.StrategiesStale[0] == &r.StrategiesStale[0] {
		t.Errorf("the road status was written through its copy: %+v", r)
	}
}
