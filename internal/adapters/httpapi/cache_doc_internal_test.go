package httpapi

import (
	"bytes"
	"context"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/danielgtaylor/huma/v2"

	"github.com/mavrovde/viafrei-api/internal/app/features"
	"github.com/mavrovde/viafrei-api/internal/domain/access"
	"github.com/mavrovde/viafrei-api/internal/domain/parking"
	"github.com/mavrovde/viafrei-api/internal/domain/provenance"
	"github.com/mavrovde/viafrei-api/internal/runtime/config"
	"github.com/mavrovde/viafrei-api/internal/testkit/req"
)

// docAPI is the part of huma.API documentCaching reads.
type docAPI struct {
	huma.API
	doc *huma.OpenAPI
}

func (d docAPI) OpenAPI() *huma.OpenAPI { return d.doc }

func TestDocumentCachingTouchesOnlyDataGets(t *testing.T) {
	scoped := map[string]any{scopeExtension: "energy"}
	data := &huma.Operation{Metadata: scoped, Responses: map[string]*huma.Response{
		"200": {Headers: map[string]*huma.Param{"X-Count": {}}}}}
	bare := &huma.Operation{Metadata: scoped, Responses: map[string]*huma.Response{"200": {}}}
	noOK := &huma.Operation{Metadata: scoped, Responses: map[string]*huma.Response{}}
	plain := &huma.Operation{Responses: map[string]*huma.Response{"200": {}}}
	post := &huma.Operation{Metadata: scoped, Responses: map[string]*huma.Response{}}
	documentCaching(docAPI{doc: &huma.OpenAPI{Paths: map[string]*huma.PathItem{
		"/a": {Get: data}, "/b": {Get: bare}, "/c": {Get: noOK}, "/d": {Get: plain}, "/e": {Post: post},
	}}})
	if data.Responses["200"].Headers["ETag"] == nil || data.Responses["200"].Headers["X-Count"] == nil ||
		bare.Responses["200"].Headers["Cache-Control"] == nil || data.Responses["304"] == nil ||
		noOK.Responses["304"] == nil || noOK.Responses["200"] != nil {
		t.Fatal("a data GET is not documented as cacheable")
	}
	if plain.Responses["304"] != nil || plain.Responses["200"].Headers != nil || post.Responses["304"] != nil {
		t.Fatal("an operation without a scope, or not a GET, was documented as cacheable")
	}
}

// sendContext records what send writes.
type sendContext struct {
	humaContext
	header http.Header
	status int
	body   bytes.Buffer
}

func (s *sendContext) SetHeader(n, v string)    { s.header.Set(n, v) }
func (s *sendContext) AppendHeader(n, v string) { s.header.Add(n, v) }
func (s *sendContext) SetStatus(c int)          { s.status = c }
func (s *sendContext) BodyWriter() io.Writer    { return &s.body }

func TestSendWritesHeadersThenStatus(t *testing.T) {
	ctx := &sendContext{header: http.Header{"Vary": {"Accept-Encoding"}}}
	send(ctx, 0, http.Header{"A": {"1", "2"}, "Vary": {"Accept"}}, nil)
	if ctx.status != http.StatusOK || ctx.header.Values("A")[1] != "2" ||
		strings.Join(ctx.header.Values("Vary"), ",") != "Accept-Encoding,Accept" || ctx.body.Len() != 0 {
		t.Fatalf("send: %d %v", ctx.status, ctx.header)
	}
	b := &bufferedContext{header: http.Header{}}
	b.SetStatus(http.StatusTeapot)
	if b.Status() != http.StatusTeapot {
		t.Fatal("the buffered status is not read back")
	}
}

func TestAnAnswerReadTwiceFromOneFamilyCountsItOnce(t *testing.T) {
	s := &server{cfg: config.Defaults(), now: time.Now, at: time.Now}
	f := provenance.Family{Source: access.Source{Family: "f", Domain: "energy"}, Version: "1"}
	vs := provenance.Versions{Families: map[string]string{"f": "1"}, Register: "r"}
	e := s.newEntry(context.Background(), "k", &cacheNote{fams: []provenance.Family{f, f}}, vs, true, &bufferedContext{header: http.Header{}})
	if len(e.families) != 1 || e.maxAge != time.Minute || e.unversioned {
		t.Fatalf("families %v, max-age %s", e.families, e.maxAge)
	}
}

func TestAnEntryIsTaggedWithTheVersionsReadBeforeIt(t *testing.T) {
	req.Covers(t, "NFR-PERF-005")
	s := &server{cfg: config.Defaults(), now: time.Now, at: time.Now}
	// The operation read newer data (version 2) than the versions read
	// before it (version 1): the entry carries 1, so the next check, which
	// reads 2, finds it not current.
	f := provenance.Family{Source: access.Source{Family: "f", Domain: "energy"}, Version: "2"}
	before := provenance.Versions{Families: map[string]string{"f": "1"}}
	e := s.newEntry(context.Background(), "k", &cacheNote{fams: []provenance.Family{f}}, before, true, &bufferedContext{header: http.Header{}})
	if e.families[0].version != "1" || e.current(provenance.Versions{Families: map[string]string{"f": "2"}}, time.Now()) {
		t.Fatalf("tagged %v", e.families)
	}
	if e := s.newEntry(context.Background(), "k", &cacheNote{fams: []provenance.Family{f}}, provenance.Versions{}, false, &bufferedContext{header: http.Header{}}); !e.unversioned {
		t.Fatal("an answer with no versions read before it was versioned from its own read")
	}
}

func TestAFreeMinAnswerEndsWhenAKeptReportAges(t *testing.T) {
	req.Covers(t, "NFR-PERF-005", "FR-PARK-001")
	observed := time.Date(2026, 3, 29, 1, 0, 0, 0, time.UTC)
	a := features.Answer[parking.Site]{
		Items: []parking.Site{
			{ID: "p1", Occupancy: &parking.Occupancy{ObservedAt: observed, Family: "f"}},
			{ID: "p2", Occupancy: &parking.Occupancy{ObservedAt: observed.Add(time.Minute), Family: "f"}},
		},
		Families: []provenance.Family{{Source: access.Source{Family: "f"}, StaleAfter: 10 * time.Minute}},
	}
	note := &cacheNote{}
	ctx := context.WithValue(context.Background(), cacheNoteKey{}, note)
	noteFreeMin(ctx, a, 1)
	if want := observed.Add(10*time.Minute + time.Microsecond); !note.until.Equal(want) || len(note.shown) != 2 {
		t.Fatalf("until %s (want %s), shown %v", note.until, want, note.shown)
	}
	none := &cacheNote{}
	noteFreeMin(context.WithValue(context.Background(), cacheNoteKey{}, none), a, 0)
	if !none.until.IsZero() || len(none.shown) != 0 {
		t.Fatal("an answer without free_min does not change with the clock")
	}
}

// TestAFamilyWithNoFixedIntervalStatesTheThresholdNoAgePasses: the /v1
// contract states staleAfterS for every family (VER-001); a family that is
// never stale states 2^53 - 1, and is not stale, with or without an instant.
// A family with a threshold states its own.
func TestAFamilyWithNoFixedIntervalStatesTheThresholdNoAgePasses(t *testing.T) {
	req.Covers(t, "ENV-003")
	now := time.Date(2026, 3, 29, 1, 30, 0, 0, time.UTC)
	s := &server{cfg: config.Defaults(), now: func() time.Time { return now }, at: func() time.Time { return now }}
	old := now.Add(-400 * 24 * time.Hour)
	fams := []provenance.Family{
		{Source: access.Source{Family: "ref"}, NeverStale: true, DataAsOf: &old},
		{Source: access.Source{Family: "unknown"}, NeverStale: true},
		{Source: access.Source{Family: "live"}, StaleAfter: time.Hour, DataAsOf: &old},
	}
	m := s.dataMeta(context.Background(), fams, now, false, "")
	want := []int64{1<<53 - 1, 1<<53 - 1, 3600}
	stale := []bool{false, false, true}
	for i, f := range m.Freshness {
		if f.StaleAfterS != want[i] || f.Stale != stale[i] {
			t.Errorf("%s: staleAfterS %d, stale %v", f.Family, f.StaleAfterS, f.Stale)
		}
	}
	if len(m.Freshness) != 3 || len(m.Warnings) != 1 {
		t.Errorf("freshness %+v, warnings %+v", m.Freshness, m.Warnings)
	}
}

// An answer with a held read in it is tagged with the oldest one's instant
// beside its versions, and its max-age counts from it.
func TestAnAnswerOfHeldReadsIsAsOldAsTheOldest(t *testing.T) {
	now := time.Date(2026, 12, 31, 5, 0, 0, 0, time.UTC)
	s := &server{cfg: config.Defaults(), now: func() time.Time { return now }, at: func() time.Time { return now }}
	f := provenance.Family{Source: access.Source{Family: "f", Domain: "energy"}, Version: "1"}
	vs := provenance.Versions{Families: map[string]string{"f": "1"}, Register: "r"}
	built := func(ages ...time.Duration) *entry {
		n := &cacheNote{fams: []provenance.Family{f}}
		for _, age := range ages {
			n.noteHeld(now.Add(-age))
		}
		return s.newEntry(context.Background(), "k", n, vs, true, &bufferedContext{header: http.Header{}})
	}
	live, held, older := built(), built(5*time.Second, 20*time.Second, 10*time.Second), built(2*time.Minute)
	if live.maxAge != time.Minute || held.maxAge != 40*time.Second || older.maxAge != 0 {
		t.Errorf("max-ages %s, %s, %s, want 1m0s, 40s, 0s", live.maxAge, held.maxAge, older.maxAge)
	}
	if live.etag == held.etag || held.etag == older.etag || held.etag != built(20*time.Second).etag {
		t.Errorf("tags %s, %s, %s", live.etag, held.etag, older.etag)
	}
	if !held.current(vs, now.Add(40*time.Second-1)) || held.current(vs, now.Add(40*time.Second)) || !live.current(vs, now.Add(time.Hour)) {
		t.Error("a held answer is current past its max-age, or a live one is not")
	}
}
