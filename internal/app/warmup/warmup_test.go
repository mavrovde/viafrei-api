package warmup_test

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/mavrovde/viafrei-api/internal/app/features"
	"github.com/mavrovde/viafrei-api/internal/app/warmup"
	"github.com/mavrovde/viafrei-api/internal/domain/access"
	"github.com/mavrovde/viafrei-api/internal/domain/catalogue"
	"github.com/mavrovde/viafrei-api/internal/domain/energy"
	"github.com/mavrovde/viafrei-api/internal/domain/now"
	"github.com/mavrovde/viafrei-api/internal/domain/roads"
	"github.com/mavrovde/viafrei-api/internal/domain/transit"
)

var at = time.Date(2026, 12, 3, 20, 0, 0, 0, time.UTC)

// fake records the lap's steps in order.
type fake struct {
	// index is what a question of the energy index fails with, strong the last.
	index    error
	strong   catalogue.Query
	steps    []string
	land     []roads.AreaQuery
	gotKey   string
	lookup   error
	answer   error
	cold     []string
	deadline bool
	win      time.Duration
	limit    int
	audience access.Audience
	asked    []access.Audience
	page     catalogue.Query
	warmFor  access.Audience
	motorQ   roads.CatalogueQuery
	alertsOf string
	topics   []now.Topic
	roads    error
}

func (f *fake) Lookup(_ context.Context, id string) (access.Record, error) {
	f.steps = append(f.steps, "lookup")
	f.gotKey = id
	return access.Record{Audience: f.audience}, f.lookup
}

func (f *fake) RoadConditions(ctx context.Context, _ access.Record, q roads.AreaQuery) (features.Conditions, error) {
	f.steps = append(f.steps, "land")
	f.land = append(f.land, q)
	f.asked = append(f.asked, access.AudienceOf(ctx))
	return features.Conditions{}, f.answer
}

func (f *fake) National(_ context.Context, _ access.Record, win time.Duration) (features.NationalAnswer, error) {
	f.steps = append(f.steps, "national")
	f.win = win
	return features.NationalAnswer{}, f.answer
}

func (f *fake) AffectedStations(_ context.Context, _ access.Record, limit int, _ string) ([]transit.Affected, features.Answer[struct{}], error) {
	f.steps = append(f.steps, "affected")
	f.limit = limit
	return nil, features.Answer[struct{}]{}, f.answer
}

func (f *fake) CataloguePage(ctx context.Context, _ access.Record, q catalogue.Query) (catalogue.Page, features.Answer[struct{}], error) {
	f.steps = append(f.steps, string(q.Kind))
	f.asked = append(f.asked, access.AudienceOf(ctx))
	if q.Kind == catalogue.Charging {
		f.strong = q
		return catalogue.Page{}, features.Answer[struct{}]{}, f.index
	}
	if q.Kind == catalogue.Roads && f.roads != nil {
		return catalogue.Page{}, features.Answer[struct{}]{}, f.roads
	}
	f.page = q
	return catalogue.Page{}, features.Answer[struct{}]{}, f.answer
}

func (f *fake) Motorways(ctx context.Context, _ access.Record, q roads.CatalogueQuery) (features.MotorwaysAnswer, error) {
	f.steps = append(f.steps, "motorways")
	f.motorQ = q
	f.asked = append(f.asked, access.AudienceOf(ctx))
	return features.MotorwaysAnswer{}, f.answer
}

func (f *fake) StateAlerts(ctx context.Context, _ access.Record, land string, _ int) (features.StateAlertsAnswer, error) {
	f.steps = append(f.steps, "alerts")
	f.alertsOf = land
	f.asked = append(f.asked, access.AudienceOf(ctx))
	return features.StateAlertsAnswer{}, f.answer
}

func (f *fake) Now(ctx context.Context, _ access.Record, topics []now.Topic) (features.NowAnswer, error) {
	f.steps = append(f.steps, "now")
	f.topics = topics
	f.asked = append(f.asked, access.AudienceOf(ctx))
	return features.NowAnswer{}, f.answer
}

func (f *fake) WarmKept(ctx context.Context) []string {
	f.steps = append(f.steps, "warm")
	_, f.deadline = ctx.Deadline()
	f.warmFor = access.AudienceOf(ctx)
	return f.cold
}

var set = warmup.Settings{
	KeyID:    "site",
	Deadline: 90 * time.Second,
	Land: []roads.AreaQuery{
		{Limit: 100},
		{Limit: 100, Filter: roads.Filter{Horizon: 7 * 24 * time.Hour, Ahead: true}},
	},
	National:       []roads.AreaQuery{{Limit: 100, MinDuration: 24 * time.Hour}},
	FuelWindow:     time.Hour,
	AffectedLimit:  10,
	MotorwaysLimit: 200,
}

func run(t *testing.T, f *fake, s warmup.Settings) (string, bool) {
	t.Helper()
	var buf bytes.Buffer
	opened := false
	warmup.Run(context.Background(), s, f, f, f, func() time.Time { return at }, slog.New(slog.NewTextHandler(&buf, nil)), func() {
		f.steps = append(f.steps, "open")
		opened = true
	})
	return buf.String(), opened
}

// The lap asks every site question with the site's key, as the site does,
// reads every key they registered under its deadline, and only then opens.
func TestTheLapAsksTheSitesQuestionsThenWarmsThenOpens(t *testing.T) {
	// The lasting roads are not computed before the lap reads them.
	f := &fake{roads: catalogue.ErrNotComputed, index: energy.ErrIndexNotComputed}
	log, opened := run(t, f, set)
	want := []string{"lookup", "land", "land", "land", "land", "land", "national", "affected", "exits", "roads", "charging", "motorways", "alerts", "now", "warm", "open"}
	if !opened || !slices.Equal(f.steps, want) {
		t.Fatalf("steps %v, want %v", f.steps, want)
	}
	// A question of the large sites registers the energy index.
	if f.strong != (catalogue.Query{Kind: catalogue.Charging, Limit: 1, MinKw: 1}) || strings.Contains(log, "catalogue_charging") {
		t.Fatalf("asked %+v for the energy index, log %q", f.strong, log)
	}
	if f.gotKey != "site" || f.win != time.Hour || f.limit != 10 || !f.deadline {
		t.Fatalf("asked with key %q, window %v, limit %d, deadline %t", f.gotKey, f.win, f.limit, f.deadline)
	}
	// Each question of one Land, then of the whole country, then the whole
	// country's own.
	var states []string
	for _, q := range f.land {
		states = append(states, q.State)
	}
	if !slices.Equal(states, []string{"01", "01", "de", "de", "de"}) || f.land[4].MinDuration != 24*time.Hour {
		t.Fatalf("the Land questions asked of %v, want one Land's and the whole country's", states)
	}
	if q := f.land[1]; !q.From.Equal(at) || !q.Until.Equal(at.Add(7*24*time.Hour)) {
		t.Fatalf("the horizon question's window %v..%v, want the lap's instant and its horizon", q.From, q.Until)
	}
	// #402: the catalogue as the site's Land page asks it, every road with
	// the operation's limit; a Land's service alerts.
	if f.motorQ != (roads.CatalogueQuery{Limit: 200}) || f.alertsOf != "01" || !slices.Equal(f.topics, now.Topics) {
		t.Fatalf("motorways asked %+v, alerts of %q, Germany now of %v", f.motorQ, f.alertsOf, f.topics)
	}
	if !f.land[0].From.IsZero() {
		t.Fatal("a question without a horizon was given a window")
	}
	if !strings.Contains(log, `msg="kept: start lap done"`) || strings.Contains(log, "question failed") {
		t.Fatalf("no done line: %q", log)
	}
}

// A lap past its deadline, or with keys it could not read, opens and names
// the keys it left cold.
func TestADeadlineNamesTheUnwarmedKeys(t *testing.T) {
	f := &fake{cold: []string{"national:roads|0|r1", "land_road_conditions:09|x"}}
	log, opened := run(t, f, set)
	if !opened {
		t.Fatal("not opened")
	}
	for _, want := range []string{`msg="kept: start lap incomplete"`, "national:roads|0|r1", "land_road_conditions:09|x", "deadline_s=90"} {
		if !strings.Contains(log, want) {
			t.Fatalf("log %q lacks %q", log, want)
		}
	}
}

// A question that fails is logged and the lap goes on: the others are
// warmed.
func TestAFailedQuestionIsLoggedAndTheLapGoesOn(t *testing.T) {
	f := &fake{answer: errors.New("storage refused")}
	log, opened := run(t, f, set)
	if !opened || !slices.Contains(f.steps, "warm") {
		t.Fatalf("steps %v", f.steps)
	}
	for _, q := range []string{"question=land", "question=national", "question=affected_stations", "question=catalogue_exits", "question=catalogue_roads", "question=motorways", "question=state_alerts", "question=germany_now"} {
		if !strings.Contains(log, q) {
			t.Fatalf("log %q lacks %q", log, q)
		}
	}
}

// Without a site key, or when it cannot be read, the instance is ready
// without a lap, as before the keepers, and says why.
func TestNoLapWithoutTheSiteKey(t *testing.T) {
	f := &fake{}
	s := set
	s.KeyID = ""
	log, opened := run(t, f, s)
	if !opened || !slices.Equal(f.steps, []string{"open"}) || !strings.Contains(log, `msg="kept: no start lap"`) {
		t.Fatalf("no key: steps %v, log %q", f.steps, log)
	}
	f = &fake{lookup: errors.New("unknown key")}
	log, opened = run(t, f, set)
	if !opened || !slices.Equal(f.steps, []string{"lookup", "open"}) || !strings.Contains(log, `msg="kept: start lap skipped"`) {
		t.Fatalf("key not read: steps %v, log %q", f.steps, log)
	}
}

// The questions are asked for the site key's audience, as its requests are:
// an own key's lap warms the own kept reads its requests find.
func TestTheLapAsksForTheSiteKeysAudience(t *testing.T) {
	f := &fake{audience: access.AudienceOwn}
	run(t, f, set)
	if !slices.Equal(f.asked, slices.Repeat([]access.Audience{access.AudienceOwn}, 11)) || f.page.Kind != catalogue.Roads {
		t.Fatalf("asked for %v, want the own audience of the site key", f.asked)
	}
	// The lap reads the kept reads on a context of no audience: each runs
	// for the audience that registered it.
	if f.warmFor != access.AudiencePublic {
		t.Fatalf("warmed for %s, want no audience", f.warmFor)
	}
}
