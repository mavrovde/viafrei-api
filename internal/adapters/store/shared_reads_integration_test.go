//go:build integration

package store_test

import (
	"errors"
	"slices"
	"testing"
	"time"

	"github.com/mavrovde/viafrei-api/internal/adapters/store"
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

// Whoever is answered versions with a new register fingerprint is answered the
// terms and the credit read after them, though the kept ones are young and no
// keeper has read them again: an answer tagged with the new fingerprint and
// credited with the old line would stay current.
func TestTheCreditIsAsNewAsTheVersions(t *testing.T) {
	req.Covers(t, "SEC-030")
	_, cp := private(t)
	st := storeWith(t, cp.ReaderURL, "VFAPI_DB_REGISTER_STALE_FOR=60s", "VFAPI_DB_PROVENANCE_STALE_FOR=60s")
	// The parity check is left out: the frozen views know no source facts.
	ctx := t.Context()
	read := func() (credit string, held bool) {
		t.Helper()
		ps, err := st.Provenance(ctx, []string{"tankerkoenig"}, "de")
		if err != nil || len(ps) == 0 {
			t.Fatalf("%v, %v", ps, err)
		}
		reg, err := st.Register(ctx)
		if err != nil {
			t.Fatal(err)
		}
		i := slices.IndexFunc(reg, func(r access.Terms) bool { return r.Family == "tankerkoenig" })
		return ps[0].Source.AttributionText, reg[i].HoldReason != ""
	}
	if _, err := st.FreshnessVersions(ctx); err != nil {
		t.Fatal(err)
	}
	if credit, held := read(); credit == "the new line" || held {
		t.Fatalf("%q, held %v before the change", credit, held)
	}
	changed := factsOf("tankerkoenig", "{licence,credit}", `"the new line"`)
	owned(t, cp)(t, append(changed, `update public.source_facts set facts = jsonb_set(facts, '{display,hold_reason}', '"some_reason"') where source_id = 'tankerkoenig'`)...)
	if credit, _ := read(); credit == "the new line" {
		t.Fatal("the kept credit was read again without the versions")
	}
	if _, err := st.FreshnessVersions(ctx); err != nil {
		t.Fatal(err)
	}
	if credit, held := read(); credit != "the new line" || !held {
		t.Errorf("%q, held %v after the versions were read", credit, held)
	}
}

// A credit alone changes: no kept copy ends for it, and the answers are tagged
// with the fingerprint from before until the register and the attribution were
// read again.
func TestANewCreditIsToldWithItsFingerprint(t *testing.T) {
	_, cp := private(t)
	st := storeWith(t, cp.ReaderURL, "VFAPI_DB_REGISTER_STALE_FOR=60s", "VFAPI_DB_PROVENANCE_STALE_FOR=60s")
	// The parity check is left out: the frozen views know no source facts.
	ctx, write := t.Context(), owned(t, cp)
	write(t, factsOf("tankerkoenig", "{licence,credit}", `"the old line"`)...)
	read := func() (fingerprint, credit string) {
		t.Helper()
		vs, err := st.FreshnessVersions(ctx)
		if err != nil {
			t.Fatal(err)
		}
		ps, err := st.Provenance(ctx, []string{"tankerkoenig"}, "de")
		if err != nil || len(ps) == 0 {
			t.Fatalf("%v, %v", ps, err)
		}
		return vs.Register, ps[0].Source.AttributionText
	}
	old, credit := read()
	if credit != "the old line" {
		t.Fatalf("credited %q", credit)
	}
	write(t, factsOf("tankerkoenig", "{licence,credit}", `"the new line"`)...)
	if again, credit := read(); again != old || credit != "the old line" {
		t.Errorf("credited %q, tagged with the new fingerprint: %v", credit, again != old)
	}
	if err := errors.Join(store.RefreshRegister(ctx, st), store.RenewProvenance(ctx, st)); err != nil {
		t.Fatal(err)
	}
	if again, credit := read(); again == old || credit != "the new line" {
		t.Errorf("credited %q, tagged with the old fingerprint: %v, after both were read again", credit, again == old)
	}
}

// Sources written again with the same content, as an import of their
// configuration does, move no fingerprint: only what they say does.
func TestSourcesWrittenAgainAsTheyWereMoveNoFingerprint(t *testing.T) {
	_, cp := private(t)
	st := storeWith(t, cp.ReaderURL)
	// The parity check is left out: the frozen views know no source facts.
	ctx, write := t.Context(), owned(t, cp)
	write(t, factsOf("tankerkoenig", "{licence,credit}", `"the line"`)...)
	read := func() string {
		t.Helper()
		vs, err := store.ReadVersions(ctx, st)
		if err != nil {
			t.Fatal(err)
		}
		return vs.Register
	}
	before := read()
	write(t, `update public.source_facts set facts = facts, updated_at = updated_at + interval '1 hour', config_sha256 = md5(config_sha256) || md5(config_sha256)`)
	if read() != before {
		t.Error("the same content has another fingerprint")
	}
	write(t, factsOf("tankerkoenig", "{licence,credit}", `"another line"`)...)
	if read() == before {
		t.Error("another content has the same fingerprint")
	}
}
