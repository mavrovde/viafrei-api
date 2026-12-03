package transit

import "time"

// Affected is a station and what affects it now (the site's station board):
// its departures of the next hour cancelled and late, the service alerts in
// force that name it, and its lifts and escalators out of service.
type Affected struct {
	Station   Station
	Cancelled int
	Late      int
	Alerts    int
	LiftsOut  int
	// Slug and DisplayName are the station's page slug and its name in DB's
	// register (the name travellers know), nil when the register holds no
	// station of it.
	Slug, DisplayName *string
	// Families are the families of the figures counted, the station's own
	// first.
	Families []string
}

// AffectedBoard is the station board: the affected stations, and the
// realtime families its departure counts read (every family a call of the
// hour came from, a listed station affected by it or not), which the board
// credits and whose stand is the board's.
type AffectedBoard struct {
	Stations []Affected
	Realtime []string
	// ReadAt is the instant a kept read (#365) counted the board at; zero
	// when it was counted at the instant asked.
	ReadAt time.Time
}
