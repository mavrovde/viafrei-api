package wire_test

import (
	"slices"
	"testing"
	"time"

	"github.com/mavrovde/viafrei-api/internal/adapters/store"
	"github.com/mavrovde/viafrei-api/internal/domain/roads"
	"github.com/mavrovde/viafrei-api/internal/runtime/config"
	"github.com/mavrovde/viafrei-api/internal/runtime/wire"
)

// The keepers and the start lap read their settings from db.kept_*, and
// the lap asks the site's Land questions with the fuel window the
// national picture is asked with (#365).
func TestTheKeptSettingsAreTheConfigured(t *testing.T) {
	c := config.Defaults()
	k := wire.KeptSettings(c)
	if k != (wire.Kept{RefreshAt: c.DB.KeptRefreshAt, StaleFor: c.DB.KeptStaleFor, Idle: c.DB.KeptIdle, Timeout: c.DB.KeptTimeout, Tick: c.DB.KeptTick, RetryMax: c.DB.KeptRetryMax, ReadsAtOnce: c.DB.KeptReadsAtOnce,
		MotorwayRefreshAt: c.DB.KeptMotorwayRefreshAt, MotorwayStaleFor: c.DB.KeptMotorwayStaleFor,
		StopsRefreshAt: c.DB.KeptStopsRefreshAt, StopsStaleFor: c.DB.KeptStopsStaleFor, StopsTimeout: c.DB.KeptStopsTimeout,
		RoadsRefreshAt: c.DB.KeptRoadsRefreshAt, RoadsStaleFor: c.DB.KeptRoadsStaleFor, RoadsTimeout: c.DB.KeptRoadsTimeout, RoadsLeastPercent: c.DB.KeptRoadsLeastPercent,
		MaxEntries: c.DB.KeptMaxEntries, MaxBytes: int64(c.DB.KeptMaxBytes), ReservedPercent: c.DB.KeptReservedPercent,
		FamilyRulings: c.DB.KeptFamilyRulings, NearRefreshAt: c.DB.KeptNearRefreshAt,
		Index:            store.IndexKeeper{RefreshAt: c.DB.KeptIndexRefreshAt, StaleFor: c.DB.KeptIndexStaleFor, Timeout: c.DB.KeptIndexTimeout, Spread: c.DB.KeptIndexSpread, MaxBytes: int64(c.DB.KeptIndexMaxBytes)},
		PlacesMaxEntries: c.DB.KeptPlacesMaxEntries, PlacesMaxBytes: int64(c.DB.KeptPlacesMaxBytes), PlacesFor: c.DB.KeptPlacesFor, PlacesMovingFor: c.DB.KeptPlacesMovingFor, PointsMaxEntries: c.DB.KeptPointsMaxEntries}) ||
		k.PlacesMaxEntries != 10000 || k.PlacesMaxBytes != 32<<20 || k.PlacesFor != time.Hour || k.PlacesMovingFor != 30*time.Second || k.PointsMaxEntries != 20000 || !k.FamilyRulings || k.NearRefreshAt != 30*time.Second || k.ReadsAtOnce != 2 ||
		k.RetryMax != 5*time.Minute || k.MaxEntries != 4000 || k.MaxBytes != 128<<20 || k.ReservedPercent != 50 ||
		// A motorway's page is kept at the platform's own cadence: the
		// road operator's sweep, answered through two of them.
		k.MotorwayRefreshAt != 5*time.Minute || k.MotorwayStaleFor != 10*time.Minute ||
		// The stop catalogue is one whole-list read: hourly, answered
		// through three of them.
		k.StopsRefreshAt != time.Hour || k.StopsStaleFor != 3*time.Hour || k.StopsTimeout != 30*time.Second ||
		// The lasting roads change with the network: once a day, answered
		// through a week of failing reads.
		k.RoadsRefreshAt != 24*time.Hour || k.RoadsStaleFor != 7*24*time.Hour || k.RoadsTimeout != 30*time.Second || k.RoadsLeastPercent != 90 ||
		// The energy index is one whole read: every two hours, answered
		// through a day of failing ones, in a room of its own.
		k.Index != (store.IndexKeeper{RefreshAt: 2 * time.Hour, StaleFor: 24 * time.Hour, Timeout: time.Minute, Spread: 30 * time.Minute, MaxBytes: 48 << 20}) {
		t.Fatalf("kept settings %+v", k)
	}
	// #402: without the keepers' own pool the keepers' slots leave the
	// requests one connection at least; #338: with it, the slots are at
	// most its connections, whatever the request pool.
	for _, c2 := range []struct{ asked, pool, keepers, want int }{{2, 8, 0, 2}, {6, 4, 0, 3}, {2, 2, 0, 1}, {2, 1, 0, 1},
		{2, 16, 2, 2}, {6, 16, 2, 2}, {1, 16, 2, 1}, {2, 1, 2, 2}, {4, 4, 3, 3}} {
		c.DB.KeptReadsAtOnce, c.DB.PoolMax, c.DB.KeeperPoolMax = c2.asked, c2.pool, c2.keepers
		if got := wire.KeptSettings(c).ReadsAtOnce; got != c2.want {
			t.Errorf("%d slots asked with a pool of %d and %d keeper connections: %d, want %d", c2.asked, c2.pool, c2.keepers, got, c2.want)
		}
	}
	c = config.Defaults()
	c.DB.KeptKeyID = "site"
	w := wire.WarmupSettings(c)
	if w.KeyID != "site" || w.Deadline != c.DB.KeptWarmDeadline || w.FuelWindow != c.Fuel.PriceFresh || w.AffectedLimit != 10 ||
		// #402: the catalogue's limit the site's Land page asks, the
		// operation's default.
		w.MotorwaysLimit != 200 ||
		!slices.EqualFunc(w.Land, store.SiteLandQuestions(), func(a, b roads.AreaQuery) bool {
			return a.Limit == b.Limit && a.Horizon == b.Horizon && a.MinAge == b.MinAge
		}) {
		t.Fatalf("warmup settings %+v", w)
	}
}
