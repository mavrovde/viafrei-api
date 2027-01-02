// Package config is the single declaration of every tunable of the service
// (CFG-001). The Config struct IS the declaration: each leaf field carries its
// key (koanf tag), default, bounds (validate tag), description and whether it
// is a secret. Loading layers defaults, an optional YAML file and environment
// variables; validation refuses unknown keys, out-of-bounds values and
// cross-field violations, listing every violation (CFG-003).
//
// This is the only package allowed to spell a duration literal; a lint test
// enforces that (DEV-043).
package config

import (
	"time"
	// The zone database is built in, so quota.reset_tz resolves in an image
	// without one (the distroless runtime image ships none).
	_ "time/tzdata"
)

// EnvPrefix is the prefix of every environment variable the service reads.
const EnvPrefix = "VFAPI_"

// FileEnv names the environment variable holding the optional YAML file path.
const FileEnv = EnvPrefix + "CONFIG_FILE"

// Config is the complete configuration of the service.
type Config struct {
	Server      Server      `koanf:"server"`
	HTTP        HTTP        `koanf:"http"`
	DB          DB          `koanf:"db"`
	Deadline    Deadline    `koanf:"deadline"`
	Contract    Contract    `koanf:"contract"`
	Health      Health      `koanf:"health"`
	Log         Log         `koanf:"log"`
	Docs        Docs        `koanf:"docs"`
	Endpoints   Endpoints   `koanf:"endpoints"`
	Access      Access      `koanf:"access"`
	Auth        Auth        `koanf:"auth"`
	Audit       Audit       `koanf:"audit"`
	Sources     Sources     `koanf:"sources"`
	Geo         Geo         `koanf:"geo"`
	Pagination  Pagination  `koanf:"pagination"`
	Charging    Charging    `koanf:"charging"`
	Fuel        Fuel        `koanf:"fuel"`
	Parking     Parking     `koanf:"parking"`
	Refresh     Refresh     `koanf:"refresh"`
	Compose     Compose     `koanf:"compose"`
	Roads       Roads       `koanf:"roads"`
	Transit     Transit     `koanf:"transit"`
	Weather     Weather     `koanf:"weather"`
	Translation Translation `koanf:"translation"`
	RateLimit   RateLimit   `koanf:"ratelimit"`
	Quota       Quota       `koanf:"quota"`
	Tiers       Tiers       `koanf:"tiers"`
	Admission   Admission   `koanf:"admission"`
	Breaker     Breaker     `koanf:"breaker"`
	Metering    Metering    `koanf:"metering"`
	Ops         Ops         `koanf:"ops"`
	Cache       Cache       `koanf:"cache"`
	Admin       Admin       `koanf:"admin"`
	Callers     Callers     `koanf:"callers"`
	Clock       Clock       `koanf:"clock"`
	Spot        Spot        `koanf:"spot"`
	Pages       Pages       `koanf:"pages"`
}

// Server holds the public HTTP listener settings.
type Server struct {
	ListenAddr        string        `koanf:"listen_addr" default:"localhost:8080" validate:"required,hostname_port" desc:"Address of the public listener, host:port. Behind the TLS edge in production."`
	PublicBaseURL     string        `koanf:"public_base_url" default:"https://api.viafrei.de" validate:"required,url,startswith=https://" desc:"Absolute base URL used in links, problem type URIs and the OpenAPI servers entry. https only."`
	ReadHeaderTimeout time.Duration `koanf:"read_header_timeout" default:"2s" validate:"min=100ms,max=300s" desc:"Time allowed to read the request headers."`
	ReadTimeout       time.Duration `koanf:"read_timeout" default:"5s" validate:"min=100ms,max=300s" desc:"Time allowed to read the whole request."`
	WriteTimeout      time.Duration `koanf:"write_timeout" default:"5s" validate:"min=100ms,max=300s" desc:"Time allowed to write the response."`
	IdleTimeout       time.Duration `koanf:"idle_timeout" default:"60s" validate:"min=100ms,max=300s" desc:"Time an idle keep-alive connection is kept open."`
	MaxHeaderBytes    int           `koanf:"max_header_bytes" default:"16384" validate:"min=4096,max=1048576" desc:"Largest accepted request header block, in bytes (431 above)."`
	MaxURIBytes       int           `koanf:"max_uri_bytes" default:"8192" validate:"min=2048,max=65536" desc:"Longest accepted request URI, in bytes (414 above)."`
	ShutdownGrace     time.Duration `koanf:"shutdown_grace" default:"10s" validate:"min=1s,max=60s" desc:"Time in-flight requests get to finish on shutdown; the final metering flush runs after it."`
	TrustedProxies    []string      `koanf:"trusted_proxies" default:"" validate:"dive,cidr" desc:"Networks (CIDR) of the reverse proxies whose X-Forwarded-For header is believed; the client address is then the nearest address in that header outside these networks. Empty: the immediate peer is the client (RATE-001). Comma-separated in the environment."`
}

// HTTP holds the response-header settings (NFR-SEC-001).
type HTTP struct {
	HSTSMaxAge       time.Duration `koanf:"hsts_max_age" default:"8760h" validate:"min=0s,max=17520h" desc:"max-age of Strict-Transport-Security on every answer, sent in whole seconds; 0s sends max-age=0, which tells browsers to forget the policy."`
	CompressMinBytes int           `koanf:"compress_min_bytes" default:"1024" validate:"min=0,max=1048576" desc:"Smallest answer body, in bytes, that is compressed (br or gzip, as the client accepts); 0 compresses every body."`
	CompressLevel    int           `koanf:"compress_level" default:"5" validate:"min=1,max=9" desc:"Compression level of br and gzip, from 1 (fastest) to 9 (smallest)."`
}

// DB holds the storage settings of the read-only role.
type DB struct {
	URL                       Secret        `koanf:"url" secret:"true" desc:"Connection URL of the service's read-only role. Required to serve. Secret: environment or *_FILE only."`
	PoolMax                   int           `koanf:"pool_max" default:"4" validate:"min=1,max=64" desc:"Largest number of pooled connections of the requests, db.rare_pool_max of them in the rare reads' own pool and the rest in the requests' pool, whose size is the admission permits (RATE-008). More than db.rare_pool_max. Together with db.keeper_pool_max and db.status_pool_max, at most half of db.reader_connection_limit, so a rollout's two pods fit in it."`
	RarePoolMax               int           `koanf:"rare_pool_max" default:"1" validate:"min=1,max=4" desc:"Connections of the rare reads' own pool (#338), taken out of db.pool_max (the requests' pool keeps the rest, at least one): an area's punctuality, current and previous window, read a few times a minute, runs on one of them with no request permit, so each such statement reaches the plan its connection settles on after five runs, where spread over every connection of the requests' pool each run was one of a connection's first five, every one planned (41 plans of 37 calls on prod, 2026-12-19). It counts in db.pool_max, so the connections the boot check holds to half of db.reader_connection_limit are the same."`
	RareQueueLen              int           `koanf:"rare_queue_len" default:"4" validate:"min=0,max=64" desc:"Rare reads (db.rare_pool_max) that may wait at once for a connection of their own pool, each no longer than its tier's tiers.*.queue_max_wait; one more, one past its key's share (tiers.per_key_inflight) or one past its wait is shed with 429 before storage is asked, so a burst never counts against the breaker. 0 sheds every rare read that finds the pool busy."`
	PunctualitySnapshotMaxAge time.Duration `koanf:"punctuality_snapshot_max_age" default:"180s" validate:"min=120s,max=30m" desc:"The oldest snapshot of the areas' punctuality (domains.transit_punctuality, which the platform writes once a minute, #507) an area's answer reads figures from. An older one, or none, answers the area with no punctuality figures, as an area with none, logs the snapshot's age, and fails the readiness detail punctuality_snapshot (the instance stays ready). At least two of the platform's one-minute refreshes, so one late run never blanks the figures."`
	KeeperPoolMax             int           `koanf:"keeper_pool_max" default:"2" validate:"min=0,max=16" desc:"Connections of the keepers' own pool (#338): every kept read the keepers run off the request path (db.kept_refresh_at, db.kept_motorway_refresh_at) runs on one of them, never on a request's connection and with no request permit, so each such statement keeps its plans on these few connections, which run it once a minute, and settles on its generic plan, where spread over db.pool_max connections it ran each one's first five runs, every one planned. Together with db.pool_max, at most half of db.reader_connection_limit, so a rollout's two pods fit in it. 0 runs the kept reads on the request pool under a request permit, as before."`
	StatusPoolMax             int           `koanf:"status_pool_max" default:"2" validate:"min=0,max=4" desc:"Connections of the status reads' own pool (#339): the freshness versions read (every cache.versions_ttl), the read of the families' data status, the background reads of the source register (its probe every register_snapshot_ttl) and of the attribution half of the provenance (its probe every provenance_snapshot_ttl) run on one of them, never on a request's connection and with no request permit, so a read run only every few minutes (a register or attribution read once its rows moved or reference_versions_ttl is over) keeps its plan on these few long-lived connections, where on the request pool it was planned at its every run; a read of the register or the attribution that requests wait for (a first ask, a snapshot past its stale bound) runs here too, one at a time and with no permit; only with the snapshot off (register_snapshot_ttl or provenance_snapshot_ttl 0s) does each request read on the request pool under its own. Two by default, so that one slow read does not hold up the others. Bound: such a few-minute read holds a status connection for about 40 to 175 ms (prod, 2026-12), and the versions read, started a tenth of cache.versions_ttl (250 ms at 2.5 s) less its own time before the last one is as old as the TTL, lands in time while that hold stays under the margin; a longer hold makes requests read the versions themselves once the kept read is TTL old (the TTL plus one read still bounds a change). Each autoanalyse of a status table ends every connection's cached plan of those statements, and on the request pool each connection then planned them again at its next run of them (about 20 ms each): here only these few do. Together with db.pool_max and db.keeper_pool_max, at most half of db.reader_connection_limit, so a rollout's two pods fit in it. 0 runs them on the request pool, as before."`
	ReaderConnectionLimit     int           `koanf:"reader_connection_limit" default:"16" validate:"min=1,max=1000" desc:"The connection limit the database gives the service's read-only role, as the database release deploying it sets it: twice db.pool_max plus db.keeper_pool_max plus db.status_pool_max must fit in it: a second pod runs while a rollout replaces the first."`
	PoolMin                   int           `koanf:"pool_min" default:"1" validate:"min=0,max=64" desc:"Connections of the requests' pool kept open when idle. At most db.pool_max less db.rare_pool_max."`
	ConnectTimeout            time.Duration `koanf:"connect_timeout" default:"2s" validate:"min=100ms,max=30s" desc:"Time allowed to open one connection."`
	MaxConnLifetime           time.Duration `koanf:"max_conn_lifetime" default:"12h" validate:"min=1m,max=24h" desc:"A connection older than this is closed after use, and its prepared statements with it: the next connection plans each statement afresh until the plan cache settles, which takes five runs of a statement on that connection. A statement asked a few dozen times an hour over the pool reaches five runs on a connection only when the connection lives for hours. Never longer than max_conn_idle."`
	MaxConnIdle               time.Duration `koanf:"max_conn_idle" default:"12h" validate:"min=10s,max=24h" desc:"An idle connection older than this is closed. Never shorter than max_conn_lifetime: a connection closed sooner takes its prepared statements and their settled plans with it, and the off-request snapshot reads (every 5 to 10 minutes) would each land on a new connection and be planned again."`
	StatementTimeoutFloor     time.Duration `koanf:"statement_timeout_floor" default:"50ms" validate:"min=10ms,max=1s" desc:"Smallest useful remaining budget; below it a read is refused without touching storage."`
	StatementTimeoutStep      time.Duration `koanf:"statement_timeout_step" default:"100ms" validate:"min=1ms,max=1s" desc:"A read's statement timeout is its remaining budget rounded down to a multiple of this, and never below db.statement_timeout_floor."`
	CancelGrace               time.Duration `koanf:"cancel_grace" default:"100ms" validate:"min=10ms,max=1s" desc:"Time a cancel request gets to land before the connection is abandoned."`
	ApplicationName           string        `koanf:"application_name" default:"viafrei-api" validate:"required,max=63" desc:"application_name reported to the database."`
	QueryExecMode             string        `koanf:"query_exec_mode" default:"cache_statement" validate:"oneof=cache_statement cache_describe describe_exec exec simple_protocol" desc:"How statements are sent: cache_statement prepares each statement once per connection and reuses it; the others are the driver's fallbacks for a pooler that cannot keep prepared statements."`
	StatementCacheCapacity    int           `koanf:"statement_cache_capacity" default:"480" validate:"min=1,max=4096" desc:"Prepared statements (or descriptions) cached per connection under cache_statement and cache_describe."`
	WarmConnections           int           `koanf:"warm_connections" default:"0" validate:"min=0,max=64" desc:"Connections the instance opens before it is ready, each with db.warm_statements prepared, so the first requests find them open: 0 opens every one of the requests' pool (db.pool_max less db.rare_pool_max). At most that many."`
	WarmStatements            []string      `koanf:"warm_statements" default:"" validate:"max=256" desc:"The named statements every new connection prepares as it opens, so no request pays their parse and analysis: empty prepares the place page's (the statements of listPlaceCards' cards and the sources' provenance). A name that is not a statement of the service refuses boot. Comma-separated in the environment."`
	RegisterSnapshotTTL       time.Duration `koanf:"register_snapshot_ttl" default:"1s" validate:"min=0s,max=10s" desc:"How often the source register (the licence terms and holds of every family) is read again off the request path; requests answer from the last read. A change of terms or a hold reaches answers within this plus one read. 0s reads it on every request."`
	RegisterStaleFor          time.Duration `koanf:"register_stale_for" default:"5s" validate:"min=1s,max=60s" desc:"How long the last register read still answers while the next reads fail; past it requests wait for the one read in progress (snapshot_timeout) and fail if that fails. It is the bound of a hold or a change of terms while storage fails. The kept outcome of the source rules (kept_family_rulings) and the held reads around a place are used no longer after the newest freshness versions read either. Never shorter than register_snapshot_ttl."`
	RegisterGather            time.Duration `koanf:"register_gather" default:"10s" validate:"min=0s,max=60s" desc:"The least time between two reads of which kinds of rows each source has, by which an answer finds a new source, while the register keeps changing, as when a loader writes every source: the first change after a quiet time is followed at once, those after it together once the last read is this old. The terms, the holds and the fingerprint of the register are never gathered. 0s follows each."`
	SnapshotTimeout           time.Duration `koanf:"snapshot_timeout" default:"8s" validate:"min=1s,max=60s" desc:"The bound of one read that all requests share (the register, a language's attribution, the motorways' shapes, the families of each dataset, the covered areas), its own and no request's: a request waits for it no longer than its deadline, and one that leaves does not end it; the shutdown does, after server.shutdown_grace. One of a kind runs at a time, whatever fails."`
	ProvenanceSnapshotTTL     time.Duration `koanf:"provenance_snapshot_ttl" default:"2s" validate:"min=0s,max=10s" desc:"How often the attribution of every family in a language (its publisher, attribution text, licence and links, the register's cadence and its notes: the register's rows, never the status of the data) is read again off the request path, one check per language asked so far: the row versions of the tables it is read from are probed (about 1 ms), and the attribution itself is read again only when one of them changed or the last read is reference_versions_ttl old, otherwise the last read stands; the provenance reads answer it from the last read, so no request waits for it (a language's first ask reads it once). Every provenance read still reads the status of the data of the families it credits (the instant their data last changed, their last confirmation, their version and the status interval) on its own. A change of a family's attribution or notes reaches answers within this plus one read, as a change of its terms does (register_snapshot_ttl). 0s reads the whole provenance in one statement on every read."`
	ProvenanceStaleFor        time.Duration `koanf:"provenance_stale_for" default:"5s" validate:"min=1s,max=60s" desc:"How long the last read of a language's attribution (provenance_snapshot_ttl) still answers while the background reads fail; past it requests wait for the one read in progress (snapshot_timeout) and fail if that fails. Never shorter than provenance_snapshot_ttl."`
	ProvenanceStatusTTL       time.Duration `koanf:"provenance_status_ttl" default:"2s" validate:"min=0s,max=10s" desc:"How long one read of the status of the data of the families (the instant its data last changed, its last confirmation, its version and the status interval) answers the provenance reads. An answer the cache read freshness versions for takes each family's status from that versions read itself (cache.versions_ttl, one statement of every family's status), so the database reads none for it and the status is the one its tag was read with; a request the cache read no versions for takes it from the service's newest versions read while that is younger than this interval, so the database reads the status at most once per versions read whatever the request rate. A family whose status the versions do not hold whole (more than one status row) is read, held in the instance's memory per family for this interval under the same versions (one statement reads every family a request misses, one such read at a time). It is also how long a read of a set of families answers the road lamps' and situations' sources that credit the same set, kept per set under the same versions; the reads made without versions (the keepers', and those of a request whose answer is not cached) share a read of their own, so the source times they state can be older by up to this interval. A read older than this is dropped as the next is kept. 0s reads the status on every read."`
	RoadSnapshotTTL           time.Duration `koanf:"road_snapshot_ttl" default:"5m" validate:"min=0s,max=1h" desc:"How often every motorway's length, Länder and line (derived per read from the BASt location code list, milliseconds a road), and the Länder of its junctions (one read a road), are read again off the request path; the motorway list, its Land filter, one motorway's exits, the parking along a motorway and every motorway answer's own record of its road (its length and Länder, read on each motorway request) answer from the last read. A reloaded location code list or road register reaches answers within this plus one read. 0s reads them on every request."`
	RoadStaleFor              time.Duration `koanf:"road_stale_for" default:"1h" validate:"min=1s,max=24h" desc:"How long the last read of the motorways' length, Länder and line, and of their junctions' Länder, still answers while the next reads fail; past it a request reads them itself (the junction Länder inside its own read), and fails if that fails. Never shorter than road_snapshot_ttl."`
	ReferenceVersionsTTL      time.Duration `koanf:"reference_versions_ttl" default:"5m" validate:"min=0s,max=1h" desc:"How long the fingerprints of the source register, of the road lamp's reference rows and of the curated rules, which end a cached answer when those rows change, are reused. Every freshness versions read (cache.versions_ttl) checks the row versions of the register's, the coverage's and the rules' tables, never their content, and reads the fingerprints again when one changed; the location code list and the gazetteer the junctions' Länder are derived from, too large to check each time, and the sources registered outside the catalogue, end cached answers within this plus one read when they change. The same bound applies to the attribution half of the provenance (provenance_snapshot_ttl): while the row versions of the tables it is read from stay, its last read is reused for up to this long. 0s reads the fingerprints on every versions read, and the attribution on every renewal."`
	FeedingSnapshotTTL        time.Duration `koanf:"feeding_snapshot_ttl" default:"10m" validate:"min=0s,max=1h" desc:"How often the families holding rows in each dataset an answer reads (fuel stations, zones, lorry rules, speed cameras, weather warnings, service alerts, sharing, road events) are read again, off the request path. An empty answer credits these, as the platform's tools credit their own sources, not every family of the domain. 0s reads them on every empty answer."`
	FeedingStaleFor           time.Duration `koanf:"feeding_stale_for" default:"1h" validate:"min=1s,max=24h" desc:"How long the last read of the families of each dataset still answers while the next reads fail; past it a request reads them itself. Also how long ago a dataset may have been counted (control.family_holdings_datasets.checked_at) for its holdings to answer; past it its rows answer."`
	CoveredSnapshotTTL        time.Duration `koanf:"covered_snapshot_ttl" default:"10m" validate:"min=0s,max=1h" desc:"How often the areas that hold measured city streets, counting sites and coach stops are read again, off the request path: listCityTraffic and listCoachDepartures ask storage only where one may lie within the radius, so elsewhere they take no permit. A city whose streets are new is answered after at most this long. 0s keeps no areas and asks storage everywhere."`
	CoveredStaleFor           time.Duration `koanf:"covered_stale_for" default:"1h" validate:"min=1s,max=24h" desc:"How long the last read of the areas (covered_snapshot_ttl) is trusted while the next reads fail; past it, and before the first read, storage is asked everywhere."`
	KeptRefreshAt             time.Duration `koanf:"kept_refresh_at" default:"60s" validate:"min=0s,max=10m" desc:"How often each kept read is read again off the request path: the site's Land questions (a Land's motorway situations, jams, roadworks of the next seven days, closures in force a day or more, and its index row; one read per Land, family set and audience, and one for the whole country, de, which also keeps the News page's long closures: every road class, closures in force whose stated end lies a day or more ahead), each domain of the national picture, the affected stations, the exit catalogue's rows (#357; answered only on the Berlin day of their read), the stop catalogue (on its own cadence, kept_stops_refresh_at), the motorway catalogue (one read per list asked), its lamps (per road set), the Länder's service alerts (one read for every Land; a message whose end has passed since is left out), the tiles of Germany now (one read per tile), every motorway's switched strategies and plans (one read of all roads per family set, for the motorways near a place and a motorway's plans; their sources change them every 15 minutes at the most), the roads the city roadworks name (whether a road exists, and how many are on it) and the open ones among them (a road's situations), and the provenance of the families those answers credit (per language), per family set and audience asked within kept_idle. A request answers from the last read, as of that read (an answer is never newer than its provenance's read), and never reads a kept key itself. Every keeper shares kept_reads_at_once slots: the reads of one round queue for them, so a round that needs more than this many slot-seconds is logged as lagging and its answers age by the wait. A kept answer is at most this plus one read old, plus that wait. 0s keeps nothing: every such question is read on its request, and no start lap runs; the whole lists among them (the exits, the stops, and the lasting roads of the catalogue kind roads and of getRoadFacts) take seconds then, past the 500 ms an answer may take, so 0s is for tests and development alone."`
	KeptStaleFor              time.Duration `koanf:"kept_stale_for" default:"5m" validate:"min=1s,max=1h" desc:"How long a kept read still answers while the next reads fail; past it the questions it answered are read on their requests again. Never shorter than kept_refresh_at."`
	KeptMotorwayRefreshAt     time.Duration `koanf:"kept_motorway_refresh_at" default:"300s" validate:"min=1s,max=1h" desc:"How often each kept read of one motorway's page is read again off the request path, in place of kept_refresh_at: its situations (the conditions' read of the whole road, both directions, the first page), the towns along it, its crossings, the charging along it and its row of the motorway list, per road, family set and audience asked within kept_idle. The default is the platform's motorway page's own cadence, the road operator's sweep: about 130 motorways times five reads would not fit kept_reads_at_once every kept_refresh_at. A road is kept from its first question on; until its first kept read answers, a question is read on its request. A kept answer is as of its read. Needs kept_refresh_at above 0s."`
	KeptMotorwayStaleFor      time.Duration `koanf:"kept_motorway_stale_for" default:"600s" validate:"min=1s,max=2h" desc:"How long a kept read of a motorway's page (kept_motorway_refresh_at) still answers while the next reads fail; past it the question is read on its request again. The default is the platform's motorway page's own: two sweeps. Never shorter than kept_motorway_refresh_at."`
	KeptStopsRefreshAt        time.Duration `koanf:"kept_stops_refresh_at" default:"1h" validate:"min=1m,max=24h" desc:"How often the stop catalogue (the catalogue kind stops: the stop pages around every station page, one read per family set and audience) is read again off the request path, in place of kept_refresh_at. Its one read is the whole list (5.8 s on prod, 2026-12-21) and it changes with the stop data alone, a few times a day, so the default is hourly. A sitemap is asked rarely, so it stays kept while it can answer (kept_stops_stale_for), however long kept_idle is. Until its first kept read answers, a question is read on its request. Needs kept_refresh_at above 0s."`
	KeptStopsStaleFor         time.Duration `koanf:"kept_stops_stale_for" default:"3h" validate:"min=1m,max=48h" desc:"How long the kept stop catalogue (kept_stops_refresh_at) still answers while the next reads fail; past it the question is read on its request again. Never shorter than kept_stops_refresh_at."`
	KeptStopsTimeout          time.Duration `koanf:"kept_stops_timeout" default:"30s" validate:"min=1s,max=5m" desc:"The bound of one kept read of the stop catalogue (kept_stops_refresh_at), in place of kept_timeout: its one read is the whole list, 5.5 s warm and 9.1 s cold on prod (2026-12-21), past kept_timeout, and it runs off the request path on the keepers' own connections, so no request waits for it."`
	KeptRoadsRefreshAt        time.Duration `koanf:"kept_roads_refresh_at" default:"24h" validate:"min=1m,max=168h" desc:"How often the roads that hold something lasting (the permanent of the catalogue kind roads and of getRoadFacts; roads.lasting_*) are read again off the request path, in place of kept_refresh_at: one read for each kind of road (B, L, S) over the location-code list, the Gemeinden and the stored messages, the same for every key. They change with the road network and with the roads a message is first stored on, so the default is once a day. Until each kind was read once after a start, listCatalogue answers the kind roads with 503 not-ready and a Retry-After, never without permanent. Needs kept_refresh_at above 0s; without it they are read on the request."`
	KeptRoadsStaleFor         time.Duration `koanf:"kept_roads_stale_for" default:"168h" validate:"min=1m,max=720h" desc:"How long the lasting roads (kept_roads_refresh_at) still answer while the next reads fail; past it the catalogue kind roads answers 503 not-ready until a read succeeds. Never shorter than kept_roads_refresh_at."`
	KeptRoadsTimeout          time.Duration `koanf:"kept_roads_timeout" default:"30s" validate:"min=1s,max=5m" desc:"The bound of the read of one kind of road (kept_roads_refresh_at), in place of kept_timeout: each looks up the nearest Gemeinde of up to 13,000 points, a few seconds on prod, on the keepers' own connections, so no request waits for it."`
	KeptRoadsLeastPercent     int           `koanf:"kept_roads_least_percent" default:"90" validate:"min=0,max=100" desc:"How many percent of the lasting roads held of a kind of road (B, L, S) the next read (kept_roads_refresh_at) must give to replace them, 90 by default; 0 takes any. A read that succeeds but misses more, as over a table that is just being replaced, would take the pages it misses out of the sitemaps: the old list stays until a read gives enough roads, and every read until then logs an error. If the drop is real, restart or lower this setting. A source that is switched off or no longer open to every key takes its roads with it whatever their number; an error names it when that is more than the setting allows. The first read after a start has nothing to compare with; its number of roads is logged per kind."`
	KeptIndexRefreshAt        time.Duration `koanf:"kept_index_refresh_at" default:"2h" validate:"min=1m,max=24h" desc:"How often the index of all charging places and filling stations with their towns is read again off the request path, in place of kept_refresh_at, 2 hours by default. It answers the questions about a whole town (ags), in an order by price or power, for a page after the first, and the filtered charging catalogue; the prices, points and status of the sites it lists are read anew with each answer. Until it was read once after a start, those questions answer 503 not-ready with a Retry-After, and the places catalogue gives no counts. Needs kept_refresh_at above 0s; without it the index is read on the request."`
	KeptIndexStaleFor         time.Duration `koanf:"kept_index_stale_for" default:"24h" validate:"min=1m,max=168h" desc:"How long the index (kept_index_refresh_at) still answers while the next reads fail; past it its questions answer 503 not-ready until a read succeeds. Never shorter than kept_index_refresh_at."`
	KeptIndexTimeout          time.Duration `koanf:"kept_index_timeout" default:"60s" validate:"min=1s,max=5m" desc:"The bound of one read of the index (kept_index_refresh_at), in place of kept_timeout: it reads every charging point once, on the keepers' own connections, so no request waits for it."`
	KeptIndexSpread           time.Duration `koanf:"kept_index_spread" default:"30m" validate:"min=0s,max=12h" desc:"How long before kept_index_refresh_at a next read of the index may begin: each read picks a time within it by chance, so that two instances started together do not go on reading together. 0s reads at kept_index_refresh_at. Shorter than kept_index_refresh_at."`
	KeptIndexMaxBytes         int           `koanf:"kept_index_max_bytes" default:"50331648" validate:"min=1048576,max=1073741824" desc:"Most bytes the index (kept_index_refresh_at) holds, as estimated from its rows. The room is its own, beside kept_max_bytes: no other kept read takes of it. An index that does not fit is not kept and logged as an error; the one before it goes on answering, until kept_index_stale_for, and the next is read after kept_index_refresh_at."`
	KeptFamilyRulings         bool          `koanf:"kept_family_rulings" default:"true" desc:"Whether the outcome of the source rules is kept: which families the rules and the sources' own facts give to a key's audience, one kept read an audience, read every kept_refresh_at and at once when a row they are decided from changed, and handed to each read with its transaction. Nearly every statement asks it of its families, and matching a hundred of them against every rule took 4 to 5 ms a statement, about twenty times for one place-cards answer. A changed rule is followed from the next versions read on (cache.versions_ttl), and while those reads fail after rulings_stale_for at the latest: a kept outcome is used only while the newest versions read found the very rows it was decided from and is no older than that. Otherwise, and for a family it does not name, the statement asks the rules itself, as with false. Needs kept_refresh_at above 0s."`
	KeptNearRefreshAt         time.Duration `koanf:"kept_near_refresh_at" default:"30s" validate:"min=0s,max=30s" desc:"How often the lists that say where there is anything near are read again off the request path, and at once when the version of a source of theirs moves (cache.versions_ttl): the roads and points of the rows of the newest Autobahn sweeps, and the stops and lines the service alerts in force name; one read each for every place, page and language. A read around a place then looks at the sweeps of the roads with a row near it alone, commonly none, where it read every road's in the country, and the alerts of stops no alert in force names are not read; distances, rules, order and words stay the statements'. The sweeps come every five minutes and the alerts every few: a row written while its cycle still runs, where there was none before, is seen within this long or when the cycle ends. Answered from for at most twice this long, so at most a minute, then every read is as with 0s, which keeps no list. Never shorter than kept_tick, unless 0s: the keepers look no more often. Needs kept_refresh_at above 0s."`
	KeptPlacesMaxEntries      int           `koanf:"kept_places_max_entries" default:"10000" validate:"min=0,max=100000" desc:"Most reads around a place an instance holds: the road context of the parking list, of the road context card and of what is near, OpenStreetMap's car parks and amenities beside a parking list, with the street near each car park without a name, the everyday needs near it, the lorry network, its Gemeinde and where a page's point lies, and for kept_places_moving_for the towns and the road situations around it. A place page asks them in every site language and they are the same in each. Held rows answer while a read would find the same: the register, what the source rules say of every source that may give such rows, its data version and whether it is checked in time are unchanged, and no source whose check a row states was checked again (cache.versions_ttl); the first rows of a source that had none are seen within reference_versions_ttl. A new load of OpenStreetMap does not move the version its rows are held under: they end after kept_places_for. Requests that ask the same at one moment make one read. The read asked longest ago makes room; with reads of 40 rows kept_places_max_bytes is reached long before this many, which bounds the places with little around them. Once every kept_refresh_at the log says how often each read was asked, how often its held rows answered and how often another request's read did. 0 holds none. Needs kept_refresh_at above 0s."`
	KeptPlacesMaxBytes        int           `koanf:"kept_places_max_bytes" default:"33554432" validate:"min=1048576,max=1073741824" desc:"Most bytes the held reads around a place (kept_places_max_entries) take of the heap, as estimated from their rows; they count in kept_max_bytes too, in the part no keeper has reserved. Not set, it is kept_max_bytes where that is smaller; set above kept_max_bytes it is refused, unless kept_places_max_entries is 0."`
	KeptPlacesFor             time.Duration `koanf:"kept_places_for" default:"1h" validate:"min=1s,max=24h" desc:"How long a held read around a place (kept_places_max_entries) answers at most, even while no version of its sources moves: the time after which a new load of OpenStreetMap is seen."`
	KeptPlacesMovingFor       time.Duration `koanf:"kept_places_moving_for" default:"30s" validate:"min=0s,max=60s" desc:"How long a held read around a place (kept_places_max_entries) answers as of its read, whatever the versions of its sources say, where one of its sources always moves: the road situations around a place with their lamp, and the towns around it with their motorways' lamps. The answer states the instant of the read, takes its ETag from it too, and its max-age counts from it. 0s holds such a read only while no version moves."`
	KeptPointsMaxEntries      int           `koanf:"kept_points_max_entries" default:"20000" validate:"min=0,max=200000" desc:"Most points of road messages whose municipality an instance holds, 20000 by default; each takes a few hundred bytes of kept_max_bytes, in the part no keeper has reserved. A message on no stretch between junctions is named by the municipality of its point, and the pages of every place around it ask for it. A held one answers while a read would find the same: the register, what the source rules say of the addresses and the register of municipalities, and their data versions are unchanged (cache.versions_ttl); a new load of OpenStreetMap is seen after kept_places_for. The point asked longest ago makes room. 0 holds none. Needs kept_refresh_at above 0s."`
	KeptIdle                  time.Duration `koanf:"kept_idle" default:"1h" validate:"min=1m,max=24h" desc:"A kept read nobody asked for in this long is no longer read; its next question is read on its request and keeps it again."`
	KeptTimeout               time.Duration `koanf:"kept_timeout" default:"8s" validate:"min=1s,max=60s" desc:"The bound of one kept read, the keeper's own: a read slower than a request's deadline still completes off the request path."`
	KeptMaxEntries            int           `koanf:"kept_max_entries" default:"4000" validate:"min=10,max=100000" desc:"Most kept reads every keeper together holds, of which db.kept_reserved_percent is each keeper's own. A new question past its keeper's share drops that keeper's kept read asked longest ago (logged), or, when it holds none to drop, is read on its request and not kept."`
	KeptMaxBytes              int           `koanf:"kept_max_bytes" default:"134217728" validate:"min=1048576,max=1073741824" desc:"Most bytes of answers every keeper together holds, as estimated from each answer's strings, slices, maps and values. Of them db.kept_reserved_percent is each keeper's own. An answer that takes its keeper past its share drops that keeper's other kept reads asked longest ago until it fits (logged), or else is not kept. Below the container's memory, with the result cache (cache.max_bytes) and the rest of the instance beside it."`
	KeptReservedPercent       int           `koanf:"kept_reserved_percent" default:"50" validate:"min=10,max=100" desc:"Percent of db.kept_max_entries and db.kept_max_bytes reserved, split evenly over the keepers: a keeper always holds its reserve, whatever the others are asked, and the rest is shared by all. No keeper drops another's kept reads."`
	KeptReadsAtOnce           int           `koanf:"kept_reads_at_once" default:"2" validate:"min=1,max=16" desc:"How many kept reads every keeper together runs at once (#402). Each holds one of the keepers' own connections (db.keeper_pool_max), so at most that many; with keeper_pool_max 0 each holds one of the storage pool's connections ahead of every request, so at most pool_max less one run (at least one), which leaves the rest to the requests; more lets a round of kept reads finish sooner (kept_refresh_at)."`
	KeptTick                  time.Duration `koanf:"kept_tick" default:"10s" validate:"min=1s,max=5m" desc:"How often the keepers look for due reads. A read due longer than this is logged as lagging."`
	KeptRetryMax              time.Duration `koanf:"kept_retry_max" default:"5m" validate:"min=1s,max=1h" desc:"How long a keeper waits at most to read again what it failed to read: after the first failure one kept_tick, after each further one twice as long, up to this and never more than half of how often it is read. Never shorter than kept_tick."`
	KeptKeyID                 string        `koanf:"kept_key_id" default:"" validate:"max=64" desc:"The key id (never its secret) of the site's key. At start the instance asks the site's kept questions once with it, as the site does, and reads every kept read they register before it is ready (the start lap), so a rollout keeps the instance before it serving until then. Empty, or a key that cannot be read, runs no lap: the instance is ready at once and the first questions are read on their requests."`
	KeptWarmDeadline          time.Duration `koanf:"kept_warm_deadline" default:"90s" validate:"min=1s,max=10m" desc:"The bound of the start lap; past it the instance is ready, and the reads it did not warm are named in a warning and read on their requests."`
	MapFrameFreshFor          time.Duration `koanf:"map_frame_fresh_for" default:"1m" validate:"min=5s,max=10m" desc:"How long the live map's motorway frame of the hour now (getMapMotorways at an instant of this hour) answers from its last read before it is read again: it may still gain a sweep stamped before its instant and written after it, and the road operator sweeps every few minutes. A frame of an hour that had ended when it was read answers until the Berlin day ends, whatever this is."`
	LandJamPlaceChunk         int           `koanf:"land_jam_place_chunk" default:"60" validate:"min=6,max=600" desc:"Most jams one placement read of a Land's timeline asks (getStateTimeline: the Land each jam lies in), each chunk kept as soon as it is read. The default is the measured bound on prod: 240 cold jams in one read took 1.96 s. Larger reads fewer times and holds a connection longer each time."`
	PlanHistoryCheck          time.Duration `koanf:"plan_history_check" default:"1m" validate:"min=0s,max=1h" desc:"How often each pooled connection looks for its prepared statements that Postgres plans afresh on every call although all their parameters are read opaque (custom plans after the first five), and deallocates them so the next call prepares them anew: under plan_cache_mode auto a statement compares its generic plan with the average of every custom plan since it was prepared, so on a table that grows through the day an hours-old statement plans every call while the same statement prepared fresh keeps its generic plan. Each renewal costs the statement six plans on that connection. 0s never looks."`
	JamHistoryTTL             time.Duration `koanf:"jam_history_ttl" default:"1h" validate:"min=5m,max=24h" desc:"How long a motorway's jam read (getMotorway) keeps the oldest hour of the jam history before it asks it again; the history decides whether a jam is compared with its usual. It moves once an hour at most, so the default is the hour; shorter asks it more often."`
	SharedBudget              SharedBudget  `koanf:"shared_budget"`
}

// SharedBudget is the storage concurrency budget this service shares with
// the other readers of the store, the MCP server first (NFR-CAP-002): a read
// runs only while it holds one of the budget's slots, a transaction-scoped
// advisory lock in the store, so every reader that takes its slots from the
// same lock space counts against one number.
type SharedBudget struct {
	Slots            int           `koanf:"slots" default:"0" validate:"min=0,max=1024" desc:"Statements all readers sharing db.shared_budget.lock_space may run at once; each read of this service holds one slot to the end of its transaction. 0 switches the shared budget off."`
	LockSpace        int           `koanf:"lock_space" default:"7301" validate:"min=1,max=2147483647" desc:"First key of the two-key advisory locks the slots are (the second is the slot number, 1 to db.shared_budget.slots). Every reader sharing the budget names the same value."`
	CriticalReserved int           `koanf:"critical_reserved" default:"1" validate:"min=0,max=1024" desc:"The highest-numbered slots, which only a read of the critical tier may take. Less than db.shared_budget.slots."`
	MaxWait          time.Duration `koanf:"max_wait" default:"200ms" validate:"min=0s,max=2s" desc:"Longest time a read waits for a free slot before it is refused overloaded with Retry-After. Less than deadline.request."`
	RetryInterval    time.Duration `koanf:"retry_interval" default:"10ms" validate:"min=1ms,max=500ms" desc:"Pause between two attempts to take a slot while every slot is held, spread at random over ±50 %."`
	RetryAfter       time.Duration `koanf:"retry_after" default:"1s" validate:"min=1s,max=60s" desc:"Retry-After of a read refused because no slot came free in db.shared_budget.max_wait."`
}

// Deadline holds the request budget.
type Deadline struct {
	Request time.Duration `koanf:"request" default:"2s" validate:"min=200ms,max=2s" desc:"Hard deadline of every request (NFR-PERF-001)."`
	Reserve time.Duration `koanf:"reserve" default:"50ms" validate:"min=0s,max=500ms" desc:"Margin kept back from the deadline when the statement timeout is set. Less than deadline.request."`
}

// Contract holds the read-contract compatibility settings.
type Contract struct {
	Expected string `koanf:"expected" default:"" validate:"omitempty,contract_version" desc:"Read-contract version (major.minor) this instance requires; empty means the version built in. Readiness fails on another major or an older minor."`
}

// Health holds the probe settings.
type Health struct {
	ListenAddr        string        `koanf:"listen_addr" default:"localhost:8082" validate:"required,hostname_port" desc:"Address of the health listener, host:port: liveness (/healthz), readiness (/readyz) and the service metadata (/v1/meta), and nothing else. The edge never routes it, so the platform probes the service without being on callers.allow_cidr. Its port differs from server.listen_addr's."`
	ReadyTimeout      time.Duration `koanf:"ready_timeout" default:"500ms" validate:"min=50ms,max=2s" desc:"Time the readiness probe gives storage to answer. At most deadline.request."`
	ReadyCacheTTL     time.Duration `koanf:"ready_cache_ttl" default:"1s" validate:"min=100ms,max=30s" desc:"How long one readiness check answers every readiness call of this instance: readiness is served without a per-address budget, so storage is read for it at most once per this interval, whatever the number of calls."`
	AnswersWait       time.Duration `koanf:"answers_wait" default:"30m" validate:"min=0s,max=2h" desc:"How long a starting instance is not ready while the database does not state how the sources are answered (health.answers_min_percent). Longer than the time a rollout is given (progressDeadlineSeconds), so a release on a database without them fails while the instances before it serve; past it the instance serves on the restricting side, so one that starts after the values were lost does come back. The readiness detail source_answers fails meanwhile and after."`
	AnswersMinPercent int           `koanf:"answers_min_percent" default:"50" validate:"min=1,max=100" desc:"The least share of the sources answered by their register row, without facts of their own, that must state how they are answered; below it, or when no source states a fact the answers rest on, the values count as lost."`
	ProbeTimeout      time.Duration `koanf:"probe_timeout" default:"1s" validate:"min=100ms,max=10s" desc:"Time the healthcheck and meta-check subcommands wait for the health listener."`
}

// Log holds the logging settings.
type Log struct {
	Level  string `koanf:"level" default:"info" validate:"oneof=debug info warn error" desc:"Lowest level written: debug, info, warn or error."`
	Format string `koanf:"format" default:"json" validate:"oneof=json text" desc:"Log line format on standard output: json or text."`
}

// Docs holds the interface-description settings.
type Docs struct {
	Enabled bool `koanf:"enabled" default:"true" desc:"Serve the OpenAPI document at /v1/openapi.json and /openapi.json."`
}

// Endpoints holds the operational switches for operations.
type Endpoints struct {
	Disabled []string `koanf:"disabled" default:"" desc:"Operation ids switched off: they answer 404 feature-disabled and leave the OpenAPI document. Comma-separated in the environment."`
}

// Translation holds the settings of the provider messages' machine
// translation: the cache read on the answers that take a site language, and
// the background fill that asks the self-hosted translator. The defaults
// are the platform's.
type Translation struct {
	TranslatorURL         string        `koanf:"translator_url" default:"" validate:"omitempty,url" desc:"Base URL of the self-hosted machine translator (POST <base>/translate). Empty: no translator, the fill is off and a message not cached is answered German-only (state none). Never a public translator: the messages are sent to it."`
	WriterURL             Secret        `koanf:"writer_url" secret:"true" desc:"Connection URL of the translation cache's writer role, which the fill stores and touches rows as. Without it the fill is off. Secret: environment or *_FILE only."`
	WriterPoolMax         int           `koanf:"writer_pool_max" default:"1" validate:"min=1,max=4" desc:"Largest number of pooled writer connections. At most half of translation.writer_connection_share, so a rollout's two pods fit in it: with the default share of 2, one connection."`
	WriterConnectionShare int           `koanf:"writer_connection_share" default:"2" validate:"min=1,max=4" desc:"The writer role's connections the API's pods may hold together: the role's CONNECTION LIMIT is 4, shared with the platform's digest, whose translation queue holds 2, so the API's share is the other 2. Twice translation.writer_pool_max must fit in it: a second pod runs while a rollout replaces the first."`
	Timeout               time.Duration `koanf:"timeout" default:"1800ms" validate:"min=100ms,max=1800ms" desc:"Deadline of one call to the translator; under the two-second ceiling, the fill never waits longer for one sentence."`
	Workers               int           `koanf:"workers" default:"1" validate:"min=1,max=4" desc:"How many sentences the fill translates at a time: the translator has one CPU and holds two models."`
	QueueMax              int           `koanf:"queue_max" default:"200" validate:"min=1,max=10000" desc:"How many sentences may wait for the fill; beyond, a sentence waits for the next answer that shows it."`
	OldestEvery           int           `koanf:"oldest_every" default:"5" validate:"min=2,max=100" desc:"One in how many sentences the fill takes is the oldest waiting, whatever it says, and that one gives its place to none: closures and dangers go first, and no other text waits without end."`
	RunMost               int           `koanf:"run_most" default:"100" validate:"min=1,max=10000" desc:"The most sentences the fill takes in a row in one language while any of it waits, before what the sentences say chooses the next language: the translator holds two models, and reading another in takes longer than a sentence. Within a language closures and dangers go first. 1: what they say chooses each time."`
	FailureCool           time.Duration `koanf:"failure_cool" default:"1h" validate:"min=1s,max=24h" desc:"How long a sentence the translator failed on is not asked again."`
	RefusedCool           time.Duration `koanf:"refused_cool" default:"24h" validate:"min=1s,max=168h" desc:"How long a sentence whose translation the fill refused, because it dropped, doubled or invented a name's or a value's placeholder in every form, is not asked again: the same model answers it the same way."`
	RetryCool             time.Duration `koanf:"retry_cool" default:"60s" validate:"min=1s,max=1h" desc:"How long a sentence the translator could not take just now (busy, too slow, unreachable) waits before it is asked again."`
	CoolingMax            int           `koanf:"cooling_max" default:"20000" validate:"min=1,max=1000000" desc:"The most sentences held cooling; over it the lapsed entries go, then the oldest. As many wait at most to be renewed: those of messages shown in a translation held from before."`
	WaitPoll              time.Duration `koanf:"wait_poll" default:"400ms" validate:"min=10ms,max=10s" desc:"The pause before asking again for a sentence the translator has taken or whose model it is loading."`
	WaitAsks              int           `koanf:"wait_asks" default:"20" validate:"min=1,max=100" desc:"How many times one sentence is asked while the translator has taken it or loads its model, before it counts as failed."`
	AskTime               time.Duration `koanf:"ask_time" default:"5s" validate:"min=1s,max=9s" desc:"How long the fill may ask for one sentence with its cache row locked before it begins no other call; it lets go of the row and goes on after translation.wait_poll with the answers it has. The lock is held in a transaction, which the database ends after 10 seconds without a statement: this and one translation.timeout, for a call begun just before, must stay below it together."`
	TouchFlush            time.Duration `koanf:"touch_flush" default:"60s" validate:"min=1s,max=1h" desc:"How often the last use of the rows the answers read is written (each row at most once a day)."`
	DrainTimeout          time.Duration `koanf:"drain_timeout" default:"5s" validate:"min=100ms,max=20s" desc:"How long the shutdown, after the server's (server.shutdown_grace), waits for the sentences being translated to end and be stored. No new sentence is begun once the shutdown starts; one still in flight at the end is cut off, and the next process's answers hand it over again. At least translation.timeout, so a call begun just before the shutdown can end."`
	StatsEvery            time.Duration `koanf:"stats_every" default:"15m" validate:"min=0s,max=24h" desc:"How often the fill logs what it did in the window (kind translation_fill_stats): the sentences answers showed pending, and how many it stored, refused, failed or skipped. 0: no such line."`
	TouchedMax            int           `koanf:"touched_max" default:"50000" validate:"min=1,max=1000000" desc:"The most rows whose touch of the day is remembered, and the most translations remembered as new, for the kept answers that show them pending; over it each memory starts again."`
	MaxBody               int           `koanf:"max_body" default:"65536" validate:"min=1024,max=16777216" desc:"The most bytes of one translator answer read; a longer answer is cut there and refused as malformed, 65536 by default."`
	NameStreetM           int           `koanf:"name_street_m" default:"500" validate:"min=1,max=2000" desc:"How many metres from a text's own point the streets are looked up that it may name with no word saying so (Reeperbahn): the fill keeps these names untranslated. Read once for a sentence it asks the translator for, never for an answer."`
	NamePlaceM            int           `koanf:"name_place_m" default:"10000" validate:"min=1,max=50000" desc:"The same for the quarters, towns and stations a text may name (Eimsbüttel)."`
	StreetNearM           int           `koanf:"street_near_m" default:"150" validate:"min=1,max=1000" desc:"How many metres a street may lie from a message's point and still name it: a message with no road and no place words of its own is named by its nearest street, which its translation keeps untranslated (the platform's road card)."`
	StreetReads           int           `koanf:"street_reads" default:"12" validate:"min=1,max=100" desc:"How many messages of one answer get a street read, in the answer's order (the platform's road card reads twelve)."`
	FurtherTexts          bool          `koanf:"further_texts" default:"true" desc:"Translate the further texts of an answer too: weather warnings, the jams of a motorway's day, what is the matter with a lift, the roads of a detour, the hours and the reason of a roadwork, and the sentences of a charging fee. false leaves them all in German, those translated before too, and asks the translator for none, for when it cannot keep up."`
	LengthFactor          float64       `koanf:"length_factor" default:"2" validate:"min=1,max=10" desc:"How many times as long as its German text a translation may be, both without their placeholders; translation.length_extra comes on top. A longer one is none (the machine repeated itself, or wrote a sentence of its own for a short note): it is refused, and one stored before is not shown, its German text stands."`
	LengthExtra           int           `koanf:"length_extra" default:"25" validate:"min=0,max=1000" desc:"How many characters more than translation.length_factor allows a translation may have: the room of a short note, whose one German word takes several in another language."`
	EarlyLanguages        int           `koanf:"early_languages" default:"0" validate:"min=0,max=20" desc:"In how many languages new messages are translated before an answer shows them: those the readers of this instance ask translations in most, counted from its answers, so a new instance begins with none until its first readers ask. 0: no message is translated before it is shown. Needs the fill and db.kept_key_id: the messages are those the site's key may read."`
	EarlyEvery            time.Duration `koanf:"early_every" default:"1m" validate:"min=10s,max=10m" desc:"How often the new messages are read to translate them before an answer shows them."`
	EarlyWindow           time.Duration `koanf:"early_window" default:"30m" validate:"min=10m,max=24h" desc:"How long ago a message may have changed or come into force to be translated before an answer shows it; an older one waits for its answer."`
	EarlyMessages         int           `koanf:"early_messages" default:"500" validate:"min=1,max=5000" desc:"The most new messages one read takes, the newest first."`
	EarlyCalls            int           `koanf:"early_calls" default:"300" validate:"min=1,max=10000" desc:"The most calls to the translator an hour this instance makes for sentences no answer has shown yet; they are asked one at a time, and only while no sentence an answer showed waits or is being translated."`
	EarlyLanguageMemory   time.Duration `koanf:"early_language_memory" default:"6h" validate:"min=1m,max=168h" desc:"The time after which a reader's asking counts half in the choice of the languages new messages are translated in."`
	ServiceURL            string        `koanf:"service_url" default:"" validate:"omitempty,url" desc:"Base URL of the translation service (viafrei-translator, POST <base>/v1/translate). Set, it translates every text: this process stores no translation, asks no model and opens no writer connection, whatever translation.translator_url and translation.writer_url say, and reads the stored translations only while the service does not answer. Empty: the messages are translated here. The messages are sent to it. Only a service with this rule for the length of a translation (its own translation.length_factor) may be named. After a change of its reviewed tables restart this process: an answer kept here can else confirm the text it told before."`
	ServiceBudget         time.Duration `koanf:"service_budget" default:"140ms" validate:"min=10ms,max=500ms" desc:"The time the translation service is told to answer one answer's texts in, all its steps together; what it does not reach is pending."`
	ServiceTimeout        time.Duration `koanf:"service_timeout" default:"200ms" validate:"min=20ms,max=1s" desc:"How long an answer waits for the translation service, all its steps together, more than translation.service_budget; then its texts are shown as they are held here."`
	ServiceEarlyTimeout   time.Duration `koanf:"service_early_timeout" default:"30s" validate:"min=100ms,max=5m" desc:"How long the pass over the new messages waits for the translation service to take them. No answer waits for it."`
	ServiceFailures       int           `koanf:"service_failures" default:"5" validate:"min=1,max=100" desc:"How many calls to the translation service fail in a row until it is not asked for translation.service_pause."`
	ServicePause          time.Duration `koanf:"service_pause" default:"15s" validate:"min=1s,max=10m" desc:"How long the translation service is not asked after translation.service_failures; then one answer asks it, and its failure alone starts the pause again."`
	ServicePoll           time.Duration `koanf:"service_poll" default:"1s" validate:"min=100ms,max=1m" desc:"How often the translation service is asked which pending texts are translated since."`
	ServiceTextsMax       int           `koanf:"service_texts_max" default:"5000" validate:"min=1,max=100000" desc:"The most texts of one request to the translation service, at most its own limit (limits.texts_max); an answer with more sends several."`
	ServiceTextMax        int           `koanf:"service_text_max" default:"20000" validate:"min=100,max=1000000" desc:"The most characters of one text sent to the translation service, at most its own limit (limits.text_max); a longer text stays German."`
	ServiceBodyMax        int           `koanf:"service_body_max" default:"8388608" validate:"min=1024,max=67108864" desc:"The most bytes of one answer of the translation service; a longer one counts as a failure."`
	ServiceTicketsMax     int           `koanf:"service_tickets_max" default:"20000" validate:"min=1,max=1000000" desc:"The most pending texts remembered as translated since, for the kept answers that show them; over it the memory starts again and each counts as translated."`
}

// Access holds the settings of the access store: the API's own small store of
// plans, keys, terms acceptances and audit records.
type Access struct {
	URL     Secret `koanf:"url" secret:"true" desc:"Connection URL of the API's own access-store role. Without it every keyed operation answers 404 feature-disabled. Secret: environment or *_FILE only."`
	PoolMax int    `koanf:"pool_max" default:"2" validate:"min=1,max=8" desc:"Largest number of pooled access-store connections."`
}

// Auth holds the API-key settings (Spec: Authentication and Authorisation).
type Auth struct {
	Environment           string        `koanf:"environment" default:"live" validate:"oneof=live test" desc:"Which keys this instance accepts: live (production) or test (sandbox). A key of the other environment is invalid here (SEC-004)."`
	KeyPrefixLive         string        `koanf:"key_prefix_live" default:"vf_live_" validate:"key_prefix" desc:"Prefix of a production key: two groups of 1 to 5 lowercase letters or digits, each closed by an underscore."`
	KeyPrefixTest         string        `koanf:"key_prefix_test" default:"vf_test_" validate:"key_prefix" desc:"Prefix of a sandbox key, in the same form. Differs from auth.key_prefix_live."`
	Pepper                Secret        `koanf:"pepper" secret:"true" desc:"Server-side MAC pepper, at least 32 bytes. Required with access.url. Held outside the access store (SEC-010). Secret: environment or *_FILE only."`
	PepperPrevious        Secret        `koanf:"pepper_previous" secret:"true" desc:"The previous pepper during a pepper rotation: a key that matches under it is re-MACed under auth.pepper on first use (SEC-011). At least 32 bytes when set."`
	KeyCacheTTL           time.Duration `koanf:"key_cache_ttl" default:"60s" validate:"min=1s,max=10m" desc:"How long a key read from the access store is kept in memory. A plan change or a revocation is seen at the latest after this time (SEC-022)."`
	NegativeCacheTTL      time.Duration `koanf:"negative_cache_ttl" default:"10s" validate:"min=0s,max=5m" desc:"How long an unknown key id is remembered as unknown, to blunt floods of random keys (SEC-050). 0s turns it off."`
	KeyCacheSize          int           `koanf:"key_cache_size" default:"10000" validate:"min=10,max=1000000" desc:"Largest number of key ids held in the key cache, known and unknown together; when full, expired entries are dropped first, then any one."`
	RotationOverlap       time.Duration `koanf:"rotation_overlap" default:"168h" validate:"min=0s,max=720h" desc:"How long the previous secret stays valid after a rotation (SEC-041)."`
	DefaultExpiry         time.Duration `koanf:"default_expiry" default:"8760h" validate:"min=24h,max=26280h" desc:"Lifetime of a key issued without an explicit expiry (SEC-040). An explicit expiry is held to 26280h (1 095 days) too."`
	RevocationPropagation time.Duration `koanf:"revocation_propagation" default:"5s" validate:"min=1s,max=60s" desc:"Interval at which the service asks the access store for keys changed since its last look and drops them from its cache (SEC-042). At most auth.key_cache_ttl."`
	ExpiryWarningDays     int           `koanf:"expiry_warning_days" default:"14" validate:"min=0,max=90" desc:"Days before expiry from which an answer carries the key_expiring warning (SEC-043). 0 turns the warning off."`
	FailureLimit          int           `koanf:"failure_limit" default:"10" validate:"min=1,max=1000" desc:"Authentication failures one client address may have per auth.failure_window before it is answered 429 rate-limited (SEC-052)."`
	FailureWindow         time.Duration `koanf:"failure_window" default:"1m" validate:"min=1s,max=1h" desc:"The window auth.failure_limit counts in."`
	FailureTrackSize      int           `koanf:"failure_track_size" default:"10000" validate:"min=10,max=1000000" desc:"Largest number of client addresses whose failures are counted at once; when full, ended windows are dropped first, then any one."`
}

// Audit holds the audit-log settings.
type Audit struct {
	RetentionDays int `koanf:"retention_days" default:"395" validate:"min=30,max=1825" desc:"Days an audit record is kept; keys prune removes older ones (SEC-045)."`
}

// Sources holds the licence-gate switches.
type Sources struct {
	Disabled      []string `koanf:"disabled" default:"" desc:"Source families the licence gate always denies, whatever the plan (SEC-030). Comma-separated in the environment."`
	TermsGatedOff bool     `koanf:"terms_gated_off" default:"false" desc:"Switches off, for every key, every source family whose terms a person must accept (the Toll Collect SID's lorry-park occupancy): no figure is given whatever the request accepts, no terms are offered, and a parking answer says that a source's data is unavailable, which is not the same as no data."`
}

// Geo holds the settings of position searches.
type Geo struct {
	DefaultRadiusM int `koanf:"default_radius_m" default:"2000" validate:"min=1,max=50000" desc:"Search radius in metres when a near search names none. At most the radius_m maximum of the interface, 50000."`
	// The settings of what describeLocation tells a position that may lie
	// outside Germany, as the platform's place page heads one.
	BorderGemeindeM     int `koanf:"border_gemeinde_m" default:"30000" validate:"min=1,max=100000" desc:"describeLocation, for a position that may lie outside Germany: how far, in metres, the nearest German Gemeinde (its centroid) may lie to be named as data.borderGemeinde, as the platform's place page names the nearest German town beside such a position. 30000 by default."`
	BorderCrossingsMax  int `koanf:"border_crossings_max" default:"3" validate:"min=1,max=20" desc:"describeLocation with include=border_crossings: the most motorway border crossings listed, one per motorway. 3 by default."`
	BorderCrossingsNear int `koanf:"border_crossings_near_m" default:"60000" validate:"min=1,max=200000" desc:"describeLocation with include=border_crossings: how far from the position, in metres, a crossing may lie. 60000 by default."`
	BorderCandidates    int `koanf:"border_crossing_candidates" default:"600" validate:"min=1,max=5000" desc:"describeLocation with include=border_crossings: how many of the location code list's motorway points nearest the position are judged against the national boundary. 600 by default, far more than lie in such a half-circle near any border."`
	BorderLineM         int `koanf:"border_line_m" default:"2000" validate:"min=1,max=20000" desc:"describeLocation with include=border_crossings: how near the national boundary line, in metres, a motorway point must lie to be a border crossing. 2000 by default."`
}

// Pagination holds the settings of list answers.
type Pagination struct {
	DefaultLimit int `koanf:"default_limit" default:"20" validate:"min=1,max=100" desc:"Items a list answer returns when the request names no limit (ENV-021). At most the limit maximum of the interface, 100."`
	// PlacesLargest caps the place catalogue above a population floor.
	PlacesLargest int `koanf:"places_largest" default:"3000" validate:"min=1,max=20000" desc:"How many Gemeinden the place catalogue (/v1/catalogue/places) lists at most when it is asked a population floor above 0: the largest first, as the site's place index lists them (3,000 at its floor of 10,000 people). A floor of 0 lists every Gemeinde that has a page, uncapped: the full catalogue a client maps a municipality key to its page with."`
}

// Roads holds the settings of the road-conditions answers.
type Roads struct {
	MunicipalityNearM        int           `koanf:"municipality_near_m" default:"20000" validate:"min=1000,max=50000" desc:"How many metres the centre of a municipality may lie from a road situation's point and still be answered as the municipality near it, where no address names its town. 20000 by default."`
	MunicipalityReads        int           `koanf:"municipality_reads" default:"20" validate:"min=1,max=100" desc:"How many points of one answer's road situations are asked for their municipality, in the answer's order; each reads the nearest address. A situation beyond them names none. 20 by default."`
	CityStateRadiusM         int           `koanf:"city_state_radius_m" default:"2000" validate:"min=100,max=3000" desc:"listCityTraffic's radius when radius_m is not asked: how far from the position, in metres, a street segment's measured state is counted and listed. 2000 by default."`
	CityStateLimit           int           `koanf:"city_state_limit" default:"10" validate:"min=1,max=50" desc:"Most street segments that are not flowing listCityTraffic lists per source, nearest first, when no limit is asked; the counts cover every one in the radius. 10 by default."`
	CityStateMaxAge          time.Duration `koanf:"city_state_max_age" default:"30m" validate:"min=1m,max=6h" desc:"How old a city's published measuring time may be and its traffic state still be answered; an older one is no state. 30m by default."`
	CityFutureSlack          time.Duration `koanf:"city_future_slack" default:"10m" validate:"min=0s,max=1h" desc:"How far after the answer's instant the stamp of a city's traffic state or count may lie; one further ahead is a misread clock and not answered. 10m by default."`
	CityCountRadiusM         int           `koanf:"city_count_radius_m" default:"1000" validate:"min=100,max=10000" desc:"How far from the position, in metres, a counting site may lie for listCityTraffic to list its cross-section. 1000 by default."`
	CityCountSections        int           `koanf:"city_count_sections" default:"5" validate:"min=1,max=20" desc:"Most cross-sections of counting sites listCityTraffic lists, nearest first; data.countsTotal says how many lie in reach. 5 by default."`
	CityCountMaxAge          time.Duration `koanf:"city_count_max_age" default:"45m" validate:"min=1m,max=6h" desc:"How long after its interval's end a vehicle count is still the newest one listCityTraffic answers; an older one is not answered. 45m by default."`
	CityUsualHistoryDays     int           `koanf:"city_usual_history_days" default:"28" validate:"min=1,max=92" desc:"How many days back listCityTraffic looks for the counts of the same interval on days of the same kind, whose median is the usual count. 28 by default; days before the recorded counts begin hold none."`
	CityUsualMinDays         int           `koanf:"city_usual_min_days" default:"5" validate:"min=1,max=92" desc:"The least days of the same kind a usual count needs; with fewer listCityTraffic says so and compares nothing. 5 by default."`
	CityProfileMaxAgeMonths  int           `koanf:"city_profile_max_age_months" default:"24" validate:"min=1,max=120" desc:"How many months back a publisher's monthly traffic profile may have been measured and still be called usual by listCityTraffic. 24 by default."`
	ContextLimit             int           `koanf:"context_limit" default:"5" validate:"min=1,max=20" desc:"Most entries of each kind, and most traffic cameras, listRoadContext lists when no limit is asked; each kind's total says how many lie in its radius. 5 by default."`
	ContextWinterRadiusM     int           `koanf:"context_winter_radius_m" default:"1000" validate:"min=50,max=50000" desc:"listRoadContext: how far from the position, in metres, a street of a winter service is named and counted. 1000 by default."`
	ContextLoadingRadiusM    int           `koanf:"context_loading_radius_m" default:"300" validate:"min=50,max=50000" desc:"listRoadContext: how far from the position, in metres, a loading bay is named and counted. 300 by default."`
	ContextPedestrianRadiusM int           `koanf:"context_pedestrian_radius_m" default:"500" validate:"min=50,max=50000" desc:"listRoadContext: how far from the position, in metres, an entrance of a pedestrian zone is named and counted. 500 by default."`
	ContextSignalRadiusM     int           `koanf:"context_signal_radius_m" default:"500" validate:"min=50,max=50000" desc:"listRoadContext: how far from the position, in metres, a traffic signal is named and counted. 500 by default."`
	ContextBorderRadiusM     int           `koanf:"context_border_radius_m" default:"25000" validate:"min=50,max=50000" desc:"listRoadContext: how far from the position, in metres, a road border crossing is named and counted. 25000 by default."`
	ContextDetourRadiusM     int           `koanf:"context_detour_radius_m" default:"1500" validate:"min=50,max=50000" desc:"listRoadContext: how far from the position, in metres, a detour published for works is named and counted. 1500 by default."`
	ContextStandbyRadiusM    int           `koanf:"context_standby_radius_m" default:"1500" validate:"min=50,max=50000" desc:"listRoadContext: how far from the position, in metres, a standby detour of a motorway is named and counted. 1500 by default."`
	ContextOtherRadiusM      int           `koanf:"context_other_radius_m" default:"500" validate:"min=50,max=50000" desc:"listRoadContext: how far from the position, in metres, an entry of a kind the service has no rule for is named and counted, where the source that states the kind states no radius (radius_m of the kind in its registered facts). 500 by default."`
	ContextOtherLimit        int           `koanf:"context_other_limit" default:"5" validate:"min=1,max=20" desc:"Most entries listRoadContext lists of each kind the service has no rule for, when no limit is asked; the kind's total says how many lie in its radius. 5 by default."`
	ContextOtherKindsMax     int           `koanf:"context_other_kinds_max" default:"32" validate:"min=1,max=32" desc:"Most kinds the service has no rule for that one listRoadContext reads; the kinds of the best ranked sources come first (rank in their registered answers), then those of the smallest radius, and meta.warnings names the ones left out. 32 by default."`
	ContextMotorhomeRadiusM  int           `koanf:"context_motorhome_radius_m" default:"10000" validate:"min=50,max=50000" desc:"listRoadContext and listParkingOptions: how far from the position, in metres, a motorhome place (kind motorhome_parking) is named and counted, where its source states no radius. 10000 by default."`
	ContextCameraRadiusM     int           `koanf:"context_camera_radius_m" default:"5000" validate:"min=50,max=50000" desc:"listRoadContext: how far from the position, in metres, a public traffic camera is named and counted. 5000 by default."`
	MotorwaySummaryFresh     time.Duration `koanf:"motorway_summary_fresh" default:"30m" validate:"min=1m,max=6h" desc:"How old the motorway summary (written once per Autobahn GmbH sweep) may be and still count a motorway's situations now in the motorway list (counts, worstDelayS), as the platform's motorway index counts them while its summary is at most 30 minutes old; with an older one, or none, the situations are counted here from the road operator's messages, for the country in one read kept as db.kept_motorway_refresh_at says."`
	SearchNumberMax          int           `koanf:"motorway_search_number_max" default:"12" validate:"min=1,max=200" desc:"How many characters of a motorway list's search (q) with a digit are read for the motorway number, as the platform's motorway index reads 12: its first run of one to three digits within them is the number."`
	SearchNameMax            int           `koanf:"motorway_search_name_max" default:"40" validate:"min=1,max=200" desc:"How many characters of a motorway list's search (q) without a digit are read for a junction or a town, as the platform's motorway index reads 40."`
	SearchQueryMax           int           `koanf:"motorway_search_query_max" default:"60" validate:"min=1,max=200" desc:"How many characters of a junction or town search the matcher reads, as the platform's motorway search reads 60."`
	SearchHitsPerRoad        int           `koanf:"motorway_search_hits_per_road" default:"6" validate:"min=1,max=100" desc:"Most junctions of one motorway a junction or town search lists as its hits, in the order of the road, as the platform's motorway index names 6."`
	SearchSuggestions        int           `koanf:"motorway_search_suggestions" default:"5" validate:"min=0,max=20" desc:"Most junction names a junction or town search that finds no motorway suggests, nearest spelling first, as the platform's motorway search suggests 5; 0 suggests none."`
	AroundOnRoadM            int           `koanf:"around_on_road_m" default:"2000" validate:"min=100,max=20000" desc:"How near the motorway's line a position must lie to be on the road in getMotorwayAround (the anchor is then the position itself; else the Anschlussstelle to join), as the platform's motorway page's ON_ROAD_M, 2000 metres by default."`
	AroundReachM             int           `koanf:"around_reach_m" default:"5000" validate:"min=100,max=50000" desc:"How far from the motorway's line a row may lie and still be placed on it in getMotorwayAround, as the platform's AROUND_REACH_M, 5000 metres by default."`
	AroundIPAreaM            int           `koanf:"around_ip_area_m" default:"5000" validate:"min=0,max=50000" desc:"How far a position from an IP lookup (how=ip) may lie from where it was asked in getMotorwayAround: it is on the road only when its distance from the line plus this lies within around_on_road_m, as the platform's IP_AREA_M, 5000 metres by default."`
	AroundListMax            int           `koanf:"around_list_max" default:"30" validate:"min=1,max=500" desc:"Most items getMotorwayAround lists, nearest first, as the platform's AROUND_LIST_MAX, 30 by default, no parking site in the place of a row of the road operator; counts counts every one."`
	AroundLineMarginKm       int           `koanf:"around_line_margin_km" default:"15" validate:"min=0,max=200" desc:"How far beyond the map's frame getMotorwayAround's map.line still holds the road's location-code points, as the platform's around map, 15 km by default."`
	AroundVG250BelowKm       int           `koanf:"around_vg250_below_km" default:"25" validate:"min=1,max=101" desc:"Below this radius getMotorwayAround's map.vg250 carries VG250's border lines cut to the frame; from it the list is empty and the client draws VG2500, as the platform's VG2500_MIN_RADIUS_KM, 25 km by default."`
	AroundTownsMax           int           `koanf:"around_towns_max" default:"12000" validate:"min=1,max=20000" desc:"Most Gemeinden getMotorwayAround's map.context.towns reads around the frame, largest first, as the platform's MAP_TOWNS_MAX, 12000 by default."`
	SituationsDefault        int           `koanf:"situations_default" default:"40" validate:"min=1,max=200" desc:"How many readings listRoadSituations lists when its limit is not asked, as the platform's road page bound (ROAD_PAGE_ITEMS_MAX), 40 by default; at most roads.situations_max."`
	SituationsMax            int           `koanf:"situations_max" default:"200" validate:"min=1,max=200" desc:"The most readings listRoadSituations lists when asked, 200 by default: a larger limit is refused 400 invalid-parameter. At most 200, the bound the documented schema states."`
	SituationsPlaceMaxM      int           `koanf:"situations_place_max_m" default:"15000" validate:"min=0,max=100000" desc:"How far from a reading's point listRoadSituations looks for its nearest Gemeinde, in metres, as the platform's ROAD_PAGE_PLACE_MAX_M, 15000 by default."`
	LastingJunctions         int           `koanf:"lasting_junctions" default:"3" validate:"min=1,max=100" desc:"How many named junctions the location-code list must give a federal or Land road for its page to hold something lasting by its course (permanent in the catalogue kind roads and in getRoadFacts), 3 by default. A road a stored message gives a place on is lasting without it."`
	LastingTowns             int           `koanf:"lasting_towns" default:"2" validate:"min=1,max=100" desc:"In how many Gemeinden the points of a road must lie for its page to hold something lasting by its course (roads.lasting_junctions), 2 by default. A point's Gemeinde is the one whose centre is nearest, within roads.situations_place_max_m."`
	LastingMotorwayM         int           `koanf:"lasting_motorway_m" default:"800" validate:"min=1,max=5000" desc:"How far from a point of a federal or Land road a motorway junction may lie and be one of the road's, in metres, in getRoadFacts, 800 by default."`
	LastingNearM             int           `koanf:"lasting_near_m" default:"250" validate:"min=1,max=2000" desc:"How far from a point the location-code list gives on a federal or Land road a filling station, a charging site or a car park may lie and be at the road, in metres, in getRoadFacts, 250 by default. What lies between two of its points is not found."`
	LastingNearest           int           `koanf:"lasting_nearest" default:"5" validate:"min=1,max=20" desc:"How many filling stations, charging sites and car parks each getRoadFacts lists, the nearest to the road first, 5 by default; their total counts every one."`
	AroundRadiusDefaultM     int           `koanf:"around_radius_default_m" default:"25000" validate:"min=1000,max=100000" desc:"getMotorwayAround's radius when radius_m is not asked, in metres, as the platform's RADIUS_DEFAULT_KM, 25000 by default; within roads.around_radius_min_m and roads.around_radius_max_m."`
	AroundRadiusMinM         int           `koanf:"around_radius_min_m" default:"1000" validate:"min=1000,max=100000" desc:"The smallest radius_m getMotorwayAround takes, in metres, as the platform's RADIUS_MIN_KM, 1000 by default."`
	AroundRadiusMaxM         int           `koanf:"around_radius_max_m" default:"100000" validate:"min=1000,max=100000" desc:"The largest radius_m getMotorwayAround takes, in metres, as the platform's RADIUS_MAX_KM, 100000 by default; a radius outside roads.around_radius_min_m and this is refused 400 invalid-parameter. Within 1000 and 100000, the bounds the documented schema states."`
	FuelServiceAreaM         int           `koanf:"motorway_fuel_service_area_m" default:"400" validate:"min=1,max=10000" desc:"How far around a Tank- und Rastanlage the motorway fuel card (listMotorwayFuelOptions) looks for filling stations, in metres, as the platform's FUEL_SERVICE_AREA_M: the station of the service area itself, 400 by default."`
	FuelJunctionM            int           `koanf:"motorway_fuel_junction_m" default:"1500" validate:"min=1,max=20000" desc:"How far around a junction the motorway fuel card looks for filling stations, in metres, as the platform's FUEL_JUNCTION_M: a station just off the exit, 1500 by default."`
	RelatedBranchM           int           `koanf:"related_branch_m" default:"1500" validate:"min=1,max=20000" desc:"How close an end of one motorway lies to another's line where it branches off or joins it, for the related motorways of getMotorwayAround and getMotorwayConditions, in metres, as the platform's rule, 1500 by default."`
	RelatedLeavesM           int           `koanf:"related_leaves_m" default:"3000" validate:"min=1,max=50000" desc:"How far from another motorway's line a point of a chain must lie for the chain to leave it (related motorways), in metres, as the platform's rule, 3000 by default."`
	RelatedLeavesAlongM      int           `koanf:"related_leaves_along_m" default:"15000" validate:"min=1,max=200000" desc:"Within how far along a chain it must leave the other's line (related motorways), in metres, as the platform's rule, 15000 by default."`
	RelatedBridgeM           int           `koanf:"related_bridge_m" default:"2000" validate:"min=1,max=50000" desc:"How close another motorway's line passes to both ends of an interruption to bridge it (related motorways), in metres, as the platform's rule, 2000 by default; a bridge between two crossed motorways is kept when its gap spans at least twice this."`
	WorkSectionsM            int           `koanf:"work_sections_m" default:"0" validate:"min=0,max=5000" desc:"How far apart, in metres, two rows of a city's or a Land's own roadworks with the same source, road and words may lie and be told as sections of one work (a situation's sections) in listRoadConditions; 0, the default, lists every row on its own. It stays 0 until the website shows a situation's sections; 100 then tells the drawn sections and directions of one work once."`
	EndedRetentionH          int           `koanf:"ended_retention_h" default:"24" validate:"min=1,max=168" desc:"Hours an ended road situation still answers 200 on its own operation, with validity.until in the past; after that it answers 404 not-found (Spec: Endpoints, Roads, section 6)."`
}

// Transit holds the settings of the transit answers.
type Transit struct {
	CoachRadiusM        int           `koanf:"coach_radius_m" default:"5000" validate:"min=100,max=20000" desc:"listCoachDepartures' radius when radius_m is not asked: how far from the position, in metres, a long-distance coach or private train stop may lie. 5000 by default: a town's coach station is often outside its centre."`
	CoachLimit          int           `koanf:"coach_limit" default:"5" validate:"min=1,max=20" desc:"Most departures listCoachDepartures lists when no limit is asked. 5 by default."`
	CoachWindow         time.Duration `koanf:"coach_window" default:"6h" validate:"min=1h,max=24h" desc:"How far ahead listCoachDepartures lists departures. 6h by default."`
	CoachLate           time.Duration `koanf:"coach_late" default:"3h" validate:"min=0s,max=12h" desc:"How long before now a departure may have been planned and still be listed by listCoachDepartures, while its prediction lies ahead. 3h by default."`
	CoachRealtimeMaxAge time.Duration `koanf:"coach_realtime_max_age" default:"5m" validate:"min=1m,max=1h" desc:"How long after its last check a prediction source is still current for listCoachDepartures, or three of its cadences when that is longer; the predictions of an older one are not used. 5m by default."`
	MapDelayChunk       int           `koanf:"map_delay_chunk" default:"500" validate:"min=1,max=5000" desc:"How many stations' IFOPTs one read of the live map's rail delay layer (getMapRailDelays) counts the next hour's departures of, the stations read in sorted chunks of this many, as the platform's live map reads them 500 at a time."`
	BoardMaxRows        int           `koanf:"board_max_rows" default:"40" validate:"min=1,max=40" desc:"Most departures one station board (listStationDepartures) answers, whatever limit asks; at most 40, the limit's contract maximum. 40 by default, as the platform's station board shows at most 40 rows (the next hour at Köln Hbf at rush hour fits). The board reads its whole window whatever this keeps; only the rows answered are coloured."`
	AlertsRead          int           `koanf:"alerts_read" default:"12" validate:"min=1,max=50" desc:"How many service-alert rows one station page (getStationPage) or one listStopBoards answer reads, those naming one of the stops first, then the newest; a message several sources carry is one row each. 12 by default, as the platform's station card reads them (STATION_ALERTS_LIMIT). listStopBoards' alertsTotal counts every matching message, whatever this keeps."`
	StopCandidates      int           `koanf:"stop_candidates" default:"48" validate:"min=8,max=200" desc:"How many of the timetable's stops of each mode are read around a position, nearest first, before the platforms of one stop are folded into it and the nearest stops are picked: listStopBoards, the stops around a station page and the stop catalogue. A timetable without parent stations gives every platform of a bus station as a stop, so fewer than some 48 cut real stops off the list of a town centre. Only the picked stops' departures are read."`
	SharingRadiusM      int           `koanf:"sharing_radius_m" default:"1000" validate:"min=100,max=5000" desc:"How far from the position, in metres, the bike-sharing stations and free-floating vehicles are listed when no radius is asked: listSharingOptions without radius_m, listStopBoards with include=sharing, and so the place page's stops card (listPlaceCards). 1000 by default, as the platform's sharing search reads a walk."`
	SharingLimit        int           `koanf:"sharing_limit" default:"8" validate:"min=1,max=20" desc:"Most bike-sharing stations listed, nearest first, when no limit is asked: listSharingOptions without limit, listStopBoards with include=sharing, and so the place page's stops card (listPlaceCards). 8 by default, as the platform's sharing search lists them."`
	PageLiftLimit       int           `koanf:"page_lift_limit" default:"500" validate:"min=50,max=5000" desc:"Most lift and escalator units one station page (getStationPage) lists: every unit of a station, the largest listing a few dozen, so the default is a bound that never cuts."`
	PageBoardLimit      int           `koanf:"page_board_limit" default:"1000" validate:"min=100,max=10000" desc:"Most departures one station page (getStationPage) reads for its lamp: every departure of the hour ahead, so the default is a bound that never cuts at Germany's largest stations."`
}

// Pages holds the settings of the answers read by a page's address.
type Pages struct {
	GoneAfter   time.Duration `koanf:"gone_after" default:"336h" validate:"min=24h,max=8760h" desc:"How long a railway station, a charging site or a filling station must have been closed before the address of its page answers 410 gone (getStationPage and getFuelStation by a page slug; getChargingSite by a former page slug of a closed site); closed for a shorter time it answers its page with the last facts known, and when the source last reported it (meta.page.lastReportedAt); open again its page as ever. 14 days by default: a source that leaves one out for a week often lists it again, and a search engine drops an address answered 410 sooner than one answered 404."`
	UnsureRetry time.Duration `koanf:"unsure_retry" default:"10m" validate:"min=1s,max=24h" desc:"The Retry-After of the 503 not-ready that a known page address answers when its object is missing while its source is stale or not loaded, so that a page is never said to have ended on the word of a source that is not up to date."`
}

// Weather holds the settings of the weather answers.
type Weather struct {
	MaxWarnings            int           `koanf:"max_warnings" default:"100" validate:"min=1,max=500" desc:"Most warnings one weather answer lists, worst first; truncated says when more answer. The lamp reads every warning in force at the position, whatever this keeps."`
	LookAhead              time.Duration `koanf:"lookahead" default:"24h" validate:"min=0s,max=72h" desc:"How far ahead the warnings at a position are listed beside those in force (inForce false), as the platform's weather check lists the next 24 hours; 0 lists only those in force. The lamp reads only those in force."`
	MotorwayRunStale       time.Duration `koanf:"motorway_run_stale" default:"4h" validate:"min=0s,max=24h" desc:"How old the newest forecast run of a motorway's road weather may be before the answer marks it not current (data.stale), as the platform's motorway page marks a run older than 4 hours."`
	MotorwayRunUnavailable time.Duration `koanf:"motorway_run_unavailable" default:"24h" validate:"min=1h,max=72h" desc:"How old the newest forecast run of a motorway's road weather may be before no station is listed, as the platform's motorway page shows no run older than a day."`
	MotorwayLookAhead      time.Duration `koanf:"motorway_lookahead" default:"12h" validate:"min=0s,max=72h" desc:"How far ahead the warnings on a motorway are listed beside those in force (inForce false), as the platform's motorway page lists the next 12 hours on its weather card; 0 lists only those in force."`
	RoadStations           int           `koanf:"road_stations" default:"3" validate:"min=1,max=10" desc:"Most road-weather stations whose road-surface forecast a weather answer lists (data.roadForecast), nearest first, as the platform's weather check lists 3."`
	RoadRadiusM            int           `koanf:"road_radius_m" default:"25000" validate:"min=1000,max=100000" desc:"How far from the position, in metres, a road-weather station is listed, as the platform's weather check lists those within 25 km."`
	RoadCurrent            time.Duration `koanf:"road_current" default:"1h" validate:"min=0s,max=6h" desc:"How long before the answer's instant a forecast hour of a road-weather station is still listed, as the platform's weather check keeps the hour of the last 60 minutes."`
	RoadLookAhead          time.Duration `koanf:"road_lookahead" default:"24h" validate:"min=1h,max=72h" desc:"How far after the answer's instant the forecast hours of a road-weather station are listed, as the platform's weather check lists the next 24 hours."`
}

// Charging holds the settings of charging answers.
type Charging struct {
	ParkingNearestM   int           `koanf:"parking_nearest_m" default:"500" validate:"min=1,max=5000" desc:"listParkingOptions with include=nearest_charging: how far from a listed parking site, in metres, its nearest charging site is looked for; a site with none that near has none. 500 by default."`
	StatusMaxAge      time.Duration `koanf:"status_max_age" default:"30m" validate:"min=1m,max=24h" desc:"How old a charge point's reported state may be and still count; an older one, or one older than its family's freshness threshold, is answered as stale and not counted as available. The default is the MCP capability's own limit, 30 minutes. The parity harness runs on its own defaults, and its question charging-status-age-limit is asked 38 minutes after a report, so it fails only when the default is raised above 38 minutes."`
	CompareKwh        int           `koanf:"compare_kwh" default:"30" validate:"min=1,max=200" desc:"The charge the prices of charging points are compared by (listChargingOptions with sort=price), in kWh: a fee per charge is spread over it, and how long it takes decides whether a fee by time can fall due in it. 30 by default; the answer names it."`
	CompareVATPercent float64       `koanf:"compare_vat_percent" default:"19" validate:"min=0,max=30" desc:"The VAT, in percent, added to a charging price that its source states without VAT and without a rate, to compare it with prices that include it; 19 by default. An answer marks each price it was added to."`
	CompareMaxAge     time.Duration `koanf:"compare_max_age" default:"2160h" validate:"min=24h,max=8784h" desc:"How old a charging price may be, by the date its source gives it, and still be compared: 90 days by default. An older price is shown and not compared."`
	CompareMaxAhead   time.Duration `koanf:"compare_max_ahead" default:"1h" validate:"min=0s,max=24h" desc:"How far after now the date of a charging price may lie and the price still be compared: 1 hour by default, for a source whose clock is ahead of ours. A price dated later is shown and not compared (price_not_plausible)."`
	CompareACKw       int           `koanf:"compare_ac_kw" default:"11" validate:"min=1,max=43" desc:"The power, in kW, the compared charge (compare_kwh) is taken at most at an AC point: what a usual car takes, 11 by default. A weaker point is taken at its own power."`
	CompareDCKw       int           `koanf:"compare_dc_kw" default:"50" validate:"min=1,max=1000" desc:"The power, in kW, the compared charge (compare_kwh) is taken at most at a DC point: 50 by default, so that a fee that starts early is not missed for a car that charges slowly. A weaker point is taken at its own power."`
	PriceBlock        int           `koanf:"price_block" default:"50" validate:"min=1,max=100" desc:"listChargingOptions with sort=price: in how many sites of the order, block by block, those whose live status says that no point is free now stand after the others. 50 by default; 1 keeps the order by price alone."`
}

// Spot holds the reach of each kind of object locateSpot finds.
type Spot struct {
	FuelBaseM          int `koanf:"fuel_base_m" default:"40" validate:"min=1,max=2000" desc:"locateSpot: the distance from the stored point of a fuel station (a forecourt of about 30 by 40 m) within which a person still stands at it, in metres; the radius is the smaller of this plus the fix's accuracy and spot.fuel_cap_m, 40 by default."`
	FuelCapM           int `koanf:"fuel_cap_m" default:"75" validate:"min=1,max=2000" desc:"locateSpot: the largest radius around a fuel station (a forecourt of about 30 by 40 m), in metres, 75 by default; at least spot.fuel_base_m."`
	FuelMaxAccM        int `koanf:"fuel_max_acc_m" default:"75" validate:"min=1,max=200" desc:"locateSpot: the vaguest accuracy, in metres, a fix still matches a fuel station (a forecourt of about 30 by 40 m) at, 75 by default; the vaguest of these is the most any lookup reads at."`
	ChargingBaseM      int `koanf:"charging_base_m" default:"25" validate:"min=1,max=2000" desc:"locateSpot: the distance from the stored point of a charging site (its charge points within about 20 m) within which a person still stands at it, in metres; the radius is the smaller of this plus the fix's accuracy and spot.charging_cap_m, 25 by default."`
	ChargingCapM       int `koanf:"charging_cap_m" default:"50" validate:"min=1,max=2000" desc:"locateSpot: the largest radius around a charging site (its charge points within about 20 m), in metres, 50 by default; at least spot.charging_base_m."`
	ChargingMaxAccM    int `koanf:"charging_max_acc_m" default:"50" validate:"min=1,max=200" desc:"locateSpot: the vaguest accuracy, in metres, a fix still matches a charging site (its charge points within about 20 m) at, 50 by default; the vaguest of these is the most any lookup reads at."`
	StationHubBaseM    int `koanf:"station_hub_base_m" default:"250" validate:"min=1,max=2000" desc:"locateSpot: the distance from the stored point of a railway station of register category 1 or 2 within which a person still stands at it, in metres; the radius is the smaller of this plus the fix's accuracy and spot.station_hub_cap_m, 250 by default."`
	StationHubCapM     int `koanf:"station_hub_cap_m" default:"300" validate:"min=1,max=2000" desc:"locateSpot: the largest radius around a railway station of register category 1 or 2, in metres, 300 by default; at least spot.station_hub_base_m."`
	StationHubMaxAccM  int `koanf:"station_hub_max_acc_m" default:"150" validate:"min=1,max=200" desc:"locateSpot: the vaguest accuracy, in metres, a fix still matches a railway station of register category 1 or 2 at, 150 by default; the vaguest of these is the most any lookup reads at."`
	StationMidBaseM    int `koanf:"station_mid_base_m" default:"150" validate:"min=1,max=2000" desc:"locateSpot: the distance from the stored point of a railway station of register category 3 or 4 within which a person still stands at it, in metres; the radius is the smaller of this plus the fix's accuracy and spot.station_mid_cap_m, 150 by default."`
	StationMidCapM     int `koanf:"station_mid_cap_m" default:"200" validate:"min=1,max=2000" desc:"locateSpot: the largest radius around a railway station of register category 3 or 4, in metres, 200 by default; at least spot.station_mid_base_m."`
	StationMidMaxAccM  int `koanf:"station_mid_max_acc_m" default:"150" validate:"min=1,max=200" desc:"locateSpot: the vaguest accuracy, in metres, a fix still matches a railway station of register category 3 or 4 at, 150 by default; the vaguest of these is the most any lookup reads at."`
	StationHaltBaseM   int `koanf:"station_halt_base_m" default:"80" validate:"min=1,max=2000" desc:"locateSpot: the distance from the stored point of a railway station of category 5 to 7, or of none within which a person still stands at it, in metres; the radius is the smaller of this plus the fix's accuracy and spot.station_halt_cap_m, 80 by default."`
	StationHaltCapM    int `koanf:"station_halt_cap_m" default:"120" validate:"min=1,max=2000" desc:"locateSpot: the largest radius around a railway station of category 5 to 7, or of none, in metres, 120 by default; at least spot.station_halt_base_m."`
	StationHaltMaxAccM int `koanf:"station_halt_max_acc_m" default:"150" validate:"min=1,max=200" desc:"locateSpot: the vaguest accuracy, in metres, a fix still matches a railway station of category 5 to 7, or of none at, 150 by default; the vaguest of these is the most any lookup reads at."`
	RestBaseM          int `koanf:"rest_base_m" default:"200" validate:"min=1,max=2000" desc:"locateSpot: the distance from the stored point of a motorway service or rest area (300 to 500 m along the carriageway) within which a person still stands at it, in metres; the radius is the smaller of this plus the fix's accuracy and spot.rest_cap_m, 200 by default."`
	RestCapM           int `koanf:"rest_cap_m" default:"300" validate:"min=1,max=2000" desc:"locateSpot: the largest radius around a motorway service or rest area (300 to 500 m along the carriageway), in metres, 300 by default; at least spot.rest_base_m."`
	RestMaxAccM        int `koanf:"rest_max_acc_m" default:"150" validate:"min=1,max=200" desc:"locateSpot: the vaguest accuracy, in metres, a fix still matches a motorway service or rest area (300 to 500 m along the carriageway) at, 150 by default; the vaguest of these is the most any lookup reads at."`
	PerKind            int `koanf:"per_kind" default:"3" validate:"min=1,max=20" desc:"locateSpot: how many candidates of each kind the read returns, nearest first, 3 by default."`
}

// Fuel holds the settings of the filling-station answers.
type Fuel struct {
	PriceCurrent time.Duration `koanf:"price_current" default:"24h" validate:"min=5m,max=72h" desc:"How long a reported fuel price is ranked: a price this young is ranked by price, after every price inside price_fresh; an older one is the last known price, listed after them and never ranked. The default is the MCP capability's own limit, 24 hours."`
	PriceHeld    time.Duration `koanf:"price_held" default:"72h" validate:"min=1h,max=168h" desc:"How far back a filling station read by its id (getFuelStation) looks for each grade's newest price: the platform's held window (FUEL_PRICE_HELD_S), 72 hours by default. A grade with no price in it is left out."`
	PriceFresh   time.Duration `koanf:"price_fresh" default:"30m" validate:"min=5m,max=6h" desc:"How long a reported fuel price is stated current (a price's current): the platform's price cache window (fuel.cache_fresh_s), 30 minutes by default. A list by price ranks these first; an older price is still listed and, inside price_current, ranked after them. It may not be longer than price_current."`
	// NationalWindow is the window getFuelNational alone takes its prices
	// over; every other fuel read keeps price_fresh.
	NationalWindow time.Duration `koanf:"national_window" default:"6h" validate:"min=30m,max=24h" desc:"The window the national fuel figure (getFuelNational) alone takes its prices over: each station's newest positive price per grade observed within it enters the median and the cheapest price, 6 hours by default. Prices arrive only when a visitor's page asks for a refresh and are never fetched ahead, so in a quiet hour too few stations hold a price inside price_fresh; the longer window states a figure the answer's windowSeconds names. Every other fuel read (station cards, boards, the MCP answers) keeps price_fresh."`
	// NationalMinStations is the least sample a grade of getFuelNational is
	// stated over.
	NationalMinStations int `koanf:"national_min_stations" default:"100" validate:"min=1,max=100000" desc:"How many stations a grade's prices inside national_window must be read from for the national fuel figure (getFuelNational) to state the grade: a quality floor against a misleading national figure, 100 by default. A grade sampled over fewer is left out of the answer, never estimated."`
	// SiteAreasPerMinute bounds the site allowance of listFuelOptions.
	MotorwayMax        int `koanf:"motorway_max" default:"10" validate:"min=1,max=10" desc:"The most filling stations the motorway fuel card (listMotorwayFuelOptions) lists, as the platform's MOTORWAY_FUEL_MAX: past it the priced stations are spread along the road, 10 by default. At most 10, the bound the documented schema states."`
	NearMax            int `koanf:"near_max" default:"200" validate:"min=50,max=2000" desc:"The most filling stations a search around a position (listFuelOptions, the fuel of listNearby) reads, nearest first, before it filters and ranks them by price, 200 by default, as the platform's scan. In a circle that holds more, the farther ones are not compared: a higher value compares them and makes the read longer."`
	TownMax            int `koanf:"town_max" default:"500" validate:"min=50,max=5000" desc:"The most filling stations a question about a whole town (listFuelOptions with ags) reads, those nearest the town's point first, before it filters and ranks them: more than any town has, 500 by default."`
	MotorwayPerAnchor  int `koanf:"motorway_per_anchor" default:"2" validate:"min=1,max=20" desc:"How many of the nearest filling stations the motorway fuel card reads around each service area and junction, as the platform's read takes 2."`
	SiteAreasPerMinute int `koanf:"site_areas_per_minute" default:"60" validate:"min=1,max=6000" desc:"How many fuel areas one key may read a minute with more than 10 stations, the allowance of a key with the scope site (up to 25 stations within 10 km); one more in the same minute is refused 429 rate-limited until the next minute. Reads of 10 stations or fewer are not counted. The count is kept in each replica's memory, so the ceiling is per replica: n replicas allow n times this."`
}

// Parking holds the settings of the parking answers.
type Parking struct {
	CoverageScan int `koanf:"coverage_scan" default:"200" validate:"min=20,max=2000" desc:"Most sites, nearest first, one coverage read of listParkingOptions takes to name the families that hold data in the asked area when the filtered list is empty or partial (its provenance). Larger names a family whose nearest site lies farther out, at the cost of a longer read."`
	// MotorwayPerJunction bounds listMotorwayCarParks.
	MotorwayPerJunction int `koanf:"motorway_per_junction" default:"20" validate:"min=1,max=100" desc:"The most OpenStreetMap car parks listMotorwayCarParks takes at each junction (within 1 km), those a visitor may use first, 20 by default: nineteen of twenty junctions have at most 11. How many are left out is stated in the answer (notListed)."`
	// StreetLookups bounds the lists of car parks without a name.
	StreetLookups int `koanf:"street_lookups" default:"200" validate:"min=0,max=2000" desc:"The most streets one list of car parks looks up to say where those without a name are, a look-up being up to a millisecond: of listMotorwayCarParks all, the first of every junction, then the second of every junction and so on; of listParkingOptions those of spaces along streets. A car park beyond it says no street. 0 looks none up."`
}

// Refresh holds the settings of the on-demand refreshes of live sources
// (createRefresh).
type Refresh struct {
	SourcesFile   string        `koanf:"sources_file" validate:"omitempty,max=4096" desc:"Path of the registry of the live sources a refresh may name: the live refresher's registry.json, each source with its id, its status, the JSON Schema of its subject, its subject_key cases, its freshness window (freshness_s) and its deadline (deadline_ms). Read once at start; a registry that does not parse stops the start. Empty: sources_json, else no source, and every ask is a 400 naming body.source."`
	SourcesJSON   string        `koanf:"sources_json" validate:"omitempty,max=65536" desc:"The registry as JSON text, read when sources_file is empty."`
	AnswerReserve time.Duration `koanf:"answer_reserve" default:"250ms" validate:"min=0s,max=2s" desc:"The part of a refresh ask's request deadline kept for reading the request once more and answering it: the wait for the settle stops this far short of the deadline, so an ask whose deadline comes first answers 202 pending, never an error."`
	Wait          time.Duration `koanf:"wait" default:"1200ms" validate:"min=0s,max=10s" desc:"How long a refresh ask waits for its refresh to settle when its source's registry entry sets no deadline_ms: the platform's 1.2 seconds by default. A refresh still open then is answered 202 pending."`
	PruneInterval time.Duration `koanf:"prune_interval" default:"1h" validate:"min=1m,max=24h" desc:"How often the refresh requests past their retention (30 days after they were asked, in any state: the data steward's ruling, fixed) are pruned from the access store. A request past its retention is gone at most this long after."`
}

// Compose holds the settings of composed answers.
type Compose struct {
	PartDeadline      time.Duration `koanf:"part_deadline" default:"800ms" validate:"min=100ms,max=2s" desc:"Sub-deadline of each part of a composed answer (FR-BRIEF-003); a part that does not finish in it is reported timeout. The parts run one after the other, so this times the number of parts must not exceed deadline.request minus deadline.reserve."`
	AlongPartDeadline time.Duration `koanf:"along_part_deadline" default:"1500ms" validate:"min=100ms,max=2s" desc:"Sub-deadline of each part of what lies along a motorway (listMotorwayAlong): its parts run side by side, so this must be shorter than deadline.request minus deadline.reserve; a part that does not finish in it is answered timeout and the others still answer."`
	CardsTimeMin      time.Duration `koanf:"cards_time_min" default:"150ms" validate:"min=50ms,max=2s" desc:"Least time the place cards (listPlaceCards) must have when the request names time_budget_ms, so that the answer is a useful one: the least time_budget_ms taken is this plus deadline.reserve, which is kept to write the answer. Together at most deadline.request, the most time_budget_ms may be."`
	PerPartLimit      int           `koanf:"per_part_limit" default:"5" validate:"min=1,max=20" desc:"Items per part of a composed answer when the request names no per_part_limit."`
	NowCadence        time.Duration `koanf:"now_cadence" default:"1m" validate:"min=10s,max=1h" desc:"How often a tile of Germany now (getGermanyNow) can change: its cadenceSeconds, the interval the site asks it again in."`
	NowStale          time.Duration `koanf:"now_transit_stale" default:"15m" validate:"min=1m,max=6h" desc:"The age past which a transit figure of Germany now (punctuality, main stations) is stale: three of the realtime trip reports' five-minute cycles, as the platform judges them."`
}

// RateLimit holds the per-address flood control and the rate-limit headers
// (Spec: Rate Limiting, Quotas and Priority, gates 1 and 2).
type RateLimit struct {
	AnonRPS     int           `koanf:"anon_rps" default:"1" validate:"min=0,max=100" desc:"Requests per second one client address may make without presenting a valid key, as a token bucket; the service operations are never charged (RATE-001, SEC-051). 0 switches the per-address limit off."`
	AnonBurst   int           `koanf:"anon_burst" default:"5" validate:"min=1,max=1000" desc:"Burst of the per-address token bucket: requests a client address may make at once before ratelimit.anon_rps applies."`
	Headers     bool          `koanf:"headers" default:"true" desc:"Send RateLimit-Policy and RateLimit on every keyed answer (RATE-006)."`
	IPStateTTL  time.Duration `koanf:"ip_state_ttl" default:"10m" validate:"min=1m,max=60m" desc:"How long the state of an idle client address is kept; it is held in memory only and never stored (RATE-015)."`
	IPTrackSize int           `koanf:"ip_track_size" default:"100000" validate:"min=100,max=10000000" desc:"Largest number of client addresses tracked at once; when full, idle entries are dropped first, then the least recently seen."`
	IPv6Prefix  int           `koanf:"ipv6_prefix" default:"64" validate:"min=32,max=128" desc:"Prefix length an IPv6 client address is counted by: every address inside one such prefix shares one per-address bucket, since one subscriber is routinely given a whole /64 (RATE-001). 128 counts each address alone."`
}

// Quota holds the quota-window settings (gate 3).
type Quota struct {
	ResetTZ string `koanf:"reset_tz" default:"Europe/Berlin" validate:"required,timezone" desc:"Time zone whose midnight resets the daily quota and whose first of the month resets the monthly quota (RATE-003)."`
}

// Tiers holds the priority-admission tiers (gate 4). The permits are
// db.pool_max less db.rare_pool_max (RATE-008).
type Tiers struct {
	Critical       CriticalTier `koanf:"critical"`
	Standard       StandardTier `koanf:"standard"`
	Bulk           BulkTier     `koanf:"bulk"`
	PerKeyInflight int          `koanf:"per_key_inflight" default:"3" validate:"min=1,max=64" desc:"Permits one key may hold at once (RATE-016), and places of the rare reads' gate (db.rare_queue_len). At most the permits, db.pool_max less db.rare_pool_max: a key that carries a site's pages (its renderer's in-flight calls) needs as many as the renderer runs at once."`
}

// CriticalTier is the highest tier.
type CriticalTier struct {
	Reserved           int           `koanf:"reserved" default:"1" validate:"min=0,max=16" desc:"Permits kept for the critical tier that lower tiers cannot use (RATE-009)."`
	QueueLen           int           `koanf:"queue_len" default:"32" validate:"min=0,max=1024" desc:"Critical requests that may wait for a permit; one more is shed."`
	ContinuingQueueLen int           `koanf:"continuing_queue_len" default:"8" validate:"min=0,max=1024" desc:"Later reads of critical requests already granted a permit that may wait before the new requests' reads; one more waits as a new request's read, under queue_len. 0 gives them no precedence (NFR-CAP-003)."`
	QueueMaxWait       time.Duration `koanf:"queue_max_wait" default:"800ms" validate:"min=0s,max=2s" desc:"Longest time a critical request waits for a permit before it is shed. Less than deadline.request."`
	PerKeyInflight     int           `koanf:"per_key_inflight" default:"0" validate:"min=0,max=16" desc:"Permits one key of a critical-tier plan may hold at once, in place of tiers.per_key_inflight; 0 keeps tiers.per_key_inflight: a service key that carries many users' calls (the MCP server's) needs as many as its callers run at once. A full such key must leave one tiers.per_key_inflight share to the other keys: at most the permits (db.pool_max less db.rare_pool_max) minus tiers.per_key_inflight."`
}

// StandardTier is the middle tier.
type StandardTier struct {
	Reserved           int           `koanf:"reserved" default:"0" validate:"min=0,max=16" desc:"Permits kept for the standard tier (and above) that the bulk tier cannot use."`
	QueueLen           int           `koanf:"queue_len" default:"32" validate:"min=0,max=1024" desc:"Standard requests that may wait for a permit; one more is shed."`
	ContinuingQueueLen int           `koanf:"continuing_queue_len" default:"8" validate:"min=0,max=1024" desc:"Later reads of standard requests already granted a permit that may wait before the new requests' reads; one more waits as a new request's read, under queue_len. 0 gives them no precedence (NFR-CAP-003)."`
	QueueMaxWait       time.Duration `koanf:"queue_max_wait" default:"400ms" validate:"min=0s,max=2s" desc:"Longest time a standard request waits for a permit before it is shed. Less than deadline.request."`
}

// BulkTier is the lowest tier.
type BulkTier struct {
	Reserved           int           `koanf:"reserved" default:"0" validate:"min=0,max=16" desc:"Permits reserved for the bulk tier. No tier is below it, so they keep nothing from anyone; they count against the permits (db.pool_max less db.rare_pool_max) only."`
	QueueLen           int           `koanf:"queue_len" default:"4" validate:"min=0,max=1024" desc:"Bulk requests that may wait for a permit; one more is shed."`
	ContinuingQueueLen int           `koanf:"continuing_queue_len" default:"2" validate:"min=0,max=1024" desc:"Later reads of bulk requests already granted a permit that may wait before the new requests' reads; one more waits as a new request's read, under queue_len. 0 gives them no precedence (NFR-CAP-003)."`
	QueueMaxWait       time.Duration `koanf:"queue_max_wait" default:"200ms" validate:"min=0s,max=2s" desc:"Longest time a bulk request waits for a permit before it is shed. Less than deadline.request."`
	MaxInflight        int           `koanf:"max_inflight" default:"1" validate:"min=0,max=16" desc:"Permits the bulk tier may hold at once, however many are free (RATE-009). 0 keeps bulk out of storage. At most the permits, db.pool_max less db.rare_pool_max."`
}

// RequestConns is the size of the requests' pool: db.pool_max less the rare
// reads' own pool (db.rare_pool_max), and so the admission permits
// (RATE-008).
func (d DB) RequestConns() int { return d.PoolMax - d.RarePoolMax }

// ReadsAtOnce is the most reads one answer runs at the same time: the
// smallest share of permits any key may hold, so an answer's own reads never
// queue behind each other, whatever its tier.
func (c *Config) ReadsAtOnce() int {
	if n := c.Tiers.Critical.PerKeyInflight; n > 0 {
		return min(n, c.Tiers.PerKeyInflight)
	}
	return c.Tiers.PerKeyInflight
}

// CardsBound is the permits one bundled card read may hold at once:
// admission.cards_inflight, or half of tiers.per_key_inflight rounded up when
// it is 0.
func (c *Config) CardsBound() int {
	if c.Admission.CardsInflight > 0 {
		return c.Admission.CardsInflight
	}
	return (c.Tiers.PerKeyInflight + 1) / 2
}

// Admission holds the admission controller's settings.
type Admission struct {
	AgingAfter        time.Duration `koanf:"aging_after" default:"500ms" validate:"min=0s,max=2s" desc:"A waiter older than this is promoted one tier, so no tier starves (RATE-010). 0s promotes every waiter at once."`
	EWMAAlpha         float64       `koanf:"ewma_alpha" default:"0.2" validate:"min=0.01,max=1" desc:"Weight of the newest storage service time in the moving average the wait estimate uses (RATE-011)."`
	CutHalfLife       time.Duration `koanf:"cut_half_life" default:"5s" validate:"min=0s,max=5m" desc:"Half-life of the hold time of the newest read a deadline cut: a refusal's Retry-After is never shorter than the queues take to drain at it. It never enters the wait estimate. 0s keeps Retry-After on the moving average alone."`
	ShedStatus        int           `koanf:"shed_status" default:"429" validate:"oneof=429 503" desc:"HTTP status of an overloaded refusal: 429 or 503. The problem type is overloaded either way, with Retry-After."`
	CardsInflight     int           `koanf:"cards_inflight" default:"0" validate:"min=0,max=16" desc:"Permits one bundled card read (listPlaceCards) may hold at once: its cards' storage reads take their permits one by one, as any read does, at most this many at a time, so one page never takes its key's whole share. The late cards (admission.late_cards_inflight) are held to the same number apart from the others. 0 is half of tiers.per_key_inflight, rounded up (2 of the default 3). At most tiers.per_key_inflight."`
	LateCardsTier     string        `koanf:"late_cards_tier" default:"standard" validate:"oneof=standard bulk" desc:"Tier the storage reads of the late place cards are admitted in (listPlaceCards: cityTraffic, roadContext, coaches), or the request's own when that is lower. They start together with the other cards and wait in a queue of their own (the tier's queue_len a key) behind every other read, whatever its tier; under load they are refused first, each as its own failed card. bulk also holds them to tiers.bulk.max_inflight."`
	LateCardsInflight int           `koanf:"late_cards_inflight" default:"3" validate:"min=1,max=16" desc:"Permits the reads of the late place cards (admission.late_cards_tier) hold at once, all keys together, the key that holds the fewest served first. The three cards' statements take 0.15 s together read again and about 0.45 s read first, so 3 permits serve 6 to 20 pages a second an instance."`
}

// Breaker holds the settings of the circuit breaker in front of storage
// (NFR-RES-002).
type Breaker struct {
	FailureThreshold int           `koanf:"failure_threshold" default:"5" validate:"min=1,max=100" desc:"Consecutive storage failures, within breaker.window, that open the breaker. Open, it answers 503 upstream-unavailable at once without touching storage."`
	Window           time.Duration `koanf:"window" default:"30s" validate:"min=1s,max=10m" desc:"Span in which the consecutive failures must fall; a failure later than this after the first of a run starts a new run."`
	OpenFor          time.Duration `koanf:"open_for" default:"15s" validate:"min=1s,max=5m" desc:"Time the breaker stays open; Retry-After says what is left of it. Then it admits breaker.half_open_probes trial reads."`
	HalfOpenProbes   int           `koanf:"half_open_probes" default:"2" validate:"min=1,max=16" desc:"Trial reads admitted after breaker.open_for; the first that succeeds closes the breaker, the first that fails opens it again, and other reads are refused meanwhile."`
}

// Metering holds the usage-metering settings (RATE-014).
type Metering struct {
	FlushInterval   time.Duration `koanf:"flush_interval" default:"30s" validate:"min=5s,max=5m" desc:"Interval of the batched usage write to the access store. A crash loses at most one interval of counts; one more flush runs on shutdown."`
	MaxKeysBuffered int           `koanf:"max_keys_buffered" default:"100000" validate:"min=100,max=1000000" desc:"Largest number of (key, hour, operation) counters held between flushes; the counts of a new counter beyond it are dropped and the drop is logged."`
	WriteTimeout    time.Duration `koanf:"write_timeout" default:"1s" validate:"min=100ms,max=10s" desc:"Deadline of one usage write; a failed write keeps its counts for the next flush."`
	RetentionDays   int           `koanf:"retention_days" default:"400" validate:"min=30,max=1825" desc:"Days a usage record is kept; keys prune removes older ones."`
}

// Ops holds the settings of the per-statement plan statistics (issue 340).
type Ops struct {
	SampleInterval time.Duration `koanf:"sample_interval" default:"0s" validate:"omitempty,min=1s,max=60s" desc:"Interval of the samples of the statement statistics behind GET /v1/ops/statements; 0 switches the operation off (feature-disabled). Needs the database to grant the service's role the statement statistics."`
	MaxWindow      time.Duration `koanf:"max_window" default:"300s" validate:"min=10s,max=300s" desc:"Longest window GET /v1/ops/statements answers; the samples of the last window are held in memory, one per ops.sample_interval."`
	PlanRefresh    time.Duration `koanf:"plan_refresh" default:"15m" validate:"min=1m,max=24h" desc:"Interval of the explain of every named statement: their query identifiers and generic plans, and the size of every relation a plan scans in full."`
}

// Day is the length of the day counts of this configuration
// (auth.expiry_warning_days, audit.retention_days).
const Day = 24 * time.Hour

// MaxKeyLifetime is the longest lifetime a key may be issued with: 1 095
// days, the upper bound of auth.default_expiry (SEC-040).
const MaxKeyLifetime = 1095 * Day

// Cache holds HTTP caching and the in-process result cache
// (Performance-and-Caching).
type Cache struct {
	Enabled           bool          `koanf:"enabled" default:"true" desc:"Send ETag and Cache-Control on data answers, answer a matching If-None-Match with 304, and keep the result cache. false sends Cache-Control: no-store and caches nothing."`
	MaxBytes          int           `koanf:"max_bytes" default:"33554432" validate:"min=0,max=1073741824" desc:"Byte budget of the result cache's stored bodies; the least recently used entry is dropped first. 0 stores no body (ETag and 304 still work)."`
	MaxEntryBytes     int           `koanf:"max_entry_bytes" default:"524288" validate:"min=1024,max=16777216" desc:"Largest body the result cache stores, in bytes. At most cache.max_bytes when that is above 0."`
	MaxEntries        int           `koanf:"max_entries" default:"10000" validate:"min=1,max=1000000" desc:"Most entries the result cache holds, with or without a body; the least recently used entry is dropped first. Each entry also counts against cache.max_bytes with its key, validator, versions and headers."`
	VersionsTTL       time.Duration `koanf:"versions_ttl" default:"2.5s" validate:"min=100ms,max=60s" desc:"How long one read of the source families' freshness versions is reused to answer If-None-Match before the handler runs; the service reads them in the background, each read starting the TTL less the last read's duration and a tenth of the TTL after the last one, and a request reads them itself only when the last read is older. Longer than db.rulings_stale_for, the kept outcome of the source rules (db.kept_family_rulings) is unused most of the time: it needs a versions read no older than that."`
	CardsFailedMaxAge time.Duration `koanf:"cards_failed_max_age" default:"15s" validate:"min=1s,max=5m" desc:"Max-age a place-cards answer (listPlaceCards) keeps at most while one of its cards failed for a passing cause (a 5xx, 429 or 408): the card is asked again this soon. The default is breaker.open_for's, the time an open storage breaker refuses reads anyway. A card refused for good (another 4xx) does not shorten it."`
	EmptyMaxAge       time.Duration `koanf:"empty_max_age" default:"30s" validate:"min=1s,max=5m" desc:"Longest max-age of an answer that lists nothing and so credits no source (an operation of the place cards: listCityTraffic, listRoadContext, listCoachDepartures, listParkingBays, listNearby, listStopBoards, listSpeedCameras), never above its domain's cache.max_age: it is sent with an ETag and is read again after this long. Without a validator one empty card would make the whole place-cards answer (listPlaceCards) no-store."`
	PendingHold       time.Duration `koanf:"pending_hold" default:"20s" validate:"min=0s,max=5m" desc:"How long an answer that shows a text's translation as pending is kept after it is read, though the translation is made meanwhile: an answer with many such texts is so read anew at most once in this time, not at each of them. Then one request reads it anew, and the others are answered from the copy until it is there. 0 reads it anew at the first translation."`
	FuelBoard         time.Duration `koanf:"fuel_board" default:"60s" validate:"min=0s,max=60s" desc:"Max-age the national fuel board (getFuelBoard) is sent with, private only: the browser that asked may reuse it this long; no ETag, no Last-Modified, never a shared copy and never the result cache (the data steward's ruling FB8, amended 2026-12-11). At most 60s; a larger value refuses to start. With cache.enabled false it is sent no-store."`
	// PagesMaxAge and PagesStaleWhileRevalidate hold the motorway pages'
	// answers (conditions, an exit, along: httpapi's heldOperations).
	PagesMaxAge               time.Duration `koanf:"pages_max_age" default:"30s" validate:"min=0s,max=5m" desc:"How long a motorway page's answer (getMotorwayConditions, getMotorwayExit, listMotorwayAlong) is replayed from the result cache as of its read, whatever its families' versions did since, and its Cache-Control max-age; its ETag is the hash of its data, so a 304 answers while its rows are the same. 0 holds none: those answers are cached as every other is."`
	PagesStaleWhileRevalidate time.Duration `koanf:"pages_stale_while_revalidate" default:"60s" validate:"min=0s,max=1h" desc:"How long past cache.pages_max_age a motorway page's answer is still replayed while one request reads it again (Cache-Control stale-while-revalidate): the other requests for it are answered from the copy, not made to wait. Never past the answer's stale allowance from its read (the smallest cache.stale_if_error of its families' domains), and none at all for an answer a family in cache.no_stale_families is read in."`
	// NowMaxAge and NowStaleWhileRevalidate hold Germany now's answer
	// (getGermanyNow) the same way.
	NowMaxAge               time.Duration     `koanf:"now_max_age" default:"60s" validate:"min=0s,max=5m" desc:"How long Germany now's answer (getGermanyNow) is replayed from the result cache as of its read, whatever its families' versions did since, and its Cache-Control max-age (at most its families' own max-age); its ETag is the hash of its data, so a 304 answers while its tiles are the same. 0 holds none: it is cached as every other answer is."`
	NowStaleWhileRevalidate time.Duration     `koanf:"now_stale_while_revalidate" default:"60s" validate:"min=0s,max=1h" desc:"How long past cache.now_max_age Germany now's answer is still replayed while one request reads it again (Cache-Control stale-while-revalidate): the other requests are answered from the copy, not made to wait. Never past the answer's stale allowance from its read, as cache.pages_stale_while_revalidate."`
	MaxAge                  CacheMaxAge       `koanf:"max_age"`
	StaleIfError            CacheStaleIfError `koanf:"stale_if_error"`
	NoStale                 []string          `koanf:"no_stale_families" default:"" desc:"Source families whose answers are never served stale: an answer read from any of them is 503 while storage is unavailable, whatever cache.stale_if_error allows its domain. Comma-separated in the environment."`
}

// CacheStaleIfError is the stale allowance of each data domain (NFR-RES-004,
// PROT-047): while storage is unavailable or the deadline runs out, a stored
// answer read no longer than this ago is served with the served_stale warning
// and its true Age instead of 503, and its body is kept this long even past
// its max-age. An answer from several domains takes the smallest; 0s serves
// nothing of that domain stale. It has the fields of CacheMaxAge, so a domain
// is looked up the same way.
type CacheStaleIfError struct {
	Places        time.Duration `koanf:"places" default:"5m" validate:"min=0s,max=1h" desc:"Stale allowance of place answers."`
	Roads         time.Duration `koanf:"roads" default:"5m" validate:"min=0s,max=1h" desc:"Stale allowance of road-condition answers."`
	Energy        time.Duration `koanf:"energy" default:"5m" validate:"min=0s,max=1h" desc:"Stale allowance of charging and hydrogen answers (a fuel answer is never cached)."`
	Parking       time.Duration `koanf:"parking" default:"5m" validate:"min=0s,max=1h" desc:"Stale allowance of parking answers."`
	Transit       time.Duration `koanf:"transit" default:"5m" validate:"min=0s,max=1h" desc:"Stale allowance of departure and disruption answers."`
	Accessibility time.Duration `koanf:"accessibility" default:"5m" validate:"min=0s,max=1h" desc:"Stale allowance of accessibility answers."`
	Weather       time.Duration `koanf:"weather" default:"5m" validate:"min=0s,max=1h" desc:"Stale allowance of weather answers."`
	Rules         time.Duration `koanf:"rules" default:"5m" validate:"min=0s,max=1h" desc:"Stale allowance of driving-rule answers."`
	Default       time.Duration `koanf:"default" default:"5m" validate:"min=0s,max=1h" desc:"Stale allowance of an answer from a domain not listed above."`
}

// CacheMaxAge is the Cache-Control max-age of each data domain; an answer
// from several domains takes the smallest.
type CacheMaxAge struct {
	Places        time.Duration `koanf:"places" default:"24h" validate:"min=1s,max=168h" desc:"max-age of place answers."`
	Roads         time.Duration `koanf:"roads" default:"60s" validate:"min=1s,max=168h" desc:"max-age of road-condition answers."`
	Energy        time.Duration `koanf:"energy" default:"60s" validate:"min=1s,max=168h" desc:"max-age of charging and hydrogen answers (a fuel answer is never cached: private, no-store)."`
	Parking       time.Duration `koanf:"parking" default:"60s" validate:"min=1s,max=168h" desc:"max-age of parking answers."`
	Transit       time.Duration `koanf:"transit" default:"30s" validate:"min=1s,max=168h" desc:"max-age of departure and disruption answers."`
	Accessibility time.Duration `koanf:"accessibility" default:"60s" validate:"min=1s,max=168h" desc:"max-age of accessibility answers."`
	Weather       time.Duration `koanf:"weather" default:"300s" validate:"min=1s,max=168h" desc:"max-age of weather answers."`
	Rules         time.Duration `koanf:"rules" default:"24h" validate:"min=1s,max=168h" desc:"max-age of driving-rule answers."`
	Default       time.Duration `koanf:"default" default:"30s" validate:"min=1s,max=168h" desc:"max-age of an answer from a domain not listed above."`
}
