package features

import (
	"context"
	"fmt"
	"maps"
	"slices"
	"time"

	"github.com/mavrovde/viafrei-api/internal/domain/access"
	"github.com/mavrovde/viafrei-api/internal/domain/energy"
	"github.com/mavrovde/viafrei-api/internal/domain/geo"
	"github.com/mavrovde/viafrei-api/internal/domain/placefacts"
	"github.com/mavrovde/viafrei-api/internal/domain/provenance"
	"github.com/mavrovde/viafrei-api/internal/domain/roads"
)

// ChargingPlaces is the port to the place-grouped charging read: the
// charging source register, the platform's site read and run ledger, and the
// address reads of the register's rows.
type ChargingPlaces interface {
	// ChargingRegister reads the charging source register of the families.
	ChargingRegister(ctx context.Context, families []string) (energy.SourceRegister, error)
	// ChargingPlaceRecords reads the site records under the register.
	ChargingPlaceRecords(ctx context.Context, q energy.PlaceRead, reg energy.SourceRegister, now time.Time) ([]energy.PlaceRecord, error)
	// ChargingLiveness reads the run ledger of the register's status sources.
	ChargingLiveness(ctx context.Context, reg energy.SourceRegister, now time.Time) ([]energy.SourceLiveness, error)
	// ChargingAtTownPoint tells which records lie at their town's point.
	ChargingAtTownPoint(ctx context.Context, recs []energy.PlaceRecord) ([]int, error)
	// ChargingAddresses reads the addresses of the records' addresses in
	// one read, the i-th record's at i.
	ChargingAddresses(ctx context.Context, recs []energy.PlaceRecord) ([][]energy.AddressHit, error)
	// ChargingLastBodies reads when each of the sources keys last
	// published a body; a source of none is not in the map.
	ChargingLastBodies(ctx context.Context, keys []string) (map[string]time.Time, error)
	// ChargingRegisterElsewhere reads which register records were filed
	// under an address elsewhere.
	ChargingRegisterElsewhere(ctx context.Context, recs []energy.PlaceRecord, reg energy.SourceRegister, now time.Time) (map[string]energy.Elsewhere, error)
	// ChargingFacts reads what the sites ids (source:site) state of themselves,
	// by id; one that states nothing is not in the map.
	ChargingFacts(ctx context.Context, ids []string) (map[string]placefacts.Facts, error)
	// ChargingCorridor reads the site records along the motorway road
	// within radiusM of a point of its line, at most limit, under the
	// register, with the road's junctions when one is read.
	ChargingCorridor(ctx context.Context, road string, radiusM float64, limit int, reg energy.SourceRegister, now time.Time) ([]energy.PlaceRecord, []roads.Junction, error)
}

// PlaceQuery is a place-grouped charging question.
type PlaceQuery struct {
	At            geo.Point
	RadiusM       int
	Limit         int
	MinKw         float64
	Connector     string
	OnlyAvailable bool
}

// connectorSpellings are the stored spellings of each asked plug
// (CONNECTOR_FEED_VALUES).
var connectorSpellings = energy.PlugSpellings

// PlacesAnswer is a place-grouped charging answer.
type PlacesAnswer struct {
	Answer[energy.Place]
	// Register is the charging source register the answer was read under.
	Register energy.SourceRegister
	// Lang is the language of the answer's labels and plug names.
	Lang string
	// RegisterReleasedOn is the register release of the register rows
	// shown, when one is.
	RegisterReleasedOn *string
}

// ChargingPlaces answers "where can I charge near here" one line a place,
// as the platform's charging search (find_charging_station).
func (s *Service) ChargingPlaces(ctx context.Context, key access.Record, q PlaceQuery) (PlacesAnswer, error) {
	reg, gate, err := s.gate(ctx, key)
	if err != nil {
		return PlacesAnswer{}, err
	}
	permitted, partial, err := gate.Answer(access.Answering(reg, "energy"))
	if err != nil {
		return PlacesAnswer{}, err
	}
	a, err := s.chargingPlaces(ctx, permitted, q)
	if err != nil {
		return PlacesAnswer{}, err
	}
	a.Partial = partial
	contributed := placeFamilies(a.Items)
	if err := gate.Check(contributed); err != nil {
		return PlacesAnswer{}, err
	}
	if a.Families, err = s.creditsOf(ctx, contributed); err != nil {
		return PlacesAnswer{}, err
	}
	var fees []freeText
	for _, p := range a.Items {
		for _, m := range p.Members {
			for _, pt := range m.Record.Points {
				fees = feeTexts(ctx, fees, m.Record.Source, pt.Prices)
			}
		}
	}
	s.translateTexts(ctx, a.Families, fees)
	// A status source whose fresh state a place states answered live:
	// meta.asOf is taken over it, not the register's load (#305).
	a.Families = provenance.MarkLive(a.Families, liveStatusSources(a.Items))
	n, err := s.repos.Charging.ChargingInRadius(ctx, energy.Query{At: q.At, RadiusM: q.RadiusM}, permitted)
	if err != nil {
		return PlacesAnswer{}, err
	}
	a.InRadiusAll = n
	if len(a.Items) == 0 {
		a.InRadius = &n
	}
	return a, nil
}

// endedSources marks, with mark (energy.EndSources or MarkEnded), the sites
// whose source its publisher ended and that still answer in its grace window, as the platform's
// charging card does: their sources' register rows are read, and when one
// ended, the day each last published. Nothing is read without a site or
// without the place-grouped read wired.
func (s *Service) endedSources(ctx context.Context, sites []energy.Site, now time.Time, mark func([]energy.Site, map[string]bool, map[string]time.Time)) error {
	repo := s.repos.ChargingPlaces
	if repo == nil || len(sites) == 0 {
		return nil
	}
	var fams []string
	for _, v := range sites {
		fams = append(fams, v.Family)
	}
	slices.Sort(fams)
	reg, err := repo.ChargingRegister(ctx, slices.Compact(fams))
	if err != nil {
		return err
	}
	ended := reg.Ended(now)
	if len(ended) == 0 {
		return nil
	}
	last, err := repo.ChargingLastBodies(ctx, slices.Sorted(maps.Keys(ended)))
	if err != nil {
		return err
	}
	mark(sites, ended, last)
	return nil
}

// chargingPlaces reads and folds the places of the families.
func (s *Service) chargingPlaces(ctx context.Context, families []string, q PlaceQuery) (PlacesAnswer, error) {
	repo, now, lang := s.repos.ChargingPlaces, s.now(), s.lang(ctx)
	fr, err := repo.ChargingRegister(ctx, families)
	if err != nil {
		return PlacesAnswer{}, err
	}
	scan := min(energy.MaxScanSites, q.Limit*energy.ScanPerLine)
	if q.OnlyAvailable {
		scan = energy.MaxScanSites
	}
	read := energy.PlaceRead{At: q.At, RadiusM: float64(q.RadiusM), Scan: scan + energy.MovedHeadroom, Connectors: connectorSpellings[q.Connector]}
	if q.MinKw > 0 {
		read.MinKw = &q.MinKw
	}
	recs, err := repo.ChargingPlaceRecords(ctx, read, fr, now)
	if err != nil {
		return PlacesAnswer{}, err
	}
	live, err := repo.ChargingLiveness(ctx, fr, now)
	if err != nil {
		return PlacesAnswer{}, err
	}
	moved, err := s.relocated(ctx, recs, fr)
	if err != nil {
		return PlacesAnswer{}, err
	}
	judged := energy.Judge(energy.PlaceAtAddresses(recs, moved, q.At, float64(q.RadiusM), scan, fr), fr, live, now, lang)
	a := PlacesAnswer{Answer: Answer[energy.Place]{Items: []energy.Place{}, At: now}, Register: fr, Lang: lang}
	candidates := judged
	if q.OnlyAvailable {
		candidates = nil
		d := energy.Dropped{}
		for _, j := range judged {
			switch energy.FreeNowOf(j.States) {
			case energy.Free:
				candidates = append(candidates, j)
			case energy.Stale:
				d.Stale++
			case energy.NoStatus:
				d.NoStatus++
			default:
				d.NotFree++
			}
		}
		a.Dropped = &d
	}
	lines := energy.RoughLines(candidates, q.Limit, fr, lang)
	elsewhere, err := repo.ChargingRegisterElsewhere(ctx, lines.RoughRecords(), fr, now)
	if err != nil {
		return PlacesAnswer{}, err
	}
	a.Items = lines.Places(elsewhere, q.Limit)
	a.HasMore = lines.More
	var shown []energy.PlaceRecord
	var ids []string
	for _, p := range a.Items {
		for _, m := range p.Members {
			shown = append(shown, m.Record)
			ids = append(ids, m.Record.Source+":"+m.Record.SiteID)
		}
	}
	facts, err := repo.ChargingFacts(ctx, ids)
	if err != nil {
		return PlacesAnswer{}, err
	}
	for i, p := range a.Items {
		var stated []placefacts.Facts
		for _, m := range p.Members {
			stated = append(stated, facts[m.Record.Source+":"+m.Record.SiteID])
		}
		a.Items[i].Facts = placefacts.Common(stated)
	}
	a.RegisterReleasedOn = energy.RegisterReleaseOf(shown, fr)
	return a, nil
}

// relocated places the register records filed at their town's point at
// their address, where it lies elsewhere.
func (s *Service) relocated(ctx context.Context, recs []energy.PlaceRecord, reg energy.SourceRegister) (map[string]geo.Point, error) {
	repo := s.repos.ChargingPlaces
	moved := map[string]geo.Point{}
	var located []energy.PlaceRecord
	for _, r := range recs {
		if energy.Relocatable(r, reg) {
			located = append(located, r)
		}
	}
	if len(located) == 0 {
		return moved, nil
	}
	at, err := repo.ChargingAtTownPoint(ctx, located)
	if err != nil {
		return nil, err
	}
	if len(at) == 0 {
		return moved, nil
	}
	// The records at their town's point are read at once (#402): one read,
	// where one per record queued each for a storage permit of its own.
	asked := make([]energy.PlaceRecord, len(at))
	for k, i := range at {
		asked[k] = located[i]
	}
	hits, err := repo.ChargingAddresses(ctx, asked)
	if err != nil {
		return nil, err
	}
	if len(hits) != len(asked) {
		return nil, fmt.Errorf("charging addresses: %d answers for %d records", len(hits), len(asked))
	}
	for k, rec := range asked {
		if p, ok := energy.RelocationOf(rec, hits[k]); ok {
			moved[rec.Key()] = p
		}
	}
	return moved, nil
}

// placeFamilies are the families of the places' records and of the status
// sources that decided a point.
// liveStatusSources are the status sources whose rows decided a fresh
// state of a place's point.
func liveStatusSources(ps []energy.Place) []string {
	var out []string
	for _, p := range ps {
		for _, m := range p.Members {
			out = append(out, m.LiveSources...)
		}
	}
	return out
}

func placeFamilies(ps []energy.Place) []string {
	var out []string
	for _, p := range ps {
		for _, m := range p.Members {
			if !slices.Contains(out, m.Record.Source) {
				out = append(out, m.Record.Source)
			}
			for _, f := range m.StatusSources {
				if !slices.Contains(out, f) {
					out = append(out, f)
				}
			}
		}
	}
	return out
}
