package store

import (
	"context"
	"encoding/json"

	"github.com/jackc/pgx/v5"

	"github.com/mavrovde/viafrei-api/internal/domain/access"
	"github.com/mavrovde/viafrei-api/internal/domain/provenance"
)

// rulingsSetting is the transaction's own setting that tells the statements
// what the source rules say of each family (familyRulings): a JSON object of
// the family's name and its ruling's letters. A family it does not name, and
// every family when it is empty or missing, is matched against the rules in
// the statement, as it was before.
//
// Nearly every statement asks which of its families may be read
// (ruledFamilies, openFamilies, heldFamilies, rulesOfFamilies), and each
// answered it by matching each family against every rule's pattern: 4 to 5 ms
// for the hundred families of a road read, about twenty times for one
// listPlaceCards, always with the same outcome.
const rulingsSetting = "viafrei_api.family_rulings"

// noRulings is rulingsSetting's value that decides nothing.
const noRulings = "{}"

// The letters of a family's ruling, each one thing the rules say of it. A
// family that has none is given to everybody by everything they state.
const (
	// rulingRefused: the source rule does not give its rows to the key
	// (rulesGive).
	rulingRefused = "r"
	// rulingHeld: heldFamilies leaves it out.
	rulingHeld = "h"
	// rulingClosed: its own facts do not let everybody see and use its rows
	// (factsOpen).
	rulingClosed = "c"
	// rulingMatched: some source rule matches it (rulesOfFamilies).
	rulingMatched = "m"
)

// rulingOf is the ruling of the family expr, null when it is not decided:
// the setting is read once a statement, not once a family.
func rulingOf(expr string) string {
	return `(select coalesce(nullif(current_setting('` + rulingsSetting + `', true), ''), '` + noRulings + `')::jsonb) ->> ` + expr
}

// ruledOr is whether the ruling of the family expr lacks letter, and rule,
// the same question asked of the rules, while the family is not decided.
func ruledOr(expr, letter, rule string) string {
	return `coalesce(strpos(` + rulingOf(expr) + `, '` + letter + `') = 0, ` + rule + `)`
}

// matchedOr is whether a source rule may match the family expr: a family
// decided to match none needs no look at them.
func matchedOr(expr string) string {
	return `coalesce(strpos(` + rulingOf(expr) + `, '` + rulingMatched + `') > 0, true)`
}

// familyRulingsRead decides every family of the register, for the
// transaction's key (ownKeyOn), by the rules' own texts. A family whose
// licence is still pending is left undecided: the register's fingerprint
// holds none (sourceCTE), so it does not move with their rules.
var familyRulingsRead = named("api_family_rulings", `
select x.f, concat(
         case when not `+rulesGive("x.f")+` then '`+rulingRefused+`' end,
         case when not (`+notHeld("x.f")+`) then '`+rulingHeld+`' end,
         case when not (`+factsOpen("x.f")+`) then '`+rulingClosed+`' end,
         case when exists (select from contract_source_rules k where x.f ~ k.pattern) then '`+rulingMatched+`' end)
from (select distinct s.source_ref::text f from contract_sources s
      where s.source_ref is not null and coalesce(s.licence_code, '') !~* '^pending') x`)

// keptRulings are the rulings one read decided, as rulingsSetting carries
// them, and the fingerprint of the register (provenance.Versions.Register)
// the read was made under.
type keptRulings struct {
	register string
	setting  string
}

// WithFamilyRulings keeps what the source rules say of each family for the
// reads (db.kept_family_rulings), one kept read an audience, read again every
// db.kept_refresh_at and at once when the register moved. A no-op without
// WithKeeper; call it before WithKeptRoom.
func (s *Store) WithFamilyRulings(on bool) *Store {
	if s.landKept == nil || !on {
		return s
	}
	s.rulingsKept = newKept[keptValue[keptRulings]]("family_rulings", s.nowKept.set, s.nowFn, s.log)
	return s
}

// rulings is rulingsSetting's value for a read of ctx: the kept rulings of
// its audience while they were decided under the register its answer is tagged
// with (or the last one read, for a read no answer is tagged for). The
// fingerprint moves with every row and view the rules are read from
// (registerProbe), so a rule that changed is asked of the database from the
// next versions read on, as an answer the cache keeps ends then. Without such
// rulings nothing is decided here and the keeper's next step decides them; no
// read waits for it.
func (s *Store) rulings(ctx context.Context) string {
	if s.rulingsKept == nil {
		return noRulings
	}
	vs, ok := s.versionsFor(ctx)
	if !ok || vs.Register == "" {
		return noRulings
	}
	aud := access.AudienceOf(ctx)
	read := func(ctx context.Context) (keptValue[keptRulings], error) {
		return s.readRulings(access.WithAudience(ctx, aud))
	}
	held, _, ok := s.rulingsKept.lookup(string(aud), read, false)
	if !ok {
		return noRulings
	}
	if held.v.register != vs.Register {
		s.rulingsKept.lookup(string(aud), read, true)
		return noRulings
	}
	return held.v.setting
}

// versionsFor are the versions the answer of ctx is tagged with, else the
// last the service read; false before its first.
func (s *Store) versionsFor(ctx context.Context) (provenance.Versions, bool) {
	if vs, ok := provenance.VersionsIn(ctx); ok {
		return vs, true
	}
	return s.lastVersions()
}

// lastVersions are the versions of the sources last read, however old, with
// the register's fingerprint last read; false before the first.
func (s *Store) lastVersions() (provenance.Versions, bool) {
	vs, ok := s.freshHeld.lastRead()
	s.refs.mu.Lock()
	defer s.refs.mu.Unlock()
	vs.Register = s.refs.register
	return vs, ok
}

// readRulings decides every family for the audience of ctx. The register's
// fingerprint is the one last read before it, so the rulings are never older
// than the fingerprint they are kept under.
func (s *Store) readRulings(ctx context.Context) (keptValue[keptRulings], error) {
	vs, _ := s.lastVersions()
	out := keptValue[keptRulings]{at: s.nowFn()}
	of, err := ReadValue(ctx, s, func(ctx context.Context, tx pgx.Tx) (map[string]string, error) {
		of := map[string]string{}
		var family, ruling string
		rows, _ := run(ctx, tx, familyRulingsRead)
		_, err := pgx.ForEachRow(rows, []any{&family, &ruling}, func() error {
			// A name the setting cannot carry stays undecided.
			if sourceWord.MatchString(family) {
				of[family] = ruling
			}
			return nil
		})
		return of, err
	})
	if err != nil {
		return out, err
	}
	setting, err := json.Marshal(of)
	out.v = keptRulings{register: vs.Register, setting: string(setting)}
	return out, err
}

// lastRead is the newest versions read, however old, and whether there was
// one; without the fingerprints, which are read after the families'.
func (h *freshHeld) lastRead() (provenance.Versions, bool) {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.last, !h.lastAt.IsZero()
}
