//go:build integration

package store_test

import (
	"slices"
	"testing"
	"time"

	"github.com/mavrovde/viafrei-api/internal/domain/access"
	"github.com/mavrovde/viafrei-api/internal/testkit/req"
)

// While a loader writes one source after another, a source held back among them
// is known to the register, and with it to the gate, and to the answers' versions
// from their next read on, as when nobody writes. Only the kinds of rows are
// read together, once in db.register_gather, which is its default here.
func TestAHoldArrivesAmongManyChanges(t *testing.T) {
	req.Covers(t, "SEC-030")
	_, cp := private(t, append(append([]string{}, aroundSeed...), contextNearSeed...)...)
	write := owned(t, cp)
	write(t, factsOf("ctx_near", "{topic}", `"roads"`)...)
	st := storeWith(t, cp.ReaderURL, "VFAPI_DB_REGISTER_GATHER=10s", "VFAPI_DB_REGISTER_SNAPSHOT_TTL=50ms").
		WithKeeper(time.Minute, 5*time.Minute, time.Hour, 8*time.Second, 2).WithFamilyRulings(true)
	// The parity check is left out: the frozen views know no hold.
	ctx := t.Context()
	now := time.Now()
	versions := func() string {
		t.Helper()
		vs, err := st.FreshnessVersions(ctx)
		if err != nil {
			t.Fatal(err)
		}
		return vs.Register
	}
	rows := func() int {
		t.Helper()
		v, err := st.RoadContext(ctx, contextQuery(now), []string{"ctx_near"})
		if err != nil {
			t.Fatal(err)
		}
		return len(v.Rows)
	}
	go st.KeepRegister(ctx)
	held := func() bool {
		reg, err := st.Register(ctx)
		if err != nil {
			t.Fatal(err)
		}
		i := slices.IndexFunc(reg, func(r access.Terms) bool { return r.Family == "ctx_near" })
		return i >= 0 && reg[i].HoldReason != ""
	}
	before := versions()
	until(t, "the register is read", st.RegisterRead)
	st.WarmKept(ctx)
	if rows() == 0 || held() {
		t.Fatal("the source is held from the start")
	}
	count := newStatementCounter(t, lapped(t), cp, "api_register", "api_register_probe", "api_register_rows")
	start, begun := count.read(), time.Now()
	for range 5 {
		write(t, factsOf("ctx_near", "{topic}", `"roads"`)...)
		time.Sleep(60 * time.Millisecond)
	}
	write(t, factsOf("ctx_near", "{display,hold_reason}", `"some_reason"`)...)
	told := time.Now()
	if after := versions(); after == before {
		t.Error("the answers' versions do not know the hold")
	}
	if n := rows(); n != 0 {
		t.Errorf("%d rows of a source held back", n)
	}
	for !held() {
		if time.Since(told) > 3*time.Second {
			t.Fatal("the register does not know the hold")
		}
		time.Sleep(20 * time.Millisecond)
	}
	runs := since(start, count.read())
	if runs["api_register_rows"].calls > 1 || runs["api_register"].calls < 1 || time.Since(begun) > 10*time.Second {
		t.Errorf("%d reads of the kinds of rows, %d of the terms in %s", runs["api_register_rows"].calls, runs["api_register"].calls, time.Since(begun))
	}
}
