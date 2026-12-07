package roads

import "slices"

// PermitFamilies are the city and Land roadworks families whose rows are
// permits, not observed works: their publisher calls its register one of
// works it has permitted (genehmigte Arbeiten), so a listed site may not be
// under way. The rule is the platform's open-data roadworks registry's (its
// permits flag; today Cologne's portal alone). The read contract holds no
// column for it, so it is kept here from that registry, as
// parking.UnknownStaleS keeps the stale age the platform's parking registry
// gives MobiData BW's ParkAPI families; a change of either rule in the
// registry is carried here by hand.
var PermitFamilies = []string{"koeln_baustellen"}

// PermitFamiliesOf are the permit families among fams, in fams' order,
// each once.
func PermitFamiliesOf(fams []string) []string {
	out := []string{}
	for _, f := range fams {
		if slices.Contains(PermitFamilies, f) && !slices.Contains(out, f) {
			out = append(out, f)
		}
	}
	return out
}
