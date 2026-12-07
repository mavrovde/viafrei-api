package store

import (
	"strings"
	"testing"

	"github.com/mavrovde/viafrei-api/internal/testkit/req"
)

// The all-families provenance read is the families' read without its
// filter: the same text otherwise, with the notes' language as its one
// parameter (the parity set compares their rows).
func TestTheAllFamiliesProvenanceReadIsTheFamiliesReadUnfiltered(t *testing.T) {
	req.Covers(t, "FR-PLACE-009")
	all, one := provenanceAllRead.SQL, provenanceRead.SQL
	if strings.Contains(all, "source_ref = any(") || strings.Contains(all, "$2") || len(provenanceAllRead.Types) != 1 {
		t.Fatalf("the all-families read keeps a filter or a second parameter:\n%s", all)
	}
	filter := "s.source_ref = any((select $1::text[])::text[]) and "
	if strings.Replace(strings.ReplaceAll(one, "$2::text", "$1::text"), filter, "", 1) != all {
		t.Fatalf("the reads differ beyond the filter:\n%s\n---\n%s", one, all)
	}
}
