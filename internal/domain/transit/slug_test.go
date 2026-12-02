package transit_test

import (
	"strings"
	"testing"

	"github.com/mavrovde/viafrei-api/internal/domain/transit"
)

// TestIsStationSlugTellsASlugFromAnID: a slug is lower-case words with a
// letter; a register or EVA number, a stop place id, a reserved word, a
// capital or an over-long text is none.
func TestIsStationSlugTellsASlugFromAnID(t *testing.T) {
	for id, want := range map[string]bool{
		"koeln-hbf": true, "berlin-friedrichstrasse": true, "a": true, "s1-ost": true,
		"8002549": false, "1:de:05315:11201": false, "index": false, "list": false, "top": false,
		"Koeln-hbf": false, "koeln--hbf": false, "-koeln": false, "koeln-": false, "": false,
		strings.Repeat("a", transit.StationSlugMax): true, strings.Repeat("a", transit.StationSlugMax+1): false,
	} {
		if got := transit.IsStationSlug(id); got != want {
			t.Errorf("IsStationSlug(%q) = %v, want %v", id, got, want)
		}
	}
}
