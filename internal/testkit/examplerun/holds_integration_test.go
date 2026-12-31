//go:build integration

package examplerun_test

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/mavrovde/viafrei-api/api"
	"github.com/mavrovde/viafrei-api/internal/adapters/httpapi"
	"github.com/mavrovde/viafrei-api/internal/adapters/store"
	"github.com/mavrovde/viafrei-api/internal/domain/answers"
	"github.com/mavrovde/viafrei-api/internal/runtime/config"
	"github.com/mavrovde/viafrei-api/internal/runtime/wire"
	"github.com/mavrovde/viafrei-api/internal/testkit/req"
)

// holdArrives is how long a source taken back may still be answered while a
// loader writes: the versions' and the register's own intervals (often) with a
// read of each, on a busy machine, and less than db.register_gather, whose
// default stands.
const holdArrives = 1500 * time.Millisecond

// often are the settings that have the service read what decides over a hold
// several times a second, so that a test sees the hold arrive in under one.
var often = []string{"VFAPI_CACHE_VERSIONS_TTL=300ms", "VFAPI_DB_REGISTER_SNAPSHOT_TTL=100ms", "VFAPI_DB_PROVENANCE_SNAPSHOT_TTL=200ms",
	"VFAPI_DB_REGISTER_STALE_FOR=1s", "VFAPI_DB_PROVENANCE_STALE_FOR=1s"}

// held is the whole service over the fixtures with its keepers at work, asked
// one question whose answer credits family.
type held struct {
	ask         func(tag string) (status int, etag string, credits []string)
	facts       func(source, facts string)
	write       func(sql string)
	family      string
	rules, open string
}

func holds(t *testing.T, cfg *config.Config, st *store.Store) held {
	t.Helper()
	ctx, stop := context.WithCancel(t.Context())
	k := wire.KeptSettings(cfg)
	st.WithAnswers((*answers.Set).Take).WithKeeper(k.RefreshAt, k.StaleFor, k.Idle, k.Timeout, k.ReadsAtOnce).WithFamilyRulings(k.FamilyRulings).
		WithKeptRoom(k.MaxEntries, k.MaxBytes, k.ReservedPercent)
	versions := httpapi.NewKeptVersions(st, cfg.Cache.VersionsTTL, slog.New(slog.DiscardHandler))
	done := make(chan struct{}, 4)
	for _, keep := range []func(){func() { st.KeepRegister(ctx) }, func() { st.KeepProvenance(ctx) }, func() { versions.Keep(ctx) }, func() { st.Keep(ctx, k.Tick) }} {
		go func() { keep(); done <- struct{}{} }()
	}
	t.Cleanup(func() {
		stop()
		for range cap(done) {
			<-done
		}
	})

	const question = "/v1/charging-options?at=47.62,7.79&radius_m=20000&limit=2"
	key := &api.Key{UseClass: "commercial", Audience: "public", Scopes: []string{"energy"}}
	reg, err := st.Register(ctx)
	if err != nil {
		t.Fatal(err)
	}
	for _, s := range reg {
		key.Sources = append(key.Sources, s.Family)
	}
	h := service(t, cfg, st, key, versions)
	// ask answers the status, the tag and the families the answer credits.
	ask := func(tag string) (int, string, []string) {
		r := httptest.NewRequestWithContext(ctx, http.MethodGet, question, nil)
		r.Header.Set("Authorization", "Bearer example")
		if tag != "" {
			r.Header.Set("If-None-Match", tag)
		}
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		var out struct {
			Meta struct {
				Attribution []struct {
					Family string `json:"family"`
				} `json:"attribution"`
			} `json:"meta"`
		}
		_ = json.Unmarshal(w.Body.Bytes(), &out)
		var credits []string
		for _, a := range out.Meta.Attribution {
			credits = append(credits, a.Family)
		}
		return w.Code, w.Header().Get("ETag"), credits
	}
	status, _, credits := ask("")
	if status != http.StatusOK || len(credits) == 0 {
		t.Fatalf("answered %d, credits %v", status, credits)
	}
	family := credits[0]

	conn, err := pgx.Connect(ctx, db.OwnerURL)
	if err != nil {
		t.Fatal(err)
	}
	write := func(sql string) {
		t.Helper()
		if _, err := conn.Exec(context.WithoutCancel(ctx), sql); err != nil {
			t.Fatalf("%s: %v", sql, err)
		}
	}
	const open = `{"topic": "energy", "notes": [], "display": {"shown": true, "audience": "public", "class": null, "terms_gate": null, "hold_reason": null, "origin_restriction": null},
  "licence": {"share_alike": false, "share_alike_database": false, "use_classes": ["consumer", "non_commercial", "commercial"], "consumer_answers_only": false, "no_redistribution": false}}`
	facts := func(source, facts string) {
		t.Helper()
		write(`insert into public.source_facts (source_id, facts, ruling, config_sha256) values ('` + source + `', '` + facts + `', '{}', 'x')
 on conflict (source_id) do update set facts = excluded.facts, updated_at = now()`)
	}
	var rules string
	if err := conn.QueryRow(ctx, `select pg_get_viewdef('public.contract_source_rules'::regclass)`).Scan(&rules); err != nil {
		t.Fatal(err)
	}
	rules = strings.TrimSuffix(strings.TrimSpace(rules), ";")
	write(`set session_replication_role = replica`) // the facts alone, without their source's own row
	facts(family, open)
	t.Cleanup(func() {
		write(`create or replace view public.contract_source_rules as ` + rules)
		write(`delete from public.source_facts where source_id in ('` + family + `', 'a_loader_writes_it')`)
		_ = conn.Close(context.Background())
	})
	return held{ask: ask, facts: facts, write: write, family: family, rules: rules, open: open}
}

// While a loader writes one source after another, as set by default, a source
// taken back leaves the answers as soon as when nobody writes: the stored
// answer is neither replayed nor confirmed (304), whichever way it is held: by
// its rule, by its own facts, or by a use class withdrawn.
func TestASourceTakenBackLeavesTheStoredAnswersWhileALoaderWrites(t *testing.T) {
	req.Covers(t, "SEC-030")
	cfg, st := load(t, often...)
	w := holds(t, cfg, st)
	ask, facts, write, family, rules, open := w.ask, w.facts, w.write, w.family, w.rules, w.open
	// until waits, the loader writing meanwhile, for ok, and answers how long.
	until := func(t *testing.T, what string, within time.Duration, ok func() bool) {
		t.Helper()
		for from := time.Now(); !ok(); time.Sleep(50 * time.Millisecond) {
			if time.Since(from) > within {
				t.Fatalf("%s: not within %s", what, within)
			}
			facts("a_loader_writes_it", open)
		}
	}

	for name, c := range map[string]struct{ hold, release func() }{
		"its rule holds it": {
			hold: func() {
				write(`create or replace view public.contract_source_rules as
 select * from (values (-1, '^` + family + `$', false, 'public', 'open', null::text, 'some_reason', null::text)) t(priority, pattern, excluded, audience, display_class, terms_gate, hold_reason, origin_restriction)
 union all ` + rules)
			},
			release: func() { write(`create or replace view public.contract_source_rules as ` + rules) },
		},
		"its facts do not show it": {
			hold:    func() { facts(family, strings.Replace(open, `"shown": true`, `"shown": false`, 1)) },
			release: func() { facts(family, open) },
		},
		"its use class is withdrawn": {
			hold:    func() { facts(family, strings.Replace(open, `, "commercial"]`, `]`, 1)) },
			release: func() { facts(family, open) },
		},
	} {
		t.Run(name, func(t *testing.T) {
			var tag string
			until(t, "the source is answered", 4*holdArrives, func() bool {
				status, etag, credits := ask("")
				tag = etag
				return status == http.StatusOK && slices.Contains(credits, family) && etag != ""
			})
			// The loader is at work: its last changes were read already.
			from := time.Now()
			until(t, "the loader writes", holdArrives, func() bool { return time.Since(from) > 2*cfg.Cache.VersionsTTL })
			if status, _, credits := ask(""); status != http.StatusOK || !slices.Contains(credits, family) {
				t.Fatalf("answered %d, credits %v before it is held", status, credits)
			}
			c.hold()
			until(t, "a new answer without it", holdArrives, func() bool {
				_, _, credits := ask("")
				return !slices.Contains(credits, family)
			})
			until(t, "the answer held by the client is not confirmed", holdArrives, func() bool {
				status, _, _ := ask(tag)
				return status != http.StatusNotModified
			})
			c.release()
		})
	}
}

// failing is a connection whose writes that name one of the statements fail
// while on.
type failing struct {
	net.Conn
	on *atomic.Bool
}

func (c failing) Write(b []byte) (int, error) {
	if c.on.Load() && bytes.Contains(b, []byte("api_register\x00")) {
		_ = c.Close()
		return 0, errors.New("the register is not read")
	}
	return c.Conn.Write(b)
}

// While the register cannot be read and the versions can, a source taken back
// comes out of no stored answer, not as the stale one of a storage that fails
// (cache.stale_if_error) either.
func TestASourceTakenBackIsNotServedStaleWhileTheRegisterFails(t *testing.T) {
	req.Covers(t, "SEC-030")
	cfg, _ := load(t, often...)
	pc, err := store.PoolConfig(cfg)
	if err != nil {
		t.Fatal(err)
	}
	var on atomic.Bool
	var d net.Dialer
	pc.ConnConfig.DialFunc = func(ctx context.Context, network, addr string) (net.Conn, error) {
		c, err := d.DialContext(ctx, network, addr)
		return failing{c, &on}, err
	}
	pool, err := pgxpool.NewWithConfig(t.Context(), pc)
	if err != nil {
		t.Fatal(err)
	}
	st := store.New(pool, cfg)
	t.Cleanup(st.Close)
	w := holds(t, cfg, st)
	t.Cleanup(func() { on.Store(false) })
	if status, _, credits := w.ask(""); status != http.StatusOK || !slices.Contains(credits, w.family) {
		t.Fatalf("answered %d, credits %v", status, credits)
	}
	before, err := st.FreshnessVersions(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	on.Store(true)
	w.facts(w.family, strings.Replace(w.open, `"shown": true`, `"shown": false`, 1))
	// The stored answer is there to be served stale, for minutes, and is not:
	// the request is refused, and so is the one after it.
	const more = 2
	for from, refused := time.Now(), 0; refused < more; time.Sleep(20 * time.Millisecond) {
		status, _, credits := w.ask("")
		switch {
		case status == http.StatusServiceUnavailable:
			refused++
		case refused > 0:
			t.Fatalf("answered %d, credits %v, after a request was refused", status, credits)
		case time.Since(from) > holdArrives:
			t.Fatalf("answered %d, credits %v, %s after the source was taken back and with a register that cannot be read", status, credits, time.Since(from))
		}
	}
	after, err := st.FreshnessVersions(t.Context())
	if err != nil || after.Register == before.Register {
		t.Errorf("the versions read: %v, the fingerprint is another: %v", err, after.Register != before.Register)
	}
}
