package dbcontract_test

import (
	"regexp"
	"strings"
	"testing"

	"github.com/mavrovde/viafrei-api/internal/dbcontract"
	"github.com/mavrovde/viafrei-api/internal/runtime/config"
	"github.com/mavrovde/viafrei-api/internal/testkit/req"
)

func TestContractVersionIsMajorMinor(t *testing.T) {
	if !regexp.MustCompile(`^[0-9]+\.[0-9]+$`).MatchString(dbcontract.ContractVersion) {
		t.Errorf("ContractVersion = %q, want major.minor", dbcontract.ContractVersion)
	}
}

// TestRoleLimitCoversPoolMax holds the reader role's connection limit
// (db.reader_connection_limit, as the database release deploying the role
// sets it; the store's integration test reads the role's) and the pools
// together, the requests' (db.pool_max) and the keepers' own
// (db.keeper_pool_max, #338): a pod whose rollout (two pods at once) does
// not fit in the limit is refused at boot, never refused a connection by
// the role later (NFR-SEC-004, CFG-004).
func TestRoleLimitCoversPoolMax(t *testing.T) {
	req.Covers(t, "NFR-SEC-004", "CFG-004", "NFR-CAP-002")
	c, err := config.Load(config.Options{})
	if err != nil {
		t.Fatal(err)
	}
	if c.DB.ReaderConnectionLimit != 16 || c.DB.KeeperPoolMax != 2 || 2*(c.DB.PoolMax+c.DB.KeeperPoolMax) > c.DB.ReaderConnectionLimit {
		t.Errorf("defaults: db.pool_max %d, db.keeper_pool_max %d, db.reader_connection_limit %d", c.DB.PoolMax, c.DB.KeeperPoolMax, c.DB.ReaderConnectionLimit)
	}
	// pool, keepers, limit: production's 16 and 2 fit in 36 and its role's 40.
	for _, ok := range [][3]string{{"6", "2", "16"}, {"8", "0", "16"}, {"10", "2", "24"}, {"16", "2", "36"}, {"16", "2", "40"}} {
		if _, err := config.Load(config.Options{Environ: []string{"VFAPI_DB_POOL_MAX=" + ok[0], "VFAPI_DB_KEEPER_POOL_MAX=" + ok[1], "VFAPI_DB_READER_CONNECTION_LIMIT=" + ok[2]}}); err != nil {
			t.Errorf("pool %s and %s keeper connections in limit %s: %v", ok[0], ok[1], ok[2], err)
		}
	}
	for _, bad := range [][3]string{{"7", "2", "16"}, {"9", "0", "16"}, {"12", "0", "12"}, {"16", "2", "34"}, {"16", "3", "36"}} {
		_, err = config.Load(config.Options{Environ: []string{"VFAPI_DB_POOL_MAX=" + bad[0], "VFAPI_DB_KEEPER_POOL_MAX=" + bad[1], "VFAPI_DB_READER_CONNECTION_LIMIT=" + bad[2]}})
		want := "db.pool_max: " + bad[0] + " with db.keeper_pool_max " + bad[1] + " is more than half of db.reader_connection_limit " + bad[2] + " (a rollout runs two pods)"
		if err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("pool %s and %s keeper connections in limit %s: %v", bad[0], bad[1], bad[2], err)
		}
	}
}
