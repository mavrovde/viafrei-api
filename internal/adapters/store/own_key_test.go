package store

import (
	"strings"
	"testing"

	"github.com/mavrovde/viafrei-api/internal/testkit/req"
)

// Every named statement that asks whether the key is ViaFrei's own asks it
// as ownKeyOn does, so none reads a missing setting as null: a rule that
// answers "no rule matches" for null would give own-only rows to anyone.
func TestEveryStatementReadsAMissingOwnKeySettingAsNotOwn(t *testing.T) {
	req.Covers(t, "LIC-010")
	n := 0
	for name, sql := range namedSQL() {
		asks := strings.Count(sql, ownKeySetting)
		if safe := strings.Count(sql, ownKeyOn); safe != asks {
			t.Errorf("%s reads the setting %d times, %d of them as ownKeyOn", name, asks, safe)
		}
		if asks > 0 {
			n++
		}
	}
	if n < 100 {
		t.Errorf("%d statements ask for the own key: the check proves nothing", n)
	}
}

func namedSQL() map[string]string {
	out := map[string]string{}
	for _, s := range namedList() {
		out[s.Name] = s.SQL
	}
	return out
}

// The speed reads settle on one plan: every parameter is read opaque.
func TestTheSpeedReadsSettle(t *testing.T) {
	req.Covers(t, "NFR-PERF-001")
	for _, n := range []string{"api_speed_official", "api_speed_official_place", "api_speed_osm"} {
		if !settles(n) {
			t.Errorf("%s is planned by its values", n)
		}
	}
}
