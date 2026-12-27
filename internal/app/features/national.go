package features

import (
	"context"
	"slices"
	"sync"
	"time"

	"github.com/mavrovde/viafrei-api/internal/domain/access"
	"github.com/mavrovde/viafrei-api/internal/domain/national"
	"github.com/mavrovde/viafrei-api/internal/domain/provenance"
)

// National is the port of the national picture.
type National interface {
	// National returns one domain's figures from the given families at now;
	// fuelWindow is how young a price must be to count.
	National(ctx context.Context, domain string, families []string, now time.Time, fuelWindow time.Duration) (national.Read, error)
}

// NationalAnswer is the national picture.
type NationalAnswer struct {
	Rows []national.Row
	Meta Answer[struct{}]
}

// National answers the national picture for key (the site's home tiles, its
// live map and its national pages): every domain of national.Domains the key
// has the scope of, each from the families it may read there. A domain whose
// families are all withheld is left out and the answer is partial; one the
// key has no scope for is not asked.
func (s *Service) National(ctx context.Context, key access.Record, fuelWindow time.Duration) (NationalAnswer, error) {
	reg, gate, err := s.gate(ctx, key)
	if err != nil {
		return NationalAnswer{}, err
	}
	now := s.now()
	type part struct {
		domain    string
		permitted []string
		rows      []national.Row
		readAt    time.Time
		err       error
	}
	var parts []*part
	var consulted []string
	partial, asked := false, false
	for _, d := range national.Domains {
		if !key.Plan.Has(access.Scope(d)) {
			continue
		}
		asked = true
		permitted, withheld, err := gate.Answer(access.Answering(reg, d))
		if err != nil {
			partial = true
			continue
		}
		partial = partial || withheld
		consulted = append(consulted, permitted...)
		read := permitted
		if d == parkingDomain {
			read = parkingWriters(reg, gate, permitted)
		}
		parts = append(parts, &part{domain: d, permitted: read})
	}
	if !asked || len(consulted) == 0 {
		return NationalAnswer{}, access.ErrNonePermitted
	}
	// The domains' reads are independent: they run at the same time, each
	// in a read of its own (its own connection) under the request's
	// deadline, so the answer waits for the slowest ones, not for their sum.
	// At most Settings.ReadsAtOnce run together: a read takes one of the
	// key's admission permits, and a read past the key's share would wait
	// in the tier's queue, counted ahead of every other caller and shed
	// when its wait outlasts the budget, failing the whole answer. Their
	// rows are taken in the domains' order, and the first failure in that
	// order is the answer's.
	n := s.set.ReadsAtOnce
	if n <= 0 || n > len(parts) {
		n = len(parts)
	}
	slots := make(chan struct{}, n)
	var wg sync.WaitGroup
	// A panic of a read is taken and raised again in the request's
	// goroutine below, where the handler's recovery answers it (ERR-008):
	// left in its own goroutine it would end the process.
	panics := partPanics{log: s.log, answer: "national"}
	for _, p := range parts {
		panics.do(&wg, p.domain, func() {
			slots <- struct{}{}
			defer func() { <-slots }()
			var r national.Read
			r, p.err = s.repos.National.National(ctx, p.domain, p.permitted, now, fuelWindow)
			p.rows, p.readAt = r.Rows, r.ReadAt
		})
	}
	wg.Wait()
	panics.raise()
	// A part read from a kept read (#365) is as of its read: the answer is
	// as of its oldest part.
	at := now
	var rows []national.Row
	for _, p := range parts {
		if !p.readAt.IsZero() && p.readAt.Before(at) {
			at = p.readAt
		}
		if p.err != nil {
			return NationalAnswer{}, p.err
		}
		if err := gate.Check(national.Families(p.rows)); err != nil {
			return NationalAnswer{}, err
		}
		rows = append(rows, p.rows...)
	}
	// The national picture's families are the same on every page: their
	// provenance may come from a kept read, as its rows do (#402).
	pctx := provenance.WithKept(ctx)
	fams, err := s.provenanceOf(pctx, national.Credits(rows, gate.Permits), consulted)
	if err != nil {
		return NationalAnswer{}, err
	}
	at = oldestRead(at, provenance.KeptReadAt(pctx))
	slices.SortStableFunc(rows, func(a, b national.Row) int {
		return slices.Index(sections, a.Section) - slices.Index(sections, b.Section)
	})
	return NationalAnswer{Rows: rows, Meta: Answer[struct{}]{Families: fams, Partial: partial, At: at}}, nil
}

// parkingDomain is the domain of the national parking part.
const parkingDomain = "parking"

// parkingWriters are the families the national parking part reads: the
// parking families permitted, and every other family of the register the
// gate permits, as a family of another domain may write parking sites too
// (the Autobahn GmbH, a roads family, writes its lorry parks). The parking
// statement keeps only the families that hold a parking site, so the others
// read nothing; a family the gate refuses is never read, and is not counted
// as withheld here: its own domain's part says so.
func parkingWriters(reg []access.Terms, gate access.Gate, permitted []string) []string {
	out := slices.Clone(permitted)
	for _, t := range reg {
		if t.Domain != parkingDomain && gate.Permits(t.Family) {
			out = append(out, t.Family)
		}
	}
	return out
}

// sections is the answer order of the sections.
var sections = []string{national.SectionSituations, national.SectionStates, national.SectionFuel, national.SectionCharging,
	national.SectionParking, national.SectionFacilities, national.SectionPunctuality, national.SectionWarnings}
