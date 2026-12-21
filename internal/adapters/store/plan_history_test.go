package store

import (
	"context"
	"errors"
	"testing"
	"time"
)

// TestAConnectionsPlansAreCheckedOncePerInterval: the first read on a
// connection books its check a whole interval on (a fresh connection has
// no plan history), each check books the next, and 0 never checks.
func TestAConnectionsPlansAreCheckedOncePerInterval(t *testing.T) {
	at := time.Date(2026, 12, 17, 6, 0, 0, 0, time.UTC)
	p := newPlanHistory(time.Minute)
	data := map[string]any{}
	for _, c := range []struct {
		after time.Duration
		due   bool
	}{{0, false}, {time.Minute - time.Nanosecond, false}, {time.Minute, true}, {time.Minute + time.Second, false}, {2 * time.Minute, true}} {
		if got := p.due(data, at.Add(c.after)); got != c.due {
			t.Errorf("%v after the first read: due %v, want %v", c.after, got, c.due)
		}
	}
	off, none := newPlanHistory(0), map[string]any{}
	for i := range 3 {
		if off.due(none, at.Add(time.Duration(i)*time.Hour)) || len(none) != 0 {
			t.Fatal("0 checked a connection")
		}
	}
}

// TestOnlyAStatementReadWhollyOpaqueIsRenewed: a statement settles on its
// generic plan when it has parameters and reads each one opaque; one with
// a bare parameter or none, or a name no statement has, is never renewed.
func TestOnlyAStatementReadWhollyOpaqueIsRenewed(t *testing.T) {
	for sql, want := range map[string]bool{
		"select ((select $1::int)::int) + ((select $2::int)::int)": true,
		"select (select $1::float8)":                               true,
		"select $1::int + ((select $2::int)::int)":                 false,
		"select 1": false,
	} {
		if got := settlesOn(sql); got != want {
			t.Errorf("%q settles %v, want %v", sql, got, want)
		}
	}
	if !settles(kreisNames.Name) || !settles(areaPunctualitySnapshot.Name) {
		t.Error("an opaque statement does not settle")
	}
	if settles(placeCandidates.Name) {
		t.Error("a statement with bare parameters settles")
	}
	if settles("stmtcache_0") {
		t.Error("a name no statement has settles")
	}
}

// fakePrepared is a connection's prepared statements a test sets.
type fakePrepared struct {
	names       []string
	listErr     error
	failOn      string
	deallocated []string
}

func (f *fakePrepared) drifted(context.Context) ([]string, error) { return f.names, f.listErr }

func (f *fakePrepared) Deallocate(_ context.Context, name string) error {
	if name == f.failOn {
		return errors.New("deallocate " + name)
	}
	f.deallocated = append(f.deallocated, name)
	return nil
}

// TestADueConnectionDeallocatesItsDriftedOpaqueStatements: a due
// connection deallocates each drifted statement that settles, keeps the
// others, and fails the read on an error of the list or of a deallocation;
// a connection not due reads nothing.
func TestADueConnectionDeallocatesItsDriftedOpaqueStatements(t *testing.T) {
	at := time.Date(2026, 12, 17, 6, 0, 0, 0, time.UTC)
	ctx := context.Background()
	opaqueOnly := func(name string) bool { return name != "bare" }
	p := newPlanHistory(time.Minute)
	data := map[string]any{}
	f := &fakePrepared{names: []string{"a", "bare", "b"}, listErr: errors.New("unread")}
	if n, err := p.renew(ctx, f, data, at, opaqueOnly); n != 0 || err != nil {
		t.Fatalf("a first read checked: %d %v", n, err)
	}
	if _, err := p.renew(ctx, f, data, at.Add(time.Minute), opaqueOnly); err == nil {
		t.Error("a failed list did not fail the read")
	}
	f.listErr = nil
	if n, err := p.renew(ctx, f, data, at.Add(2*time.Minute), opaqueOnly); n != 2 || err != nil || len(f.deallocated) != 2 || f.deallocated[1] != "b" {
		t.Errorf("renewed %d %v %v, want a and b", n, err, f.deallocated)
	}
	f.failOn = "b"
	if n, err := p.renew(ctx, f, data, at.Add(3*time.Minute), opaqueOnly); n != 1 || err == nil {
		t.Errorf("a failed deallocation: %d %v", n, err)
	}
}

// TestAReadFailsWhenItsConnectionsPlansCannotBeRenewed: a read begins by
// renewing a due connection's plans, and a failure to read them fails the
// read as the store's unavailable error; a connection not due begins.
func TestAReadFailsWhenItsConnectionsPlansCannotBeRenewed(t *testing.T) {
	at := time.Date(2026, 12, 17, 6, 0, 0, 0, time.UTC)
	var step time.Duration
	s := &Store{nowFn: func() time.Time { return at.Add(step) }, plans: newPlanHistory(time.Minute)}
	data := map[string]any{}
	f := &fakePrepared{listErr: errors.New("unread")}
	if err := s.begin(context.Background(), nil, f, data); err != nil {
		t.Fatalf("a first read did not begin: %v", err)
	}
	step = time.Minute
	if err := s.begin(context.Background(), nil, f, data); !errors.Is(err, ErrUnavailable) {
		t.Errorf("an unread plan list began the read: %v", err)
	}
}
