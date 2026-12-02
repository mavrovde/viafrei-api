package httpapi_test

import (
	"encoding/json"
	"net/http"
	"testing"
	"time"

	"github.com/mavrovde/viafrei-api/internal/adapters/httpapi"
	"github.com/mavrovde/viafrei-api/internal/app/opsstats"
	"github.com/mavrovde/viafrei-api/internal/buildinfo"
	"github.com/mavrovde/viafrei-api/internal/domain/access"
	"github.com/mavrovde/viafrei-api/internal/runtime/config"
)

type fakeStatements struct {
	rep  opsstats.Report
	err  error
	asks []time.Duration
}

func (f *fakeStatements) Window(d time.Duration) (opsstats.Report, error) {
	f.asks = append(f.asks, d)
	return f.rep, f.err
}

func statementsHandler(t *testing.T, st httpapi.StatementStats, scopes ...access.Scope) http.Handler {
	t.Helper()
	p := principal("consumer")
	p.Key.Plan.Scopes = scopes
	cfg := config.Defaults()
	cfg.Ops.SampleInterval = 10 * time.Second
	d := httpapi.Deps{Config: cfg, Build: buildinfo.Info{Version: "t", Commit: "c"}, ContractVersion: "0.1", Auth: &fakeAuth{p: p}, Sources: &fakeSources{register: fixtureRegister}}
	if st != nil {
		d.Statements = st
	}
	h, err := httpapi.NewHandler(d)
	if err != nil {
		t.Fatal(err)
	}
	return h
}

type statementsBody struct {
	Data struct {
		Window struct {
			From, To time.Time
			Seconds  int64
		}
		Statements []struct {
			Name                                                string
			QueryID                                             *string
			Since                                               *time.Time
			Held                                                bool
			Calls, Plans, Rows                                  int64
			PlanMs, ExecMs                                      float64
			SharedBlocksRead, TempBlocksRead, TempBlocksWritten int64
			Plan                                                []struct {
				Type     string
				Relation *string
			}
			SeqScans []struct {
				Relation string
				Bytes    *int64
				Rows     *int64
			}
			ExplainError *string
		}
	}
	Links struct{ Self string }
}

func TestTheStatementStatsAnswerTheWindowFromMemory(t *testing.T) {
	tRows := int64(12000)
	from := time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC)
	f := &fakeStatements{rep: opsstats.Report{
		From: from, To: from.Add(70 * time.Second),
		Rows: []opsstats.Row{
			{Name: "api_a", Held: true, Since: from.Add(10 * time.Second), Plan: &opsstats.Plan{QueryID: -7, Nodes: []opsstats.Node{{Type: "Limit"}, {Type: opsstats.SeqScan, Relation: "public.t"}, {Type: opsstats.SeqScan, Relation: "public.u"}}},
				Delta: opsstats.Counters{Calls: 9, Plans: 1, PlanMs: 0.5, ExecMs: 12.25, Rows: 90, SharedBlocksRead: 3, TempBlocksRead: 4, TempBlocksWritten: 5}},
			{Name: "api_b", ExplainError: "no plan"},
		},
		RelationSizes: map[string]opsstats.Size{"public.t": {Bytes: 8192, Rows: &tRows}},
	}}
	h := statementsHandler(t, f, access.ScopeOps)
	w := do(t, h, http.MethodGet, "/v1/ops/statements?windowS=60", bearer)
	if w.Code != http.StatusOK || w.Header().Get("Cache-Control") != "no-store" {
		t.Fatalf("%d %v %s", w.Code, w.Header(), w.Body)
	}
	var b statementsBody
	if err := json.Unmarshal(w.Body.Bytes(), &b); err != nil {
		t.Fatal(err)
	}
	if len(f.asks) != 1 || f.asks[0] != time.Minute || b.Data.Window.Seconds != 70 || !b.Data.Window.From.Equal(from) || b.Links.Self == "" {
		t.Fatalf("the window: %v %+v", f.asks, b.Data.Window)
	}
	a, c := b.Data.Statements[0], b.Data.Statements[1]
	if a.Name != "api_a" || *a.QueryID != "-7" || !a.Since.Equal(from.Add(10*time.Second)) || !a.Held || a.Calls != 9 || a.Plans != 1 || a.PlanMs != 0.5 || a.ExecMs != 12.25 || a.Rows != 90 ||
		a.SharedBlocksRead != 3 || a.TempBlocksRead != 4 || a.TempBlocksWritten != 5 || a.ExplainError != nil {
		t.Fatalf("api_a: %+v", a)
	}
	if len(a.Plan) != 3 || a.Plan[0].Relation != nil || *a.Plan[1].Relation != "public.t" || len(a.SeqScans) != 2 ||
		*a.SeqScans[0].Bytes != 8192 || *a.SeqScans[0].Rows != 12000 || a.SeqScans[1].Relation != "public.u" || a.SeqScans[1].Bytes != nil || a.SeqScans[1].Rows != nil {
		t.Fatalf("api_a's plan: %+v %+v", a.Plan, a.SeqScans)
	}
	if c.QueryID != nil || c.Since != nil || c.Held || *c.ExplainError != "no plan" || len(c.Plan) != 0 || len(c.SeqScans) != 0 {
		t.Fatalf("api_b: %+v", c)
	}
	// The default window, and one out of range.
	do(t, h, http.MethodGet, "/v1/ops/statements", bearer)
	if f.asks[1] != time.Minute {
		t.Fatalf("the default window %v", f.asks[1])
	}
	assertProblem(t, do(t, h, http.MethodGet, "/v1/ops/statements?windowS=0", bearer), http.StatusBadRequest, "invalid-parameter")
}

func TestTheStatementStatsNeedTheOpsScopeAndASample(t *testing.T) {
	f := &fakeStatements{}
	// A key without the ops scope, even with every family scope.
	assertProblem(t, do(t, statementsHandler(t, f, "places", "energy", "roads", "transit"), http.MethodGet, "/v1/ops/statements", bearer), http.StatusForbidden, "scope-denied")
	if len(f.asks) != 0 {
		t.Fatal("a refused key read the statistics")
	}
	// Switched off: no keeper, or one whose sampling is off.
	assertProblem(t, do(t, statementsHandler(t, nil, access.ScopeOps), http.MethodGet, "/v1/ops/statements", bearer), http.StatusNotFound, "feature-disabled")
	f.err = opsstats.ErrOff
	assertProblem(t, do(t, statementsHandler(t, f, access.ScopeOps), http.MethodGet, "/v1/ops/statements", bearer), http.StatusNotFound, "feature-disabled")
	// Not yet two samples: retryable after one interval.
	f.err = opsstats.ErrNoWindow
	w := do(t, statementsHandler(t, f, access.ScopeOps), http.MethodGet, "/v1/ops/statements", bearer)
	assertProblem(t, w, http.StatusServiceUnavailable, "upstream-unavailable")
	if w.Header().Get("Retry-After") != "10" {
		t.Fatalf("Retry-After %q", w.Header().Get("Retry-After"))
	}
}
