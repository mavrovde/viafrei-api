package features_test

import (
	"context"
	"errors"
	"log/slog"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/mavrovde/viafrei-api/internal/app/features"
	"github.com/mavrovde/viafrei-api/internal/domain/access"
	"github.com/mavrovde/viafrei-api/internal/domain/national"
	"github.com/mavrovde/viafrei-api/internal/domain/places"
	"github.com/mavrovde/viafrei-api/internal/domain/transit"
)

var natRegister = []access.Terms{
	{Family: "r1", Domain: "roads", UseClasses: all, Version: "v1"},
	{Family: "e1", Domain: "energy", UseClasses: all, Version: "v1"},
	{Family: "l1", Domain: "accessibility", UseClasses: all, Version: "v1"},
	{Family: "l2", Domain: "accessibility", UseClasses: all, Version: "v1"},
	{Family: "w1", Domain: "weather", UseClasses: []access.UseClass{"consumer"}, Version: "v1"},
}

type natFake struct {
	*fake
	mu      sync.Mutex
	rows    map[string][]national.Row
	err     error
	asked   []string
	gotWin  time.Duration
	gotFams map[string][]string
	// readAt is, by domain, the kept read's instant the part carries.
	readAt map[string]time.Time
}

func (f *natFake) National(_ context.Context, d string, fams []string, _ time.Time, win time.Duration) (national.Read, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.asked, f.gotWin = append(f.asked, d), win
	if f.gotFams == nil {
		f.gotFams = map[string][]string{}
	}
	f.gotFams[d] = fams
	return national.Read{Rows: f.rows[d], ReadAt: f.readAt[d]}, f.err
}

func natService(f *natFake) *features.Service {
	f.fake = &fake{reg: natRegister}
	return features.New(features.Repositories{Register: f, National: f}, features.Settings{Language: "en"}, func() time.Time { return now })
}

// barrierNat answers each domain only once every asked domain is being
// read, so a National that read them one after another never answers.
type barrierNat struct {
	*fake
	want    int
	mu      sync.Mutex
	arrived int
	all     chan struct{}
	errs    map[string]error
}

func (f *barrierNat) National(ctx context.Context, d string, _ []string, _ time.Time, _ time.Duration) (national.Read, error) {
	f.mu.Lock()
	if f.arrived++; f.arrived == f.want {
		close(f.all)
	}
	f.mu.Unlock()
	select {
	case <-f.all:
	case <-ctx.Done():
		return national.Read{}, ctx.Err()
	}
	return national.Read{Rows: []national.Row{{Section: national.SectionSituations, Family: map[string]string{"roads": "r1", "energy": "e1"}[d]}}}, f.errs[d]
}

// The domains are read at the same time, their rows kept in the domains'
// order, and the first failure in that order is the answer's.
func TestNationalReadsTheDomainsAtOnce(t *testing.T) {
	k := key("commercial", []access.Scope{"roads", "energy"}, "r1", "e1")
	read := func(errs map[string]error) (features.NationalAnswer, error) {
		f := &barrierNat{want: 2, all: make(chan struct{}), errs: errs}
		f.fake = &fake{reg: natRegister}
		svc := features.New(features.Repositories{Register: f, National: f}, features.Settings{Language: "en"}, func() time.Time { return now })
		ctx, cancel := context.WithTimeout(context.Background(), time.Second)
		defer cancel()
		return svc.National(ctx, k, time.Hour)
	}
	a, err := read(nil)
	if err != nil || len(a.Rows) != 2 || a.Rows[0].Family != "r1" || a.Rows[1].Family != "e1" {
		t.Fatalf("at once: %+v %v", a.Rows, err)
	}
	errRoads, errEnergy := errors.New("roads"), errors.New("energy")
	if _, err := read(map[string]error{"roads": errRoads, "energy": errEnergy}); !errors.Is(err, errRoads) {
		t.Errorf("both failed: %v, want the roads' failure", err)
	}
	if _, err := read(map[string]error{"energy": errEnergy}); !errors.Is(err, errEnergy) {
		t.Errorf("energy failed: %v", err)
	}
}

// peakNat records the most reads running at once; the first two wait for
// each other, so two that may run together do.
type peakNat struct {
	*fake
	mu                  sync.Mutex
	running, peak, seen int
	two                 chan struct{}
}

func (f *peakNat) National(ctx context.Context, d string, _ []string, _ time.Time, _ time.Duration) (national.Read, error) {
	f.mu.Lock()
	f.running++
	f.peak = max(f.peak, f.running)
	if f.seen++; f.seen == 2 {
		close(f.two)
	}
	first := f.seen <= 2
	f.mu.Unlock()
	defer func() { f.mu.Lock(); f.running--; f.mu.Unlock() }()
	if first {
		select {
		case <-f.two:
		case <-ctx.Done():
			return national.Read{}, ctx.Err()
		}
	}
	return national.Read{}, nil
}

// No more than Settings.ReadsAtOnce domains are read together: the reads
// past a key's admission share would queue behind its own.
func TestNationalReadsNoMoreThanTheKeysShareAtOnce(t *testing.T) {
	f := &peakNat{fake: &fake{reg: natRegister}, two: make(chan struct{})}
	svc := features.New(features.Repositories{Register: f, National: f}, features.Settings{Language: "en", ReadsAtOnce: 2}, func() time.Time { return now })
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	k := key("consumer", []access.Scope{"roads", "energy", "weather"}, "r1", "e1", "w1")
	if _, err := svc.National(ctx, k, time.Hour); err != nil || f.seen != 3 || f.peak != 2 {
		t.Fatalf("read %d domains, %d at most at once (want 3, 2): %v", f.seen, f.peak, err)
	}
}

// panicNat panics in the energy read with a bare value, and in the roads
// read as a store read does, with its value and its stack (readPanic).
type panicNat struct{ *fake }

func (panicNat) National(_ context.Context, d string, _ []string, _ time.Time, _ time.Duration) (national.Read, error) {
	switch d {
	case "energy":
		panic("energy read")
	case "roads":
		panic(&readPanic{value: "roads read", stack: []byte("roads.go:1")})
	}
	return national.Read{}, nil
}

// readPanic is a panic carrying its value and its stack, as
// store.ReadPanic.
type readPanic struct {
	value any
	stack []byte
}

func (p *readPanic) PanicValue() any { return p.value }
func (p *readPanic) StackOf() []byte { return p.stack }

// A read's panic reaches the caller's goroutine, where the handler's
// recovery answers it (ERR-008), not the read's own, which would end the
// process. Every part's panic is logged at error with its stack, a bare
// value's taken where it was raised; one is raised again, with its stack.
func TestNationalRaisesAReadsPanicInTheCaller(t *testing.T) {
	f := panicNat{&fake{reg: natRegister}}
	var logs syncLog
	svc := features.New(features.Repositories{Register: f, National: f}, features.Settings{Language: "en"}, func() time.Time { return now }).
		WithLogger(slog.New(slog.NewJSONHandler(&logs, nil)))
	k := key("commercial", []access.Scope{"roads", "energy"}, "r1", "e1")
	defer func() {
		r := recover()
		p, ok := r.(interface {
			PanicValue() any
			StackOf() []byte
		})
		if !ok || (p.PanicValue() != "energy read" && p.PanicValue() != "roads read") || len(p.StackOf()) == 0 {
			t.Errorf("recovered %v, want a read's panic with its stack", r)
		}
		l := logs.String()
		if strings.Count(l, `"level":"ERROR","msg":"panic in a part read","answer":"national"`) != 2 ||
			!strings.Contains(l, `"part":"energy","panic":"energy read","stack":"goroutine`) ||
			!strings.Contains(l, `"part":"roads","panic":"roads read","stack":"roads.go:1"`) {
			t.Errorf("log %s, want each part's panic with its stack", l)
		}
	}()
	_, _ = svc.National(context.Background(), k, time.Hour)
	t.Error("National returned, want the read's panic")
}

// syncLog is a log buffer the part goroutines write at once.
type syncLog struct {
	mu sync.Mutex
	b  strings.Builder
}

func (l *syncLog) Write(p []byte) (int, error) { l.mu.Lock(); defer l.mu.Unlock(); return l.b.Write(p) }
func (l *syncLog) String() string              { l.mu.Lock(); defer l.mu.Unlock(); return l.b.String() }

func TestNationalReadsEveryScopedDomain(t *testing.T) {
	f := &natFake{rows: map[string][]national.Row{
		"energy": {{Section: national.SectionFuel, Key: "e10", Family: "e1", N: 2}},
		"roads":  {{Section: national.SectionSituations, Key: "closure", Family: "r1", N: 3}},
	}}
	s := natService(f)
	k := key("commercial", []access.Scope{"roads", "energy", "weather"}, "r1", "e1", "w1")
	a, err := s.National(context.Background(), k, time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	// Answer order is by section, whatever order the domains were read in.
	if len(a.Rows) != 2 || a.Rows[0].Section != national.SectionSituations || !a.Meta.Partial || f.gotWin != time.Hour {
		t.Fatalf("rows %+v partial %v", a.Rows, a.Meta.Partial)
	}
	// the domains are read at once, so in any order
	if slices.Sort(f.asked); !slices.Equal(f.asked, []string{"energy", "roads"}) {
		t.Errorf("asked %v: weather is consumer-only, parking and transit not scoped", f.asked)
	}
	if !slices.Equal(names(a.Meta.Families), []string{"e1", "r1"}) {
		t.Errorf("families %v", names(a.Meta.Families))
	}
	// #402: the picture's provenance may come from a kept read.
	if !slices.Equal(f.gotProvKept, []bool{true}) {
		t.Errorf("provenance reads marked kept: %v", f.gotProvKept)
	}
}

func TestNationalRefusals(t *testing.T) {
	boom := errors.New("boom")
	ctx := context.Background()
	f := &natFake{}
	s := natService(f)
	if _, err := s.National(ctx, key("commercial", []access.Scope{"places"}, "r1"), time.Hour); !errors.Is(err, access.ErrNonePermitted) {
		t.Errorf("no scoped domain: %v", err)
	}
	if _, err := s.National(ctx, key("commercial", []access.Scope{"weather"}, "w1"), time.Hour); !errors.Is(err, access.ErrNonePermitted) {
		t.Errorf("every domain withheld: %v", err)
	}
	f.err = boom
	if _, err := s.National(ctx, key("commercial", []access.Scope{"roads"}, "r1"), time.Hour); !errors.Is(err, boom) {
		t.Errorf("read error: %v", err)
	}
	f.err, f.rows = nil, map[string][]national.Row{"roads": {{Section: national.SectionStates, Family: "zz"}}}
	if _, err := s.National(ctx, key("commercial", []access.Scope{"roads"}, "r1"), time.Hour); !errors.Is(err, features.ErrGateViolation) {
		t.Errorf("a foreign family must abort: %v", err)
	}
	f.rows = nil
	f.provErr = boom
	if _, err := s.National(ctx, key("commercial", []access.Scope{"roads"}, "r1"), time.Hour); !errors.Is(err, boom) {
		t.Errorf("provenance error: %v", err)
	}
	f.provErr, f.regErr = nil, boom
	if _, err := s.National(ctx, key("commercial", []access.Scope{"roads"}, "r1"), time.Hour); !errors.Is(err, boom) {
		t.Errorf("register error: %v", err)
	}
}

type afFake struct {
	*fake
	v        []transit.Affected
	realtime []string
	err      error
	// readAt is the kept read's instant the board carries.
	readAt time.Time
}

func (f *afFake) AffectedStations(context.Context, []string, time.Time, int, string) (transit.AffectedBoard, error) {
	return transit.AffectedBoard{Stations: f.v, Realtime: f.realtime, ReadAt: f.readAt}, f.err
}

// A national answer whose parts come from kept reads (#365) is as of its
// oldest part; one read live is as of the request.
func TestANationalAnswerIsAsOfItsOldestKeptPart(t *testing.T) {
	ctx := context.Background()
	old, newer := now.Add(-50*time.Second), now.Add(-5*time.Second)
	f := &natFake{rows: map[string][]national.Row{
		"roads":  {{Section: national.SectionSituations, Family: "r1"}},
		"energy": {{Section: national.SectionFuel, Family: "e1"}},
	}, readAt: map[string]time.Time{"roads": newer, "energy": old}}
	k := key("commercial", []access.Scope{"roads", "energy"}, "r1", "e1")
	a, err := natService(f).National(ctx, k, time.Hour)
	if err != nil || !a.Meta.At.Equal(old) {
		t.Fatalf("at %v, want the oldest kept part's %v: %v", a.Meta.At, old, err)
	}
	f.readAt = map[string]time.Time{"roads": newer}
	if a, err = natService(f).National(ctx, k, time.Hour); err != nil || !a.Meta.At.Equal(newer) {
		t.Fatalf("at %v, want the kept part's %v (a live part is as of now): %v", a.Meta.At, newer, err)
	}
	f.readAt = nil
	if a, err = natService(f).National(ctx, k, time.Hour); err != nil || !a.Meta.At.Equal(now) {
		t.Fatalf("a live answer at %v, want %v: %v", a.Meta.At, now, err)
	}
}

// An affected board from a kept read (#365) is as of its read.
func TestAKeptAffectedBoardIsAsOfItsRead(t *testing.T) {
	read := now.Add(-40 * time.Second)
	f := &afFake{fake: &fake{reg: []access.Terms{{Family: "t1", Domain: "transit", UseClasses: all, Version: "v1"}}}, readAt: read}
	s := features.New(features.Repositories{Register: f, Affected: f}, features.Settings{Language: "en"}, func() time.Time { return now })
	if _, a, err := s.AffectedStations(context.Background(), key("commercial", []access.Scope{"transit"}, "t1"), 5, ""); err != nil || !a.At.Equal(read) {
		t.Fatalf("at %v, want the kept read's %v: %v", a.At, read, err)
	}
	f.readAt = time.Time{}
	if _, a, err := s.AffectedStations(context.Background(), key("commercial", []access.Scope{"transit"}, "t1"), 5, ""); err != nil || !a.At.Equal(now) {
		t.Fatalf("a live board at %v, want %v: %v", a.At, now, err)
	}
}

// TestAffectedStationsCreditTheLifts: the board credits the lift families
// the key may read and every family that contributed (the realtime
// departures it counts among them), as the site's station board credits
// the departures, the alerts and the lifts.
func TestAffectedStationsCreditTheLifts(t *testing.T) {
	ctx := context.Background()
	f := &afFake{fake: &fake{reg: []access.Terms{{Family: "t1", Domain: "transit", UseClasses: all, Version: "v1"},
		{Family: "t2", Domain: "transit", UseClasses: all, Version: "v1"}, {Family: "l1", Domain: "accessibility", UseClasses: all, Version: "v1"}}},
		v: []transit.Affected{{Station: transit.Station{ID: "a", Family: "t1"}, Families: []string{"t1", "t2", "l1", "t1"}}}}
	s := features.New(features.Repositories{Register: f, Affected: f}, features.Settings{Language: "en"}, func() time.Time { return now })
	v, a, err := s.AffectedStations(ctx, key("commercial", []access.Scope{"transit", "accessibility"}, "t1", "t2", "l1"), 5, "")
	if err != nil || len(v) != 1 || a.Partial || !slices.Equal(names(a.Families), []string{"l1", "t1", "t2"}) {
		t.Fatalf("%+v %+v %v", v, a, err)
	}
	// A family the key may not read in the answer is a gate violation.
	if _, _, err := s.AffectedStations(ctx, key("commercial", []access.Scope{"transit"}, "t1", "t2"), 5, ""); !errors.Is(err, features.ErrGateViolation) {
		t.Errorf("lifts without the scope: %v", err)
	}
	f.v = []transit.Affected{{Station: transit.Station{ID: "a", Family: "t1"}, Families: []string{"t1"}}}
	if _, a, err := s.AffectedStations(ctx, key("commercial", []access.Scope{"transit"}, "t1"), 5, ""); err != nil || !a.Partial || !slices.Equal(names(a.Families), []string{"t1"}) {
		t.Errorf("without the scope accessibility the answer is partial: %+v %v", a, err)
	}
	// The realtime families the counts read are credited with no station
	// affected by them, so their stand is the board's.
	f.v, f.realtime = nil, []string{"t2"}
	if _, a, err := s.AffectedStations(ctx, key("commercial", []access.Scope{"transit"}, "t1", "t2"), 5, ""); err != nil || !slices.Equal(names(a.Families), []string{"t2"}) {
		t.Errorf("the realtime families: %+v %v", a, err)
	}
	f.realtime = nil
	// A key that may read a lift family is credited with it, scope or none.
	f.v = nil
	if _, a, err := s.AffectedStations(ctx, key("commercial", []access.Scope{"transit"}, "t1", "l1"), 5, ""); err != nil || !slices.Equal(names(a.Families), []string{"l1"}) {
		t.Errorf("an empty board: %+v %v", a, err)
	}
	f.v = []transit.Affected{{Station: transit.Station{ID: "a", Family: "t1"}, Families: []string{"t1"}}}
	if _, _, err := s.AffectedStations(ctx, key("commercial", []access.Scope{"transit"}, "l1"), 5, ""); !errors.Is(err, access.ErrNonePermitted) {
		t.Errorf("no transit family: %v", err)
	}
	boom := errors.New("boom")
	f.err = boom
	if _, _, err := s.AffectedStations(ctx, key("commercial", []access.Scope{"transit"}, "t1"), 5, ""); !errors.Is(err, boom) {
		t.Errorf("read error: %v", err)
	}
	f.err, f.provErr = nil, boom
	if _, _, err := s.AffectedStations(ctx, key("commercial", []access.Scope{"transit"}, "t1"), 5, ""); !errors.Is(err, boom) {
		t.Errorf("provenance error: %v", err)
	}
	f.provErr, f.regErr = nil, boom
	if _, _, err := s.AffectedStations(ctx, key("commercial", []access.Scope{"transit"}, "t1"), 5, ""); !errors.Is(err, boom) {
		t.Errorf("register error: %v", err)
	}
}

type covFake struct {
	*fake
	c   places.Coverage
	err error
}

func (f *covFake) PlacesCoverage(context.Context, []string) (places.Coverage, error) {
	return f.c, f.err
}

func TestPlacesCoverageCreditsItsFamilies(t *testing.T) {
	f := &covFake{fake: &fake{reg: []access.Terms{{Family: "g1", Domain: "places", UseClasses: all, Version: "v1"}}},
		c: places.Coverage{Kinds: []places.KindCount{{Family: "g1", Kind: "city", Rows: 3}}}}
	s := features.New(features.Repositories{Register: f, Coverage: f}, features.Settings{Language: "en"}, func() time.Time { return now })
	c, a, err := s.PlacesCoverage(context.Background(), key("commercial", []access.Scope{"places"}, "g1"))
	if err != nil || len(c.Kinds) != 1 || !slices.Equal(names(a.Families), []string{"g1"}) {
		t.Fatalf("%+v %+v %v", c, a, err)
	}
	f.err = errors.New("boom")
	if _, _, err := s.PlacesCoverage(context.Background(), key("commercial", []access.Scope{"places"}, "g1")); err == nil {
		t.Error("a read error must surface")
	}
}

// The parking part reads the permitted families of every domain, as a
// family of another domain writes parking sites too (the Autobahn GmbH's
// lorry parks, a roads family): a family the key may not read is not read,
// and is not counted withheld by the parking part.
func TestNationalParkingReadsThePermittedWritersOfEveryDomain(t *testing.T) {
	f := &natFake{}
	f.fake = &fake{reg: []access.Terms{
		{Family: "p1", Domain: "parking", UseClasses: all, Version: "v1"},
		{Family: "autobahn", Domain: "roads", UseClasses: all, Version: "v1"},
		{Family: "r2", Domain: "roads", UseClasses: all, Version: "v1"},
	}}
	f.rows = map[string][]national.Row{"parking": {
		{Section: national.SectionParking, Key: "truck_parking", Family: "autobahn", N: 2, M: new(45)},
		{Section: national.SectionParking, Key: "other", Family: "p1", N: 1},
	}}
	svc := features.New(features.Repositories{Register: f, National: f}, features.Settings{Language: "en"}, func() time.Time { return now })
	a, err := svc.National(context.Background(), key("commercial", []access.Scope{"parking"}, "p1", "autobahn"), time.Hour)
	if err != nil || a.Meta.Partial || len(a.Rows) != 2 {
		t.Fatalf("%+v %v", a, err)
	}
	if got := f.gotFams["parking"]; !slices.Equal(got, []string{"p1", "autobahn"}) {
		t.Errorf("the parking part read %v, want the parking family and the permitted roads family", got)
	}
}

// The count of lifts credits every list it was counted from beside the source
// of their state (#586), but none the key may not read.
func TestTheNationalLiftCountCreditsItsLists(t *testing.T) {
	f := &natFake{rows: map[string][]national.Row{"accessibility": {{Section: national.SectionFacilities, Key: "elevator/inactive", Family: "l1", N: 2, Lists: []string{"l2", "w1"}}}}}
	a, err := natService(f).National(context.Background(), key("commercial", []access.Scope{"accessibility"}, "l1", "l2", "w1"), time.Hour)
	if err != nil || !slices.Equal(names(a.Meta.Families), []string{"l1", "l2"}) {
		t.Fatalf("credited %v, want the state's source and the units' list: %v", names(a.Meta.Families), err)
	}
}
