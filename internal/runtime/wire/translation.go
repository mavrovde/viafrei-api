package wire

import (
	"context"
	"log/slog"
	"net/http"
	"time"

	"github.com/mavrovde/viafrei-api/internal/adapters/translatestore"
	"github.com/mavrovde/viafrei-api/internal/adapters/translationservice"
	"github.com/mavrovde/viafrei-api/internal/adapters/translator"
	"github.com/mavrovde/viafrei-api/internal/app/features"
	"github.com/mavrovde/viafrei-api/internal/app/translate"
	"github.com/mavrovde/viafrei-api/internal/domain/translation"
	"github.com/mavrovde/viafrei-api/internal/runtime/config"
)

// TranslationSettings reads the translation.* settings of the fill.
func TranslationSettings(cfg *config.Config) translate.Settings {
	t := cfg.Translation
	return translate.Settings{MaxPending: t.QueueMax, CoolingMax: t.CoolingMax, TouchedMax: t.TouchedMax, WaitAsks: t.WaitAsks, Workers: t.Workers, OldestEvery: t.OldestEvery, RunMost: t.RunMost, EarlyCalls: t.EarlyCalls, AskTime: t.AskTime,
		FailureCool: t.FailureCool, RefusedCool: t.RefusedCool, RetryCool: t.RetryCool, WaitPoll: t.WaitPoll, TouchFlush: t.TouchFlush, DrainTimeout: t.DrainTimeout, StatsEvery: t.StatsEvery,
		NameStreetM: float64(t.NameStreetM), NamePlaceM: float64(t.NamePlaceM), Length: translationLength(cfg)}
}

// translationLength is how long a translation may be, for the fill that stores
// it and for the answers that show it.
func translationLength(cfg *config.Config) translation.Length {
	return translation.Length{Factor: cfg.Translation.LengthFactor, Extra: cfg.Translation.LengthExtra}
}

// Translator is the client of the self-hosted translator.
func Translator(cfg *config.Config) *translator.Client {
	return translator.New(cfg.Translation.TranslatorURL, cfg.Translation.Timeout, int64(cfg.Translation.MaxBody), &http.Client{})
}

// ServiceSettings reads the translation.service_* settings.
func ServiceSettings(cfg *config.Config) translationservice.Settings {
	t := cfg.Translation
	return translationservice.Settings{Budget: t.ServiceBudget, Timeout: t.ServiceTimeout, EarlyTimeout: t.ServiceEarlyTimeout, Failures: t.ServiceFailures, Pause: t.ServicePause,
		Poll: t.ServicePoll, StatsEvery: t.StatsEvery, TextsMax: t.ServiceTextsMax, TextMax: t.ServiceTextMax, TicketsMax: t.ServiceTicketsMax, BodyMax: int64(t.ServiceBodyMax)}
}

// TranslationService is the translation service's client, asking for landings
// until ctx ends; nil when translation.service_url is not set. It waits for
// nothing: the process starts and is ready without the service.
func TranslationService(ctx context.Context, cfg *config.Config, log *slog.Logger) features.TranslationService {
	if cfg.Translation.ServiceURL == "" {
		return nil
	}
	s := translationservice.New(cfg.Translation.ServiceURL, ServiceSettings(cfg), nil, time.Now, log)
	go s.Keep(ctx)
	return s
}

// TranslationFill is the background fill of the translation cache, working
// on ctx and reading the names near a text in names, and the closer of its writer pool; nil, and a closer that does
// nothing, when translation.translator_url or translation.writer_url is
// not set, or when translation.service_url is (no fill: a message not cached is answered German-only). The
// fill stops when ctx ends and logs its window's counts until then; the
// closer drains the sentences in flight (translation.drain_timeout).
func TranslationFill(ctx context.Context, cfg *config.Config, names translate.Names, log *slog.Logger) (features.TranslationFill, func(), error) {
	t := cfg.Translation
	if t.ServiceURL != "" || t.TranslatorURL == "" || !t.WriterURL.IsSet() {
		return nil, func() {}, nil
	}
	pc, err := translatestore.PoolConfig(cfg)
	if err != nil {
		return nil, nil, err
	}
	w := translatestore.Open(ctx, pc)
	q := translate.New(ctx, w, Translator(cfg), TranslationSettings(cfg), time.Now, log).WithNames(names)
	go q.Report(ctx)
	return q, func() {
		q.Shutdown(context.WithoutCancel(ctx))
		w.Close()
	}, nil
}
