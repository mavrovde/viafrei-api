package httpapi

import (
	"context"
	"log/slog"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"

	"github.com/mavrovde/viafrei-api/internal/app/admission"
)

// RequestIDHeader carries the request id in both directions.
const RequestIDHeader = "X-Request-Id"

type ctxKey struct{}

// requestContext is what every answer needs to know about its request.
type requestContext struct {
	id      string
	path    string
	baseURL string
}

func requestFrom(ctx context.Context) requestContext {
	rc, _ := ctx.Value(ctxKey{}).(requestContext)
	return rc
}

// RequestIDFrom returns the request id carried by ctx.
func RequestIDFrom(ctx context.Context) string { return requestFrom(ctx).id }

var clientRequestID = regexp.MustCompile(`^[A-Za-z0-9._-]{8,64}$`)

// withRequest assigns the request id (keeping a well-formed client value),
// records the path and base URL, and echoes the id on the answer.
func withRequest(baseURL string) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			id := r.Header.Get(RequestIDHeader)
			if !clientRequestID.MatchString(id) {
				id = newRequestID()
			}
			w.Header().Set(RequestIDHeader, id)
			ctx := context.WithValue(r.Context(), ctxKey{}, requestContext{id: id, path: r.URL.Path, baseURL: baseURL})
			next.ServeHTTP(w, r.WithContext(ctx))
		})
	}
}

func newRequestID() string { return uuid.Must(uuid.NewV7()).String() }

// securityHeaders sets the headers every answer carries (NFR-SEC-001). It
// runs first, so a problem written by any later middleware carries them too.
// The service answers JSON only and serves no cross-origin requests yet, so
// the CSP and CORP values apply to every answer.
func securityHeaders(hstsMaxAge time.Duration) func(http.Handler) http.Handler {
	hsts := "max-age=" + strconv.FormatInt(int64(hstsMaxAge/time.Second), 10) + "; includeSubDomains"
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			h := w.Header()
			h.Set("Strict-Transport-Security", hsts)
			h.Set("X-Content-Type-Options", "nosniff")
			h.Set("Content-Security-Policy", "default-src 'none'; frame-ancestors 'none'")
			h.Set("Referrer-Policy", "no-referrer")
			h.Set("Cross-Origin-Resource-Policy", "same-site")
			next.ServeHTTP(w, r)
		})
	}
}

// limitURI answers 414 uri-too-long above server.max_uri_bytes (PROT-006).
func limitURI(maxBytes int) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if len(r.RequestURI) > maxBytes {
				writeProblem(w, newProblem(r.Context(), SlugURITooLong, "The request URI is longer than the service accepts.", 0))
				return
			}
			next.ServeHTTP(w, r)
		})
	}
}

// withDeadline bounds every request by deadline.request (NFR-PERF-001). The
// store derives the statement timeout from this deadline and cancels the
// statement on the server when it passes.
func withDeadline(d time.Duration) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			ctx, cancel := context.WithTimeout(r.Context(), d)
			defer cancel()
			next.ServeHTTP(w, r.WithContext(ctx))
		})
	}
}

// recoverPanics turns a panic into 500 internal; the details go to the log
// only (ERR-008). A panic after the handler has started its answer cannot
// become a problem: a second status line and body would follow the first.
// The connection is aborted instead (http.ErrAbortHandler), so the client
// sees a truncated answer, never a corrupted one.
func recoverPanics(log *slog.Logger) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			tw := &writeTracker{ResponseWriter: w}
			defer func() { //nolint:contextcheck // false positive on a deferred recover; r.Context() is passed below
				if v := recover(); v != nil {
					if v == http.ErrAbortHandler { //nolint:errorlint // sentinel compared by identity, as net/http does
						panic(v)
					}
					log.ErrorContext(r.Context(), "panic", "requestId", RequestIDFrom(r.Context()), "panic", v, "answerStarted", tw.started)
					if tw.started {
						panic(http.ErrAbortHandler)
					}
					writeProblem(w, newProblem(r.Context(), SlugInternal, "An unexpected fault occurred; quote the request id.", 0))
				}
			}()
			next.ServeHTTP(tw, r)
		})
	}
}

// writeTracker records whether the answer has started: a status line or a
// body byte has been handed to the writer.
type writeTracker struct {
	http.ResponseWriter
	started bool
}

func (t *writeTracker) WriteHeader(code int) {
	t.started = true
	t.ResponseWriter.WriteHeader(code)
}

func (t *writeTracker) Write(b []byte) (int, error) {
	t.started = true
	return t.ResponseWriter.Write(b)
}

func (t *writeTracker) Unwrap() http.ResponseWriter { return t.ResponseWriter }

type statusRecorder struct {
	http.ResponseWriter
	status int
}

func (s *statusRecorder) WriteHeader(code int) {
	if s.status == 0 {
		s.status = code
	}
	s.ResponseWriter.WriteHeader(code)
}

func (s *statusRecorder) Write(b []byte) (int, error) {
	if s.status == 0 {
		s.status = http.StatusOK
	}
	return s.ResponseWriter.Write(b)
}

func (s *statusRecorder) Unwrap() http.ResponseWriter { return s.ResponseWriter }

// accessLog writes one structured line per request. The query string is not
// logged: it may carry a key presented by mistake. The line says where the
// request's time went: how long its reads waited for an admission permit
// (admissionWaitMs), their permit-held time, summed over the request's
// reads (storageMs: it includes opening each transaction, taking its slot
// and the Go work inside the read, exceeds durationMs when reads run at the
// same time, and counts a read the deadline cut up to the answer, its
// permit still held while the cancel lands), and the named statement a read had started last when
// the request's deadline cut it, by the request's context or by the
// statement timeout the read set from it (cutStatement, empty when no cut
// read had started a statement), so a request answered at the deadline
// shows whether it waited, read, or both. A line of a 5xx also names the
// problem answered (problem: its catalogue slug, as sniffProblems read it
// from the body, empty when the body was no problem) and whether the
// client had gone before the answer (clientGone: the request's own
// context ended, so the deadline that cut a read was the client's, not
// ours).
func accessLog(log *slog.Logger, now func() time.Time) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			start := now()
			rec := &statusRecorder{ResponseWriter: w}
			tallied := admission.WithTally(r.Context())
			tally := admission.TallyOf(tallied)
			note := &problemNote{}
			next.ServeHTTP(rec, r.WithContext(context.WithValue(tallied, problemNoteKey{}, note)))
			attrs := []any{
				"requestId", RequestIDFrom(r.Context()),
				"method", r.Method,
				"path", r.URL.Path,
				"status", rec.status,
				"durationMs", now().Sub(start).Milliseconds(),
				"admissionWaitMs", tally.Wait().Milliseconds(),
				"storageMs", tally.Storage().Milliseconds(),
				"cutStatement", tally.Cut(),
			}
			if rec.status >= http.StatusInternalServerError {
				attrs = append(attrs, "problem", note.get(), "clientGone", r.Context().Err() != nil)
			}
			log.Info("request", attrs...)
		})
	}
}

// problemNote is the slug of the problem a request's 5xx answered, set by
// sniffProblems and read by accessLog.
type problemNote struct {
	mu   sync.Mutex
	slug string
}

func (n *problemNote) set(slug string) { n.mu.Lock(); defer n.mu.Unlock(); n.slug = slug }

func (n *problemNote) get() string { n.mu.Lock(); defer n.mu.Unlock(); return n.slug }

type problemNoteKey struct{}

// problemSlugIn is a problem body's type slug (newProblem: base +
// "/problems/" + slug).
var problemSlugIn = regexp.MustCompile(`"type"\s*:\s*"[^"]*/problems/([a-z0-9-]+)"`)

// problemHeadBytes is how much of a 5xx problem body is kept to find its
// type: the type is the body's first field (Problem), so a few hundred
// bytes always hold it.
const problemHeadBytes = 2048

// sniffProblems reads the type of a 5xx problem body into the request's
// problemNote (accessLog). It sits inside compress, so it sees the body as
// written, and outside every writer of a problem (huma's, writeProblem, the
// cache's replay). It only reads: the body passes through unchanged.
func sniffProblems(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		note, _ := r.Context().Value(problemNoteKey{}).(*problemNote)
		if note == nil {
			next.ServeHTTP(w, r)
			return
		}
		sw := &problemSniffer{ResponseWriter: w}
		next.ServeHTTP(sw, r)
		if m := problemSlugIn.FindSubmatch(sw.head); m != nil {
			note.set(string(m[1]))
		}
	})
}

// problemSniffer keeps the head of a 5xx problem body.
type problemSniffer struct {
	http.ResponseWriter
	status int
	head   []byte
}

func (s *problemSniffer) WriteHeader(code int) {
	if s.status == 0 {
		s.status = code
	}
	s.ResponseWriter.WriteHeader(code)
}

func (s *problemSniffer) Write(b []byte) (int, error) {
	if s.status == 0 {
		s.status = http.StatusOK
	}
	if s.status >= http.StatusInternalServerError && len(s.head) < problemHeadBytes &&
		strings.HasPrefix(s.Header().Get("Content-Type"), ProblemContentType) {
		s.head = append(s.head, b[:min(len(b), problemHeadBytes-len(s.head))]...)
	}
	return s.ResponseWriter.Write(b)
}

func (s *problemSniffer) Unwrap() http.ResponseWriter { return s.ResponseWriter }
