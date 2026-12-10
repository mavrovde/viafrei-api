package wire

import (
	"context"
	"log/slog"
	"net/http"
	"time"

	"github.com/mavrovde/viafrei-api/internal/adapters/translatestore"
	"github.com/mavrovde/viafrei-api/internal/adapters/translator"
	"github.com/mavrovde/viafrei-api/internal/app/features"
	"github.com/mavrovde/viafrei-api/internal/app/translate"
	"github.com/mavrovde/viafrei-api/internal/runtime/config"
)

// TranslationSettings reads the translation.* settings of the fill.
func TranslationSettings(cfg *config.Config) translate.Settings {
	t := cfg.Translation
	return translate.Settings{MaxPending: t.QueueMax, CoolingMax: t.CoolingMax, TouchedMax: t.TouchedMax, WaitAsks: t.WaitAsks, Workers: t.Workers,
		FailureCool: t.FailureCool, RetryCool: t.RetryCool, WaitPoll: t.WaitPoll, TouchFlush: t.TouchFlush}
}

// Translator is the client of the self-hosted translator.
func Translator(cfg *config.Config) *translator.Client {
	return translator.New(cfg.Translation.TranslatorURL, cfg.Translation.Timeout, int64(cfg.Translation.MaxBody), &http.Client{})
}

// TranslationFill is the background fill of the translation cache, working
// on ctx, and the closer of its writer pool; nil, and a closer that does
// nothing, when translation.translator_url or translation.writer_url is
// not set (no fill: a message not cached is answered German-only).
func TranslationFill(ctx context.Context, cfg *config.Config, log *slog.Logger) (features.TranslationFill, func(), error) {
	t := cfg.Translation
	if t.TranslatorURL == "" || !t.WriterURL.IsSet() {
		return nil, func() {}, nil
	}
	pc, err := translatestore.PoolConfig(cfg)
	if err != nil {
		return nil, nil, err
	}
	w := translatestore.Open(ctx, pc)
	q := translate.New(ctx, w, Translator(cfg), TranslationSettings(cfg), time.Now, log)
	return q, func() {
		q.Drain(context.WithoutCancel(ctx))
		w.Close()
	}, nil
}
