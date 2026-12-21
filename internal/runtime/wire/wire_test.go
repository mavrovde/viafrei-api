package wire_test

import (
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/mavrovde/viafrei-api/internal/adapters/httpapi"
	"github.com/mavrovde/viafrei-api/internal/adapters/store"
	"github.com/mavrovde/viafrei-api/internal/runtime/config"
	"github.com/mavrovde/viafrei-api/internal/runtime/wire"
)

func TestAuthSettings(t *testing.T) {
	cfg := config.Defaults()
	s := wire.AuthSettings(cfg)
	if s.Peppers.Previous != nil || s.ExpiryWarning != 14*24*time.Hour || s.AuditRetention != 395*24*time.Hour || s.MaxExpiry != 1095*24*time.Hour {
		t.Fatalf("defaults: %+v", s)
	}
	cfg.Auth.PepperPrevious = config.NewSecret(strings.Repeat("o", 32))
	if got := wire.AuthSettings(cfg).Peppers.Previous; string(got) != strings.Repeat("o", 32) {
		t.Fatal("pepper_previous not carried")
	}
}

func TestFeatureSettings(t *testing.T) {
	cfg := config.Defaults()
	cfg.Sources.Disabled = []string{"src-x"}
	s := wire.FeatureSettings(cfg)
	if s.Language != wire.Language || s.PartDeadline != 800*time.Millisecond || len(s.Disabled) != 1 || s.Disabled[0] != "src-x" || s.MaxWarnings != 100 {
		t.Fatalf("settings %+v", s)
	}
	if !s.IsTimeout(store.ErrDeadlineExhausted) || !s.IsTimeout(store.ErrClientGone) || s.IsTimeout(store.ErrUnavailable) {
		t.Fatal("IsTimeout is not the store's deadline or client-gone test")
	}
	// #105: the request id of a use case's own log line is the transport's.
	if s.RequestID == nil || reflect.ValueOf(s.RequestID).Pointer() != reflect.ValueOf(httpapi.RequestIDFrom).Pointer() {
		t.Fatal("RequestID is not the transport's request id")
	}
}

// An answer reads no more domains at once than the smallest share any key
// may hold: the critical tier's when it is set and smaller, else the general
// one; a critical share of 0 inherits the general one.
func TestFeatureSettingsReadsAtOnceIsTheSmallestKeyShare(t *testing.T) {
	for _, c := range []struct{ general, critical, want int }{
		{4, 0, 4},  // critical inherits
		{4, 2, 2},  // the critical share is smaller
		{4, 16, 4}, // the general share is smaller
	} {
		cfg := config.Defaults()
		cfg.Tiers.PerKeyInflight, cfg.Tiers.Critical.PerKeyInflight = c.general, c.critical
		if got := wire.FeatureSettings(cfg).ReadsAtOnce; got != c.want {
			t.Errorf("general %d, critical %d: ReadsAtOnce %d, want %d", c.general, c.critical, got, c.want)
		}
	}
}

func TestSharedBudget(t *testing.T) {
	cfg := config.Defaults()
	if b := wire.SharedBudget(cfg); b.Slots != 0 || b.LockSpace != 7301 || b.CriticalReserved != 1 || b.MaxWait != 200*time.Millisecond ||
		b.RetryInterval != 10*time.Millisecond || b.RetryAfter != time.Second {
		t.Fatalf("defaults: %+v", b)
	}
	cfg.DB.SharedBudget.Slots, cfg.DB.SharedBudget.LockSpace = 12, 99
	if b := wire.SharedBudget(cfg); b.Slots != 12 || b.LockSpace != 99 {
		t.Fatalf("carried: %+v", b)
	}
}

func TestConsoleSettings(t *testing.T) {
	cfg := config.Defaults()
	cfg.Auth.Pepper = config.NewSecret(strings.Repeat("p", 32))
	cfg.Admin.Origin = "http://localhost:9000/"
	g := wire.ConsoleGuard(cfg)
	if g.SessionTTL != 15*time.Minute || g.ChallengeTTL != time.Minute || g.ConfirmTTL != 2*time.Minute ||
		g.SignInLimit != 10 || g.SignInWindow != 5*time.Minute || g.MaxPending != 32 || g.MaxSessions != 4 {
		t.Fatalf("guard %+v", g)
	}
	if o := wire.ConsoleOwners(cfg); string(o.Pepper) != strings.Repeat("p", 32) || o.EnrolmentTTL != 30*time.Minute {
		t.Fatal("owner settings not carried")
	}
	if addr, on := wire.ConsoleListener(cfg); addr != "127.0.0.1:8081" || on {
		t.Fatalf("listener %s %v", addr, on)
	}
	w := wire.ConsoleWeb(cfg)
	if w.Origin != "http://localhost:9000" || w.RPID != "localhost" || w.RPName != "ViaFrei API console" || w.AuditPage != 100 ||
		w.ChallengeTTL != time.Minute || w.SessionTTL != 15*time.Minute {
		t.Fatalf("web %+v", w)
	}
}

func TestRefreshesReadTheConfiguredRegistry(t *testing.T) {
	cfg := config.Defaults()
	r, err := wire.Refreshes(cfg, nil, nil)
	if err != nil || r.Wait != 1200*time.Millisecond || r.Sources.FreshFor("fuel-prices-de") != 0 {
		t.Fatalf("defaults: %+v %v", r, err)
	}
	cfg.Refresh.SourcesFile = filepath.Join("..", "..", "..", "test", "live", "registry.json")
	if r, err = wire.Refreshes(cfg, nil, nil); err != nil || r.Sources.FreshFor("fuel-prices-de") != 30*time.Minute {
		t.Fatalf("file: %+v %v", r, err)
	}
	cfg.Refresh.SourcesFile, cfg.Refresh.SourcesJSON = "", "{"
	if _, err = wire.Refreshes(cfg, nil, nil); err == nil {
		t.Fatal("a registry that does not parse")
	}
}
