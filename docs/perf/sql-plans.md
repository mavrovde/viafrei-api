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
| api_area_punctuality | 4.3/8.8 | 3/5 | 0 | 4.8/20.3 | mechanical | region punctuality |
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
| api_lorry_rules | 13 ms mean | 0.4-12 ms (the view statement 0.6-13 ms in the same session) | 10 / 5 | opaque, one generic plan with a branch for a point (each lorry table's `*_geom_open` area index on its own geography) and one for a road (below) |
| api_poi_match | 608 ms mean, up to 2.1 s | 6-1 300 ms by branch (below) | 8 / 5 | opaque, one generic plan with a branch for each way the match is asked, only the asked one runs (below) |
| api_train_board | under 1 ms | not measured: the board table is empty on prod | - | - |
| api_sharing_stations_near | 50 ms mean | 0.7-7 ms | 5 / 5 | index scan of `gbfs_stations_geom_open`, each count by the status key |
| api_sharing_vehicles_near | 58 ms mean | 0.3-4 ms | 5 / 5 | index scan of `gbfs_vehicles_geom` |
| api_sharing_nearest | 46 ms mean | 5-33 ms | 5 / 5 | nearest-neighbour scan of `gbfs_stations_geom_open` |
| api_speed_official | 5 ms mean | 0.7-6 ms | 5 / 5 | the official cameras' area indexes |
| api_speed_osm | 139 ms mean, up to 320 ms | 89-177 ms | 5 / 5 | the Gemeinde cut (BKG points within 80 km) is read on the points' surface, which no index holds, as before |
| api_register | 61 ms mean, up to 1.4 s (7330 calls) | 18-35 ms | no parameters | the view's freshness lateral on control.data_status is not read: no column of the register used it |
| api_sources | 135 ms mean, up to 402 ms | 20-34 ms | 5 / 5 | one source set serves both the attribution and the licence's shared terms link |
| api_terms_texts | | 0.1-1.6 ms | 5 / 5 | |
| api_charging_near | 704 ms mean, up to 1.2 s | 6-58 ms warm, 30-960 ms cold | 5 / 5 | `charging_sites_geom_gist` nearest walk, the points by `charging_points_site`; each point's report probes the 18 status partitions by key, as before |
| api_charging_by_id | | 0.8-29 ms | 8 / 5 | the sites' key |
| api_charging_in_radius | 24 ms mean | 3-13 ms | 5 / 5 | |
| api_place_by_id | 162 ms mean, up to 256 ms | 0.1-3.5 ms | 5 / 5 | `gazetteer_places_pkey`: the view's text id matched no index |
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
test on the five tables. Production, read only, 2026-11-23, 15 runs of
five calls (a point at 2, 5 and 25 km for the other layers and the long
lorry, the road A1 for the long lorry, A7 for the others): 10 generic and
5 custom plans; the generic plan's point calls are index scans of the
five area indexes (0.4-6 ms), the road calls 9-12 ms; the view statement
in the same session 0.6-13 ms. The rows are the view's (parity cases for
every layer, road and point, and a mutant without the point branch's road
test turns them red).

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
| api_state_situations | measured 2221 ms p50, 2883 ms max | 904 ms p50 (10 codes) with the Land looked up only near the Land; the stored Land (database 0338) is not on prod yet, so its time is not measured | 5 / 5 | the Land is the stored land_code (an Autobahn row written before it was stored: the same rule, looked up); a Land's read selects only its own situations, the traffic messages through road_events_open_land; de reads all | road pages |
| api_road_messages | measured 42 ms p50, 88 ms max | 46 ms p50, 82 ms max | 5 / 5 | on a par | road pages |
| api_area_messages | measured 55 ms p50, 98 ms max (custom plans only) | 45 ms p50, 77 ms max | 5 / 5 | no Land lookup | road pages |
| api_state_messages | measured 1872 ms p50, 2545 ms max | 466 ms p50 (Bayern 950 ms) before the stored Land; with it not measured yet | 5 / 5 | the same | road pages |
| api_state_placed | measured 1303 ms p50, 1441 ms max (custom plans only) | 270 ms p50, 898 ms max before the stored Land; with it not measured yet | 5 / 5 | the same | road pages |
| api_situation | measured 18 ms p50, 52 ms max | 11 ms p50, 26 ms max | 5 / 5 | `road_events_contract_event_id` for a traffic message; no Land lookup | road pages |
| api_situations | none: replaces up to ListMax (30) reads of api_situation, one per listed operator row of the around block, with one | not measured on prod yet; locally the generic plan takes `road_events_contract_event_id` for thirty ids among ten thousand messages (TestTheSituationsByIDTakeTheEventIDIndex) | parity: settles | `road_events_contract_event_id` for the traffic messages, as api_situation; no Land lookup | motorway around block |
| api_junction_lands | none: new; with api_motorway_meets over every motorway, one background read of the related motorways, kept with the road shapes (db.road_snapshot_ttl), never on the request path while the snapshot is on | not measured on prod yet; the points by their location code, each one's Land by `contract_junction_land` | parity: settles | the related motorways' junctions there, a few hundred points nationally | motorway pages, the around block |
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
| api_translation_read | to be measured on prod | to be measured on prod | to be measured on prod | the cached sentences of one answer | the cache's primary key (lang, model, key), one probe per sentence asked; read only when a translation fill runs |
| api_street_near_each | to be measured on prod | to be measured on prod | to be measured on prod | at most translation.street_reads (12) points | one nearest-first probe of osm_addresses_geom_gist per point within translation.street_near_m (150 m); read only when a translation is asked and a message along a motorway names no road and no place |
| api_area_situations | to be measured on prod | to be measured on prod | to be measured on prod | the situations near a point | each traffic message's own words added as trailing columns read only by the situation list (its description comment, its place words, its stretch ends, the centre of its location: three JSON path reads of its stored payload per listed message); the lamp's summary reads none of them |
| api_road_situations | to be measured on prod | to be measured on prod | to be measured on prod | the situations of one road | each traffic message's own words added as trailing columns read only by the situation list (its description comment, its place words, its stretch ends, the centre of its location: three JSON path reads of its stored payload per listed message); the lamp's summary reads none of them |
| api_road_situations_stretch | to be measured on prod | to be measured on prod | to be measured on prod | the situations of one stretch | each traffic message's own words added as trailing columns read only by the situation list (its description comment, its place words, its stretch ends, the centre of its location: three JSON path reads of its stored payload per listed message); the lamp's summary reads none of them |
| api_state_situations | to be measured on prod | to be measured on prod | to be measured on prod | the situations of one Land | each traffic message's own words added as trailing columns read only by the situation list (its description comment, its place words, its stretch ends, the centre of its location: three JSON path reads of its stored payload per listed message); the lamp's summary reads none of them |
| api_situation | to be measured on prod | to be measured on prod | to be measured on prod | one situation | each traffic message's own words added as trailing columns read only by the situation list (its description comment, its place words, its stretch ends, the centre of its location: three JSON path reads of its stored payload per listed message); the lamp's summary reads none of them |
| api_situations | to be measured on prod | to be measured on prod | to be measured on prod | up to ListMax (30) situations by id | each traffic message's own words added as trailing columns read only by the situation list (its description comment, its place words, its stretch ends, the centre of its location: three JSON path reads of its stored payload per listed message); the lamp's summary reads none of them |
