package access

import (
	"slices"
	"strconv"
	"strings"
	"sync"
)

// Gates keeps the gate of each key profile for the register it was decided
// on, so a request reuses its profile's gate instead of deciding every
// family of the register again. Decided for every request, the gate was a
// tenth of a one-CPU instance's time under load, most of it in requests
// that admission then refused.
//
// A gate is reused only while the register is equal, term for term, to the
// one it was decided on: any change to the register drops every kept gate.
// The kept gates are bounded without a setting: a profile is a key's plan
// and audience, which the key records hold, and the terms versions the
// request accepted among those the register asks to be accepted, so a
// request cannot add profiles by what it sends.
type Gates struct {
	disabled []string
	// termsGatedOff also denies every family whose terms need accepting
	// (Denied).
	termsGatedOff bool

	mu        sync.Mutex
	register  []Terms
	byProfile map[string]Gate
}

// NewGates keeps gates that also deny the disabled families.
func NewGates(disabled []string) *Gates {
	return &Gates{disabled: slices.Clone(disabled), byProfile: map[string]Gate{}}
}

// TermsGatedOff makes the gates also deny every family whose terms a person
// must accept (sources.terms_gated_off), and returns them. It is called
// once, before the first gate is asked for.
func (c *Gates) TermsGatedOff(off bool) *Gates {
	c.termsGatedOff = off
	return c
}

// For is the gate NewGate decides for register and the key's profile.
func (c *Gates) For(register []Terms, plan Plan, audience Audience, accepted []string) Gate {
	key := profileKey(register, plan, audience, accepted)
	c.mu.Lock()
	defer c.mu.Unlock()
	if !slices.EqualFunc(c.register, register, sameTerms) {
		c.register = cloneRegister(register)
		c.byProfile = map[string]Gate{}
	}
	if g, ok := c.byProfile[key]; ok {
		return g
	}
	g := NewGate(c.register, plan, audience, accepted, Denied(c.register, c.disabled, c.termsGatedOff))
	c.byProfile[key] = g
	return g
}

// profileKey names what a gate's decisions depend on besides the register
// and the disabled families: the audience, the plan's use class and sources
// (and whether they are every source, which the plan's name decides too),
// and which acceptance-required terms of the register the request accepted.
// Each part is written with its length, so no two profiles share a key.
func profileKey(register []Terms, plan Plan, audience Audience, accepted []string) string {
	var b strings.Builder
	part := func(s string) {
		b.WriteString(strconv.Itoa(len(s)))
		b.WriteByte(':')
		b.WriteString(s)
	}
	part(string(audience))
	part(string(plan.UseClass))
	b.WriteString(strconv.FormatBool(plan.Every()))
	b.WriteString(strconv.Itoa(len(plan.Sources)))
	b.WriteByte('|')
	for _, s := range plan.Sources {
		part(s)
	}
	b.WriteByte('|')
	for i, t := range register {
		if t.AcceptanceRequired && slices.Contains(accepted, t.Version) {
			b.WriteString(strconv.Itoa(i))
			b.WriteByte(',')
		}
	}
	return b.String()
}

// sameTerms reports whether two terms are equal in every field.
func sameTerms(a, b Terms) bool {
	return a.Family == b.Family && a.Domain == b.Domain &&
		slices.Equal(a.UseClasses, b.UseClasses) &&
		a.AcceptanceRequired == b.AcceptanceRequired && a.Version == b.Version &&
		a.Audience == b.Audience && a.HoldReason == b.HoldReason && slices.Equal(a.Rows, b.Rows)
}

// cloneRegister copies a register with its use-class lists, so the kept
// copy cannot change under the gates decided on it.
func cloneRegister(register []Terms) []Terms {
	out := slices.Clone(register)
	for i := range out {
		out[i].UseClasses = slices.Clone(out[i].UseClasses)
		out[i].Rows = slices.Clone(out[i].Rows)
	}
	return out
}
