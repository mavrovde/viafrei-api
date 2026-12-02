package features

import (
	"context"
	"slices"
	"time"
	_ "time/tzdata" // the Berlin day never depends on the host

	"github.com/mavrovde/viafrei-api/internal/domain/access"
	"github.com/mavrovde/viafrei-api/internal/domain/provenance"
	"github.com/mavrovde/viafrei-api/internal/domain/roads"
)

// Speed is the speed-check port.
type Speed interface {
	// SpeedCameras returns the official locations and OpenStreetMap's of the
	// given families in q's circle, each block at most q.Limit long with
	// its count before the limit.
	SpeedCameras(ctx context.Context, q roads.SpeedQuery, families []string) (roads.SpeedCameras, error)
	// SpeedAlong returns the same blocks along the motorway q names, with
	// the road's junctions when a location is read.
	SpeedAlong(ctx context.Context, q roads.SpeedAlongQuery, families []string) (roads.SpeedAlong, error)
}

// SpeedAnswer is the answer to a speed-check question.
type SpeedAnswer struct {
	roads.SpeedCameras
	Meta Answer[struct{}]
	// Notice is the § 23 Abs. 1c StVO notice every answer carries as a
	// condition, listed or not, in the answers' language.
	Notice string
}

var berlin, _ = time.LoadLocation("Europe/Berlin")

// berlinDay is the Europe/Berlin day of t, at midnight UTC.
func berlinDay(t time.Time) time.Time {
	n := t.In(berlin)
	return time.Date(n.Year(), n.Month(), n.Day(), 0, 0, 0, 0, time.UTC)
}

// SpeedCameras answers "where are speed cameras around here" for key as the
// platform's speed-camera search answers it, on the Europe/Berlin day of
// the answer's instant.
func (s *Service) SpeedCameras(ctx context.Context, key access.Record, q roads.SpeedQuery) (SpeedAnswer, error) {
	q.Today = berlinDay(s.now())
	v, meta, err := listed(ctx, s, key, "roads", provenance.DatasetSpeedCameras, func(permitted []string) (roads.SpeedCameras, []string, error) {
		v, err := s.repos.Speed.SpeedCameras(ctx, q, permitted)
		var contributed []string
		for _, c := range append(v.Official, v.OSM...) {
			contributed = append(contributed, c.Family)
		}
		return v, contributed, err
	})
	if err != nil {
		return SpeedAnswer{}, err
	}
	if len(v.Official)+len(v.OSM) == 0 {
		// The platform's speed-camera search credits the registers whose
		// rows it lists: an answer listing none credits none.
		meta.Families = nil
	}
	return SpeedAnswer{SpeedCameras: v, Meta: meta, Notice: roads.SpeedNotice(s.lang(ctx))}, nil
}

// SpeedAlongAnswer is the speed-check list of a motorway: both blocks, each
// location with the junction it is placed at.
type SpeedAlongAnswer struct {
	Road          string
	Official      []roads.PlacedCamera
	OfficialTotal int
	OSM           []roads.PlacedCamera
	OSMTotal      int
	Meta          Answer[struct{}]
	// Notice is the § 23 Abs. 1c StVO notice, as SpeedAnswer's.
	Notice string
}

// SpeedAlong answers "where are speed cameras along this motorway" for key
// as the platform's motorway page lists them: the speed-camera search's
// blocks and rules with the circle replaced by the motorway's corridor
// (roads.SpeedCorridorM of its line), each location placed at its nearest
// junction within roads.JunctionReachM. The location-code points are a
// filter: their register is credited only when a location is placed at a
// junction, and a key that may not read it reads no junction. A road the
// register does not hold is roads.ErrUnknownRoad.
func (s *Service) SpeedAlong(ctx context.Context, key access.Record, q roads.SpeedAlongQuery) (SpeedAlongAnswer, error) {
	r, err := s.repos.Roads.Road(ctx, q.Road)
	if err != nil {
		return SpeedAlongAnswer{}, err
	}
	_, gate, err := s.gate(ctx, key)
	if err != nil {
		return SpeedAlongAnswer{}, err
	}
	q.Road, q.Today = r.Ref, berlinDay(s.now())
	out := SpeedAlongAnswer{Road: r.Ref, Notice: roads.SpeedNotice(s.lang(ctx))}
	_, meta, err := listed(ctx, s, key, "roads", provenance.DatasetSpeedCameras, func(permitted []string) (struct{}, []string, error) {
		v, err := s.repos.Speed.SpeedAlong(ctx, q, permitted)
		if err != nil {
			return struct{}{}, nil, err
		}
		if !gate.Permits(CorridorFamily) {
			v.Exits = nil
		}
		out.Official, out.OSM = roads.PlaceCameras(v.Official, v.Exits), roads.PlaceCameras(v.OSM, v.Exits)
		out.OfficialTotal, out.OSMTotal = v.OfficialTotal, v.OSMTotal
		var contributed []string
		placed := false
		for _, c := range append(slices.Clone(out.Official), out.OSM...) {
			contributed = append(contributed, c.Family)
			placed = placed || c.Junction != nil
		}
		if placed {
			contributed = append(contributed, CorridorFamily)
		}
		return struct{}{}, contributed, nil
	})
	if err != nil {
		return SpeedAlongAnswer{}, err
	}
	if len(out.Official)+len(out.OSM) == 0 {
		// As the speed-camera search: an answer listing none credits none.
		meta.Families = nil
	}
	out.Meta = meta
	return out, nil
}
