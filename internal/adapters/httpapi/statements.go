package httpapi

import (
	"context"
	"errors"
	"strconv"
	"time"

	"github.com/danielgtaylor/huma/v2"

	"github.com/mavrovde/viafrei-api/internal/app/opsstats"
)

// StatementStats is the port to the per-statement plan statistics.
type StatementStats interface {
	Window(d time.Duration) (opsstats.Report, error)
}

// StatementStatsInput is the input of listStatementStats.
type StatementStatsInput struct {
	WindowS int `query:"windowS" minimum:"1" maximum:"300" default:"60" doc:"The window in seconds, ending at the newest sample, held to ops.max_window (300 s at most): the answer covers the newest sampled window of at least this length, or the longest one held (window.from and window.to say which)."`
}

// PlanNode is one node of a statement's generic plan.
type PlanNode struct {
	Type     string  `json:"type" example:"Index Scan" doc:"The node's type, as the database names it."`
	Relation *string `json:"relation" nullable:"true" example:"public.stops" doc:"The schema-qualified relation a scan node reads; null for any other node."`
}

// SeqScan is a sequential scan of a statement's generic plan.
type SeqScan struct {
	Relation string `json:"relation" example:"public.stops" doc:"The schema-qualified relation scanned in full."`
	Bytes    *int64 `json:"bytes" nullable:"true" doc:"Its size on disk at the last explain; null when unknown."`
	Rows     *int64 `json:"rows" nullable:"true" doc:"Its rows as the planner estimates them (pg_class.reltuples) at the last explain; null when unknown: the relation was never analysed, or it is gone."`
}

// StatementRow is one named statement's statistics over the window.
type StatementRow struct {
	Name              string     `json:"name" example:"api_stop_board" doc:"The statement's stable name."`
	QueryID           *string    `json:"queryId" nullable:"true" doc:"The query identifier the database keeps its statistics under, in decimal; null while the statement was never explained."`
	Since             *time.Time `json:"since" nullable:"true" doc:"The sample this statement's figures are taken from: window.from, or a later sample when its query identifier was first sampled inside the window (its plan was explained anew to another identifier); null when only the newest sample asked for it, and then its figures are zero."`
	Held              bool       `json:"held" doc:"Whether the database held statistics for the statement at the window's end; false: it never ran since they were reset, or its entry was evicted."`
	Calls             int64      `json:"calls" doc:"Executions in the window, top level only."`
	Plans             int64      `json:"plans" doc:"Times it was planned in the window, every planning counted: a prepared statement's first five runs on a connection are planned with their values (custom plans) before the plan cache weighs its generic plan, so a window that holds them counts them; a statement that then reuses its cached plan is not planned again. A gate on re-planning reads the window after warm-up."`
	PlanMs            float64    `json:"planMs" doc:"Planning time in the window, in milliseconds."`
	ExecMs            float64    `json:"execMs" doc:"Execution time in the window, in milliseconds."`
	Rows              int64      `json:"rows" doc:"Rows answered in the window."`
	SharedBlocksRead  int64      `json:"sharedBlocksRead" doc:"Shared blocks read from outside the buffer cache in the window."`
	TempBlocksRead    int64      `json:"tempBlocksRead" doc:"Temporary blocks read in the window."`
	TempBlocksWritten int64      `json:"tempBlocksWritten" doc:"Temporary blocks written in the window."`
	Plan              []PlanNode `json:"plan" doc:"The nodes of its generic plan, in the plan's order; empty while never explained."`
	SeqScans          []SeqScan  `json:"seqScans" doc:"The relations its generic plan scans in full, in the plan's order."`
	ExplainError      *string    `json:"explainError" nullable:"true" doc:"Why its last explain failed; null when it did not."`
}

// StatementWindow is the window the statistics cover.
type StatementWindow struct {
	From    time.Time `json:"from" doc:"The window's start: the sample its deltas are taken from."`
	To      time.Time `json:"to" doc:"The window's end: the newest sample."`
	Seconds int64     `json:"seconds" doc:"Its length in whole seconds."`
}

// StatementStatsData is the data of listStatementStats.
type StatementStatsData struct {
	Window     StatementWindow `json:"window"`
	Statements []StatementRow  `json:"statements" doc:"Every named statement of the service, by name."`
}

// StatementStatsEnvelope is the enveloped answer of listStatementStats.
type StatementStatsEnvelope struct {
	Data  StatementStatsData `json:"data"`
	Meta  ResponseMeta       `json:"meta"`
	Links Links              `json:"links"`
}

// StatementStatsOutput is the response of listStatementStats.
type StatementStatsOutput struct {
	CacheControl string `header:"Cache-Control"`
	Body         StatementStatsEnvelope
}

func registerStatementStats(api huma.API, s *server, op huma.Operation) {
	op.Summary = "Per-statement plan statistics of the service's own statements"
	op.Description = "For every named statement of the service: its executions, plannings, planning and execution time, rows, blocks read and temporary blocks over a window of up to ops.max_window (300 s at most), from the statement statistics the database keeps for the service's own role (top-level executions), and the nodes of its generic plan with the relations it scans in full. Answered from memory: the statistics are sampled every ops.sample_interval and the plans explained every ops.plan_refresh, so a call costs the database nothing. Holds no source data. Needs the ops scope."
	featureResponses(api, &op, featureOffDoc)
	huma.Register(api, op, func(ctx context.Context, in *StatementStatsInput) (*StatementStatsOutput, error) {
		rep, err := opsstats.Report{}, opsstats.ErrOff
		if s.statements != nil {
			rep, err = s.statements.Window(time.Duration(in.WindowS) * time.Second)
		}
		if errors.Is(err, opsstats.ErrOff) {
			return nil, newProblem(ctx, SlugFeatureDisabled, "The statement statistics are switched off on this instance.", 0)
		}
		if errors.Is(err, opsstats.ErrNoWindow) {
			return nil, newProblem(ctx, SlugUpstreamUnavailable, "No window of the statement statistics has been sampled yet.", int(s.cfg.Ops.SampleInterval/time.Second))
		}
		rows := make([]StatementRow, len(rep.Rows))
		for i, r := range rep.Rows {
			rows[i] = statementRow(r, rep.RelationSizes)
		}
		return &StatementStatsOutput{CacheControl: noStore, Body: StatementStatsEnvelope{
			Data: StatementStatsData{
				Window:     StatementWindow{From: rep.From.UTC(), To: rep.To.UTC(), Seconds: int64(rep.To.Sub(rep.From) / time.Second)},
				Statements: rows,
			},
			Meta: s.envelopeMeta(ctx), Links: s.selfLink(ctx),
		}}, nil
	})
}

// statementRow is one row of the report as the answer states it.
func statementRow(r opsstats.Row, sizes map[string]opsstats.Size) StatementRow {
	d := r.Delta
	out := StatementRow{Name: r.Name, Held: r.Held, Calls: d.Calls, Plans: d.Plans, PlanMs: d.PlanMs, ExecMs: d.ExecMs, Rows: d.Rows,
		SharedBlocksRead: d.SharedBlocksRead, TempBlocksRead: d.TempBlocksRead, TempBlocksWritten: d.TempBlocksWritten,
		Plan: []PlanNode{}, SeqScans: []SeqScan{}}
	if !r.Since.IsZero() {
		since := r.Since.UTC()
		out.Since = &since
	}
	if r.ExplainError != "" {
		e := r.ExplainError
		out.ExplainError = &e
	}
	if r.Plan == nil {
		return out
	}
	id := strconv.FormatInt(r.Plan.QueryID, 10)
	out.QueryID = &id
	for _, n := range r.Plan.Nodes {
		node := PlanNode{Type: n.Type}
		if n.Relation != "" {
			rel := n.Relation
			node.Relation = &rel
		}
		out.Plan = append(out.Plan, node)
		if n.Type == opsstats.SeqScan {
			sc := SeqScan{Relation: n.Relation}
			if z, ok := sizes[n.Relation]; ok {
				sc.Bytes, sc.Rows = &z.Bytes, z.Rows
			}
			out.SeqScans = append(out.SeqScans, sc)
		}
	}
	return out
}
