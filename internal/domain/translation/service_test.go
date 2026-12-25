package translation_test

import (
	"testing"

	"github.com/mavrovde/viafrei-api/internal/domain/translation"
)

// TestAMessageIsTheKindItIsPlannedAs: the service plans a text by its kind, so
// a message that is two things goes by the one read first here.
func TestAMessageIsTheKindItIsPlannedAs(t *testing.T) {
	for _, c := range []struct {
		m    translation.Message
		want translation.Kind
	}{
		{translation.Message{}, translation.KindMessage},
		{translation.Message{Beside: true}, translation.KindBeside},
		{translation.Message{Beside: true, Streets: true}, translation.KindWords},
		{translation.Message{Streets: true, Plain: true}, translation.KindAlert},
		{translation.Message{Plain: true, Hours: true}, translation.KindHours},
		{translation.Message{Hours: true, Place: true}, translation.KindPlace},
	} {
		if got := translation.KindOf(c.m); got != c.want {
			t.Errorf("%+v is %q, not %q", c.m, got, c.want)
		}
	}
}
