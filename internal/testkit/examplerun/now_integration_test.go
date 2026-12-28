//go:build integration

package examplerun_test

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"slices"
	"testing"

	"github.com/jackc/pgx/v5"

	"github.com/mavrovde/viafrei-api/api"
	"github.com/mavrovde/viafrei-api/internal/domain/catalogue"
	"github.com/mavrovde/viafrei-api/internal/fixtures"
	"github.com/mavrovde/viafrei-api/internal/runtime/wire"
	"github.com/mavrovde/viafrei-api/internal/testkit/pgtest"
	"github.com/mavrovde/viafrei-api/internal/testkit/req"
)

// nowKey is the key Germany now's example presents (api/examples/
// getGermanyNow.json): the site scope and the families the tiles read.
var nowKey = &api.Key{UseClass: "consumer", Audience: "own", Scopes: []string{"site", "transit", "places", "roads"},
	Sources: []string{"delfi_static", "tripupdates", "db_stada", "bkg_gvisys", "autobahn", "nms_events", "bast_lcl"}}

// owned runs statement on the examples' database as its owner.
func owned(t *testing.T, statement string) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), pgtest.SetupBound)
	defer cancel()
	conn, err := pgx.Connect(ctx, db.OwnerURL)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = conn.Close(ctx) }()
	if _, err := conn.Exec(ctx, statement); err != nil {
		t.Fatal(err)
	}
}

// TestGermanyNowAnswersEveryTopicOnTheFixture: on the fixture set, every
// tile of Germany now answers ok, each crediting the real families it read.
// The punctuality tile reads the platform's live view, the half hour before
// the database's own clock, so reports of the main station are planted two
// minutes before it for this test alone; the recorded example asks the
// other tiles, which are read at the service's clock.
func TestGermanyNowAnswersEveryTopicOnTheFixture(t *testing.T) {
	req.Covers(t, "DX-003")
	owned(t, `select vf_test.ensure_day('public.transit_delays', now());
	 insert into public.transit_delays (observed_at, feed_ts, trip_id, stop_id, stop_sequence, delay_s, schedule_relationship, source)
	 select now() - interval '2 minutes', now() - interval '2 minutes', v.trip, '`+fixtures.NowStation+`', 1, v.delay, 'SCHEDULED', 'delfi_rt_tu'
	 from (values ('ex-live-1', 900), ('ex-live-2', 60), ('ex-live-3', 30)) v(trip, delay)`)
	t.Cleanup(func() {
		owned(t, `delete from public.transit_delays where trip_id like 'ex-live-%' and source = 'delfi_rt_tu'`)
	})
	cfg, st := load(t)
	status, body := ask(t, cfg, st, api.Example{Request: "/v1/germany/now", Key: nowKey})
	if status != http.StatusOK {
		t.Fatalf("answered %d: %s", status, body)
	}
	var out struct {
		Data struct {
			Topics map[string]struct {
				Outcome string   `json:"outcome"`
				Sources []string `json:"sources"`
			} `json:"topics"`
		} `json:"data"`
	}
	if err := json.Unmarshal(body, &out); err != nil {
		t.Fatal(err)
	}
	credits := map[string][]string{
		"punctuality": {"tripupdates"},
		"station":     {"tripupdates", "delfi_static", "db_stada"},
		"reports":     {"autobahn", "bast_lcl"},
		"jams":        {"nms_events", "autobahn", "bkg_gvisys"},
	}
	for topic, families := range credits {
		tile, ok := out.Data.Topics[topic]
		if !ok || tile.Outcome != "ok" {
			t.Errorf("%s: outcome %q, want ok: %s", topic, tile.Outcome, body)
			continue
		}
		for _, f := range families {
			if !slices.Contains(tile.Sources, f) {
				t.Errorf("%s credits %v, not %s", topic, tile.Sources, f)
			}
		}
	}
}

// TestEveryCatalogueKindAnswersOnTheFixture: each kind of the catalogue
// answers 200 on the fixture set, to a key with the site scope and every
// scope and family the register holds; the kinds the fixture's families
// supply list entries (the stations, the gazetteer's place pages, the Länder,
// the location-code list's exits). The charging page list and the Länder's
// road families are not planted: those kinds answer empty.
func TestEveryCatalogueKindAnswersOnTheFixture(t *testing.T) {
	req.Covers(t, "DX-003")
	cfg, st := load(t)
	reg, err := st.Register(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	key := &api.Key{UseClass: "consumer", Audience: "own", Scopes: []string{"site", "transit", "places", "roads", "energy", "parking", "weather", "rules"}}
	for _, s := range reg {
		key.Sources = append(key.Sources, s.Family)
	}
	// The lasting roads are kept, as in service: no request reads them.
	k := wire.KeptSettings(cfg)
	st.WithKeeper(k.RefreshAt, k.StaleFor, k.Idle, k.Timeout, k.ReadsAtOnce).WithRoadsKeeper(k.RoadsRefreshAt, k.RoadsStaleFor, k.RoadsTimeout, k.RoadsLeastPercent).
		WithKeptRoom(k.MaxEntries, k.MaxBytes, k.ReservedPercent)
	if _, err := st.LastingRoads(context.Background(), []string{catalogue.ExitRegisterFamily, catalogue.GazetteerFamily}); !errors.Is(err, catalogue.ErrNotComputed) {
		t.Fatalf("the lasting roads before they are read: %v", err)
	}
	if cold := st.WarmKept(context.Background()); len(cold) > 0 {
		t.Fatalf("not read: %v", cold)
	}
	listed := []catalogue.Kind{catalogue.Stations, catalogue.Places, catalogue.States, catalogue.Exits}
	for _, k := range catalogue.Kinds {
		t.Run(string(k), func(t *testing.T) {
			t.Parallel()
			status, body := ask(t, cfg, st, api.Example{Request: "/v1/catalogue/" + string(k) + "?limit=5", Key: key})
			var out struct {
				Data struct {
					Total int `json:"total"`
				} `json:"data"`
			}
			if status != http.StatusOK || json.Unmarshal(body, &out) != nil || slices.Contains(listed, k) && out.Data.Total == 0 {
				t.Errorf("%s: answered %d with %d entries: %s", k, status, out.Data.Total, body)
			}
		})
	}
}
