package store

import (
	"strings"
	"testing"
)

// TestEveryProvenanceStatementTellsItsNotesByTheOneRule (api#111 K5, B5;
// #584): every provenance read chooses the language of its notes by
// notesTold, for their kinds, texts and languages. What the rule tells is
// TestANoteIsToldInALanguageThereIs and TestAPurposeNoteIsReadFromTheGermanRow,
// over the database.
func TestEveryProvenanceStatementTellsItsNotesByTheOneRule(t *testing.T) {
	for lang, statements := range map[string][]stmt{"$1::text": {provenanceAllRead, provenanceStaticRead}, "$2::text": {provenanceRead}} {
		rule := notesTold(notesRows("s.register_id", "s.fact_notes"), lang)
		for _, s := range statements {
			if n, all := strings.Count(s.SQL, rule), strings.Count(s.SQL, "source_register_notes"); n != 3 || all != 3 {
				t.Errorf("%s reads its notes %d times, %d of them by the rule, want 3 and 3", s.Name, all, n)
			}
		}
	}
}
