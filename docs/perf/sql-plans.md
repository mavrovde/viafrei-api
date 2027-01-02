# SQL plans: the API's statements on the platform's tables

The API reads the platform's base tables only; no contract view remains.
Each read is a named prepared statement (`api_<what>`) with typed
parameters, prepared once per connection. Every parameter is read through
a subquery (`(select $n::type)`), so a custom plan sees no more than the
generic one and the plan cache settles on its generic plan after the five
custom plans; `plan_cache_mode` stays `auto`.

How each statement is proved:

- **Rows.** In every integration test each named statement first runs
  beside the view statement it replaced, in a savepoint of the same
  transaction, under the custom and under the generic plan; the suite fails
  on other rows, and a full run fails on a statement no test ran. The tuned
  statements were also run beside their view statements on prod, in one
  snapshot (same rows: affected stations, affected places, facilities,
  station search, the energy and road summaries).
- **Plans.** On prod, read only, with the host load at or under 20:
  `PREPARE`, eight `EXECUTE`s, `pg_prepared_statements` (generic/custom
  plans), `EXPLAIN (ANALYZE, BUFFERS)`, `DEALLOCATE`, one transaction per
  statement, under the settings a read starts with (`store.ReadSettings`:
  `jit` off and, since 2026-12-02, `max_parallel_workers_per_gather = 0`).
  `3/5` below means the generic plan was chosen from the sixth run:
  settled. Figures recorded before 2026-12-02 were taken with parallel
  workers allowed (the server's default, 2); the statements whose plan
  that changed are listed in "Parallel query off" below, with their
  figures again.

## Statements (lane A: stations, disruptions, national, readiness)

Times in ms on prod, p50/max of eight runs at host load 8–14 (Berlin
evening, 2026-11-23). "View" is the view statement this one replaced, from
the earlier replay of the same arguments (another hour, another load);
equal buffers mean the same plan, and a difference in time is the host.

| Statement | New p50/max | Plans g/c | Buffers | View p50/max | What changed | Platform twin |
|-|-|-|-|-|-|-|
| api_places_page | 10–40 | settled | small | — | parameters opaque, motorway source gate | site place search |
| api_kreis_names | < 5 | settled | small | — | mechanical | site place search |
| api_station_by_id | 2.0/8.1 | 3/5 | 30 | 1.4/2.0 | mechanical | station page |
| api_stations_page_NN (text) | 51/156 | 3/5 | 375 | 14.9/8194 (never settled, 0/8) | one statement per search shape | site station search |
| api_stations_page_NN (near) | 52/112 | 3/5 | 10 117 | (as above) | per shape | site nearby |
| api_stations_page_NN (near, railway) | 126/571 | 3/5 | 35 170 | (as above) | per shape | site nearby |
| api_stations_page_NN (code) | 454/588 | 4/5 | 14 192 | 6 464 (per shape, before) | per shape, code narrowed by the stops' id index and the EVA register | station page by code |
| api_board_calls | 122/200 (three stations, one to three hours) | 4/5 | 58 684 | over 60 s (a live window; 19 ms only on a day with no calls) | the trip's other calls and its last stop read on the stop times' trip key: the view statement hashed every scheduled call of the network | station board |
| api_station_facilities | 214/356 | 3/5 | 5 863 | 981/1 433 | only the refs of the station's DHID | station lifts |
| api_affected_alerts | 22/27 | 3/5 | 1 100 | 5.7/15 | mechanical (same buffers) | station disruptions |
| api_affected_lifts | 72/129 | 3/5 | 9 248 | 72/146 | mechanical | station lifts |
| api_affected_calls | 2 495/4 663 | 3/5 | 110 562 | 7 293/11 597 | recently checked sources read once; sums and sources in one aggregate per station (a join of two aggregates looped, 9 s under load) | station disruptions |
| api_affected_places | 430/1 263 | 3/5 | 16 786 | 5 668/6 873 | refs found through the stops' indexes | station disruptions |
| api_service_alerts | 42/112 | 3/5 | 352 | — | mechanical | region alerts |
| api_alerts_summary | 21/49 | 3/5 | 369 | — | mechanical | region alerts |
| api_area_punctuality_snapshot | 0.18/0.20 (834 rows of the prod snapshot, 2026-12-21) | 3/5 | 26 | 404 for a Land, 227 for a Kreis (its two window statements on prod, 1 207 to 9 861 buffers, 2026-12-21) | read from the snapshot of every area the platform computes once a minute (#507; the computing read took 3.5 s on prod) | region punctuality |
| api_punctuality_snapshot_age | < 1 | settled | 26 | — | the readiness detail | health |
| api_area_trips | 2.2/2.7 | 3/5 | 0 | 1.3/2.1 | mechanical | region punctuality |
| api_line_in_timetable | 37/59 | 3/5 | 368 | 69/97 | mechanical | line pages |
| api_national_energy | 1 309/1 509 | 3/5 | 246 135 | 4 547/8 445 (675 045; 7 268 inlined, same hour) | source rules once per family; points counted per site first (A/B in one session: 1 901 against 2 265) | national page |
| api_national_roads | 1 757/2 355 | 3/5 | 118 008 | 3 938/6 511 (235 971, the view inlined, same hour) | events in force read once for both parts; source rules matched once per family (A/B in one session: 1 561 against 1 811) | national page |
| api_national_parking | 176/253 | 3/5 | 1 406 | 109/152 | mechanical (same buffers) | national page |
| api_national_accessibility | 439/472 | 3/5 | 43 299 | 1 325/1 491 (785/941 earlier) | each station ref mapped to its stop place once, not per facility | national page |
| api_national_weather | 225/352 (288 beside the view's 398, one snapshot) | 3/5 | 19 267 | 27/40 at an hour with few warnings; 398 with 20 535 in force | mechanical | national page |
| api_national_transit | 6.8/63 | 3/5 | 0 | 2.2/4.2 | mechanical | national page |
| api_storage_answers | < 1 | — | 0 | — | readiness: storage answers; the contract version is the build's | — |

The other families are listed by their lanes below: lane B (features,
fuel, hydrogen, sharing, bays, speed, lorry, POI, address, weather,
coverage, freshness, register, train board) and lane C (locations, states,
lookup, nearby, catalogue, roads, road shapes).

## Statements (lane B: features, fuel, hydrogen, sharing, bays, speed, lorry, POI, address, weather, coverage, freshness, register, train board)

Each named statement of the store, proved on prod read-only (a repeatable
read, read-only transaction as the API's role reads, `jit` off and, since
2026-12-02, no parallel workers, statement timeout 15 s): prepared once, executed ten times with ten argument sets,
then `pg_prepared_statements` read for the plans taken and the last
execution explained with `analyze, buffers`. "Before" is the view statement
it replaced, as `pg_stat_statements` held it on prod the same day (mean per
call). Times are per execution, after the first.

| statement | before (view) | after | plans (generic/custom) | plan of the last execution |
|-|-|-|-|-|
| api_weather_warnings_page | 421 ms mean, up to 1.4 s | 1.6-2.5 ms | 5 / 5 | bitmap AND of the open rows' area index (`weather_warnings_live_area_geom`) and the area index |
| api_weather_warnings_here | (same read as the page) | 1.2-2.8 ms | 5 / 5 | the same bitmap AND |
| api_weather_cell_at | 1077 ms mean | 2-3.3 ms | 5 / 5 | bitmap scan of the area index (geography), every row withdrawn included |
| api_weather_cell_warnings | not separately held | 53-150 ms | 5 / 5 | bitmap OR on `weather_warnings_live_cell`; the name branch has no index (db item: an index on `area_desc` of the open rows) |
| api_weather_cell_named | 346 ms mean | 160-225 ms (1 s cold) | 5 / 5 | sequential scan: no index on `area_desc` (db item: an index on `area_desc`) |
| api_rule_topic | under 1 ms | 0.3-1.8 ms | 15 / 5 | sequential scans of the two small rule tables |
| api_zones_at | under 1 ms (fixture-size view) | 0.4-8 ms | 5 / 5 | index scan of `lez_zones_open_geom_m` |
| api_zone_entries | 1 ms | 0.13-0.3 ms | 5 / 5 | sequential scan of the curated list (about 100 rows) |
| api_zone_entry_named | under 1 ms | 0.08-0.2 ms | 5 / 5 | the same |
| api_fuel_near | 116 ms mean | 5-80 ms (own key) | 5 / 5 | index scan of `fuel_stations_geom_gist`, then the newest price per grade by the price key |
| api_fuel_coverage | 120 ms mean | 5-58 ms (own key) | 5 / 5 | three index scans of `fuel_stations_geom_gist` (the held stations inlined, not materialised) |
| api_fuel_by_id | under 1 ms | 1.6-12 ms (own key, cold) | 5 / 5 | the station key, then the price key |
| api_address_exact | 1 ms mean | 0.3-400 ms (a common street in a large town the slowest) | 5 / 5 | index scan of `osm_addresses_street_number_place` |
| api_coverage_kinds | (the place coverage, one read) | 270-680 ms; since 2026-12-02 50-70 ms (see "Parallel query off") | 5 / 5; 3 / 5 since | was a sequential scan of the gazetteer; now one index scan of `gazetteer_places_source_id_external_id_key` per family, counted per stored kind |
| api_coverage_lands | under 1 ms | 0.2-2.5 ms | 5 / 5 | bitmap index scan of `gazetteer_places_kind_rank` |
| api_coverage_addresses | over 15 s | over 15 s (one execution, cancelled at the 15 s timeout) | - | the skip scan over the Land is an index scan of `osm_addresses_open_land`; each Land's newest extract is a bitmap heap scan of every open address of the Land and a sort by `extract_date` |

| api_hydrogen_near | under 1 ms | 0.3-0.8 ms | 5 / 5 | index scan of `hydrogen_stations_geom_gist` (the view's geometry cast read every station) |
| api_hydrogen_nearest | under 1 ms | 0.5-1 ms | 5 / 5 | nearest-neighbour scan of the same index |
| api_bays_near | 6 ms mean | 0.2-16 ms | 5 / 5 | index scan of `street_bays_geom_gist` |
| api_lorry_rules | 13 ms mean | 0.4-12 ms (the view statement 0.6-13 ms in the same session) | 10 / 5 | opaque, one generic plan with a branch for a point (each lorry table's `*_geom_open` area index on its own geography) and one for a road (the two tables that name one, below) |
| api_poi_match | 608 ms mean, up to 2.1 s | 6-1 300 ms by branch (below) | 8 / 5 | opaque, one generic plan with a branch for each way the match is asked, only the asked one runs (below) |
| api_train_board | under 1 ms | not measured: the board table is empty on prod | - | - |
| api_sharing_stations_near | 50 ms mean | 0.7-7 ms; 2026-12-14 4.2-4.5 ms in a city, 1.9-2.2 ms with an excluded system family decided once a family (skip) | 5 / 5 | index scan of `gbfs_stations_geom_open`, each count by the status key |
| api_sharing_vehicles_near | 58 ms mean | 0.3-4 ms | 5 / 5 | index scan of `gbfs_vehicles_geom` |
| api_sharing_nearest | 46 ms mean | 5-33 ms; 2026-12-14 8.8-22 ms (every station of the 100 km box joined and sorted), 0.5-0.6 ms since the index walks them nearest first, admitted systems and families filtered in the walk, ties kept (with ties) | 5 / 5 | nearest-neighbour scan of `gbfs_stations_geom_open` |
| api_speed_official | 5 ms mean | 0.7-6 ms | 5 / 5 | the official cameras' area indexes; 2026-12-25 opaque, one generic plan (cost 115; bound to a circle it was 55 and planned at every call) |
| api_speed_osm | 139 ms mean, up to 320 ms | 89-177 ms | 5 / 5 | the Gemeinde cut (BKG points within 80 km) is read on the points' surface, which no index holds, as before; 2026-12-25 opaque, one generic plan (cost 116) |
| api_register | 61 ms mean, up to 1.4 s (7330 calls) | 18-35 ms | no parameters | the view's freshness lateral on control.data_status is not read: no column of the register used it |
| api_sources | 135 ms mean, up to 402 ms | 20-34 ms | 5 / 5 | one source set serves both the attribution and the licence's shared terms link |
| api_terms_texts | | 0.1-1.6 ms | 5 / 5 | |
| api_charging_near | 704 ms mean, up to 1.2 s | 6-58 ms warm, 30-960 ms cold | 5 / 5 | `charging_sites_geom_gist` nearest walk, the points by `charging_points_site`; each point's report probes the 18 status partitions by key, as before; 2026-12-17 (#337) the ring is read once, for its kept sites and its total, and only the kept sites whole: Berlin 5 km with pages 20 ms median on prod (was 32), Munich 50 km 53 ms (was 80); 2026-12-22 a point's reports are also read under its provider's id, from the status source the register pairs with its site source and, for a UUID, from those paired with the other site sources that hold the same id (the place read's twins): `charging_point_status_newest_pkey` and the tick partitions' keys, the register's pairs read once a statement, a twin looked up on `charging_points_provider_point` with one probe per paired site source (35) once a UUID point; a point whose provider's id is its EVSE id is probed once, as before. Frankfurt (Oder) 5 km on prod: 587 buffers before, 781 with the pair key, 2,490 with the twins; 7.4-11.9 ms mean before, 12.9-13.8 ms after. An index on the provider's id alone (a later database release) would make the twin lookup one probe |
| api_charging_near, by id | | 0.8-29 ms; 2026-12-17 one statement with the ring (#337): 2.2-2.9 ms on prod, buffers equal to the statement it replaced | 8 / 5 | the sites' key, in the branch run only when $14 names a site (a one-time filter of the generic plan) |
| api_charging_in_radius | 24 ms mean | 3-13 ms | 5 / 5 | |
| api_place_by_id | 162 ms mean, up to 256 ms | 0.1-3.5 ms | 5 / 5 | `gazetteer_places_pkey`: the view's text id matched no index |
| api_parking_circles | (new 2026-12-22) | 9.3 ms, 2 475 blocks for the place cards' three lists; the six statements it replaces 27 ms, 4 662 blocks | 3 / 5 | every unfiltered position list, one or several circles in one read: the families' rules and the ring of the widest circle once, a report only for the sites listed, the next report once a site; rows and next reports equal in 114 lists at 35 places on prod |
| api_parking_near_families | (new 2026-12-22) | 3.5 ms, 165 blocks | 3 / 5 | an empty list's coverage: the sites' families alone, where api_parking_near and api_parking_next_near read every report (9 ms, 1 554 blocks) |
| api_parking_near | 2.6 s mean, up to 7.4 s | 2-97 ms | 5 / 5 | the facilities' location indexes; each facility's newest report is one backward probe of its own table's key, where the view's composed id read every report and sorted them |
| api_parking_next_near | | 4-52 ms | 5 / 5 | |
| api_freshness_versions | 612 ms mean, up to 1.6 s | 386 ms-1.3 s | no parameters | the same fingerprint, byte for byte; most of it is the motorway junctions' Land, as before |
| api_provenance | 84 ms mean | 73-127 ms | 5 / 5 | about as before: the published register is read whole for the licence's shared terms link |

`api_poi_match` is opaque like every other read: it was planned per call
(0 generic plans of 10), as a generic plan could not tell which of the
text, the town and the point was set. The one generic plan now holds a
branch for each (a one-time filter on the parameters runs only the one
asked): the town's places through `osm_pois_place_kind`; else the places
within the radius through `osm_pois_geom`; else, for a text of three
characters or more, a BitmapOr of the name and the brand trigram indexes;
else (a text of one or two characters, of no trigram) a read of the
table, as no trigram index can narrow it: the text is found there by
`strpos`, which no trigram index serves and which keeps the like test's
rows, as the search form holds no wildcard (`places.NameFold` keeps
letters, digits and spaces). The rows are the match's own
(parity cases for every branch, two-character and brand texts among them).

Production, read only, 2026-11-23, 13 runs of one prepared statement
(varied texts, towns, points, a category), then 8 generic and 5 custom
plans:

| Asked | Runs (generic plan) |
|-|-|
| a town (berlin, hamburg, muenchen) | 4-63 ms |
| a point and a radius | 19-108 ms |
| a text of 3 or more characters, anywhere | 640 ms-1.3 s: production has no trigram index on `lower(brand)` yet, so the brand side reads every brand (175 000) and rechecks them |
| a text of 2 characters, anywhere | 0.9-2.1 s, a read of the table (2 M rows); the view statement under its per-call plan, the same texts in the same session: 0.86-2.9 s, the same read (below) |

On a test database built to viafrei-database 0.5.0's indexes (0337 adds
`osm_pois_brand_lower_trgm`), 500 000 places: the text branch is a BitmapOr
of `osm_pois_name_trgm` and `osm_pois_brand_lower_trgm` in the generic
plan, 69 ms for a text anywhere; a town 0.1-0.2 ms, a point 0.2 ms; the
two-character text reads the table, 290 ms; 8 generic plans of 13 runs.

The two-character text, old against new: on production, read only,
2026-11-23, `dm` and `ok` anywhere, three times each, the view statement
(custom plans, 0 generic of 6) and `api_poi_match` (its generic plan)
alternating in one session. Both read the whole table (a seq scan of the
places table, about 2 M rows removed by the filter, 7 000-10 000 kept):
the view statement 859 ms-2.9 s, `api_poi_match` 906 ms-2.1 s. The generic
plan is no slower than the per-call plan it replaces; both cross the 2 s
deadline on a cold read. No order lets the limit stop the read early with
the same rows (the order is exact, prefix, distance, then similarity over
every match), so the fix is in the schema: a short-text table or index
for one- and two-character texts, followed up in #196.

`api_lorry_rules` is opaque: it was planned per call (0 generic plans of
10), as a generic plan of the one test "no point, or within the radius"
can use no area index. It now holds two branches gated by whether a point
is given (a one-time filter): around a point, the distance test alone,
which each lorry table's `*_geom_open` index serves; without one, the road
test, on the five tables until #581 (below). Production, read only, 2026-11-23, 15 runs of
five calls (a point at 2, 5 and 25 km for the other layers and the long
lorry, the road A1 for the long lorry, A7 for the others): 10 generic and
5 custom plans; the generic plan's point calls are index scans of the
five area indexes (0.4-6 ms), the road calls 9-12 ms; the view statement
in the same session 0.6-13 ms. The rows are the view's (parity cases for
every layer, road and point, and a mutant without the point branch's road
test turns them red).

The road branch reads the two tables that name a road since #581: the
long-lorry network and the city rules. The other three carry none, so they
never answered it (their scans stood in the plan and were never executed). A
road is stored as it is asked for (`A7`; 0 of 7,244 and of 922 rows differ
from their folded form), so the test is an equality and
`lorry_long_network_road_open` serves it. Production, read only, 2026-12-25,
generic plan, the city rules on the A7 (242 rows), warm: 19.2 and 18.0 ms
with 3,812 buffers before, 10.7 to 11.3 ms with 2,554 after; what is left is the
scan of the city rules' table (2,342 pages for 922 rows with a road), which needs an
index on its road. The rows of seven calls (A1 and A7 in both layers, a road
none names, two points) are equal in both texts.

`api_place_poi_place_words` and `api_place_addresses_loaded` ask whether
their table holds an open row. Both had a sequential scan that ends at the
first one: 16 rows and 1 row read on production (2026-12-25), so neither was
slow, but the time rested on how many closed rows lie before it. Both now
read the first entry of an index (4 and 7 buffers).

`api_coverage_addresses`, root cause: no index holds the open addresses by
Land and extract date, so the newest extract of a Land reads every address
of the Land (19.4 M rows, 14 GB in all). The statement already reads in
that order (`order by a.extract_date desc nulls last limit 1` under
`a.land = l.land`); viafrei-database item: an index on the address table's
`(land, extract_date desc nulls last) where closed_at is null`, which turns
each Land's probe into the first entry of its range.

The view cast the area to `geometry(MultiPolygon,4326)`, an expression no
index holds, so the box test read every warning's area; the statements test
the box on `area::geometry` (the open rows' index) or on the geography
`area` (every row's index) instead.

## Statements (lane C: locations, states, lookup, nearby, catalogue, roads, road shapes)

Proved 2026-11-23 the same way, with a statement timeout of 20 s; each
"before" also measured in the same transaction (the frozen view statement,
prepared and executed with the same arguments), beside the
`pg_stat_statements` figure. p50 and max over the executions.

| statement | before (view) | after | plans (generic/custom) | plan of the last execution | platform twin |
|-|-|-|-|-|-|
| api_location_address | 1.1 ms mean, up to 15 s (timeouts); measured: every execution cancelled at 20 s | 8.6 ms p50, 74 ms max | 5 / 5 | `osm_addresses_geom_gist` nearest-neighbour scan for the nearest distance, then the ties within a metre of it | site place search |
| api_location_sectors | up to 15 s (timeouts); measured: cancelled at 20 s | 33 ms p50, 237 ms max | 5 / 5 | one `osm_addresses_geom_gist` probe per wedge | site place search |
| api_location_abroad_family | up to 15 s (timeouts); measured: cancelled at 20 s | 4.5 ms p50, 149 ms max | 5 / 5 | `osm_addresses_geom_gist` nearest-neighbour scan, then the ties | site place search |
| api_location_place | 290 ms mean, up to 801 ms; measured 50 ms p50, 1.5 s max | 4.4 ms p50, 48 ms max | 25 / 5 | municipality: `gazetteer_places_geom_gist` within the reach; district and Land: `gazetteer_places_kind_rank` (one branch per kind, only the asked one runs) | site nearby |
| api_location_state | 129 ms mean; measured 25 ms p50, 54 ms max | 0.4 ms p50, 3.2 ms max | 5 / 5 | bitmap AND of `gazetteer_places_kind_rank` and `gazetteer_places_admin_code`: the Land by its own key (a Regierungsbezirk's three-digit key began as its Land's and could answer for it) | state pages |
| api_lookup_ags | 59 ms mean; measured 96 ms p50, 150 ms max | 4.3 ms p50, 23 ms max | 5 / 5 | `gazetteer_places_bkg_city_geom_gist` (the BKG municipality points' partial index) | site nearby |
| api_lookup_anchor | 0.9 ms mean; measured 1.1 ms p50 | 1.1 ms p50, 27 ms max (first) | 5 / 5 | `tmc_locations_contract_junction_location` | motorway pages |
| api_lookup_eva | 14 ms mean; measured 8 ms p50, 40 ms max | 12.5 ms p50, 34 ms max | 5 / 5 | `stops_contract_search_fold` trigram bitmap, the DB station by `db_stations_contract_ifopt`: the same plan as the view's | site place search |
| api_nearby_junctions | 1-2 ms mean; measured 1.0 ms p50 | 1.5 ms p50, 40 ms max (first) | 5 / 5 | `tmc_locations_contract_junction_location` | motorway pages |
| api_nearby_need_food | 387 ms mean, up to 1.6 s; measured 730 ms p50, 2.1 s max | 2.2 ms p50, 35 ms max | 5 / 5 | `osm_pois_need_food_geom` nearest-neighbour scan for the fifth distance, then the places within it | site nearby |
| api_nearby_need_health | (the same read) measured 361 ms p50, 471 ms max | 1.7 ms p50, 27 ms max | 5 / 5 | `osm_pois_need_health_geom`, the same | site nearby |
| api_nearby_need_money | (the same read) measured 177 ms p50, 339 ms max | 3.1 ms p50, 37 ms max | 5 / 5 | `osm_pois_need_money_geom`, the same | site nearby |
| api_state_warnings | 7.8 ms mean, up to 76 ms; measured 120 ms p50, 460 ms max | 108 ms p50, 176 ms max | 10 / 5 | bitmap OR on `weather_warnings_live_cell` (the open warnings), the Land by the cell id's digits as before | state pages |
| api_state_alerts | 7 ms mean; measured 58 ms p50, 349 ms max | 67 ms p50, 93 ms max | 10 / 5 | bitmap scan of `delfi_service_alerts_open`, each publication's check by its key | state pages |
| api_road_junction_lands | measured 16 ms p50, 104 ms max | 9.8 ms p50, 31 ms max | 5 / 5 | bitmap scan of `tmc_locations_road_number`, each point's Land by `contract_junction_land` | motorway pages |
| api_road | measured 276 ms p50, 480 ms max | 10.5 ms p50, 16 ms max | 5 / 5 | `autobahn_roads_pkey`, then the shape of that one road: the view drew every road's shape before it filtered | road pages |
| api_road_coverage | 0.9 ms mean; measured 0.2 ms p50 | 0.2 ms p50, 0.3 ms max | 5 / 5 | sequential scan of `message_coverage_sources` (a few dozen rows) | road pages |
| api_motorway_exits | measured 11 ms p50, 52 ms max | 8.5 ms p50, 16 ms max | 5 / 5 | bitmap scan of `tmc_locations_road_number`, each exit's Land by `contract_junction_land` | motorway pages |
| api_motorway_exits_warm | measured 1.6 ms p50, 17 ms max | 1.4 ms p50, 2.3 ms max | 5 / 5 | the same, no Land | motorway pages |
| api_road_states | measured 63-73 ms p50, 112-147 ms max (ten roads) | 62-79 ms p50, 72-86 ms max | 5 / 5 | the roads' points by `tmc_locations_road_number` (the reference as written, no longer folded); the cost is `contract_junction_land`, once a junction, as before: on a par | road pages |
| api_lamp_warnings_road | measured 2824 ms p50, 8075 ms max (custom plans only) | 8.3 ms p50, 27 ms max | 5 / 5 | the road's points by `tmc_locations_road_number`, each point's open warnings through `weather_warnings_live_area_geom`: the view joined every junction to every warning | road pages |
| api_lamp_warnings_near | measured 769 ms p50, 1074 ms max (custom plans only) | 27 ms p50, 108 ms max | 5 / 5 | `weather_warnings_area_gist` on the warning's own geography | road pages |
| api_lamp_warnings_state | measured 47 ms p50, 280 ms max (custom plans only) | 63 ms p50, 121 ms max | 5 / 5 | bitmap scans of `weather_warnings_live_cell`; the median is a few ms behind, the tail less than half | road pages |
| api_road_lamp_warnings | measured 20 s, every run cancelled at the statement timeout (ten roads, custom plans only) | 49 ms p50, 59 ms max | 5 / 5 | per road its points by `tmc_locations_road_number`, each point's open warnings through `weather_warnings_live_area_geom`, then the warning by `weather_warnings_pkey` | motorway pages |
| api_states_road | measured 14.5 ms p50, 63 ms max | 7.2 ms p50, 16 ms max | 5 / 5 | the road's points by `tmc_locations_road_number`, each point's Land by `contract_junction_land` | road pages |
| api_states_near | measured 8.5 ms p50, 38 ms max | 7.9 ms p50, 11 ms max | 5 / 5 | `tmc_locations_contract_junction_location` within the radius, the nearest point when none | road pages |
| api_states_state | measured 0.2 ms p50, 2.4 ms max (custom plans only) | 0.2 ms p50, 0.5 ms max | 5 / 5 | the Länder of the region register for de, else the code itself | road pages |
| api_road_situations | measured 59 ms p50, 129 ms max | 37 ms p50, 78 ms max | 5 / 5 | the road by its reference and its one shape, not every road's; the situations without a Land lookup | road pages |
| api_area_situations | measured 143 ms p50, 180 ms max (custom plans only) | 76 ms p50, 193 ms max | 5 / 5 | no Land lookup for the situations near the point | road pages |
| api_state_situations | measured 2221 ms p50, 2883 ms max | 904 ms p50 (10 codes) with the Land looked up only near the Land; with the stored Land (database 0338, on prod since 0.14.1): 443 ms p50 on main's text, 608 ms p50 on release/a's, de 1 171 and 3 365 (2026-12-10, Release A below) | 5 / 5 | the Land is the stored land_code (an Autobahn row written before it was stored: the same rule, looked up); a Land's read selects only its own situations, the traffic messages through road_events_open_land; de reads all | road pages |
| api_road_messages | measured 42 ms p50, 88 ms max | 46 ms p50, 82 ms max | 5 / 5 | on a par | road pages |
| api_area_messages | measured 55 ms p50, 98 ms max (custom plans only) | 45 ms p50, 77 ms max | 5 / 5 | no Land lookup | road pages |
| api_state_messages | measured 1872 ms p50, 2545 ms max | 466 ms p50 (Bayern 950 ms) before the stored Land; with it 300 ms p50, de 1 150 ms (2026-12-10, Release A below) | 5 / 5 | the same | road pages |
| api_state_placed | measured 1303 ms p50, 1441 ms max (custom plans only) | 270 ms p50, 898 ms max before the stored Land; with it 61 ms p50, 116 ms max, through `road_events_open_land` (2026-12-10, Release A below) | 5 / 5 | the same | road pages |
| api_situation | measured 18 ms p50, 52 ms max | 11 ms p50, 26 ms max | 5 / 5 | `road_events_contract_event_id` for a traffic message; no Land lookup | road pages |
| api_situations | none: replaces up to ListMax (30) reads of api_situation, one per listed operator row of the around block, with one | 24 ms p50, 30 ms max for thirty ids on prod (2026-12-10, Release A below), by `road_events_contract_event_id`, as locally (TestTheSituationsByIDTakeTheEventIDIndex) | 3 / 5 | `road_events_contract_event_id` for the traffic messages, as api_situation; no Land lookup | motorway around block |
| api_junction_lands | none: new; with api_motorway_meets over every motorway, one background read of the related motorways, kept with the road shapes (db.road_snapshot_ttl), never on the request path while the snapshot is on | 6.3 ms p50, 42 ms max for 300 codes on prod (2026-12-10, Release A below); the points by `tmc_locations_pkey`, each one's Land by `contract_junction_land` | 3 / 5 | the related motorways' junctions there, a few hundred points nationally | motorway pages, the around block |
| api_road_covering | measured 47 ms p50, 247 ms max (custom plans only) | 56 ms p50, 251 ms max | 5 / 5 | on a par | road pages |
| api_road_lamp_messages | measured 206 ms p50, 395 ms max (ten roads) | 150 ms p50, 262 ms max | 5 / 5 | no Land lookup | motorway pages |
| api_road_sources | measured 4.9 ms p50, 11 ms max | 3.4 ms p50, 4.2 ms max | 5 / 5 | the registered families by their key, the data status row of each (read as the owner until the API role's grant, database 0337) | road pages |
| api_motorways | measured 389 ms p50, 532 ms max; with the separate families read (api_motorway_families, 198–245 ms) 416–549 ms a list on production, 2026-11-27 | 219–315 ms (three runs, every road), buffers 67k → 31.5k; one road 192 → 150 ms | 5 / 5 | the situations in force are read once: grouped by road, and the families counted on any road of the register from the same read, which replaces api_motorway_families | motorway pages |
| api_motorways_live_land | measured 643 ms p50, 1104 ms max | 538 ms p50, 708 ms max | 5 / 5 | a road's junction Land by `contract_junction_land`, only for the roads in question | motorway pages |
| api_road_shapes | 2.4 s (the road list's shape read); measured 481 ms p50, 1.3 s max | 264 ms p50, 445 ms max | no parameters | `autobahn_roads_pkey`, `contract_road_shape` once a road | road pages |
| api_feeding | measured 4.9–10.8 s (one read of nine views, host loaded) | p50 317 ms, max 546 ms (eight runs; per family: warnings 0.4, lorry 208, events 118, sharing 41, fuel 17, speed cameras 13, alerts 10, zones 0.2) | no parameter: one plan | the dataset's rows reduced to their distinct families first (materialised), then each family's source rule once, not once a row; the warnings' families read one by one along the version key (a scan of 330 000 rows took 1.6 s) | off the request path (the families of each dataset, renewed in the background) |

The state and road rows were measured with the view statement run first in
the transaction (the first statement run warms the pages both read); run
second, each view statement was as fast as the named one or faster, so
`api_state_warnings` and `api_state_alerts` are even with their views, not
faster: their cost is the open warnings and alerts they aggregate, read
through the same index as before. The `pg_stat_statements` means of the
state reads (7-8 ms) lie well below both measurements here; why is not
known yet.

The need read named its kinds as a parameter, which no partial index can
match in a plan made before the values are known; each need is now its own
statement with its kinds written out, so each plan reads that need's own
partial GiST. The other needs (groceries, garage, lodging, police, toilets)
are the same statement over their own index.

The address reads ordered by the distance and the id: the second key turned
the nearest-neighbour scan into a sort of every address within the reach
(28 000 in a city, 155 ms); they now read the nearest distance by the
index's own order and then only the addresses at that distance, which
answers the same row.

## Parallel query off (2026-12-02)

Every read starts with `max_parallel_workers_per_gather = 0` beside `jit`
off (`store.ReadSettings`): a parallel plan starts worker backends under
the API's role and application name beside the pooled connection, so
`db.pool_max` would no longer bound the backends the API holds
(NFR-CAP-002). Of the 278 named statements, 10 planned a Gather on prod
with workers allowed (generic plan). Each was measured again on prod, read
only, as `api_reader`, `jit` off, under `plan_cache_mode` auto: one
transaction per statement and setting, `PREPARE`, eight to twelve
`EXECUTE`s, the median of the last six (all after the plan settled),
workers 2 against 0, one after the other in the same minutes; then
`pg_prepared_statements` read. Arguments: every register family where the
statement takes the families (as the lane measured them), and for
`api_coverage_kinds` also the five places families the API passes.

| statement | workers 2 (before) | workers 0, same statement | workers 0, this release | plans g/c at workers 0 | what changed |
|-|-|-|-|-|-|
| api_coverage_kinds (the five places families) | 97-145 ms | 128-221 ms | 63-70 ms | 3/5 | one index scan of the family key per family, counted per stored kind, instead of testing every place against the family list |
| api_coverage_kinds (every register family) | 437-573 ms | 1 256-1 486 ms | 202 ms | 3/5 | as above |
| api_stations_page_00_folded (no filter, 21) | 1 700-2 360 ms | 11-15 s (a) | 536 ms (a); 702-716 ms (b) | 3/5 (4/5 on a second run) | the page's keys read from the stops alone, the station's modes, DB record and placement only for the page (unnarrowedPage) |
| api_stations_page_00 | 1 488 ms | (not run again) | 495 ms (b) | 3/5 | as above |
| api_stations_page_08_folded (railway) | 1 734-2 319 ms | 8 420 ms (a) | 186 ms (a); 115 ms (b) | 3/5 | as above, narrowed first to the stops a DB record with an EVA number names |
| api_stations_page_08 | 1 497 ms | (not run again) | 60 ms (b) | 3/5 | as above |
| api_stations_page_16_folded (area 09) | 4 000-4 078 ms (no Gather) | 3 447 ms (a) | 744 ms (a); 749 ms (b) | 3/5 | as 00, the district key tested before the region is looked up |
| api_stations_page_24_folded (area 09, railway) | 3 040-3 045 ms (no Gather) | 3 561 ms (a) | 51 ms (a); 57 ms (b) | 3/5 | as 08 and 16 |
| api_location_abroad_family | 22 ms | 2.4 ms | 2.4 ms | 3/5 | none |
| api_poi_match | 106 ms | 89 ms | 89 ms | 3/5 | none |
| api_poi_match_bigrams | 132 ms | 81 ms | 81 ms | 3/5 | none |
| api_stations_page_02 (text) | 98 ms | 56 ms | 56 ms | 3/5 | none |
| api_stations_page_10 (text, railway) | 274 ms | 375 ms | 375 ms | 3/5 | none: the twin over the stored fold (`_10_folded`, 128 ms at 2, 109 ms at 0) is the one prod reads; this one serves a database without the fold |

The station pages' families: (a) the two transit families, the only ones
that hold stops (`delfi_static`, `mobilithek_connect_gtfs`); (b) every
register family. Both select the same stops; the longer list costs its
test per stop. The workers-0 "same statement" figures of the folded pages
are (a); "this release" was measured with (b) first and again with (a),
the median of the last six of eight, so before and after compare the same
arguments; the workers-2 column holds both. An earlier pass with every family and the generic plan forced
read 00_folded 1 731 against 2 573 ms and 08_folded 1 797 against 1 626 ms.

## Re-plan risks and what holds them

| Risk | Where | What holds it |
|-|-|-|
| A generic plan that cannot see an optional filter (one statement, every filter optional) | station search | one statement per search shape; each holds only its filters |
| A parameter's value changes the best plan (short text, a big area) | place search with a text under three characters (8.5 s, as before) | needs a prefix index on the folded names (DB item below); the API keeps the shape |
| Per-row source rules over large tables | charging, traffic events, every relation with a source-rule join | match the rules once per source (done for the energy summary; the same form fits the others) |
| A correlated subquery over a CTE per output row | affected stations (was 3 million row checks) | aggregate once, join |
| Sorts of concatenated ids spilling to disk | energy summary | join on the key columns, aggregate before the join |
| An index the platform drops | real-time departures: `(stop_ref, COALESCE(expected_dep, aimed_dep))` is to go | every real-time departure read bounds `aimed_dep` and is served by `(stop_ref, aimed_dep)`; none relies on the coalesce index |
| A connection closed before a statement's sixth run | charging near, site addresses, register address (a few dozen calls an hour over the pool; 283 plans in 283 calls at a 30-minute connection lifetime) | `db.max_conn_lifetime` and `db.max_conn_idle` 12 h ([performance.md](../performance.md), Connection lifetime) |
| Statistics drift after a large load | all | auto mode re-plans when the generic plan's cost rises above the custom plans'; the probes above are the baseline to compare against |

## Database items (for a viafrei-database release)

- No folded-name index for English names (`name_en`): an English place
  search reads every place.
- Texts under three characters cannot use the trigram index: a prefix
  btree on the folded name (`text_pattern_ops`) serves them.
- The drop of the real-time departures' coalesce index is coordinated: no API statement needs it.
- The DB station register's EVA number has no index (8 800 rows, a scan of about 1 ms; not
  needed now).
- The reader role (`api_reader`) carries no `max_parallel_workers_per_gather`
  setting: every read sets it to 0 itself (`store.ReadSettings`); the role
  setting, as another read-only role of the platform has it, would be a second guard for a
  session that does not begin as a read does.
- The unfiltered and area station pages (`api_stations_page_00_folded`,
  536-716 ms, and `_16_folded`, 744-749 ms) still read every station row
  of the stops (537 880 on prod; 100 527 of them pass the test of area 09)
  and keep 21 by a top-N sort: the scan and the sort are 852 of 853 ms and
  967 of 968 ms in one EXPLAIN ANALYZE, the 21 stations' own reads about
  1 ms. Proposal: a partial btree on the stops' name, then the station key
  (the expression of `stops_contract_stop_point`), under the page's
  station predicate (`deleted_at is null and geom is not null and name is
  not null and (location_type = 1 or coalesce(location_type, 0) = 0 and
  parent_id is null)`). It holds the page's order, so the unfiltered page
  reads its first 21 entries (expected a few ms against 536-716 ms). An
  area page reads entries until 21 are in the area: about 110 for a Land
  like 09, but up to the whole index for a small district, which could be
  slower than today's scan; the area shapes need their own measurement
  before they use it. The API's part: these shapes order by `dist`,
  always null without a position, and must order by the name and the key
  alone for the index to serve them (same rows, same order). Not
  measured: prod has no hypothetical-index extension.

## Station text search: by the fit of the name (#598)

A name search reads its stations in the order of how well their names fit:
of that name, starting with it, holding it, and in each fit the ones a call
of a live trip is planned at first (`stations_named.go`). Each fit is a CTE
of keys that is read only while those before it leave the page short, and
each is cut with `fetch first ... with ties` over its keys in the names'
order, so whether a stop is a station of its own and whether anything leaves
from it is asked of as many stops as the page needs, where both were asked of
every stop the text starts. `stationServed` probes `stop_times_stop` and then
`trips_pkey` once a member of the station: joined, the planner counted 3 004
members where there was one and read every call.

The generic plan (15 generic, 5 custom) on a throwaway database with 300 000
stops, 270 000 calls and 5 400 DB stations, limit 1, execution in ms before
and after: Berlin 127 and 7.6 (1 000 stops start with it, 20 000 hold it),
Potsdam Hbf 133 and 6.8, ber 176 and 8.6, Teststrasse 5 194 and 50, strasse
583 and 590 (80 000 hold it, and all of them are sorted by name), a name
nothing holds 0.4 and 1.1. About 5 ms of a main station's are the DB register's
130 names that say so, folded. Production's plan (plain `EXPLAIN`, 2026-12-27)
reads `stops_search_fold_trgm`, `stops_contract_stop_point`, `stops_id_prefix`,
`stops_parent`, `stop_times_stop` and `trips_pkey`; the one table read whole is
the register of the DB stations, and only for a text that names a main station.

## Station text search: the ties of one name (#229 B)

With a text and no position every key's distance is null, so the key
CTE's cut (`rank()` over distance and name) keeps the whole group of one
exact name at the limit, and the page reads the full row and the planned
calls of each key in it before it cuts at the limit. The group is counted
after the collapse of platforms into their station (ownStation), which
runs before the cut.

The largest groups of one name among the stops a station search reads
(prod, 2026-11-27, before the collapse): Bonn Hbf 48, Wiesdorf Leverkusen
Mitte Bf 37, Köln Wahn S-Bahn 36, Köln Chorweiler 36, Regensburg Hbf 35.
The prepared statement on its generic plan (22 generic, 5 custom), limit
1 and 10 (the statement is asked one more):

| Text | limit 1 | limit 10 |
|-|-|-|
| Bonn Hbf | 27.4 ms | 34.6 ms |
| Wiesdorf Leverkusen Mitte Bf | 19.4 ms | 42.6 ms |
| Köln Wahn S-Bahn | 21.6 ms | 24.0 ms |
| Köln Chorweiler | 20.4 ms | 21.2 ms |
| Regensburg Hbf | 61.5 ms | 71.6 ms |

After the collapse each group is one or two stops, so the read stays far
under the 2 s deadline and needs no bound. Before the change (generic,
2026-11-26) Leipzig, Hauptbahnhof (Tram/Bus) took 25.5 ms and now 26.0
ms; strasse 75.2 ms and now 50.6 ms.

## Place resolve: the candidate read (#291)

`GET /v1/places/resolve` spent its time in `api_place_candidates`, which
the resolver runs one to three times per text: on prod (2026-11-27, quiet
database) six resolves made 11 calls of it at 471 ms each (the
`pg_stat_statements` mean over those calls), 27 700 buffers
each, 5.2 s of the 6.7 s their reads took. Its plans, with `EXPLAIN
(ANALYZE, BUFFERS)` of the prepared statement, read only:

- the fuzzy match was one OR over both spellings and the suffix rule, so
  the bitmap heap scan rechecked every arm on every trigram candidate:
  36 000 candidates for "bamberg" (every "...berg" shares its trigrams),
  each tested twice when the expanded spelling is the folded one (most
  texts), the larger part of each run;
- the prefix-qualified namesakes ("bad <text>", "neu <text>", ...) were a
  join of the 16 patterns to the table, planned as a sequential scan of
  390 000 rows (105-215 ms, 17 500 buffers), whatever the text;
- in the generic plan the answer rows were every fold nested over every
  row read: 214 000 rows filtered for "bamberg" (145 ms).

Now one arm per spelling and rule, an arm of the expanded spelling only
when it differs (a one-time filter), the suffix rule as a byte range on the
`text_pattern_ops` btree (a `LIKE` with a parameter pattern never used it in
the generic plan), the namesakes as one range probe per pattern, and each
fold's rows read by its name. Rows: 16 texts, custom and generic plan, old
and new statement in one transaction on prod, the same rows each.

| Text | custom before | custom after | generic before | generic after | buffers before → after |
|-|-|-|-|-|-|
| bamberg | 455 ms | 213 ms | 689 ms | 316 ms | 29 503 → 11 791 |
| alexanderplatz | 229 ms | 43 ms | 345 ms | 50 ms | 20 958 → 3 101 |
| berlin | 222 ms | 93 ms | 1 596 ms | 130 ms | 37 809 → 20 207 |
| munchen / muenchen | 266 ms | 265 ms | 594 ms | 267 ms | 31 139 → 20 013 |
| neustadt | 506 ms | 147 ms | 833 ms | 188 ms | 27 303 → 10 123 |
| homburg | 285 ms | 134 ms | 443 ms | 139 ms | 25 207 → 6 713 |
| ulm | 119 ms | 13 ms | 102 ms | 9 ms | 19 162 → 1 079 |
| essen | 764 ms | 374 ms | 898 ms | 409 ms | 32 433 → 14 066 |
| wurzburg / wuerzburg | 321 ms | 270 ms | 485 ms | 360 ms | 25 898 → 12 228 |
| frankfurt | 458 ms | 81 ms | 456 ms | 64 ms | 24 697 → 6 487 |
| bad | 744 ms | 170 ms | 683 ms | 204 ms | 27 668 → 10 520 |
| marienplatz (stations only) | 130 ms | 69 ms | 192 ms | 99 ms | 8 236 → 7 014 |

What stays is the trigram recheck itself: a text whose trigrams many names
share ("essen", "wurzburg") still rechecks thousands of candidates on the
heap, which the trigram GIN cannot narrow further.
`TestPlaceCandidatesPlan` holds the plan's shape (no read of a whole index,
each fold by its name, nothing read for a repeated spelling).

## Motorway conditions: the plan sources' checks

`api_road_status_plan_checks` was planned at every call (prod, 2026-12-23),
though both its plans are the same index scan. Bound, its array showed the
planner its length: 55 for three families, where the generic plan assumes ten
and costs 180, so the plan cache never took it. Read opaquely
(`namedOpaque`), both cost 180. Nine runs in one session on prod: nine custom
plans before, five custom and four generic after. Rows: 82 sets of families
(every source, none, unknown and repeated ones), the same before and after.

## Motorway conditions: the plan sources' texts (#290)

`api_road_shapes`, which the issue named, is not read on a request: it is
the road shapes' snapshot, renewed off the request every five minutes, and
its plans equal its calls (865 / 854, 0.3 ms each) because each renewal
lands on a connection that has not prepared it yet. A conditions answer
(prod, 2026-11-27, A3 861 ms, storage 850 ms) runs about ten statements in
turn, none above 270 ms; the largest are the sweep counts and events and the
plan sources' entries (`api_road_status_planned`).

The plan sources' entries derive their answer texts with eight JSON paths
over each entry's payload, a road publication of up to 4.5 MB as text
(37 kB stored, compressed): each path decompressed the stored value again.
In one ablation run (the statement with the paths replaced by nulls) A3
took 39 ms where the statement as it was took 324 ms. The payload is now
decompressed once per entry, in a lateral kept apart by `offset 0`
(`#> '{}'` is the whole value). A3, the same transaction, six runs each,
alternating: 319-568 ms (median 360) before, 170-385 ms (median 210) after.
Rows: A1-A10, A40, A99, B9 at limit 1 and 20, the same before and after.
`TestRoadStatusPlannedPayloadOnce` holds it (no path reads the stored
column; one node computes the decompressed value).

What stays is the paths' own walk of the large publications (the
recursive `.**` paths); the texts could be stored at write time, as the
entry facts are, which is a schema change.

## Statements (site lane: Germany now, the exit pages)

Prod, read only, 2026-12-02 (Berlin night): `PREPARE`, eight `EXECUTE`s,
then `EXPLAIN (ANALYZE, BUFFERS)` of a ninth; the site's families. Every
statement settled on its generic plan (4/5 after nine executions).

| Statement | Time (ms) | Plans g/c | Buffers | Rows | Where the time goes |
|-|-|-|-|-|-|
| api_now_reports | 758 | 4/5 | 26 542 | 4 992 | the road operator's half, 684: the sweep's 18 133 rows to 3 033 items (148), each item's stored payload resolved and its sibling site key (~120), then the in-force and start derivation from each payload (~240 over 1 562 single items, 139 over 442 siblings); the publishers' half 22. Stored derived columns would replace the derivation: a schema change |
| api_now_junctions | 2.1 | 4/5 | 590 | 908 (ten motorways) | the location-code list by road |
| api_now_jams_police | 130 | 4/5 | 28 731 | ten cities | the messages in each city's radius, their payload paths |
| api_now_jams_autobahn | 108 | 4/5 | 4 769 | ten cities | each city's roads' newest sweep, the site key per warning |
| api_catalogue_exits | 763-843 (2026-12-04, #357, alternating with the statement before the title and page-head rules: 587-912 in the same minutes; 489-577 before #357) | not counted | 68 010 (96 950 before) | 1 657 | the two-hour window's 45 000 closure and roadworks rows, each site's newest in-force row (byte-order sort, ~25 ms), filed under the motorways its title opens with (~30 ms for ~1 930 titles), placed at its nearest junction (~1 950 lookups), a coincident road point swapped to its spur's; the facilities' nearest junction per motorway; the crossings' pairing, a canonical point that does not head its page walked along the chain (40 pairs, ~210 steps). Measured one warm `EXECUTE`, then `EXPLAIN (ANALYZE, BUFFERS, TIMING OFF)`, three runs |
| api_translation_read | 0.4/2 (2026-12-10, Release A below) | 3/5 | 60 | the cached sentences of one answer | the cache's primary key (lang, model, key), one probe per sentence asked; read only when a translation fill runs |
| api_street_near_each | 28/74 (2026-12-10, Release A below) | 3/5 | 325 | at most translation.street_reads (12) points | one nearest-first probe of osm_addresses_geom_gist per point within translation.street_near_m (150 m); read only when a translation is asked and a message along a motorway names no road and no place |
| api_names_near | not measured (EXPLAIN only, 2026-12-23) | custom | - | the names of one text near its point | read by the background translation once for a sentence it asks the machine for, never by an answer: `osm_addresses_geom_gist` within translation.name_street_m (cost 628 in the middle of Hamburg), `gazetteer_places_name_norm_btree` by the names' search forms (cost 44) |
| api_area_situations | 304/628 (2026-12-10; main 228/527 in the same minutes, Release A below) | 3/5 | 39 438 (main 9 837) | the situations near a point | each traffic message's own words added as trailing columns read only by the situation list (its description comment, its place words, its stretch ends, the centre of its location: three JSON path reads of its stored payload); measured, they are derived for every row the list keeps before its limit, not per listed message (Release A below); the lamp's summary reads none of them (equal buffers) |
| api_road_situations | 220/344 (2026-12-10; main 149/431 in the same minutes, Release A below) | 3/5 | 13 114 (main 10 329) | the situations of one road | each traffic message's own words added as trailing columns read only by the situation list (its description comment, its place words, its stretch ends, the centre of its location: three JSON path reads of its stored payload); measured, they are derived for every row the list keeps before its limit, not per listed message (Release A below); the lamp's summary reads none of them (equal buffers) |
| api_road_situations_stretch | 176/320 (2026-12-10, Release A below) | 3/5 | 11 883 | the situations of one stretch | each traffic message's own words added as trailing columns read only by the situation list (its description comment, its place words, its stretch ends, the centre of its location: three JSON path reads of its stored payload); measured, they are derived for every row the list keeps before its limit, not per listed message (Release A below); the lamp's summary reads none of them (equal buffers) |
| api_state_situations | 608/4 228, de the max (2026-12-10; main 443/1 171 in the same minutes, Release A below) | 3/5 | 49 142 (main 28 574) | the situations of one Land | each traffic message's own words added as trailing columns read only by the situation list (its description comment, its place words, its stretch ends, the centre of its location: three JSON path reads of its stored payload); measured, they are derived for every row the list keeps before its limit, not per listed message (Release A below); the lamp's summary reads none of them (equal buffers) |
| api_situation | 28/58; 13/34 against main 13/31 in the same minutes (2026-12-10, Release A below) | 3/5 | 1 503 (main 1 515) | one situation | each traffic message's own words added as trailing columns read only by the situation list (its description comment, its place words, its stretch ends, the centre of its location: three JSON path reads of its stored payload); measured, they are derived for every row the list keeps before its limit, not per listed message (Release A below); the lamp's summary reads none of them (equal buffers) |
| api_situations | 24/30 for thirty ids (2026-12-10, Release A below) | 3/5 | 1 736 | up to ListMax (30) situations by id | each traffic message's own words added as trailing columns read only by the situation list (its description comment, its place words, its stretch ends, the centre of its location: three JSON path reads of its stored payload); measured, they are derived for every row the list keeps before its limit, not per listed message (Release A below); the lamp's summary reads none of them (equal buffers) |

## Statements (Release A: every named statement new or changed against main, 2026-12-10)

The statements are every name whose text or parameter types differ between
main and release/a, found mechanically (each list of named statements
dumped at both and compared): 13 new, 18 changed. api_bound_value_log
(new) reads two settings and has no row; api_now_reports and
api_motorway_messages did not change. Prod, read only, 2026-12-10,
14:42–14:53 Berlin, host load 9.5–10.8, the role the API reads as,
`store.ReadSettings`: per statement one repeatable-read transaction,
`PREPARE` with the parameter types the Go code binds, eight `EXECUTE`s
with different real arguments (roads A1 to A9, the Länder 09, 05, 08, 06,
03, 14, 01 and de, eight city centres at 20 km, real event ids, Gemeinde
keys, POI keys, fuel slugs, message points, the motorways' junction and
service-area anchors), `pg_prepared_statements`, then `EXPLAIN (ANALYZE,
BUFFERS)` of a ninth with the first arguments. The families are every
family a site key reads (296). Time is the p50/max of the eight calls in ms
(client side, one second apart); buffers and rows are the explained run's.
Every statement settled on its generic plan: 3/5 after the eighth call, no
re-plan.

| Statement | Time p50/max (ms) | Plans g/c | Buffers | Rows | Indexes | Where the time goes |
|-|-|-|-|-|-|-|
| api_gemeinde_by_ags | 10/87 | 3/5 | 70 | 1 | `gazetteer_places_admin_code`, `gazetteer_places_bkg_municipality_geom`, `place_slugs_pkey` | the Gemeinde by its key (a bitmap AND of the key index and the Gemeinde partial index), its slug by key; one outlier of 87 ms in eight |
| api_poi_by_key | 8/17 | 3/5 | 4 | 1 | `osm_pois_pkey` | one row by its key; the ~7 ms is the family rule check (the source rules matched against each of the 296 families asked), not the read |
| api_fuel_slug_owner | 1/9 | 3/5 | 4 | 1 | `energy_page_slugs_slug`, `fuel_stations_page_key` | the slug's owner by `energy_page_slugs_slug`; the key path (`vf_page_key` expression index) only for a slug the table does not hold (two of the eight) |
| api_translation_read | 0/2 | 3/5 | 60 | 12 | `translation_cache_pkey` | twelve keys by the cache's primary key |
| api_street_near_each | 28/74 | 3/5 | 325 | 3 | `osm_addresses_geom_gist` | twelve nearest-first probes, 150 m, on the address GiST; the first call per point set reads the index cold |
| api_spot_candidates | 1559/2086 | 3/5 | 341 365 | 1 | `charging_sites_pkey`, `db_stations_geom_open`, `energy_page_key_heads_pkey`, `energy_page_keys_item`, `energy_page_slugs_pkey`, `fuel_stations_geom_gist`, `station_slugs_station`, `tmc_locations_motorway_points_gist` | **slow**: the charging arm. Fuel, station and rest arms are GiST nearest-neighbour reads (8 buffers, < 1 ms); the charging arm's `exists (… energy_page_keys … head)` is flattened to a semi-join that drives from every key of the head generation (84 816 rows through `energy_page_keys_item`, hashed), then probes `charging_sites_pkey` 84 816 times and only then applies `st_dwithin`: 341 352 buffers, ~1.75 s, the same at every position (custom plans too). The GiST on the charging sites' positions is never used |
| api_junction_lands | 6/42 | 3/5 | 848 | 92 | `tmc_locations_pkey` | 92 of the 300 codes are junctions; each one's Land by `contract_junction_land`; a background read |
| api_map_rail_delay_stations | 10/18 | 3/5 | 2 116 | 382 | `station_slugs_station` | 382 stations of categories 1 to 3 (a sequential scan of the stations register, 8 948 rows, 970 buffers, 5 ms: small), the newest slug of each |
| api_map_rail_delays | 210/330 | 3/5 | 14 387 | 219 | `budget_state_pkey`, `delfi_siri_et_calls_latest_contract_ref_aimed`, `delfi_siri_et_stop_pairs_station`, `feed_state_pkey`, `source_schedule_pkey` | the next hour's calls of the 274 IFOPTs in one chunk (6 503 calls through `delfi_siri_et_calls_latest_contract_ref_aimed`), folded per station, minute and line; one read per map refresh |
| api_road_page | 177/321 | 3/5 | 11 053 | 21 | `budget_state_pkey`, `feed_catalog_pkey`, `feed_state_pkey`, `gazetteer_places_bkg_city_geom_gist`, `place_slugs_pkey`, `road_events_ref_key`, `source_schedule_pkey` | the road's readings by `road_events_ref_key` (995 rows on A1), each one's closing rule (the regular-expression chain), place, detail and detour words and in-force check derived **before** the sort and `limit 21`: ~180 of the 205 ms. Deriving them after the limit would read 21 rows' payloads, not 995 |
| api_motorway_fuel | 24/42 | 3/5 | 2 267 | 149 | `energy_page_slugs_pkey`, `fuel_price_latest_pkey`, `fuel_stations_geom_gist` | 99 anchors (A1), two stations each by the fuel GiST, the newest price per grade by `fuel_price_latest_pkey` |
| api_catalogue_places | 78/127 | 3/5 | 33 160 | 50 | `gazetteer_places_bkg_municipality_geom`, `place_slugs_pkey` | every Gemeinde (10 956) and its slug for the page's window count; the page is 50 |
| api_situation | 28/58 | 3/5 | 1 503 | 1 | `road_events_contract_event_id`, `road_events_open`, the Autobahn day partitions (`ext_id, observed_at`, `observed_at`) | one id, the message by `road_events_contract_event_id`; on a par with main (13 ms each in the A/B below) |
| api_situations | 24/30 | 3/5 | 1 736 | 22 | `road_events_contract_event_id`, `road_events_open`, the Autobahn day partitions (`ext_id, observed_at`, `observed_at`) | thirty ids in one read, by `road_events_contract_event_id`: about two reads of api_situation for thirty |
| api_road_situations | 220/344 | 3/5 | 13 114 | 21 | `autobahn_roads_pkey`, `road_events_open`, `road_events_ref_key`, `road_events_source_feed_live`, the Autobahn day partitions (`ext_id, observed_at`, `observed_at`) | the road's situations (341 on A1) and their place on the line; the note columns grew it, see the A/B below |
| api_road_situations_stretch | 176/320 | 3/5 | 11 883 | 0 | `autobahn_roads_pkey`, `road_events_open`, `road_events_ref_key`, `road_events_source_feed_live`, the Autobahn day partitions (`ext_id, observed_at`, `observed_at`) | as the road, with the stretch test; the stretch bounds here follow location-code order, not the register's chain, so the explained run kept none |
| api_area_situations | 304/628 | 3/5 | 39 438 | 21 | `hh_roadworks_answerable_geom`, `opendata_roadworks_answerable_geom`, `road_events_contract_location`, the Autobahn day partitions (`ext_id, observed_at`, `observed_at`) | `road_events_contract_location` within 20 km, the city roadworks by their GiST; the note columns grew it fourfold in buffers, see below |
| api_state_situations | 608/4228 | 3/5 | 49 142 | 21 | `road_events_open`, `road_events_source_feed_live`, the Autobahn day partitions (`ext_id, observed_at`, `observed_at`) | `de` (the eighth call) 4 228 ms, a Land 300–1 585 ms; the note columns grew it, see below |
| api_state_placed | 61/116 | 3/5 | 5 484 | 1 | `road_events_open_land`, the Autobahn day partitions (`ext_id, observed_at`, `observed_at`) | the stored Land (`road_events_open_land`); `de` reads nothing (0.8 ms) |
| api_state_messages | 300/1150 | 3/5 | 14 549 | 1 | `road_events_open`, `road_events_source_feed_live`, the Autobahn day partitions (`ext_id, observed_at`, `observed_at`) | the lamp's view of a Land, `de` 1 150 ms; on a par with main |
| api_area_messages | 88/205 | 3/5 | 5 457 | 1 | `road_events_contract_location`, the Autobahn day partitions (`ext_id, observed_at`, `observed_at`) | the lamp near a point; the note columns are not read by it |
| api_road_messages | 128/181 | 3/5 | 9 058 | 1 | `road_events_open`, `road_events_ref_key`, `road_events_source_feed_live`, the Autobahn day partitions (`ext_id, observed_at`, `observed_at`) | the lamp of a road; on a par with main |
| api_road_messages_stretch | 120/283 | 3/5 | 9 058 | 1 | `road_events_open`, `road_events_ref_key`, `road_events_source_feed_live`, the Autobahn day partitions (`ext_id, observed_at`, `observed_at`) | as the road, with the stretch test |
| api_road_covering | 229/421 | 3/5 | 22 080 | 1 | `road_events_open_land`, the Autobahn day partitions (`ext_id, observed_at`, `observed_at`) | the Länder covering a road's class by the stored Land; on a par with main |
| api_road_lamp_messages | 241/403 | 3/5 | 16 198 | 8 | `road_events_open`, `road_events_ref_key`, `road_events_source_feed_live`, the Autobahn day partitions (`ext_id, observed_at`, `observed_at`) | 8 to 11 roads per call; on a par with main |
| api_crossing_lamp_messages | 247/411 | 3/5 | 18 806 | 19 | `road_events_open`, `road_events_ref_key`, `road_events_source_feed_live`, `tmc_locations_motorway_gist`, `tmc_locations_pkey`, the Autobahn day partitions (`ext_id, observed_at`, `observed_at`) | 40 to 5 crossings per call (the eight calls shrink the list: 411 to 88 ms); on a par with main |
| api_state_motorways | 63/336 | 3/5 | 3 297 | 15 | the Autobahn day partitions (`ext_id, observed_at`, `observed_at`) | Autobahn GmbH rows of a Land; `de` 336 |
| api_land_town_situations | 80/187 | 3/5 | 4 148 | 1 | `gazetteer_places_bkg_city_geom_gist`, the Autobahn day partitions (`ext_id, observed_at`, `observed_at`) | ten Gemeinden of a Land, each Autobahn row's nearest within 20 km |
| api_motorways | 271/322 | 3/5 | 32 362 | 121 | `autobahn_roads_pkey`, `road_events_open`, `road_events_source_feed_live`, `tmc_locations_motorway_points_gist`, `tmc_locations_road_number`, the Autobahn day partitions (`ext_id, observed_at`, `observed_at`) | the catalogue's roads with their situations read once; no slower than main |
| api_motorways_live_land | 347/546 | 3/5 | 31 283 | 121 | `autobahn_roads_pkey`, `road_events_open`, `road_events_source_feed_live`, `tmc_locations_motorway_points_gist`, `tmc_locations_road_number`, the Autobahn day partitions (`ext_id, observed_at`, `observed_at`) | the same with the Länder derived live (the background read cold) |

### The situation reads against main (the note columns)

The traffic-message relation's new trailing columns (the publisher's
description, place words, stretch ends, the centre of the location, the
jam and works rule: three JSON path reads of each message's stored
payload) are computed for every row a list keeps before its limit: the
lists materialise the answering rows (`answering`, read twice, by the list
and by its family counts), so each of 341 situations on A1, or of every
situation in a Land, decompresses its payload once more, where only the
21 listed rows show a note. The lamp statements read none of them and the
planner drops them: equal buffers. Main's text and release/a's, alternated
statement by statement in the same minutes, the same arguments:

| Statement | main p50/max | release/a p50/max | main buffers | release/a buffers |
|-|-|-|-|-|
| api_road_situations | 149/431 | 180/389 | 10 329 | 13 105 |
| api_area_situations | 228/527 | 239/610 | 9 837 | 39 305 |
| api_state_situations | 443/1 171 (de 1 171) | 522/3 365 (de 3 365) | 28 574 | 49 259 |
| api_situation | 13/31 | 13/34 | 1 515 | 1 515 |
| api_road_messages | 121/202 | 96/136 | 9 064 | 9 064 |
| api_road_lamp_messages | 221/290 | 234/392 | 16 226 | 16 212 |
| api_crossing_lamp_messages | 231/510 | 222/449 | 19 006 | 18 986 |
| api_state_messages | 313/2 862 | 290/1 348 | 14 637 | 14 649 |
| api_road_covering | 276/423 | 299/509 | 21 997 | 22 020 |
| api_motorways | 279/429 | 198/232 | 32 361 | 32 378 |

The three lists that grew (road, area, Land) would read the note columns
for the listed rows only if the columns were derived after the order and
the limit (a lateral over `placed`/`answering e` after `limit`), not in the
shared relation: the Land list's de call is the one past the budget's
reach (3.4 s against 1.2 s).

### Slow, and why

- **api_spot_candidates, 1.3–2.1 s every call.** The charging arm's
  page-list test is flattened into a semi-join that drives from the 84 816
  page keys of the head generation and probes each site by its primary key
  before the distance test; the charging GiST is never used. The fuel,
  station and rest arms take 0.1 ms each. A test that cannot be flattened
  (the `exists` read per candidate after a nearest-first GiST read, e.g. the
  arm as a lateral with `offset 0`, or the head generation read through a
  scalar subquery the key lookup compares to) would make it a GiST read of
  a few rows and a key probe each.
- **api_road_page, 87–321 ms.** Every derived column of the road's rows
  (995 on A1) is computed before the sort and the limit of 21; moving the
  derivations to the outer select (over the limited `e`) leaves them for 21.
- **api_road_situations, api_area_situations, api_state_situations**: the
  note columns, above.
- api_map_rail_delays (210), api_catalogue_places (78) and the lamp
  statements (88–300) are over 50 ms by the size of what they read, on a
  par with main where they existed; no sequential scan of a large table in
  any plan (the only ones are `autobahn_sweeps`, 17 buffers, the stations register,
  970, and tables of a few hundred rows).

### The three slow statements fixed (2026-12-10)

The same method, values and pacing as the table above (prod, `api_reader`,
read only, 8 runs each, generic after 5). Rows identical: old and new text
of every statement whose text changed were run with the same values in one
repeatable-read snapshot (the same rows and the same `now()`), and
`md5(array_agg(row))` and the row count compared: 176 runs, every pair
equal (8 value sets each for the eight below, 2 each for the twelve lamp
and motorway statements whose relation lost the note columns).

| statement | before p50/max ms | after p50/max ms | before buffers | after buffers | what changed |
|-|-|-|-|-|-|
| api_spot_candidates | 1559/2086 | 187/238 | 341 365 | 154 460 | the charging arm is a nearest-first read on `charging_sites_geom_gist` (`order by geom <-> point limit $8` over the open sites; no `offset 0` was needed, the plan takes the GiST order), each candidate's place on the newest page list one probe of `energy_page_keys_item` (a scalar `coalesce((select true … limit 1), false)`, which cannot be flattened into the semi-join); the closed sites, which the partial GiST does not hold, are a second arm merged by distance |
| api_road_page | 177/321 | 48/54 | 11 053 | 6 841 | the closing rule, the in-force check, the point and the place, detail and detour words are derived after the sort and `limit $5 + 1`, from each kept reading read again by `road_events_pkey` |
| api_road_situations | 220/344 | 157/311 | 13 114 | 9 771 | the note words (description, place words, jam and works reading) are read after the order and limit, by `road_events_pkey` per listed row (`note_ref`), not in the shared relation |
| api_road_situations_stretch | 176/320 | 196/291 | 11 883 | 8 499 | as api_road_situations (the stretch list answered 0 rows on A1; p50 within the run-to-run spread, buffers −28 %) |
| api_area_situations | 304/628 | 217/799 | 39 438 | 9 820 | as api_road_situations; buffers back to main's (9 837) |
| api_state_situations | 608/4228 | 418/1570 | 49 142 | 28 176 | as api_road_situations; buffers back to main's (28 574); `de` is still the max |
| api_situation | 28/58 | 13/23 | 1 503 | 1 479 | as api_road_situations (one row) |
| api_situations | 24/30 | 27/31 | 1 736 | 1 655 | as api_road_situations (by id); within the spread |

The kind fold reads none of the four note columns: `event_kind`, the
filters and every list order are computed in the relation from other
columns, and the jam and works readings are folded in Go after the scan, so
the rows each list keeps do not depend on them.

What is left of api_spot_candidates: the closed-sites arm (146 of the
151 ms of its explain, 154 436 buffers) is a sequential scan, because both
GiST indexes on the charging sites are partial (`closed_at is null`). On prod
no closed site is on the newest charging page list (0 of 2 357 closed
sites, 2026-12-10; the platform lists open sites only), so the arm answers
nothing; it stays for the minutes between a closure and the next list. A
viafrei-database GiST index on the charging sites' positions where `closed_at is
not null` (2 357 rows) would make it a GiST read too.

## Statements (Release B: the station page and the railway search, 2026-12-10)

Measured on prod as in Release A: 8 runs a statement (the generic plan
settles at 3/5), the explain on the last value set; old and new SQL bound
with the same values and compared by `md5(array_agg(t))` and the count in
one repeatable-read snapshot, 8 of 8 value sets equal for each statement
below. The values are two stations of each category 1 to 4.

| statement | before p50/max ms | after p50/max ms | before explain | after explain | what changed |
|-|-|-|-|-|-|
| api_station_facilities | 167/391 | 22/36 | 199 ms, 5 932 buffers | 15 ms, 1 584 buffers | the DHID of a ref is matched only on the refs that hold it (a plain `strpos` inside the one expression of both sides, which the planner cannot hash), the station's units are found before their state and the other list are joined (a subquery kept by `offset 0`), and each unit's family freshness is read for that family alone (a lateral kept by `offset 0`, not a hash join over every family) |
| api_stations_page_09 (near, railway) | 30/251 | 20/30 | 507 ms, 72 957 buffers (20 km of Berlin) | 106 ms, 13 140 buffers | a railway search narrows to the stops an open register record with an EVA number names before each stop's modes and register record are read, as a hashed test (`(... in (...)) is true`); a semi-join was planned after them |
| api_stations_page_09_folded | 22/211 | 20/47 | as above | as above | as above |
| api_stations_page_01_folded (near) | 152 mean, 648 max (197 000 calls) | not released | 114-155 ms, 21 700 buffers (20 km of Berlin, page of 21, 2026-12-22) | 4 ms, 481 buffers | the page's stops are read nearest first from the location index, then only the stops within the last one's distance; every stop in the radius was placed and sorted (nearestPage). Rows equal to the former text at fourteen places, radii and page sizes. Where the radius holds fewer stops than the page the walk reads the whole radius: at a sparse place 1.5 ms before and after; for a caller of the small timetable source alone in the middle of Berlin, 81-90 ms before and 185-189 ms after |
| api_stations_page_01 | as above | as above | as above | as above | as above |

The same railway narrowing holds for every railway shape that a position,
a text or a code narrows (shapes 09 to 15 and 25 to 31, plain and folded);
the parity replay checks each against the view.

Measured, not changed:

- api_board_calls (p50 170 ms, 77 ms at a main station): index reads
  throughout, its cost the board's size (784 stop times, 145 calls, 106
  real-time look-ups); the fresh sources are read once a statement (10 ms) on
  purpose, since a check per call was slower.
- api_location_place (p50 38 ms, custom plans up to 120): the district
  branch finds the point on the surface of each of the 800 districts (12 of
  13 ms). A box test before it was tried and made it a GiST bitmap read of
  45 ms, so it was left out; a stored point per place in viafrei-database
  would remove the cost.

Added in Release B, measured on prod 2026-12-11 03:19 Berlin (host load
8.6, role api_reader): one transaction a statement under the read
settings, 8 EXECUTEs, then `EXPLAIN (ANALYZE, BUFFERS)`; every statement
settled generic at 3/5. The values: eight Berlin stop and station DHIDs
with every survey family; Köln's centre for the lorry statements (the
place card's radii, every lorry family); 20 positions on a 600 m grid
around Köln's centre, 500 m, every charging family, for the nearest
charging site.

| statement | asked by | explain | rows | what it reads |
|-|-|-|-|-|
| api_stop_surveys | listStopBoards include=survey (the place cards' stops) | 0.12 ms | 7 | the survey table's partial index on the open rows' DHID |
| api_lorry_place_sevas | listRoadConditions include=lorry (the place cards' roads) | 83.2 ms, 11 526 shared hits | 1 | InitPlan 2 reads and groups the 3 050 priority-route rows within the coverage radius (41 ms), the rest the network's restrictions |
| api_lorry_place_ivm | as above | 0.50 ms | 1 | |
| api_lorry_place_hb | as above | 0.56 ms | 1 | |
| api_lorry_place_city | as above | 23.9 ms | 1 | |
| api_lorry_long_near | as above | 18.6 ms | up to 6 | |
| api_parking_nearest_charging | listParkingOptions include=nearest_charging (the place cards' parking) | 12.5 ms, 2 494 hits | 20 | one nearest walk of the charging sites' position index a site, its points' highest power by the points' site key |

The road card's lorry rows cost about 127 ms a Köln place page (the five
lorry statements in one read); api_lorry_place_sevas is most of it.

Measured, not changed: api_lorry_place_sevas's priority routes
(InitPlan 2) cannot read fewer than every row in the radius and keep its
rows. Its row counts every segment (`count(*)`) and every route
(`count(distinct group_id)`) within the coverage radius, so a nearest
walk with a limit, or a `distinct on` over an index order, would change
`segments` and `route_count`. Only `nearest_m` (a `min`) and the first 12
streets need an order, and sorting 3 050 rows is a small part of the
41 ms. The cost is the geography `ST_Distance` of each row read through
the box. Its text is the platform's statement, which the legacy replay
compares row for row, so a cheaper distance test belongs in that
statement's own release, with its replay.

### A position abroad: the nearest German Gemeinde and the border crossings (2026-12-11)

Measured on prod as the API's reader, read only, Strasbourg centre
(7.7521, 48.5734), eight executions each; every statement settled on its
cached generic plan (generic 3, custom 5).

| statement | ms | rows | read |
|-|-|-|-|
| api_location_border_gemeinde | 0.134 | 1 | the gazetteer's GiST index, nearest first |
| api_border_candidates | 0.600 | 28 | the location code list within 60 km |
| api_near_national_border | 15.1 | | 25 samples a candidate against the boundary parts |

Inside Germany none is read. Abroad, describeLocation reads the first
(+1 statement); the other two run only with include=border_crossings
(+2 statements). The boundary statement is the platform's text, which the
legacy replay compares row for row. It is taken as is: a cheaper test of
nearness to the line (a distance to the boundary's ring, say) would not
judge a Land border and a sample on a part's edge as the 25 samples
covered by the parts do, so its rows would not stay identical.

### The place card: nearby motorways and line colours (2026-12-11)

Measured on prod as the API's reader, read only, by explain analyze on
the cached plan.

| statement | ms | read |
|-|-|-|
| api_nearby_motorways | 21.1 exec, 14.8 plan (Berlin Mitte) | the location code list's motorway junctions, nearest first, three roads |
| api_line_colours | 0.58 | each departure's trip and route by their keys |

The nearest motorways were planned at every call (production 2026-12-26:
69 058 plans in 68 957 calls, 1.8 ms each beside 1.6 ms run), as a limit that
is a parameter is planned as a tenth of all points and the plan for the value
asked looked cheaper each time. The two lorry networks along a motorway were
too, by the number of families asked. Their values are read through one-row
subqueries since, so the server keeps one plan. On the location code list's
2 938 junctions in a throwaway database, planning and running in ms, before
and after: Berlin 0.69 + 0.39 and 0.01 + 0.38, Köln 0.64 + 0.39 and
0.01 + 0.40, the Uckermark 0.64 + 0.38 and 0.01 + 0.42, the Eifel 0.68 + 0.42
and 0.01 + 0.43; the plan's shape is the same.

Of 36,566 routes, 995 state a colour and 833 a text colour; a line of no
stated colour answers null. A departure board reads the colours once for
all its departures (+1 statement), none when no trip is named.

### A nearby motorway's lamp at its junction: measured, not shipped (2026-12-11)

The lamp of each nearby motorway at its nearest junction (exit-local) was
read with the crossings' junction page read: the three junctions the
bundle's nearby card lists, every unheld roads and weather family of the
register, now. Measured on prod as the API's reader, read only, eight
executions each, the explain on the last (execution ms, shared buffers):

| statement | Köln | Leverkusen | Berlin Mitte |
|-|-|-|-|
| api_junction_lands | 0.9 (40) | 1.2 (38) | 0.6 (27) |
| api_crossing_lamp_messages | 87.3 (6 563) | 143.1 (7 530) | 53.2 (5 820) |
| api_crossing_lamp_warnings | 7.2 (969) | 21.0 (2 627) | 2.8 (195) |
| api_road_sources | 14.9 (2 900) | 31.7 (2 900) | 21.4 (2 900) |
| api_road_coverage | 0.04 (1) | 0.03 (1) | 0.05 (1) |
| sum | 110 | 197 | 78 |

78 to 197 ms on every place bundle, idle, against the bundle's p95 budget
of about 300 ms (#402), so it is not read on the request path. The data
kept in memory cannot stand in for it: the kept road pages (the
catalogue's lamps) hold each road's messages and warnings without the
point they are placed at, so a lamp judged from them is the road's, the
catalogue's motorway.lamp, which the card already carries. The field
waits for a kept read of junction pages. api_junction_lands stays a
background read (above).

### The place cards: the lamp's messages near a point, and independent reads side by side (2026-12-22)

`GET /v1/place-cards` answered 19 % of its requests after more than 500 ms
in the production window read. The time went
to waiting for the key's admission permits, not to one slow statement: a
bundle no other bundle overlapped in its process was over 500 ms in 2.6 % of
cases, one overlapped by two others in 47 %. The position's Gemeinde is not
the cost: the neighbours' statement, the dearest that reads it, takes 3 ms.
Two changes, no row of any answer changed.

**api_area_messages** narrows the newest motorway rows to the radius's box
before a situation is built of them, as api_area_situations does
(`motorwayNear`); it built and measured every motorway row of the country
for each position. Measured on prod, read only, old and new text in turn in
one snapshot, seven executions each, the first dropped (execution ms,
median / max; the rows compared whole, identical in all eight cases):

| position, radius | before | after | shared buffers, both |
|-|-|-|-|
| Köln, 5 km | 18.0 / 18.9 | 13.3 / 14.5 | 1 362 |
| Garding, 5 km | 18.3 / 42.0 | 15.4 / 20.0 | 1 068 |
| Kehl (border), 5 km | 12.9 / 25.1 | 7.8 / 13.7 | 1 075 |
| Frankfurt, 5 km | 19.0 / 27.4 | 13.5 / 17.1 | 1 405 |
| Leverkusen, 5 km | 30.4 / 53.7 | 26.4 / 36.0 | 1 419 |
| Hamburg, 5 km | 25.5 / 31.1 | 20.4 / 21.1 | 1 633 |
| Aachen, 20 km | 23.0 / 26.0 | 16.6 / 17.3 | 1 394 |
| Kassel, 1.2 km | 18.1 / 19.7 | 9.2 / 10.3 | 1 076 |

The plan reads the same pages: the newest sweeps are read either way, and
the saving is the situations no longer built.

**Reads that do not need each other's answer run side by side**: a stop
board's line colours, page slugs, alerts and surveys; the sharing beside
the stops' facilities; the lorry networks beside the road situations. The
statements, their number and their permits are unchanged; each read no
longer queues for its permit behind the one before it. The three plan reads
of the nearby motorways stay one after another: in a replay of the window's
arrivals, reading them at once gained nothing.

At radius 0 and at the largest radius (50 km), eleven positions each, the
rows are identical too: at 0, 12.7 ms before and 7.8 after (the medians'
median); at 50 km mostly 4 to 12 ms less (Kehl, 22.4 to 15.1), with no
measurable difference where the answer is large (Köln, 119 kB, 45 to 60 ms
either way).

The reads run at most `ReadsAtOnce` together (`features.SideBySide`), as a
station page's do, and a failed read cancels the ones after it.

**The facilities of a board's stops are one read**, not two a stop:
api_stations_by_ids and api_stops_facilities are the texts of
api_station_by_id and api_station_facilities over a list. Measured on prod
in one snapshot, the rows identical in all six places (execution ms, medians,
the single statements' sum before):

| place | stations before / after | facilities before / after |
|-|-|-|
| Köln | 5.8 / 2.4 | 26.0 / 20.8 |
| Berlin | 12.8 / 10.6 | 45.5 / 37.2 |
| Hamburg | 5.2 / 1.8 | 27.0 / 19.6 |
| Garding | 4.5 / 1.6 | 7.7 / 2.3 |
| Kehl | 6.8 / 3.0 | 20.2 / 12.4 |
| Kassel | 4.6 / 2.2 | 11.2 / 5.5 |

The gain is the permits: about nine reads a bundle become one.

**The nearby motorways' plans come from a kept read of every motorway's**
(`db.kept_refresh_at`, 60 s): one read of all 121 roads (115 to 250 ms, 222
rows) a minute per family set and audience in place of three reads a bundle.
The sources change these rows every 15 minutes at the most (the last 24
hours: 27 changes of one, one of another), and the answer is as of the kept
read. The roads compared (A1, A3, A7, A9, A57) answer the rows of their own
read in its order.

**The parking reads' family rule** looks for a family's first rule only when
a rule that keeps rows back matches it (`heldFamilies`). For the 71 families
kept: 2.5 to 1.0 ms for an own key, 3.1 to 1.6 ms for a public one, once or
more a statement; the parking statements take 1 to 3 ms less in most places
(Köln api_parking_near_own 12.9 to 10.3, Kehl api_parking_near_share_alike
6.2 to 4.3) and answer the same rows in every case read. The energy reads
keep their own form, which was faster there.

**api_lorry_place_city** asks each source's reach on its own and stops at its
first row. As a semi-join every row within 10 km was measured, then compared
with every source (execution ms, medians; rows identical in 21 cases):

| place | before | after | shared buffers before / after |
|-|-|-|-|
| Dresden, 5 km | 234 | 148 | 10 844 / 4 339 |
| Dresden, 300 m | 98 | 15 | 8 212 / 1 707 |
| Hamburg, 5 km | 101 | 52 | 5 788 / 3 106 |
| Köln, 5 km | 45 | 24 | 2 191 / 1 537 |
| Bonn, 5 km | 1.8 | 4.0 | 160 / 467 |
| no network near | 1.0 | 1.0 | 102 / 106 |

**Tried and not taken: api_lorry_place_sevas.** Its cost in Köln (94 to 110
ms, 5 700 lines within the box) is the distance on the spheroid, about 8 µs a
line for some 45 ms, and two scans of the same rows. Reading the rows once
halves the buffers and answers the same rows, but saves 20 ms at best and nothing in some places, and
the same form of the city statement went from 264 ms to 2.2 s in Dresden.
The distance is what has to go: a stored planar geometry (its distance takes
3 ms for the same lines), which is a column of the database's own release.

A replay of the window's arrivals through the permits, each bundle's reads
scaled to the storage time it logged, with 7 ms a read beside its statements
(an estimate: it answers 12.8 % over 500 ms where production logged 19.6 %;
the last column leaves those 7 ms out):

| bundles over 500 ms, each line with the ones above it | reads | share | without overhead |
|-|-|-|-|
| before | 45 | 12.8 % | 16.8 % |
| the lamp's messages narrowed | 45 | 12.4 % | 14.2 % |
| independent reads side by side | 45 | 8.5 % | 12.3 % |
| the stops' facilities in one read | 36 | 6.6 % | 11.7 % |
| the nearby motorways' plans kept | 33 | 5.4 % | 10.4 % |
| the parking reads' family rule | 33 | 5.1 % | 9.8 % |
| the city lorry networks' reach | 33 | 5.0 % | 9.6 % |

The effect in production is not measured. What remains is the bundle's own
work, the stop boards' calls first (one statement already, 27 ms a bundle,
spread over each call's delay lookups).

### The place cards' parking lists and the keepers' road sources (2026-12-22)

listPlaceCards was 61 % of the storage time of the API's requests on prod, and
its parking card, lorry parks and rest areas read api_parking_near and
api_parking_next_near each on their own, with one or two more of both when a
list was empty (its credits): about five of each a bundle. They are one read
now (features.WithParkingTogether, api_parking_circles), and an empty list
that read its whole circle names its credits from that read. Measured on prod
in one warm session, 15 places: 538 ms for the six statements a place, 167 ms
for the one.

At dense places (prod, 2026-12-22 evening, the host busy; eight executions each,
then one EXPLAIN): the cards' three lists p50 54 ms, max 148 ms in Cologne
(5 409 buffers) and 38 / 112 ms in Berlin (2 587). The largest single list, 50 km
around Cologne with 50 sites asked: p50 69 ms, max 119 ms, 19 521 buffers; the
two statements before p50 78 and 39 ms, max 210 and 99 ms, 27 487 buffers
together. All are under the 200 ms budget.

api_road_sources was read about six times a second, some five of them by the
keepers (calculated from their rounds), whose reads carry no versions and so
were never shared. The reads without versions, the keepers' and those of a
request whose answer is not cached, share one read of a family set within
db.provenance_status_ttl now, under a key no tagged answer reads.

Tried and not taken: a shorter first window for api_stop_boards_calls, the rest
read where a stop has too few departures (12 places: 308 ms before, 292 after).
The answer states each line's mode over the whole window, so the timetable's
part is read either way. A statement that reads the real-time figures of the
shown departures alone did not pay then (297 ms); it does since 2026-12-30, with
the routes read once each (api_stop_boards_next, below).

## The newer city roadworks in the list near a point (2026-12-22)

`api_area_situations` reads `domains.road_works` beside the two older city
stores and lists a work two publishers carry once (`roads_domain.go`). Prod,
read only, 2026-12-22, about 10:20 Berlin, host load 13.5, under
`store.ReadSettings`: `PREPARE`, eight `EXECUTE`s at 20 km around eight city
centres (Bochum, Rostock, Norderstedt, Berlin, München, Köln, Karlsruhe,
Hamburg) with every family of the register, `pg_prepared_statements`, then
`EXPLAIN (ANALYZE, BUFFERS)` around Bochum. Main's statement and this one ran
in turn, twice each. They ran as the owner: the API's role had no grant on the
table yet; the table's read policy is every role's and keeps every row, so it
adds no condition to the plan.

| Statement | Time p50/max (ms), two rounds | Plans g/c | Buffers | Rows | Indexes | Where the time goes |
|-|-|-|-|-|-|-|
| api_area_situations, main | 99/330, 94/336 | 3/5 | 3 853 | 21 | as in Release A | the traffic situations |
| api_area_situations | 110/281, 138/364 | 3/5 | 4 953 | 21 | also `road_works_geom`, `feed_catalog_pkey` | the works 15 ms (138 rows read, 59 works after the permits are folded), the comparison with the 314 other situations 27 ms |

The first form of the comparison measured the distance of every pair (18 408,
51 ms); a bounding-box test before it halved that. The table needs no new
index: 1 026 rows, 462 of them open.

What it adds within 8 km (6 km for Norderstedt) of the centre, in force at that
minute: Bochum 57 works, Rostock 119, Norderstedt 48. Of Bochum's works one
was already listed, as a road administration's message 96 m away: it is
listed once, with both credited. No open work lay within 500 m of a row of the
two older city stores.

## A city roadwork's place and parties in the list near a point (2026-12-22)

`api_area_situations` reads, for the rows it lists, the names a city roadwork
gives for its parties and, when measured, whether it is a no-stopping zone (`worksListed`,
`roads_city.go`): one look-up by the store's primary key after the order and
the limit; the place words were in the row already. Prod, read only,
2026-12-22, evening: `PREPARE`, then `EXPLAIN (ANALYZE, BUFFERS)` of the
statement before and after in turn, twice each, 5 km around the centre, 21
rows, every family of the register. The figures are the second round's.

| City | Buffers before | after | Added per looked-up row | Index |
|-|-|-|-|-|
| Karlsruhe | 2 534 | 2 618 | 4.0 (21 rows) | `opendata_roadworks_pkey` |
| Aachen | 2 723 | 2 807 | 4.0 (21 rows) | `opendata_roadworks_pkey` |
| München | 3 470 | 3 554 | 4.0 (21 rows) | `opendata_roadworks_pkey` |
| Hamburg | 3 045 | 3 105 | 3.0 (20 rows) | `hh_roadworks_pkey` |

A look-up took 9 to 13 µs. The other cities' rows ask no look-up, and since the
zone is no longer told, München's ask none either (not measured again). The time of
the whole statement varied more between two runs of one form than between the
forms.

## City traffic, road context, coaches and the parking forecast (2026-12-23)

Measured on production, read only, 08:17 to 09:11 Berlin time, one
EXECUTE under `EXPLAIN (ANALYZE, BUFFERS)` with a custom plan. The tables of
the statements marked owner are readable to api_reader only from the database
release in `database.pin`, so they ran as the database owner; the others as
api_reader. Each statement decides its sources once (openFamilies: the source
rule and the source's own facts), by key, and keeps its index reads.

| statement | asked by | role | explain | rows | what it reads |
|-|-|-|-|-|-|
| api_coach_departures | listCoachDepartures | owner | 20 km, see below | 5 to 20 | the stops' position index, then a range of seconds a service day of each stop's departures |
| api_city_states_near | listCityTraffic | owner | Hamburg, 2 km, 96 ms; 3 km with 50 segments 169 ms; Berlin (none measured) 1 ms | 5 to 50 | the segments' position index, each segment's state by its key |
| api_city_counts_near | listCityTraffic | api_reader | Hamburg 51 ms | 15 | the counting sites' position index, counts and profiles by site |
| api_covered_city, api_covered_coach | the background, every db.covered_snapshot_ttl | owner | the city: 179 and 203 ms, 5,539 buffers (2026-12-25); the coach: not measured on production | the cells of 0.05 degrees that hold something | every segment, open counting site and open coach stop, once |
| api_city_counts_past | listCityTraffic | owner | Hamburg, 14 sites, 28 days, 19 to 64 ms | 126 | each day's partition by site, measure and interval |
| api_road_context_near | listRoadContext | api_reader | Karlsruhe 44 ms, Hamburg 33 ms | 5 | the open context rows' position index, once a kind |
| api_traffic_cameras_near | listRoadContext | api_reader | Hamburg 21 ms | 5 | the open cameras |
| api_parking_forecast | listParkingOptions include=forecast | api_reader | 20 München sites 6 ms | 200 | the forecast bands of the listed sites |

The coach read at its largest radius, 20 km, was 531 ms on its first run for
Berlin (92 ms read again, plus 54 ms to plan), so it now cuts the list before
it looks anything up for its rows: the departures still to leave are ordered
and limited first, and only those due already are each judged by their
prediction. The rows are the same as before for Berlin, Hamburg and München,
at 5 and at 20 departures. After the change (09:35 Berlin time), the first
run of a window not read before: Berlin 255 ms, München 155 ms, Hamburg
77 ms, Frankfurt 67 ms, Dresden 97 ms; 19 to 103 ms read again; planning 30
to 108 ms once a connection. Berlin's own first window could not be made cold
a second time.

Since 2.24.0 the cut is made before the timetable is joined at all: of each
stop, service day and clock the earliest departures alone, as many as the list
holds, are read in the order of the stop's departures' index, and trips, days,
routes and operators are looked up for those (coachDue); where no coach stop
lies within the radius nothing is read (db.covered_snapshot_ttl). The rows are
the same (TestCoachDeparturesAreThoseOfTheReadThatJoinsThemAll).

## The road context at a crowded place (2026-12-27)

The read of a place with 18 kinds of 5 000 rows each within its widest radius
(`TestTheRoadContextOfACrowdedPlaceIsReadInTime`, internal/perf) took 425 to 579 ms on a
laptop, its limit being 500. The plan spent most of it on work repeated for
each of the 90 000 rows found: comparing a row's kind with the asked kinds one
by one, up to four times over (70 to 105 ms for one of them), and measuring
points as geographies (252 ms for 90 000, 149 ms by `st_distancespheroid`, the
same geodesic without the conversion). A row's kind is looked up once since, in
one object of the kinds asked (about 30 ms), and a point's distance is taken
with `st_distancespheroid`, rounded to the 1e-8 m `st_distance` rounds to, so
the rows are the same and their distances agree to that 1e-8 m.

On one throwaway database, the two texts alternating on a busy laptop, the
generic plan (3 generic, 5 custom): 430 to 870 ms before, 303 to 560 ms after;
reading and choosing the rows in reach 264 ms before, 73 to 80 ms after. The
places' index is still read once. Production's plan (plain `EXPLAIN`) reads
the same indexes: `road_context_features_answerable_geom`,
`road_context_features_feed_kind_open` for a kind asked farther, and the key.

## The register's probe (2026-12-27)

`api_register_probe` and `api_provenance_static_probe` took 6.1 and 6.2 ms a
call on production since the sources' own facts are in them (#584), the
shortest 1.4. Measured by its parts on copies of production's sizes (the
fastest of 200): the facts 3.32 ms, of which taking the eight groups answers
rest on out of each source's document was all but 0.8; the row versions of 440
rows 0.11 ms; the views' definitions 0.14 ms. The facts are hashed whole since,
seeded with the time they were written: 0.92 ms, so about 1.4 ms for the probe
where it was 3.8. Every change it saw before it still sees
(TestASourceHeldByItsFactsEndsTheAnswersBefore,
TestTheRegisterFingerprintMovesWithEveryLicenceInput). The plan is the same:
one pass of `source_facts`, 325 rows on 95 pages.

## The energy index (2026-12-30)

A question about a whole town, or in an order by price or power, is chosen from
an index of every charging place and filling station, read off the request path
every two hours, up to half an hour earlier by chance (`db.kept_index_*`); what is
answered of it is then read by key. Its reads have no join: joined, they took more
than 5 s under the generic plan, so the rows are put together in the process. The
charging records and their points are read a source at a time, which keeps the
memory of a read small (below) and each statement short. Measured on production,
read only, 30 December about 09:15 UTC, one read each; "rows" are the rows read.

| Statement | Time | Rows | Plan |
|-|-|-|-|
| api_index_towns | 83 ms | 10 956 | the Gemeinden's partial index |
| api_index_charging_pages | 227 ms | 85 052 | the newest generation by the key |
| api_index_charging_sites | 1.6 s over 54 sources; the largest 272 ms | 166 876 | the sources' sites by the key |
| api_index_charging_points | 6.5 s over 54 sources; the largest 3.9 s | 473 865 | the source's points by its index; the inner read is a fence, so what is made of a point's further facts is made once |
| api_index_fuel_stations | 102 ms | 13 419 | the open stations in the order of the key |

The reads by key, eight runs each (five custom plans, then the generic one):

| Statement | Asked | First | Others |
|-|-|-|-|
| api_charging_of | 20 sites of Berlin | 35 ms | 10-17 ms |
| api_charging_of | 50 sites of Berlin | 58 ms | 19-43 ms |
| api_charging_of | 100 sites of Berlin | 80 ms | 33-58 ms |
| api_fuel_of | 230 stations of Berlin with their prices | 30 ms | 2-6 ms |
| api_index_families | every charging source | 7.9 ms | 5.1-5.7 ms |
| api_charging_site_towns | up to 1000 towns within 20 km of Koblenz, in place of 5 | 20 ms | 4-10 ms |

Memory, measured on a laptop with a test database holding a copy of those rows,
by the read itself. "Whole" is the first form, which held the records and points
of every source at once; "by source" is the one in use.

| MiB of heap | Whole | By source |
|-|-|-|
| the index alone | 38 | 31 |
| old and new index together | 75 | 63 |
| highest during a refresh, old and new index included (what is live, collected at every 5 %) | 168 | 84 |
| of that, beside the two indexes | 93 | 21 |
| highest of the whole process, 300 MiB of other live data beside it, `GOMEMLIMIT` 400 MiB | 522 | 454 |

The 13 MiB the test itself holds are taken off, but for the last line.
A read takes 3 to 5.5 s there. Choosing the 3745 places of Berlin by price took
0.5 ms and their totals 0.8 ms.

## The place cards: first departures, road context, fewer waits (2026-12-30)

Prod, read only, 2026-12-30, about 18:42 Berlin, the host at its limit: 20
places from Berlin to a village, `store.ReadSettings`, the generic plan, the
statement before and the one after in turn, three rounds, each place's fastest
round.

| Statement | Before: median / mean / slowest (ms), blocks | After |
|-|-|-|
| api_stop_boards_calls, now api_stop_boards_next | 47 / 106 / 483, 7 660 | 30 / 54 / 243, 6 310 |
| api_road_context_near | 9.0 / 43 / 224, 2 293 | 3.3 / 16 / 76, 807 |
| api_parking_road_context | 6.8 / 38 / 210, 2 293 | 2.6 / 15 / 86, 807 |

- api_stop_boards_next reads the real-time figures of a stop's first departures
  alone. The board is ordered by the timetable, so those are the ones shown; of
  the later calls only the first of each line and mode is a row, which the
  stop's lines are told by. A question that names modes, and a key that may
  not read the Trip Updates, read api_stop_boards_calls as before; so does, after
  this statement, a question with a first departure of another source that may
  not be told.
- The road context asks whether a source is open and checked for the sources of
  the rows found, not for every source of the question (1 486 of the 2 293
  blocks), and measures a line of more than 200 points by its part near the
  place. A line with a segment longer than 4.5 km is measured whole.

`api_area_situations_sweeps`, production on the evening of 2026-12-30, median of
three runs in turn, 5 km, milliseconds and blocks, before and after: Berlin
157, 17 398 and 84, 2 078; Hamburg 30, 8 396 and 21, 698; Munich 86, 1 087 and
57, 1 038; Cologne 50, 925 and 38, 826. The repeated messages are found by a
sort, not by comparing every copying row with every row of the list; a
message's kind and a portal site's distance are found once; the families
credited beside a row are gathered once, not per row. What is left in a large
city is the distance to several hundred drawn areas on the ellipsoid. The same
rows at 200 places, and at 60 with 25 km and two weeks. Two cheaper distances
are not the same: in a plane of the middle latitude a rounded metre differs near
.5 for one area in 230, and PostGIS's own uncached distance for one in 33 000.

Both statements of each pair answered the same rows at 200 places and at 73
points beside the lines of most points.

The same evening, median of four in turn, the same rows at 200 places each:
`api_lorry_place_city` Hamburg 64, 26 354 and 51, 6 634; Dresden 214, 53 941
and 166, 18 704 (a city's source without a row in the box is not looked for);
`api_lorry_place_sevas` Cologne 146 and 102, Dortmund 90 and 74 (the sources of
a group by one grouping). `api_parking_circles`, 20 places, 15.7 and 14.3: the
families' rules once where both lists are one. More than half of its pages in a
large city are the truck parking reports of a source the key may not read,
walked to find one it may; the table does not say that it holds one source
alone. `api_charging_near` counts every site in the radius, and
`api_crossing_lamp_messages` reads every message within 15 km of the junctions
for the road's: both are left as they are.

The database worked for about 330 ms of the 1 824 ms a request for the cards held
its connections: in 14 samples of `pg_stat_activity`, 65 of 318 connections were
running a statement, 164 stood in a transaction after one and 89 after the begin.
A read therefore sends its begin and settings with its first statement
(`read_tx.go`), the needs, the lorry networks and the lamp's scope send their
statements together, a read's last statement takes the commit along (`runLast`)
where nothing follows it, and the car parks behind accepted terms are read once
for the cards' three lists, not once a list. The fixtures' 50 requests for the
cards, one after another on a laptop, three rounds, each piece of an answer held
back for 5 ms: the connections were held for 757 ms a request before (median;
slowest 948) and 352 ms after (434).

Tried and not taken: cutting a long line to a box 1 km wider than the radius (a
cycle route joins its parts by longer segments, so most were measured whole: mean
35 ms against 17 with 5 km).

## One read for all who wait (2026-12-31)

A loader that writes every source moves the probe of the register's rows at each,
so the register was read again and again, each read cut at a request's deadline of
2 s. The kinds of rows alone took most of that: an `exists` scanned one table whole
for each source. Past the snapshot's 5 s every request that had waited for the
failed read then read for itself, and their load failed the next read too.

- `api_register_rows` asks every table once for its distinct sources, or by a key
  that begins with the source: 181 to 195 ms alone, the same rows. An `exists` over
  the road messages is 3 ms alone while many sources have some, and scans them for
  each source in a table of two; reading their index once is 80 ms whatever they are.
- What may hold a source back is followed at once, whatever moves the probe: the
  terms (`api_register`, about 100 ms), how the sources are answered
  (`api_source_answers`, about 60 ms) and the fingerprint. It answers for 5 s
  (`db.register_stale_for`) while the reads fail, as before. The kinds of rows hold
  nothing back: they are read apart from it, once in `db.register_gather` while the
  register keeps moving, and the last ones stay while that read fails.
- `api_register_differences` (73 ms alone) ran with every read of the register, and
  only for the log. It is a read of its own, made at most once in
  `db.reference_versions_ttl`.
- A shared read (`snapshot.join`) runs once at a time whatever fails, under its
  own limit (`db.snapshot_timeout`) and not a request's. Who waited for one that
  failed waits for the next one, and is told when that fails too: 200 who wait
  for a failing read make 2 reads, one after the other, where they made 200 more.
- Requests that ask what a keeper does not hold share one read by the same rule
  (`liveOnce`).

## What is held around a place (2026-12-31)

The held reads around a place (`place_reads.go`) were meant to answer for an hour
and rarely did for a minute: their stamp held the probe of the rows the sources
are ruled by, which moves whenever a loader writes the row of a source again, to
the same values too. The stamp now holds what these rows say of the families asked
(`ruledAs`); the probe stands in for a family that is not decided. After a moved
probe the rulings are decided at once and not at the keeper's next tick: until
then every statement matches the patterns itself, which costs a small read
little and the road situations around a place up to 16 ms more (five places,
best of two).

More reads of the same answer are held, by one mechanism:

| read | what ends it |
| --- | --- |
| the lorry networks and the long-lorry roads | a change or a check of one of their sources |
| the everyday needs, the Gemeinde's key, where a page's point lies | a change of a source of theirs |
| the towns around a place with their motorways' lamps, the road situations | `db.kept_places_moving_for`; for the situations also the first change with the clock |

The last row rests on every road source, one of which always moves. Such an answer
says as of when it was read, and its max-age counts from there. The towns around a
bare position are read each time: no other page asks by the same one.

One place at one moment, with the rulings decided, in milliseconds and blocks (the
best of two runs, the statement alone); a held answer costs none of it:

| statement | metropolis | town | village | motorway junction | coast |
| --- | --- | --- | --- | --- | --- |
| `api_lorry_place_sevas` | 0.7, 168 | 0.7, 127 | 2.0, 235 | 17.2, 1 839 | 0.7, 127 |
| `api_lorry_long_near` | 3.0, 65 | 3.3, 89 | 6.1, 122 | 7.5, 148 | 0.4, 16 |
| `api_parking_osm_near` | 7.4, 281 | 1.8, 110 | 0.6, 65 | 9.9, 283 | 4.3, 394 |
| `api_road_context_near` | 2.4, 835 | 2.1, 798 | 2.5, 796 | 1.6, 797 | 2.4, 794 |
| `api_area_situations_sweeps` | 78.7, 2 226 | 3.3, 42 | 2.3, 8 | 21.8, 339 | 2.9, 56 |
| `api_area_messages_sweeps` | 16.2, 999 | 1.4, 24 | 0.5, 3 | 3.8, 122 | 1.5, 49 |
| `api_place_neighbours` | 1.1, 328 | 1.0, 325 | 1.0, 325 | 1.1, 325 | 1.1, 325 |
| `api_nearby_need_health` | 3.1, 342 | 0.9, 64 | 0.7, 42 | 1.0, 66 | 0.7, 43 |

## The station a town's bare name means

A search of the stations by name alone also reads whether the name is a town's.
Most texts name none and cost the first read alone; the third is read only where
the text is the beginning of a smaller town's name and a stop bears it whole.
Each measured once on prod, 2027-01-01, in milliseconds and blocks:

| statement | measured | plan |
| --- | --- | --- |
| `api_station_towns` | 27.5, 1 246 (Münster and Neustadt at once, 34 stations) | the names from `gazetteer_places_name_norm_btree`, the beginnings as a range of `gazetteer_places_name_norm_pattern`, each range on its own (`offset 0`; joined, every Gemeinde was compared: 45 ms), hashed to one scan of DB's station register (5 405 stations, 7 ms) |
| `api_stations_of_dhid` | 9.1, 396 (six main stations) | each stop by its key, its calls by one probe a stop of its family |
| `api_stops_served` | 1.3, 62 (two stops) | as the probe above |
