package parking

import "github.com/mavrovde/viafrei-api/internal/domain/geo"

// ChargingRow is the charging site nearest the site numbered Site (from 1,
// in the order the sites were asked), within the radius asked: its name
// and operator as published, its family, its point, its distance and the highest
// power of its charge points (nil when none states one).
type ChargingRow struct {
	Site       int
	Name       *string
	Operator   *string
	Family     string
	At         geo.Point
	Metres     int
	MaxPowerKw *float64
}

// NearestCharging is the charging site nearest a listed site.
type NearestCharging struct {
	Name       *string
	Operator   *string
	Family     string
	At         geo.Point
	Metres     int
	MaxPowerKw *float64
}

// ChargingOf is the nearest charging site of each of n sites from rows
// (one row a site at most): nil for a site none was read for.
func ChargingOf(rows []ChargingRow, n int) []*NearestCharging {
	out := make([]*NearestCharging, n)
	for _, r := range rows {
		if r.Site < 1 || r.Site > n {
			continue
		}
		out[r.Site-1] = &NearestCharging{Name: r.Name, Operator: r.Operator, Family: r.Family, At: r.At, Metres: r.Metres, MaxPowerKw: r.MaxPowerKw}
	}
	return out
}
