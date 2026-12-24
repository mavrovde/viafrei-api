package store

import (
	"context"

	"github.com/jackc/pgx/v5"

	"github.com/mavrovde/viafrei-api/internal/domain/geo"
	"github.com/mavrovde/viafrei-api/internal/domain/places"
)

// The platform's one point-to-Land rule, as its parking search places a
// regional register's sites: the Land extract of the nearest open
// OpenStreetMap address within landByAddressM decides; with none that
// near, the Land key of the nearest open BKG Gemeinde within
// landByCentroidM; else no Land. Two statements, one per licence: an ODbL
// table is never joined to a table of another licence.
const (
	landByAddressM  = "3000"
	landByCentroidM = "20000"
)

// LandsAt reads the Land each point lies in (features.Parking), "" where
// the rule names none.
func (s *Store) LandsAt(ctx context.Context, at []geo.Point) ([]string, error) {
	return ReadValue(ctx, s, func(ctx context.Context, tx pgx.Tx) ([]string, error) { return landsIn(ctx, tx, at) })
}

// landsIn is LandsAt within a read that asks more.
func landsIn(ctx context.Context, tx pgx.Tx, at []geo.Point) ([]string, error) {
	lon, lat := make([]float64, len(at)), make([]float64, len(at))
	for i, p := range at {
		lon[i], lat[i] = p.Lon, p.Lat
	}
	out := make([]string, len(at))
	for _, read := range []struct {
		stmt   stmt
		landOf func(string) (string, bool)
	}{
		{landsByCentroid, func(key string) (string, bool) { return key, true }},
		// The address decides where it names a Land: read second, it
		// overwrites the Gemeinde's.
		{landsByAddress, places.LandOfArea},
	} {
		rows, _ := run(ctx, tx, read.stmt, lon, lat)
		type placed struct {
			i    int
			land string
		}
		got, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (placed, error) {
			var v placed
			err := r.Scan(&v.i, &v.land)
			return v, err
		})
		if err != nil {
			return nil, err
		}
		for _, v := range got {
			if land, ok := read.landOf(v.land); ok {
				out[v.i-1] = land
			}
		}
	}
	return out, nil
}
