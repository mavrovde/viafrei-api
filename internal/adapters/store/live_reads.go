package store

import (
	"context"
	"encoding/json"
	"fmt"
	"reflect"
	"sync"
	"time"

	"github.com/mavrovde/viafrei-api/internal/app/admission"
	"github.com/mavrovde/viafrei-api/internal/domain/access"
	"github.com/mavrovde/viafrei-api/internal/domain/provenance"
)

// liveReads are the reads requests make because a keeper holds no answer:
// before its first read of a question, or while its reads fail. Requests that
// ask the same meanwhile share one (snapshot.join), so a kept answer that is
// lost, asked for by hundreds, costs one read at a time and not hundreds.
type liveReads struct {
	mu    sync.Mutex
	byKey map[string]*liveRead
}

// liveRead is the read of one question while anybody asks it.
type liveRead struct {
	snapshot[any]
	asking int
}

// enter is the read of key, made for the first who asks; leave gives it back.
func (l *liveReads) enter(key string, limit time.Duration) *liveRead {
	l.mu.Lock()
	defer l.mu.Unlock()
	r := l.byKey[key]
	if r == nil {
		if l.byKey == nil {
			l.byKey = map[string]*liveRead{}
		}
		r = &liveRead{snapshot: snapshot[any]{limit: limit}}
		l.byKey[key] = r
	}
	r.asking++
	return r
}

func (l *liveReads) leave(key string, r *liveRead) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if r.asking--; r.asking == 0 {
		delete(l.byKey, key)
	}
}

// liveOnce answers read, or the read of the same question another request is
// making: name and asked say what is asked, beside ctx's audience and the
// versions its answer is tagged with, for an answer is never tagged with newer
// ones than its rows were read under. The read is bounded as a request's own
// (deadline.request) and goes on when the request that began it leaves. The
// answer is shared: a caller that changes it copies it first. The instants
// of the kept and the held reads below it (provenance.WithKept, WithHeldReads)
// are noted for each who is answered, and not for the one alone whose read it
// was.
func liveOnce[T any](ctx context.Context, s *Store, name string, asked any, read func(context.Context) (T, error)) (T, error) {
	var none T
	in, err := json.Marshal(asked)
	if err != nil {
		return read(ctx) // a question that has no form is nobody else's
	}
	vs, _ := provenance.VersionsIn(ctx)
	kept := provenance.Kept(ctx)
	key := fmt.Sprintf("%s|%s|%t|%x|%s", name, access.AudienceOf(ctx), kept, reflect.ValueOf(vs.Families).Pointer(), in)
	r := s.live.enter(key, s.request)
	defer s.live.leave(key, r)
	// Others wait for it: it is admitted as the request's own, though a late
	// card began it (admission.Own).
	got, err := r.renew(admission.Own(ctx), s.nowFn, func(ctx context.Context) ([]any, error) {
		if kept {
			ctx = provenance.WithKept(ctx)
		}
		var (
			mu   sync.Mutex
			held time.Time
		)
		v, err := read(provenance.WithHeldReads(ctx, func(at time.Time) {
			mu.Lock()
			defer mu.Unlock()
			if held.IsZero() || at.Before(held) {
				held = at
			}
		}))
		mu.Lock()
		defer mu.Unlock()
		return []any{v, provenance.KeptReadAt(ctx), held}, err
	})
	if err != nil {
		return none, err
	}
	at, _ := got[1].(time.Time)
	provenance.NoteKeptRead(ctx, at)
	if held, _ := got[2].(time.Time); !held.IsZero() {
		provenance.NoteHeldRead(ctx, held)
	}
	v, _ := got[0].(T) // the name in the key fixes the type
	return v, nil
}
