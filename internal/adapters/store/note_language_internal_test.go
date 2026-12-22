package store

import (
	"strings"
	"testing"
)

// TestAPurposeNoteIsReadFromTheGermanRow (api#111 K5, B5; data steward
// 2026-12-22): a purpose note is the provider's own German clause, so every
// provenance read takes it from the register's German row whatever language
// the answer is in, and a condition note from the row of that language.
// The read over a register whose two purpose rows differ is the integration
// test of the same name over the database.
func TestAPurposeNoteIsReadFromTheGermanRow(t *testing.T) {
	const rule = "n.lang = case n.note_kind when 'purpose' then 'de' else (select $"
	for _, s := range []stmt{provenanceRead, provenanceAllRead, provenanceStaticRead} {
		if got := strings.Count(s.SQL, rule); got != 2 {
			t.Errorf("%s reads its notes' kinds and texts by the rule %d times, want 2", s.Name, got)
		}
		if strings.Contains(s.SQL, "n.lang = (select") {
			t.Errorf("%s reads a note in the asked language whatever its kind", s.Name)
		}
	}
}
