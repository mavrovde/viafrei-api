package auth_test

import (
	"bytes"
	"context"
	"errors"
	"strings"
	"testing"
	"testing/iotest"
	"time"

	"github.com/mavrovde/viafrei-api/internal/app/auth"
	"github.com/mavrovde/viafrei-api/internal/app/metering"
	"github.com/mavrovde/viafrei-api/internal/domain/access"
	"github.com/mavrovde/viafrei-api/internal/testkit/req"
)

// fakeLedger records every lifecycle write.
type fakeLedger struct {
	fakeStore
	changes []auth.Change
	plans   []access.Plan
	issued  []access.Record
	rotated []time.Time
	moved   []string
	before  []time.Time
	kept    []int
	err     error
}

func (l *fakeLedger) note(c auth.Change) error {
	l.changes = append(l.changes, c)
	return l.err
}

func (l *fakeLedger) PutPlan(_ context.Context, c auth.Change, p access.Plan) error {
	l.plans = append(l.plans, p)
	return l.note(c)
}

func (l *fakeLedger) Issue(_ context.Context, c auth.Change, r access.Record, _, _ string) error {
	l.issued = append(l.issued, r)
	return l.note(c)
}

func (l *fakeLedger) Rotate(_ context.Context, c auth.Change, _ []byte, until time.Time) error {
	l.rotated = append(l.rotated, until)
	return l.note(c)
}

func (l *fakeLedger) Revoke(_ context.Context, c auth.Change) error { return l.note(c) }

func (l *fakeLedger) Move(_ context.Context, c auth.Change, plan string) error {
	l.moved = append(l.moved, plan)
	return l.note(c)
}

func (l *fakeLedger) PruneAudit(_ context.Context, c auth.Change, before time.Time) (int64, error) {
	l.before = append(l.before, before)
	return 3, l.note(c)
}

func (l *fakeLedger) PruneUsage(_ context.Context, c auth.Change, keepDays int) (int64, error) {
	l.kept = append(l.kept, keepDays)
	return 5, l.note(c)
}

func (l *fakeLedger) Usage(_ context.Context, id string, since time.Time) ([]metering.Row, error) {
	l.before = append(l.before, since)
	return []metering.Row{{Key: id}}, l.err
}

func (l *fakeLedger) KeyList(context.Context) ([]auth.KeyView, error) {
	return []auth.KeyView{{ID: "abcdefghij"}}, l.err
}

func (l *fakeLedger) PlanList(context.Context) ([]access.Plan, error) {
	return []access.Plan{{Name: "standard"}}, l.err
}

func (l *fakeLedger) AuditList(_ context.Context, limit int) ([]auth.AuditEntry, error) {
	l.kept = append(l.kept, limit)
	return []auth.AuditEntry{{Change: auth.Change{Action: auth.ActionIssue}}}, l.err
}

func newKeys(l *fakeLedger) *auth.Keys {
	return auth.NewKeys(settings(), l, nil, func() time.Time { return t0 })
}

func TestIssueAudience(t *testing.T) {
	req.Covers(t, "SEC-012", "SEC-030")
	l := &fakeLedger{}
	k := newKeys(l)
	ctx := context.Background()
	if _, err := k.Issue(ctx, "standard", "l", "c", 0, "o"); err != nil {
		t.Fatal(err)
	}
	if _, err := k.IssueAs(ctx, access.AudienceOwn, "standard", "l", "c", 0, "o"); err != nil {
		t.Fatal(err)
	}
	if _, err := k.IssueAs(ctx, access.AudiencePublic, "standard", "l", "c", 0, "o"); err != nil {
		t.Fatal(err)
	}
	if len(l.issued) != 3 || l.issued[0].Audience != access.AudiencePublic || l.issued[1].Audience != access.AudienceOwn ||
		l.issued[2].Audience != access.AudiencePublic {
		t.Fatalf("audiences stored: %+v", l.issued)
	}
	for _, a := range []access.Audience{"", "internal", "OWN"} {
		if _, err := k.IssueAs(ctx, a, "standard", "l", "c", 0, "o"); !errors.Is(err, auth.ErrInput) {
			t.Errorf("audience %q: %v", a, err)
		}
	}
	if len(l.issued) != 3 {
		t.Error("a refused audience reached the ledger")
	}
}

func TestIssue(t *testing.T) {
	req.Covers(t, "SEC-040", "SEC-010", "SEC-012")
	l := &fakeLedger{}
	k := newKeys(l)
	ctx := context.Background()
	key, err := k.Issue(ctx, "standard", "label", "ops@example.test", 0, "operator")
	if err != nil {
		t.Fatal(err)
	}
	if len(l.issued) != 1 || !l.issued[0].ExpiresAt.Equal(t0.Add(365*24*time.Hour)) {
		t.Fatalf("default expiry not applied: %+v", l.issued)
	}
	r := l.issued[0]
	if !bytes.Equal(r.MAC, access.MAC(pepper, key.ID, key.Secret)) || bytes.Contains(r.MAC, []byte(key.Secret)) {
		t.Fatal("the stored value is not the MAC of the secret")
	}
	if c := l.changes[0]; c.Action != auth.ActionIssue || c.KeyID != key.ID || c.Actor != "operator" || !c.At.Equal(t0) {
		t.Fatalf("audit %+v", c)
	}
	if _, err := k.Issue(ctx, "standard", "l", "c", 48*time.Hour, "o"); err != nil || !l.issued[1].ExpiresAt.Equal(t0.Add(48*time.Hour)) {
		t.Fatalf("explicit expiry: %v", err)
	}
	for name, exp := range map[string]time.Duration{"too long": 1096 * 24 * time.Hour, "too short": time.Hour, "negative": -time.Hour} {
		if _, err := k.Issue(ctx, "standard", "l", "c", exp, "o"); !errors.Is(err, auth.ErrInput) {
			t.Errorf("%s: %v", name, err)
		}
	}
	for name, args := range map[string][4]string{
		"no plan": {"", "l", "c", "o"}, "no label": {"p", "", "c", "o"}, "no contact": {"p", "l", " ", "o"},
		"no actor": {"p", "l", "c", ""}, "long label": {"p", strings.Repeat("x", 201), "c", "o"},
	} {
		if _, err := k.Issue(ctx, args[0], args[1], args[2], 0, args[3]); !errors.Is(err, auth.ErrInput) {
			t.Errorf("%s: %v", name, err)
		}
	}
	// The bounds are inclusive: the shortest and longest expiry and a text
	// of exactly the limit are accepted.
	for name, exp := range map[string]time.Duration{"shortest": 24 * time.Hour, "longest": 1095 * 24 * time.Hour} {
		if _, err := k.Issue(ctx, "standard", "l", "c", exp, "o"); err != nil {
			t.Errorf("%s expiry refused: %v", name, err)
		}
	}
	if _, err := k.Issue(ctx, "standard", strings.Repeat("x", 200), "c", 0, "o"); err != nil {
		t.Errorf("a label of exactly 200 characters refused: %v", err)
	}
	l.err = errors.New("refused")
	if _, err := k.Issue(ctx, "p", "l", "c", 0, "o"); err == nil {
		t.Error("a store refusal is lost")
	}
	broken := auth.NewKeys(settings(), l, iotest.ErrReader(errors.New("no entropy")), nil)
	if _, err := broken.Issue(ctx, "p", "l", "c", 0, "o"); err == nil {
		t.Error("a random-source fault is lost")
	}
}

func TestRotate(t *testing.T) {
	req.Covers(t, "SEC-041", "SEC-044")
	l := &fakeLedger{}
	k := newKeys(l)
	ctx := context.Background()
	old := issue(t, &l.fakeStore, t0.Add(time.Hour))
	key, err := k.Rotate(ctx, old.ID, "operator")
	if err != nil {
		t.Fatal(err)
	}
	if key.ID != old.ID || key.Secret == old.Secret || !l.rotated[0].Equal(t0.Add(7*24*time.Hour)) {
		t.Fatalf("rotation %+v until %v", key, l.rotated)
	}
	if l.changes[0].Action != auth.ActionRotate {
		t.Fatal("no audit record")
	}
	if _, err := k.Rotate(ctx, "nosuchkey0", "o"); !errors.Is(err, auth.ErrUnknown) {
		t.Errorf("unknown key: %v", err)
	}
	if _, err := k.Rotate(ctx, old.ID, ""); !errors.Is(err, auth.ErrInput) {
		t.Errorf("no actor: %v", err)
	}
	expired := issue(t, &l.fakeStore, t0)
	if _, err := k.Rotate(ctx, expired.ID, "o"); !errors.Is(err, auth.ErrInput) {
		t.Errorf("expired key: %v", err)
	}
	revoked := issue(t, &l.fakeStore, t0.Add(time.Hour))
	r := l.keys[revoked.ID]
	r.RevokedAt = &t0
	l.keys[revoked.ID] = r
	if _, err := k.Rotate(ctx, revoked.ID, "o"); !errors.Is(err, auth.ErrInput) {
		t.Errorf("revoked key: %v", err)
	}
	l.err = errors.New("refused")
	if _, err := k.Rotate(ctx, old.ID, "o"); err == nil {
		t.Error("a store refusal is lost")
	}
	broken := auth.NewKeys(settings(), l, iotest.ErrReader(errors.New("no entropy")), func() time.Time { return t0 })
	if _, err := broken.Rotate(ctx, old.ID, "o"); err == nil {
		t.Error("a random-source fault is lost")
	}
}

func TestLifecycleValidatesAndAudits(t *testing.T) {
	req.Covers(t, "SEC-044", "SEC-034", "SEC-021", "SEC-022")
	l := &fakeLedger{}
	k := newKeys(l)
	ctx := context.Background()
	good := access.Plan{Name: "pro", UseClass: "commercial", Tier: "standard", Scopes: []access.Scope{"roads"}, Sources: []string{"alpha"},
		Rate: 1, Burst: 100000, QuotaDay: 0, QuotaMonth: 0}
	if err := k.PutPlan(ctx, good, "o"); err != nil {
		t.Fatal(err)
	}
	if err := k.Revoke(ctx, "abcdefghij", "leaked", "o"); err != nil {
		t.Fatal(err)
	}
	every := func(name string, sources ...string) access.Plan {
		p := good
		p.Name, p.Sources = name, sources
		return p
	}
	if err := newKeys(&fakeLedger{}).PutPlan(ctx, every("mcp", "*"), "o"); err != nil {
		t.Fatal(err)
	}
	if err := k.Move(ctx, "abcdefghij", "pro", "o"); err != nil || l.moved[0] != "pro" {
		t.Fatal(err)
	}
	if n, err := k.Prune(ctx, "o"); err != nil || n != 3 || !l.before[0].Equal(t0.Add(-395*24*time.Hour)) {
		t.Fatalf("prune %d %v %v", n, err, l.before)
	}
	want := []string{auth.ActionPlan, auth.ActionRevoke, auth.ActionMove, auth.ActionPruned}
	for i, c := range l.changes {
		if c.Action != want[i] || c.Actor != "o" {
			t.Errorf("change %d: %+v", i, c)
		}
	}
	if l.changes[1].Reason != "leaked" {
		t.Error("revocation reason not audited")
	}
	bad := []struct {
		name string
		err  error
	}{
		{"plan no actor", k.PutPlan(ctx, good, "")},
		{"plan no name", k.PutPlan(ctx, access.Plan{UseClass: "consumer", Tier: "bulk"}, "o")},
		{"plan use class", k.PutPlan(ctx, access.Plan{Name: "x", UseClass: "everyone", Tier: "bulk"}, "o")},
		{"plan tier", k.PutPlan(ctx, access.Plan{Name: "x", UseClass: "consumer", Tier: "gold"}, "o")},
		{"plan scope", k.PutPlan(ctx, access.Plan{Name: "x", UseClass: "consumer", Tier: "bulk", Scopes: []access.Scope{"all"}}, "o")},
		{"plan every source of another plan", k.PutPlan(ctx, every("pro", "*"), "o")},
		{"plan every source and one more", k.PutPlan(ctx, every("site", "alpha", "*"), "o")},
		{"plan misspelt every source", k.PutPlan(ctx, every("site", "**"), "o")},
		{"plan source of another form", k.PutPlan(ctx, every("site", "alpha", "Beta"), "o")},
		{"plan no rate", k.PutPlan(ctx, withLimits(good, 0, 1, 0, 0), "o")},
		{"plan rate too high", k.PutPlan(ctx, withLimits(good, 100001, 1, 0, 0), "o")},
		{"plan no burst", k.PutPlan(ctx, withLimits(good, 1, 0, 0, 0), "o")},
		{"plan burst too high", k.PutPlan(ctx, withLimits(good, 1, 100001, 0, 0), "o")},
		{"plan negative day quota", k.PutPlan(ctx, withLimits(good, 1, 1, -1, 0), "o")},
		{"plan negative month quota", k.PutPlan(ctx, withLimits(good, 1, 1, 0, -1), "o")},
		{"prune usage no actor", func() error { _, err := k.PruneUsage(ctx, ""); return err }()},
		{"usage no window", func() error { _, err := k.Usage(ctx, "", 0); return err }()},
		{"revoke no reason", k.Revoke(ctx, "abcdefghij", "", "o")},
		{"move no plan", k.Move(ctx, "abcdefghij", "", "o")},
		{"prune no actor", func() error { _, err := k.Prune(ctx, ""); return err }()},
	}
	for _, b := range bad {
		if !errors.Is(b.err, auth.ErrInput) {
			t.Errorf("%s: %v", b.name, b.err)
		}
	}
}

func withLimits(p access.Plan, rate, burst int, day, month int64) access.Plan {
	p.Rate, p.Burst, p.QuotaDay, p.QuotaMonth = rate, burst, day, month
	return p
}

func TestUsageReadAndPrune(t *testing.T) {
	req.Covers(t, "RATE-014")
	l := &fakeLedger{}
	k := newKeys(l)
	ctx := context.Background()
	if err := k.PutPlan(ctx, access.Plan{Name: "p", UseClass: "consumer", Tier: "bulk", Rate: 100000, Burst: 1, QuotaDay: 9, QuotaMonth: 90}, "o"); err != nil {
		t.Fatalf("the upper rate bound and quotas refused: %v", err)
	}
	if n, err := k.PruneUsage(ctx, "o"); err != nil || n != 5 || l.kept[0] != 400 {
		t.Fatalf("prune usage %d %v %v", n, err, l.kept)
	}
	if c := l.changes[1]; c.Action != auth.ActionUsage || c.Actor != "o" || !c.At.Equal(t0) {
		t.Fatalf("usage prune not audited: %+v", c)
	}
	rows, err := k.Usage(ctx, "abcdefghij", 90*time.Minute)
	// The window starts at the full hour before now minus the window.
	if err != nil || len(rows) != 1 || rows[0].Key != "abcdefghij" || !l.before[0].Equal(t0.Add(-90*time.Minute).UTC().Truncate(time.Hour)) {
		t.Fatalf("usage %v %v %v", rows, err, l.before)
	}
	if _, err := k.Usage(ctx, "", -time.Hour); !errors.Is(err, auth.ErrInput) {
		t.Errorf("a negative window: %v", err)
	}
}

func TestTheDirectoryReadsThroughTheLedger(t *testing.T) {
	req.Covers(t, "SEC-044")
	l := &fakeLedger{}
	k := newKeys(l)
	ctx := context.Background()
	keys, err := k.KeyList(ctx)
	if err != nil || len(keys) != 1 || keys[0].ID != "abcdefghij" {
		t.Fatalf("keys %v %v", keys, err)
	}
	plans, err := k.PlanList(ctx)
	if err != nil || len(plans) != 1 {
		t.Fatalf("plans %v %v", plans, err)
	}
	audit, err := k.AuditList(ctx, 50)
	if err != nil || len(audit) != 1 || l.kept[0] != 50 {
		t.Fatalf("audit %v %v %v", audit, err, l.kept)
	}
	for _, n := range []int{0, 1001} {
		if _, err := k.AuditList(ctx, n); !errors.Is(err, auth.ErrInput) {
			t.Errorf("page %d: %v", n, err)
		}
	}
}
