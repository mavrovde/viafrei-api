package store

import (
	"context"
	"encoding/json"
	"slices"
	"strings"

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
// holds none (sourceCTE), so it does not move with their rules. The row of no
// family is the probe of the rows they were decided from (referenceProbe), of
// the same snapshot.
var familyRulingsRead = named("api_family_rulings", `
with fresh as (`+freshnessRows+`)
select x.f, concat(
         case when not `+rulesGive("x.f")+` then '`+rulingRefused+`' end,
         case when not (`+notHeld("x.f")+`) then '`+rulingHeld+`' end,
         case when not (`+factsOpen("x.f")+`) then '`+rulingClosed+`' end,
         case when exists (select from contract_source_rules k where x.f ~ k.pattern) then '`+rulingMatched+`' end)
from (select distinct s.source_ref::text f from contract_sources s
      where s.source_ref is not null and coalesce(s.licence_code, '') !~* '^pending') x
union all
select '', `+referenceProbe)

// keptRulings are the rulings one read decided, as rulingsSetting carries
// them, and the probe (referenceProbe) of the rows it decided them from.
type keptRulings struct {
	probe   string
	setting string
	// of are the rulings themselves, by family.
	of map[string]string
}

// WithFamilyRulings keeps what the source rules say of each family for the
// reads (db.kept_family_rulings), one kept read an audience, read again every
// db.kept_refresh_at and at once when the rows they were decided from moved.
// A no-op without WithKeeper; call it before WithKeptRoom.
func (s *Store) WithFamilyRulings(on bool) *Store {
	if s.landKept == nil || !on {
		return s
	}
	s.rulingsKept = newKept[keptValue[keptRulings]]("family_rulings", s.nowKept.set, s.nowFn, s.log)
	return s
}

// rulings is rulingsSetting's value for a read of ctx: the kept rulings of
// its audience while the rows they were decided from are the ones the newest
// versions read found, by their probe, and that read began at most
// db.rulings_stale_for ago. The probe moves with every row and view the
// rules are read from (registerProbe), and is noted before anything else of
// the versions read can fail, so a rule that changed is asked of the database
// from the next versions read on (cache.versions_ttl), and while those reads
// fail after db.rulings_stale_for at the latest. An answer is tagged with
// versions no newer than that probe. Without such rulings nothing is decided
// here and the keeper decides them at once; no read waits for it.
func (s *Store) rulings(ctx context.Context) string {
	if held, _, ok := s.decided(ctx); ok {
		return held.setting
	}
	return noRulings
}

// decided are the rulings of ctx's audience, ok while they are those of the
// rows the newest versions read found, and the probe of these rows, empty when
// it is not known (references.confirmed).
func (s *Store) decided(ctx context.Context) (held keptRulings, probe string, ok bool) {
	probe = s.refs.confirmed(s.nowFn(), s.refs.rulingsFor)
	if s.rulingsKept == nil || probe == "" {
		return keptRulings{}, probe, false
	}
	aud := access.AudienceOf(ctx)
	got, _, ok := s.rulingsKept.lookup(string(aud), func(ctx context.Context) (keptValue[keptRulings], error) {
		return s.readRulings(access.WithAudience(ctx, aud))
	}, false)
	if ok && got.v.probe != probe {
		s.rulingsKept.soon(string(aud))
		ok = false
	}
	return got.v, probe, ok
}

// ruledAs tells apart what the source rules say of the families for ctx's
// audience: the same as long as rows of theirs may be answered as before.
// It is made of their rulings. The probe of the rows these are decided from
// moves whenever the row of any source is written, to the same values too,
// which its loader does at every start. It stands in only while a family is
// not decided. Empty when neither is known.
func (s *Store) ruledAs(ctx context.Context, families []string) string {
	held, probe, ok := s.decided(ctx)
	if !ok {
		return probe
	}
	var b strings.Builder
	for _, f := range slices.Sorted(slices.Values(families)) {
		ruling, decided := held.of[f]
		if !decided {
			return probe
		}
		b.WriteString("\n" + f + "=" + ruling)
	}
	return "ruled" + b.String()
}

// versionsFor are the versions of the sources the answer of ctx is tagged
// with, else the last the service read; false before its first.
func (s *Store) versionsFor(ctx context.Context) (provenance.Versions, bool) {
	if vs, ok := provenance.VersionsIn(ctx); ok {
		return vs, true
	}
	return s.freshHeld.lastRead()
}

// readRulings decides every family for the audience of ctx, and reads the
// probe of the rows it decides them from in the same snapshot.
func (s *Store) readRulings(ctx context.Context) (keptValue[keptRulings], error) {
	out := keptValue[keptRulings]{at: s.nowFn()}
	of, err := ReadValue(ctx, s, func(ctx context.Context, tx pgx.Tx) (map[string]string, error) {
		of := map[string]string{}
		var family, ruling string
		rows, _ := run(ctx, tx, familyRulingsRead)
		_, err := pgx.ForEachRow(rows, []any{&family, &ruling}, func() error {
			switch {
			case family == "":
				out.v.probe = ruling
			// A name the setting cannot carry stays undecided.
			case sourceWord.MatchString(family):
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
	out.v.setting, out.v.of = string(setting), of
	return out, err
}

// lastRead is the newest versions read, however old, and whether there was
// one; without the fingerprints, which are read after the families'.
func (h *freshHeld) lastRead() (provenance.Versions, bool) {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.last, !h.lastAt.IsZero()
}
