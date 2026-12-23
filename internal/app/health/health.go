// Package health is the readiness use case (FR-SVC-004): storage must answer
// within the readiness timeout and state a compatible read-contract version.
package health

import (
	"context"
	"log/slog"
	"maps"
	"sync"
	"sync/atomic"
	"time"

	"github.com/mavrovde/viafrei-api/internal/domain/service"
)

// ContractReader is the port to storage that readiness needs.
type ContractReader interface {
	// ContractVersion returns the read-contract version storage publishes.
	ContractVersion(ctx context.Context) (string, error)
}

// Check names, and their outcomes.
const (
	CheckStorage  = "storage"
	CheckContract = "contract"
	Pass          = "pass"
	Fail          = "fail"
)

// Result is the outcome of one readiness check. It never carries error text,
// versions or addresses: the health answers are public.
type Result struct {
	Ready  bool
	Checks map[string]string
}

// Checker runs the readiness check.
type Checker struct {
	reader   ContractReader
	register SourceRegister
	expected service.ContractVersion
	timeout  time.Duration
	unlogged *Unlogged
	punct    PunctualitySnapshot
	log      *slog.Logger
	// answersFrom is when readiness stops waiting for the sources' answers
	// (WithRegister), answered whether they were found once.
	answersFrom time.Time
	now         func() time.Time
	answered    atomic.Bool
}

// NewChecker builds a Checker. timeout is health.ready_timeout.
func NewChecker(reader ContractReader, expected service.ContractVersion, timeout time.Duration) *Checker {
	return &Checker{reader: reader, expected: expected, timeout: timeout}
}

// Check asks storage for its contract version within the timeout.
func (c *Checker) Check(ctx context.Context) Result {
	ctx, cancel := context.WithTimeout(ctx, c.timeout)
	defer cancel()
	res := Result{Checks: map[string]string{CheckStorage: Fail, CheckContract: Fail}}
	raw, err := c.reader.ContractVersion(ctx)
	if err != nil {
		return res
	}
	res.Checks[CheckStorage] = Pass
	if c.unlogged != nil {
		res.Checks[CheckBoundValuesUnlogged] = Fail
		if c.unlogged.Check(ctx) {
			res.Checks[CheckBoundValuesUnlogged] = Pass
		}
	}
	if c.register != nil {
		res.Checks[CheckSourceRegister] = Fail
		if c.register.RegisterRefreshed() {
			res.Checks[CheckSourceRegister] = Pass
		}
		res.Checks[CheckSourceAnswers] = Fail
		if c.register.AnswersStated() {
			res.Checks[CheckSourceAnswers] = Pass
			c.answered.Store(true)
		}
	}
	if c.punct != nil {
		res.Checks[CheckPunctualitySnapshot] = c.punctuality(ctx)
	}
	got, err := service.ParseContractVersion(raw)
	if err != nil || !c.expected.Accepts(got) {
		return res
	}
	res.Checks[CheckContract] = Pass
	res.Ready = c.register == nil || c.register.RegisterRead() && (c.answered.Load() || !c.now().Before(c.answersFrom))
	return res
}

// ExpectedVersion resolves the read-contract version readiness requires:
// contract.expected when set, otherwise the version built into the binary.
func ExpectedVersion(configured, builtin string) (service.ContractVersion, error) {
	if configured == "" {
		configured = builtin
	}
	return service.ParseContractVersion(configured)
}

// Prober is what Memo memoises: a readiness check.
type Prober interface {
	Check(ctx context.Context) Result
}

// Memo answers readiness from one check per ttl (#155): readiness is
// served on the public listener without a per-address budget, so however
// many calls arrive, an instance reads storage for it at most once per
// ttl. Calls that arrive while a check runs wait for that check and take
// its result (one flight); the check runs without the caller's
// cancellation, so one caller that gives up never fails the others, and is
// bounded by the checker's own timeout.
type Memo struct {
	probe Prober
	ttl   time.Duration
	now   func() time.Time

	mu   sync.Mutex
	at   time.Time
	last Result
	held bool
}

// Memoise returns probe's result memoised for ttl on the clock now.
func Memoise(probe Prober, ttl time.Duration, now func() time.Time) *Memo {
	return &Memo{probe: probe, ttl: ttl, now: now}
}

// Check returns the memoised result while it is younger than ttl, else
// checks once more.
func (m *Memo) Check(ctx context.Context) Result {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.held && m.now().Sub(m.at) < m.ttl {
		return m.last
	}
	m.last = m.probe.Check(context.WithoutCancel(ctx))
	m.at, m.held = m.now(), true
	return m.last
}

// CheckWarm is the start lap's check (#365): the instance is not ready
// while it reads the site's slow questions for the first time, so the
// rollout keeps the instance before it serving until they are kept.
const CheckWarm = "warm"

// Gate holds readiness until Open: the probe's result, with the warm check
// failed and not ready, until the start lap ends.
type Gate struct {
	probe Prober
	open  atomic.Bool
}

// Hold returns probe's result held not ready until Open.
func Hold(probe Prober) *Gate {
	return &Gate{probe: probe}
}

// Open ends the hold: readiness is the probe's from now on.
func (g *Gate) Open() { g.open.Store(true) }

// Check returns the probe's result, not ready with the warm check failed
// while held.
func (g *Gate) Check(ctx context.Context) Result {
	r := g.probe.Check(ctx)
	if g.open.Load() {
		return r
	}
	checks := make(map[string]string, len(r.Checks)+1)
	maps.Copy(checks, r.Checks)
	checks[CheckWarm] = Fail
	return Result{Ready: false, Checks: checks}
}

// CheckBoundValuesUnlogged is the readiness detail of Unlogged: pass while
// the reader session writes no bound value to the server log. It never
// makes the instance not ready; locateSpot alone is switched off.
const CheckBoundValuesUnlogged = "bound_values_unlogged"

// BoundValueLog is the port to storage Unlogged reads: the reader
// session's log_parameter_max_length and log_parameter_max_length_on_error.
type BoundValueLog interface {
	BoundValueLog(ctx context.Context) (onStatement, onError int, err error)
}

// Unlogged holds whether the reader session logs no bound value, as its
// last check read it: locateSpot reads a precise position as a bound
// value, so it is served only while both limits are 0. Until the first
// check, and after a check that could not read them, it holds false.
type Unlogged struct {
	reader BoundValueLog
	ok     atomic.Bool
}

// NewUnlogged returns an Unlogged that reads reader.
func NewUnlogged(reader BoundValueLog) *Unlogged {
	return &Unlogged{reader: reader}
}

// Check reads both limits and holds whether both are 0.
func (u *Unlogged) Check(ctx context.Context) bool {
	onStatement, onError, err := u.reader.BoundValueLog(ctx)
	ok := err == nil && onStatement == 0 && onError == 0
	u.ok.Store(ok)
	return ok
}

// BoundValuesUnlogged reports the last check's outcome.
func (u *Unlogged) BoundValuesUnlogged() bool { return u.ok.Load() }

// WithUnlogged makes every readiness check also check u, reported as the
// detail CheckBoundValuesUnlogged once storage answers; it never changes
// Ready.
func (c *Checker) WithUnlogged(u *Unlogged) *Checker {
	c.unlogged = u
	return c
}

// CheckPunctualitySnapshot is the readiness detail of the areas'
// punctuality snapshot (#507): pass while the newest snapshot the platform
// wrote is no older than db.punctuality_snapshot_max_age. It never makes
// the instance not ready: a stale snapshot only takes the punctuality
// figures out of the answers.
const CheckPunctualitySnapshot = "punctuality_snapshot"

// The outcomes of CheckPunctualitySnapshot besides Pass: the snapshot is
// older than db.punctuality_snapshot_max_age or missing (Stale), or its age
// could not be read (Unreadable, logged with the error).
const (
	Stale      = "stale"
	Unreadable = "unreadable"
)

// punctuality reads the snapshot's age for CheckPunctualitySnapshot; a read
// that fails is logged with its error, so an unreadable snapshot is told
// apart from a stale one.
func (c *Checker) punctuality(ctx context.Context) string {
	fresh, _, err := c.punct.PunctualitySnapshot(ctx)
	switch {
	case err != nil:
		c.log.Warn("readiness: the punctuality snapshot's age could not be read, so its detail reads unreadable", slog.String("error", err.Error()))
		return Unreadable
	case !fresh:
		return Stale
	}
	return Pass
}

// PunctualitySnapshot is the port to storage the punctuality detail reads:
// whether the newest snapshot is held and fresh, and its age.
type PunctualitySnapshot interface {
	PunctualitySnapshot(ctx context.Context) (fresh bool, age time.Duration, err error)
}

// WithPunctuality makes every readiness check also read p, reported as the
// detail CheckPunctualitySnapshot once storage answers, a failed read logged
// to log; it never changes Ready.
func (c *Checker) WithPunctuality(p PunctualitySnapshot, log *slog.Logger) *Checker {
	c.punct, c.log = p, log
	return c
}

// CheckSourceRegister is the detail of whether the sources, their terms and
// how they are answered are being read again.
const CheckSourceRegister = "source_register"

// CheckSourceAnswers is the detail of whether the database states how the
// sources are answered. While it does not, the last known values are used,
// and none known, the restricting ones.
const CheckSourceAnswers = "source_answers"

// SourceRegister tells how the reads of the source register went.
type SourceRegister interface {
	// RegisterRead is whether one succeeded since the start.
	RegisterRead() bool
	// RegisterRefreshed is whether the last one did.
	RegisterRefreshed() bool
	// AnswersStated is whether the last one found how the sources are
	// answered.
	AnswersStated() bool
}

// WithRegister makes readiness wait for the first read of r, without which no
// key is answered, and for the sources' answers, at most answersWait
// (health.answers_wait) on the clock now: a new release does not take over on
// a database without them, and an instance that starts again after they were
// lost serves on the restricting side instead of never. A later failure
// changes only the details CheckSourceRegister and CheckSourceAnswers, for
// the last good read stays in use.
func (c *Checker) WithRegister(r SourceRegister, answersWait time.Duration, now func() time.Time) *Checker {
	c.register, c.now, c.answersFrom = r, now, now().Add(answersWait)
	return c
}
