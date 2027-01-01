package store

import (
	"errors"
	"testing"
	"time"

	"github.com/mavrovde/viafrei-api/internal/domain/geo"
	"github.com/mavrovde/viafrei-api/internal/domain/roads"
)

// Who waits for the municipality another request reads does so within its own
// time.
func TestAWaitForAMunicipalityEndsWithItsRequest(t *testing.T) {
	now := time.Now()
	s, _ := placeStore(&now, 10, 1<<20)
	s.WithPointReads(10, time.Hour)
	s.request = time.Millisecond
	at, families := []geo.Point{{Lat: 50, Lon: 8}}, []string{"a"}
	ask := placeAsk{name: municipalityNearEach.Name, asked: []any{20.0, families}, families: families, now: now}
	other := askHeldEach[geo.Point, roads.NearMunicipality](placeVersions(nil), s, s.pointsKept, ask, at, nil)[0]
	if _, err := s.MunicipalitiesNear(placeVersions(nil), at, 20, families); !other.lead || !errors.Is(err, ErrDeadlineExhausted) {
		t.Errorf("leads %t, %v", other.lead, err)
	}
	if s := (&Store{nowFn: time.Now}).WithPointReads(10, time.Hour); s.pointsKept != nil {
		t.Error("held without keepers")
	}
}
