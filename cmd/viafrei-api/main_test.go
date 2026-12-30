package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/mavrovde/viafrei-api/internal/adapters/httpapi"
	"github.com/mavrovde/viafrei-api/internal/app/metering"
	"github.com/mavrovde/viafrei-api/internal/runtime/config"
	"github.com/mavrovde/viafrei-api/internal/testkit/req"
)

// handedOut are the addresses freeAddr has returned in this process.
var handedOut sync.Map

// freeAddr returns a loopback address nothing listens on, and never one it
// returned before: a port is free again once its probe listener closes, so
// two calls in a row can get the same port from the kernel, and a test that
// serves the API and the console on two of them would then bind one twice.
func freeAddr(t *testing.T) string {
	t.Helper()
	for {
		l, err := net.Listen("tcp", "localhost:0")
		if err != nil {
			t.Fatal(err)
		}
		addr := l.Addr().String()
		_ = l.Close()
		if _, seen := handedOut.LoadOrStore(addr, true); !seen {
			return addr
		}
	}
}

// dbURL points at a closed port: serve opens its pool without connecting.
func dbURL(t *testing.T) string {
	return "VFAPI_DB_URL=postgres://reader:pw@" + freeAddr(t) + "/contract?sslmode=disable"
}

// pepperEnv is a throwaway pepper for these tests; none is committed for use.
var pepperEnv = "VFAPI_AUTH_PEPPER=" + strings.Repeat("t", 40)

// accessURL points the access store at a closed port.
func accessURL(t *testing.T) string {
	return "VFAPI_ACCESS_URL=postgres://access:pw@" + freeAddr(t) + "/contract?sslmode=disable"
}

type failingWriter struct{}

func (failingWriter) Write([]byte) (int, error) { return 0, errors.New("closed") }

func runCmd(args, environ []string) (int, string, string) {
	var stdout, stderr bytes.Buffer
	code := run(args, environ, &stdout, &stderr)
	return code, stdout.String(), stderr.String()
}

func TestCommands(t *testing.T) {
	req.Covers(t, "CFG-003", "CFG-005")
	ok := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"status":"ok"}`))
	}))
	defer ok.Close()
	healthy := "VFAPI_HEALTH_LISTEN_ADDR=" + strings.TrimPrefix(ok.URL, "http://")
	meta := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"data":{"platformVersion":"2.5.21","contractVersion":"0.1"}}`))
	}))
	defer meta.Close()
	synced := "VFAPI_HEALTH_LISTEN_ADDR=" + strings.TrimPrefix(meta.URL, "http://")
	cases := []struct {
		name    string
		args    []string
		environ []string
		code    int
		out     string
	}{
		{"unknown", []string{"nope"}, nil, 2, ""},
		{"version", []string{"version"}, nil, 0, `"version"`},
		{"plan-check of no release", []string{"plan-check"}, nil, 2, "could not check"},
		{"config without a command", []string{"config"}, nil, 2, ""},
		{"config unknown", []string{"config", "nope"}, nil, 2, ""},
		{"config docs", []string{"config", "docs"}, nil, 0, "# Configuration reference"},
		{"config check", []string{"config", "check"}, []string{dbURL(t)}, 0, "configuration valid"},
		{"config check refused", []string{"config", "check"}, nil, config.ExitCode, ""},
		{"config show", []string{"config", "show"}, nil, 0, "db.url = <unset>"},
		{"config show refused", []string{"config", "show"}, []string{"VFAPI_NOPE=1"}, config.ExitCode, ""},
		{"openapi", []string{"openapi"}, nil, 0, `"openapi": "3.1.0"`},
		{"openapi refused", []string{"openapi"}, []string{"VFAPI_NOPE=1"}, config.ExitCode, ""},
		{"openapi bad switch", []string{"openapi"}, []string{"VFAPI_ENDPOINTS_DISABLED=noSuchOperation"}, 1, ""},
		{"healthcheck", []string{"healthcheck"}, []string{healthy}, 0, ""},
		{"healthcheck no answer", []string{"healthcheck"}, []string{"VFAPI_HEALTH_LISTEN_ADDR=" + freeAddr(t)}, 1, ""},
		{"meta-check", []string{"meta-check", "-platform", "2.5.21", "-contract", "0.1"}, []string{synced}, 0, ""},
		{"meta-check mismatch", []string{"meta-check", "-platform", "2.5.22"}, []string{synced}, 1, ""},
		{"meta-check no answer", []string{"meta-check", "-contract", "0.1"}, []string{"VFAPI_HEALTH_LISTEN_ADDR=" + freeAddr(t)}, 2, ""},
		{"meta-check of nothing", []string{"meta-check"}, []string{synced}, 2, ""},
		{"meta-check bad flag", []string{"meta-check", "-nope"}, nil, 2, ""},
		{"meta-check refused", []string{"meta-check", "-contract", "0.1"}, []string{"VFAPI_NOPE=1"}, config.ExitCode, ""},
		{"healthcheck refused", []string{"healthcheck"}, []string{"VFAPI_NOPE=1"}, config.ExitCode, ""},
		{"serve refused", nil, nil, config.ExitCode, ""},
		{"serve bad contract", []string{"serve"}, []string{dbURL(t), "VFAPI_CONTRACT_EXPECTED=99999999999999999999.1"}, config.ExitCode, ""},
		{"serve bad URL", []string{"serve"}, []string{"VFAPI_DB_URL=postgres://u:p@h:notaport/x"}, config.ExitCode, ""},
		{"serve bad switch", []string{"serve"}, []string{dbURL(t), "VFAPI_ENDPOINTS_DISABLED=noSuchOperation"}, config.ExitCode, ""},
		{"serve bad translation writer URL", []string{"serve"}, []string{dbURL(t), "VFAPI_TRANSLATION_TRANSLATOR_URL=http://mt.invalid", "VFAPI_TRANSLATION_WRITER_URL=postgres://u:p@h:notaport/x"}, config.ExitCode, ""},
		{"serve bad access URL", []string{"serve"}, []string{dbURL(t), pepperEnv, "VFAPI_ACCESS_URL=postgres://u:p@h:notaport/x"}, config.ExitCode, ""},
		{"keys refused", []string{"keys"}, []string{"VFAPI_NOPE=1"}, config.ExitCode, ""},
		{"keys without an access store", []string{"keys"}, nil, config.ExitCode, ""},
		{"keys bad access URL", []string{"keys"}, []string{pepperEnv, "VFAPI_ACCESS_URL=postgres://u:p@h:notaport/x"}, config.ExitCode, ""},
		{"keys usage", []string{"keys"}, []string{pepperEnv, accessURL(t)}, 2, ""},
		{"keys store unreachable", []string{"keys", "revoke", "-id", "abcdefghij", "-reason", "r", "-actor", "a"}, []string{pepperEnv, accessURL(t)}, 1, ""},
		{"console refused", []string{"console"}, []string{"VFAPI_NOPE=1"}, config.ExitCode, ""},
		{"console without an access store", []string{"console"}, []string{pepperEnv}, config.ExitCode, ""},
		{"console without a pepper", []string{"console"}, []string{accessURL(t)}, config.ExitCode, ""},
		{"console bad access URL", []string{"console"}, []string{pepperEnv, "VFAPI_ACCESS_URL=postgres://u:p@h:notaport/x"}, config.ExitCode, ""},
		{"console usage", []string{"console"}, []string{pepperEnv, accessURL(t)}, 2, ""},
		{"console store unreachable", []string{"console", "passkeys"}, []string{pepperEnv, accessURL(t)}, 1, ""},
	}
	// A leaf a command (TST-012): the openapi command builds and marshals
	// the ~1 MB document, the larger part of a second under the race
	// detector, which the other commands should not share a bound with.
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			code, stdout, stderr := runCmd(c.args, c.environ)
			if code != c.code || !strings.Contains(stdout, c.out) {
				t.Errorf("exit %d (want %d), stdout %.80q, stderr %.200q", code, c.code, stdout, stderr)
			}
			if c.name == "openapi" && !json.Valid([]byte(stdout)) {
				t.Errorf("the document is not JSON: %.80q", stdout)
			}
		})
	}
	t.Run("config docs into a closed writer", func(t *testing.T) {
		if code := run([]string{"config", "docs"}, nil, failingWriter{}, &bytes.Buffer{}); code != 1 {
			t.Errorf("exit %d, want 1", code)
		}
	})
}

// TestServeAddressInUse: either listener failing to bind ends serve with 1,
// the public one or the health one (#92).
func TestServeAddressInUse(t *testing.T) {
	req.Covers(t, "FR-SVC-004")
	l, err := net.Listen("tcp", "localhost:0")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = l.Close() }()
	taken := l.Addr().String()
	for name, env := range map[string][]string{
		"public": {"VFAPI_SERVER_LISTEN_ADDR=" + taken, "VFAPI_HEALTH_LISTEN_ADDR=" + freeAddr(t)},
		"health": {"VFAPI_SERVER_LISTEN_ADDR=" + freeAddr(t), "VFAPI_HEALTH_LISTEN_ADDR=" + taken},
	} {
		if code, _, _ := runCmd([]string{"serve"}, append(env, dbURL(t))); code != 1 {
			t.Errorf("serve with the %s address taken: exit %d, want 1", name, code)
		}
	}
}

// serveUntilTerm starts serve, waits for /healthz on the health listener,
// runs during with the public listener's address, then sends SIGTERM and
// returns serve's exit code.
func serveUntilTerm(t *testing.T, environ []string, during func(addr string)) int {
	t.Helper()
	return serveUntilTermWithHealth(t, environ, func(addr, _ string) { during(addr) })
}

func serveUntilTermWithHealth(t *testing.T, environ []string, during func(addr, health string)) int {
	t.Helper()
	addr, health := freeAddr(t), freeAddr(t)
	done := make(chan int, 1)
	go func() {
		code, _, _ := runCmd([]string{"serve"}, append(environ, dbURL(t), "VFAPI_SERVER_LISTEN_ADDR="+addr, "VFAPI_HEALTH_LISTEN_ADDR="+health))
		done <- code
	}()
	cfg := config.Defaults()
	cfg.Health.ListenAddr = health
	for i := 0; ; i++ {
		if httpapi.Probe(t.Context(), cfg) == nil {
			break
		}
		select {
		case code := <-done:
			t.Fatalf("serve exited with %d before answering", code)
		case <-time.After(20 * time.Millisecond):
		}
		if i > 50 {
			t.Fatal("serve did not answer /healthz within 1 s")
		}
	}
	during(addr, health)
	// serve's signal context is installed before it listens, so the signal
	// reaches it and not the default handler.
	if err := syscall.Kill(os.Getpid(), syscall.SIGTERM); err != nil {
		t.Fatal(err)
	}
	select {
	case code := <-done:
		return code
	case <-time.After(1500 * time.Millisecond):
		t.Fatal("serve did not exit within 1.5 s of SIGTERM")
		return -1
	}
}

func TestServeShutsDownOnSIGTERM(t *testing.T) {
	req.Covers(t, "FR-SVC-004")
	if code := serveUntilTerm(t, nil, func(string) {}); code != 0 {
		t.Fatalf("graceful shutdown: exit %d, want 0", code)
	}
}

func TestServeReportsAnIncompleteShutdown(t *testing.T) {
	req.Covers(t, "CFG-006")
	var conn net.Conn
	code := serveUntilTerm(t, []string{"VFAPI_SERVER_SHUTDOWN_GRACE=1s"}, func(addr string) {
		// A connection that never sends a request stays "new" for 5 s, longer
		// than the grace, so Shutdown gives up.
		var err error
		conn, err = net.Dial("tcp", addr)
		if err != nil {
			t.Fatal(err)
		}
	})
	_ = conn.Close()
	if code != 1 {
		t.Fatalf("shutdown past the grace: exit %d, want 1", code)
	}
}

func TestServeWithAnAccessStore(t *testing.T) {
	req.Covers(t, "SEC-001")
	code := serveUntilTerm(t, []string{pepperEnv, accessURL(t), allowLoopback}, func(addr string) {
		r, _ := http.NewRequestWithContext(t.Context(), http.MethodGet, "http://"+addr+"/v1/key", nil)
		r.Header.Set("Authorization", "Bearer not-a-key")
		resp, err := http.DefaultClient.Do(r)
		if err != nil {
			t.Fatal(err)
		}
		_ = resp.Body.Close()
		if resp.StatusCode != http.StatusUnauthorized {
			t.Errorf("a malformed key: %d", resp.StatusCode)
		}
	})
	if code != 0 {
		t.Fatalf("exit %d", code)
	}
}

// allowLoopback admits this machine's callers to the public listener.
const allowLoopback = "VFAPI_CALLERS_ALLOW_CIDR=127.0.0.0/8,::1/128"

// answer GETs url and returns the status and the body.
func answer(t *testing.T, url string) (*http.Response, string) {
	t.Helper()
	r, _ := http.NewRequestWithContext(t.Context(), http.MethodGet, url, nil)
	resp, err := http.DefaultClient.Do(r)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = resp.Body.Close() }()
	body, _ := io.ReadAll(resp.Body)
	return resp, string(body)
}

// TestServeFailsClosed (#92, criteria 1 and 3): booted with no
// callers.allow_cidr, the public listener answers every route 403 with an
// empty body and no header of the service, the OpenAPI document included,
// while the health listener answers liveness, readiness and the metadata.
func TestServeFailsClosed(t *testing.T) {
	req.Covers(t, "SEC-001")
	code := serveUntilTermWithHealth(t, nil, func(addr, health string) {
		for _, path := range []string{"/v1/meta", "/v1/openapi.json", "/openapi.json", "/healthz", "/readyz", "/v1/charging-options", "/no/such/path"} {
			resp, body := answer(t, "http://"+addr+path) //nolint:bodyclose // answer reads and closes the body
			if resp.StatusCode != http.StatusForbidden || body != "" {
				t.Errorf("public %s: %d %q, want 403 and no body", path, resp.StatusCode, body)
			}
			for _, h := range []string{"X-Request-Id", "Content-Type", "Strict-Transport-Security", "Content-Security-Policy"} {
				if v := resp.Header.Get(h); v != "" {
					t.Errorf("public %s: a refusal carries %s", path, h)
				}
			}
		}
		for path, want := range map[string]int{"/healthz": http.StatusOK, "/readyz": http.StatusServiceUnavailable, "/v1/meta": http.StatusOK, "/v1/openapi.json": http.StatusNotFound, "/v1/charging-options": http.StatusNotFound} {
			if resp, body := answer(t, "http://"+health+path); resp.StatusCode != want { //nolint:bodyclose // answer reads and closes the body
				t.Errorf("health %s: %d %s, want %d", path, resp.StatusCode, body, want)
			}
		}
	})
	if code != 0 {
		t.Fatalf("exit %d", code)
	}
}

// TestServeAdmitsTheAllowList: an admitted caller gets the normal answer on
// the public listener, liveness and readiness there as deprecated aliases.
func TestServeAdmitsTheAllowList(t *testing.T) {
	req.Covers(t, "SEC-001")
	code := serveUntilTerm(t, []string{allowLoopback}, func(addr string) {
		for path, want := range map[string]int{"/v1/meta": http.StatusOK, "/v1/openapi.json": http.StatusOK, "/healthz": http.StatusOK, "/readyz": http.StatusServiceUnavailable} {
			t.Run(path, func(t *testing.T) {
				if resp, body := answer(t, "http://"+addr+path); resp.StatusCode != want { //nolint:bodyclose // answer reads and closes the body
					t.Errorf("public: %d %.120s, want %d", resp.StatusCode, body, want)
				}
			})
		}
	})
	if code != 0 {
		t.Fatalf("exit %d", code)
	}
}

// consoleEnv enables the console on addr.
func consoleEnv(addr string) []string {
	_, port, _ := net.SplitHostPort(addr)
	return []string{pepperEnv, "VFAPI_ADMIN_ENABLED=true", "VFAPI_ADMIN_LISTEN_ADDR=" + addr, "VFAPI_ADMIN_ORIGIN=http://localhost:" + port}
}

func get(t *testing.T, url, host string) int {
	t.Helper()
	r, _ := http.NewRequestWithContext(t.Context(), http.MethodGet, url, nil)
	r.Host = host
	resp, err := http.DefaultClient.Do(r)
	if err != nil {
		t.Fatal(err)
	}
	_ = resp.Body.Close()
	return resp.StatusCode
}

func TestServeRunsTheConsoleOnTheLoopbackWhenEnabled(t *testing.T) {
	req.Covers(t, "THR-018", "CFG-001")
	admin := freeAddr(t)
	_, port, _ := net.SplitHostPort(admin)
	code := serveUntilTerm(t, append(consoleEnv(admin), accessURL(t)), func(addr string) {
		if got := get(t, "http://"+admin+"/signin", "localhost:"+port); got != http.StatusOK {
			t.Errorf("the console's sign-in page: %d", got)
		}
		if got := get(t, "http://"+admin+"/signin", admin); got != http.StatusMisdirectedRequest {
			t.Errorf("another host name: %d", got)
		}
		if got := get(t, "http://"+addr+"/signin", addr); got != http.StatusForbidden {
			t.Errorf("the console on the public listener: %d", got)
		}
	})
	if code != 0 {
		t.Fatalf("exit %d", code)
	}
}

func TestTheConsoleIsOffUnlessEnabled(t *testing.T) {
	req.Covers(t, "THR-018", "CFG-001")
	admin := freeAddr(t)
	code := serveUntilTerm(t, []string{pepperEnv, "VFAPI_ADMIN_LISTEN_ADDR=" + admin, accessURL(t)}, func(string) {
		if conn, err := net.DialTimeout("tcp", admin, 200*time.Millisecond); err == nil {
			_ = conn.Close()
			t.Error("the console listens although admin.enabled is off")
		}
	})
	if code != 0 {
		t.Fatalf("exit %d", code)
	}
}

func TestServeRefusesATakenConsoleAddress(t *testing.T) {
	req.Covers(t, "THR-018")
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = l.Close() }()
	env := append(consoleEnv(l.Addr().String()), dbURL(t), accessURL(t), "VFAPI_SERVER_LISTEN_ADDR="+freeAddr(t), "VFAPI_HEALTH_LISTEN_ADDR="+freeAddr(t))
	if code, _, stderr := runCmd([]string{"serve"}, env); code != config.ExitCode || !strings.Contains(stderr, "admin.listen_addr") {
		t.Fatalf("exit %d, %q", code, stderr)
	}
}

func TestReportUsageLogsOnlyTrouble(t *testing.T) {
	req.Covers(t, "RATE-014")
	var buf bytes.Buffer
	report := reportUsage(slog.New(slog.NewTextHandler(&buf, nil)))
	report(metering.Report{Rows: 3})
	if buf.Len() != 0 {
		t.Fatalf("a clean flush logged %q", buf.String())
	}
	report(metering.Report{Err: errors.New("store down"), Dropped: 2})
	if out := buf.String(); !strings.Contains(out, "usage write failed") || !strings.Contains(out, "dropped=2") {
		t.Fatalf("trouble not logged: %q", out)
	}
}

func TestReportRetentionLogsFailuresAndRemovals(t *testing.T) {
	var buf bytes.Buffer
	report := reportRetention(slog.New(slog.NewTextHandler(&buf, nil)))
	report(0, nil)
	if buf.Len() != 0 {
		t.Fatalf("a round that removed nothing logged %q", buf.String())
	}
	report(3, nil)
	report(0, errors.New("store down"))
	if out := buf.String(); !strings.Contains(out, "removed=3") || !strings.Contains(out, "refresh retention failed") {
		t.Fatalf("not logged: %q", out)
	}
}

// A live-sources registry that does not parse stops the start.
func TestServeRefusesAnUnreadableRefreshRegistry(t *testing.T) {
	req.Covers(t, "CFG-005")
	code, _, stderr := runCmd([]string{"serve"}, []string{pepperEnv, accessURL(t), dbURL(t), allowLoopback,
		"VFAPI_REFRESH_SOURCES_JSON={", "VFAPI_SERVER_LISTEN_ADDR=" + freeAddr(t), "VFAPI_HEALTH_LISTEN_ADDR=" + freeAddr(t)})
	if code != config.ExitCode || stderr == "" {
		t.Fatalf("exit %d, %q", code, stderr)
	}
}

// With the keepers off (db.kept_refresh_at 0s) no start lap runs: readiness
// is never held for one, so /readyz names no warm check (#365).
func TestServeWithTheKeepersOffHoldsNoLap(t *testing.T) {
	code := serveUntilTermWithHealth(t, []string{pepperEnv, accessURL(t), allowLoopback, "VFAPI_DB_KEPT_REFRESH_AT=0s"}, func(_, health string) {
		resp, body := answer(t, "http://"+health+"/readyz") //nolint:bodyclose // answer reads and closes the body
		if strings.Contains(body, `"warm"`) {
			t.Errorf("readiness held for a lap with the keepers off: %d %s", resp.StatusCode, body)
		}
	})
	if code != 0 {
		t.Fatalf("exit %d", code)
	}
}
