package store

import (
	"testing"

	"github.com/mavrovde/viafrei-api/internal/testkit/req"
)

// The stale bound is three of the register's cadence, else of the data
// status's, and none without either, as sourceCTE states it.
func TestTheStaleBoundIsThreeOfTheFirstCadence(t *testing.T) {
	req.Covers(t, "ENV-003")
	sixty, ninety := int64(60), int64(90)
	for _, c := range []struct {
		register, status *int64
		want             int64
		none             bool
	}{
		{&sixty, &ninety, 180, false},
		{nil, &ninety, 270, false},
		{&sixty, nil, 180, false},
		{nil, nil, 0, true},
	} {
		got := staleAfter(c.register, c.status)
		if (got == nil) != c.none || got != nil && *got != c.want {
			t.Errorf("staleAfter(%v, %v) = %v, want %d (none %v)", c.register, c.status, got, c.want, c.none)
		}
	}
}

// A language's snapshot is made on its first ask and answers every later
// ask, with the store's lifetime as both its renewal and its bound.
func TestALanguagesSnapshotIsMadeOnce(t *testing.T) {
	req.Covers(t, "ENV-003")
	var p provenanceSnapshots
	p.ttl = 3
	de := p.of("de")
	if p.of("de") != de || p.of("en") == de || de.ttl != 3 || de.staleFor != 3 {
		t.Fatalf("snapshots %+v", p.byLang)
	}
}
