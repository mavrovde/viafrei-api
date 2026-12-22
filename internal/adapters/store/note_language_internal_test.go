package store

import (
	"strings"
	"testing"
)

// TestAPurposeNoteIsReadFromTheGermanRow (api#111 K5, B5; data steward
// 2026-12-22): a purpose note is the provider's own German clause, so every
// provenance read takes it from the register's German row whatever language
// the answer is in, and a condition note from the row of that language.
// The read over a register whose two purpose rows differ is
// TestAPurposeNoteIsReadFromTheGermanRow, over the database.
func TestEveryProvenanceStatementReadsAPurposeNoteFromTheGermanRow(t *testing.T) {
	const asked, german = "::text) and n.note_kind <> 'purpose' or ", "n.lang = 'de' and n.note_kind = 'purpose')"
	for _, s := range []stmt{provenanceRead, provenanceAllRead, provenanceStaticRead} {
		if a, g, l := strings.Count(s.SQL, asked+german), strings.Count(s.SQL, german), strings.Count(s.SQL, "n.lang = (select $"); a != 2 || g != 2 || l != 2 {
			t.Errorf("%s reads its notes' kinds and texts by the rule %d times (German row %d, asked language %d), want 2 each", s.Name, a, g, l)
		}
	}
}
