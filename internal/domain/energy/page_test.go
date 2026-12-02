package energy_test

import (
	"strings"
	"testing"

	"github.com/mavrovde/viafrei-api/internal/domain/energy"
)

// TestPageKeyOfSlugIsAPageSlugsKey: a page slug ending in ten letters has
// them as its key, one ending otherwise none; a text that is no page slug
// (an internal id, too long, a capital) has none even when it ends in ten
// letters.
func TestPageKeyOfSlugIsAPageSlugsKey(t *testing.T) {
	for slug, want := range map[string]string{
		"ladepark-mitte-abcdefghij": "abcdefghij",
		"abcdefghij":                "abcdefghij",
		"ladepark-mitte":            "",
		"ladepark-12345-abcdefghij": "",
		strings.Repeat("a", energy.SlugMax-10) + "-abcdefghij": "",
		"Ladepark-abcdefghij": "",
	} {
		if got := energy.PageKeyOfSlug(slug); got != want {
			t.Errorf("PageKeyOfSlug(%q) = %q, want %q", slug, got, want)
		}
	}
}
