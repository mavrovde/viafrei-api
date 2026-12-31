//go:build integration

package examplerun_test

import (
	"context"
	"encoding/json"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/mavrovde/viafrei-api/api"
	"github.com/mavrovde/viafrei-api/internal/adapters/httpapi"
	"github.com/mavrovde/viafrei-api/internal/domain/answers"
	"github.com/mavrovde/viafrei-api/internal/runtime/wire"
	"github.com/mavrovde/viafrei-api/internal/testkit/req"
)

// holdArrives is how long a source taken back may still be answered while a
// loader writes: the versions' and the register's own intervals with a read of
// each, on a busy machine, and less than db.register_gather.
const holdArrives = 7 * time.Second

// While a loader writes one source after another, as set by default, a source
// taken back leaves the answers as soon as when nobody writes: the stored
// answer is neither replayed nor confirmed (304), whichever way it is held: by
// its rule, by its own facts, or by a use class withdrawn.
func TestASourceTakenBackLeavesTheStoredAnswersWhileALoaderWrites(t *testing.T) {
	req.Covers(t, "SEC-030")
	cfg, st := load(t)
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
	register := func(source string) {
		t.Helper()
		write(`insert into ingestor.sources (id, name, domain, provider, config_sha256, status, publisher, country, added_in, licence_id, attribution, schedule, registered_by)
 values ('` + source + `', 's', 'd', 'p', repeat('0', 64), 'enabled', 'p', 'DE', '0.2.0', 'l', 'a', '{}', 'test') on conflict (id) do nothing`)
	}
	var rules string
	if err := conn.QueryRow(ctx, `select pg_get_viewdef('public.contract_source_rules'::regclass)`).Scan(&rules); err != nil {
		t.Fatal(err)
	}
	rules = strings.TrimSuffix(strings.TrimSpace(rules), ";")
	register(family)
	register("a_loader_writes_it")
	facts(family, open)
	t.Cleanup(func() {
		write(`create or replace view public.contract_source_rules as ` + rules)
		write(`delete from public.source_facts where source_id in ('` + family + `', 'a_loader_writes_it')`)
		write(`delete from ingestor.sources where id in ('` + family + `', 'a_loader_writes_it') and registered_by = 'test'`)
		_ = conn.Close(context.Background())
	})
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
			until(t, "the loader writes", holdArrives, func() bool { return time.Since(from) > 1500*time.Millisecond })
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
