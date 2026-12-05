package store

import (
	"context"
	"slices"
	"testing"
	"time"

	"github.com/mavrovde/viafrei-api/internal/domain/access"
	"github.com/mavrovde/viafrei-api/internal/domain/national"
	"github.com/mavrovde/viafrei-api/internal/domain/roads"
	"github.com/mavrovde/viafrei-api/internal/domain/transit"
)

func keptReadsStore() *Store {
	return (&Store{nowFn: time.Now}).WithKeeper(time.Minute, 5*time.Minute, time.Hour, 8*time.Second, 2)
}

// A kept national read is read for the audience that asked, and answers
// only that audience: an own key's rows never answer a public one (#365).
func TestAKeptNationalReadAnswersOnlyItsAudience(t *testing.T) {
	s := keptReadsStore()
	own := access.WithAudience(context.Background(), access.AudienceOwn)
	var readFor []access.Audience
	read := func(ctx context.Context, _ time.Time) ([]national.Row, error) {
		readFor = append(readFor, access.AudienceOf(ctx))
		return []national.Row{{Section: national.SectionSituations, Family: "own-only"}}, nil
	}
	if _, ok := s.keptNational(own, "roads", []string{"b", "a"}, time.Hour, read); ok {
		t.Fatal("answered before any read")
	}
	s.nationalKept.step(context.Background(), 10*time.Second)
	r, ok := s.keptNational(own, "roads", []string{"a", "b"}, time.Hour, read)
	if !ok || r.ReadAt.IsZero() || len(r.Rows) != 1 {
		t.Fatalf("own, families in another order: %+v %t", r, ok)
	}
	if !slices.Equal(readFor, []access.Audience{access.AudienceOwn}) {
		t.Fatalf("read for %v, want the own audience that asked", readFor)
	}
	if _, ok := s.keptNational(context.Background(), "roads", []string{"a", "b"}, time.Hour, read); ok {
		t.Fatal("an own key's kept rows answered a public request")
	}
	for name, ask := range map[string]func() bool{
		"another domain": func() bool { _, ok := s.keptNational(own, "energy", []string{"a", "b"}, time.Hour, read); return ok },
		"another window": func() bool { _, ok := s.keptNational(own, "roads", []string{"a", "b"}, 2*time.Hour, read); return ok },
		"other families": func() bool { _, ok := s.keptNational(own, "roads", []string{"a"}, time.Hour, read); return ok },
	} {
		if ask() {
			t.Errorf("%s shares the kept read", name)
		}
	}
	// The answer is the caller's own: writing into it leaves the kept rows.
	r.Rows[0].Family = "written"
	if again, _ := s.keptNational(own, "roads", []string{"a", "b"}, time.Hour, read); again.Rows[0].Family != "own-only" {
		t.Fatal("a caller wrote into the kept rows")
	}
}

// A kept affected board is read at the largest limit for the audience that
// asked, and answers a smaller limit with its first stations; a limit past
// it, or another audience, reads live.
func TestAKeptAffectedBoardAnswersAnySmallerLimit(t *testing.T) {
	s := keptReadsStore()
	var gotLimit []int
	read := func(ctx context.Context, _ time.Time, limit int) (transit.AffectedBoard, error) {
		gotLimit = append(gotLimit, limit)
		var b transit.AffectedBoard
		for _, id := range []string{"a", "b", "c"} {
			b.Stations = append(b.Stations, transit.Affected{Station: transit.Station{ID: id}, Families: []string{"t1"}})
		}
		b.Realtime = []string{"t1"}
		return b, nil
	}
	ctx := context.Background()
	s.keptAffected(ctx, []string{"t1"}, 10, "", read)
	s.affectedKept.step(ctx, 10*time.Second)
	if !slices.Equal(gotLimit, []int{affectedKeptLimit}) {
		t.Fatalf("read with limits %v, want the largest, %d", gotLimit, affectedKeptLimit)
	}
	b, ok := s.keptAffected(ctx, []string{"t1"}, 2, "", read)
	if !ok || len(b.Stations) != 2 || b.Stations[1].Station.ID != "b" || b.ReadAt.IsZero() || !slices.Equal(b.Realtime, []string{"t1"}) {
		t.Fatalf("limit 2: %+v %t", b, ok)
	}
	b.Stations[0].Families[0] = "written"
	if again, _ := s.keptAffected(ctx, []string{"t1"}, 2, "", read); again.Stations[0].Families[0] != "t1" {
		t.Fatal("a caller wrote into the kept board")
	}
	if _, ok := s.keptAffected(ctx, []string{"t1"}, affectedKeptLimit+1, "", read); ok {
		t.Fatal("a limit past the kept read's was answered from it")
	}
	if _, ok := s.keptAffected(access.WithAudience(ctx, access.AudienceOwn), []string{"t1"}, 2, "", read); ok {
		t.Fatal("a public kept board answered an own request")
	}
}

// A Land's kept keys hold the audience that asked: an own key's first
// question registers its own Länder, apart from a public key's.
func TestALandsKeptKeysHoldTheAudience(t *testing.T) {
	s := keptReadsStore()
	fams := roads.Families{Roads: []string{"a"}}
	q := keptLandQueries[0]
	q.State = "09"
	s.keptLand(context.Background(), q, fams)
	s.keptLand(access.WithAudience(context.Background(), access.AudienceOwn), q, fams)
	for _, aud := range []access.Audience{access.AudiencePublic, access.AudienceOwn} {
		if _, ok := s.landKept.kept.entries[landKey(aud, "16", fams)]; !ok {
			t.Errorf("no kept read of another Land for the %s audience", aud)
		}
	}
	if len(s.landKept.kept.entries) != 32 {
		t.Fatalf("kept reads: %d, want 16 per audience", len(s.landKept.kept.entries))
	}
}

// Without WithKeeper nothing is kept or warmed.
func TestWithoutTheKeeperNoReadIsKept(t *testing.T) {
	s := &Store{nowFn: time.Now}
	if _, ok := s.keptNational(context.Background(), "roads", nil, time.Hour, nil); ok {
		t.Fatal("national kept")
	}
	if _, ok := s.keptAffected(context.Background(), nil, 5, "", nil); ok {
		t.Fatal("affected kept")
	}
	if s.WarmKept(context.Background()) != nil {
		t.Fatal("warmed")
	}
	s.Keep(context.Background(), time.Second)
}

// WarmKept reads every registered key of every keeper, and names those it
// could not read by their read.
func TestWarmKeptNamesTheColdKeysByRead(t *testing.T) {
	s := keptReadsStore()
	ctx := context.Background()
	s.keptNational(ctx, "roads", []string{"a"}, time.Hour, func(context.Context, time.Time) ([]national.Row, error) { return nil, nil })
	s.keptAffected(ctx, []string{"t1"}, 5, "", func(context.Context, time.Time, int) (transit.AffectedBoard, error) {
		return transit.AffectedBoard{}, context.DeadlineExceeded
	})
	cold := s.WarmKept(ctx)
	if !slices.Equal(cold, []string{"affected_stations:public|t1"}) {
		t.Fatalf("cold %v", cold)
	}
	if _, ok := s.keptNational(ctx, "roads", []string{"a"}, time.Hour, nil); !ok {
		t.Fatal("the lap did not warm the national read")
	}
	done, cancel := context.WithCancel(ctx)
	cancel()
	s.Keep(done, time.Millisecond)
}
