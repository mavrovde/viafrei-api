package httpapi

import (
	"slices"
	"testing"

	"github.com/mavrovde/viafrei-api/internal/domain/translation"
)

// A translation is on the wire with its text only when done; none is absent.
func TestAMessageTranslationCarriesItsTextOnlyWhenDone(t *testing.T) {
	if messageTranslation(nil) != nil {
		t.Error("no translation is absent")
	}
	done := messageTranslation(&translation.Result{State: translation.Done, Lang: "fr", Text: "Bouchon.", Machine: true})
	if done.State != "done" || done.Language != "fr" || done.Text == nil || *done.Text != "Bouchon." || !done.Machine {
		t.Errorf("done %+v", done)
	}
	if done.Terms == nil || len(done.Terms) != 0 || done.LeftOut {
		t.Errorf("done without terms %+v", done)
	}
	// Pending, the glossary's terms in the language at once and the
	// publisher's other words left out (#105 B2).
	pending := messageTranslation(&translation.Result{State: translation.Pending, Lang: "fr", Terms: []string{"bouchon"}, LeftOut: true})
	if pending.State != "pending" || pending.Text != nil || pending.Machine || !slices.Equal(pending.Terms, []string{"bouchon"}) || !pending.LeftOut {
		t.Errorf("pending %+v", pending)
	}
}
