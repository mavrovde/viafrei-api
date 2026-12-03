//go:build integration

package store_test

import (
	"bytes"
	"context"
	"fmt"
	"log/slog"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/mavrovde/viafrei-api/internal/adapters/store"
	"github.com/mavrovde/viafrei-api/internal/domain/roads"
)

// keptLandStore is a store on the seeded database with the Land keeper on,
// its log in buf.
func keptLandStore(t *testing.T, buf *bytes.Buffer) *store.Store {
	t.Helper()
	return seeded(t).WithLogger(slog.New(slog.NewTextHandler(buf, &slog.HandlerOptions{Level: slog.LevelDebug}))).
		WithLandKeeper(time.Minute, 5*time.Minute, time.Hour, 8*time.Second)
}

// Every kept Land question answers what the same question read live at the
// kept read's instant answers (#365): the kept read runs the same statements.
func TestAKeptLandPageIsTheLivePageAtItsRead(t *testing.T) {
	var buf bytes.Buffer
	kept := keptLandStore(t, &buf)
	f := roads.Families{Roads: families(t, kept, "roads")}
	if cold := kept.WarmLands(bounded(t), []roads.Families{f}); len(cold) != 0 {
		t.Fatalf("the lap left %d Länder cold: %v", len(cold), cold)
	}
	live := seeded(t)
	listed := 0
	for n := 1; n <= 16; n++ {
		state := fmt.Sprintf("%02d", n)
		for _, q := range store.KeptLandQueries {
			q.State = state
			asked := time.Now()
			if q.Horizon > 0 {
				q.From, q.Until = asked, asked.Add(q.Horizon)
			}
			got, err := kept.SituationsNear(bounded(t), q, f, asked)
			if err != nil {
				t.Fatal(err)
			}
			if got.ReadAt.IsZero() {
				t.Fatalf("%s %+v was read live, not kept", state, q.Filter)
			}
			at := got.ReadAt
			if q.Horizon > 0 {
				q.From, q.Until = at, at.Add(q.Horizon)
			}
			want, err := live.SituationsNear(bounded(t), q, f, at)
			if err != nil {
				t.Fatal(err)
			}
			got.ReadAt = time.Time{}
			if !reflect.DeepEqual(got, want) {
				t.Errorf("%s %+v: the kept page differs from the live one\nkept %+v\nlive %+v", state, q.Filter, got, want)
			}
			listed += len(got.Items)
		}
	}
	if listed == 0 {
		t.Fatal("no kept page listed a situation: the comparison proves nothing on this seed")
	}
	if !strings.Contains(buf.String(), `msg="kept: refreshed"`) || !strings.Contains(buf.String(), `msg="kept: land read"`) {
		t.Fatalf("the lap logged no refresh: %q", buf.String())
	}
}

// A question that is not kept, and a later page, are read live.
func TestAnUnkeptLandQuestionIsReadLive(t *testing.T) {
	var buf bytes.Buffer
	kept := keptLandStore(t, &buf)
	f := roads.Families{Roads: families(t, kept, "roads")}
	kept.WarmLands(bounded(t), []roads.Families{f})
	for name, q := range map[string]roads.AreaQuery{
		"accidents":    {State: "09", Classes: []roads.Class{roads.ClassMotorway}, Filter: roads.Filter{Kinds: []roads.Kind{roads.KindAccident}, MinSeverity: roads.SeverityInfo}, Limit: 100},
		"a later page": {State: "09", Classes: []roads.Class{roads.ClassMotorway}, Filter: roads.Filter{MinSeverity: roads.SeverityInfo}, Limit: 100, Offset: 100},
	} {
		got, err := kept.SituationsNear(bounded(t), q, f, time.Now())
		if err != nil {
			t.Fatal(err)
		}
		if !got.ReadAt.IsZero() {
			t.Errorf("%s was answered from the kept read", name)
		}
	}
}

// A failed statement of the Land keeper's lap leaves its Land cold, never a
// kept read short of one of its parts (#365).
func TestEveryStatementFaultLeavesTheLandCold(t *testing.T) {
	fst, f := faulty(t)
	every := families(t, fst, "roads")
	failEnds(t, fst, f, "WarmLands", func(ctx context.Context, s *store.Store) error {
		cold := s.WithLandKeeper(time.Minute, 5*time.Minute, time.Hour, testBound).WarmLands(ctx, []roads.Families{{Roads: every}})
		if len(cold) > 0 {
			return fmt.Errorf("%d Länder cold", len(cold))
		}
		return nil
	})
}

// Every statement of one Land's kept read failing fails the read.
func TestEveryStatementFaultFailsALandRead(t *testing.T) {
	fst, f := faulty(t)
	every := families(t, fst, "roads")
	failEach(t, fst, f, "ReadLand", func(ctx context.Context, s *store.Store) error {
		return s.ReadLand(ctx, "09", roads.Families{Roads: every})
	})
}

// The first question of a family set is read live and registers every Land:
// the keeper's next steps read them all, and their questions answer from
// the kept reads (#365).
func TestTheFirstLandQuestionWarmsEveryLand(t *testing.T) {
	var buf bytes.Buffer
	kept := keptLandStore(t, &buf)
	f := roads.Families{Roads: families(t, kept, "roads")}
	q := store.KeptLandQueries[0]
	q.State = "09"
	first, err := kept.SituationsNear(bounded(t), q, f, time.Now())
	if err != nil || !first.ReadAt.IsZero() {
		t.Fatalf("the first question: kept %t, %v; want a live read", !first.ReadAt.IsZero(), err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	done := make(chan struct{})
	go func() { kept.KeepLands(ctx, 50*time.Millisecond); close(done) }()
	for n := 1; n <= 16; n++ {
		q.State = fmt.Sprintf("%02d", n)
		for {
			p, err := kept.SituationsNear(bounded(t), q, f, time.Now())
			if err != nil {
				t.Fatal(err)
			}
			if !p.ReadAt.IsZero() {
				break
			}
			if ctx.Err() != nil {
				t.Fatalf("Land %s not kept within the bound", q.State)
			}
			time.Sleep(20 * time.Millisecond)
		}
	}
	cancel()
	<-done
}
