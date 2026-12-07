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
// together: a pool larger than the limit is refused at boot, never refused a
// connection by the role later (NFR-SEC-004, CFG-004).
func TestRoleLimitCoversPoolMax(t *testing.T) {
	req.Covers(t, "NFR-SEC-004", "CFG-004")
	c, err := config.Load(config.Options{})
	if err != nil {
		t.Fatal(err)
	}
	if c.DB.ReaderConnectionLimit != 16 || c.DB.PoolMax > c.DB.ReaderConnectionLimit {
		t.Errorf("defaults: db.pool_max %d, db.reader_connection_limit %d", c.DB.PoolMax, c.DB.ReaderConnectionLimit)
	}
	if _, err := config.Load(config.Options{Environ: []string{"VFAPI_DB_POOL_MAX=12", "VFAPI_DB_READER_CONNECTION_LIMIT=12"}}); err != nil {
		t.Errorf("a pool equal to the limit: %v", err)
	}
	_, err = config.Load(config.Options{Environ: []string{"VFAPI_DB_POOL_MAX=17", "VFAPI_DB_READER_CONNECTION_LIMIT=16"}})
	if err == nil || !strings.Contains(err.Error(), "db.pool_max: 17 is more than db.reader_connection_limit 16") {
		t.Errorf("a pool over the limit: %v", err)
	}
}
