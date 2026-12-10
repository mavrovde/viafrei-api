package httpapi

import (
	"compress/gzip"
	"io"
	"mime"
	"net/http"
	"strings"
	"sync"

	"github.com/andybalholm/brotli"

	"github.com/mavrovde/viafrei-api/internal/domain/number"
	"github.com/mavrovde/viafrei-api/internal/invariant"
)

// Content codings this service answers in, best first.
const (
	codingBrotli = "br"
	codingGzip   = "gzip"
)

// compress encodes an answer body of at least minBytes in br or gzip, as the
// client's Accept-Encoding allows (Performance-and-Caching). A smaller body,
// a 204 or 304, a body that is already encoded and a type that does not
// compress are sent as they are. Every answer varies by Accept-Encoding.
//
// The encoders are reused across answers (encoders): a new gzip encoder
// allocates about a megabyte of tables, so one per answer made garbage
// collection a quarter of the process's CPU under load, which on a one-CPU
// instance came out of the reads that hold storage permits. A reset encoder
// writes the bytes a new one writes.
func compress(minBytes, level int) func(http.Handler) http.Handler {
	pools := newEncoders(level)
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Add("Vary", "Accept-Encoding")
			coding := negotiateCoding(r.Header.Get("Accept-Encoding"))
			if coding == "" || r.Method == http.MethodHead {
				next.ServeHTTP(w, r)
				return
			}
			cw := &compressWriter{ResponseWriter: w, coding: coding, min: minBytes, pools: pools}
			defer cw.finish()
			next.ServeHTTP(cw, r)
		})
	}
}

// negotiateCoding picks br, else gzip, from an Accept-Encoding value; ""
// when the client accepts neither (RFC 9110 §12.5.3: q=0 refuses a coding,
// and * stands for every coding not named).
func negotiateCoding(accept string) string {
	q := map[string]float64{}
	for part := range strings.SplitSeq(accept, ",") {
		name, params, _ := strings.Cut(strings.TrimSpace(part), ";")
		weight := 1.0
		if v, ok := strings.CutPrefix(strings.TrimSpace(params), "q="); ok {
			f, err := number.ParseFinite(v)
			if err != nil {
				continue
			}
			weight = f
		}
		q[strings.ToLower(strings.TrimSpace(name))] = weight
	}
	for _, c := range []string{codingBrotli, codingGzip} {
		w, named := q[c]
		if !named {
			w, named = q["*"]
		}
		if named && w > 0 {
			return c
		}
	}
	return ""
}

// compressible lists the media types worth compressing.
func compressible(contentType string) bool {
	mt, _, err := mime.ParseMediaType(contentType)
	if err != nil {
		return false
	}
	return mt == "application/json" || strings.HasSuffix(mt, "+json") || strings.HasPrefix(mt, "text/")
}

// compressWriter holds the first minBytes of a body back to decide whether
// to encode it.
type compressWriter struct {
	http.ResponseWriter
	coding  string
	min     int
	pools   *encoders
	status  int
	held    []byte
	decided bool
	enc     io.WriteCloser
}

func (c *compressWriter) WriteHeader(code int) {
	if c.status == 0 {
		c.status = code
	}
}

func (c *compressWriter) Write(p []byte) (int, error) {
	if c.status == 0 {
		c.status = http.StatusOK
	}
	if !c.decided {
		c.held = append(c.held, p...)
		if len(c.held) < max(c.min, 1) {
			return len(p), nil
		}
		if err := c.decide(true); err != nil {
			return 0, err
		}
		return len(p), nil
	}
	if c.enc != nil {
		return c.enc.Write(p)
	}
	return c.ResponseWriter.Write(p)
}

// decide sends the header, encoding the body when big is true and the answer
// can be encoded, then writes what was held back.
func (c *compressWriter) decide(big bool) error {
	c.decided = true
	h := c.Header()
	if big && c.status != http.StatusNoContent && c.status != http.StatusNotModified &&
		h.Get("Content-Encoding") == "" && compressible(h.Get("Content-Type")) {
		h.Set("Content-Encoding", c.coding)
		h.Del("Content-Length")
		c.enc = c.pools.get(c.coding, c.ResponseWriter)
	}
	c.ResponseWriter.WriteHeader(c.status)
	held := c.held
	c.held = nil
	if len(held) == 0 {
		return nil
	}
	if c.enc != nil {
		_, err := c.enc.Write(held)
		return err
	}
	_, err := c.ResponseWriter.Write(held)
	return err
}

// finish sends a body that stayed below the threshold as it is and closes
// the encoder.
func (c *compressWriter) finish() {
	if !c.decided {
		if c.status == 0 {
			// Nothing was written: leave the answer to the server.
			return
		}
		_ = c.decide(false)
	}
	if c.enc != nil {
		_ = c.enc.Close()
		c.pools.put(c.coding, c.enc)
		c.enc = nil
	}
}

// encoders are the reusable br and gzip encoders of one level.
type encoders struct {
	br, gz sync.Pool
}

// resetter is an encoder that can be pointed at a new destination.
type resetter interface {
	io.WriteCloser
	Reset(io.Writer)
}

func newEncoders(level int) *encoders {
	return &encoders{
		br: sync.Pool{New: func() any { return brotli.NewWriterLevel(io.Discard, level) }},
		// The level is bounded 1..9 by the declaration, so the writer
		// cannot refuse it.
		gz: sync.Pool{New: func() any { return invariant.Must(gzip.NewWriterLevel(io.Discard, level)) }},
	}
}

// pool is the pool of coding: br, else gzip.
func (e *encoders) pool(coding string) *sync.Pool {
	if coding == codingBrotli {
		return &e.br
	}
	return &e.gz
}

// get is an encoder of coding writing to w, as a new one would.
func (e *encoders) get(coding string, w io.Writer) io.WriteCloser {
	enc := e.pool(coding).Get().(resetter)
	enc.Reset(w)
	return enc
}

// put takes back a closed encoder; it no longer holds its last destination.
func (e *encoders) put(coding string, enc io.WriteCloser) {
	r := enc.(resetter)
	r.Reset(io.Discard)
	e.pool(coding).Put(r)
}

// Unwrap lets http.ResponseController reach the connection.
func (c *compressWriter) Unwrap() http.ResponseWriter { return c.ResponseWriter }
