package store

import (
	"context"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/mavrovde/viafrei-api/internal/domain/provenance"
)

// freshHeld keeps the newest data-status read of each family
// (api_provenance_fresh) for ttl (db.provenance_status_ttl), so the database
// reads a family's status at most once per ttl whatever the request rate:
// the provenance's status half was read per family set and versions, about
// 1,600 statements a minute on prod (2026-12-17, #339), while each answer
// asks one of a few dozen sets of the same few hundred families.
//
// A family's held rows answer a request while they are younger than ttl and
// carry the versions the request's answer is tagged with (the family's data
// and confirmation versions, and the register fingerprint the read was
// made under): a held read never answers a request holding other versions,
// so a family whose status moved is read again at once (#339 AC2: a source
// turning stale is reported within ttl plus one read). The families a
// request misses are read in one statement, one such read at a time
// (gate), and a waiting request takes what the read before it held.
type freshHeld struct {
	ttl  time.Duration
	gate chan struct{}

	mu       sync.Mutex
	byFamily map[string]heldFamily
	// last is the service's newest versions read and when it was made
	// (noteVersions): the data status of a read no answer is tagged for,
	// while it is younger than ttl.
	last   provenance.Versions
	lastAt time.Time
}

// noteVersions keeps vs, a versions read made at at, as the newest when it
// is.
func (h *freshHeld) noteVersions(vs provenance.Versions, at time.Time) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if at.After(h.lastAt) {
		h.last, h.lastAt = vs, at
	}
}

// latest is the newest versions read when it is younger than ttl at now.
func (h *freshHeld) latest(now time.Time) (provenance.Versions, bool) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.ttl <= 0 || h.lastAt.IsZero() || now.Sub(h.lastAt) >= h.ttl {
		return provenance.Versions{}, false
	}
	return h.last, true
}

// fromVersions puts in out the data status of each family of refs that vs
// holds whole, as api_provenance_fresh would read it in the same snapshot,
// and is the others, each once, in the order asked: a family with more than
// one status row, one whose versions do not parse, and every family when vs
// carries no status shapes (a read made before them). A family vs has no
// status row of is the one row of nulls the statement answers for it: the
// register a family is asked from excludes the families its rules exclude,
// as the status rows do, so it has no status row at all.
func fromVersions(refs []string, vs provenance.Versions, out map[string][]freshRow) []string {
	var miss []string
	for _, f := range refs {
		if _, done := out[f]; done || slices.Contains(miss, f) {
			continue
		}
		row, ok := statusFrom(vs, f)
		if !ok {
			miss = append(miss, f)
			continue
		}
		out[f] = []freshRow{row}
	}
	return miss
}

// statusFrom is family's one status row as vs holds it, and whether vs holds
// it whole: the version and its data instant (familyVersion), the
// confirmation version and its instant (confirmationVersion), and the
// interval of its own row (statusShape).
func statusFrom(vs provenance.Versions, family string) (freshRow, bool) {
	if vs.Statuses == nil {
		return freshRow{}, false
	}
	shape, ok := vs.Statuses[family]
	if !ok {
		_, f := vs.Families[family]
		_, c := vs.Confirmations[family]
		return freshRow{}, !f && !c
	}
	n, interval, _ := strings.Cut(shape, "@")
	version, okF := vs.Families[family]
	confirmation, okC := vs.Confirmations[family]
	if n != "1" || !okF || !okC {
		return freshRow{}, false
	}
	row := freshRow{version: version, confirmation: confirmation}
	_, asOf, _ := strings.Cut(version, "@")
	readAt, _, _ := strings.Cut(confirmation, "@")
	var okA, okR bool
	if row.asOf, okA = epochTime(asOf); !okA {
		return freshRow{}, false
	}
	if row.readAt, okR = epochTime(readAt); !okR {
		return freshRow{}, false
	}
	if interval != "" {
		c, err := strconv.ParseInt(interval, 10, 64)
		if err != nil {
			return freshRow{}, false
		}
		row.cadence = &c
	}
	return row, true
}

// epochTime is the instant of PostgreSQL's extract(epoch from t)::text
// (seconds, up to six decimals), nil for empty, as pgx scans a timestamptz
// (time.Unix, microseconds); false for any other text.
func epochTime(s string) (*time.Time, bool) {
	if s == "" {
		return nil, true
	}
	whole, frac, _ := strings.Cut(s, ".")
	if whole == "" || len(frac) > 9 || strings.Trim(whole+frac, "0123456789") != "" {
		return nil, false
	}
	sec, err := strconv.ParseInt(whole, 10, 64)
	if err != nil {
		return nil, false
	}
	var nsec int64
	if frac != "" {
		nsec, _ = strconv.ParseInt(frac+strings.Repeat("0", 9-len(frac)), 10, 64)
	}
	t := time.Unix(sec, nsec)
	return &t, true
}

// heldFamily is one family's held rows, when their read began, the versions
// they carry and the register fingerprint they were read under.
type heldFamily struct {
	at       time.Time
	version  string
	register string
	rows     []freshRow
}

// newFreshHeld is a freshHeld keeping reads for ttl; ttl 0 keeps none.
func newFreshHeld(ttl time.Duration) *freshHeld {
	return &freshHeld{ttl: ttl, gate: make(chan struct{}, 1), byFamily: map[string]heldFamily{}}
}

// heldVersion is the version key of family under vs: its data version and
// its confirmation version (empty for a family with no status row).
func heldVersion(vs provenance.Versions, family string) string {
	return vs.Families[family] + "\x01" + vs.Confirmations[family]
}

// missing are the families of refs no held read answers at now under vs,
// each once, in the order asked; out has the held rows of the others.
func (h *freshHeld) missing(refs []string, vs provenance.Versions, now time.Time, out map[string][]freshRow) []string {
	h.mu.Lock()
	defer h.mu.Unlock()
	var miss []string
	for _, f := range refs {
		if _, done := out[f]; done {
			continue
		}
		e, ok := h.byFamily[f]
		if ok && now.Sub(e.at) < h.ttl && e.register == vs.Register && e.version == heldVersion(vs, f) {
			out[f] = e.rows
			continue
		}
		if !slices.Contains(miss, f) {
			miss = append(miss, f)
		}
	}
	return miss
}

// keep holds the rows read for refs from at under register, and drops
// every family held longer than ttl.
func (h *freshHeld) keep(refs []string, read map[string][]freshRow, at time.Time, register string) {
	h.mu.Lock()
	defer h.mu.Unlock()
	for f, e := range h.byFamily {
		if at.Sub(e.at) >= h.ttl {
			delete(h.byFamily, f)
		}
	}
	for _, f := range refs {
		rows := read[f]
		e := heldFamily{at: at, register: register, rows: rows}
		if len(rows) > 0 {
			e.version = rows[0].version + "\x01" + rows[0].confirmation
		} else {
			e.version = "\x01"
		}
		h.byFamily[f] = e
	}
}

// get answers refs under vs: the held rows of each family a held read
// answers, the others read by read in one statement once the gate is free
// (a request waiting for it takes what the read before it held first).
// With ttl 0 every family is read.
func (h *freshHeld) get(ctx context.Context, refs []string, vs provenance.Versions, now func() time.Time,
	read func(context.Context, []string) (map[string][]freshRow, error)) (map[string][]freshRow, error) {
	if h.ttl <= 0 {
		return read(ctx, refs)
	}
	out := map[string][]freshRow{}
	if len(h.missing(refs, vs, now(), out)) == 0 {
		return out, nil
	}
	select {
	case h.gate <- struct{}{}:
	case <-ctx.Done():
		return nil, ctx.Err()
	}
	defer func() { <-h.gate }()
	miss := h.missing(refs, vs, now(), out)
	if len(miss) == 0 {
		return out, nil
	}
	at := now()
	got, err := read(ctx, miss)
	if err != nil {
		return nil, err
	}
	h.keep(miss, got, at, vs.Register)
	for _, f := range miss {
		if rows, ok := got[f]; ok {
			out[f] = rows
		}
	}
	return out, nil
}

// size is how many families h holds.
func (h *freshHeld) size() int {
	h.mu.Lock()
	defer h.mu.Unlock()
	return len(h.byFamily)
}
