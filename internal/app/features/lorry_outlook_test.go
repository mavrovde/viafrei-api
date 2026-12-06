package features_test

import (
	"context"
	"errors"
	"slices"
	"testing"

	"github.com/mavrovde/viafrei-api/internal/domain/access"
	"github.com/mavrovde/viafrei-api/internal/testkit/req"
)

// The lorry-ban outlook reads no storage: it is the curated rules' calendar
// at the service's clock, attributed to the rules families the key may read,
// and refused to a key that may read none of them.
func TestTheLorryBanOutlookIsTheRulesCalendarAttributedToTheRulesFamilies(t *testing.T) {
	req.Covers(t, "FR-RULES-001", "SEC-030")
	f := &wxFake{}
	o, a, err := wxService(f).LorryBanOutlook(context.Background(), key("commercial", []access.Scope{"rules"}, "k1", "w1"), []string{"09"}, 7)
	if err != nil {
		t.Fatal(err)
	}
	if a.Partial || !a.At.Equal(now) || !slices.Equal(names(a.Families), []string{"k1"}) || f.readCalls != 0 {
		t.Errorf("answer %+v, %d reads", a, f.readCalls)
	}
	if o.Next == nil || o.Summer == nil {
		t.Errorf("outlook %+v", o)
	}
	full := key("commercial", []access.Scope{"rules"}, "k1")
	for name, c := range map[string]struct {
		f    *wxFake
		k    access.Record
		want error
	}{
		"register":   {&wxFake{fake: &fake{regErr: errStore}}, full, errStore},
		"none":       {&wxFake{}, key("commercial", []access.Scope{"rules"}, "w1"), access.ErrNonePermitted},
		"provenance": {&wxFake{fake: &fake{provErr: errStore}}, full, errStore},
	} {
		if _, _, err := wxService(c.f).LorryBanOutlook(context.Background(), c.k, []string{"09"}, 7); !errors.Is(err, c.want) {
			t.Errorf("%s: %v, want %v", name, err, c.want)
		}
	}
}
