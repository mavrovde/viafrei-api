package roads

import (
	"slices"

	"github.com/mavrovde/viafrei-api/internal/domain/answers"
)

// PermitFamiliesOf are the permit families among fams, in fams' order,
// each once.
func PermitFamiliesOf(fams []string) []string {
	out := []string{}
	for _, f := range fams {
		if answers.Of(f).Permit && !slices.Contains(out, f) {
			out = append(out, f)
		}
	}
	return out
}
