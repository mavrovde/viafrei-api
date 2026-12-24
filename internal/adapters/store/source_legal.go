package store

import (
	"context"

	"github.com/jackc/pgx/v5"

	"github.com/mavrovde/viafrei-api/internal/domain/provenance"
)

// sourceLegalRead is what the database holds of the terms of the families $1
// beside their credit (provenance.Legal): the names the source's own facts
// give, else none (the register row holds no clean name); the licence text's
// link and what it leads to, by the licence of the register row, else of the
// facts; and the notes to be shown word for word, in every language.
var sourceLegalRead = named("api_source_legal", `
select s.source_ref, `+factTextOf("name")+`, `+factTextOf("publisher")+`,
       case when t.url_kind = 'licence_text' then t.url end, t.url_kind,
       coalesce(nullif(g.changes_statement, ''), nullif(`+factTextOf("licence,changes")+`, '')),
       coalesce(g.no_redistribution, false) or `+factIs("licence,no_redistribution", "true")+`, g.verified_on::timestamptz,
       coalesce((select jsonb_agg(jsonb_build_object('Kind', n.note_kind, 'Lang', n.lang, 'Body', n.body) order by n.note_kind, n.lang)
                   from source_register_notes n where n.source_id = s.register_id and n.note_kind in ('condition', 'purpose')), '[]')
from contract_sources s
left join source_register g on g.source_id = s.register_id
left join public.source_facts x on x.source_id = s.source_ref
left join licence_texts t on t.licence_label = coalesce(s.licence_code, g.licence_label, `+factTextOf("licence,label")+`)
where s.source_ref = any((select $1::text[])::text[])
order by s.source_ref`, "text[]")

// SourceLegal reads the terms the database holds of families.
func (s *Store) SourceLegal(ctx context.Context, families []string) ([]provenance.Legal, error) {
	return ReadValue(onRare(ctx), s, func(ctx context.Context, tx pgx.Tx) ([]provenance.Legal, error) {
		rows, _ := run(ctx, tx, sourceLegalRead, families) // a failed query surfaces through CollectRows
		return pgx.CollectRows(rows, func(r pgx.CollectableRow) (provenance.Legal, error) {
			var v provenance.Legal
			err := r.Scan(&v.Family, &v.SourceName, &v.PublisherName, &v.TextURL, &v.URLKind, &v.ChangesNote, &v.NoRedistribution, &v.CheckedOn, &v.Notes)
			return v, err
		})
	})
}
