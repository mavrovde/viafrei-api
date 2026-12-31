package httpapi

import (
	"context"
	"fmt"
	"log/slog"
	"sync"
	"time"

	"github.com/mavrovde/viafrei-api/internal/domain/provenance"
)

// KeptVersions reads the family versions and the register fingerprint in
// the background (Keep), so no request waits on that read: on prod
// (2026-11-24) a burst of requests that arrived as the last read aged past
// cache.versions_ttl all waited on the one read in flight, and five
// fuel-option pages ended together at 1951 to 1967 ms, 503, behind a read
// the slow log held at 0.6 to 1.5 s. It is a VersionReader: a request whose
// kept read is older than the TTL (the keeper behind or failing) reads the
// versions itself, as before, so an answer is never checked against
// versions older than the TTL.
type KeptVersions struct {
	reader VersionReader
	ttl    time.Duration
	now    func() time.Time
	log    *slog.Logger

	mu   sync.Mutex
	vs   provenance.Versions
	at   time.Time // when the kept read started
	read bool      // vs holds a read
	// flight is the read running now, nil when there is none.
	flight *versionsFlight
}

// versionsFlight is one read of the versions, for all who ask meanwhile.
type versionsFlight struct {
	done chan struct{}
	vs   provenance.Versions
	err  error
}

// NewKeptVersions keeps the versions reader reads, younger than ttl
// (cache.versions_ttl), logging a failed background read on log.
func NewKeptVersions(reader VersionReader, ttl time.Duration, log *slog.Logger) *KeptVersions {
	return &KeptVersions{reader: reader, ttl: ttl, now: time.Now, log: log}
}

// FreshnessVersions answers the read in progress, or one it starts, to a
// request whose kept read was too old, which waits no longer than ctx. There
// is one read at a time, the keeper's or a request's: it is bounded by the TTL
// and goes on when the request that started it leaves.
func (k *KeptVersions) FreshnessVersions(ctx context.Context) (provenance.Versions, error) {
	k.mu.Lock()
	f := k.flight
	if f == nil {
		f = &versionsFlight{done: make(chan struct{})}
		k.flight = f
		go k.run(context.WithoutCancel(ctx), f)
	}
	k.mu.Unlock()
	select {
	case <-f.done:
		return f.vs, f.err
	case <-ctx.Done():
		return provenance.Versions{}, ctx.Err()
	}
}

// run reads the versions for f and keeps them. Its goroutine is no request's:
// a panic of the read is its failure.
func (k *KeptVersions) run(ctx context.Context, f *versionsFlight) {
	at := k.now()
	ctx, cancel := context.WithTimeout(ctx, k.ttl)
	defer cancel()
	defer func() {
		if p := recover(); p != nil {
			f.err = fmt.Errorf("httpapi: the versions read panicked: %v", p)
		}
		k.mu.Lock()
		k.flight = nil
		if f.err == nil {
			k.vs, k.at, k.read = f.vs, at, true
		}
		k.mu.Unlock()
		close(f.done)
	}()
	f.vs, f.err = k.reader.FreshnessVersions(ctx)
}

// kept returns the kept read and when it started, and whether there is one.
func (k *KeptVersions) kept() (provenance.Versions, time.Time, bool) {
	k.mu.Lock()
	defer k.mu.Unlock()
	return k.vs, k.at, k.read
}

// Keep reads the versions at once and again until ctx ends, each read
// starting late enough to spare the database and early enough that it
// lands before the last one is as old as the TTL: the next start is the
// TTL less the last read's duration and a margin of a tenth of the TTL
// after the last start (next), so with a 1 s TTL and reads of 70 to
// 120 ms about 75 reads a minute, where a read every half TTL made 120;
// 2 s (#339: the read is about 12 ms on prod, 2026-12-17, and at 1 s with
// the static probe 0.018 of a core against the 0.01 asked) made about 34
// (33.9 on prod, 2026-12-18, 13.6 ms a read, 0.0077 of a core: 0.0105
// with the probes and the five-minute reads), and the default 2.5 s about
// 27 (0.0061 of a core at 13.6 ms). A failed read is logged at warn and tried again at the next start;
// requests read the versions themselves once the kept read is as old as
// the TTL.
func (k *KeptVersions) Keep(ctx context.Context) {
	if k.ttl <= 0 {
		return
	}
	for {
		started := k.now()
		k.step(ctx)
		took := k.now().Sub(started)
		wait := time.NewTimer(k.next(took) - took)
		select {
		case <-ctx.Done():
			wait.Stop()
			return
		case <-wait.C:
		}
	}
}

// next is the time from one read's start to the next one's, given the
// read took took: the TTL less took and a tenth of the TTL, so the next
// read, if it takes as long, lands before the last is as old as the TTL;
// and at least a quarter of the TTL after the last read ended, so a slow
// database is not read back to back (requests then read the versions
// themselves while the kept read is as old as the TTL).
func (k *KeptVersions) next(took time.Duration) time.Duration {
	return max(k.ttl-took-k.ttl/10, took+k.ttl/4)
}

// step is one background read, bounded by the TTL.
func (k *KeptVersions) step(ctx context.Context) {
	if _, err := k.FreshnessVersions(ctx); err != nil && ctx.Err() == nil {
		k.log.Warn("httpapi: the background versions read failed; requests wait for the next one once the last read is cache.versions_ttl old", "err", err)
	}
}
