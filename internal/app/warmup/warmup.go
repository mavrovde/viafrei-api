// Package warmup is the start lap (#365): before an instance is ready, it
// asks the site's slow questions once with the site's key, as the site does,
// so the store's keepers register every key those questions read, and then
// reads every registered key once. The rollout keeps the instance before it
// serving until then.
package warmup

import (
	"context"
	"errors"
	"log/slog"
	"time"

	"github.com/mavrovde/viafrei-api/internal/app/features"
	"github.com/mavrovde/viafrei-api/internal/domain/access"
	"github.com/mavrovde/viafrei-api/internal/domain/catalogue"
	"github.com/mavrovde/viafrei-api/internal/domain/energy"
	nowtiles "github.com/mavrovde/viafrei-api/internal/domain/now"
	"github.com/mavrovde/viafrei-api/internal/domain/roads"
	"github.com/mavrovde/viafrei-api/internal/domain/transit"
)

// Site is the service's answers the lap asks.
type Site interface {
	RoadConditions(ctx context.Context, key access.Record, q roads.AreaQuery) (features.Conditions, error)
	National(ctx context.Context, key access.Record, fuelWindow time.Duration) (features.NationalAnswer, error)
	AffectedStations(ctx context.Context, key access.Record, limit int, state string) ([]transit.Affected, features.Answer[struct{}], error)
	CataloguePage(ctx context.Context, key access.Record, q catalogue.Query) (catalogue.Page, features.Answer[struct{}], error)
	Motorways(ctx context.Context, key access.Record, q roads.CatalogueQuery) (features.MotorwaysAnswer, error)
	StateAlerts(ctx context.Context, key access.Record, land string, limit int) (features.StateAlertsAnswer, error)
	Now(ctx context.Context, key access.Record, topics []nowtiles.Topic) (features.NowAnswer, error)
}

// Keys reads a key's record by its id.
type Keys interface {
	Lookup(ctx context.Context, id string) (access.Record, error)
}

// Kept reads every registered kept key once, and answers those it could
// not read.
type Kept interface {
	WarmKept(ctx context.Context) []string
}

// Settings are the lap's.
type Settings struct {
	// KeyID is the site's key; empty runs no lap.
	KeyID string
	// Deadline bounds the whole lap; the instance is ready after it,
	// warmed or not.
	Deadline time.Duration
	// Land are the site's Land questions, without their Land: each is asked
	// of one Land, which registers every Land, and of the whole country.
	Land []roads.AreaQuery
	// National are the whole country's own kept questions, without the
	// country (store.SiteNationalQuestions): asked of de alone.
	National []roads.AreaQuery
	// FuelWindow is the national picture's fuel window (fuel.price_fresh).
	FuelWindow time.Duration
	// AffectedLimit is the affected stations' limit the lap asks.
	AffectedLimit int
	// MotorwaysLimit is the motorway catalogue's limit the site's Land page
	// asks: the operation's default, as it asks none (#402).
	MotorwaysLimit int
}

// Run runs the lap and calls open when it ends, whatever its outcome: a
// lap that cannot run, fails or outlasts its deadline leaves the questions
// it did not warm to be read on their requests, as before the keepers, and
// is logged with what it left cold.
func Run(ctx context.Context, set Settings, keys Keys, site Site, kept Kept, now func() time.Time, log *slog.Logger, open func()) {
	defer open()
	if set.KeyID == "" {
		log.Info("kept: no start lap", "reason", "no site key (db.kept_key_id)")
		return
	}
	start := now()
	ctx, cancel := context.WithTimeout(ctx, set.Deadline)
	defer cancel()
	key, err := keys.Lookup(ctx, set.KeyID)
	if err != nil {
		log.Warn("kept: start lap skipped", "reason", "site key not read", "err", err)
		return
	}
	// The questions are asked for the site key's audience, as a request of
	// it is (the licence envelope's row rule): the kept reads they register
	// are the ones its requests find.
	lap := ctx
	ctx = access.WithAudience(ctx, key.Audience)
	asked := func(question string, err error) {
		if err != nil {
			log.Warn("kept: start lap question failed", "question", question, "err", err)
		}
	}
	// One Land registers every Land; the whole country (de, the national
	// state page) is kept apart and registers itself.
	for _, state := range []string{"01", "de"} {
		for _, q := range set.Land {
			q.State = state
			if q.Horizon > 0 {
				at := now()
				q.From, q.Until = at, at.Add(q.Horizon)
			}
			_, err := site.RoadConditions(ctx, key, q)
			asked("land", err)
		}
	}
	// The whole country's own questions (the News page's), of it alone.
	for _, q := range set.National {
		q.State = "de"
		_, err := site.RoadConditions(ctx, key, q)
		asked("national_land", err)
	}
	_, err = site.National(ctx, key, set.FuelWindow)
	asked("national", err)
	_, _, err = site.AffectedStations(ctx, key, set.AffectedLimit, "")
	asked("affected_stations", err)
	// The exit catalogue (#357): one page registers the kept read every
	// page of it is cut from.
	_, _, err = site.CataloguePage(ctx, key, catalogue.Query{Kind: catalogue.Exits, Limit: 1})
	asked("catalogue_exits", err)
	// The road catalogue: one page registers the lasting roads' reads, which
	// are not computed yet at the start.
	if _, _, err = site.CataloguePage(ctx, key, catalogue.Query{Kind: catalogue.Roads, Limit: 1}); !errors.Is(err, catalogue.ErrNotComputed) {
		asked("catalogue_roads", err)
	}
	// The large and fast charging sites: one page registers the energy index.
	if _, _, err = site.CataloguePage(ctx, key, catalogue.Query{Kind: catalogue.Charging, Limit: 1, MinKw: 1}); !errors.Is(err, energy.ErrIndexNotComputed) {
		asked("catalogue_charging", err)
	}
	// The motorway catalogue every Land page reads (#402): its question
	// registers the list, and the lamps of the roads it names.
	_, err = site.Motorways(ctx, key, roads.CatalogueQuery{Limit: set.MotorwaysLimit})
	asked("motorways", err)
	// A Land's service alerts (#402): one Land registers the read every
	// Land is answered from.
	_, err = site.StateAlerts(ctx, key, "01", 1)
	asked("state_alerts", err)
	// Germany now, every tile: its question registers each tile's read.
	_, err = site.Now(ctx, key, nowtiles.Topics)
	asked("germany_now", err)
	// Each kept read runs for the audience that registered it, never the
	// lap's.
	cold := kept.WarmKept(lap)
	took := now().Sub(start)
	if len(cold) > 0 {
		log.Warn("kept: start lap incomplete", "cold", cold, "took_ms", took.Milliseconds(), "deadline_s", set.Deadline.Seconds())
		return
	}
	log.Info("kept: start lap done", "took_ms", took.Milliseconds())
}
