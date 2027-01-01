package store

import (
	"context"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/mavrovde/viafrei-api/internal/domain/energy"
)

// chargingFeedRegister is the charging feed register (charging_feed_register)
// of the families $1 the key reads: each site feed's rank, twin radius and
// retirement, each status feed's age limits and the site feed it speaks for.
var chargingFeedRegister = named("api_charging_feed_register", `
select r.feed_key, r.role, r.site_rank, r.twin_radius_m, r.stale_after_s, r.statement_max_age_s, r.frozen_after_s,
       r.points_from, r.answers_until
from charging_feed_register r
where r.feed_key = any((`+ruledFamilies("(select $1::text[])")+`)::text[])
order by r.role, r.feed_key`, "text[]")

// ChargingRegister reads the charging feed register of the families.
func (s *Store) ChargingRegister(ctx context.Context, families []string) (energy.SourceRegister, error) {
	return ReadValue(ctx, s, func(ctx context.Context, tx pgx.Tx) (energy.SourceRegister, error) {
		rows, _ := run(ctx, tx, chargingFeedRegister, families)
		var (
			reg                                  energy.SourceRegister
			key, role                            string
			rank, twin, stale, statement, frozen *int
			pointsFrom                           *string
			until                                *time.Time
		)
		_, err := pgx.ForEachRow(rows, []any{&key, &role, &rank, &twin, &stale, &statement, &frozen, &pointsFrom, &until}, func() error {
			if role == "site" {
				f := energy.SiteSource{Key: key, Rank: *rank, AnswersUntil: until}
				if twin != nil {
					v := *twin
					f.TwinRadiusM = &v
				}
				reg.Sites = append(reg.Sites, f)
				return nil
			}
			f := energy.StatusSource{Key: key, StaleAfter: seconds(*stale), StatementMaxAge: seconds(*statement), PointsFrom: pointsFrom}
			if frozen != nil {
				d := seconds(*frozen)
				f.FrozenAfter = &d
			}
			reg.Status = append(reg.Status, f)
			return nil
		})
		return reg, err
	})
}

// chargingLastBodies is when each source $1 last published a body: its
// newest ok run (an unchanged or degraded read brought none), as the
// platform's ended-source line dates it (endedSourceLastBodySql); null for
// a source of none.
var chargingLastBodies = named("api_charging_last_bodies", `
select k.key, (select max(r.started_at) from feed_runs r where r.feed_key = k.key and r.status = 'ok')
from unnest((select $1::text[])) k(key)
order by k.key`, "text[]")

// ChargingLastBodies reads when the sources keys last published a body.
func (s *Store) ChargingLastBodies(ctx context.Context, keys []string) (map[string]time.Time, error) {
	return ReadValue(ctx, s, func(ctx context.Context, tx pgx.Tx) (map[string]time.Time, error) {
		rows, _ := run(ctx, tx, chargingLastBodies, keys)
		out := map[string]time.Time{}
		var (
			key string
			at  *time.Time
		)
		_, err := pgx.ForEachRow(rows, []any{&key, &at}, func() error {
			if at != nil {
				out[key] = at.UTC()
			}
			return nil
		})
		return out, err
	})
}

func seconds(n int) time.Duration { return time.Duration(n) * time.Second }

// placePoint is a point of the site read's points, as the statement
// builds it.
type placePoint struct {
	PointKey         string     `json:"pointKey"`
	SiteID           *string    `json:"siteId"`
	EvseID           *string    `json:"evseId"`
	ConnectorTypes   []string   `json:"connectorTypes"`
	MaxPowerKw       *float64   `json:"maxPowerKw"`
	PricePerKwh      *float64   `json:"pricePerKwh"`
	PriceTaxIncluded *bool      `json:"priceTaxIncluded"`
	PriceTaxRate     *float64   `json:"priceTaxRate"`
	PriceCurrency    *string    `json:"priceCurrency"`
	StatusSource     *string    `json:"statusFeed"`
	Status           *string    `json:"status"`
	OperationStatus  *string    `json:"operationStatus"`
	OpeningStatus    *string    `json:"openingStatus"`
	ObservedAt       *time.Time `json:"observedAt"`
	SourceTs         *time.Time `json:"feedTs"`
	LastUpdated      *time.Time `json:"lastUpdated"`
	ExchangeProtocol *string    `json:"exchangeProtocol"`
	Terms            []string   `json:"terms"`
	TermsSaid        []string   `json:"termsSaid"`
	FurtherFee       bool       `json:"furtherFee"`

	Prices *energy.PublishedPrices `json:"prices"`
}

// point is p as the domain reads it.
func (p placePoint) point() energy.PlacePoint {
	return energy.PlacePoint{PointKey: p.PointKey, SiteID: p.SiteID, EvseID: p.EvseID, ConnectorTypes: p.ConnectorTypes, MaxPowerKw: p.MaxPowerKw,
		PricePerKwh: p.PricePerKwh, PriceTaxIncluded: p.PriceTaxIncluded, PriceTaxRate: p.PriceTaxRate, PriceCurrency: p.PriceCurrency,
		StatusSource: p.StatusSource, Status: p.Status, OperationStatus: p.OperationStatus, OpeningStatus: p.OpeningStatus,
		ObservedAt: p.ObservedAt, SourceTs: p.SourceTs, LastUpdated: p.LastUpdated, ExchangeProtocol: p.ExchangeProtocol,
		Terms: p.Terms, TermsSaid: p.TermsSaid, FurtherFee: p.FurtherFee, Prices: energy.PricesOf(p.Prices)}
}

// ChargingPlaceRecords reads the records of the platform's site read
// (chargingPlacesNear) under the register at now.
func (s *Store) ChargingPlaceRecords(ctx context.Context, q energy.PlaceRead, reg energy.SourceRegister, now time.Time) ([]energy.PlaceRecord, error) {
	status, _ := reg.StatusKeys()
	window, _ := reg.WidestWindow()
	rankKeys, ranks := reg.Ranks()
	rank32 := make([]int32, len(ranks))
	for i, r := range ranks {
		rank32[i] = int32(r) //nolint:gosec // a rank is a small register number
	}
	pairStatus, pairMaster := reg.Pairs()
	twins, radius := reg.Twins()
	var (
		connectors, terms []string
		operator          *string
	)
	if len(q.Connectors) > 0 {
		connectors = q.Connectors
	}
	if len(q.Terms) > 0 {
		terms = q.Terms
	}
	if q.OperatorKey != "" {
		operator = &q.OperatorKey
	}
	return ReadValue(ctx, s, func(ctx context.Context, tx pgx.Tx) ([]energy.PlaceRecord, error) {
		rows, _ := run(ctx, tx, chargingPlacesNear, q.At.Lon, q.At.Lat, q.RadiusM, int64(q.Scan), nonNil(reg.Masters(now)), q.MinKw,
			connectors, status, int(window/time.Second), now, now.Add(-energy.DeltaTrustHorizon), rankKeys, rank32,
			pairStatus, pairMaster, twins, radius, operator, q.MaxKw, terms)
		return pgx.CollectRows(rows, func(r pgx.CollectableRow) (energy.PlaceRecord, error) { return placeRecordOf(r, false) })
	})
}

// placeRecordOf scans a record of the site read: the near read's last column is
// what the site states of itself, the corridor's (also) its stand-in feeds.
func placeRecordOf(r pgx.CollectableRow, also bool) (energy.PlaceRecord, error) {
	var (
		v    energy.PlaceRecord
		slug *string
		ps   []placePoint
		said *siteFacts
	)
	dest := []any{&v.Source, &v.SiteID, &v.Name, &v.Operator, &v.Street, &v.HouseNumber, &v.Postcode, &v.City,
		&v.SourceVersion, &v.Location.Lat, &v.Location.Lon, &v.DistanceM, &slug, &ps, &v.SiteIDs}
	if also {
		dest = append(dest, &v.AlsoFeeds)
	} else {
		dest = append(dest, &said, &v.TermsBy)
	}
	err := r.Scan(dest...)
	for _, p := range ps {
		v.Points = append(v.Points, p.point())
	}
	v.Slug, v.Facts = slug, said.facts()
	return v, err
}

// nonNil is xs, or an empty list for none: an empty array, not a null one.
func nonNil(xs []string) []string {
	if xs == nil {
		return []string{}
	}
	return xs
}

// ChargingLiveness reads what the run ledger says about each status feed
// of the register at now.
func (s *Store) ChargingLiveness(ctx context.Context, reg energy.SourceRegister, now time.Time) ([]energy.SourceLiveness, error) {
	keys, from := reg.StatusKeys()
	_, statement := reg.WidestWindow()
	return ReadValue(ctx, s, func(ctx context.Context, tx pgx.Tx) ([]energy.SourceLiveness, error) {
		rows, _ := run(ctx, tx, chargingStatusLiveness, keys, energy.CycleCheckedStatuses, now, energy.LedgerDays,
			int(statement/time.Second), from)
		return pgx.CollectRows(rows, func(r pgx.CollectableRow) (energy.SourceLiveness, error) {
			var v energy.SourceLiveness
			err := r.Scan(&v.Source, &v.MovedAt, &v.ReceivedAt, &v.RestatedAt, &v.RestatedReceivedAt, &v.GapAt,
				&v.LastConclusiveAt, &v.Validator, &v.ValidatorSince)
			return v, err
		})
	})
}

// ChargingAtTownPoint tells which of the records (by their index) lie at
// their town's point.
func (s *Store) ChargingAtTownPoint(ctx context.Context, recs []energy.PlaceRecord) ([]int, error) {
	lons, lats, towns := make([]float64, len(recs)), make([]float64, len(recs)), make([]string, len(recs))
	for i, r := range recs {
		lons[i], lats[i], towns[i] = r.Location.Lon, r.Location.Lat, energy.TownFold(r)
	}
	return ReadValue(ctx, s, func(ctx context.Context, tx pgx.Tx) ([]int, error) {
		rows, _ := run(ctx, tx, chargingAtTownPoint, lons, lats, towns, float64(energy.TownPointM))
		at, err := pgx.CollectRows(rows, pgx.RowTo[int])
		for i := range at {
			at[i]--
		}
		return at, err
	})
}

// ChargingAddresses reads the OpenStreetMap addresses of the records'
// addresses in one read: the i-th record's hits at i.
func (s *Store) ChargingAddresses(ctx context.Context, recs []energy.PlaceRecord) ([][]energy.AddressHit, error) {
	if len(recs) == 0 {
		return nil, nil
	}
	var cols [6][]string
	for _, rec := range recs {
		a := energy.AddressQueryOf(rec)
		for c := range cols {
			cols[c] = append(cols[c], a[c])
		}
	}
	return ReadValue(ctx, s, func(ctx context.Context, tx pgx.Tx) ([][]energy.AddressHit, error) {
		rows, _ := run(ctx, tx, chargingSiteAddresses, cols[0], cols[1], cols[2], cols[3], cols[4], cols[5], energy.AddressHitsPerSite)
		out := make(addressHits, len(recs))
		var (
			v       energy.AddressHit
			i       int
			id      string
			extract *string
			land    *string
		)
		_, err := pgx.ForEachRow(rows, []any{&i, &id, &v.Street, &v.HouseNumber, &v.Postcode, &v.Place, &land, &v.Location.Lat, &v.Location.Lon,
			&extract, &v.LiteralScore, &v.ByPostcode}, func() error {
			return out.add(i, v)
		})
		return out, err
	})
}

// addressHits are the batched address read's hits, the i-th record's at
// i-1.
type addressHits [][]energy.AddressHit

// add files a row of the i-th record (the unnest's ordinality, 1 to the
// records asked): any other ordinal is a statement that no longer numbers
// the records asked, an error, never a panic or another record's hits.
func (h addressHits) add(i int, v energy.AddressHit) error {
	if i < 1 || i > len(h) {
		return fmt.Errorf("charging addresses: ordinal %d of %d records", i, len(h))
	}
	h[i-1] = append(h[i-1], v)
	return nil
}

// ChargingRegisterElsewhere reads which register records were filed under
// an address that is not where they lie, and the town each lies in.
func (s *Store) ChargingRegisterElsewhere(ctx context.Context, recs []energy.PlaceRecord, reg energy.SourceRegister, now time.Time) (map[string]energy.Elsewhere, error) {
	var feeds, ids, towns []string
	for _, r := range recs {
		if reg.IsRegister(r.Source) {
			feeds, ids, towns = append(feeds, r.Source), append(ids, r.SiteID), append(towns, energy.TownFold(r))
		}
	}
	out := map[string]energy.Elsewhere{}
	if len(feeds) == 0 {
		return out, nil
	}
	return ReadValue(ctx, s, func(ctx context.Context, tx pgx.Tx) (map[string]energy.Elsewhere, error) {
		rows, _ := run(ctx, tx, chargingRegisterAddress, feeds, ids, towns, float64(energy.RegisterAddressFarM), nonNil(reg.Masters(now)))
		var (
			feed, id    string
			seen, known *bool
			nearest     *float64
			near        *string
		)
		_, err := pgx.ForEachRow(rows, []any{&feed, &id, &seen, &known, &nearest, &near}, func() error {
			if energy.RegisterAddressElsewhere(known, nearest, seen) {
				out[energy.PlaceRecord{Source: feed, SiteID: id}.Key()] = energy.Elsewhere{LocatedNear: near}
			}
			return nil
		})
		return out, err
	})
}
