package wire_test

import (
	"context"
	"log/slog"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/mavrovde/viafrei-api/internal/app/features"
	"github.com/mavrovde/viafrei-api/internal/app/translate"
	"github.com/mavrovde/viafrei-api/internal/runtime/config"
	"github.com/mavrovde/viafrei-api/internal/runtime/wire"
)

// The fill's settings are the platform's by default.
func TestTranslationSettingsAreThePlatformsByDefault(t *testing.T) {
	cfg := config.Defaults()
	want := translate.Settings{MaxPending: 200, CoolingMax: 20000, TouchedMax: 50000, WaitAsks: 20, Workers: 1, EarlyCalls: 300, AskTime: 5 * time.Second,
		FailureCool: time.Hour, RefusedCool: 24 * time.Hour, RetryCool: time.Minute, WaitPoll: 400 * time.Millisecond, TouchFlush: time.Minute,
		DrainTimeout: 5 * time.Second, StatsEvery: 15 * time.Minute}
	if got := wire.TranslationSettings(cfg); got != want {
		t.Fatalf("settings %+v", got)
	}
	if got, want := wire.FeatureSettings(cfg).Early, (features.EarlySettings{Languages: 2, Every: time.Minute, Window: 30 * time.Minute, Messages: 500, Memory: 6 * time.Hour}); got != want {
		t.Fatalf("early %+v, want %+v", got, want)
	}
	if cfg.Translation.Timeout != 1800*time.Millisecond || cfg.Translation.TranslatorURL != "" ||
		!slices.Equal(cfg.Translation.UntranslatedFamilies, []string{"mobilithek_traffic_bw"}) ||
		!slices.Equal(wire.FeatureSettings(cfg).UntranslatedFamilies, []string{"mobilithek_traffic_bw"}) {
		t.Fatalf("translation %+v", cfg.Translation)
	}
}

// The fill runs only with both a translator and the writer role; a writer
// URL that does not parse is refused without quoting it.
func TestTheFillRunsOnlyWithATranslatorAndTheWriter(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	cfg := config.Defaults()
	if q, closeFill, err := wire.TranslationFill(ctx, cfg, slog.Default()); q != nil || err != nil {
		t.Fatalf("off by default: %v %v", q, err)
	} else {
		closeFill()
	}
	cfg.Translation.TranslatorURL = "http://translator.invalid"
	if q, _, err := wire.TranslationFill(ctx, cfg, slog.Default()); q != nil || err != nil {
		t.Fatalf("no writer: %v %v", q, err)
	}
	cfg.Translation.WriterURL = config.NewSecret("postgres://w:hidden@%zz/db")
	if _, _, err := wire.TranslationFill(ctx, cfg, slog.Default()); err == nil || strings.Contains(err.Error(), "hidden") {
		t.Fatalf("a bad writer URL: %v", err)
	}
	cfg.Translation.WriterURL = config.NewSecret("postgres://w:hidden@127.0.0.1:1/db")
	q, closeFill, err := wire.TranslationFill(ctx, cfg, slog.Default())
	if q == nil || err != nil {
		t.Fatalf("on: %v %v", q, err)
	}
	cancel()
	closeFill()
}
