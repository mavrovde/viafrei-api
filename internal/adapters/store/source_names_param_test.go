package store

import (
	"testing"

	"github.com/mavrovde/viafrei-api/internal/domain/answers"
	"github.com/mavrovde/viafrei-api/internal/testkit/answerseed"
)

// TestTheNamesAreTheStoresOwnLastSet: the statements are asked with the names
// of the set the store read last, before that with the process's.
func TestTheNamesAreTheStoresOwnLastSet(t *testing.T) {
	answerseed.Use()
	s := &Store{}
	if got := s.sourceNames(); got != answers.Current().Names() || got == "{}" {
		t.Errorf("before a read: %s", got)
	}
	set, _ := answers.NewSet([]answers.Registered{{Source: "a", Answers: []byte(`{"public_name": "b"}`), MayBeNamed: true}})
	s.answersUse.Store(set)
	if got := s.sourceNames(); got != `{"a":"b"}` {
		t.Errorf("after one: %s", got)
	}
}

// TestAskedStreetIsFolded: none asked is none; a text without a letter is no
// street's name rather than every street.
func TestAskedStreetIsFolded(t *testing.T) {
	for in, want := range map[string]string{"": "", "Königstr.": "konigstrasse", "..": "-"} {
		if got := streetAsked(in); got != want {
			t.Errorf("%q: %q, want %q", in, got, want)
		}
	}
}
