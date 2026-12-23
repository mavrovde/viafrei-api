package store

import (
	"context"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/mavrovde/viafrei-api/internal/domain/ampel"
	"github.com/mavrovde/viafrei-api/internal/domain/roads"
)

// motorwayWebcams is the platform's corridor statement of the motorway
// page's cameras (hhCamerasCorridorSql) on its table, its columns named:
// the open traffic cameras of the families $5 within $3 metres of any of the line
// points ($1 longitudes, $2 latitudes), each once at its nearest point,
// nearest first, at most $4.
var motorwayWebcams = named("api_motorway_webcams", `
  select c.camera_id, c.location_label, st_y(c.geom) as lat, st_x(c.geom) as lon, c.last_seen_at, c.distance_m, c.source_feed
    from (
      select distinct on (c.camera_id) c.camera_id, c.location_label, c.geom, c.last_seen_at, c.distance_m, c.source_feed
        from unnest($1::float8[], $2::float8[]) as p(lon, lat)
        cross join lateral (
          select c.camera_id, c.location_label, c.geom, c.last_seen_at, c.source_feed,
                 ST_Distance(c.geom::geography, ST_SetSRID(ST_MakePoint(p.lon, p.lat), 4326)::geography) as distance_m
            from hh_cameras c
           where c.closed_at is null and c.source_feed = any($5::text[])
             and ST_DWithin(c.geom::geography, ST_SetSRID(ST_MakePoint(p.lon, p.lat), 4326)::geography, $3::float8)
        ) c
       order by c.camera_id, c.distance_m
    ) c
   order by c.distance_m, c.camera_id
   limit $4::int`, "float8[]", "float8[]", "float8", "int", "text[]")

// lineArrays are the longitudes and latitudes of every point of the road's
// register line, chain by chain: the platform's corridorOf.
func lineArrays(r roads.Register) (lons, lats []float64) {
	for _, chain := range r.Line {
		for _, p := range chain {
			lons, lats = append(lons, p.Lon), append(lats, p.Lat)
		}
	}
	return lons, lats
}

// confirmationOf reads the newest check of the feed key: nil when it was
// never checked.
func confirmationOf(ctx context.Context, tx pgx.Tx, key string) (*ampel.Confirmation, error) {
	var (
		at      *time.Time
		cadence *int
		paused  bool
	)
	err := runRow(ctx, tx, feedCheck, key).Scan(&at, &cadence, &paused)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	c := &ampel.Confirmation{At: at, Paused: paused}
	if cadence != nil {
		s := float64(*cadence)
		c.IntervalS = &s
	}
	return c, nil
}

// MotorwayWebcams reads the webcams of the families along the road: the
// cameras within the corridor of its register line, each family's newest check and the
// road's junctions. A road with no register line reads no camera.
func (s *Store) MotorwayWebcams(ctx context.Context, road string, families []string) (roads.WebcamsRead, error) {
	shapes, err := s.roadShapes(ctx)
	if err != nil {
		return roads.WebcamsRead{}, err
	}
	lons, lats := lineArrays(shapes[road].register)
	return ReadValue(ctx, s, func(ctx context.Context, tx pgx.Tx) (roads.WebcamsRead, error) {
		out := roads.WebcamsRead{Rows: []roads.WebcamRow{}, Checks: map[string]*ampel.Confirmation{}}
		var err error
		for _, f := range families {
			if out.Checks[f], err = confirmationOf(ctx, tx, f); err != nil {
				return out, err
			}
		}
		if len(lons) == 0 {
			return out, nil
		}
		rows, _ := run(ctx, tx, motorwayWebcams, lons, lats, float64(roads.WebcamsCorridorM), roads.WebcamsMax, families)
		if out.Rows, err = pgx.CollectRows(rows, func(r pgx.CollectableRow) (roads.WebcamRow, error) {
			var (
				w    roads.WebcamRow
				seen time.Time
			)
			err := r.Scan(&w.ID, &w.Label, &w.Location.Lat, &w.Location.Lon, &seen, &w.DistanceM, &w.Family)
			return w, err
		}); err != nil || len(out.Rows) == 0 {
			return out, err
		}
		rows, _ = run(ctx, tx, motorwayExitsWarm, road)
		out.Exits, err = pgx.CollectRows(rows, func(r pgx.CollectableRow) (roads.Junction, error) {
			var j roads.Junction
			err := r.Scan(&j.ID, &j.Name, &j.Kind, &j.Number, &j.State, &j.Lat, &j.Lon)
			return j, err
		})
		return out, err
	})
}
