package store

import (
	"context"

	"github.com/jackc/pgx/v5"

	"github.com/mavrovde/viafrei-api/internal/domain/translation"
)

// translationRead is one answer's read of the translation cache, in one
// statement: the cached translations of the sentences $3 in the language
// $1 under the model $2 (by the cache's primary key), and which of the
// families $4 may be translated at all: a family the register publishes
// under a licence that permits an adaptation ($6, or $7 where its
// attribution already notes the change, $8), none of $5 (a source whose
// conditions forbid any change to its text).
var translationRead = named("api_translation_read", `
select 'family'::text kind, s.source_ref name, null::text body
  from contract_sources s
 where s.source_ref = any((select $4::text[])::text[]) and not s.source_ref = any((select $5::text[])::text[])
   and (s.licence_code = any((select $6::text[])::text[]) or (s.licence_code = $7::text and strpos(s.attribution_text, $8::text) > 0))
union all
select 'key', c.key, c.text
  from translation_cache c
 where c.lang = $1::text and c.model = $2::text and c.key = any((select $3::text[])::text[])`,
	"text", "text", "text[]", "text[]", "text[]", "text[]", "text", "text")

// Translations reads the cached translations of keys in lang under model,
// and the families of families whose messages may be translated, none of
// untranslated among them.
func (s *Store) Translations(ctx context.Context, lang, model string, keys, families, untranslated []string) (map[string]string, []string, error) {
	type out struct {
		cached   map[string]string
		families []string
	}
	got, err := ReadValue(ctx, s, func(ctx context.Context, tx pgx.Tx) (out, error) {
		rows, _ := run(ctx, tx, translationRead, lang, model, keys, families, untranslated,
			translation.AdaptationLicences, translation.NotedLicence, translation.ChangeNote)
		o := out{cached: map[string]string{}}
		var kind, name string
		var body *string
		_, err := pgx.ForEachRow(rows, []any{&kind, &name, &body}, func() error {
			if kind == "family" {
				o.families = append(o.families, name)
			} else {
				o.cached[name] = *body
			}
			return nil
		})
		return o, err
	})
	return got.cached, got.families, err
}
