package features

import (
	"context"
	"slices"
	"time"

	"github.com/mavrovde/viafrei-api/internal/domain/access"
	"github.com/mavrovde/viafrei-api/internal/domain/geo"
	"github.com/mavrovde/viafrei-api/internal/domain/roads"
	"github.com/mavrovde/viafrei-api/internal/domain/rules"
)

// CityTraffic is the port to the measured traffic of a city's streets.
type CityTraffic interface {
	// CityStates returns the measured state of each of the given families
	// that measures a street within q's radius and was measured lately,
	// with its counts and its nearest segments that are not flowing.
	CityStates(ctx context.Context, q roads.CityTrafficQuery, families []string) ([]roads.CityState, error)
	// CityCounts returns the sites of the nearest cross-sections with a
	// fresh count or a monthly profile, the profile's value that of the
	// kind of day and the hour.
	CityCounts(ctx context.Context, q roads.CityTrafficQuery, dayKind string, hour int, families []string) (roads.CountsRead, error)
	// CityCountsPast returns the sites' counts of the intervals of length
	// that began at starts (at least one).
	CityCountsPast(ctx context.Context, sites []int64, starts []time.Time, length time.Duration, families []string) ([]roads.CountPast, error)
	// LandsAt reads the Land each point lies in, "" where none is named.
	LandsAt(ctx context.Context, at []geo.Point) ([]string, error)
}

// CityTrafficAnswer is a city traffic answer with its provenance.
type CityTrafficAnswer struct {
	roads.CityTraffic
	Meta Answer[struct{}]
}

// CityTraffic answers how the traffic on the streets around a position is,
// where a city measures it: the published state of its segments, and the
// newest vehicle counts beside the usual ones. The families of the rows it
// states are credited; an answer that states none credits none.
func (s *Service) CityTraffic(ctx context.Context, key access.Record, q roads.CityTrafficQuery) (CityTrafficAnswer, error) {
	q.Now = s.now()
	v, meta, err := listedOwn(ctx, s, key, "roads", func(permitted []string) (roads.CityTraffic, []string, error) {
		var out roads.CityTraffic
		err := SideBySide(ctx, s.log, "city_traffic", s.set.ReadsAtOnce,
			SideRead{Name: "states", Read: func(ctx context.Context) (err error) {
				out.States, err = s.repos.CityTraffic.CityStates(ctx, q, permitted)
				return err
			}},
			SideRead{Name: "counts", Read: func(ctx context.Context) (err error) {
				out.Counts, out.SectionsTotal, err = s.cityCounts(ctx, q, permitted)
				return err
			}})
		var fams []string
		for _, st := range out.States {
			fams = append(fams, st.Family)
		}
		for _, c := range out.Counts {
			fams = append(fams, c.Families...)
		}
		slices.Sort(fams)
		out.ChangesAt = out.NextChange(q.Now, q.Set)
		return out, slices.Compact(fams), err
	})
	return CityTrafficAnswer{CityTraffic: v, Meta: meta}, err
}

// cityCounts reads the cross-sections around the position and, for those
// counted now, the same interval's counts on the earlier days of the same
// kind.
func (s *Service) cityCounts(ctx context.Context, q roads.CityTrafficQuery, permitted []string) ([]roads.CountSection, int, error) {
	lands, err := s.repos.CityTraffic.LandsAt(ctx, []geo.Point{q.At})
	if err != nil {
		return nil, 0, err
	}
	kindOf := func(at time.Time) string { return rules.DayKindOf(at, lands[0]) }
	read, err := s.repos.CityTraffic.CityCounts(ctx, q, kindOf(q.Now), q.Now.In(berlin).Hour(), permitted)
	if err != nil {
		return nil, 0, err
	}
	sections := roads.Sections(read.Sites)
	past, err := s.cityCountsPast(ctx, q, sections, kindOf, permitted)
	if err != nil {
		return nil, 0, err
	}
	out := make([]roads.CountSection, len(sections))
	for i, sites := range sections {
		out[i] = roads.SectionOf(sites, past, q.Now, q.Set, kindOf, rules.HolidaysHeld(lands[0]))
	}
	return out, read.Sections, nil
}

// cityCountsPast reads the earlier counts of every section counted now, one
// read per length of interval; none when no section is.
func (s *Service) cityCountsPast(ctx context.Context, q roads.CityTrafficQuery, sections [][]roads.CountSite, kindOf func(time.Time) string, permitted []string) (map[int64]map[time.Time]roads.CountPast, error) {
	type ask struct {
		sites  []int64
		starts []time.Time
	}
	asks := map[time.Duration]*ask{}
	var lengths []time.Duration
	for _, sites := range sections {
		start := roads.NewestStart(sites)
		if start.IsZero() {
			continue
		}
		for _, site := range sites {
			if site.Count == nil || !site.Count.Start.Equal(start) {
				continue
			}
			length := site.Count.End.Sub(site.Count.Start)
			a := asks[length]
			if a == nil {
				a = &ask{}
				asks[length] = a
				lengths = append(lengths, length)
			}
			a.sites = append(a.sites, site.ID)
			for _, at := range roads.PastStarts(start, q.Set.HistoryDays, kindOf) {
				if !slices.ContainsFunc(a.starts, at.Equal) {
					a.starts = append(a.starts, at)
				}
			}
		}
	}
	out := map[int64]map[time.Time]roads.CountPast{}
	for _, length := range lengths {
		a := asks[length]
		if len(a.starts) == 0 {
			continue
		}
		rows, err := s.repos.CityTraffic.CityCountsPast(ctx, a.sites, a.starts, length, permitted)
		if err != nil {
			return nil, err
		}
		for _, r := range rows {
			if out[r.Site] == nil {
				out[r.Site] = map[time.Time]roads.CountPast{}
			}
			out[r.Site][r.Start] = r
		}
	}
	return out, nil
}
