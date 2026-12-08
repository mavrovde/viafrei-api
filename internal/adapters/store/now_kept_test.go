package store

import (
	"context"
	"slices"
	"testing"
	"time"

	"github.com/mavrovde/viafrei-api/internal/domain/access"
	"github.com/mavrovde/viafrei-api/internal/domain/provenance"
)

// Without a keeper a read of Germany now is read live, at the request's
// instant, as before.
func TestANowReadWithoutAKeeperIsReadLive(t *testing.T) {
	s := &Store{nowFn: time.Now}
	at := time.Date(2026, 12, 8, 10, 25, 0, 0, time.UTC)
	var gotAt []time.Time
	rows, err := nowKeptRead(context.Background(), s, "reports", [][]string{{"a"}}, at, func(_ context.Context, at time.Time) ([]string, error) {
		gotAt = append(gotAt, at)
		return []string{"live"}, nil
	})
	if err != nil || !slices.Equal(rows, []string{"live"}) || !slices.Equal(gotAt, []time.Time{at}) {
		t.Fatalf("rows %v err %v read at %v", rows, err, gotAt)
	}
}

// A read of Germany now is answered live once and then from its kept read,
// read off the request path at the keeper's own instant for the audience
// that asked; the answer notes that instant on the request (the answer is
// as of its oldest read), is the caller's own copy, and answers no other
// audience, read or input list.
func TestANowReadIsKeptOffTheRequestPath(t *testing.T) {
	keeperAt := time.Date(2026, 12, 8, 10, 24, 0, 0, time.UTC)
	s := (&Store{nowFn: func() time.Time { return keeperAt }}).WithKeeper(time.Minute, 5*time.Minute, time.Hour, 8*time.Second, 2)
	asked := time.Date(2026, 12, 8, 10, 25, 0, 0, time.UTC)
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
	ask := func(ctx context.Context, name string, inputs ...[]string) []string {
		rows, err := nowKeptRead(ctx, s, name, inputs, asked, read)
		if err != nil {
			t.Fatal(err)
		}
		return rows
	}
	// The first question reads live, at its own instant, and registers the read.
	ask(own, "jams_police", []string{"b", "a"}, []string{"g"})
	if !slices.Equal(calls, []call{{access.AudienceOwn, asked}}) {
		t.Fatalf("first question read %v, want one live read at the request's instant", calls)
	}
	s.nowKept.step(context.Background(), 10*time.Second)
	if !slices.Equal(calls[1:], []call{{access.AudienceOwn, keeperAt}}) {
		t.Fatalf("keeper read %v, want one read for the own audience at the keeper's instant", calls[1:])
	}
	// Then the kept read answers, inputs in any order, and notes its instant.
	ctx := provenance.WithKept(own)
	rows := ask(ctx, "jams_police", []string{"a", "b"}, []string{"g"})
	if len(calls) != 2 || !slices.Equal(rows, []string{"row"}) {
		t.Fatalf("kept question read %v, answered %v", calls[2:], rows)
	}
	if got := provenance.KeptReadAt(ctx); !got.Equal(keeperAt) {
		t.Fatalf("noted read instant %v, want the kept read's %v", got, keeperAt)
	}
	rows[0] = "written"
	if again := ask(own, "jams_police", []string{"a", "b"}, []string{"g"}); again[0] != "row" {
		t.Fatal("a caller wrote into the kept rows")
	}
	for name, other := range map[string]func() []string{
		"a public request": func() []string { return ask(context.Background(), "jams_police", []string{"a", "b"}, []string{"g"}) },
		"another read":     func() []string { return ask(own, "jams_motorway", []string{"a", "b"}, []string{"g"}) },
		"other families":   func() []string { return ask(own, "jams_police", []string{"a"}, []string{"g"}) },
		"other places":     func() []string { return ask(own, "jams_police", []string{"a", "b"}, []string{}) },
	} {
		n := len(calls)
		other()
		if len(calls) != n+1 || calls[n].at != asked {
			t.Errorf("%s shares the kept read: reads %v", name, calls[n:])
		}
	}
}
