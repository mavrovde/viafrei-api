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
// which the database seeds for the sources that register none, else by the
// defaults. Whether its text may be translated is taken from the same place.
// None of it is a term: the licence gate reads neither.
var answersRead = named("api_source_answers", `
select s.source_ref, case when own.has then `+factOf("x", "answers")+` else g.answers end,
       coalesce(case when own.has or g.source_id is null then `+factOf("x", "licence,may_translate")+` = 'true' else g.may_translate end, false),
       coalesce(`+factTextOf("publisher")+`, '')
from contract_sources s
left join source_register g on g.source_id = s.register_id
left join public.source_facts x on x.source_id = s.source_ref
cross join lateral (select coalesce(`+factOf("x", "answers")+` is not null, false) has) own
order by s.source_ref`)

// AnswersRelease is the release of viafrei-database whose schema keeps the
// answers of the sources that register none; the service does not start
// on an older one (CheckAnswers).
const AnswersRelease = "the release after 0.35.0"

// answersColumns reads nothing: it fails on a database older than
// AnswersRelease.
var answersColumns = named("api_answers_columns", `select g.answers, g.may_translate from source_register g limit 0`)

// ErrAnswersMissing is a database older than AnswersRelease.
var ErrAnswersMissing = errors.New("store: the source register keeps no answers: this release needs viafrei-database " + AnswersRelease)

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
	kinds := make(map[string][]string, len(terms))
	for _, t := range terms {
		kinds[t.Family] = t.Rows
	}
	rows, _ := run(ctx, tx, answersRead) // a failed query surfaces through CollectRows
	read, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (answers.Registered, error) {
		var v answers.Registered
		err := r.Scan(&v.Source, &v.Answers, &v.MayTranslate, &v.Publisher)
		v.Rows = kinds[v.Source]
		return v, err
	})
	if err != nil {
		return answersMissing(err)
	}
	set, wrong := answers.NewSet(read)
	if say {
		for _, source := range slices.Sorted(maps.Keys(wrong)) {
			s.log.Warn("store: a source registers answers facts that are not of their form; their defaults are used",
				slog.String("family", source), slog.Any("facts", wrong[source]))
		}
	}
	if s.useAnswers != nil {
		s.useAnswers(set)
	}
	return nil
}

// CheckAnswers is ErrAnswersMissing on a database older than
// AnswersRelease, the service's check at its start; nil when the database
// cannot be asked, which readiness reports.
func (s *Store) CheckAnswers(ctx context.Context) error {
	_, err := ReadValue(ctx, s, func(ctx context.Context, tx pgx.Tx) (pgconn.CommandTag, error) {
		rows, _ := run(ctx, tx, answersColumns) // a failed query surfaces through Err
		rows.Close()
		return rows.CommandTag(), answersMissing(rows.Err())
	})
	if errors.Is(err, ErrAnswersMissing) {
		return ErrAnswersMissing
	}
	return nil
}

// answersMissing is err, as ErrAnswersMissing when it is of a column the
// database does not have.
func answersMissing(err error) error {
	if pgErr, ok := errors.AsType[*pgconn.PgError](err); ok && pgErr.Code == "42703" { // undefined_column
		return fmt.Errorf("%w: %w", ErrAnswersMissing, err)
	}
	return err
}
