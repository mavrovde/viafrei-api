package provenance_test

import (
	"context"
	"testing"
	"time"

	"github.com/mavrovde/viafrei-api/internal/domain/provenance"
)

// #402: a marked read keeps the oldest instant a kept read answered it;
// a zero instant or an unmarked read notes nothing.
func TestAMarkedReadKeepsItsOldestKeptRead(t *testing.T) {
	at := time.Date(2026, 12, 5, 10, 0, 0, 0, time.UTC)
	plain := context.Background()
	provenance.NoteKeptRead(plain, at)
	if provenance.Kept(plain) || !provenance.KeptReadAt(plain).IsZero() {
		t.Fatal("an unmarked read noted a kept read")
	}
	ctx := provenance.WithKept(plain)
	if !provenance.Kept(ctx) || !provenance.KeptReadAt(ctx).IsZero() {
		t.Fatal("a marked read before any kept read")
	}
	provenance.NoteKeptRead(ctx, at)
	provenance.NoteKeptRead(ctx, at.Add(time.Minute))
	provenance.NoteKeptRead(ctx, time.Time{})
	if got := provenance.KeptReadAt(ctx); !got.Equal(at) {
		t.Fatalf("noted %v, want the oldest %v", got, at)
	}
	provenance.NoteKeptRead(ctx, at.Add(-time.Minute))
	if got := provenance.KeptReadAt(ctx); !got.Equal(at.Add(-time.Minute)) {
		t.Fatalf("noted %v, want the older %v", got, at.Add(-time.Minute))
	}
	if !provenance.KeptReadAt(provenance.WithKept(plain)).IsZero() {
		t.Fatal("a new mark shares another answer's instant")
	}
}

// A held read is told to whoever tags the answer, and noted as a kept one.
func TestAHeldReadIsToldAndNoted(t *testing.T) {
	at := time.Date(2026, 12, 31, 10, 0, 0, 0, time.UTC)
	provenance.NoteHeldRead(t.Context(), at) // nobody to tell
	var told []time.Time
	ctx := provenance.WithKept(provenance.WithHeldReads(t.Context(), func(at time.Time) { told = append(told, at) }))
	provenance.NoteHeldRead(ctx, at)
	provenance.NoteKeptRead(ctx, at.Add(-time.Minute))
	if len(told) != 1 || !told[0].Equal(at) || !provenance.KeptReadAt(ctx).Equal(at.Add(-time.Minute)) {
		t.Fatalf("told %v, noted %v", told, provenance.KeptReadAt(ctx))
	}
}
