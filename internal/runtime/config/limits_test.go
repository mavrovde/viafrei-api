package config_test

import (
	"strconv"
	"testing"

	"github.com/mavrovde/viafrei-api/internal/runtime/config"
	"github.com/mavrovde/viafrei-api/internal/testkit/req"
)

func TestTheTiersStayInsideThePermitPool(t *testing.T) {
	req.Covers(t, "CFG-004", "RATE-008", "RATE-009")
	_, err := config.Load(config.Options{Environ: []string{
		"VFAPI_DB_POOL_MAX=2",
		"VFAPI_DB_RARE_POOL_MAX=1",
		"VFAPI_TIERS_CRITICAL_RESERVED=2",
		"VFAPI_TIERS_STANDARD_RESERVED=1",
		"VFAPI_TIERS_BULK_MAX_INFLIGHT=3",
		"VFAPI_TIERS_PER_KEY_INFLIGHT=3",
		"VFAPI_TIERS_CRITICAL_PER_KEY_INFLIGHT=1",
		"VFAPI_DEADLINE_REQUEST=1s",
		"VFAPI_TIERS_CRITICAL_QUEUE_MAX_WAIT=1s",
	}})
	assertRefused(t, err,
		"tiers.*.reserved: 3 reserved permits are more than the 1 of db.pool_max 2 less db.rare_pool_max 1",
		"tiers.bulk.max_inflight: 3 is more than the 1 permits of db.pool_max 2 less db.rare_pool_max 1",
		"tiers.per_key_inflight: 3 is more than db.pool_max 2",
		"tiers.critical.per_key_inflight: 1 leaves less than one tiers.per_key_inflight share (3) of db.pool_max 2 to the other keys",
		"tiers.critical.queue_max_wait: 1s must be less than deadline.request 1s",
	)
}

func TestAFloatKeyReadsEveryNumberShape(t *testing.T) {
	req.Covers(t, "CFG-003")
	for raw, want := range map[string]float64{"1": 1, "0.5": 0.5} {
		c, err := config.Load(config.Options{File: writeFile(t, "admission:\n  ewma_alpha: "+raw+"\n")})
		if err != nil || c.Admission.EWMAAlpha != want {
			t.Errorf("%s: %v %v", raw, c, err)
		}
	}
	c, err := config.Load(config.Options{Environ: []string{"VFAPI_ADMISSION_EWMA_ALPHA= 0.25"}})
	if err != nil || c.Admission.EWMAAlpha != 0.25 {
		t.Fatalf("from the environment: %v", err)
	}
	_, err = config.Load(config.Options{File: writeFile(t, "admission:\n  ewma_alpha: [1]\n")})
	assertRefused(t, err, "admission.ewma_alpha: [1] is not a number")
	_, err = config.Load(config.Options{Environ: []string{"VFAPI_ADMISSION_EWMA_ALPHA=half"}})
	assertRefused(t, err, `admission.ewma_alpha: "half" is not a number`)
	_, err = config.Load(config.Options{Environ: []string{"VFAPI_ADMISSION_EWMA_ALPHA=NaN"}})
	assertRefused(t, err, `admission.ewma_alpha: "NaN" is not a number`)
	_, err = config.Load(config.Options{File: writeFile(t, "admission:\n  ewma_alpha: .nan\n")})
	assertRefused(t, err, "admission.ewma_alpha: NaN is not a number")
}

func TestTheSharedBudgetLeavesASlotAndEndsInsideTheDeadline(t *testing.T) {
	req.Covers(t, "CFG-004", "NFR-CAP-002")
	_, err := config.Load(config.Options{Environ: []string{
		"VFAPI_DB_SHARED_BUDGET_SLOTS=2",
		"VFAPI_DB_SHARED_BUDGET_CRITICAL_RESERVED=2",
		"VFAPI_DEADLINE_REQUEST=1s",
		"VFAPI_DB_SHARED_BUDGET_MAX_WAIT=1s",
	}})
	assertRefused(t, err,
		"db.shared_budget.critical_reserved: 2 leaves no slot of db.shared_budget.slots 2 to the other tiers",
		"db.shared_budget.max_wait: 1s must be less than deadline.request 1s",
	)
	if _, err := config.Load(config.Options{Environ: []string{"VFAPI_DB_SHARED_BUDGET_CRITICAL_RESERVED=5"}}); err != nil {
		t.Errorf("a reserve is not checked while the budget is off: %v", err)
	}
}

// A small pool boots with the defaults: the critical tier's key share is
// unset (0, the general share), so only a set share is refused: a pool of one
// leaves no room for a second key share beside it. The smallest pool is two:
// one request connection and one of the rare reads' (db.rare_pool_max, at
// least one); a pool no larger than the rare reads' is refused.
func TestASmallPoolBootsWithTheDefaultKeyShares(t *testing.T) {
	req.Covers(t, "CFG-004", "RATE-016")
	c, err := config.Load(config.Options{Environ: []string{"VFAPI_DB_POOL_MAX=2", "VFAPI_DB_RARE_POOL_MAX=1", "VFAPI_TIERS_CRITICAL_RESERVED=0", "VFAPI_TIERS_PER_KEY_INFLIGHT=1"}})
	if err != nil || c.Tiers.Critical.PerKeyInflight != 0 || c.DB.RequestConns() != 1 {
		t.Fatalf("a request pool of one with the defaults: %v", err)
	}
	_, err = config.Load(config.Options{Environ: []string{"VFAPI_DB_POOL_MAX=1", "VFAPI_DB_RARE_POOL_MAX=1", "VFAPI_TIERS_CRITICAL_RESERVED=0", "VFAPI_TIERS_PER_KEY_INFLIGHT=1", "VFAPI_TIERS_CRITICAL_PER_KEY_INFLIGHT=2"}})
	assertRefused(t, err, "db.rare_pool_max: 1 leaves the requests' pool no connection of db.pool_max 1",
		"tiers.critical.per_key_inflight: 2 leaves less than one tiers.per_key_inflight share (1) of db.pool_max 1 to the other keys")
}

// The sizing at pool 8 (#168): the MCP server's key may hold 4 of 8 permits
// and the site's keys keep 4 it cannot take; one permit more is refused at
// load, and 0 (the default) keeps the general share alone.
func TestAServiceKeyLeavesTheOtherKeysAShare(t *testing.T) {
	req.Covers(t, "CFG-004", "RATE-016")
	env := []string{"VFAPI_DB_POOL_MAX=8", "VFAPI_DB_READER_CONNECTION_LIMIT=22", "VFAPI_TIERS_PER_KEY_INFLIGHT=4", "VFAPI_TIERS_CRITICAL_PER_KEY_INFLIGHT=4"}
	c, err := config.Load(config.Options{Environ: env})
	if err != nil || c.Tiers.Critical.PerKeyInflight != 4 {
		t.Fatalf("the sizing at pool 8: %v", err)
	}
	_, err = config.Load(config.Options{Environ: append(env, "VFAPI_TIERS_CRITICAL_PER_KEY_INFLIGHT=5")})
	assertRefused(t, err, "tiers.critical.per_key_inflight: 5 leaves less than one tiers.per_key_inflight share (4) of db.pool_max 8 to the other keys")
	if _, err := config.Load(config.Options{Environ: []string{"VFAPI_DB_POOL_MAX=8", "VFAPI_DB_READER_CONNECTION_LIMIT=22", "VFAPI_TIERS_PER_KEY_INFLIGHT=8"}}); err != nil {
		t.Fatalf("no critical share set: %v", err)
	}
}

// A bundled card read holds half its key's share by default, a set bound
// when one is set, never more than the share.
func TestTheCardsBoundIsHalfTheKeysShareOrItsOwn(t *testing.T) {
	req.Covers(t, "CFG-004", "FR-PLACE-009")
	for env, want := range map[string]int{"": 2, "VFAPI_TIERS_PER_KEY_INFLIGHT=8": 4, "VFAPI_TIERS_PER_KEY_INFLIGHT=1": 1, "VFAPI_ADMISSION_CARDS_INFLIGHT=3": 3} {
		var environ []string
		if env != "" {
			environ = []string{env, "VFAPI_DB_POOL_MAX=8", "VFAPI_DB_READER_CONNECTION_LIMIT=22"}
		}
		c, err := config.Load(config.Options{Environ: environ})
		if err != nil || c.CardsBound() != want {
			t.Errorf("%q: %v %v", env, c, err)
		}
	}
	_, err := config.Load(config.Options{Environ: []string{"VFAPI_ADMISSION_CARDS_INFLIGHT=5"}})
	assertRefused(t, err, "admission.cards_inflight: 5 is more than tiers.per_key_inflight 4")
}

func TestTheWarmConnectionsFitThePool(t *testing.T) {
	req.Covers(t, "CFG-004")
	if _, err := config.Load(config.Options{Environ: []string{"VFAPI_DB_WARM_CONNECTIONS=3"}}); err != nil {
		t.Fatal(err)
	}
	_, err := config.Load(config.Options{Environ: []string{"VFAPI_DB_WARM_CONNECTIONS=4"}})
	assertRefused(t, err, "db.warm_connections: 4 is more than the requests' pool, db.pool_max 4 less db.rare_pool_max 1")
}

// A key's share may grow with the pool to its validated maximum, 64: a
// site's renderer that runs 32 calls at once gets 32 permits on a pool of
// 32 (the morning load of 2026-12-16 held the site's 16 full); one more
// than 64 is refused, and a share above the pool still is.
func TestAKeysShareGrowsWithThePoolToSixtyFour(t *testing.T) {
	req.Covers(t, "CFG-004", "RATE-016")
	for _, n := range []string{"32", "64"} {
		c, err := config.Load(config.Options{Environ: []string{"VFAPI_DB_POOL_MAX=" + n, "VFAPI_DB_READER_CONNECTION_LIMIT=134",
			"VFAPI_TIERS_PER_KEY_INFLIGHT=" + n}})
		if err != nil || strconv.Itoa(c.Tiers.PerKeyInflight) != n {
			t.Fatalf("a share of %s on a pool of %s: %v", n, n, err)
		}
	}
	_, err := config.Load(config.Options{Environ: []string{"VFAPI_DB_POOL_MAX=64", "VFAPI_DB_READER_CONNECTION_LIMIT=134",
		"VFAPI_TIERS_PER_KEY_INFLIGHT=65"}})
	assertRefused(t, err, "tiers.per_key_inflight:")
	_, err = config.Load(config.Options{Environ: []string{"VFAPI_DB_POOL_MAX=16", "VFAPI_DB_READER_CONNECTION_LIMIT=38",
		"VFAPI_TIERS_PER_KEY_INFLIGHT=32"}})
	assertRefused(t, err, "tiers.per_key_inflight: 32 is more than db.pool_max 16")
}
