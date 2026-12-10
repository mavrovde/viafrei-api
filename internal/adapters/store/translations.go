package store

import (
	"context"

	"github.com/jackc/pgx/v5"
)

// translationRead is one answer's read of the translation cache: the cached
// translations of the sentences $3 in the language $1 under the model $2,
// by the cache's primary key, as the platform's place render reads them.
var translationRead = named("api_translation_read", `
select c.key, c.text
  from translation_cache c
 where c.lang = $1::text and c.model = $2::text and c.key = any((select $3::text[])::text[])`,
	"text", "text", "text[]")

// Translations reads the cached translations of keys in lang under model.
func (s *Store) Translations(ctx context.Context, lang, model string, keys []string) (map[string]string, error) {
	return ReadValue(ctx, s, func(ctx context.Context, tx pgx.Tx) (map[string]string, error) {
		rows, _ := run(ctx, tx, translationRead, lang, model, keys)
		out := map[string]string{}
		var key, text string
		_, err := pgx.ForEachRow(rows, []any{&key, &text}, func() error {
			out[key] = text
			return nil
		})
		return out, err
	})
}
