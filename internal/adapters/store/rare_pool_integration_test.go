//go:build integration

package store_test

import (
	"testing"
	"time"

	"github.com/mavrovde/viafrei-api/internal/adapters/store"
	"github.com/mavrovde/viafrei-api/internal/app/admission"
	"github.com/mavrovde/viafrei-api/internal/domain/transit"
	"github.com/mavrovde/viafrei-api/internal/runtime/config"
	"github.com/mavrovde/viafrei-api/internal/runtime/wire"
	"github.com/mavrovde/viafrei-api/internal/testkit/req"
)

// #338: an area's punctuality runs on the rare reads' own connections
// (db.rare_pool_max, taken out of db.pool_max), with no request permit:
// while requests hold every permit, the read is answered, as the region
// watch answers it. The permits are the requests' pool alone.
func TestAnAreasPunctualityRunsOnTheRareConnections(t *testing.T) {
	req.Covers(t, "NFR-PERF-001", "CFG-004")
	plain, cp := private(t, areaTripDelays()...)
	reg, err := plain.Register(bounded(t))
	if err != nil {
		t.Fatal(err)
	}
	var fams []string
	for _, r := range reg {
		fams = append(fams, r.Family)
	}
	want, err := plain.Disruptions(bounded(t), transit.DisruptionQuery{Area: "09", Limit: 5, Now: time.Now()}, fams)
	if err != nil || want.Punctuality == nil || want.Punctuality.Previous == nil {
		t.Fatalf("the Land's punctuality and its window before: %+v, %v", want.Punctuality, err)
	}
	cfg, err := config.Load(config.Options{Environ: []string{"VFAPI_DB_URL=" + cp.ReaderURL, "VFAPI_DB_POOL_MAX=4", "VFAPI_DB_RARE_POOL_MAX=1",
		"VFAPI_TIERS_CRITICAL_RESERVED=0", "VFAPI_TIERS_PER_KEY_INFLIGHT=1"}, RequireSecrets: true})
	if err != nil {
		t.Fatal(err)
	}
	ctx := bounded(t)
	st, err := store.Open(ctx, cfg)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(st.Close)
	c := admission.New(wire.AdmissionSettings(cfg), nil)
	st = st.WithAdmission(c)
	if got := st.RareConnections(); got != 1 {
		t.Fatalf("rare connections %d, want 1", got)
	}
	if got := c.Snapshot().Free; got != 3 {
		t.Fatalf("%d permits, want 3: db.pool_max 4 less db.rare_pool_max 1", got)
	}
	free := holdPermits(t, ctx, st, c)
	got, err := st.AreaPunctualityOf(ctx, "09", fams)
	if err != nil {
		t.Fatalf("an area's punctuality while requests hold every permit: %v", err)
	}
	if *got.Previous != *want.Punctuality.Previous || got.TripsObserved != want.Punctuality.TripsObserved || got.TripsLate != want.Punctuality.TripsLate {
		t.Errorf("on the rare connections %+v, want %+v", got, want.Punctuality)
	}
	// An area with no punctuality answers none.
	if p, err := st.AreaPunctualityOf(ctx, "11", fams); err != nil || p != nil {
		t.Errorf("an area without trips: %+v, %v", p, err)
	}
	free()
}
