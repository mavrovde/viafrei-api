package translationservice

import (
	"context"
	"log/slog"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/mavrovde/viafrei-api/internal/app/breaker"
	"github.com/mavrovde/viafrei-api/internal/domain/translation"
)

// Service is the translation service as the answers ask it.
type Service struct {
	c       *client
	set     Settings
	now     func() time.Time
	log     *slog.Logger
	breaker *breaker.Breaker

	mu sync.Mutex
	// seq counts the askings for landings answered. landed is the one each
	// ticket was in, all the last that named every ticket.
	seq, all uint64
	landed   map[string]uint64
	next     string
	// quiet is whether the last asking for landings failed.
	quiet bool
	// last is why the last call failed; since when none is asked (zero: it is).
	last  string
	since time.Time
	n     Counts
}

// Counts are the calls since the start: Asked those made with texts, Failed
// those of them that brought nothing, by their reason, Paused the answers told
// without a call while none was made, and Down the time without calls.
type Counts struct {
	Asked, Failed, Paused int
	Reasons               map[string]int
	Down                  time.Duration
}

// New is a client of the service at base. It calls nothing: whether the
// service is there is no matter of the start. hc nil is a client of its own.
func New(base string, set Settings, hc *http.Client, now func() time.Time, log *slog.Logger) *Service {
	if hc == nil {
		hc = &http.Client{}
		if t, ok := http.DefaultTransport.(*http.Transport); ok {
			t = t.Clone()
			// every connection goes to this one host
			t.MaxIdleConnsPerHost = t.MaxIdleConns
			hc.Transport = t
		}
	}
	own := *hc
	own.CheckRedirect = noRedirect
	s := &Service{c: &client{base: strings.TrimRight(base, "/"), set: set, http: &own}, set: set, now: now, log: log,
		landed: map[string]uint64{}, n: Counts{Reasons: map[string]int{}}}
	s.breaker = breaker.New(breaker.Settings{FailureThreshold: set.Failures, Window: set.Pause, OpenFor: set.Pause, HalfOpenProbes: 1}, now, s.changed)
	return s
}

// changed logs that the service is asked no longer, or again.
func (s *Service) changed(ch breaker.Change) {
	s.mu.Lock()
	var down time.Duration
	reason := s.last
	switch {
	case ch.To == breaker.Open && s.since.IsZero():
		s.since = s.now()
	case ch.To == breaker.Closed && !s.since.IsZero():
		down, s.since = s.now().Sub(s.since), time.Time{}
		s.n.Down += down
	}
	s.mu.Unlock()
	switch {
	case ch.To == breaker.Open && ch.From == breaker.Closed:
		s.log.Error("the translation service does not answer: it is not asked for a while, what is translated stays, new texts are shown in German",
			"kind", "translation_service_down", "reason", reason, "failures", s.set.Failures, "pause", s.set.Pause.String())
	case ch.To == breaker.Closed:
		s.log.Info("the translation service answers again", "kind", "translation_service_up", "down_seconds", int(down.Seconds()))
	}
}

// Translate asks for the texts of one step of an answer, for at most what
// spent left of Settings.Timeout; the service is told as much less than
// Settings.Budget, and with nothing left of that it is not asked. A call that
// ends because its caller went away or ran out of its own time, and one that
// had not the whole time and used it up, say nothing about the service.
//
// The first call after a pause decides whether the service is back: it asks for
// what a reader asks, which a service may fail at that answers all else.
func (s *Service) Translate(ctx context.Context, lang string, texts []translation.Asked, spent time.Duration) ([]translation.Told, error) {
	limit, budget := s.set.Timeout-spent, s.set.Budget-spent
	if budget <= 0 {
		return nil, &Failure{Reason: reasonSpent}
	}
	ticket, err := s.breaker.Allow()
	if err != nil {
		s.count(func(n *Counts) { n.Paused++ })
		return nil, &Failure{Reason: reasonPaused}
	}
	outcome := breaker.Ignored
	defer func() { ticket.Done(outcome) }() // a panic gives the trial back
	var out []translation.Told
	var sent bool
	f := s.call(ctx, limit, len(texts), func(ctx context.Context) (f *Failure) {
		out, sent, f = s.c.translate(ctx, lang, texts, budget)
		return f
	})
	switch {
	case f == nil && sent:
		outcome = breaker.Success
	case f != nil && ctx.Err() == nil && (spent == 0 || f.Reason != reasonTimeout):
		outcome = breaker.Failure
	}
	if f != nil {
		return nil, f
	}
	return out, nil
}

// Early hands over the new messages, for at most Settings.EarlyTimeout. It says
// nothing about how the service answers the readers, and is not made while they
// do not ask it.
func (s *Service) Early(ctx context.Context, texts []translation.Asked) error {
	if s.breaker.State() != breaker.Closed {
		return &Failure{Reason: reasonPaused}
	}
	if f := s.call(ctx, s.set.EarlyTimeout, len(texts), func(ctx context.Context) *Failure { return s.c.early(ctx, texts) }); f != nil {
		return f
	}
	return nil
}

// call makes one call within limit, counts it and logs its failure, unless its
// caller went away.
func (s *Service) call(ctx context.Context, limit time.Duration, texts int, ask func(context.Context) *Failure) *Failure {
	s.count(func(n *Counts) { n.Asked++ })
	began := s.now()
	within, cancel := context.WithTimeout(ctx, limit)
	defer cancel()
	f := ask(within)
	if f == nil || ctx.Err() != nil {
		return f
	}
	s.count(func(n *Counts) { n.Failed++; n.Reasons[f.Reason]++; s.last = f.Reason })
	s.log.Warn("the translation service did not answer: the texts are shown as they are held here", "kind", "translation_service_failed",
		"reason", f.Reason, "status", f.Status, "texts", texts, "ms", s.now().Sub(began).Milliseconds())
	return f
}

// count changes the counts, and why the last call failed, under the lock.
func (s *Service) count(f func(*Counts)) {
	s.mu.Lock()
	defer s.mu.Unlock()
	f(&s.n)
}

// Counts are the calls since the start, and whether the service is asked now.
func (s *Service) Counts() (Counts, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	n := s.n
	n.Reasons = map[string]int{}
	for k, v := range s.n.Reasons {
		n.Reasons[k] = v
	}
	if !s.since.IsZero() {
		n.Down += s.now().Sub(s.since)
	}
	return n, s.since.IsZero()
}

// Mark is the moment of an answer.
func (s *Service) Mark() uint64 {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.seq
}

// Landed tells whether one of tickets landed after mark, or, with none, whether
// the service is worth asking again: it answered after mark, or its pause is
// over, and the next answer read anew tries it.
func (s *Service) Landed(mark uint64, tickets []string) bool {
	state := s.breaker.State()
	s.mu.Lock()
	defer s.mu.Unlock()
	if len(tickets) == 0 {
		return state == breaker.HalfOpen || state == breaker.Closed && s.seq > mark
	}
	if s.all > mark {
		return true
	}
	for _, t := range tickets {
		if s.landed[t] > mark {
			return true
		}
	}
	return false
}

// Keep asks for landings every Settings.Poll until ctx ends, and logs the
// counts every Settings.StatsEvery.
func (s *Service) Keep(ctx context.Context) {
	poll := time.NewTicker(s.set.Poll)
	defer poll.Stop()
	var stats <-chan time.Time
	if s.set.StatsEvery > 0 {
		t := time.NewTicker(s.set.StatsEvery)
		defer t.Stop()
		stats = t.C
	}
	for {
		select {
		case <-ctx.Done():
			return
		case <-poll.C:
			s.Poll(ctx)
		case <-stats:
			s.logStats()
		}
	}
}

// Poll is one asking for landings; none while the answers do not ask the
// service. What it brings says nothing about how the service answers them.
func (s *Service) Poll(ctx context.Context) {
	if s.breaker.State() != breaker.Closed {
		return
	}
	within, cancel := context.WithTimeout(ctx, s.set.Timeout)
	defer cancel()
	s.mu.Lock()
	after := s.next
	s.mu.Unlock()
	got, f := s.c.landings(within, after)
	if ctx.Err() != nil {
		return
	}
	s.mu.Lock()
	was := s.quiet
	s.quiet = f != nil
	if f == nil {
		s.land(got)
	}
	s.mu.Unlock()
	if f != nil && !was {
		s.log.Warn("the translation service does not say which texts are translated since: kept answers show them later", "kind", "translation_landings_failed", "reason", f.Reason, "status", f.Status)
	}
}

// land remembers an answer's tickets, at most Settings.TicketsMax: over it the
// memory starts again and every ticket counts as landed. Under s.mu.
func (s *Service) land(got landings) {
	s.seq++
	s.next = *got.Next
	if got.All || len(s.landed)+len(got.Landed) > s.set.TicketsMax {
		s.all = s.seq
		clear(s.landed)
		return
	}
	for _, t := range got.Landed {
		s.landed[t] = s.seq
	}
}

// logStats logs the counts since the start and whether the service is asked:
// down_seconds grows while it is not.
func (s *Service) logStats() {
	n, up := s.Counts()
	s.log.Info("translation service: the calls since the start", "kind", "translation_service_stats", "up", up, "asked", n.Asked, "failed", n.Failed, "paused", n.Paused,
		"timeout", n.Reasons[reasonTimeout], "unreachable", n.Reasons[reasonUnreachable], "busy", n.Reasons[reasonBusy], "status", n.Reasons[reasonStatus], "malformed", n.Reasons[reasonMalformed],
		"down_seconds", int(n.Down.Seconds()))
}
