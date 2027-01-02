package store

import (
	"context"
	"maps"
	"slices"
	"time"
)

// KeepMotorwaysAt turns on the keepers, the motorway keeper with its
// defaults' cadence and reading at at, for the integration tests: the
// store's own clock stays the real one, which a read's statement timeout
// is measured on.
func (s *Store) KeepMotorwaysAt(at time.Time) *Store {
	s.WithKeeper(time.Minute, 5*time.Minute, time.Hour, 8*time.Second, 2).WithMotorwayKeeper(5*time.Minute, 10*time.Minute)
	s.motorwayKept.now = func() time.Time { return at }
	return s
}

// KeepMotorwaysOn is KeepMotorwaysAt with the keeper on the clock now, with wait before a failed
// read is begun again.
func (s *Store) KeepMotorwaysOn(now func() time.Time, wait time.Duration) *Store {
	s.KeepMotorwaysAt(now())
	s.motorwayKept.now = now
	s.motorwayKept.setRetry(wait, time.Hour)
	return s
}

// KeptMotorwayKeys are the motorway keeper's keys.
func (s *Store) KeptMotorwayKeys() []string {
	s.motorwayKept.mu.Lock()
	defer s.motorwayKept.mu.Unlock()
	var out []string
	for k := range s.motorwayKept.entries {
		out = append(out, k)
	}
	return out
}

// RoadsShaped are the motorways the store holds the shape of.
func (s *Store) RoadsShaped(ctx context.Context) []string {
	shapes, err := s.roadShapes(ctx)
	if err != nil {
		panic(err)
	}
	return slices.Sorted(maps.Keys(shapes))
}
