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
// sets it; the store's integration test reads the role's) and the pool
// together: a pool whose rollout (two pods at once) does not fit in the
// limit is refused at boot, never refused a connection by the role later
// (NFR-SEC-004, CFG-004).
func TestRoleLimitCoversPoolMax(t *testing.T) {
	req.Covers(t, "NFR-SEC-004", "CFG-004", "NFR-CAP-002")
	c, err := config.Load(config.Options{})
	if err != nil {
		t.Fatal(err)
	}
	if c.DB.ReaderConnectionLimit != 16 || 2*c.DB.PoolMax > c.DB.ReaderConnectionLimit {
		t.Errorf("defaults: db.pool_max %d, db.reader_connection_limit %d", c.DB.PoolMax, c.DB.ReaderConnectionLimit)
	}
	for _, ok := range [][2]string{{"8", "16"}, {"12", "24"}} {
		if _, err := config.Load(config.Options{Environ: []string{"VFAPI_DB_POOL_MAX=" + ok[0], "VFAPI_DB_READER_CONNECTION_LIMIT=" + ok[1]}}); err != nil {
			t.Errorf("pool %s in limit %s: %v", ok[0], ok[1], err)
		}
	}
	for _, bad := range [][2]string{{"9", "16"}, {"12", "12"}} {
		_, err = config.Load(config.Options{Environ: []string{"VFAPI_DB_POOL_MAX=" + bad[0], "VFAPI_DB_READER_CONNECTION_LIMIT=" + bad[1]}})
		want := "db.pool_max: " + bad[0] + " is more than half of db.reader_connection_limit " + bad[1] + " (a rollout runs two pods)"
		if err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("pool %s in limit %s: %v", bad[0], bad[1], err)
		}
	}
}
