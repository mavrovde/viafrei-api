package weather

import "github.com/mavrovde/viafrei-api/internal/domain/translation"

// DistrictLevelMax is the highest level the live map colours a district
// by: the DWD's extreme warnings (4); a level above it, as the DWD's
// heat or UV levels number theirs, is drawn as 4.
const DistrictLevelMax = 4

// District is a Kreis with a warning of level 1 or above in force, as the
// live map colours it: its official key (AGS, five digits), its highest
// level (at most DistrictLevelMax) and its events, German, in order.
type District struct {
	AGS    string
	Level  int
	Events []string
	// Families are the families whose warnings it holds.
	Families []string
	// EventTranslations are Events in the message language asked, one each in
	// their order, nil where there is none; nil when none is asked.
	EventTranslations []*translation.Result
}

// DistrictLevelOf is level as the live map draws it: at most
// DistrictLevelMax.
func DistrictLevelOf(level int) int {
	return min(level, DistrictLevelMax)
}
