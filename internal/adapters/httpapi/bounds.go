package httpapi

import "github.com/mavrovde/viafrei-api/internal/runtime/config"

// RoadSituationsLimit is the limit a listRoadSituations request reads
// under the settings r: asked, or roads.situations_default when not asked
// (0); false when it is above roads.situations_max.
func RoadSituationsLimit(r config.Roads, asked int) (int, bool) {
	if asked == 0 {
		asked = r.SituationsDefault
	}
	return asked, asked <= r.SituationsMax
}

// AroundRadius is the radius a getMotorwayAround request reads under the
// settings r: asked, or roads.around_radius_default_m when not asked (0);
// false when it is outside roads.around_radius_min_m and
// roads.around_radius_max_m.
func AroundRadius(r config.Roads, asked int) (int, bool) {
	if asked == 0 {
		asked = r.AroundRadiusDefaultM
	}
	return asked, asked >= r.AroundRadiusMinM && asked <= r.AroundRadiusMaxM
}
