package features

import (
	"context"
	"slices"

	"github.com/mavrovde/viafrei-api/internal/domain/access"
	"github.com/mavrovde/viafrei-api/internal/domain/roads"
)

// RoadContext is the port to what a road authority publishes around a
// position beside its messages.
type RoadContext interface {
	// RoadContext returns the context entries and the traffic cameras q
	// asks for, of the given families.
	RoadContext(ctx context.Context, q roads.ContextQuery, families []string) (roads.ContextNear, error)
}

// RoadContextAnswer is the road context around a position with its
// provenance.
type RoadContextAnswer struct {
	Groups       []roads.ContextGroup
	Cameras      []roads.TrafficCamera
	CamerasTotal int
	Meta         Answer[struct{}]
}

// roadContextFamilies are the families that can answer for the road context:
// the roads families, and the parking ones, whose loading bays it names.
func roadContextFamilies(reg []access.Terms) []string {
	return slices.Sorted(slices.Values(append(access.Answering(reg, "roads"), access.Answering(reg, "parking")...)))
}

// RoadContext answers what stands around a position beside the traffic:
// each kind's nearest entries with its count, and the public traffic
// cameras. The families of the entries it lists are credited; an answer
// that lists none credits none.
func (s *Service) RoadContext(ctx context.Context, key access.Record, q roads.ContextQuery) (RoadContextAnswer, error) {
	q.Now = s.now()
	v, meta, err := listedFrom(ctx, s, key, roadContextFamilies, "", true, func(permitted []string) (roads.ContextNear, []string, error) {
		v, err := s.repos.RoadContext.RoadContext(ctx, q, permitted)
		var fams []string
		for _, r := range v.Rows {
			fams = append(fams, r.Family)
		}
		for _, c := range v.Cameras {
			fams = append(fams, c.Family)
		}
		slices.Sort(fams)
		return v, slices.Compact(fams), err
	})
	return RoadContextAnswer{Groups: roads.ContextGroups(v.Rows), Cameras: v.Cameras, CamerasTotal: v.CamerasTotal, Meta: meta}, err
}
