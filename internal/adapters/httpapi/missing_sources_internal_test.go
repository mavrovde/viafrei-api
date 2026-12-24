package httpapi

import (
	"context"
	"strings"
	"testing"

	"github.com/mavrovde/viafrei-api/internal/testkit/req"
)

// TestMissingSourcesAreWarnedOf: an answer that may lack the entries of a
// source says so and names it, beside what else it warns of, and its ETag
// changes with it; an answer that lacks none says nothing.
func TestMissingSourcesAreWarnedOf(t *testing.T) {
	req.Covers(t, "ENV-003")
	n := &cacheNote{}
	ctx := context.WithValue(context.Background(), cacheNoteKey{}, n)
	if m := withoutSources(ctx, DataMeta{}, nil); m.Warnings != nil || len(n.shown) != 0 {
		t.Errorf("none missing: %+v, noted %v", m.Warnings, n.shown)
	}
	m := withoutSources(ctx, DataMeta{Warnings: []DataWarning{{Code: "data_stale"}}}, []string{"a", "b"})
	if len(m.Warnings) != 2 || m.Warnings[1].Code != "partial" || !strings.HasSuffix(m.Warnings[1].Detail, ": a, b.") || len(n.shown) != 1 {
		t.Errorf("two missing: %+v, noted %v", m.Warnings, n.shown)
	}
}
