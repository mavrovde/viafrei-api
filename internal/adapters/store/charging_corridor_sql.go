package store

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/mavrovde/viafrei-api/internal/domain/energy"
	"github.com/mavrovde/viafrei-api/internal/domain/roads"
)

// swapOnce replaces the one occurrence of from in sql with to; a text that
// holds it not exactly once is a statement this file no longer matches, and
// the package does not load.
func swapOnce(sql, from, to string) string {
	if n := strings.Count(sql, from); n != 1 {
		panic("store: a corridor's anchor occurs " + strconv.Itoa(n) + " times, not once: " + from[:min(len(from), 80)])
	}
	return strings.Replace(sql, from, to, 1)
}

// The parts of chargingPlacesNear's text the corridor replaces.
const (
	// circleOfCandidate is the twin rule's condition that a candidate lies
	// in the asked circle.
	circleOfCandidate = `ST_DWithin(a.geom, ST_SetSRID(ST_MakePoint($1::float8, $2::float8), 4326)::geography, $3::float8)`
	// gridCandidates are the near set's twin candidates, its own scan's.
	gridCandidates = `from unnest(s.cands) a`
	// liveSites are the live sites, as the near statement reads them.
	liveSites = `(select source_feed, site_id, closed_at, confidentiality, geom, operator_tokens, street_key, house_key, postcode from charging_sites where deleted_at is null and not access_private)`
	// rankedEnd is where the ranked CTE's windows end.
	rankedEnd = "\n  from near_pts np\n),\npts as ("
	// kptsEnd closes kpts.
	kptsEnd = "from kept k))\n)\nselect k.source_feed, k.site_id,"
)

// siteIDsColumn is the final select's last columns: the corridor reads no facts
// of the sites, its answer states none.
var siteIDsColumn = "       array_agg(distinct p.site_id order by p.site_id) as site_ids,\n       " + siteStated + placeVouchers + "\nfrom kept k"

// chargingCorridorSitesPerPoint is how many nearest sites the corridor read
// takes per point of the line, as the platform's CORRIDOR_SITES_PER_POINT.
const chargingCorridorSitesPerPoint = "4"

// corridorTwin is the near set's twin rule asked about a site's own
// surroundings (its point and the twin radius $17), as the platform's
// corridor asks it: a corridor has no centre.
func corridorTwin(nearTwin string) string {
	return strings.ReplaceAll(swapOnce(swapOnce(nearTwin, circleOfCandidate, `ST_DWithin(a.geom, s.geom, $17::float8)`), gridCandidates, `from `+liveSites+` a`), "\n", "\n  ")
}

// chargingCorridorOf is chargingPlacesNear's text with its circle replaced
// by a motorway's corridor, as the platform's chargingSitesNearSql({near:
// "corridor", standIns: true}): for each point of the line ($1 longitudes,
// $2 latitudes) the four nearest live sites within $3 metres of it, each
// site once at the distance of the nearest point that found it; of those
// the licensed master sources' that are not a register copy hidden behind its
// twin, nearest the line first, at most $4. Every twin rule is asked about
// the site's own point and the twin radius $17. Each kept site also names
// the master sources whose copy of one of its points a better-ranked source's
// hid (also_feeds). Everything else is the near statement's text.
func chargingCorridorOf(sql string) string {
	//nolint:misspell // materialized is the SQL keyword
	start := strings.Index(sql, "with near as materialized (\n")
	end := strings.Index(sql, "\n),\nranks as (")
	twinAt := strings.Index(sql, "         coalesce((s.source_feed = any($16::text[])")
	twinEnd := strings.Index(sql, "), false) as is_twin\n  from (")
	if start < 0 || end < start || twinAt < start || twinEnd < twinAt || twinEnd > end {
		panic("store: the charging corridor no longer finds chargingPlacesNear's near set")
	}
	nearTwin := sql[twinAt : twinEnd+len("), false)")]
	twin := corridorTwin(nearTwin)
	// The register copy hidden behind its twin: a twin that holds no MCS
	// point its twin does not publish (the platform's registerHiddenSql).
	twinMCS := swapOnce(twin, `and coalesce(ap.confidentiality, 'noRestriction') = 'noRestriction'))), false)`,
		`and coalesce(ap.confidentiality, 'noRestriction') = 'noRestriction' and ap.connector_types && array['mcs']::text[]))), false)`)
	hidden := `(` + twin + `
          and not (exists (select 1 from charging_points kp
                  where kp.deleted_at is null and kp.source_feed = s.source_feed and kp.site_id = s.site_id
                    and kp.closed_at is null and coalesce(kp.confidentiality, 'noRestriction') = 'noRestriction'
                    and kp.connector_types && array['mcs']::text[])
          and not ` + twinMCS + `))`
	//nolint:misspell // materialized is the SQL keyword
	near := `with near as materialized (
  select s.source_feed, s.site_id, s.name, s.operator, s.street, s.house_number, s.postcode, s.city,
         s.source_version, s.geom, s.operator_tokens, s.street_key, s.house_key,
         ST_Y(s.geom::geometry) as lat, ST_X(s.geom::geometry) as lon,
         s.corridor_m as distance_m,
       ` + twin + ` as is_twin
    from (
      select distinct on (s.source_feed, s.site_id) s.source_feed, s.site_id, s.name, s.operator, s.street, s.house_number, s.postcode, s.city,
             s.source_version, s.geom, s.operator_tokens, s.street_key, s.house_key, s.corridor_m
        from unnest($1::float8[], $2::float8[]) as c(lon, lat)
        cross join lateral (
          select w.source_feed, w.site_id, w.name, w.operator, w.street, w.house_number, w.postcode, w.city,
                 w.source_version, w.geom, w.operator_tokens, w.street_key, w.house_key, w.corridor_m from (
            select s.source_feed, s.site_id, s.name, s.operator, s.street, s.house_number, s.postcode, s.city,
                   s.source_version, s.geom, s.operator_tokens, s.street_key, s.house_key,
                   ST_Distance(s.geom, ST_SetSRID(ST_MakePoint(c.lon, c.lat), 4326)::geography) as corridor_m
              from charging_sites s
             where s.deleted_at is null and not s.access_private
               and s.closed_at is null
               and coalesce(s.confidentiality, 'noRestriction') = 'noRestriction'
               and ST_DWithin(s.geom, ST_SetSRID(ST_MakePoint(c.lon, c.lat), 4326)::geography, $3::float8)
             order by s.geom <-> ST_SetSRID(ST_MakePoint(c.lon, c.lat), 4326)::geography
             fetch first ` + chargingCorridorSitesPerPoint + ` rows with ties
          ) w
           order by w.geom <-> ST_SetSRID(ST_MakePoint(c.lon, c.lat), 4326)::geography, w.source_feed, w.site_id
           limit ` + chargingCorridorSitesPerPoint + `
        ) s
       order by s.source_feed, s.site_id, s.corridor_m
    ) s
    where s.source_feed = any($5::text[])
      and not ` + hidden + `
    order by s.corridor_m, s.site_id, s.source_feed
    limit $4::bigint`
	out := sql[:start] + near + sql[end:]
	// The point-level twin of near_pts, asked about the site's point too.
	out = swapOnce(out, circleOfCandidate, `ST_DWithin(a.geom, n.geom, $17::float8)`)
	// The stand-ins: the sources whose copy of a kept point a better-ranked
	// source's hid, per place (the platform's STAND_INS_CTE).
	out = swapOnce(out, rankedEnd, `,
         array_agg(np.source_feed) filter (where np.evse_norm is not null) over (partition by np.evse_norm) as evse_feeds,
         array_agg(np.rank) filter (where np.evse_norm is not null) over (partition by np.evse_norm) as evse_ranks,
         array_agg(np.rank) filter (where np.uuid_norm is not null) over (partition by np.uuid_norm) as uuid_ranks`+rankedEnd)
	//nolint:misspell // materialized is the SQL keyword
	out = swapOnce(out, kptsEnd, `from kept k))
),
stand_ins as materialized (
  select w.source_feed, w.lat, w.lon, array_agg(distinct h.source_feed order by h.source_feed) as feeds
    from ranked w
    cross join lateral (
      select e.source_feed, e.rank from unnest(w.evse_feeds, w.evse_ranks) as e(source_feed, rank)
      union all
      select u.source_feed, u.rank from unnest(w.uuid_feeds, w.uuid_ranks) as u(source_feed, rank)
    ) h
   where w.rank is not null
     and not ((w.evse_norm is not null and w.rank is not null and w.best_rank < w.rank) or (w.uuid_norm is not null and w.rank is not null and w.best_rank_uuid < w.rank))
     and h.rank > w.rank
   group by w.source_feed, w.lat, w.lon
)
select k.source_feed, k.site_id,`)
	return swapOnce(out, siteIDsColumn, `       array_agg(distinct p.site_id order by p.site_id) as site_ids,
       coalesce((select si.feeds from stand_ins si where si.source_feed = k.source_feed and si.lat = k.lat and si.lon = k.lon), '{}'::text[]) as also_feeds
from kept k`)
}

// chargingCorridor is the corridor read (chargingCorridorOf) as a named
// statement: $1 and $2 are the line's arrays, every other parameter
// chargingPlacesNear's, without the conditions it is never asked
// (placePointsKept, placeTermHolders).
var chargingCorridor = named("api_charging_corridor", chargingCorridorOf(swapOnce(swapOnce(chargingPlacesNear.SQL, placePointsKept, ""), placeTermHolders, "")),
	append([]string{"float8[]", "float8[]"}, chargingPlacesNear.Types[2:17]...)...)

// ChargingCorridor reads the charging sites along road (chargingCorridor):
// within radiusM of a point of its line, at most limit, under the register
// at now, with the road's junctions when a site is read. A road with no
// line reads none (features.MotorwayCharging).
//
// It is answered from its kept read while it holds one (motorwayKeptRead),
// as of that read: the instant is noted on ctx (provenance.NoteKeptRead).
// The register is part of the read's key by its content, so a register
// read anew with other terms is another read.
func (s *Store) ChargingCorridor(ctx context.Context, road string, radiusM float64, limit int, reg energy.SourceRegister, now time.Time) ([]energy.PlaceRecord, []roads.Junction, error) {
	fp, err := json.Marshal(reg)
	if err != nil {
		return nil, nil, err
	}
	sum := sha256.Sum256(fp)
	v, _, err := motorwayKeptRead(ctx, s, "charging_corridor",
		[]string{road, strconv.FormatFloat(radiusM, 'g', -1, 64), strconv.Itoa(limit), hex.EncodeToString(sum[:])}, now,
		func(ctx context.Context, at time.Time) (corridorRead, error) {
			return s.chargingCorridorAt(ctx, road, radiusM, limit, reg, at)
		}, func(r corridorRead) corridorRead {
			return corridorRead{recs: slices.Clone(r.recs), exits: slices.Clone(r.exits)}
		})
	return v.recs, v.exits, err
}

// corridorRead is a read of the charging along a road: its sites and the
// road's junctions.
type corridorRead struct {
	recs  []energy.PlaceRecord
	exits []roads.Junction
}

// chargingCorridorAt reads the charging along road at now (ChargingCorridor).
func (s *Store) chargingCorridorAt(ctx context.Context, road string, radiusM float64, limit int, reg energy.SourceRegister, now time.Time) (corridorRead, error) {
	shapes, err := s.roadShapes(ctx)
	if err != nil {
		return corridorRead{}, err
	}
	line := shapes[road].corridor
	if len(line.Lons) == 0 {
		return corridorRead{}, nil
	}
	status, _ := reg.StatusKeys()
	window, _ := reg.WidestWindow()
	rankKeys, ranks := reg.Ranks()
	rank32 := make([]int32, len(ranks))
	for i, r := range ranks {
		rank32[i] = int32(r) //nolint:gosec // a rank is a small register number
	}
	pairStatus, pairMaster := reg.Pairs()
	twins, twinM := reg.Twins()
	return ReadValue(ctx, s, func(ctx context.Context, tx pgx.Tx) (corridorRead, error) {
		var out corridorRead
		rows, _ := run(ctx, tx, chargingCorridor, line.Lons, line.Lats, radiusM, int64(limit), nonNil(reg.Masters(now)), (*float64)(nil),
			[]string(nil), status, int(window/time.Second), now, now.Add(-energy.DeltaTrustHorizon), rankKeys, rank32,
			pairStatus, pairMaster, twins, twinM)
		recs, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (energy.PlaceRecord, error) { return placeRecordOf(r, true) })
		if err != nil || len(recs) == 0 {
			return out, err
		}
		out.recs = recs
		rows, _ = run(ctx, tx, motorwayExitsWarm, road)
		out.exits, err = pgx.CollectRows(rows, func(r pgx.CollectableRow) (roads.Junction, error) {
			var j roads.Junction
			err := r.Scan(&j.ID, &j.Name, &j.Kind, &j.Number, &j.State, &j.Lat, &j.Lon)
			return j, err
		})
		return out, err
	})
}
