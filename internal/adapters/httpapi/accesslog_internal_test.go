package httpapi

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
	"time"

	"github.com/mavrovde/viafrei-api/internal/app/admission"
)

// fakeNow is a clock the test moves by hand.
type fakeNow struct {
	mu sync.Mutex
	t  time.Time
}

func (f *fakeNow) now() time.Time { f.mu.Lock(); defer f.mu.Unlock(); return f.t }

func (f *fakeNow) advance(d time.Duration) { f.mu.Lock(); defer f.mu.Unlock(); f.t = f.t.Add(d) }

// TestTheRequestLineSaysWhereTheTimeWent: the request's log line carries how
// long its reads waited for a permit, how long they held one and the
// statement its deadline cut, each from the request's own tally, beside the
// fields it carried before.
func TestTheRequestLineSaysWhereTheTimeWent(t *testing.T) {
	clk := &fakeNow{t: time.Now()}
	tier := admission.TierSettings{QueueLen: 4, MaxWait: time.Second, MaxInflight: 1}
	c := admission.New(admission.Settings{Permits: 1, Tiers: [3]admission.TierSettings{tier, tier, tier}, PerKey: 1, AgingAfter: time.Hour, Alpha: 0.5}, clk.now)
	handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hold, err := c.AcquireRead(admission.WithCaller(r.Context(), admission.Caller{Tier: admission.Standard, Key: "other"}))
		if err != nil {
			t.Error(err)
			return
		}
		go func() {
			for c.Snapshot().Waiting[admission.Standard] == 0 {
				time.Sleep(time.Millisecond)
			}
			clk.advance(40 * time.Millisecond)
			hold(true)
		}()
		release, err := c.AcquireRead(admission.WithCaller(r.Context(), admission.Caller{Tier: admission.Standard, Key: "k"}))
		if err != nil {
			t.Error(err)
			return
		}
		clk.advance(25 * time.Millisecond)
		release(true)
		admission.NoteCut(r.Context(), "api_cut")
		w.WriteHeader(http.StatusServiceUnavailable)
	})
	var buf bytes.Buffer
	log := slog.New(slog.NewJSONHandler(&buf, nil))
	accessLog(log, time.Now)(handler).ServeHTTP(httptest.NewRecorder(), httptest.NewRequest(http.MethodGet, "/v1/germany", nil))
	var line map[string]any
	if err := json.Unmarshal(buf.Bytes(), &line); err != nil {
		t.Fatalf("%v: %s", err, buf.String())
	}
	// The other read's 40 ms with the permit and this one's 25 ms both
	// count: both ran under the request's tally.
	want := map[string]any{"msg": "request", "path": "/v1/germany", "status": float64(503), "admissionWaitMs": float64(40), "storageMs": float64(65), "cutStatement": "api_cut"}
	for k, v := range want {
		if line[k] != v {
			t.Errorf("%s = %v, want %v (line %s)", k, line[k], v, buf.String())
		}
	}
	if _, ok := line["durationMs"]; !ok {
		t.Errorf("durationMs is gone: %s", buf.String())
	}
}

// TestTheRequestLineKeepsNoPosition: a fuel request's log line names the
// path, never the query, so nothing of the area asked (the position, the
// radius) is logged at any precision (api#345).
func TestTheRequestLineKeepsNoPosition(t *testing.T) {
	var buf bytes.Buffer
	log := slog.New(slog.NewJSONHandler(&buf, nil))
	ok := http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusOK) })
	accessLog(log, time.Now)(ok).ServeHTTP(httptest.NewRecorder(), httptest.NewRequest(http.MethodGet, positionTarget, nil))
	if err := keepsNoPosition(buf.Bytes()); err != nil {
		t.Errorf("the request line: %v: %s", err, buf.String())
	}
}

// positionTarget is a fuel request asking an area: its position and radius.
const positionTarget = "/v1/fuel-options?at=50.93812,6.95934&radius_m=5000"

// keepsNoPosition is nil when the request line names the fuel path and no
// field but the logger's own time carries the position, the radius or the
// query: the time is the instant the line was written, which may hold
// "50.9" or "6.95" on its own (13:22:50.959Z), and is no part of the request.
func keepsNoPosition(b []byte) error {
	var line map[string]any
	if err := json.Unmarshal(b, &line); err != nil {
		return err
	}
	if line["path"] != "/v1/fuel-options" {
		return fmt.Errorf("path = %v", line["path"])
	}
	delete(line, slog.TimeKey)
	rest, err := json.Marshal(line)
	if err != nil {
		return err
	}
	for _, s := range []string{"50.9", "6.95", "radius", "at=", "?"} {
		if bytes.Contains(rest, []byte(s)) {
			return fmt.Errorf("a field carries %q", s)
		}
	}
	return nil
}

// TestKeepsNoPositionReadsNoTime: a line written at an instant that holds
// the position's digits (13:22:50.959Z, as on a CI run, or 13:22:56.951Z)
// still keeps no position, and the same digits in any other field are
// still caught.
func TestKeepsNoPositionReadsNoTime(t *testing.T) {
	for _, tc := range []struct {
		sec, ms int
		digits  string
	}{{50, 959, "50.9"}, {56, 951, "6.95"}} {
		at := time.Date(2026, 12, 21, 13, 22, tc.sec, tc.ms*int(time.Millisecond), time.UTC)
		var buf bytes.Buffer
		log := slog.New(slog.NewJSONHandler(&buf, &slog.HandlerOptions{ReplaceAttr: func(_ []string, a slog.Attr) slog.Attr {
			if a.Key == slog.TimeKey {
				return slog.Time(slog.TimeKey, at)
			}
			return a
		}}))
		ok := http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusOK) })
		accessLog(log, time.Now)(ok).ServeHTTP(httptest.NewRecorder(), httptest.NewRequest(http.MethodGet, positionTarget, nil))
		if !bytes.Contains(buf.Bytes(), []byte(tc.digits)) {
			t.Fatalf("the line's time holds no %s: %s", tc.digits, buf.String())
		}
		if err := keepsNoPosition(buf.Bytes()); err != nil {
			t.Errorf("the time trips the check: %v: %s", err, buf.String())
		}
	}
	for _, leak := range []string{
		`{"time":"x","path":"/v1/fuel-options","query":"at=50.93812,6.95934"}`,
		`{"time":"x","path":"/v1/fuel-options","lat":50.93812}`,
		`{"time":"x","path":"/v1/fuel-options","lon":6.95934}`,
		`{"time":"x","path":"/v1/fuel-options","radius_m":5000}`,
		`{"time":"x","path":"/v1/fuel-options?at=50.93812,6.95934"}`,
	} {
		if keepsNoPosition([]byte(leak)) == nil {
			t.Errorf("a leak passes: %s", leak)
		}
	}
}

// TestTheLineOfA5xxNamesItsProblemAndWhetherTheClientWent: the line of a
// 5xx names the problem's slug, read from the body as written even when
// compress encodes it, and whether the request's own context had ended; a
// 2xx line carries neither.
func TestTheLineOfA5xxNamesItsProblemAndWhetherTheClientWent(t *testing.T) {
	for _, tc := range []struct {
		name   string
		slug   string
		status int
		gone   bool
	}{
		{"deadline", SlugDeadlineExhausted, http.StatusServiceUnavailable, false},
		{"unavailable, the client gone", SlugUpstreamUnavailable, http.StatusServiceUnavailable, true},
		{"internal", SlugInternal, http.StatusInternalServerError, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var buf bytes.Buffer
			log := slog.New(slog.NewJSONHandler(&buf, nil))
			h := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				writeProblem(w, newProblem(r.Context(), tc.slug, "x", 0))
			})
			ctx, cancel := context.WithCancel(context.Background())
			if tc.gone {
				cancel()
			} else {
				defer cancel()
			}
			req := httptest.NewRequest(http.MethodGet, "/v1/stations", nil).WithContext(ctx)
			req.Header.Set("Accept-Encoding", "gzip")
			accessLog(log, time.Now)(compress(0, 1)(sniffProblems(h))).ServeHTTP(httptest.NewRecorder(), req)
			var line map[string]any
			if err := json.Unmarshal(buf.Bytes(), &line); err != nil {
				t.Fatalf("%v: %s", err, buf.String())
			}
			if line["status"] != float64(tc.status) || line["problem"] != tc.slug || line["clientGone"] != tc.gone {
				t.Errorf("the line: %s", buf.String())
			}
		})
	}
	var buf bytes.Buffer
	log := slog.New(slog.NewJSONHandler(&buf, nil))
	ok := http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write([]byte(`{"type":"x/problems/internal"}`)) })
	accessLog(log, time.Now)(sniffProblems(ok)).ServeHTTP(httptest.NewRecorder(), httptest.NewRequest(http.MethodGet, "/v1/stations", nil))
	if bytes.Contains(buf.Bytes(), []byte(`"problem"`)) || bytes.Contains(buf.Bytes(), []byte(`"clientGone"`)) {
		t.Errorf("a 200 line carries a problem: %s", buf.String())
	}
	// Outside the access log no line waits for a slug: the body passes
	// through as written, the writer the handler's own.
	rec := httptest.NewRecorder()
	sniffProblems(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		if _, own := w.(*httptest.ResponseRecorder); !own {
			t.Errorf("wrapped without a line: %T", w)
		}
		_, _ = w.Write([]byte(`{"type":"x/problems/internal"}`))
	})).ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/v1/stations", nil))
	if rec.Body.String() != `{"type":"x/problems/internal"}` {
		t.Errorf("the body %q", rec.Body.String())
	}
}
