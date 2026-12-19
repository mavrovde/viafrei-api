package wire

import (
	"context"
	"log/slog"
	"time"

	"github.com/mavrovde/viafrei-api/internal/app/admission"
	"github.com/mavrovde/viafrei-api/internal/app/breaker"
	"github.com/mavrovde/viafrei-api/internal/app/metering"
	"github.com/mavrovde/viafrei-api/internal/app/opsstats"
	"github.com/mavrovde/viafrei-api/internal/app/ratelimit"
	"github.com/mavrovde/viafrei-api/internal/domain/limits"
	"github.com/mavrovde/viafrei-api/internal/runtime/config"
)

// BreakerSettings reads the breaker.* settings (NFR-RES-002).
func BreakerSettings(cfg *config.Config) breaker.Settings {
	b := cfg.Breaker
	return breaker.Settings{FailureThreshold: b.FailureThreshold, Window: b.Window, OpenFor: b.OpenFor, HalfOpenProbes: b.HalfOpenProbes}
}

// Breaker builds the circuit breaker in front of storage on the wall clock.
// Each change of state is logged: a warning when it opens, information
// otherwise, with the generation that orders the changes.
func Breaker(cfg *config.Config, log *slog.Logger) *breaker.Breaker {
	return BreakerAt(cfg, log, nil)
}

// BreakerAt is Breaker on the clock now (the wall clock when nil).
func BreakerAt(cfg *config.Config, log *slog.Logger, now func() time.Time) *breaker.Breaker {
	return breaker.New(BreakerSettings(cfg), now, func(ch breaker.Change) {
		level := slog.LevelInfo
		if ch.To == breaker.Open {
			level = slog.LevelWarn
		}
		log.Log(context.Background(), level, "storage circuit breaker changed state",
			"from", ch.From.String(), "to", ch.To.String(), "generation", ch.Generation)
	})
}

// AdmissionSettings reads the tiers.* and admission.* settings. The permits
// are the requests' pool, db.pool_max less the rare reads' own pool
// (db.rare_pool_max), so nothing ever waits inside the pool (RATE-008); the
// critical and standard tiers may hold every permit.
func AdmissionSettings(cfg *config.Config) admission.Settings {
	t := cfg.Tiers
	permits := cfg.DB.RequestConns()
	return admission.Settings{
		Permits: permits,
		Tiers: [3]admission.TierSettings{
			admission.Critical: {Reserved: t.Critical.Reserved, QueueLen: t.Critical.QueueLen, ContinuingQueueLen: t.Critical.ContinuingQueueLen, MaxWait: t.Critical.QueueMaxWait, MaxInflight: permits, PerKey: t.Critical.PerKeyInflight},
			admission.Standard: {Reserved: t.Standard.Reserved, QueueLen: t.Standard.QueueLen, ContinuingQueueLen: t.Standard.ContinuingQueueLen, MaxWait: t.Standard.QueueMaxWait, MaxInflight: permits},
			admission.Bulk:     {Reserved: t.Bulk.Reserved, QueueLen: t.Bulk.QueueLen, ContinuingQueueLen: t.Bulk.ContinuingQueueLen, MaxWait: t.Bulk.QueueMaxWait, MaxInflight: t.Bulk.MaxInflight},
		},
		PerKey:      t.PerKeyInflight,
		AgingAfter:  cfg.Admission.AgingAfter,
		Alpha:       cfg.Admission.EWMAAlpha,
		Reserve:     cfg.Deadline.Reserve,
		CutHalfLife: cfg.Admission.CutHalfLife,
	}
}

// AddressSettings reads the per-address ratelimit.* settings.
func AddressSettings(cfg *config.Config) ratelimit.IPSettings {
	r := cfg.RateLimit
	return ratelimit.IPSettings{Rate: limits.Rate{Per: r.AnonRPS, Burst: r.AnonBurst}, TTL: r.IPStateTTL, Size: r.IPTrackSize, IPv6Prefix: r.IPv6Prefix}
}

// QuotaZone reads quota.reset_tz; the declaration has validated it.
func QuotaZone(cfg *config.Config) *time.Location {
	loc, err := time.LoadLocation(cfg.Quota.ResetTZ)
	if err != nil {
		return time.UTC
	}
	return loc
}

// MeteringSettings reads the metering.* settings.
func MeteringSettings(cfg *config.Config) metering.Settings {
	m := cfg.Metering
	return metering.Settings{FlushInterval: m.FlushInterval, WriteTimeout: m.WriteTimeout, MaxCounters: m.MaxKeysBuffered}
}

// OpsSettings maps the ops section onto the plan statistics' keeper.
func OpsSettings(cfg *config.Config) opsstats.Settings {
	return opsstats.Settings{SampleInterval: cfg.Ops.SampleInterval, PlanRefresh: cfg.Ops.PlanRefresh, MaxWindow: cfg.Ops.MaxWindow}
}
