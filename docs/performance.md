# Performance and caching

This page describes how the service keeps its answers fast and cheap to
repeat, and how that is tested. Every figure on it is a design target or an
assumption of the benchmark fixtures. None is a measurement of a deployed
service.

## Latency budgets (NFR-PERF-003)

Every operation belongs to an endpoint class. The class sets its p50, p95 and
p99 budget:

| Class | p50 | p95 | p99 |
|---|---|---|---|
| conditional (a 304) | 5 ms | 10 ms | 30 ms |
| lookup | 40 ms | 120 ms | 300 ms |
| near | 60 ms | 200 ms | 500 ms |
| along (a motorway's conditions) | 120 ms | 400 ms | 900 ms |
| composed | 300 ms | 800 ms | 1500 ms |

NFR-PERF-003 also sets budgets for two classes no operation has yet:
transit (80, 250, 600 ms) and history (150, 400, 1000 ms). Each is added to
the class file with its first operation. The road reads brought along in:
a motorway's conditions are along, the conditions near a position near, and
one road situation a lookup. The weather warnings at a position are near (a
point in the warning areas), and the driving rules on a topic a lookup.

The budgets come from two files:

- `test/perf/classes.tsv` holds the class table.
- `test/perf/operations.tsv` gives every operation its class.

`internal/perf` reads both files and refuses three kinds of class:

- one out of order (p50 ≤ p95 ≤ p99 is required);
- one that reaches the configured request deadline (`deadline.request`, at most 2 s);
- one that no operation uses (the conditional class is every operation's 304).

`TestEveryOperationHasABudget` fails on any of these:

- an operation without a class;
- a class row for an operation that does not exist;
- a catalogue where half or fewer of the operations have a p95 within 200 ms.

**Adding an operation:**

1. Add a row to `operations.tsv`.
2. Add a request for the operation to `targetsOf` in `internal/perf/perf_integration_test.go`. The benchmark fails on an operation it cannot ask.

## The benchmark leg

The `Benchmark leg` job of CI runs `internal/perf` against PostGIS with the
CI fixture profile and `-perf.assert`.

**How it measures:**

- Each request goes through the real handler, store and middleware.
- The HTTP result cache is off, so every request reads storage.
- There is a warm-up first, then the timed requests. Four requests run at a time.
- The leg reports p50 and asserts p95 and p99 for each operation. For the
  conditional class it asserts the 304 of a data operation.
- The integration job runs the same tests with the race detector as a smoke
  test. It reports the latencies but does not assert them.

**What the leg does not measure:**

- the network or TLS;
- compression on a real link;
- a database much larger than the fixtures;
- the open arrival model of a load generator.

Its percentiles are the service boundary's on a CI runner. With the `ci`
profile they are a regression guard, not a capacity statement. The
measurement that counts for a release is the run with the release profile,
`-perf.profile=benchmark`, whose data volume is the one the budgets are set
for.

Flags (after `-args`): `-perf.assert`, `-perf.samples` (timed requests per
operation) and `-perf.profile` (`tiny`, `ci` or `benchmark`).

## Conditional requests and the result cache (NFR-PERF-005, NFR-PERF-006)

**Validators.** A data answer carries an `ETag` derived from four things:

- the request: the operation, path, query, `Accept`, `Accept-Language` and the caller's licence permissions;
- the version of every data family the answer was read from, which is the
  family's own version together with its data instant (`dataAsOf`), so a
  family whose data instant moves has a new version even when nothing else
  about it changed;
- the licence register the answer was read under: a fingerprint of every
  family's terms (use classes, acceptance, register version), attribution,
  licence, publisher and notes;
- what the answer states that the clock alone changes: each family's
  `stale` flag, each charge point's shown state, the sites a `free_min`
  filter kept, a road answer's lamp with its reason, and a weather
  answer's lamp.

A road conditions answer rests on more than the families it attributes: its
lamp reads every roads and weather family the caller may use, whether or not
one contributed. Its validator also carries, for each of those families, the
data version and the version of its newest confirmation (the instant, the
interval and whether its updates are paused), and a fingerprint of the
lamp's reference rows: which families cover each state's traffic messages,
and each junction's state. A family it read that has no data yet is recorded
as such, so its first data ends the answer.

A weather answer's lamp reads every weather family the caller may use, and
its validator carries the data version of each of them, whether or not one
contributed a warning; a family with no data yet is recorded as such. A
driving-rules answer carries a fingerprint of the curated rule rows (every
topic and every rule), which have no freshness version of their own, so an
edited rule ends it.

An answer of the place cards' operations that lists nothing (no bay, coach,
measured street or road context near the position) credits no family, so no
version tells when it changes. Its validator is its content with the
register's fingerprint, and it is read again after `cache.empty_max_age`
(30 s, never above its domain's max-age). Without it, one empty card made
the whole place-cards answer `no-store`.

A coach departures answer rests on every family of the timetable it was read
from and on the families that hold predictions, whether or not one is stated,
so a later cancellation ends it. It, the city traffic and the road context
also carry their content and are read again after their max-age: a source
that states nothing now may say something, and a departure enters the window
with the clock.

A source's own facts (`source_facts`: whether it may be shown, to whom, for
which uses, in which domain and with which notes) are part of the register's
fingerprint and of the probe that decides whether it is read again, so a source held back ends every answer
read before, of every operation.

The versions and the register fingerprint are read in one snapshot,
**before** the operation reads its data, and the answer is tagged with
them. An answer is therefore never tagged with versions newer than its data:
at worst it is tagged with older ones, and the next check reads it again.

A repeated request with `If-None-Match` is answered `304 Not Modified` while
all of these hold:

- no family it read has a new version (for a road conditions answer: no
  family its lamp read has a new data or confirmation version, and the
  lamp's reference fingerprint is the same; for a weather answer: no family
  its lamp read has a new data version; for a driving-rules answer: the
  rule rows' fingerprint is the same);
- the register fingerprint is the same;
- the clock has not reached the instant the answer changes by itself: a
  family turning stale (its data older than `staleAfterS`), a charge point's
  report passing the status age limit (`charging.status_max_age` or its
  family's threshold), a site's report leaving a `free_min` filter, or a
  report dated after the read taking effect (storage reads no report dated
  after now; the earliest such report of the points shown, or of any
  parking site within the radius whether `free_min` keeps it or not, ends
  the answer). For the road answers: a family the lamp read turning stale,
  its confirmation lapsing (three intervals after it), a situation or a
  weather warning in the scope starting or ending, or an ended situation
  leaving `roads.ended_retention_h`. For a weather answer: a family its
  lamp read turning stale, or any warning placed at the position starting
  or ending, whatever `min_level` and `hazards` keep.

A 304 runs no feature read. The versions are read once per
`cache.versions_ttl` for all requests, as the service's own read: it carries
no caller, so it is admitted as a service read and never under the tier of
the request that happened to ask. It does take a storage permit like any
other read, and in the storage budget shared with other readers it is a
standard read (NFR-CAP-002), the same as readiness: see
[rate-limits.md](rate-limits.md), Gate 5, step 2.

**The result cache.** A full answer is kept in memory, within these limits:

- `cache.max_bytes` for the whole cache, counting each entry's key,
  validator, versions, headers and body, plus a fixed overhead per entry;
- `cache.max_entry_bytes` for one body;
- `cache.max_entries` entries, with or without a body.

The least recently used entry goes first. A body is kept until its max-age
ends, or until its stale allowance ends when that is later (below); the
entry stays without it, so its validator still answers a 304.

A repeat with no validator is served from memory under the same conditions
as a 304. A replayed answer carries its own `requestId`, but the
`generatedAt`, `dataAsOf` and `ageS` of the request that built it. It also
carries an `Age` header: the whole seconds since that read (RFC 9111). The
data's age now is `ageS` plus `Age`. An answer read for this request carries
no `Age`, and neither does a 304: it tells the client its copy is current
now, so its max-age counts from the 304. (An `Age` counted from the first
read would pass max-age once the stored body expired, and the client would
revalidate on every request.)

**Identical concurrent requests** share one storage read. The first runs it,
and the others wait for its answer within their own deadline. A request
whose deadline ends while it waits is answered `deadline-exhausted`; it
starts no read of its own. The others take the first one's answer whether it
is stored or not: an answer that is never stored (below) or whose body is
over `cache.max_entry_bytes` still answers every request that waited for it,
each under its own `requestId`.

**What is never stored or validated:**

- an error;
- an answer from a family without a version;
- an answer read when the versions could not be read first;
- an overview with a part that is not ok (meta.parts).

Such an answer carries no `ETag` and `Cache-Control: no-store`, so no cache
downstream keeps it either, and an `If-None-Match` never matches it.

**Headers on a data answer:**

- `Cache-Control: private, max-age=N` (or `no-store` for an answer that is
  never stored, above), where N is the smallest
  `cache.max_age.<domain>` among the domains it answers from (for a road
  conditions or weather answer, also those its lamp read), and never
  past the instant the answer changes by itself;
- `Last-Modified` from the newest data instant;
- `Vary` on the credentials, `Accept`, `Accept-Language` and `Accept-Encoding`.

`cache.enabled: false` sends `Cache-Control: no-store` and turns off the
validators and the result cache.

## Serving a stored answer while storage is down (NFR-RES-004, PROT-047)

When storage cannot answer a request (the answer would be `503`
`upstream-unavailable` or `deadline-exhausted`), the stored answer of the
same request is sent instead, as a `200`, if it was read no longer than
its domain's stale allowance ago: `cache.stale_if_error.<domain>`, with the
domains of `cache.max_age` (default five minutes each). An answer read from
several domains takes the smallest; a road conditions answer counts the
domains of the families its lamp read, and is never served stale when one of
those families is in `cache.no_stale_families`. A weather answer is the
same, and is never served stale at or after the next start or end of a
warning placed at its position: from then on it would state a warning that
is no longer in force, or miss one that is. It carries:

- the `served_stale` warning in `meta.warnings`, whose detail says how many
  seconds ago it was read;
- an `Age` header with those seconds, so the data's age now is still
  `ageS` plus `Age`;
- this request's `requestId`;
- `Cache-Control: no-store` and no `ETag`, so nothing downstream keeps it or
  revalidates against it.

To make this possible, a body is kept for the stale allowance even after its
max-age ends; it is never replayed as fresh past its max-age. Such bodies
count against `cache.max_bytes` like any other and are dropped least recently
used first, so a longer allowance than max-age holds more bodies at once: with
the defaults, an answer's body stays up to five minutes instead of 30 to 60
seconds. A cache that fills drops the bodies asked for least recently, which
then cannot be served stale; raise `cache.max_bytes` or shorten the allowance
of a domain whose bodies crowd the others out.

Requests waiting on the same read as a request storage could not answer are
answered stale with it, when they may be, and never ask storage again; one
whose own deadline ends while it waits is answered stale too, when it may be.

Nothing is served stale:

- when the stale allowance of a domain the answer was read from is `0s`;
- for an answer read from any family listed in `cache.no_stale_families`;
- when the answer was read under another licence register than the one last
  read successfully, because the answer must then pass the licence gate
  again: while storage is down the register cannot be read, and the last one
  read is what the answer is held to;
- before any register was read at all;
- for any other refusal: an overloaded `503`, a `403`, a `404`;
- for a request that never had an answer stored.

In each of these cases the request gets the answer it would get without the
cache.

## Compression

A body of at least `http.compress_min_bytes` is compressed:

- with Brotli or gzip, whichever the client prefers;
- at `http.compress_level`.

A smaller body, a 304 and an already encoded answer are left alone.

## Storage access (NFR-PERF-004)

**Partitioning.** Time-series relations of the data contract are partitioned
by observation time. The database release `database.pin` names, which
every test database is migrated to, declares that partitioning, and adds a
default partition and the indexes the reads use:

- the newest observation per item;
- GiST indexes on the locations;
- child lookups.

`TestNoSequentialScanOfTimeSeries` runs every operation once and captures
each read statement it sends. It then explains each statement twice, as a
custom plan with its real arguments and as a generic plan. It fails on any
of these:

- a sequential scan of a time partition;
- no statement reading a time series at all.

It explains with `enable_seqscan = off`, which prices sequential scans out:
the planner then takes one only when no other path exists. The test
therefore proves that an index path exists for every read of a time series,
not that the planner picks it at normal prices. On the small fixture tables
a sequential scan is often the cheaper plan.

**Pool settings.** `db.query_exec_mode` and `db.statement_cache_capacity`
choose how statements are prepared and how many prepared statements are
kept per connection.

**Connection lifetime.** `db.max_conn_lifetime` and `db.max_conn_idle` are
12 hours by default. The default was 30 minutes until 2026-11-30, and that
was too short for the plan cache. Postgres keeps a prepared statement's
generic plan only after five custom plans of that statement on the same
connection. Each closed connection takes its statements and their settled
plans with it.

The charging reads are asked a few dozen times an hour, spread over the
pool. On prod at 30 minutes, the four pooled connections were 4 to 19
minutes old, and a connection seldom ran a statement five times before it
closed. As a result the reads were planned on nearly every call
(`pg_stat_statements` plans/calls since 2026-11-14):

- `api_charging_places_near`: 283/283, up to 1.4 s of planning;
- `api_charging_site_addresses`: 384/1138;
- `api_charging_register_address`: 234/247.

In one session the same statement settles on its generic plan after the
fifth run, plain or opaque, and plans in about 0.2 ms after that. The
longer lifetime lets a connection reach those five runs, with
`plan_cache_mode` left at `auto`.

A long lifetime does not keep a broken connection. A read on a connection
the server has closed fails, and the pool drops that connection when the
read ends. The pool also pings a connection that has been idle for more
than a second before handing it out. So a restart of the database costs at
most one failed read per pooled connection, and each later read opens a new
one. `TestThePoolReplacesAConnectionTheServerClosed` holds this.

All keys named here are documented, with defaults and bounds, in
[configuration.md](configuration.md). The conformance test
`TestEveryKeyChangesBehaviour` proves that each key changes what the service
does.

## Per-statement plan statistics

`GET /v1/ops/statements` (scope `ops`) answers, for every named statement
the service runs on its database, the executions, plannings, planning and
execution time, rows, blocks read and temporary blocks over a window of up
to `ops.max_window`, and the nodes of its generic plan with the relations
it scans in full, each with its size on disk and the planner's estimate
of its rows (`pg_class.reltuples`; null while the relation was never
analysed), so a gate can judge a full scan by the table's rows.

- **Mapping a name to the statistics.** The database's statement
  statistics (`pg_stat_statements`) know a statement by its query
  identifier, not its name. The service explains each named statement's
  text, `EXPLAIN (VERBOSE, GENERIC_PLAN, FORMAT JSON)`, which plans it with
  its parameters unknown, as a prepared statement's generic plan is, runs
  nothing, and states the query identifier the statistics keep the
  prepared statement's executions under. No query text is matched.
- **Read from memory.** The counters of the service's own role in its own
  database, top-level executions only, are sampled every
  `ops.sample_interval`, and the statements explained every
  `ops.plan_refresh`; a call reads the samples held, so it costs the
  database nothing. A window is the difference of two samples; a counter
  that fell (the statistics evicted and re-created the entry) counts
  wholly in the window. `held: false` is a statement the statistics hold
  no entry for. A statement whose plan was explained anew to another query
  identifier inside the window counts from the first sample that asked for
  the new identifier (its `since`), never from a sample that did not ask
  for it, so its lifetime counts never pass for the window's.
- **Of each twin, the one served.** Of a statement and the twin a newer
  viafrei-database release serves faster, only the one the schema's facts
  pick is listed and explained.
- **What the database must grant.** The service's role reads the
  statistics through `pg_stat_statements(boolean)`, which the database
  grants it; the library is preloaded with `track_planning` on. Until the
  grant is there, keep `ops.sample_interval` at 0: the operation answers
  `feature-disabled`.
- **What the explains cost the statistics.** Each explain is a utility
  statement, so with `pg_stat_statements.track_utility` on, every named
  statement the service lists adds one entry of its own to the statistics
  (about 180 today, one per listed statement), each re-counted once per
  `ops.plan_refresh`. Size `pg_stat_statements.max` with them in: an entry
  evicted for want of room is a statement whose counters restart.
- **Every planning is counted.** `plans` counts each planning the
  statistics record: a prepared statement's first five runs on a
  connection are planned with their values (custom plans) before the plan
  cache weighs its generic plan, so a window that holds a connection's
  warm-up counts them. A check that a statement reuses its cached plan
  reads a window that starts after warm-up; after it, `plans` above zero
  for a statement that ran is a re-planning.
- **A warm-up ends with calls, not with minutes.** Every connection plans a
  statement six times: five custom plans and the generic one. A statement
  asked rarely spreads its calls over the pool, so its warm-up lasts until
  each connection that runs it has run it six times. Measured on prod on
  2026-12-25 (#566), a window from 4 to 10 minutes after the connections had
  opened: `api_parking_near_families` 131 plans in 235 calls,
  `api_feed_check` 132 in 222, `api_parking_road` and
  `api_parking_next_road` 121 in 203 each. An hour later, on the same
  connections and with `plan_cache_mode` at `auto`, 205 calls of
  `api_parking_near_families` and 265 of `api_charging_in_radius` made no
  plan at all, and over its life the first has 4,197 plans in 126,618 calls
  (3 %). Only these two were measured in both windows; nothing is claimed
  of the others. So a share of plans over a limit is a re-planning only when
  a second window, later on the same connections, shows it again. A statement
  that really is planned at every call shows it there too.
- **A nearest read asks for the table's source first.** A nearest-neighbour
  read that keeps the rows of some sources walks its whole index when none of
  them has a row there. That happened on prod on 2026-12-25, for 70 minutes: a
  catalogue row took the addresses' source out of the list of sources, every
  description of a position walked 19.6 million addresses to its deadline and
  was answered with a 503. A table that one source fills is now asked for that
  source before anything else (`ofFamilies`) by every statement that filters
  it by source, and a walk for a place of a kind ends at its reach. The
  gazetteer has four sources and 390,000 rows; its reads for families that
  hold none of it took 135 ms at most. Without the source the reads take 0.1 to 0.3 ms, with it
  1 to 7 ms (prod, warm, 2026-12-25). The description then answers what else it
  has, with `meta.partial` true, and each read of the register logs an error
  that names the source.
- **The three that were planned at nearly every call.** Over their lives
  (2026-12-25, prod): `api_speed_official` 26,366 plans in 26,137 calls,
  `api_speed_osm` 23,194 in 22,993, `api_punctuality_snapshot_age` 61,590 in
  81,547. The two camera reads were ours: they were sent with bare
  parameters, and with a small circle bound the plan for that circle was
  always priced below the generic one (55 against 115), so PostgreSQL never
  kept the generic plan. That cost 0.9 ms of planning for 0.2 ms of reading.
  Their parameters are read opaque now, as those of
  `api_speed_official_place` are, and both plans are priced alike (115 and
  116 at Hamburg, 10 km), so a connection keeps its generic plan after five
  calls. The third has no parameter and one plan. Its table is written whole
  with every punctuality snapshot and analysed after it, and an analysis
  makes every connection plan the statement again: 0.4 ms, off every
  answer's path (the readiness detail asks it). No statement text changes
  that, so it stays as it is.
- **Why the service does not plan ahead.** Planning every warmed statement
  five times as a connection opens would move the same work to the start of
  every instance, for connections and statements that may never meet. The
  parameters are read opaque and drifted plans are renewed
  (`db.plan_history_check`), so nothing plans a settled statement again but
  a new analysis of a table it reads.

### The plan check

`viafrei-api plan-check` judges one answer of `GET /v1/ops/statements`: each
statement's plans, scans, temporary blocks and time per call. It reads no
database and asks nothing of the network. The rules are in the package
documentation of `internal/plancheck`; the list it judges by,
`internal/plancheck/statements.json`, is in the binary, so a release carries
the list of its own statements and refuses (exit 2) a read of another version.

```sh
docker run --rm -i --network none --platform linux/amd64 \
  ghcr.io/mavrovde/viafrei-api@sha256:DIGEST \
  plan-check -api-version vX.Y.Z -window 300 < read.json
```

| Exit | Meaning |
|---|---|
| 0 | every statement is inside the rules |
| 1 | at least one is not: a line `✗ PATH STATEMENT: …` for each |
| 2 | could not check: a wrong flag, another version, a read that is short, idle or of another form, or a statement that cannot be judged (`? PATH STATEMENT: …`) |

The list holds every named statement and every operation that can run it.
`make generate` writes it from the code (`internal/plancheck/planlist`), and
CI is red when a statement has no entry or its text changed and its entry did
not. The rest is a decision, written into the entry by hand:

- A changed text keeps the budget of the text before. If it is right that it
  costs more, say why in the entry's `remeasure`: the limit of the
  operation's latency class then holds until production has measured it.
- A statement that replaces others names them in `successor` (`replaces`,
  `basis`) before `make generate`, and carries the lowest budget they had.
- `go run ./internal/plancheck/planlist -read read.json` takes the figures of
  statements that are new, changed or to be measured again from a read of
  production; one whose text is the same keeps the figures it has.
- A large scan is accepted in `acceptedScans` only with what production's
  `EXPLAIN (ANALYZE, BUFFERS)` showed.
