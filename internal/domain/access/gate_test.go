package access_test

import (
	"errors"
	"slices"
	"testing"

	"github.com/mavrovde/viafrei-api/internal/domain/access"
	"github.com/mavrovde/viafrei-api/internal/testkit/req"
)

// register mirrors the fictional families of the fixture set, one per
// licence class (docs/test-data.md).
var register = []access.Terms{
	{Family: "alpha", UseClasses: []access.UseClass{"consumer", "non_commercial", "commercial"}, Version: "v1"},
	{Family: "beta", UseClasses: []access.UseClass{"consumer", "non_commercial", "commercial"}, Version: "v1"},
	{Family: "gamma", UseClasses: []access.UseClass{"consumer"}, Version: "v1"},
	{Family: "delta", UseClasses: []access.UseClass{"consumer", "commercial"}, AcceptanceRequired: true, Version: "delta-terms-2"},
	{Family: "epsilon", UseClasses: nil, Version: "v1", HoldReason: "no_api_terms"},
	{Family: "zeta", UseClasses: []access.UseClass{"consumer", "non_commercial", "commercial"}, Version: "v1"},
	{Family: "eta", UseClasses: []access.UseClass{"consumer", "non_commercial", "commercial"}, Version: "v1", Audience: access.AudienceOwn},
}

var all = []string{"alpha", "beta", "gamma", "delta", "epsilon", "zeta", "eta"}

// pub is the audience of a key that is not one of ViaFrei's own; own is the
// audience of ViaFrei's own keys (the site's and the MCP server's).
const (
	pub = access.AudiencePublic
	own = access.AudienceOwn
)

func plan(use access.UseClass, sources ...string) access.Plan {
	return access.Plan{Name: "p", UseClass: use, Sources: sources}
}

func TestGateDefaultDeny(t *testing.T) {
	req.Covers(t, "SEC-030")
	g := access.NewGate(register, plan("commercial"), pub, nil, nil)
	if len(g.Allowed()) != 0 {
		t.Fatalf("a plan with no families may read %v", g.Allowed())
	}
	if g.Refused("not-in-register") != access.Unknown {
		t.Error("a family missing from the register is not refused as unknown")
	}
}

// One test per restricted family: the expected answers are written out here,
// never computed from the register the code reads.

func TestGateRestrictedPurposeFamily(t *testing.T) {
	req.Covers(t, "SEC-030")
	for use, want := range map[access.UseClass]access.Refusal{
		"consumer": access.Allowed, "non_commercial": access.UseClassForbidden, "commercial": access.UseClassForbidden,
	} {
		if got := access.NewGate(register, plan(use, all...), pub, nil, nil).Refused("gamma"); got != want {
			t.Errorf("gamma for %s: %q, want %q", use, got, want)
		}
	}
}

func TestGateTermsAcceptanceFamily(t *testing.T) {
	req.Covers(t, "SEC-030", "SEC-034")
	p := plan("commercial", all...)
	cases := []struct {
		name     string
		accepted []string
		want     access.Refusal
	}{
		{"none", nil, access.TermsNotAccepted},
		{"an older version", []string{"delta-terms-1"}, access.TermsNotAccepted},
		{"another family", []string{"alpha-terms-2"}, access.TermsNotAccepted},
		{"the current version", []string{"delta-terms-2"}, access.Allowed},
	}
	for _, c := range cases {
		if got := access.NewGate(register, p, own, c.accepted, nil).Refused("delta"); got != c.want {
			t.Errorf("%s: %q, want %q", c.name, got, c.want)
		}
		// A key that is not ViaFrei's own never reads a family whose terms
		// need accepting, whatever the request accepts, and is not told
		// that an acceptance is what it lacks (api#111 K5, B1 to B3).
		for _, aud := range []access.Audience{pub, ""} {
			if got := access.NewGate(register, p, aud, c.accepted, nil).Refused("delta"); got != access.OwnAudienceOnly {
				t.Errorf("%s as a key of audience %q: %q, want %q", c.name, aud, got, access.OwnAudienceOnly)
			}
		}
	}
	accepted := []string{"delta-terms-2"}
	if got := access.NewGate(register, plan("non_commercial", all...), own, accepted, nil).Refused("delta"); got != access.UseClassForbidden {
		t.Errorf("acceptance must not lift a use-class refusal: %q", got)
	}
	// The rule is about the terms, not the family's audience: an own key
	// reads a public family without terms as before.
	if got := access.NewGate(register, p, own, nil, nil).Refused("alpha"); got != access.Allowed {
		t.Errorf("alpha for an own key: %q", got)
	}
}

func TestGateHeldFamily(t *testing.T) {
	req.Covers(t, "SEC-030")
	for _, use := range access.UseClasses {
		for _, aud := range []access.Audience{pub, access.AudienceOwn} {
			if got := access.NewGate(register, plan(use, all...), aud, nil, nil).Refused("epsilon"); got != access.Held {
				t.Errorf("epsilon for %s/%s: %q", use, aud, got)
			}
		}
	}
}

func TestGateOwnAudienceFamily(t *testing.T) {
	req.Covers(t, "SEC-030")
	cases := []struct {
		key  access.Audience
		want access.Refusal
	}{
		{access.AudienceOwn, access.Allowed},
		{access.AudiencePublic, access.OwnAudienceOnly},
		{"", access.OwnAudienceOnly},         // a key that names none is public
		{"internal", access.OwnAudienceOnly}, // and so is one that names an unknown audience
	}
	for _, c := range cases {
		if got := access.NewGate(register, plan("consumer", all...), c.key, nil, nil).Refused("eta"); got != c.want {
			t.Errorf("eta for key audience %q: %q, want %q", c.key, got, c.want)
		}
	}
	// A public family is read by an own key as by any other.
	if got := access.NewGate(register, plan("consumer", all...), access.AudienceOwn, nil, nil).Refused("alpha"); got != access.Allowed {
		t.Errorf("alpha for an own key: %q", got)
	}
}

// TestGateOrder holds the order of the rules: each family below breaks two
// rules, and the refusal names the earlier one.
func TestGateOrder(t *testing.T) {
	req.Covers(t, "SEC-030")
	reg := []access.Terms{
		{Family: "dis-held", HoldReason: "x", UseClasses: access.UseClasses},
		{Family: "held-own", HoldReason: "x", Audience: access.AudienceOwn, UseClasses: access.UseClasses},
		{Family: "own-plan", Audience: access.AudienceOwn, UseClasses: access.UseClasses},
		{Family: "plan-use", UseClasses: []access.UseClass{"commercial"}},
		{Family: "use-terms", UseClasses: []access.UseClass{"commercial"}, AcceptanceRequired: true, Version: "v1"},
	}
	p := plan("consumer", "dis-held", "held-own", "use-terms")
	g := access.NewGate(reg, p, pub, nil, []string{"dis-held"})
	for fam, want := range map[string]access.Refusal{
		"dis-held": access.Disabled, "held-own": access.Held, "own-plan": access.OwnAudienceOnly,
		"plan-use": access.NotInPlan, "use-terms": access.OwnAudienceOnly,
	} {
		if got := g.Refused(fam); got != want {
			t.Errorf("%s: %q, want %q", fam, got, want)
		}
	}
	// For an own key the terms rule comes after the use class.
	if got := access.NewGate(reg, p, own, nil, nil).Refused("use-terms"); got != access.UseClassForbidden {
		t.Errorf("use-terms for an own key: %q, want %q", got, access.UseClassForbidden)
	}
	// A family outside the plan whose terms need accepting is refused to a
	// public key by its audience first.
	if got := access.NewGate(reg, plan("commercial"), pub, nil, nil).Refused("use-terms"); got != access.OwnAudienceOnly {
		t.Errorf("use-terms outside a public key's plan: %q, want %q", got, access.OwnAudienceOnly)
	}
	if got := access.NewGate(reg, plan("commercial"), own, nil, nil).Refused("use-terms"); got != access.NotInPlan {
		t.Errorf("use-terms outside an own key's plan: %q, want %q", got, access.NotInPlan)
	}
}

func TestRowPermitted(t *testing.T) {
	req.Covers(t, "SEC-030", "SEC-032")
	own, public := access.AudienceOwn, access.AudiencePublic
	cases := []struct {
		name         string
		displayClass string
		row          access.Audience
		hold         string
		key          access.Audience
		want         bool
	}{
		{"open public row, public key", "open", public, "", public, true},
		{"open public row, own key", "open", public, "", own, true},
		{"consumer_only row", "consumer_only", public, "", public, true},
		{"gated row (the gate decides the terms)", "gated", public, "", public, true},
		{"withheld row, public key", "withhold", public, "", public, false},
		{"withheld row, own key", "withhold", own, "", own, false},
		{"held row, own key", "open", own, "no_api_terms", own, false},
		{"held row, public key", "gated", public, "no_api_terms", public, false},
		{"own row, public key", "no_redistribution", own, "", public, false},
		{"own row, key naming none", "open", own, "", "", false},
		{"own row, own key", "no_redistribution", own, "", own, true},
		{"row naming no audience is public", "open", "", "", public, true},
	}
	for _, c := range cases {
		if got := access.RowPermitted(c.displayClass, c.row, c.hold, c.key); got != c.want {
			t.Errorf("%s: %v, want %v", c.name, got, c.want)
		}
	}
}

func FuzzRowPermitted(f *testing.F) {
	f.Add("open", "public", "", "public")
	f.Add("withhold", "own", "x", "own")
	f.Fuzz(func(t *testing.T, dc, row, hold, key string) {
		got := access.RowPermitted(dc, access.Audience(row), hold, access.Audience(key))
		want := dc != "withhold" && hold == "" && (row != "own" || key == "own")
		if got != want {
			t.Fatalf("RowPermitted(%q, %q, %q, %q) = %v", dc, row, hold, key, got)
		}
	})
}

func TestGateDisabledFamily(t *testing.T) {
	req.Covers(t, "SEC-030")
	g := access.NewGate(register, plan("consumer", all...), pub, nil, []string{"alpha"})
	if g.Refused("alpha") != access.Disabled || g.Permits("alpha") {
		t.Fatal("a disabled family is served")
	}
}

func TestGateFamilyOutsideThePlan(t *testing.T) {
	req.Covers(t, "SEC-030")
	g := access.NewGate(register, plan("consumer", "alpha"), pub, nil, nil)
	if g.Refused("zeta") != access.NotInPlan {
		t.Fatal("a family outside the plan is served")
	}
}

func TestGateAllowedSet(t *testing.T) {
	req.Covers(t, "SEC-030")
	g := access.NewGate(register, plan("consumer", "zeta", "alpha", "gamma", "delta"), pub, nil, nil)
	if want := []string{"alpha", "gamma", "zeta"}; !slices.Equal(g.Allowed(), want) {
		t.Fatalf("allowed %v, want %v", g.Allowed(), want)
	}
	if g.Refused("alpha") != access.Allowed {
		t.Error("an allowed family reports a refusal")
	}
}

func TestPostCheck(t *testing.T) {
	req.Covers(t, "SEC-032")
	g := access.NewGate(register, plan("consumer", "alpha"), pub, nil, nil)
	if err := g.Check([]string{"alpha", "alpha"}); err != nil {
		t.Fatal(err)
	}
	if err := g.Check([]string{"alpha", "gamma"}); !errors.Is(err, access.ErrForbiddenItem) {
		t.Fatalf("a forbidden item passed the post-check: %v", err)
	}
}

func TestAnswer(t *testing.T) {
	req.Covers(t, "SEC-033")
	g := access.NewGate(register, plan("commercial", all...), pub, nil, nil)
	got, partial, err := g.Answer([]string{"alpha", "gamma"})
	if err != nil || !partial || !slices.Equal(got, []string{"alpha"}) {
		t.Errorf("partial answer: %v %v %v", got, partial, err)
	}
	got, partial, err = g.Answer([]string{"alpha", "zeta"})
	if err != nil || partial || len(got) != 2 {
		t.Errorf("full answer: %v %v %v", got, partial, err)
	}
	if _, _, err := g.Answer([]string{"gamma", "epsilon"}); !errors.Is(err, access.ErrNonePermitted) {
		t.Errorf("none permitted: %v", err)
	}
	o := access.NewGate(register, plan("commercial", all...), own, nil, nil)
	if _, _, err := o.Answer([]string{"delta"}); !errors.Is(err, access.ErrTermsNotAccepted) {
		t.Errorf("terms only: %v", err)
	}
	if _, _, err := o.Answer([]string{"delta", "gamma"}); !errors.Is(err, access.ErrNonePermitted) {
		t.Errorf("terms and use class: %v", err)
	}
	// A public key is not told that an acceptance is all it lacks.
	if _, _, err := g.Answer([]string{"delta"}); !errors.Is(err, access.ErrNonePermitted) || errors.Is(err, access.ErrTermsNotAccepted) {
		t.Errorf("terms only, as a public key: %v", err)
	}
	if _, _, err := g.Answer(nil); !errors.Is(err, access.ErrNonePermitted) {
		t.Errorf("nothing answering: %v", err)
	}
}

func TestAnsweringIsTheDomainsFamiliesSorted(t *testing.T) {
	req.Covers(t, "SEC-032")
	reg := []access.Terms{{Family: "zeta", Domain: "energy"}, {Family: "beta", Domain: "parking"}, {Family: "alpha", Domain: "energy"}}
	if got := access.Answering(reg, "energy"); !slices.Equal(got, []string{"alpha", "zeta"}) {
		t.Errorf("Answering energy = %v", got)
	}
	if got := access.Answering(reg, "places"); len(got) != 0 {
		t.Errorf("Answering places = %v", got)
	}
}

func TestPendingIsTermsOnly(t *testing.T) {
	req.Covers(t, "SEC-030")
	g := access.NewGate(register, plan("commercial", "alpha", "gamma", "delta", "epsilon"), own, nil, nil)
	if got := g.Pending(all); !slices.Equal(got, []string{"delta"}) {
		t.Errorf("Pending = %v, want only the family waiting for acceptance", got)
	}
	// Nothing waits for a public key's acceptance: none is offered to it.
	if got := access.NewGate(register, plan("commercial", "alpha", "gamma", "delta", "epsilon"), pub, nil, nil).Pending(all); len(got) != 0 {
		t.Errorf("Pending for a public key = %v", got)
	}
	accepted := access.NewGate(register, plan("commercial", "delta"), own, []string{"delta-terms-2"}, nil)
	if got := accepted.Pending(all); len(got) != 0 {
		t.Errorf("Pending after acceptance = %v", got)
	}
}

// TestGateUnreviewedFamily: a family whose terms grant no use class is never
// served; a source list names it to ViaFrei's own keys alone.
func TestGateUnreviewedFamily(t *testing.T) {
	req.Covers(t, "SEC-030")
	reg := []access.Terms{
		{Family: "open", UseClasses: access.UseClasses},
		{Family: "unrev"},
		{Family: "unrev-held", HoldReason: "x"},
	}
	fams := []string{"open", "unrev", "unrev-held", "missing"}
	for _, aud := range []access.Audience{pub, access.AudienceOwn} {
		g := access.NewGate(reg, plan("consumer", "open", "unrev", "unrev-held"), aud, nil, nil)
		if got := g.Refused("unrev"); got != access.Unreviewed {
			t.Errorf("unrev for %s: %q", aud, got)
		}
		want := []string(nil)
		if aud == access.AudienceOwn {
			want = []string{"unrev"}
		}
		if got := g.Catalogued(fams); !slices.Equal(got, want) {
			t.Errorf("catalogued for %s: %v, want %v", aud, got, want)
		}
	}
}

// TestSwitchedOffAreTheDisabledFamilies (api#111 K5, B9): the families an
// instance switched off are told apart from every other refusal, for any
// key, so an answer can say that their data is unavailable.
func TestSwitchedOffAreTheDisabledFamilies(t *testing.T) {
	req.Covers(t, "SEC-030")
	for _, aud := range []access.Audience{pub, own} {
		g := access.NewGate(register, plan("commercial", all...), aud, []string{"delta-terms-2"}, []string{"delta", "zeta"})
		if got := g.SwitchedOff(all); !slices.Equal(got, []string{"delta", "zeta"}) {
			t.Errorf("%s: switched off %v, want delta and zeta", aud, got)
		}
		if got := g.SwitchedOff([]string{"alpha", "gamma", "epsilon", "eta"}); len(got) != 0 {
			t.Errorf("%s: a refusal for another reason is told as switched off: %v", aud, got)
		}
		if g.Permits("delta") || len(g.Pending(all)) != 0 {
			t.Errorf("%s: a switched-off family is read or waits for an acceptance", aud)
		}
	}
	if got := access.NewGate(register, plan("commercial", all...), own, nil, nil).SwitchedOff(all); len(got) != 0 {
		t.Errorf("nothing is switched off, yet %v", got)
	}
	// Only the plan's families: a key whose plan does not carry a
	// switched-off family is refused it as disabled all the same, and is
	// told nothing of the switch.
	without := access.NewGate(register, plan("commercial", "alpha", "zeta"), own, nil, []string{"delta", "zeta"})
	if got := without.SwitchedOff(all); !slices.Equal(got, []string{"zeta"}) || without.Refused("delta") != access.Disabled {
		t.Errorf("a plan without delta: switched off %v, delta refused as %q", got, without.Refused("delta"))
	}
}

// TestDeniedIsTheDisabledFamiliesAndWithTheSwitchEveryGatedOne (api#111 K5,
// B9): one switch denies every family whose terms need accepting, whatever
// families carry them, beside the families disabled by name; without it only
// those are denied, and the list handed in is never changed.
func TestDeniedIsTheDisabledFamiliesAndWithTheSwitchEveryGatedOne(t *testing.T) {
	req.Covers(t, "SEC-030")
	reg := append(slices.Clone(register), access.Terms{Family: "theta", UseClasses: access.UseClasses, AcceptanceRequired: true, Version: "delta-terms-2"})
	disabled := []string{"zeta", "delta"}
	if got := access.Denied(reg, disabled, false); !slices.Equal(got, []string{"zeta", "delta"}) {
		t.Errorf("without the switch: %v", got)
	}
	if got := access.Denied(reg, disabled, true); !slices.Equal(got, []string{"zeta", "delta", "theta"}) {
		t.Errorf("with the switch: %v, want the disabled ones and each gated family once", got)
	}
	if got := access.Denied(reg, nil, true); !slices.Equal(got, []string{"delta", "theta"}) {
		t.Errorf("the switch alone: %v", got)
	}
	if len(access.Denied(reg, nil, false)) != 0 || !slices.Equal(disabled, []string{"zeta", "delta"}) {
		t.Errorf("nothing switched: %v, the list handed in %v", access.Denied(reg, nil, false), disabled)
	}
	// The kept gates decide under the switch: an own key that accepted the
	// current terms reads the gated families without it and none with it,
	// where they are told as switched off, never as waiting for terms.
	accepted := []string{"delta-terms-2"}
	p := plan("commercial", "alpha", "delta", "theta")
	on := access.NewGates(nil).TermsGatedOff(false).For(reg, p, own, accepted)
	off := access.NewGates(nil).TermsGatedOff(true).For(reg, p, own, accepted)
	if !on.Permits("delta") || !on.Permits("theta") || len(on.SwitchedOff([]string{"delta", "theta"})) != 0 {
		t.Errorf("without the switch: allowed %v", on.Allowed())
	}
	if !slices.Equal(off.Allowed(), []string{"alpha"}) || !slices.Equal(off.SwitchedOff([]string{"alpha", "delta", "theta"}), []string{"delta", "theta"}) {
		t.Errorf("with the switch: allowed %v, switched off %v", off.Allowed(), off.SwitchedOff([]string{"alpha", "delta", "theta"}))
	}
	if pending := access.NewGates(nil).TermsGatedOff(true).For(reg, p, own, nil).Pending([]string{"delta", "theta"}); len(pending) != 0 {
		t.Errorf("with the switch, terms are still waited for: %v", pending)
	}
}

// TestAPlanOfEverySource: "*" alone in the site's or the MCP server's own plan
// includes every family of the register, and every other rule decides as for
// a family named; anywhere else it grants nothing.
func TestAPlanOfEverySource(t *testing.T) {
	req.Covers(t, "SEC-030")
	reg := append(slices.Clone(register), access.Terms{Family: "unreviewed"})
	named := append(slices.Clone(all), "unreviewed")
	for _, name := range []string{"site", "mcp"} {
		p := access.Plan{Name: name, UseClass: "consumer", Sources: []string{access.EverySource}}
		if !p.Every() {
			t.Errorf("%s is no plan of every source", name)
		}
		every := access.NewGate(reg, p, own, nil, []string{"zeta"})
		p.Sources = named
		same := access.NewGate(reg, p, own, nil, []string{"zeta"})
		for _, f := range append(slices.Clone(named), "missing", access.EverySource) {
			if every.Refused(f) != same.Refused(f) {
				t.Errorf("%s, %s: %q, named %q", name, f, every.Refused(f), same.Refused(f))
			}
		}
		if got := every.Allowed(); !slices.Equal(got, []string{"alpha", "beta", "eta", "gamma"}) {
			t.Errorf("%s may read %v", name, got)
		}
		if got := every.SwitchedOff(named); !slices.Equal(got, []string{"zeta"}) {
			t.Errorf("%s: switched off %v", name, got)
		}
	}
	for what, c := range map[string]struct {
		name     string
		audience access.Audience
		sources  []string
	}{
		"another plan":         {"partner", own, []string{"*"}},
		"a public key":         {"site", pub, []string{"*"}},
		"beside a name":        {"site", own, []string{"*", "missing"}},
		"twice":                {"site", own, []string{"*", "*"}},
		"a misspelt value":     {"site", own, []string{"**"}},
		"a word":               {"mcp", own, []string{"all"}},
		"with a space":         {"mcp", own, []string{" *"}},
		"a misspelt plan name": {"Site", own, []string{"*"}},
		"nothing":              {"site", own, nil},
	} {
		if got := access.NewGate(reg, access.Plan{Name: c.name, UseClass: "consumer", Sources: c.sources}, c.audience, nil, nil).Allowed(); len(got) != 0 {
			t.Errorf("%s may read %v", what, got)
		}
	}
	// The kept gates tell the two apart as well.
	gates := access.NewGates(nil)
	star := access.Plan{Name: "site", UseClass: "consumer", Sources: []string{"*"}}
	partner := star
	partner.Name = "partner"
	if a, b := gates.For(reg, star, own, nil).Allowed(), gates.For(reg, partner, own, nil).Allowed(); len(a) == 0 || len(b) != 0 {
		t.Errorf("kept gates: site %v, partner %v", a, b)
	}
}

func TestWithRowsKeepsTheNamedFirstAndSortsTheOthers(t *testing.T) {
	reg := []access.Terms{{Family: "z", Rows: []string{"works"}}, {Family: "b", Rows: []string{"other"}}, {Family: "n", Rows: []string{"works"}}, {Family: "a", Rows: []string{"other", "works"}}, {Family: "c"}}
	named := []string{"n", "gone"}
	if got := access.WithRows(named, reg, "works"); !slices.Equal(got, []string{"n", "gone", "a", "z"}) || !slices.Equal(named, []string{"n", "gone"}) {
		t.Errorf("%v, named %v", got, named)
	}
}

// TestOpenIsEveryKeyEveryUseNoTermsNoHold: each term that restricts closes it.
func TestOpenIsEveryKeyEveryUseNoTermsNoHold(t *testing.T) {
	all := []access.UseClass{"consumer", "non_commercial", "commercial"}
	if !(access.Terms{Audience: access.AudiencePublic, UseClasses: all}).Open() {
		t.Error("an open source is not")
	}
	for name, v := range map[string]access.Terms{
		"held": {Audience: access.AudiencePublic, UseClasses: all, HoldReason: "x"}, "own": {Audience: access.AudienceOwn, UseClasses: all},
		"terms": {Audience: access.AudiencePublic, UseClasses: all, AcceptanceRequired: true}, "use": {Audience: access.AudiencePublic, UseClasses: all[:2]}, "none": {}} {
		if v.Open() {
			t.Errorf("%s: open", name)
		}
	}
}
