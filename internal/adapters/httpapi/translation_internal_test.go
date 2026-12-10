package httpapi

import (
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
	pending := messageTranslation(&translation.Result{State: translation.Pending, Lang: "fr"})
	if pending.State != "pending" || pending.Text != nil || pending.Machine {
		t.Errorf("pending %+v", pending)
	}
}
