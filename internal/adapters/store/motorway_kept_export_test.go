package store

import "time"

// KeepMotorwaysAt turns on the keepers, the motorway keeper with its
// defaults' cadence and reading at at, for the integration tests: the
// store's own clock stays the real one, which a read's statement timeout
// is measured on.
func (s *Store) KeepMotorwaysAt(at time.Time) *Store {
	s.WithKeeper(time.Minute, 5*time.Minute, time.Hour, 8*time.Second, 2).WithMotorwayKeeper(5*time.Minute, 10*time.Minute)
	s.motorwayKept.now = func() time.Time { return at }
	return s
}
