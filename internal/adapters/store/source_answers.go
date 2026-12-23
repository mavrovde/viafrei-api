package store

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"maps"
	"slices"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"github.com/mavrovde/viafrei-api/internal/domain/access"
	"github.com/mavrovde/viafrei-api/internal/domain/answers"
)

// answersRead is how every source's rows are answered (answers.Registered):
// by the answers object its own facts register, else by its register row's,
// written from configuration for a source that registers none, else by the
// defaults. Whether its text may be translated is taken from the same place.
// None of it is a term: the licence gate reads neither. The last two are
// whether the source is an older one, answered by its register row alone, and
// whether its rows must carry their own credit: share-alike, or restricted by
// their origin. The last column are the kinds of places its facts name.
var answersRead = named("api_source_answers", `
select s.source_ref, case when own.has then `+factOf("x", "answers")+` else g.answers end,
       coalesce(case when own.has or g.source_id is null then `+factOf("x", "licence,may_translate")+` = 'true' else g.may_translate end, false),
       coalesce(`+factTextOf("publisher")+`, ''), x.source_id is null and g.source_id is not null,
       `+shareAlike("s", "g")+` or `+factShareAlike+`
         or coalesce((select k.origin_restriction is not null from contract_source_rules k where s.source_ref ~ k.pattern order by k.priority limit 1), false),
       `+factOf("x", "kinds")+`
from contract_sources s
left join source_register g on g.source_id = s.register_id
left join public.source_facts x on x.source_id = s.source_ref
cross join lateral (select coalesce(`+factOf("x", "answers")+` is not null, false) has) own
order by s.source_ref`)

// AnswersRelease is the release of viafrei-database whose schema keeps the
// answers of the sources that register none; on an older one the register
// cannot be read (ErrAnswersMissing), so the service is never ready.
const AnswersRelease = "0.36.0"

// ErrAnswersMissing is a database older than AnswersRelease.
var ErrAnswersMissing = errors.New("store: this release needs viafrei-database " + AnswersRelease + ", which keeps how the sources are answered")

// WithAnswers makes every read of the register hand how the sources are
// answered to use (answers.Use in the service). A read that fails hands
// nothing over, so the last one stays in use.
func (s *Store) WithAnswers(use func(*answers.Set)) *Store {
	s.useAnswers = use
	return s
}

// readAnswers reads how the sources are answered, with the kinds of rows
// each published one has (terms), and hands it over. What a source states
// and is not of its form is logged when say, which the caller sets once for
// each version of the register.
func (s *Store) readAnswers(ctx context.Context, tx pgx.Tx, terms []access.Terms, say bool) error {
	of := make(map[string]access.Terms, len(terms))
	for _, t := range terms {
		of[t.Family] = t
	}
	rows, _ := run(ctx, tx, answersRead) // a failed query surfaces through CollectRows
	read, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (answers.Registered, error) {
		var v answers.Registered
		var ownCredit bool
		err := r.Scan(&v.Source, &v.Answers, &v.MayTranslate, &v.Publisher, &v.Older, &ownCredit, &v.Kinds)
		t, published := of[v.Source]
		v.Rows, v.MayBeNamed = t.Rows, published && !ownCredit && t.Open()
		return v, err
	})
	if err != nil {
		return answersMissing(err)
	}
	set, wrong := answers.NewSet(read)
	lacking := set.Lacking(s.answersMin)
	lost := len(lacking) > 0
	if lost {
		// Values are written all at once and never all taken away: this is a
		// loss, not a statement. The last ones known stay, on the
		// restricting side; at a start none is known, and every source that
		// states none is restricted in each fact that can be.
		set, wrong = answers.NewSet(answers.Restricted(read, s.answersUse.Load()))
	}
	if was := s.answersLost.Swap(lost); lost && (say || !was) {
		s.log.Error("store: how the sources are answered is lost from the database; the last known values are kept and nothing of them is translated, a source without one is answered on the restricting side: write the values again",
			slog.Any("lacking", lacking))
	}
	if say {
		for _, source := range slices.Sorted(maps.Keys(wrong)) {
			s.log.Warn("store: a source registers answers facts that are not of their form; their defaults are used",
				slog.String("family", source), slog.Any("facts", wrong[source]))
		}
	}
	s.answersUse.Store(set)
	if s.useAnswers != nil {
		s.useAnswers(set)
	}
	return nil
}

// AnswersStated reports whether the last read of the register found the
// sources' answers in the database (answers.Set.Lacking), not lost.
func (s *Store) AnswersStated() bool { return s.regRead.Load() && !s.answersLost.Load() }

// answersMissing is err, as ErrAnswersMissing when it is of a column the
// database does not have.
func answersMissing(err error) error {
	if pgErr, ok := errors.AsType[*pgconn.PgError](err); ok && pgErr.Code == "42703" { // undefined_column
		return fmt.Errorf("%w: %w", ErrAnswersMissing, err)
	}
	return err
}
