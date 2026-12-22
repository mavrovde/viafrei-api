package roads_test

import (
	"slices"
	"testing"

	"github.com/mavrovde/viafrei-api/internal/domain/roads"
)

// TestNoteLinesAreTheNoteOrOneLine: the publisher's lines, each through the
// entry rule and an emptied one left out, count only when together they are
// the note word for word; else the note is one line (#105 E1).
func TestNoteLinesAreTheNoteOrOneLine(t *testing.T) {
	for _, c := range []struct {
		text string
		want []string
	}{
		{"A3  Köln\nzwischen A und B\n\n gesperrt ", []string{"A3 Köln", "zwischen A und B", "gesperrt"}},
		{"gesperrt", []string{"gesperrt"}},
		// the entry rule writes the note otherwise than its lines
		{"Umleitung:\nL65, Wahrenbrück", []string{"Umleitung: L65, Wahrenbrück"}},
	} {
		note := roads.NoteOf(&c.text)
		if note == nil {
			t.Fatalf("%q: no note", c.text)
		}
		if got := roads.NoteLines(c.text, *note); !slices.Equal(got, c.want) {
			t.Errorf("%q: %q, want %q", c.text, got, c.want)
		}
	}
}
