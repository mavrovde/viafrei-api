package access_test

import (
	"fmt"
	"slices"
	"sync"
	"testing"

	"github.com/mavrovde/viafrei-api/internal/domain/access"
	"github.com/mavrovde/viafrei-api/internal/testkit/req"
)

// sameGate reports how two gates differ for every family of the register
// and one it does not hold; "" when they decide alike.
func sameGate(a, b access.Gate) string {
	if !slices.Equal(a.Allowed(), b.Allowed()) {
		return fmt.Sprintf("allowed %v vs %v", a.Allowed(), b.Allowed())
	}
	for _, f := range append(slices.Clone(all), "unlisted") {
		if a.Refused(f) != b.Refused(f) {
			return f + ": " + string(a.Refused(f)) + " vs " + string(b.Refused(f))
		}
	}
	return ""
}

// A kept gate decides every family as a gate decided afresh does, over every
// combination of audience, use class, plan sources, acceptances and disabled
// families, asked in turn and asked again.
func TestAKeptGateDecidesAsAFreshOne(t *testing.T) {
	req.Covers(t, "SEC-030", "SEC-031", "SEC-034")
	audiences := []access.Audience{pub, access.AudienceOwn, ""}
	uses := []access.UseClass{"consumer", "non_commercial", "commercial", "unknown"}
	sources := [][]string{nil, all, {"alpha", "delta"}, {"delta", "eta", "epsilon"}, {"gamma", "zeta", "unlisted"}}
	accepts := [][]string{nil, {"delta-terms-2"}, {"delta-terms-1"}, {"v1", "delta-terms-2", "other"}}
	disableds := [][]string{nil, {"alpha"}, {"delta", "eta"}}
	for _, disabled := range disableds {
		gates := access.NewGates(disabled)
		for range 2 {
			for _, aud := range audiences {
				for _, use := range uses {
					for _, src := range sources {
						for _, acc := range accepts {
							p := plan(use, src...)
							want := access.NewGate(register, p, aud, acc, disabled)
							if d := sameGate(gates.For(register, p, aud, acc), want); d != "" {
								t.Fatalf("disabled %v, %s %s %v %v: %s", disabled, aud, use, src, acc, d)
							}
						}
					}
				}
			}
		}
	}
}

// Any change to the register drops the kept gates: the next gate is decided
// on the changed register, and changing it back decides on the first again.
func TestAChangedRegisterDropsTheKeptGates(t *testing.T) {
	req.Covers(t, "SEC-030", "SEC-031")
	gates := access.NewGates(nil)
	p := plan("consumer", all...)
	accepted := []string{"delta-terms-2"}
	before := gates.For(register, p, own, accepted)
	if !before.Permits("alpha") || !before.Permits("delta") {
		t.Fatal("the first gate does not permit alpha and delta")
	}
	changes := map[string]func([]access.Terms){
		"held":       func(r []access.Terms) { r[0].HoldReason = "no_api_terms" },
		"use class":  func(r []access.Terms) { r[0].UseClasses[0] = "commercial" },
		"new terms":  func(r []access.Terms) { r[3].Version = "delta-terms-3" },
		"accept":     func(r []access.Terms) { r[0].AcceptanceRequired = true },
		"unreviewed": func(r []access.Terms) { r[0].UseClasses = nil },
	}
	for name, change := range changes {
		changed := slices.Clone(register)
		for i := range changed {
			changed[i].UseClasses = slices.Clone(changed[i].UseClasses)
		}
		change(changed)
		got := gates.For(changed, p, own, accepted)
		if d := sameGate(got, access.NewGate(changed, p, own, accepted, nil)); d != "" {
			t.Errorf("%s: the gate after the change was not decided again: %s", name, d)
		}
		if d := sameGate(got, before); d == "" {
			t.Errorf("%s: the change did not change the gate, so it proves nothing", name)
		}
		if d := sameGate(gates.For(register, p, own, accepted), before); d != "" {
			t.Errorf("%s: the register changed back is not decided as before: %s", name, d)
		}
	}
	// A family made ViaFrei's own changes a public key's gate (an own key
	// reads it either way).
	public := gates.For(register, p, pub, accepted)
	owned := slices.Clone(register)
	owned[0].Audience = access.AudienceOwn
	got := gates.For(owned, p, pub, accepted)
	if d := sameGate(got, access.NewGate(owned, p, pub, accepted, nil)); d != "" {
		t.Errorf("own: the gate after the change was not decided again: %s", d)
	}
	if d := sameGate(got, public); d == "" {
		t.Error("own: the change did not change the gate, so it proves nothing")
	}
	removed := gates.For(register[1:], p, own, accepted)
	if removed.Permits("alpha") || removed.Refused("alpha") != access.Unknown {
		t.Error("a family gone from the register is still decided as before")
	}
}

// A kept gate does not change when the register it was asked with does: the
// gates keep their own copy.
func TestAKeptGateHoldsItsOwnRegister(t *testing.T) {
	req.Covers(t, "SEC-030")
	gates := access.NewGates([]string{"beta"})
	reg := slices.Clone(register)
	reg[0].UseClasses = slices.Clone(reg[0].UseClasses)
	p := plan("consumer", all...)
	first := gates.For(reg, p, pub, nil)
	reg[0].UseClasses[0] = "commercial"
	reg[0].UseClasses = reg[0].UseClasses[:1]
	again := gates.For(slices.Clone(register), p, pub, nil)
	if d := sameGate(again, first); d != "" {
		t.Fatalf("the kept register changed with the caller's: %s", d)
	}
	if again.Permits("beta") {
		t.Fatal("a disabled family is permitted")
	}
}

// Gates asked at once from many goroutines, with mixed profiles and a
// register that keeps changing back and forth, answer every one of them with
// the gate a fresh decision gives.
func TestGatesAskedAtOnceDecideAsAFreshGate(t *testing.T) {
	req.Covers(t, "SEC-030", "SEC-031")
	changed := slices.Clone(register)
	changed[0].HoldReason = "no_api_terms"
	registers := [][]access.Terms{register, changed}
	profiles := []struct {
		p   access.Plan
		aud access.Audience
		acc []string
	}{
		{plan("consumer", all...), pub, nil},
		{plan("consumer", all...), pub, []string{"delta-terms-2"}},
		{plan("commercial", "alpha", "delta"), access.AudienceOwn, []string{"delta-terms-2"}},
		{plan("non_commercial", "beta", "eta"), access.AudienceOwn, nil},
	}
	gates := access.NewGates([]string{"zeta"})
	var wg sync.WaitGroup
	errs := make(chan string, 16*64)
	for w := range 16 {
		wg.Go(func() {
			for i := range 64 {
				reg := registers[(w+i)%2]
				pr := profiles[(w*7+i)%len(profiles)]
				want := access.NewGate(reg, pr.p, pr.aud, pr.acc, []string{"zeta"})
				if d := sameGate(gates.For(reg, pr.p, pr.aud, pr.acc), want); d != "" {
					errs <- d
				}
			}
		})
	}
	wg.Wait()
	close(errs)
	for d := range errs {
		t.Error(d)
	}
}
