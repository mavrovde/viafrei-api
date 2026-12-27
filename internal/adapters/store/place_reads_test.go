package store

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/mavrovde/viafrei-api/internal/domain/access"
	"github.com/mavrovde/viafrei-api/internal/domain/parking"
	"github.com/mavrovde/viafrei-api/internal/domain/provenance"
)

// placeStore holds the reads around a place at the clock now, under a known
// probe.
func placeStore(now *time.Time, maxEntries int, maxBytes int64) (*Store, *bytes.Buffer) {
	buf := &bytes.Buffer{}
	s := &Store{nowFn: func() time.Time { return *now }, log: slog.New(slog.NewTextHandler(buf, nil)), freshHeld: newFreshHeld(time.Minute)}
	s.reg.staleFor = 24 * time.Hour
	s.refs.see("probe", *now, *now)
	s.WithKeeper(time.Minute, 5*time.Minute, time.Hour, 8*time.Second, 2).WithPlaceReads(maxEntries, maxBytes, time.Hour)
	return s, buf
}

// placeVersions is an answer tagged with statusVersions, edited.
func placeVersions(edit func(*provenance.Versions)) context.Context {
	vs := statusVersions()
	vs.Register = "r1"
	if edit != nil {
		edit(&vs)
	}
	return provenance.WithVersions(context.Background(), vs)
}

// asker asks s and counts how often its read ran; the answer is always "a".
func asker(t *testing.T, s *Store) (func(ctx context.Context, ask placeAsk) []string, *int) {
	reads := new(int)
	return func(ctx context.Context, ask placeAsk) []string {
		t.Helper()
		got, err := heldRows(ctx, s, ask, func(f string) string { return f }, func() ([]string, error) { *reads++; return []string{"a"}, nil })
		if err != nil || !slices.Equal(got, []string{"a"}) {
			t.Fatalf("answered %v, %v", got, err)
		}
		return got
	}, reads
}

// Held rows answer the same question, and only while a read would find the
// same; what a caller does to its rows is its own.
func TestHeldRowsAnswerWhileAReadWouldFindTheSame(t *testing.T) {
	start := time.Unix(1797507500, 0)
	base := placeAsk{name: "q", asked: 1, families: []string{"a", "b"}, now: start}
	for name, c := range map[string]struct {
		ctx  context.Context
		edit func(*placeAsk)
		pass time.Duration
		same bool
	}{
		"the same":                          {same: true},
		"its families in another order":     {edit: func(a *placeAsk) { a.families = []string{"b", "a"} }, same: true},
		"another source's data moved":       {ctx: placeVersions(func(vs *provenance.Versions) { vs.Families["d"] = "6@6" }), same: true},
		"a source without a row is checked": {ctx: placeVersions(func(vs *provenance.Versions) { vs.Confirmations["d"] = "9@60@false" }), same: true},
		"just before its time":              {pass: time.Hour - 1, same: true},
		"at its time":                       {pass: time.Hour},
		"another statement":                 {edit: func(a *placeAsk) { a.name = "p" }},
		"another question":                  {edit: func(a *placeAsk) { a.asked = 2 }},
		"another day":                       {edit: func(a *placeAsk) { a.now = a.now.Add(-24 * time.Hour) }},
		"another audience":                  {ctx: access.WithAudience(placeVersions(nil), access.AudienceOwn)},
		"the register moved":                {ctx: placeVersions(func(vs *provenance.Versions) { vs.Register = "r2" })},
		"a source's data moved":             {ctx: placeVersions(func(vs *provenance.Versions) { vs.Families["b"] = "1@" })},
		"a row's source is checked again":   {ctx: placeVersions(func(vs *provenance.Versions) { vs.Confirmations["a"] = "1797507466@60@false" })},
		"a source is not checked in time":   {edit: func(a *placeAsk) { a.now = a.now.Add(146 * time.Second) }},
	} {
		t.Run(name, func(t *testing.T) {
			now := start
			s, _ := placeStore(&now, 10, 1<<20)
			ask, reads := asker(t, s)
			ask(placeVersions(nil), base)[0] = "the caller's own"
			ctx, again := c.ctx, base
			if ctx == nil {
				ctx = placeVersions(nil)
			}
			if c.edit != nil {
				c.edit(&again)
			}
			now = now.Add(c.pass)
			want := 2
			if c.same {
				want = 1
			}
			for range 2 { // the second is answered from what the first held
				ask(ctx, again)[0] = "the caller's own"
				if *reads != want {
					t.Fatalf("%d reads, want %d", *reads, want)
				}
			}
		})
	}
}

// Without what tells that a read would find the same, every question is read.
func TestNothingIsHeldThatCannotBeTold(t *testing.T) {
	now := time.Unix(1797507500, 0)
	for name, c := range map[string]struct {
		ctx   context.Context
		edit  func(*Store)
		asked any
	}{
		"off":                         {ctx: placeVersions(nil), edit: func(s *Store) { s.placesKept = nil }},
		"no versions":                 {ctx: context.Background()},
		"no register":                 {ctx: placeVersions(func(vs *provenance.Versions) { vs.Register = "" })},
		"no probe":                    {ctx: placeVersions(nil), edit: func(s *Store) { s.refs.seenProbe = "" }},
		"a question with no spelling": {ctx: placeVersions(nil), asked: func() {}},
	} {
		t.Run(name, func(t *testing.T) {
			s, _ := placeStore(&now, 10, 1<<20)
			if c.edit != nil {
				c.edit(s)
			}
			ask, reads := asker(t, s)
			for range 2 {
				ask(c.ctx, placeAsk{name: "q", asked: c.asked, families: []string{"a"}, now: now})
			}
			if *reads != 2 {
				t.Fatalf("%d reads, want 2", *reads)
			}
		})
	}
}

// A failed read is not held, and rows held under another probe do not answer:
// a source may be restricted since.
func TestAFailedReadAndAMovedProbeAreReadAgain(t *testing.T) {
	now := time.Unix(1797507500, 0)
	s, _ := placeStore(&now, 10, 1<<20)
	q, failed := placeAsk{name: "q", families: []string{"a"}, now: now}, errors.New("failed")
	if _, err := heldRows(placeVersions(nil), s, q, nil, func() ([]string, error) { return nil, failed }); !errors.Is(err, failed) || len(s.placesKept.entries) != 0 {
		t.Fatalf("a failed read: %v, %d held", err, len(s.placesKept.entries))
	}
	ask, reads := asker(t, s)
	ask(placeVersions(nil), q)
	s.refs.see("another", now.Add(time.Second), now.Add(time.Second))
	ask(placeVersions(nil), q)
	if *reads != 2 {
		t.Fatalf("%d reads over a moved probe, want 2", *reads)
	}
}

func TestCheckedInTimeIsTheStatementsCondition(t *testing.T) {
	now := time.Unix(1_000_000, 0)
	for in, want := range map[string]bool{
		"999821@60@false": true, "999820@60@false": false, "1@60@true": true, "@60@true": false, "@@false": false, "": false,
		"740801@@false": true, "740800@@false": false,
	} {
		if got := checkedInTime(in, now); got != want {
			t.Errorf("%q: %v, want %v", in, got, want)
		}
	}
}

// The held reads stay within their own bounds and the room's shared rest: the
// one asked longest ago makes room, and an answer too large is not held.
func TestTheHeldReadsStayWithinTheirBounds(t *testing.T) {
	now := time.Unix(1797507500, 0)
	at := func(i int) placeAsk { return placeAsk{name: "q", asked: i, families: []string{"a"}, now: now} }
	s, buf := placeStore(&now, 2, 1<<20)
	s.WithKeptRoom(100, 1<<20, 50)
	ask, reads := asker(t, s)
	p, ctx := s.placesKept, placeVersions(nil)
	for _, i := range []int{1, 2, 1, 3, 1} { // 2 makes room for 3
		ask(ctx, at(i))
	}
	if *reads != 3 || len(p.entries) != 2 || p.byAge.Len() != 2 {
		t.Fatalf("%d reads, %d held", *reads, len(p.entries))
	}
	if ask(ctx, at(2)); *reads != 4 {
		t.Fatalf("%d reads: the one asked longest ago was kept", *reads)
	}
	sum := int64(0)
	for _, e := range p.entries {
		sum += e.size
	}
	if _, inRoom := p.room.held(); p.bytes != sum || inRoom != sum || sum == 0 {
		t.Fatalf("%d bytes held, %d counted, %d in the room", sum, p.bytes, inRoom)
	}
	p.report()
	if out := buf.String(); !strings.Contains(out, "read=q asked=6 held=2 entries=2") || !strings.Contains(out, "dropped=2") {
		t.Fatalf("reported %s", out)
	}
	buf.Reset()
	if p.report(); buf.Len() != 0 {
		t.Fatalf("a report of nothing asked: %s", buf)
	}

	own, _ := placeStore(&now, 2, 4000)
	roomed, _ := placeStore(&now, 2, 1<<20)
	for _, s := range []*Store{own, roomed.WithKeptRoom(100, 8000, 50)} {
		if _, err := heldRows(ctx, s, at(9), nil, func() ([]string, error) { return []string{strings.Repeat("x", 5000)}, nil }); err != nil {
			t.Fatal(err)
		}
		if p := s.placesKept; len(p.entries) != 0 || p.bytes != 0 || p.dropped != 1 {
			t.Errorf("an answer past the bounds is held: %d, %d bytes, %d dropped", len(p.entries), p.bytes, p.dropped)
		}
	}
}

func TestThePlaceReadsAreOffWithoutKeepersOrEntries(t *testing.T) {
	if s := (&Store{nowFn: time.Now}).WithPlaceReads(10, 1000, time.Hour); s.placesKept != nil {
		t.Error("held without the keepers")
	}
	s := (&Store{nowFn: time.Now}).WithKeeper(time.Minute, 5*time.Minute, time.Hour, 8*time.Second, 2)
	if s.WithPlaceReads(0, 1000, time.Hour); s.placesKept != nil {
		t.Error("held with no entries")
	}
	if s.WithPlaceReads(1, 1000, time.Hour); s.placesKept == nil || s.placesKept.log == nil {
		t.Error("not held")
	}
}

type toldWriter chan struct{}

func (w toldWriter) Write(b []byte) (int, error) {
	select {
	case w <- struct{}{}:
	default:
	}
	return len(b), nil
}

func TestThePlaceReadsAreReportedUntilTheEnd(t *testing.T) {
	now := time.Unix(1797507500, 0)
	s, _ := placeStore(&now, 2, 1<<20)
	told := make(toldWriter, 1)
	s.placesKept.log = slog.New(slog.NewTextHandler(told, nil))
	ask, _ := asker(t, s)
	ask(placeVersions(nil), placeAsk{name: "q", now: now})
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { s.placesKept.keep(ctx, time.Millisecond); close(done) }()
	<-told
	cancel()
	<-done
}

// The road context rests on the sources that have rows of it alone, and is
// read each time while the register cannot tell which they are.
func TestTheRoadContextRestsOnTheSourcesWithRowsOfIt(t *testing.T) {
	now := time.Unix(1797507500, 0)
	s, _ := placeStore(&now, 10, 1<<20)
	if _, ok := s.contextFamilies([]string{"a"}); ok {
		t.Error("told before the register was read")
	}
	s.regKept.items = []access.Terms{{Family: "a", Rows: []string{access.RowsRoadContext}}, {Family: "b"}, {Family: "d", Rows: []string{access.RowsRoadContext}}}
	if got, ok := s.contextFamilies([]string{"a", "b", "c"}); !ok || !slices.Equal(got, []string{"a"}) {
		t.Errorf("%v %v", got, ok)
	}
	reads := 0
	ask := func(edit func(*provenance.Versions), families ...string) {
		t.Helper()
		rows, err := s.contextRows(placeVersions(edit), "q", 1, families, now, func() ([]parking.ContextRow, error) {
			reads++
			return []parking.ContextRow{{Family: "a"}}, nil
		})
		if err != nil || len(rows) != 1 {
			t.Fatalf("%v %v", rows, err)
		}
	}
	ask(nil, "a", "b")
	ask(func(vs *provenance.Versions) { vs.Families["b"] = "2@2" }, "b", "a")
	if reads != 1 {
		t.Errorf("%d reads: a source without rows ended the held ones", reads)
	}
	if ask(nil, "a"); reads != 2 {
		t.Errorf("%d reads: other families answered from the same rows", reads)
	}
	s.rowsUnread.Store(true)
	ask(nil, "a")
	if ask(nil, "a"); reads != 4 {
		t.Errorf("%d reads while the register cannot tell, want 4", reads)
	}
}
