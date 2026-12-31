package store

import (
	"context"
	"errors"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/mavrovde/viafrei-api/internal/app/admission"
	"github.com/mavrovde/viafrei-api/internal/domain/access"
	"github.com/mavrovde/viafrei-api/internal/domain/provenance"
)

// Requests that ask what a keeper does not hold share one read, one at a time
// when it fails too, and each may change what it is answered.
func TestRequestsShareTheReadOfAKeptAnswerThatIsLost(t *testing.T) {
	const n = 100
	failed := errors.New("storage")
	for name, down := range map[string]bool{"storage answers": false, "storage is down": true} {
		t.Run(name, func(t *testing.T) {
			s := (&Store{nowFn: time.Now, request: 2 * time.Second}).WithKeeper(time.Minute, 5*time.Minute, time.Hour, time.Second, 2)
			var reads, running, most atomic.Int32
			live := func(context.Context, time.Time) ([]string, error) {
				reads.Add(1)
				if at := running.Add(1); at > most.Load() {
					most.Store(at)
				}
				defer running.Add(-1)
				time.Sleep(200 * time.Millisecond) // all have come by then
				if down {
					return nil, failed
				}
				return []string{"a"}, nil
			}
			var wg sync.WaitGroup
			for range n {
				wg.Go(func() {
					rows, err := nowKeptRead(t.Context(), s, "tile", nil, time.Now(), live)
					if down {
						if !errors.Is(err, failed) {
							t.Errorf("%v, %v", rows, err)
						}
						return
					}
					if err != nil || len(rows) != 1 || rows[0] != "a" {
						t.Errorf("%v, %v", rows, err)
						return
					}
					rows[0] = "the caller's own"
				})
			}
			wg.Wait()
			want := int32(1)
			if down {
				want = 2
			}
			if reads.Load() != want || most.Load() != 1 {
				t.Errorf("%d reads for %d requests, %d at once, want %d, 1 at once", reads.Load(), n, most.Load(), want)
			}
			if len(s.live.byKey) != 0 {
				t.Errorf("%d reads are kept after all left", len(s.live.byKey))
			}
		})
	}
}

// Another question, another audience or other versions are another read.
func TestOnlyTheSameQuestionIsShared(t *testing.T) {
	s := &Store{nowFn: time.Now, request: time.Second}
	tagged := func(v string) context.Context {
		return provenance.WithVersions(t.Context(), provenance.Versions{Families: map[string]string{"a": v}})
	}
	one := tagged("1")
	land, started := make(chan struct{}), make(chan struct{}, 8)
	var wg sync.WaitGroup
	for _, c := range []struct {
		ctx   context.Context
		name  string
		asked any
	}{{one, "a", 1}, {one, "b", 1}, {one, "a", 2}, {tagged("2"), "a", 1}, {access.WithAudience(one, access.AudienceOwn), "a", 1}} {
		wg.Go(func() {
			if _, err := liveOnce(c.ctx, s, c.name, c.asked, func(context.Context) (int, error) { started <- struct{}{}; <-land; return 1, nil }); err != nil {
				t.Error(err)
			}
		})
	}
	for range 5 { // each reads: none waits for another's
		<-started
	}
	close(land)
	wg.Wait()
	if got, err := liveOnce(t.Context(), s, "a", func() {}, func(context.Context) (int, error) { return 7, nil }); got != 7 || err != nil {
		t.Errorf("a question without a form: %d, %v", got, err)
	}
}

// Whoever shares a read is told how old the kept provenance in it is.
func TestTheAgeOfASharedReadIsNotedForAll(t *testing.T) {
	s, at := &Store{nowFn: time.Now, request: time.Second}, time.Now().Add(-time.Minute)
	start := make(chan struct{})
	read := func(ctx context.Context) (int, error) {
		<-start
		provenance.NoteKeptRead(ctx, at)
		provenance.NoteHeldRead(ctx, at.Add(time.Second))
		provenance.NoteHeldRead(ctx, at.Add(2*time.Second))
		return 1, nil
	}
	var wg sync.WaitGroup
	ctxs, held := make([]context.Context, 2), make([]time.Time, 2)
	for i := range ctxs {
		ctxs[i] = provenance.WithHeldReads(provenance.WithKept(t.Context()), func(at time.Time) { held[i] = at })
	}
	for _, ctx := range ctxs {
		wg.Go(func() {
			if _, err := liveOnce(ctx, s, "a", 1, read); err != nil {
				t.Error(err)
			}
		})
	}
	for asking := 0; asking < len(ctxs); time.Sleep(time.Millisecond) {
		s.live.mu.Lock()
		asking = 0
		for _, r := range s.live.byKey {
			asking += r.asking
		}
		s.live.mu.Unlock()
	}
	close(start)
	wg.Wait()
	for i, ctx := range ctxs {
		if got := provenance.KeptReadAt(ctx); !got.Equal(at) {
			t.Errorf("request %d: %v, want %v", i, got, at)
		}
		if want := at.Add(time.Second); !held[i].Equal(want) {
			t.Errorf("request %d: a held read of %v, want %v", i, held[i], want)
		}
	}
}

// Others wait for a shared read, so it is not admitted behind every other when
// a late card began it.
func TestASharedReadIsAdmittedAsARequestsOwn(t *testing.T) {
	s := &Store{nowFn: time.Now, request: time.Second}
	late := admission.Below(admission.WithCaller(t.Context(), admission.Caller{Tier: admission.Critical, Key: "k"}), admission.Standard, 1)
	if admission.MostOf(late) != 1 {
		t.Fatal("the card is not late")
	}
	if _, err := liveOnce(late, s, "a", 1, func(ctx context.Context) (int, error) { return admission.MostOf(ctx), nil }); err != nil {
		t.Fatal(err)
	}
	if most, _ := liveOnce(late, s, "a", 1, func(ctx context.Context) (int, error) { return admission.MostOf(ctx), nil }); most != 0 {
		t.Errorf("the shared read is held to %d permits below the others", most)
	}
}
