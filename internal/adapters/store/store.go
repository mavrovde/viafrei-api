// Package store is the only code that knows the read contract. It reads
// through the service's read-only role, inside read-only transactions whose
// statement timeout is the request's remaining budget, and cancels the
// statement on the server as soon as the request's context ends.
package store

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"regexp"
	"runtime/debug"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgconn/ctxwatch"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/mavrovde/viafrei-api/internal/app/admission"
	"github.com/mavrovde/viafrei-api/internal/app/breaker"
	"github.com/mavrovde/viafrei-api/internal/dbcontract"
	"github.com/mavrovde/viafrei-api/internal/domain/access"
	"github.com/mavrovde/viafrei-api/internal/domain/answers"
	"github.com/mavrovde/viafrei-api/internal/domain/catalogue"
	"github.com/mavrovde/viafrei-api/internal/domain/energy"
	"github.com/mavrovde/viafrei-api/internal/domain/national"
	"github.com/mavrovde/viafrei-api/internal/domain/provenance"
	"github.com/mavrovde/viafrei-api/internal/domain/roads"
	"github.com/mavrovde/viafrei-api/internal/domain/transit"
	"github.com/mavrovde/viafrei-api/internal/invariant"
	"github.com/mavrovde/viafrei-api/internal/runtime/config"
)

var (
	// ErrDeadlineExhausted means the request budget ran out before or during
	// the read. The handler answers 503 deadline-exhausted.
	ErrDeadlineExhausted = errors.New("store: deadline exhausted")
	// ErrClientGone means the request's context was cancelled before the
	// read answered: its caller went away, no deadline ran out (#105). The
	// handler answers it as a deadline exhausted, an answer nobody reads.
	ErrClientGone = errors.New("store: client gone")
	// ErrUnavailable means storage could not be reached or failed. The
	// handler answers 503 upstream-unavailable.
	ErrUnavailable = errors.New("store: storage unavailable")
)

// Store reads the read contract.
type Store struct {
	pool *pgxpool.Pool
	// pipelined: a read's begin and its first statement, and statements that
	// need none of another's rows, are sent together (readTx).
	pipelined bool
	// heard counts the reads storage answered (transact).
	heard atomic.Int64
	// keeperPool is the keepers' own pool (db.keeper_pool_max, #338): the kept
	// reads run on it, with no request permit (onKeeper). Nil runs them on
	// pool under a request permit.
	keeperPool *pgxpool.Pool
	// statusPool is the status reads' own pool (db.status_pool_max, #339):
	// the freshness versions read, the families' data status, the register
	// and the attribution half of the provenance run on it,
	// with no request permit (onStatus). Nil runs them on pool.
	statusPool *pgxpool.Pool
	// rarePool is the rare reads' own pool (db.rare_pool_max, #338), taken
	// out of db.pool_max: an area's punctuality runs on it, with no request
	// permit (onRare), under rareGate. Nil runs them on pool.
	rarePool *pgxpool.Pool
	// rareGate bounds the reads on rarePool under admission
	// (WithAdmission): its size, db.rare_queue_len waiters, each tier's
	// wait and each key's share; nil without admission.
	rareGate *admission.Gate
	// rareQueue is db.rare_queue_len.
	rareQueue int
	// punctualityMaxAge is db.punctuality_snapshot_max_age: the oldest snapshot
	// of the areas' punctuality an answer reads figures from.
	punctualityMaxAge time.Duration
	// stopCandidates is how many stop families of each mode a read of the
	// stops around a point takes, nearest first, before the platforms of a
	// stop are folded (transit.stop_candidates).
	stopCandidates int
	request        time.Duration
	reserve        time.Duration
	floor          time.Duration
	step           time.Duration
	nowFn          func() time.Time
	// warm is Warm, the warm-up of a trial read (warmed); tests replace it.
	warm    func(context.Context) (Warmth, error)
	warming warming
	// warmConns and warmStmts are db.warm_connections and how many
	// statements each new connection prepares (WarmPool).
	warmConns, warmStmts int
	reach                Reach
	admit                *admission.Controller
	budget               SharedBudget
	pace                 pace
	log                  *slog.Logger
	// connLog is the logger of the statements a new connection's server
	// refuses to prepare (PoolConfig's AfterConnect); WithLogger sets it.
	connLog *connLog
	breaker *breaker.Breaker
	reg     registerSnapshot
	roads   roadSnapshot
	// mapLines is the last read of the live map's motorway lines, renewed
	// with the road shapes (KeepRoads).
	mapLines snapshot[roads.MapLine]
	// related is the last read of every road's related motorways, renewed
	// with the road shapes (KeepRoads).
	related snapshot[roadRelated]
	// codes is the last read of the location code list's points, one set,
	// renewed with the road shapes (KeepRoads).
	codes snapshot[codePointSet]
	// frames keeps the live map's settled past frames (MotorwayFrame).
	frames frameCache
	// jamChunk is how many jams one placement read asks
	// (db.land_jam_place_chunk).
	jamChunk int
	holders  feedingSnapshot
	covers   snapshot[coveredCell]
	lands    junctionLands
	// landKept keeps the site's Land questions off the request path (#365); nil when off.
	landKept *landKeeper
	// nationalKept and affectedKept keep the national picture by domain and
	// the affected stations off the request path (#365, WithKeeper).
	nationalKept *kept[keptValue[[]national.Row]]
	affectedKept *kept[keptValue[transit.AffectedBoard]]
	// exitsKept keeps the exit catalogue's rows off the request path (#357).
	exitsKept *kept[keptValue[[]catalogue.ExitRow]]
	// stopsKept keeps the stop catalogue's pages off the request path: one
	// read asks the stops around every station page.
	stopsKept *kept[keptValue[[]stopPage]]
	// lastingKept keeps the roads that hold something lasting, one read a
	// kind of road, and lastingBy the families the next read decides by
	// (WithRoadsKeeper).
	lastingKept *kept[keptValue[lastingPart]]
	lastingBy   atomic.Pointer[[]string]
	// lastingLeast is how many percent of the roads held a read must give to
	// replace them (lastingRead).
	lastingLeast int
	// indexKept keeps every charging place and filling station with its town
	// (WithIndexKeeper); nil when off.
	indexKept *kept[keptValue[*energy.Index]]
	// motorwaysKept, lampsKept and alertsKept keep the motorway catalogue,
	// its lamps and the Länder's service alerts off the request path (#402).
	motorwaysKept *kept[keptValue[motorwayList]]
	lampsKept     *kept[keptValue[map[string]roads.Page]]
	alertsKept    *kept[keptValue[[]transit.StateAlertRow]]
	// provKept keeps the provenance those answers read (#402).
	provKept *kept[keptValue[[]provenance.Family]]
	// provSnap keeps the attribution half of the provenance reads, per
	// language (db.provenance_snapshot_ttl, provenanceSplit).
	provSnap provenanceSnapshots
	// freshHeld keeps each family's data status read within
	// db.provenance_status_ttl (the provenance's status half); sourcesMemo
	// keeps the roads' sources of the family sets read within it (statusMemo).
	freshHeld *freshHeld
	// plans renews the drifted plans of each connection
	// (db.plan_history_check, planHistory).
	plans       *planHistory
	sourcesMemo statusMemo[roadSources]
	// nowKept keeps the reads of Germany now's tiles off the request path,
	// one entry per read, audience and family set (nowKeptRead).
	nowKept *kept[keptValue[any]]
	// motorwayKept keeps the reads of one motorway's page off the request
	// path at its own cadence (WithMotorwayKeeper, motorwayKeptRead); nil
	// when off.
	motorwayKept *kept[keptValue[any]]
	// rulingsKept keeps what the source rules say of each family
	// (WithFamilyRulings, rulings); nil when off.
	rulingsKept *kept[keptValue[keptRulings]]
	// sweepsKept keeps where the rows of the newest Autobahn sweeps lie
	// (sweepRoadsNear), alertNamesKept what the open service alerts name
	// (StationAlerts); nil when off (WithNearLists).
	sweepsKept     *kept[keptValue[nearList[[]sweepPlace]]]
	alertNamesKept *kept[keptValue[nearList[alertNames]]]
	// placesKept holds the reads around a place that change with their
	// sources alone (WithPlaceReads); nil when off.
	placesKept *placeReads
	// pointsKept holds the municipality of each point a road message lies at
	// (WithPointReads); nil when off.
	pointsKept *placeReads

	refs  references
	facts schemaFacts
	// useAnswers takes how the sources are answered, as each read of the
	// register finds it (WithAnswers).
	useAnswers func(*answers.Set)
	// regFailed is whether the last background read of the register failed
	// (RegisterRefreshed).
	regFailed atomic.Bool
	// regRead is whether the register was read once (RegisterRead), and
	// rowsUnread whether a table of the kinds of rows was not at the last
	// read (readRowKinds).
	regRead, rowsUnread atomic.Bool
	// startRead is set once RegisterRead held; holdVersions has it wait for
	// the versions too (HoldForStart).
	startRead    atomic.Bool
	holdVersions bool
	// unlisted is whether a source of the places was missing from the list of
	// sources at the last read of the register (readUnlisted).
	unlisted atomic.Bool
	// answersUse is the set last handed to useAnswers, answersLost whether
	// the last read found the sources' answers lost (AnswersStated), and
	// answersMin the least share of the sources, in percent, that state them
	// (health.answers_min_percent).
	answersUse  atomic.Pointer[answers.Set]
	answersLost atomic.Bool
	answersMin  int
	regKept     registerKept
	live        liveReads
	under       answeredUnder
	// life ends at Close, and every read with it (transact).
	life    context.Context
	endLife context.CancelFunc
	cells   officialCells
	// jamHist keeps the oldest hour of the jam history (db.jam_history_ttl).
	jamHist jamHistory
	// jamPlaces keeps the Land of each jam of the day (LandJamHours).
	jamPlaces jamPlaces

	// landsRead, when set (tests), is called before each road's junction
	// read of the background read.
	landsRead func()
}

// WithBreaker puts the circuit breaker in front of every read (NFR-RES-002):
// while it is open a read is refused at once with ErrUnavailable, wrapping
// the *breaker.Refusal that says when to retry.
func (s *Store) WithBreaker(b *breaker.Breaker) *Store {
	s.breaker = b
	return s
}

// WithLogger names the logger of a read's panic that no caller is left to
// receive (the default is slog's).
func (s *Store) WithLogger(l *slog.Logger) *Store {
	s.log = l
	s.connLog.set(l)
	return s
}

// connLog is the logger a pool's AfterConnect logs with: the store's,
// once WithLogger names it, slog's until then.
type connLog struct{ l atomic.Pointer[slog.Logger] }

func (c *connLog) set(l *slog.Logger) { c.l.Store(l) }

func (c *connLog) get() *slog.Logger {
	if l := c.l.Load(); l != nil {
		return l
	}
	return slog.Default()
}

// WithAdmission puts the priority admission in front of every read: a read
// first takes one of its permits, which equal the pool, so no read waits in
// the pool itself (RATE-008).
func (s *Store) WithAdmission(c *admission.Controller) *Store {
	s.admit = c
	if s.rarePool != nil {
		s.rareGate = c.Gate(s.RareConnections(), s.rareQueue)
	}
	return s
}

// RareQueueLen is the most rare reads that wait for a connection of their
// own pool at once (db.rare_queue_len).
func (s *Store) RareQueueLen() int { return s.rareQueue }

// PunctualitySnapshotMaxAge is the oldest snapshot of the areas' punctuality
// an answer reads figures from (db.punctuality_snapshot_max_age).
func (s *Store) PunctualitySnapshotMaxAge() time.Duration { return s.punctualityMaxAge }

// execModes maps db.query_exec_mode to the driver's modes.
var execModes = map[string]pgx.QueryExecMode{
	"cache_statement": pgx.QueryExecModeCacheStatement,
	"cache_describe":  pgx.QueryExecModeCacheDescribe,
	"describe_exec":   pgx.QueryExecModeDescribeExec,
	"exec":            pgx.QueryExecModeExec,
	"simple_protocol": pgx.QueryExecModeSimpleProtocol,
}

// PoolConfig translates the configuration into a pgx pool configuration.
// Exposed so tests can observe that each db.* key reaches the driver.
func PoolConfig(cfg *config.Config) (*pgxpool.Config, error) {
	return poolConfig(cfg, &connLog{})
}

// poolConfig is PoolConfig, its connections' refused statements logged
// with log.
func poolConfig(cfg *config.Config, log *connLog) (*pgxpool.Config, error) {
	pc, err := pgxpool.ParseConfig(cfg.DB.URL.Reveal())
	if err != nil {
		// Never wrap the parse error: it may quote the URL, password included.
		return nil, errors.New("store: db.url is not a valid connection URL")
	}
	// The requests' pool: db.pool_max less the rare reads' own pool
	// (db.rare_pool_max), which Open takes out of it.
	pc.MaxConns = int32(cfg.DB.RequestConns()) // #nosec G115 -- bounded 1..63 by the declaration and the boot check
	pc.MinConns = int32(cfg.DB.PoolMin)        // #nosec G115 -- bounded 0..16 by the declaration
	pc.MaxConnLifetime = cfg.DB.MaxConnLifetime
	pc.MaxConnIdleTime = cfg.DB.MaxConnIdle
	pc.ConnConfig.ConnectTimeout = cfg.DB.ConnectTimeout
	pc.ConnConfig.RuntimeParams["application_name"] = cfg.DB.ApplicationName
	// Statements are prepared once per connection and reused: the per-request
	// cost is a bind and an execute (Performance-and-Caching).
	pc.ConnConfig.DefaultQueryExecMode = execModes[cfg.DB.QueryExecMode]
	pc.ConnConfig.StatementCacheCapacity = cfg.DB.StatementCacheCapacity
	pc.ConnConfig.DescriptionCacheCapacity = cfg.DB.StatementCacheCapacity
	grace := cfg.DB.CancelGrace
	// When a request's context ends, send a PostgreSQL cancel request at once
	// and give it the grace period to land before the connection is abandoned.
	pc.ConnConfig.BuildContextWatcherHandler = func(c *pgconn.PgConn) ctxwatch.Handler {
		return &pgconn.CancelRequestContextWatcherHandler{Conn: c, CancelRequestDelay: 0, DeadlineDelay: grace}
	}
	// A connection that comes back in any state other than idle is destroyed
	// instead of being returned to the pool.
	pc.AfterRelease = func(c *pgx.Conn) bool { return c.PgConn().TxStatus() == 'I' }
	// Every new connection prepares the hot statements as it opens
	// (db.warm_statements), so no request pays their parse and analysis.
	hot, err := warmStatements(cfg.DB.WarmStatements)
	if err != nil {
		return nil, err
	}
	pc.AfterConnect = func(ctx context.Context, c *pgx.Conn) error { return prepareAll(ctx, c, hot, log.get()) }
	return pc, nil
}

// Open creates the pool. It does not wait for storage: readiness reports it.
func Open(ctx context.Context, cfg *config.Config) (*Store, error) {
	log := &connLog{}
	pc, err := poolConfig(cfg, log)
	if err != nil {
		return nil, err
	}
	// NewWithConfig fails only on a pool configuration PoolConfig never
	// builds (pool bounds are validated); it does not connect.
	s := New(invariant.Must(pgxpool.NewWithConfig(ctx, pc)), cfg)
	s.connLog = log
	if cfg.DB.KeeperPoolMax > 0 {
		kc := pc.Copy()
		kc.MaxConns = int32(cfg.DB.KeeperPoolMax) // #nosec G115 -- bounded 0..16 by the declaration
		kc.MinConns = 0
		s.keeperPool = invariant.Must(pgxpool.NewWithConfig(ctx, kc))
	}
	if cfg.DB.StatusPoolMax > 0 {
		sc := pc.Copy()
		sc.MaxConns = int32(cfg.DB.StatusPoolMax) // #nosec G115 -- bounded 0..4 by the declaration
		sc.MinConns = 0
		s.statusPool = invariant.Must(pgxpool.NewWithConfig(ctx, sc))
	}
	rc := pc.Copy()
	rc.MaxConns = int32(cfg.DB.RarePoolMax) // #nosec G115 -- bounded 1..4 by the declaration
	rc.MinConns = 0
	s.rarePool = invariant.Must(pgxpool.NewWithConfig(ctx, rc))
	return s, nil
}

// statusKey marks a status read's context (onStatus).
type statusKey struct{}

// onStatus marks ctx as a status read's: the freshness versions read, the
// families' data status, the register's read and the attribution half of
// the provenance (#339). With the status reads' own pool
// (db.status_pool_max) the read runs on it and takes no request permit.
//
// Their statements read the data status, whose tables are analysed every
// few minutes, and each analyse ends every connection's cached plan of
// them: spread over the request pool, the read every cache.versions_ttl
// landed on each connection in turn, and each connection planned the
// statement again (about 20 ms on prod) at its next run of it, so one
// analyse cost a plan per connection. On the status pool's few
// connections it costs one per connection there, and between analyses
// every run uses the plan its connection holds.
func onStatus(ctx context.Context) context.Context { return context.WithValue(ctx, statusKey{}, true) }

// StatusConnections is the most connections the status reads' own pool
// holds (db.status_pool_max); 0 when they run on the request pool.
func (s *Store) StatusConnections() int {
	if s.statusPool == nil {
		return 0
	}
	return int(s.statusPool.Config().MaxConns)
}

// rareKey marks a rare read's context (onRare).
type rareKey struct{}

// onRare marks ctx as a rare read's: a request's read of a statement asked
// a few times a minute (an area's punctuality, #338). With the rare reads'
// own pool (db.rare_pool_max) it runs there and takes no request permit:
// that pool's size bounds it, as the status pool's does the status reads.
//
// Spread over the requests' pool, each run of such a statement landed on
// a connection that had run it fewer than five times, which plan_cache_mode
// auto plans with the values bound, so every run was planned (41 plans of
// 37 calls of api_area_punctuality on prod, 2026-12-19); on the rare pool's
// few connections each passes its five runs and keeps the plan it settles
// on.
func onRare(ctx context.Context) context.Context { return context.WithValue(ctx, rareKey{}, true) }

// RareConnections is the most connections the rare reads' own pool holds
// (db.rare_pool_max); 0 when they run on the requests' pool.
func (s *Store) RareConnections() int {
	if s.rarePool == nil {
		return 0
	}
	return int(s.rarePool.Config().MaxConns)
}

// keeperKey marks a kept read's context (onKeeper).
type keeperKey struct{}

// onKeeper marks ctx as a kept read's, off the request path: with the
// keepers' own pool (db.keeper_pool_max) the read takes no request permit
// and runs on that pool.
func onKeeper(ctx context.Context) context.Context { return context.WithValue(ctx, keeperKey{}, true) }

// poolOf is the pool a read of ctx runs on: the status reads' own for a
// status read, the keepers' own for a kept read and the rare reads' own for
// a rare read when there is one, the requests' otherwise.
func (s *Store) poolOf(ctx context.Context) *pgxpool.Pool {
	if s.statusPool != nil && ctx.Value(statusKey{}) != nil {
		return s.statusPool
	}
	if s.rarePool != nil && ctx.Value(rareKey{}) != nil {
		return s.rarePool
	}
	if s.keeperPool != nil && ctx.Value(keeperKey{}) != nil {
		return s.keeperPool
	}
	return s.pool
}

// New wraps an existing pool.
func New(pool *pgxpool.Pool, cfg *config.Config) *Store {
	life, end := context.WithCancel(context.Background())
	s := &Store{
		life: life, endLife: end,
		pool:              pool,
		request:           cfg.Deadline.Request,
		rareQueue:         cfg.DB.RareQueueLen,
		punctualityMaxAge: cfg.DB.PunctualitySnapshotMaxAge,
		stopCandidates:    cfg.Transit.StopCandidates,
		pipelined:         cfg.DB.QueryExecMode == "cache_statement",
		reserve:           cfg.Deadline.Reserve,
		floor:             cfg.DB.StatementTimeoutFloor,
		step:              cfg.DB.StatementTimeoutStep,
		nowFn:             time.Now,
		pace:              realPace,
		log:               slog.Default(),
		connLog:           &connLog{},
		reg:               registerSnapshot{limit: cfg.DB.SnapshotTimeout, ttl: cfg.DB.RegisterSnapshotTTL, staleFor: max(cfg.DB.RegisterSnapshotTTL, cfg.DB.RegisterStaleFor)},
		roads:             roadSnapshot{limit: cfg.DB.SnapshotTimeout, ttl: cfg.DB.RoadSnapshotTTL, staleFor: max(cfg.DB.RoadSnapshotTTL, cfg.DB.RoadStaleFor)},
		// The live map's lines are read and kept with the road shapes
		// (readRoadsAndLands); only how long they answer is their own.
		mapLines:    snapshot[roads.MapLine]{limit: cfg.DB.SnapshotTimeout, staleFor: max(cfg.DB.RoadSnapshotTTL, cfg.DB.RoadStaleFor)},
		related:     snapshot[roadRelated]{limit: cfg.DB.SnapshotTimeout, staleFor: max(cfg.DB.RoadSnapshotTTL, cfg.DB.RoadStaleFor)},
		codes:       snapshot[codePointSet]{limit: cfg.DB.SnapshotTimeout, staleFor: max(cfg.DB.RoadSnapshotTTL, cfg.DB.RoadStaleFor)},
		holders:     feedingSnapshot{limit: cfg.DB.SnapshotTimeout, ttl: cfg.DB.FeedingSnapshotTTL, staleFor: max(cfg.DB.FeedingSnapshotTTL, cfg.DB.FeedingStaleFor)},
		covers:      snapshot[coveredCell]{limit: cfg.DB.SnapshotTimeout, ttl: cfg.DB.CoveredSnapshotTTL, staleFor: max(cfg.DB.CoveredSnapshotTTL, cfg.DB.CoveredStaleFor)},
		refs:        references{ttl: cfg.DB.ReferenceVersionsTTL, gather: cfg.DB.RegisterGather},
		provSnap:    provenanceSnapshots{limit: cfg.DB.SnapshotTimeout, ttl: cfg.DB.ProvenanceSnapshotTTL, staleFor: max(cfg.DB.ProvenanceSnapshotTTL, cfg.DB.ProvenanceStaleFor)},
		freshHeld:   newFreshHeld(cfg.DB.ProvenanceStatusTTL),
		plans:       newPlanHistory(cfg.DB.PlanHistoryCheck),
		sourcesMemo: statusMemo[roadSources]{ttl: cfg.DB.ProvenanceStatusTTL},
		warmConns:   cfg.DB.WarmConnections,
		answersMin:  cfg.Health.AnswersMinPercent,
		frames:      frameCache{freshFor: cfg.DB.MapFrameFreshFor},
		jamChunk:    cfg.DB.LandJamPlaceChunk,
		jamHist:     jamHistory{ttl: cfg.DB.JamHistoryTTL},
		reach: Reach{
			PlaceMaxM:           float64(cfg.Roads.SituationsPlaceMaxM),
			Fuel:                roads.FuelReach{ServiceAreaM: float64(cfg.Roads.FuelServiceAreaM), JunctionM: float64(cfg.Roads.FuelJunctionM)},
			PerAnchor:           cfg.Fuel.MotorwayPerAnchor,
			CarParksPerJunction: cfg.Parking.MotorwayPerJunction,
			FuelNear:            cfg.Fuel.NearMax,
			Compare: energy.Comparison{Kwh: float64(cfg.Charging.CompareKwh), VATPercent: cfg.Charging.CompareVATPercent, MaxAge: cfg.Charging.CompareMaxAge, MaxAhead: cfg.Charging.CompareMaxAhead,
				ACKw: float64(cfg.Charging.CompareACKw), DCKw: float64(cfg.Charging.CompareDCKw)},
			Related: roads.RelatedReach{BranchM: float64(cfg.Roads.RelatedBranchM), LeavesM: float64(cfg.Roads.RelatedLeavesM),
				LeavesAlongM: float64(cfg.Roads.RelatedLeavesAlongM), BridgeM: float64(cfg.Roads.RelatedBridgeM)},
			Lasting: catalogue.LastingRule{Junctions: cfg.Roads.LastingJunctions, Towns: cfg.Roads.LastingTowns,
				MotorwayM: float64(cfg.Roads.LastingMotorwayM), NearM: float64(cfg.Roads.LastingNearM), Nearest: cfg.Roads.LastingNearest},
		},
	}
	if hot, err := warmStatements(cfg.DB.WarmStatements); err == nil {
		s.warmStmts = len(hot)
	}
	s.warm = s.Warm
	return s
}

// Reach are the distances and counts of the store's own reads, settings of
// the service: PlaceMaxM how far from a road reading its Gemeinde is
// looked for (roads.situations_place_max_m); Fuel how far around its
// anchors the motorway fuel card looks (roads.motorway_fuel_*) and
// PerAnchor how many stations it reads around each (fuel.
// motorway_per_anchor); FuelNear the most stations a search around a
// position reads (fuel.near_max); Related the related motorways' rule
// (roads.related_*).
type Reach struct {
	PlaceMaxM float64
	Fuel      roads.FuelReach
	PerAnchor int
	// CarParksPerJunction is how many of OpenStreetMap's car parks are read at
	// each junction of a motorway (parking.motorway_per_junction).
	CarParksPerJunction int
	FuelNear            int
	Compare             energy.Comparison
	Related             roads.RelatedReach
	Lasting             catalogue.LastingRule
}

// Reach answers the store's read settings.
func (s *Store) Reach() Reach { return s.reach }

// Close closes the pools.
func (s *Store) Close() {
	if s.endLife != nil {
		s.endLife()
	}
	s.pool.Close()
	if s.keeperPool != nil {
		s.keeperPool.Close()
	}
	if s.statusPool != nil {
		s.statusPool.Close()
	}
	if s.rarePool != nil {
		s.rarePool.Close()
	}
}

// StatementBudget returns the statement timeout for a read that must finish
// by deadline: the remaining time minus the reserve. ok is false when the
// budget is below the floor, so the read is refused without touching storage.
// An allowed budget is rounded down to a multiple of step and never below the
// floor (db.statement_timeout_step). The refusal is judged on the exact
// budget, so rounding never refuses a read the floor allows.
func StatementBudget(now, deadline time.Time, reserve, floor, step time.Duration) (budget time.Duration, ok bool) {
	budget = deadline.Sub(now) - reserve
	if budget < floor {
		return budget, false
	}
	return max(floor, budget.Truncate(step)), true
}

// Budget is the statement timeout a read started now under ctx would get,
// and whether it reaches db.statement_timeout_floor. A context without a
// deadline is given deadline.request.
func (s *Store) Budget(ctx context.Context) (time.Duration, bool) {
	now := s.nowFn()
	deadline, has := ctx.Deadline()
	if !has {
		deadline = now.Add(s.request)
	}
	return StatementBudget(now, deadline, s.reserve, s.floor, s.step)
}

// Read runs fn in one read-only transaction and answers its error; see
// ReadValue. fn must not write anything the caller reads after Read returns:
// past the deadline it may still be running. A read with a result uses
// ReadValue, which hands the result back only to a caller still waiting.
func (s *Store) Read(ctx context.Context, fn func(context.Context, pgx.Tx) error) error {
	_, err := ReadValue(ctx, s, func(ctx context.Context, tx pgx.Tx) (struct{}, error) {
		return struct{}{}, fn(ctx, tx)
	})
	return err
}

// ReadValue runs fn in one read-only, repeatable-read transaction (one
// snapshot for every statement of fn) bounded by the context's
// deadline (or deadline.request when the context has none) and answers what
// fn returned. The statement timeout is set to the remaining budget, so the
// server stops on its own even if the client-side cancel were lost.
//
// The answer is due at the deadline whatever the connection is doing
// (NFR-PERF-001). When the deadline passes, the driver sends a cancel request
// and abandons the connection only after db.cancel_grace, and both travel the
// same path as the read: on a slow path the read itself would return past
// the deadline. A client that leaves earlier cancels the caller's wait, not
// the read, which keeps its connection. So the read runs on its own goroutine and ReadValue answers
// deadline-exhausted, with the zero T, the moment the context ends. The
// result is handed over through a channel, and only to a caller still
// waiting, so nothing the caller holds is written after ReadValue returns.
// That goroutine abandons the connection and only then gives the permit
// back, so storage is never asked for more than the pool while a cancel is
// still landing (NFR-PERF-002).
//
// With a breaker (WithBreaker), a read it refuses is answered at once with
// ErrUnavailable and never asks storage. An admitted read tells it how the
// read went (verdict) when the read itself ends, on the read's goroutine:
// a read whose caller stopped waiting still counts, once storage has
// answered it or failed to.
func ReadValue[T any](ctx context.Context, s *Store, fn func(context.Context, pgx.Tx) (T, error)) (T, error) {
	var zero T
	if _, has := ctx.Deadline(); !has {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, s.request)
		defer cancel()
	}
	// report tells the breaker how the read went, or, for a trial read
	// that storage answered, hands back what tells it once the pool is
	// warm (warmed): the trial's caller is answered first.
	report := func(stage, error) func() { return nil }
	if s.breaker != nil {
		ticket, err := s.breaker.Allow()
		if err != nil {
			return zero, fmt.Errorf("%w: %w", ErrUnavailable, err)
		}
		report = func(reached stage, err error) func() {
			o := verdict(ctx, reached, err)
			if o == breaker.Success && ticket.Trial() {
				return func() { ticket.Done(s.warmedOnce(ctx, ticket.Generation())) }
			}
			ticket.Done(o)
			return nil
		}
	}
	if _, ok := s.Budget(ctx); !ok {
		report(refused, ErrDeadlineExhausted)
		return zero, ErrDeadlineExhausted
	}
	release := func(bool) {}
	// A kept read on the keepers' own pool waits for no request permit: the
	// keepers' slots (db.kept_reads_at_once) bound it to that pool's size.
	// A status read on the status reads' own pool waits for none either:
	// that pool's size bounds it.
	// A rare read takes a place of the rare reads' gate instead, after the
	// request's permit of any read before it was given back: a rare read
	// past the gate's queue, its key's share or its tier's wait is shed
	// before storage is asked, as a request is, so a burst of them never
	// counts against the breaker.
	switch pool := s.poolOf(ctx); {
	case s.admit != nil && pool == s.pool:
		r, err := s.admit.AcquireRead(ctx)
		if err != nil {
			report(refused, err)
			return zero, shed(ctx, err)
		}
		release = r
	case s.rareGate != nil && pool == s.rarePool:
		r, err := s.rareGate.Acquire(ctx)
		if err != nil {
			report(refused, err)
			return zero, shed(ctx, err)
		}
		release = func(bool) { r() }
	}
	// done is unbuffered and gone is closed by a caller that stops waiting,
	// so exactly one of the two takes the outcome, even when the read ends
	// as the deadline arrives: the caller, or the goroutine itself, which
	// then logs a panic nobody else will see.
	done, gone := make(chan outcome[T]), make(chan struct{})
	// The read's goroutine names each statement as it starts it (run), so a
	// deadline that cuts the read can say which one was running.
	cur := new(atomic.Pointer[string])
	ctx = context.WithValue(ctx, runningKey{}, cur)
	// The read itself ends at the deadline, not when the client leaves: a
	// cancel that does not land within db.cancel_grace makes the driver
	// close the connection, and the pool's next connection prepares and
	// plans each statement anew (on prod the client-gone cancels were most
	// of the reader's connections opened and of its plans). A read whose
	// client left runs to its answer, or to its statement timeout, and
	// keeps its connection; the caller is still answered the moment its
	// context ends.
	dl, _ := ctx.Deadline()
	rctx, cancelRead := context.WithDeadline(context.WithoutCancel(ctx), dl)
	go func() {
		defer cancelRead()
		o := guarded(rctx, s, fn)
		release(answered(ctx, o.reached, o.err))
		after := report(o.reached, o.err)
		select {
		case done <- o:
		case <-gone:
			if o.panic != nil {
				s.log.Error("store: a read panicked after its deadline had passed", "panic", o.panic.Value, "stack", string(o.panic.Stack))
			}
		}
		if after != nil {
			after()
		}
	}()
	select {
	case o := <-done:
		if o.panic != nil {
			panic(o.panic)
		}
		// The statement timeout, set from the deadline less the reserve,
		// usually cuts the statement before the context ends: that cut is
		// the deadline's too.
		if name := cur.Load(); name != nil && deadlineCut(ctx, o.err) {
			admission.NoteCut(ctx, *name)
		}
		return o.value, o.err
	case <-ctx.Done():
		close(gone)
		// A client that went away cancels the context: that is no cut.
		if name := cur.Load(); name != nil && errors.Is(ctx.Err(), context.DeadlineExceeded) {
			admission.NoteCut(ctx, *name)
		}
		return zero, ended(ctx, ctx.Err())
	}
}

// ended is the error of a read whose context ended before it answered:
// ErrClientGone when the context was cancelled (its caller went away),
// ErrDeadlineExhausted when its deadline passed. err is the cause it wraps.
func ended(ctx context.Context, err error) error {
	if errors.Is(ctx.Err(), context.Canceled) {
		return fmt.Errorf("%w: %w", ErrClientGone, err)
	}
	return fmt.Errorf("%w: %w", ErrDeadlineExhausted, err)
}

// deadlineCut reports whether err is a read cut by its deadline: the
// statement timeout (SQLSTATE 57014) or the context's deadline. A canceled
// ctx is not: 57014 also answers a cancel the client's leaving sent.
func deadlineCut(ctx context.Context, err error) bool {
	if errors.Is(ctx.Err(), context.Canceled) {
		return false
	}
	if pgErr, ok := errors.AsType[*pgconn.PgError](err); ok && pgErr.Code == "57014" {
		return true
	}
	return errors.Is(err, context.DeadlineExceeded)
}

// runningKey is the context key of a read's running statement (ReadValue).
type runningKey struct{}

// noteRunning records s as the statement the read under ctx is running.
func noteRunning(ctx context.Context, s stmt) {
	if cur, ok := ctx.Value(runningKey{}).(*atomic.Pointer[string]); ok {
		cur.Store(&s.Name)
	}
}

// ReadPanic is a panic in a read, raised again on the caller's goroutine
// with the stack of the goroutine it happened on, so the server's panic
// handling logs where it happened.
type ReadPanic struct {
	Value any
	Stack []byte
}

func (p *ReadPanic) Error() string { return fmt.Sprintf("%v\n\n%s", p.Value, p.Stack) }

// PanicValue is the value the read panicked with.
func (p *ReadPanic) PanicValue() any { return p.Value }

// StackOf is the stack of the read's goroutine.
func (p *ReadPanic) StackOf() []byte { return p.Stack }

// asReadPanic is p, a recovered panic, as a ReadPanic: itself when a read
// raised it again (ReadValue), else with the stack of the goroutine that
// recovers it.
func asReadPanic(p any) *ReadPanic {
	if rp, ok := p.(*ReadPanic); ok {
		return rp
	}
	return &ReadPanic{Value: p, Stack: debug.Stack()}
}

// outcome is what the read goroutine hands back: the result and error of
// fn, or its panic, and how far the read got towards storage.
type outcome[T any] struct {
	value   T
	err     error
	panic   *ReadPanic
	reached stage
}

// stage is how far a read got towards storage.
type stage int

const (
	refused stage = iota // refused before storage was asked, panicked, or cut while storage answered others: says nothing about it
	begun                // the transaction could not be opened
	opened               // the transaction was opened: storage answered
)

// warming is the warm-up of the breaker's current half-open period: its
// trials share one (warmedOnce).
type warming struct {
	mu  sync.Mutex
	cur *warmFlight
}

// warmFlight is one warm-up: the breaker generation it warms for and, once
// done is closed, its outcome.
type warmFlight struct {
	gen  uint64
	done chan struct{}
	out  breaker.Outcome
}

// warmedOnce is warmed, once for the trials of the breaker generation gen:
// a trial that finds the generation's warm-up running or done takes its
// outcome rather than warming the pool again (db.breaker.half_open_probes
// trials may succeed together). A warm-up that tells nothing (Ignored) is
// not kept, so the generation's next trial warms again.
func (s *Store) warmedOnce(ctx context.Context, gen uint64) breaker.Outcome {
	w := &s.warming
	w.mu.Lock()
	if f := w.cur; f != nil && f.gen == gen {
		w.mu.Unlock()
		<-f.done
		return f.out
	}
	f := &warmFlight{gen: gen, done: make(chan struct{})}
	w.cur = f
	w.mu.Unlock()
	f.out = s.warmed(ctx)
	if f.out == breaker.Ignored {
		w.mu.Lock()
		if w.cur == f {
			w.cur = nil
		}
		w.mu.Unlock()
	}
	close(f.done)
	return f.out
}

// warmed is what a trial read that storage answered tells the breaker,
// once the pool is warm (Warm, within deadline.request): until then the
// breaker stays half-open, so the reads it lets through after it closes
// find every connection open and the statements prepared, not a cold pool
// whose first reads pay connect, prepare and plan (mcp #217).
//   - A warm-up that warmed the pool is a success.
//   - One cut by its bound after it warmed a connection is a success, as
//     far as it got: storage answered, only slowly.
//   - One cut before it warmed any tells nothing: the trial slot goes to
//     another read, which warms again.
//   - One that storage refused (a connection not opened, or lost) is a
//     failure, and the breaker opens again.
//
// The warm-up keeps ctx's values but not its end: it runs after the trial's
// caller is answered, bounded on its own.
//
// Each warm-up is logged with what it warmed, at warn when it failed or was
// cut.
func (s *Store) warmed(ctx context.Context) breaker.Outcome {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), s.request)
	defer cancel()
	start := time.Now()
	w, err := s.warm(ctx)
	cut := ctx.Err() != nil || errors.Is(err, context.DeadlineExceeded)
	o := breaker.Success
	switch {
	case err == nil:
	case cut && w.Conns > 0:
	case cut:
		o = breaker.Ignored
	default:
		o = breaker.Failure
	}
	args := []any{"connections", w.Conns, "statements", w.Stmts, "took", time.Since(start).Round(time.Millisecond), "outcome", outcomeName[o]}
	if err != nil {
		s.log.Warn("store: the pool's warm-up after a repair ended early", append(args, "err", err)...)
	} else {
		s.log.Info("store: the pool is warm after a repair", args...)
	}
	return o
}

// outcomeName names a warm-up's outcome in its log line.
var outcomeName = map[breaker.Outcome]string{breaker.Ignored: "ignored", breaker.Success: "success", breaker.Failure: "failure"}

// Warmth is what a warm-up warmed: the connections every statement was
// prepared on, and how many statements each.
type Warmth struct {
	Conns, Stmts int
}

// Warm opens db.pool_max connections, every one the admitted reads can
// hold, and prepares on each, as soon as it is open and side by side with
// the others, every named statement this process has run: the reads it
// serves, not the whole catalogue. A statement the server refuses to
// prepare (a server error) is left to the read that runs it, which answers
// that error; a connection that cannot be opened or is lost is Warm's
// error, the connections already warmed counted all the same.
func (s *Store) Warm(ctx context.Context) (Warmth, error) {
	return s.open(ctx, int(s.pool.Config().MaxConns), ranList())
}

// open opens n connections, each held until all are, so each acquire opens
// another one, and prepares stmts on each as soon as it is open, side by
// side (Warm, WarmPool).
func (s *Store) open(ctx context.Context, n int, stmts []stmt) (Warmth, error) {
	var (
		wg sync.WaitGroup
		t  tally
	)
	for range n {
		c, err := s.pool.Acquire(ctx)
		if err != nil {
			t.add(fmt.Errorf("store: warm: %w", err), false)
			break
		}
		// Held until every connection is warmed, so each acquire opens
		// another one rather than taking back one already warm.
		defer c.Release()
		wg.Go(func() { t.add(prepareAll(ctx, c.Conn(), stmts, s.log), true) })
	}
	wg.Wait()
	return Warmth{Conns: t.warmed, Stmts: len(stmts)}, errors.Join(t.errs...)
}

// tally counts a warm-up's connections as they are warmed, side by side.
type tally struct {
	mu     sync.Mutex
	warmed int
	errs   []error
}

// add records one step: a connection warmed when err is nil and it was
// one, the error otherwise.
func (t *tally) add(err error, conn bool) {
	t.mu.Lock()
	defer t.mu.Unlock()
	switch {
	case err != nil:
		t.errs = append(t.errs, err)
	case conn:
		t.warmed++
	}
}

// prepareAll prepares stmts on c. A statement the server refuses to
// prepare is not an error of the warm-up (see Warm): the read that runs it
// answers that error. Each refusal is logged at warn, with the statement's
// name, its SQLSTATE and the connection's server process, every time.
func prepareAll(ctx context.Context, c *pgx.Conn, stmts []stmt, log *slog.Logger) error {
	for _, st := range stmts {
		if _, err := c.Prepare(ctx, st.Name, st.SQL); err != nil {
			pgErr, server := errors.AsType[*pgconn.PgError](err)
			if !server {
				return fmt.Errorf("store: warm: %s: %w", st.Name, err)
			}
			log.Warn("store: the server refused to prepare a statement", "statement", st.Name, "sqlstate", pgErr.Code,
				"message", pgErr.Message, "pid", c.PgConn().PID())
		}
	}
	return nil
}

// shed is the error of a read admission refused: its refusal when it was
// shed, ErrClientGone or ErrDeadlineExhausted when its context ended while
// it waited (ended).
func shed(ctx context.Context, err error) error {
	if errors.Is(err, admission.ErrOverloaded) {
		return err
	}
	return ended(ctx, err)
}

// verdict is what a read tells the breaker. A read refused before storage
// was asked tells nothing; one whose transaction could not be opened is a
// failure unless its caller went away. Once the transaction is open,
// storage has answered: only an error that says storage itself is down
// (storageDown) is a failure. A statement that ran out of time, a read shed
// by the shared budget, an error the server raised for one statement and a
// row the code could not decode are storage answering, so a fault confined
// to one request shape never opens the breaker for every other.
func verdict(ctx context.Context, reached stage, err error) breaker.Outcome {
	switch {
	case reached == refused:
		return breaker.Ignored
	case reached == begun && errors.Is(ctx.Err(), context.Canceled):
		return breaker.Ignored
	case reached == begun:
		return breaker.Failure
	case err != nil && ctx.Err() == nil && storageDown(err):
		return breaker.Failure
	default:
		return breaker.Success
	}
}

// answered reports whether storage answered a read: its transaction was
// opened, it ended before its context did, no deadline or statement timeout
// cut it, and storage did not fail under it. Only such a read's time is a
// storage time for the admission's wait estimate (RATE-011): a cut read
// measured its deadline, a failed one the failure.
func answered(ctx context.Context, reached stage, err error) bool {
	if reached != opened || ctx.Err() != nil || err == nil {
		return reached == opened && ctx.Err() == nil
	}
	if errors.Is(err, ErrDeadlineExhausted) || errors.Is(err, context.DeadlineExceeded) || errors.Is(err, context.Canceled) {
		return false
	}
	if pgErr, ok := errors.AsType[*pgconn.PgError](err); ok && pgErr.Code == "57014" { // query_canceled: a statement timeout
		return false
	}
	return !storageDown(err)
}

// storageDown reports whether err says storage itself is unavailable rather
// than that it refused one statement: the connection was lost (an end of
// stream, a closed or failed network connection), or the server answered
// with a SQLSTATE of class 08 (connection exception), 53 (insufficient
// resources), 58 (system error) or XX (internal error), or 57P01 to 57P03
// (the server is shutting down or cannot connect now).
func storageDown(err error) bool {
	if errors.Is(err, context.DeadlineExceeded) || errors.Is(err, context.Canceled) {
		return false // a deadline, which a context error also reports as a network timeout
	}
	if pgErr, ok := errors.AsType[*pgconn.PgError](err); ok {
		return len(pgErr.Code) == 5 && (strings.Contains(" 08 53 58 XX ", " "+pgErr.Code[:2]+" ") || pgErr.Code == "57P01" || pgErr.Code == "57P02" || pgErr.Code == "57P03")
	}
	if errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF) || errors.Is(err, net.ErrClosed) {
		return true
	}
	_, isNet := errors.AsType[net.Error](err)
	return isNet
}

// guarded runs the transaction and turns a panic into an outcome.
func guarded[T any](ctx context.Context, s *Store, fn func(context.Context, pgx.Tx) (T, error)) (o outcome[T]) {
	defer func() {
		if v := recover(); v != nil {
			o = outcome[T]{panic: &ReadPanic{Value: v, Stack: debug.Stack()}}
		}
	}()
	v, reached, err := transact(ctx, s, fn)
	return outcome[T]{value: v, err: err, reached: reached}
}

// ownKeySetting is the transaction's own setting that tells the licence
// envelope's row rule (rowRule) whether the key is one of ViaFrei's own.
const ownKeySetting = "viafrei_api.own_key"

// ownKey is the value of ownKeySetting for the key the context's request is
// answered for: on only for an own key (access.AudienceOf fails closed).
func ownKey(ctx context.Context) string {
	if access.AudienceOf(ctx) == access.AudienceOwn {
		return "on"
	}
	return "off"
}

// rowRule is access.RowPermitted in SQL over the envelope columns of the
// contract view aliased %[1]s: a withheld row is never read, and a row for
// ViaFrei's own keys only for an own key. A missing setting reads as not own.
const rowRule = `%[1]s.display_class <> 'withhold' and (%[1]s.audience = 'public' or ` + ownKeyOn + `)`

// ownKeyOn is true when ownKeySetting is on and false otherwise, never null:
// transact sets it in the round trip that opens each read's transaction, so
// every read has it, but on a connection that never had it the setting reads
// null, and a rule that takes null for "no rule matches" (sourceRuled) would
// give ViaFrei's own families away. Missing means not own.
const ownKeyOn = `coalesce(current_setting('` + ownKeySetting + `', true), 'off') = 'on'`

// strategiesSetting is the transaction's own setting that names the sources
// whose rows are switched strategies, comma-separated (answers.Facts.Strategy):
// what they publish is a recommendation, never a restriction.
const strategiesSetting = "viafrei_api.strategies"

// sourceWord is a source's name as a setting may carry it.
var sourceWord = regexp.MustCompile(`^[A-Za-z0-9_-]+$`)

// strategies is the value of strategiesSetting.
func strategies() string {
	set := answers.Current()
	if k := keptStrategies.Load(); k != nil && k.of == set {
		return k.value
	}
	k := &strategiesOf{of: set, value: strings.Join(slices.DeleteFunc(roads.StrategyFamilies(), func(f string) bool { return !sourceWord.MatchString(f) }), ",")}
	keptStrategies.Store(k)
	return k.value
}

// strategiesOf is the value of the set the sources are answered by, which
// every read asks for; keptStrategies the last one worked out.
type strategiesOf struct {
	of    *answers.Set
	value string
}

var keptStrategies atomic.Pointer[strategiesOf]

// recommended is whether the traffic message e is a strategy its source
// switched (roads.StrategyEventTypes of a source of strategiesSetting). Without
// the setting none is.
const recommended = `(e.source_feed = any((select string_to_array(current_setting('` + strategiesSetting + `', true), ','))::text[])
                    and e.event_type = any(array['generalNetworkManagement', 'reroutingManagement', 'reroutingManagementEnhanced']))`

// permitted is rowRule over the view aliased alias.
func permitted(alias string) string { return fmt.Sprintf(rowRule, alias) }

// held is rowRule and heldRule over the view aliased alias.
func held(alias string) string { return permitted(alias) + " and " + fmt.Sprintf(heldRule, alias) }

// heldRule is the hold of access.RowPermitted, on a view that carries a hold
// reason: a held row is never read.
const heldRule = `%[1]s.hold_reason is null`

// ReadSettings are the plan settings every read transaction starts with
// (transact), and the ones the plan proofs set before they plan a
// statement (the parity, the platformless statements), so a proof plans as
// a read does.
//
// JIT is off (see transact). Parallel query is off: a parallel plan starts
// worker backends under the same role and application name beside the
// pooled connection, so one connection would hold up to 1 +
// max_parallel_workers_per_gather backends and db.pool_max would no longer
// bound what the API holds on storage (NFR-CAP-002). The reader role's own
// settings in the platform's database do not turn it off. The API sets it
// here rather than waiting for the role to carry it: it ships with the
// statements it changes the plans of, in this repository's release, and
// its tests (TestReadsStartNoParallelWorkers) hold it, on every database
// the API is pointed at, whatever its role settings say. A role setting in
// viafrei-database would be a second guard, never a replacement.
const ReadSettings = "set local jit = " + jitSetting + "; set local max_parallel_workers_per_gather = " + parallelSetting

// jitSetting and parallelSetting are the values of ReadSettings, which a read
// sets by setRead.
const (
	jitSetting      = "off"
	parallelSetting = "0"
)

// transact runs fn in one read-only transaction whose statement timeout is
// what is left of the budget, and says how far it got towards storage.
func transact[T any](ctx context.Context, s *Store, fn func(context.Context, pgx.Tx) (T, error)) (v T, reached stage, err error) {
	// The wait for a permit spent part of the budget: what is left is the
	// statement timeout.
	budget, ok := s.Budget(ctx)
	if !ok {
		return v, refused, ErrDeadlineExhausted
	}
	if s.life != nil {
		// A read nobody's request bounds (snapshot.join) ends with the store.
		var end context.CancelFunc
		ctx, end = context.WithCancel(ctx)
		defer end()
		defer context.AfterFunc(s.life, end)() //nolint:contextcheck // the store's life ends the read too; ctx still derives from the caller's
	}
	pool := s.poolOf(ctx)
	conn, err := pool.Acquire(ctx)
	if err != nil {
		// A wait behind the service's own status reads says nothing of storage.
		if at := pool.Stat(); pool == s.statusPool && ctx.Err() != nil && at.AcquiredConns() >= at.MaxConns() {
			return v, refused, classify(ctx, err)
		}
		return v, begun, classify(ctx, err)
	}
	// The transaction is begun with the read's first statement (readTx), and
	// its settings are set with it: the statement timeout, whether the key is
	// an own key, the switched strategies and the family rulings. JIT
	// compilation is off: a read answers within deadline.request, and a plan
	// whose estimate crosses jit_above_cost (PostGIS functions are costed
	// high, so a corridor read over a few rows does) spent over two seconds
	// compiling for a millisecond of execution, so the read ran out of its
	// deadline before it started. Parallel query is off (ReadSettings).
	tx := &readTx{conn: conn, pipelined: s.pipelined, settings: []any{strconv.FormatInt(budget.Milliseconds(), 10), ownKey(ctx), strategies(), s.rulings(ctx)}}
	defer func() { _ = tx.Rollback(context.WithoutCancel(ctx)) }()
	heard := s.heard.Load()
	if err = s.begin(ctx, tx, txPrepared{tx}, tx.Conn().PgConn().CustomData()); err == nil {
		if v, err = fn(ctx, tx); err != nil {
			err = classify(ctx, err)
		}
	}
	// A read that never began its transaction, for it asked nothing or its
	// first statement did not go out, learns here whether storage answers.
	if tx.Tx == nil {
		// The answers to a message sent together come together, so a deadline
		// that comes before them does not say whether the begin was taken.
		// The server cuts a statement before the read's deadline, so silence
		// past it is a storage that does not answer, unless it answered
		// another read meanwhile.
		if err != nil && ctx.Err() != nil && s.heard.Load() != heard {
			return v, refused, err
		}
		if _, oerr := tx.open(ctx); oerr != nil {
			return v, begun, cmp.Or(err, classify(ctx, oerr))
		}
	}
	s.heard.Add(1)
	if err != nil {
		return v, opened, err
	}
	if err := tx.Commit(ctx); err != nil {
		return v, opened, classify(ctx, err)
	}
	return v, opened, nil
}

// takeSlot holds a slot of the shared budget for tx (NFR-CAP-002). A read
// that had to wait for its slot gets the statement timeout set again to
// what is left of its budget.
// begin is what a read does before its statements: it takes a slot of the
// shared budget, when there is one, and a connection due renews its
// drifted plans (planHistory); data is the connection's custom data.
func (s *Store) begin(ctx context.Context, tx slotTx, c prepared, data map[string]any) error {
	if s.budget.Slots > 0 {
		if err := s.takeSlot(ctx, tx); err != nil {
			return err
		}
	}
	if _, err := s.plans.renew(ctx, c, data, s.nowFn(), settles); err != nil {
		return classify(ctx, err)
	}
	return nil
}

func (s *Store) takeSlot(ctx context.Context, tx slotTx) error {
	waited, err := s.budget.take(ctx, tx, admission.SlotTierOf(ctx), s.nowFn, s.pace)
	if errors.Is(err, admission.ErrOverloaded) {
		return err
	}
	if err != nil {
		return classify(ctx, err)
	}
	if !waited {
		return nil
	}
	budget, ok := s.Budget(ctx)
	if !ok {
		return ErrDeadlineExhausted
	}
	if _, err := tx.Exec(ctx, "select set_config('statement_timeout', $1, true)", strconv.FormatInt(budget.Milliseconds(), 10)); err != nil {
		return classify(ctx, err)
	}
	return nil
}

// IsDeadline reports whether err means the request budget ran out.
func IsDeadline(err error) bool { return errors.Is(err, ErrDeadlineExhausted) }

// IsClientGone reports whether err means the request's caller went away.
func IsClientGone(err error) bool { return errors.Is(err, ErrClientGone) }

// storageAnswers is the readiness read: storage answers a statement.
var storageAnswers = named("api_storage_answers", `select true`)

// ContractVersion implements health.ContractReader: once storage answers,
// the read-contract version is the one this build carries
// (dbcontract.ContractVersion). The statements read the platform's tables,
// whose release database.pin names, so the database publishes no version
// of its own to compare.
func (s *Store) ContractVersion(ctx context.Context) (string, error) {
	return ReadValue(ctx, s, func(ctx context.Context, tx pgx.Tx) (string, error) {
		var ok bool
		err := runRow(ctx, tx, storageAnswers).Scan(&ok)
		return dbcontract.ContractVersion, err
	})
}

func classify(ctx context.Context, err error) error {
	if ctx.Err() != nil || errors.Is(err, context.DeadlineExceeded) {
		return ended(ctx, err)
	}
	var pgErr *pgconn.PgError
	if errors.As(err, &pgErr) && pgErr.Code == "57014" { // query_canceled: the statement timeout fired
		return fmt.Errorf("%w: %w", ErrDeadlineExhausted, err)
	}
	return fmt.Errorf("%w: %w", ErrUnavailable, err)
}
