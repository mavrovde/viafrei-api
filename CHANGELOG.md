# Changelog

All notable changes to this project are documented in this file. The format
follows [Keep a Changelog](https://keepachangelog.com/en/1.1.0/) and the
project uses [Semantic Versioning](https://semver.org/spec/v2.0.0.html): a
breaking change raises the major, a `feat` the minor and a `fix` the patch
(before 1.0.0 a breaking change raised the minor).

Entries above `0.1.0` are written by release-please from the Conventional
Commit messages merged into `main`; do not edit a released section by hand.
See [docs/RELEASING.md](docs/RELEASING.md).

## [2.12.2](https://github.com/mavrovde/viafrei-api/compare/v2.18.1...v2.12.2) (2026-12-21)


### ⚠ BREAKING CHANGES

* GET /v1/stations/{stationId}/page answers 404 not-found for an id that names no station, where it answered 200 with data null.
* data.warnings[].level in GET /v1/watch and GET /v1/weather-risk may now be 0, a DWD advance notice (Vorabinformation Unwetter); a client must accept levels 0 to 4.
* release candidates and builds of main publish no image; verify release images with the narrowed identity regexp in docs/container.md.

### Added

* 0.5.0 parity, the API-only units of the MCP gap ([#177](https://github.com/mavrovde/viafrei-api/issues/177)) ([6185d31](https://github.com/mavrovde/viafrei-api/commit/6185d3124488da82790c4c1f9cfd979ce6466c4d))
* **auth:** API keys and the licence gate ([#7](https://github.com/mavrovde/viafrei-api/issues/7)) ([#60](https://github.com/mavrovde/viafrei-api/issues/60)) ([b328629](https://github.com/mavrovde/viafrei-api/commit/b328629b8d4fda066d923a8bf5d27cf73e9d22ab))
* **auth:** the site's own key and quota, and the site and ops scopes ([#343](https://github.com/mavrovde/viafrei-api/issues/343)) ([bd54e54](https://github.com/mavrovde/viafrei-api/commit/bd54e54fb39d6d6d06ecfeaa14e4837611dae987))
* **cache:** serve stored answers with served_stale while storage is down ([#79](https://github.com/mavrovde/viafrei-api/issues/79)) ([#89](https://github.com/mavrovde/viafrei-api/issues/89)) ([a68e955](https://github.com/mavrovde/viafrei-api/commit/a68e955e74e91185be1d2a750c63d9839879f442))
* **config:** eight tuning values become settings, each defaulting to today's value ([#467](https://github.com/mavrovde/viafrei-api/issues/467)) ([dd74f6a](https://github.com/mavrovde/viafrei-api/commit/dd74f6add05a17861a39364c84c46ce8d723e730))
* **console:** owner console for keys with passkey sign-in on a loopback admin listener ([#74](https://github.com/mavrovde/viafrei-api/issues/74)) ([06b84d8](https://github.com/mavrovde/viafrei-api/commit/06b84d8e6aa79b942eecb1b4a4bfa4936f1bdc25)), closes [#61](https://github.com/mavrovde/viafrei-api/issues/61)
* **container:** distroless multi-arch image and local compose stack ([#25](https://github.com/mavrovde/viafrei-api/issues/25)) ([74ad828](https://github.com/mavrovde/viafrei-api/commit/74ad8285d29397dc5b5c1b0aa2b00b966808ff6a))
* contract 0.3, serve everything the site and the MCP server ask for ([#137](https://github.com/mavrovde/viafrei-api/issues/137)) ([e628721](https://github.com/mavrovde/viafrei-api/commit/e6287212b7f347a3c8e78d9a55ba428abf88bf89))
* **contract:** the OpenAPI conformance harness, in both directions, and the comparison with the last released document (TEST-003, TEST-004, TST-015) ([#44](https://github.com/mavrovde/viafrei-api/issues/44)) ([a3b6ba0](https://github.com/mavrovde/viafrei-api/commit/a3b6ba0986cf48b7cc1520c67d0948379bbf37fe)), closes [#15](https://github.com/mavrovde/viafrei-api/issues/15)
* **endpoints:** charging and parking near a position, and a composed place overview ([#64](https://github.com/mavrovde/viafrei-api/issues/64)) ([4d18138](https://github.com/mavrovde/viafrei-api/commit/4d1813840bbbe05c482cc1c5baa817032c85df0c)), closes [#10](https://github.com/mavrovde/viafrei-api/issues/10)
* **fixtures:** recorded checksums verified on every machine, and the generator held to its own inputs (TST-014) ([#43](https://github.com/mavrovde/viafrei-api/issues/43)) ([f1e0831](https://github.com/mavrovde/viafrei-api/commit/f1e0831d1de66adb2df19bfd59951a1d883ed02d)), closes [#13](https://github.com/mavrovde/viafrei-api/issues/13)
* **fixtures:** seeded synthetic fixture generator ([#24](https://github.com/mavrovde/viafrei-api/issues/24)) ([f220f2d](https://github.com/mavrovde/viafrei-api/commit/f220f2d7ed51761ec02a63903c396e704b6660ca))
* **fuel:** national figure over its own window (fuel.national_window, default 6 h) ([#493](https://github.com/mavrovde/viafrei-api/issues/493)) ([4db454a](https://github.com/mavrovde/viafrei-api/commit/4db454aede16faab831ad49bdf1d46f6f384ec0e)), closes [#129](https://github.com/mavrovde/viafrei-api/issues/129)
* **fuel:** the site's national fuel board, GET /v1/fuel/board ([#414](https://github.com/mavrovde/viafrei-api/issues/414)) ([5004b06](https://github.com/mavrovde/viafrei-api/commit/5004b060d22c0c03b528c6a12879426e7df3f84b))
* **limits:** rate limits, quotas, priority tiers, load shedding and usage meter ([#65](https://github.com/mavrovde/viafrei-api/issues/65)) ([fa1f49f](https://github.com/mavrovde/viafrei-api/commit/fa1f49f0049c53765d0bdbf91ecce2bf88ef55c7))
* **load:** each run writes its figures; the nightly run on main is compared with the previous one (TST-021) ([#86](https://github.com/mavrovde/viafrei-api/issues/86)) ([ffb3c0a](https://github.com/mavrovde/viafrei-api/commit/ffb3c0a05a48ef28b7326cbfc6a04294be725c3f))
* **map:** motorway lines and states by hour, rail stations and weather districts for the live map ([#110](https://github.com/mavrovde/viafrei-api/issues/110), [#336](https://github.com/mavrovde/viafrei-api/issues/336)) ([#405](https://github.com/mavrovde/viafrei-api/issues/405)) ([72605aa](https://github.com/mavrovde/viafrei-api/commit/72605aa4b46b1ffb6cd22e8b1f7ab6a7b3b919b7))
* **perf:** latency budgets, conditional requests, a result cache and plan checks ([#77](https://github.com/mavrovde/viafrei-api/issues/77)) ([9c572bd](https://github.com/mavrovde/viafrei-api/commit/9c572bd182494d24b8103c412c343721443838ce))
* **places:** a city district answers as a locality of its municipality, with partOf, its Kreis and population; its kind changes from municipality to locality, so a kind=municipality filter no longer returns city districts ([#307](https://github.com/mavrovde/viafrei-api/issues/307)) ([e7a8d93](https://github.com/mavrovde/viafrei-api/commit/e7a8d93f6958fa73a25890369cc471d887ab5e82))
* **places:** a city district's GeoNames id (PlaceItem.geonameId), so search can link the district's home page ([#363](https://github.com/mavrovde/viafrei-api/issues/363)) ([#381](https://github.com/mavrovde/viafrei-api/issues/381)) ([b5a0c3d](https://github.com/mavrovde/viafrei-api/commit/b5a0c3d8c32a8f0bb94cfbb81f50986a596be761))
* **places:** a postcode read, one whole postcode at most one row ([#364](https://github.com/mavrovde/viafrei-api/issues/364)) ([#384](https://github.com/mavrovde/viafrei-api/issues/384)) ([846f10c](https://github.com/mavrovde/viafrei-api/commit/846f10cc7237ab7122fde69dcf069611fafe5c9d))
* **places:** read one city district by its GeoNames id ([#385](https://github.com/mavrovde/viafrei-api/issues/385)) ([#386](https://github.com/mavrovde/viafrei-api/issues/386)) ([d317ea6](https://github.com/mavrovde/viafrei-api/commit/d317ea6a9ffe0f68874b41a4d177794dc4183d5f))
* **places:** the place cards in one read, GET /v1/place-cards ([#416](https://github.com/mavrovde/viafrei-api/issues/416)) ([a48a3b9](https://github.com/mavrovde/viafrei-api/commit/a48a3b9bdfa8ffeb8153c64be5d3ea9ea5806b1b))
* Release B, the site's remaining fields ([#441](https://github.com/mavrovde/viafrei-api/issues/441)) ([c2144aa](https://github.com/mavrovde/viafrei-api/commit/c2144aa1d35dfc5a85f4ea9f91257610489abdb8))
* **release:** version sync with the ViaFrei platform, /v1/meta reports the platform version ([#6](https://github.com/mavrovde/viafrei-api/issues/6)) ([#58](https://github.com/mavrovde/viafrei-api/issues/58)) ([15101fd](https://github.com/mavrovde/viafrei-api/commit/15101fddad33bbc3208fed9aa3ee3bb08661308c))
* **roads:** road conditions on a motorway, near a position and by id ([#71](https://github.com/mavrovde/viafrei-api/issues/71)) ([e99fbad](https://github.com/mavrovde/viafrei-api/commit/e99fbadeb10b2bdddfda1b9591825172b7620da1))
* service skeleton and configuration layer ([#23](https://github.com/mavrovde/viafrei-api/issues/23)) ([609bbd1](https://github.com/mavrovde/viafrei-api/commit/609bbd134c2b31acc6a236f444f2e2a22e6e1368))
* sharing in the place-cards stops card, faster sharing reads, exact stop alerts ([#449](https://github.com/mavrovde/viafrei-api/issues/449)) ([06a60a9](https://github.com/mavrovde/viafrei-api/commit/06a60a98de2a1fb7d12d30c6ce896c47baa2f478))
* site reads, release 2 (parking twins and bays, road lorry block, stop-board facilities, nearby motorways) ([#413](https://github.com/mavrovde/viafrei-api/issues/413)) ([d25536f](https://github.com/mavrovde/viafrei-api/commit/d25536f977c14796820217f19b09e63c38673326))
* **site:** motorway crossings and road weather, Land facts, place and catalogue reads for the site (groups 3 and 4) ([#352](https://github.com/mavrovde/viafrei-api/issues/352)) ([5279a6a](https://github.com/mavrovde/viafrei-api/commit/5279a6a254514da0cfbaa943ef44282fed3e64fe))
* **site:** roads, places and stations for the site (groups 1 and 2) ([#351](https://github.com/mavrovde/viafrei-api/issues/351)) ([a91f414](https://github.com/mavrovde/viafrei-api/commit/a91f41484b78167f6af0fc4a48dda641191e54b0))
* **site:** speed cameras, car parks and charging along a motorway ([#354](https://github.com/mavrovde/viafrei-api/issues/354)) ([384b283](https://github.com/mavrovde/viafrei-api/commit/384b283915dfbdbeac573652e099cfcb4b2febca))
* **states:** a Land's own affected stations and its works starting in a window ([#375](https://github.com/mavrovde/viafrei-api/issues/375)) ([ebec4c8](https://github.com/mavrovde/viafrei-api/commit/ebec4c88bc5c61ea7e356f8ebb36e5e700fa2e94))
* **states:** the Land page's map extent and its hour-by-hour jam strip ([#367](https://github.com/mavrovde/viafrei-api/issues/367), [#368](https://github.com/mavrovde/viafrei-api/issues/368)) ([#372](https://github.com/mavrovde/viafrei-api/issues/372)) ([51877f7](https://github.com/mavrovde/viafrei-api/commit/51877f7f8169a5c42131fa7e0ac81303167fe9df))
* **store:** a circuit breaker in front of storage (NFR-RES-002) ([#84](https://github.com/mavrovde/viafrei-api/issues/84)) ([86abfa9](https://github.com/mavrovde/viafrei-api/commit/86abfa92958f5569d0ebb85ea8503ed1997ae176))
* **store:** an area's punctuality is read from the platform's minute snapshot ([#507](https://github.com/mavrovde/viafrei-api/issues/507)) ([#512](https://github.com/mavrovde/viafrei-api/issues/512)) ([5fdb51e](https://github.com/mavrovde/viafrei-api/commit/5fdb51e51d199c243a22150902c1edaad959013c))
* **store:** base-table SQL with named, plan-stable statements; no contract views ([#203](https://github.com/mavrovde/viafrei-api/issues/203)) ([2105ef4](https://github.com/mavrovde/viafrei-api/commit/2105ef44f4b575cdba55bc426883c9fc2597c43c))
* **store:** share the storage concurrency budget with the other readers of the store ([#69](https://github.com/mavrovde/viafrei-api/issues/69)) ([a5fc447](https://github.com/mavrovde/viafrei-api/commit/a5fc447803daee57a78f0c68cd88ba6a3fa68a6a)), closes [#8](https://github.com/mavrovde/viafrei-api/issues/8)
* **test:** requirement-ID test report and draft completion report ([#28](https://github.com/mavrovde/viafrei-api/issues/28)) ([be43174](https://github.com/mavrovde/viafrei-api/commit/be43174d778b90a115b81cd1b7a5e0e82eeba02f))
* the MCP change list - every answer today's MCP server gives, from the API alone ([#247](https://github.com/mavrovde/viafrei-api/issues/247)) ([63d098b](https://github.com/mavrovde/viafrei-api/commit/63d098be7780fb1fcf1f124b5c1e95cda533991c))
* the MCP line's answers: fixed clock, filled credits, weather advance notices, road counts, charging circle and a service key's admission share ([#166](https://github.com/mavrovde/viafrei-api/issues/166)) ([9ab56d6](https://github.com/mavrovde/viafrei-api/commit/9ab56d69dce6ddb772826fe10feb3c4c5c647c03))
* the site reads only the API, at parity with the digest, on prod-measured plans ([#436](https://github.com/mavrovde/viafrei-api/issues/436)) ([c32f22c](https://github.com/mavrovde/viafrei-api/commit/c32f22ccd591514c34c8a896747d93e43dcc4786))
* the site's fields and parameters, batch 1, and fuel for the site key ([#348](https://github.com/mavrovde/viafrei-api/issues/348)) ([f72304d](https://github.com/mavrovde/viafrei-api/commit/f72304d996ec1b4ae4e809e7ff4ba53bd289f074))
* the station OSM ODbL notice, the fuel board's national summary and the stop register's credit ([#424](https://github.com/mavrovde/viafrei-api/issues/424)) ([4441132](https://github.com/mavrovde/viafrei-api/commit/4441132bffdeeeb170e5428bf5a0fd89f8b8fcf5))
* the website's motorway, exit and zone reads — along parts, exit ways, zone words on viafrei-database 0.12.0 ([#408](https://github.com/mavrovde/viafrei-api/issues/408)) ([713f416](https://github.com/mavrovde/viafrei-api/commit/713f416dd73b60f5be63b01d896e4abf5f5122bd))
* translated answers take safety terms from a reviewed glossary ([#105](https://github.com/mavrovde/viafrei-api/issues/105)) ([08c6db4](https://github.com/mavrovde/viafrei-api/commit/08c6db47d27ad315fed42beeb5451c857460aa22))
* **translation:** drain on shutdown, fill stats, local placeholder fills, glossary terms for raw codes ([#105](https://github.com/mavrovde/viafrei-api/issues/105)) ([#498](https://github.com/mavrovde/viafrei-api/issues/498)) ([e0486f7](https://github.com/mavrovde/viafrei-api/commit/e0486f7bda4cc0b88db69ac3b5de359cae47ab68))
* **weather,rules:** weather warnings at a position and the driving rules on a topic ([#76](https://github.com/mavrovde/viafrei-api/issues/76)) ([23b3f24](https://github.com/mavrovde/viafrei-api/commit/23b3f24c8f08b86b8c073a16faab8c9d1c222dde))
* **weather:** read DWD warnings from the platform's warnings domain; pin viafrei-database 0.24.0 ([#510](https://github.com/mavrovde/viafrei-api/issues/510)) ([bab3ea2](https://github.com/mavrovde/viafrei-api/commit/bab3ea28c2b20f1b17ec10bbcfa752c73f174c3d))


### Fixed

* a fresh ask joins the newest tied settle by numeric id; the refresh and opaque tests wait on events under load ([#322](https://github.com/mavrovde/viafrei-api/issues/322)) ([de70ac0](https://github.com/mavrovde/viafrei-api/commit/de70ac05afff9938d49f097ad14c4928215a52a3))
* a shared collator no longer panics concurrent boards; a read's panic no longer ends the process ([#429](https://github.com/mavrovde/viafrei-api/issues/429)) ([5da118b](https://github.com/mavrovde/viafrei-api/commit/5da118b4a3c0d5417f0cb67ee844d1804e635262))
* **accessstore:** an ask is registered before it starts the settle listener ([#172](https://github.com/mavrovde/viafrei-api/issues/172)) ([7e44453](https://github.com/mavrovde/viafrei-api/commit/7e44453e53b7ebf2f32b0bc0e5b9ee514b83f442))
* **admission:** a later read of an admitted request waits before new requests, bounded per tier (NFR-CAP-003) ([#486](https://github.com/mavrovde/viafrei-api/issues/486)) ([ffcab3f](https://github.com/mavrovde/viafrei-api/commit/ffcab3fbaf456b7f9ee4145a9a4077adeb0ea1a7))
* **admission:** only answered reads count toward the wait estimate; the load runner's lock lasts its scenario ([#219](https://github.com/mavrovde/viafrei-api/issues/219)) ([daa6b4c](https://github.com/mavrovde/viafrei-api/commit/daa6b4c6722554669700be00930b8b4651167d56))
* boards, motorway parking and affected stations inside the deadline; station page 404 and pages for stops outside the register ([#271](https://github.com/mavrovde/viafrei-api/issues/271)) ([030b546](https://github.com/mavrovde/viafrei-api/commit/030b5468b674744c6b9a9781ca5f1503b6990716))
* **cards:** a place card that does not answer is logged with its operation, status and problem ([#514](https://github.com/mavrovde/viafrei-api/issues/514)) ([ae3ca57](https://github.com/mavrovde/viafrei-api/commit/ae3ca574866c280b3cfa3f59c5de800d8b52a98d))
* **catalogue:** the exit list follows the site's rule: a two-hour window, in force, filed by title, placed as the site places it ([#357](https://github.com/mavrovde/viafrei-api/issues/357)) ([#389](https://github.com/mavrovde/viafrei-api/issues/389)) ([187c11c](https://github.com/mavrovde/viafrei-api/commit/187c11c03fc0c91ff07d5cddbf929cb183fa581b))
* **catalogue:** the motorway list is the platform's whole register; a road only the location-code list holds is credited to that list ([#358](https://github.com/mavrovde/viafrei-api/issues/358)) ([6dd179c](https://github.com/mavrovde/viafrei-api/commit/6dd179c86e9c3891e295e9afc73f9616b0e04be9))
* **charging:** a reserved charge point is answered occupied, as the MCP capability answers it ([#18](https://github.com/mavrovde/viafrei-api/issues/18)) ([#87](https://github.com/mavrovde/viafrei-api/issues/87)) ([3b4ad4a](https://github.com/mavrovde/viafrei-api/commit/3b4ad4a978917de9c8109ecc172011c42e4c31eb))
* **charging:** a stale or unknown report is no availability, min_kw limits the listed points, and parity is compared at platform 2.6.8 ([#68](https://github.com/mavrovde/viafrei-api/issues/68)) ([a518283](https://github.com/mavrovde/viafrei-api/commit/a518283bb73983102df2757d5702ba5a34080734)), closes [#10](https://github.com/mavrovde/viafrei-api/issues/10)
* confirmed-unchanged data reads as current; weather warnings carry the issuer's text ([#222](https://github.com/mavrovde/viafrei-api/issues/222) items 5, 2 part) ([#224](https://github.com/mavrovde/viafrei-api/issues/224)) ([2bb8198](https://github.com/mavrovde/viafrei-api/commit/2bb8198461dadc12534775734c020fac0f02b129))
* **deps:** build with Go 1.27.4, which fixes GO-2026-6859 in net/http ([#72](https://github.com/mavrovde/viafrei-api/issues/72)) ([81f49bc](https://github.com/mavrovde/viafrei-api/commit/81f49bc1837fb1bdfa30d9dcd1e8d891a6bf6637))
* **deps:** read and write viafrei-database 0.5.1 (schema head 339), beside the live refresher 0.1.1 ([#205](https://github.com/mavrovde/viafrei-api/issues/205)) ([465cfcc](https://github.com/mavrovde/viafrei-api/commit/465cfcc3534c901cbbf4ffdb9fad65b9132fc335))
* **docs:** the contrast reads restyle the page once per run, not once per element ([#182](https://github.com/mavrovde/viafrei-api/issues/182)) ([8f90860](https://github.com/mavrovde/viafrei-api/commit/8f90860e64aac4d2bdbed7177e44455280c46e28))
* **docs:** the portal loads nothing from a third party (no Google fonts, Redoc served from the site) ([#83](https://github.com/mavrovde/viafrei-api/issues/83)) ([3b12b8c](https://github.com/mavrovde/viafrei-api/commit/3b12b8cc9226a4edc13926818c9517b6a60eecaa))
* **docs:** the portal passes the 1.0.0 manual accessibility pass, held by a runner on every page ([#184](https://github.com/mavrovde/viafrei-api/issues/184)) ([517f14e](https://github.com/mavrovde/viafrei-api/commit/517f14ea57beb5c991640010cc86f27acb96d379))
* **energy:** the nearest charging sites kept at the limit are the site's, by the sphere distance, then family and origin key ([#161](https://github.com/mavrovde/viafrei-api/issues/161)) ([fe2b53d](https://github.com/mavrovde/viafrei-api/commit/fe2b53d3f88b0fc771362fb427dd7d4121ad2656))
* freshness reads keep their plans on their own status connection ([#339](https://github.com/mavrovde/viafrei-api/issues/339)) ([08c6db4](https://github.com/mavrovde/viafrei-api/commit/08c6db47d27ad315fed42beeb5451c857460aa22))
* Germany now, the whole country's road conditions and a motorway page's heavy reads are kept off the request path; a jam with no second line no longer fails the timeline ([#426](https://github.com/mavrovde/viafrei-api/issues/426)) ([3549160](https://github.com/mavrovde/viafrei-api/commit/35491608c5a5a3613433957e3f6e5d6025092630))
* **httpapi:** an answer to accepted terms is no-store and noindex, never cached ([#111](https://github.com/mavrovde/viafrei-api/issues/111)) ([#497](https://github.com/mavrovde/viafrei-api/issues/497)) ([4e6e460](https://github.com/mavrovde/viafrei-api/commit/4e6e460bfea3ef3bcd7301de2744fb4a94ed3373))
* **inventory:** the site inventory is exported again from viafrei-web 0.11.0 ([#427](https://github.com/mavrovde/viafrei-api/issues/427)) ([cd5aa8e](https://github.com/mavrovde/viafrei-api/commit/cd5aa8ed1605426726c0b9f96fea888690c3ab51))
* **inventory:** the site inventory is exported again from viafrei-web 0.11.10 ([#439](https://github.com/mavrovde/viafrei-api/issues/439)) ([b05b4bd](https://github.com/mavrovde/viafrei-api/commit/b05b4bd567f637c79f9be59d4b6e7b3ebf81f086))
* **load:** the load stack makes the coming week's partitions, as pgtest does, so a fresh connection's plans no longer shed requests after a repair ([#251](https://github.com/mavrovde/viafrei-api/issues/251)) ([3ac8756](https://github.com/mavrovde/viafrei-api/commit/3ac87561cc4b0d01120996d96d488ff89f8212a2))
* **location:** name the nearest Gemeinde within 50 km, as the site does, read nearest-first ([#391](https://github.com/mavrovde/viafrei-api/issues/391)) ([#398](https://github.com/mavrovde/viafrei-api/issues/398)) ([0d9c899](https://github.com/mavrovde/viafrei-api/commit/0d9c89944f35d44b257d1a77e919791e4ae1383e))
* mcp line release, the API side ([#314](https://github.com/mavrovde/viafrei-api/issues/314)) ([6617171](https://github.com/mavrovde/viafrei-api/commit/661717155edf582451194564453342a5d9fbd0e5))
* **meta:** asOf over what charging, places and stations read live; Leipzig trams tested now and tomorrow ([#316](https://github.com/mavrovde/viafrei-api/issues/316)) ([c8d9303](https://github.com/mavrovde/viafrei-api/commit/c8d93033c32f9057055c17ae82b37d1430e43ff4))
* motorway conditions read the register twice, not three times; road-wide figures and a parking scope; pharmacy and cash_machine needs ([#320](https://github.com/mavrovde/viafrei-api/issues/320)) ([280eab2](https://github.com/mavrovde/viafrei-api/commit/280eab2ee8823305a26359cb24ab002741792802))
* **mutation:** hung roads mutants end at 10 s and the full run is 24 shards ([#411](https://github.com/mavrovde/viafrei-api/issues/411)) ([7d08bdb](https://github.com/mavrovde/viafrei-api/commit/7d08bdbd0c742e293392f69fcc73b0502605fc77))
* **mutation:** the full run is cut into cost-balanced units over 20 shards, so the place resolver fits the 15-minute job cap ([#254](https://github.com/mavrovde/viafrei-api/issues/254)) ([940726d](https://github.com/mavrovde/viafrei-api/commit/940726da977b1e8e421f4d547f3e5a83bafbb7d2))
* **mutation:** vg250's tests end a looping mutant at 10 s, with roads' watchdog shared ([#437](https://github.com/mavrovde/viafrei-api/issues/437)) ([fb6b679](https://github.com/mavrovde/viafrei-api/commit/fb6b679a68a9318a2514275cc59b3718c6a019d9))
* national aggregates - gated parking out, lorry parks of every family, motorway copies folded by site key, confirmations in the ETag ([#452](https://github.com/mavrovde/viafrei-api/issues/452)) ([b0e3216](https://github.com/mavrovde/viafrei-api/commit/b0e3216cfe25c26705c9cd2a461fcf1e5b326bde))
* national, motorway and location reads inside the deadline; meta.language, English warning events, OSM freshness, river station names ([#275](https://github.com/mavrovde/viafrei-api/issues/275)) ([567ea45](https://github.com/mavrovde/viafrei-api/commit/567ea45c6a3b898bcc90186f3dd45add324a58f0))
* **openapi:** the document is marshalled once, and repeated headers are defined once (TST-012) ([#175](https://github.com/mavrovde/viafrei-api/issues/175)) ([08747c9](https://github.com/mavrovde/viafrei-api/commit/08747c9b21b8a0f5cd1851c7052b107dd48bb5b6))
* **params:** NaN and the infinities are refused wherever a float is parsed, with a 400 naming the parameter ([#158](https://github.com/mavrovde/viafrei-api/issues/158)) ([15f0cf8](https://github.com/mavrovde/viafrei-api/commit/15f0cf8c3bcdc665b3563a46c3db714e60ccdaf3))
* **parking:** attach SID reports to the national sites they name, behind the SID terms ([#480](https://github.com/mavrovde/viafrei-api/issues/480)) ([9224821](https://github.com/mavrovde/viafrei-api/commit/9224821e80c0c3babb4cc6f06c131555fc900346))
* **places:** SectorWedges counts its arc steps with a range, so the release mutation run cannot loop without end ([#145](https://github.com/mavrovde/viafrei-api/issues/145)) ([316c594](https://github.com/mavrovde/viafrei-api/commit/316c59469660286d53b5f15cb8368d4a75b86bad))
* **pois:** around a position the POI search lists the nearest first; without one it keeps the name order ([#309](https://github.com/mavrovde/viafrei-api/issues/309)) ([e7a8d93](https://github.com/mavrovde/viafrei-api/commit/e7a8d93f6958fa73a25890369cc471d887ab5e82))
* **refresh:** a position is resolved before the subject is checked against the live registry ([#326](https://github.com/mavrovde/viafrei-api/issues/326)) ([b6b0e42](https://github.com/mavrovde/viafrei-api/commit/b6b0e42eb9e0abd98ea61eae645723c1b00f978f))
* release 2.0.4 - station and place search order, nearby OSM fuel, motorway list read once, HEAD/Allow/empty values, service operations and keyed limits ([#288](https://github.com/mavrovde/viafrei-api/issues/288)) ([e896981](https://github.com/mavrovde/viafrei-api/commit/e89698146bba8e6f32bc4709c78c60ea99c06b5e))
* release 2.0.5 - place resolve candidate read by index, motorway plan texts decompress each payload once ([#292](https://github.com/mavrovde/viafrei-api/issues/292)) ([8b55983](https://github.com/mavrovde/viafrei-api/commit/8b55983ceb9f3d10c1132c021a1b7a2f3406ccbb))
* **release:** a reversible SNYK_DISABLED switch lets release-please's own release run publish while Snyk cannot run ([#435](https://github.com/mavrovde/viafrei-api/issues/435)) ([c52f4f8](https://github.com/mavrovde/viafrei-api/commit/c52f4f8ccb96dcc545cb1c1077a0654c2cd1e378))
* **release:** approve the release pull request's own CI and Security runs instead of dispatching new ones ([#5](https://github.com/mavrovde/viafrei-api/issues/5)) ([#51](https://github.com/mavrovde/viafrei-api/issues/51)) ([6490a62](https://github.com/mavrovde/viafrei-api/commit/6490a62814994023a0e92fc28f2b8249a5692dde))
* **release:** check the repository out before the approval script runs ([#5](https://github.com/mavrovde/viafrei-api/issues/5)) ([#52](https://github.com/mavrovde/viafrei-api/issues/52)) ([3ff0af6](https://github.com/mavrovde/viafrei-api/commit/3ff0af62b30f20a3547b5242a4f1294b35db5b7b))
* **release:** create dist/ before the image is built, so the SBOM step can write its file ([#5](https://github.com/mavrovde/viafrei-api/issues/5)) ([#56](https://github.com/mavrovde/viafrei-api/issues/56)) ([b6ac2fa](https://github.com/mavrovde/viafrei-api/commit/b6ac2facbdd3ce9da390ad50d81086a5f39febcd))
* **release:** freeze the site inventory, as routes.tsv is ([#454](https://github.com/mavrovde/viafrei-api/issues/454)) ([b744d73](https://github.com/mavrovde/viafrei-api/commit/b744d731a8dbaebc0c84164eb7efb389c0337416))
* **release:** publish the draft and mark it latest in one call (GitHub refuses latest on a draft) ([#189](https://github.com/mavrovde/viafrei-api/issues/189)) ([f4746cf](https://github.com/mavrovde/viafrei-api/commit/f4746cf21ee4fa7cefcf202e7180f601b23af44e))
* **release:** the API no longer reads the MCP server or the npm package viafrei ([#295](https://github.com/mavrovde/viafrei-api/issues/295)) ([33c0652](https://github.com/mavrovde/viafrei-api/commit/33c0652b4ae17add14c7a75371ecdeb6783ab273))
* **release:** the API pins no live refresher release; the two meet only in the database ([#258](https://github.com/mavrovde/viafrei-api/issues/258)) ([12dc896](https://github.com/mavrovde/viafrei-api/commit/12dc896bbaf80d0fa05ed8d2d140c882741b543e))
* **release:** the docs deploy finds exactly one site artifact, on a first run and on a re-run ([#393](https://github.com/mavrovde/viafrei-api/issues/393)) ([f076a56](https://github.com/mavrovde/viafrei-api/commit/f076a56b0d777a103a7b33864d10c78c6949f482))
* **release:** the inventory follows the MCP server's release, and routes.tsv is frozen ([#186](https://github.com/mavrovde/viafrei-api/issues/186)) ([13354a4](https://github.com/mavrovde/viafrei-api/commit/13354a409b6b56e99588e27cfdb249096db78e16))
* **release:** the inventory records the site's newest release, 0.11.11 ([#443](https://github.com/mavrovde/viafrei-api/issues/443)) ([217f0bd](https://github.com/mavrovde/viafrei-api/commit/217f0bd883ee2d8b6580f1f236e29cab367745fb))
* **release:** the notes say Breaking API changes only when oasdiff reports one; an empty or unreadable result fails ([#310](https://github.com/mavrovde/viafrei-api/issues/310)) ([e7a8d93](https://github.com/mavrovde/viafrei-api/commit/e7a8d93f6958fa73a25890369cc471d887ab5e82))
* **release:** the site inventory is exported from viafrei-web 0.3.3, so the release run's inventory age passes ([#361](https://github.com/mavrovde/viafrei-api/issues/361)) ([91e6346](https://github.com/mavrovde/viafrei-api/commit/91e63463c07401ca9ed6277e2e9d9e1462a70f7e))
* **release:** the site inventory is exported from viafrei-web 0.3.4, so the release run's inventory age passes ([#377](https://github.com/mavrovde/viafrei-api/issues/377)) ([c1642f5](https://github.com/mavrovde/viafrei-api/commit/c1642f5835452accd675ba0d2e75105d4c22446f))
* **release:** the site inventory is exported from viafrei-web 0.3.5, so the release run's inventory age passes ([#387](https://github.com/mavrovde/viafrei-api/issues/387)) ([ec419ce](https://github.com/mavrovde/viafrei-api/commit/ec419ce0ee09eb9c2d15ecbf2fedcdf359a6cd83))
* **release:** the site inventory is exported from viafrei-web 0.4.0, so the release run's inventory age passes ([#399](https://github.com/mavrovde/viafrei-api/issues/399)) ([37ddf3c](https://github.com/mavrovde/viafrei-api/commit/37ddf3ce670a05326c08814b17be3e70048684bd))
* **release:** the site inventory is exported from viafrei-web 0.8.1 and its tiles are served ([#410](https://github.com/mavrovde/viafrei-api/issues/410)) ([adcd075](https://github.com/mavrovde/viafrei-api/commit/adcd0758538043dac69a6168d1aabe8fa17c3bd9))
* **review:** independent review findings on [#64](https://github.com/mavrovde/viafrei-api/issues/64) and [#66](https://github.com/mavrovde/viafrei-api/issues/66) ([#67](https://github.com/mavrovde/viafrei-api/issues/67)) ([627689c](https://github.com/mavrovde/viafrei-api/commit/627689c6c101502cc961f0e548403d62a8ca3140)), closes [#10](https://github.com/mavrovde/viafrei-api/issues/10) [#18](https://github.com/mavrovde/viafrei-api/issues/18)
* road situation ids, register stations in the place search, release pipeline in four jobs ([#286](https://github.com/mavrovde/viafrei-api/issues/286)) ([262ab83](https://github.com/mavrovde/viafrei-api/commit/262ab835027f0dd2af2b3e8e2ce356712f3d9a60))
* **roads:** a Land's window ahead reads the motorway planning families and lists their plans as works ([#382](https://github.com/mavrovde/viafrei-api/issues/382)) ([#383](https://github.com/mavrovde/viafrei-api/issues/383)) ([ecee25e](https://github.com/mavrovde/viafrei-api/commit/ecee25e5b556d2656333f31d71ad8c98e7edb5d8))
* **roads:** a window ahead reads the planned works of the road's class, and a place reads its city roadworks ([#324](https://github.com/mavrovde/viafrei-api/issues/324)) ([4c13e6d](https://github.com/mavrovde/viafrei-api/commit/4c13e6d4748ab24610ccd70f957a2a51b5fea831))
* **roads:** the chain walk's loop condition holds no logical operator, so no mutant of it can hang the release ([#355](https://github.com/mavrovde/viafrei-api/issues/355)) ([73d70d7](https://github.com/mavrovde/viafrei-api/commit/73d70d7e5bc1c7a93b36acac47204c8cfd061741))
* **roads:** the lamp counts an Autobahn closure only while it is in force; a ramp-only closure gives amber ([#304](https://github.com/mavrovde/viafrei-api/issues/304)) ([e7a8d93](https://github.com/mavrovde/viafrei-api/commit/e7a8d93f6958fa73a25890369cc471d887ab5e82))
* **serve:** bind both listeners before serving, so /healthz never answers while the public address refuses ([#220](https://github.com/mavrovde/viafrei-api/issues/220)) ([748f0dc](https://github.com/mavrovde/viafrei-api/commit/748f0dcff67f35bf4ee2565932013da70f2203f2)), closes [#216](https://github.com/mavrovde/viafrei-api/issues/216)
* **states:** every Land or region key parameter takes the sixteen Länder, 01 to 16 ([#159](https://github.com/mavrovde/viafrei-api/issues/159)) ([6e3ab15](https://github.com/mavrovde/viafrei-api/commit/6e3ab15de5a0e3ef01113f990cdc1206e1e86fe7))
* **store:** one family without a licence link, domain or attribution no longer fails the provenance read ([#513](https://github.com/mavrovde/viafrei-api/issues/513)) ([f259de4](https://github.com/mavrovde/viafrei-api/commit/f259de4e020b8f43854459a951943dbfd1c86f0a))
* **store:** pooled connections live 12 hours, so the charging reads settle on their generic plans ([#323](https://github.com/mavrovde/viafrei-api/issues/323)) ([b80a837](https://github.com/mavrovde/viafrei-api/commit/b80a837ae07f0d7937076cb8131a1f9bc43abe8f))
* **store:** split the status connection plan test in two, each under the 2 s test bound ([#339](https://github.com/mavrovde/viafrei-api/issues/339)) ([#494](https://github.com/mavrovde/viafrei-api/issues/494)) ([3b395c0](https://github.com/mavrovde/viafrei-api/commit/3b395c0eb1780a3de2c44ba764ce93bfd6309242))
* **store:** station code lookup narrows the stop id over the (key, id) index ([#223](https://github.com/mavrovde/viafrei-api/issues/223)) ([7e3b10e](https://github.com/mavrovde/viafrei-api/commit/7e3b10e6b708b55ffe9422eab5024d5571470d92))
* **store:** the kept reads hold at most db.kept_max_entries and db.kept_max_bytes ([#475](https://github.com/mavrovde/viafrei-api/issues/475)) ([c5dd6db](https://github.com/mavrovde/viafrei-api/commit/c5dd6dba80a47e255e6d712590ed99a1f32501e3))
* **store:** the start lap waits for a kept read the keeper's step has in flight ([#365](https://github.com/mavrovde/viafrei-api/issues/365)) ([#373](https://github.com/mavrovde/viafrei-api/issues/373)) ([6568e72](https://github.com/mavrovde/viafrei-api/commit/6568e72d54b035709643c1889b2de53c96672704))
* the 1.1.1 production faults — departure boards under the published family, charging ids, freshness off the request path, staged search, Hbf ([#207](https://github.com/mavrovde/viafrei-api/issues/207)) ([39c7d0e](https://github.com/mavrovde/viafrei-api/commit/39c7d0e4cf3ad89f645cea56249d6816598a96dd))
* the 1.1.2 station, board and facility faults; every statement on its cached plan ([#214](https://github.com/mavrovde/viafrei-api/issues/214)) ([2d57436](https://github.com/mavrovde/viafrei-api/commit/2d574364a1f041de41df223d4f6767c129ba92ac))
* the 100-question round's API faults - watches, punctuality, boards, asOf, Land areas, webcams ([#302](https://github.com/mavrovde/viafrei-api/issues/302)) ([63f90de](https://github.com/mavrovde/viafrei-api/commit/63f90de801521809192052955cb78841561715a8))
* the release page starts with the version's CHANGELOG block ([08c6db4](https://github.com/mavrovde/viafrei-api/commit/08c6db47d27ad315fed42beeb5451c857460aa22))
* the stress scenario red after [#430](https://github.com/mavrovde/viafrei-api/issues/430) - provenance keeper, pooled encoders, kept licence gates ([#431](https://github.com/mavrovde/viafrei-api/issues/431)) ([155a7e5](https://github.com/mavrovde/viafrei-api/commit/155a7e5250034e20d7ae887327e2e997b111bf96))
* **translate:** ask a refused sentence again in the next placeholder form ([#105](https://github.com/mavrovde/viafrei-api/issues/105) E1) ([#505](https://github.com/mavrovde/viafrei-api/issues/505)) ([af2e96a](https://github.com/mavrovde/viafrei-api/commit/af2e96a6754cd0e4cc1c60fd88329dc39066a4e7))
* **translation:** a cancelled read is a client gone, not a deadline, and fills nothing ([#105](https://github.com/mavrovde/viafrei-api/issues/105)) ([#508](https://github.com/mavrovde/viafrei-api/issues/508)) ([77066d2](https://github.com/mavrovde/viafrei-api/commit/77066d2317fed52699f5e1cfedc2ad11b5ce698a))


### Changed

* **cache:** the freshness versions read and the static provenance probe every 2 s ([#339](https://github.com/mavrovde/viafrei-api/issues/339)) ([#481](https://github.com/mavrovde/viafrei-api/issues/481)) ([e098bbd](https://github.com/mavrovde/viafrei-api/commit/e098bbd52e247f157a280208db45e9406320e319))
* **catalogue:** the exit catalogue is answered from a kept read, warmed by the start lap ([#357](https://github.com/mavrovde/viafrei-api/issues/357)) ([#379](https://github.com/mavrovde/viafrei-api/issues/379)) ([415f1bd](https://github.com/mavrovde/viafrei-api/commit/415f1bd85d9ab51fa5cb719cdc36b606a079dd3e))
* **catalogue:** the exit list reads its facility licence sets once per read and each facility's point once ([#357](https://github.com/mavrovde/viafrei-api/issues/357)) ([#359](https://github.com/mavrovde/viafrei-api/issues/359)) ([242ff3a](https://github.com/mavrovde/viafrei-api/commit/242ff3a394c69f6543d5e22ccaff698dc7434ec2))
* every operation within its latency budget ([#141](https://github.com/mavrovde/viafrei-api/issues/141)), a cold road snapshot never blocks, TST-012 held ([#143](https://github.com/mavrovde/viafrei-api/issues/143)) ([b491eb6](https://github.com/mavrovde/viafrei-api/commit/b491eb6f28d84284e9b6e371236a8f640532d5b3))
* **features:** the station page reads its board, lifts and DB's board together ([#500](https://github.com/mavrovde/viafrei-api/issues/500)) ([11423ee](https://github.com/mavrovde/viafrei-api/commit/11423eec2b72dae4ca664b7fc527c2c3c28fe4c3))
* Germany now held and its reports joined per road; the News page's closures kept ([#469](https://github.com/mavrovde/viafrei-api/issues/469)) ([5e77b56](https://github.com/mavrovde/viafrei-api/commit/5e77b563c890bd2ad007369c0916497f7ada6a40))
* stop boards read only the window's real Berlin times of day ([#338](https://github.com/mavrovde/viafrei-api/issues/338)) ([08c6db4](https://github.com/mavrovde/viafrei-api/commit/08c6db47d27ad315fed42beeb5451c857460aa22))
* **store:** affected stations join each stop on its own id, so the stop and its modes are read by index ([#281](https://github.com/mavrovde/viafrei-api/issues/281)) ([dfbd940](https://github.com/mavrovde/viafrei-api/commit/dfbd94067d6718cec1e48531d2242e990baa0f7c))
* **store:** charging reads match the families once; tiers.per_key_inflight up to 64 ([#465](https://github.com/mavrovde/viafrei-api/issues/465)) ([ae744f8](https://github.com/mavrovde/viafrei-api/commit/ae744f8f8269392722af821e93b8b96af29b4a30))
* **store:** count national warnings per cell first; group map districts under "C" ([#503](https://github.com/mavrovde/viafrei-api/issues/503)) ([5ad5da6](https://github.com/mavrovde/viafrei-api/commit/5ad5da67e186f2b98164d24bb58ea7a1ccd6bdb0))
* **store:** cut the reader's database time with identical answers ([#456](https://github.com/mavrovde/viafrei-api/issues/456)) ([154b330](https://github.com/mavrovde/viafrei-api/commit/154b330c1bc8ae0f9d5aa1ed30062e14475e1523))
* **store:** data status once per family; opaque params; renew drifted plans; one charging statement ([#339](https://github.com/mavrovde/viafrei-api/issues/339), [#338](https://github.com/mavrovde/viafrei-api/issues/338), [#337](https://github.com/mavrovde/viafrei-api/issues/337)) ([#473](https://github.com/mavrovde/viafrei-api/issues/473)) ([9e430a0](https://github.com/mavrovde/viafrei-api/commit/9e430a0f580888ea0d5d335fd5ad53ee4b19c914))
* **store:** DB CPU cut 2 (provenance register half by probe, station facilities, the source rules joined once) ([#458](https://github.com/mavrovde/viafrei-api/issues/458)) ([cf004ce](https://github.com/mavrovde/viafrei-api/commit/cf004ce6bb84cba8fd29895fa924c6972f95cca3))
* **store:** DB CPU cut 3, needs viafrei-database &gt;= 0.17.0 applied first (reads keep their connection when the client leaves, stop boards, area situations, facilities on the DHID indexes) ([#460](https://github.com/mavrovde/viafrei-api/issues/460)) ([7b8fd70](https://github.com/mavrovde/viafrei-api/commit/7b8fd700c9e57d669a82d42707b4d4a4a7ec43b1))
* **store:** DB CPU cut 4 (road record from the road snapshot, parking rules matched once, stale bound only for a reading, charging status from the newest reports) ([b25259e](https://github.com/mavrovde/viafrei-api/commit/b25259e42d2c486a20c96e3086f70281d48c624f))
* **store:** keyed near station pages; Kreis-narrowed area punctuality ([#476](https://github.com/mavrovde/viafrei-api/issues/476)) ([16f43dc](https://github.com/mavrovde/viafrei-api/commit/16f43dce1354d2b2f568906f8d74fdd8b5144a07))
* **store:** national energy as a hashed semi-join; the data status from the versions read ([#339](https://github.com/mavrovde/viafrei-api/issues/339)) ([#477](https://github.com/mavrovde/viafrei-api/issues/477)) ([65b65ba](https://github.com/mavrovde/viafrei-api/commit/65b65babf0e6daf1c201e73d76c02979326b732c))
* **store:** register and attribution reads keep their plans on the status connection; one attribution probe a renewal ([#339](https://github.com/mavrovde/viafrei-api/issues/339)) ([#492](https://github.com/mavrovde/viafrei-api/issues/492)) ([a2787f7](https://github.com/mavrovde/viafrei-api/commit/a2787f79b6f33138ed38bbbec1086881a2223a66))
* **store:** settle the site reads' plans - opaque strategies, a gated rare pool, seq scans removed ([#338](https://github.com/mavrovde/viafrei-api/issues/338)) ([#495](https://github.com/mavrovde/viafrei-api/issues/495)) ([cbb315c](https://github.com/mavrovde/viafrei-api/commit/cbb315c3cb70c5beee965f6712b67589712a75a5))
* **store:** six plan-gate reds of 2.17.0 read what they answer, rows unchanged ([#501](https://github.com/mavrovde/viafrei-api/issues/501)) ([af8e422](https://github.com/mavrovde/viafrei-api/commit/af8e4227e086373b2e6c44c9ba37eedf0ae1721e))
* **store:** stop boards join the family as rows, not arrays; a call's source is checked fresh alone ([#338](https://github.com/mavrovde/viafrei-api/issues/338)) ([f1f94d7](https://github.com/mavrovde/viafrei-api/commit/f1f94d725bb14afc14b539622b50f9a4db8a85a7))
* **store:** stop boards read a stop point's real-time stop refs once, not once per call ([#338](https://github.com/mavrovde/viafrei-api/issues/338)) ([61780e4](https://github.com/mavrovde/viafrei-api/commit/61780e470e334a764817f8bd8195ddbd35876e0f))
* **store:** stops near reads each mode from its own index; the kept reads get their own connections ([#338](https://github.com/mavrovde/viafrei-api/issues/338)) ([#482](https://github.com/mavrovde/viafrei-api/issues/482)) ([0a7217a](https://github.com/mavrovde/viafrei-api/commit/0a7217aca9de2e7a39c0f472aaf769ee56898080))
* **store:** the station list with no position reads its page by name order, and a region by its key's range ([#478](https://github.com/mavrovde/viafrei-api/issues/478)) ([a0739ca](https://github.com/mavrovde/viafrei-api/commit/a0739caa48f9380570fb39548f8b25293fb34a61))
* the motorway catalogue, service alerts and provenance answer from kept reads; keepers share read slots; charging addresses in one read ([#402](https://github.com/mavrovde/viafrei-api/issues/402)) ([#403](https://github.com/mavrovde/viafrei-api/issues/403)) ([2b45a9a](https://github.com/mavrovde/viafrei-api/commit/2b45a9a030b5d0ab90dc7ed4680d3788e70e500d))
* the motorway pages - parking corridor once, kept motorway reads, held answers with data ETags ([#468](https://github.com/mavrovde/viafrei-api/issues/468)) ([f3a0ba2](https://github.com/mavrovde/viafrei-api/commit/f3a0ba2bad2bc01075eed7ef33d954d7cb74725d))
* the provenance's register half is read once a second per language, only the data status of the credited families on every answer ([#430](https://github.com/mavrovde/viafrei-api/issues/430)) ([feb3575](https://github.com/mavrovde/viafrei-api/commit/feb3575ee9c6ec6f1ca3f2ae4ff1f137db91b79c))
* the site slow reads kept off the request path, per audience, with a start lap ([#365](https://github.com/mavrovde/viafrei-api/issues/365)) ([#366](https://github.com/mavrovde/viafrei-api/issues/366)) ([71fe49a](https://github.com/mavrovde/viafrei-api/commit/71fe49aad17c0b7396a5a00e1937e7330d330261))


### Dependencies

* bump github.com/andybalholm/brotli from 1.2.8 to 1.3.0 ([#202](https://github.com/mavrovde/viafrei-api/issues/202)) ([d63ff5f](https://github.com/mavrovde/viafrei-api/commit/d63ff5f9bdee9367537060347df3366e3af32056))
* bump github.com/fxamacker/cbor/v2 from 2.9.6 to 2.10.0 ([#135](https://github.com/mavrovde/viafrei-api/issues/135)) ([8cd9f06](https://github.com/mavrovde/viafrei-api/commit/8cd9f06b146c7363a2eb89aff520c17a1c142ca9))
* bump github.com/jackc/pgx/v5 from 5.12.0 to 5.13.0 ([#197](https://github.com/mavrovde/viafrei-api/issues/197)) ([ad92055](https://github.com/mavrovde/viafrei-api/commit/ad920551ad371f48a13f74a93d518b5466dc1003))
* bump github.com/moby/moby/api from 1.56.1 to 1.57.0 ([#200](https://github.com/mavrovde/viafrei-api/issues/200)) ([a6d5762](https://github.com/mavrovde/viafrei-api/commit/a6d576280330e4bf42c40ff72c31839e1465728f))
* bump golang.org/x/text from 0.43.0 to 0.44.0 ([#199](https://github.com/mavrovde/viafrei-api/issues/199)) ([14384ba](https://github.com/mavrovde/viafrei-api/commit/14384bacde9d96022495aedb49ecc5e2baad5104))
* bump the testcontainers group across 1 directory with 2 updates ([#133](https://github.com/mavrovde/viafrei-api/issues/133)) ([a70ef78](https://github.com/mavrovde/viafrei-api/commit/a70ef786ec281e3320346b1b9dffb57ab2fd020e))
* CodeQL 4.39.4 together, Sonar 8.5.1, Scorecard 2.6.0, huma 2.41.0 ([#341](https://github.com/mavrovde/viafrei-api/issues/341)) ([71289e7](https://github.com/mavrovde/viafrei-api/commit/71289e7960baa8486af30c919200d34449f33051))
* keep in step with ViaFrei platform 2.6.12 ([#82](https://github.com/mavrovde/viafrei-api/issues/82)) ([dabb42b](https://github.com/mavrovde/viafrei-api/commit/dabb42b4116bb6f500d0cf8c99ab3b9638b51d93))
* keep in step with ViaFrei platform 2.6.13 ([#90](https://github.com/mavrovde/viafrei-api/issues/90)) ([d9f8073](https://github.com/mavrovde/viafrei-api/commit/d9f80734457a5a8d683fe153105f81cc04fe9752))
* PostgreSQL 18 / PostGIS 3.6 for the dev database and the tests; the platform's production database follows ([#38](https://github.com/mavrovde/viafrei-api/issues/38)) ([459c7fb](https://github.com/mavrovde/viafrei-api/commit/459c7fb4efff944e9010660816fa7bc7f4aaa516))
* validator, yaml, login-action, sonarqube-scan-action and codeql-action bumps (Dependabot [#30](https://github.com/mavrovde/viafrei-api/issues/30)-[#33](https://github.com/mavrovde/viafrei-api/issues/33), [#36](https://github.com/mavrovde/viafrei-api/issues/36), [#37](https://github.com/mavrovde/viafrei-api/issues/37), [#39](https://github.com/mavrovde/viafrei-api/issues/39)) ([#40](https://github.com/mavrovde/viafrei-api/issues/40)) ([88a9a83](https://github.com/mavrovde/viafrei-api/commit/88a9a83c456c7f7fa46787b3cfc09cb5de4483ab))


### Documentation

* developer portal with guide, recorded examples, attribution rules, error codes and versioning policy ([#70](https://github.com/mavrovde/viafrei-api/issues/70)) ([51deafd](https://github.com/mavrovde/viafrei-api/commit/51deafd7faae33ef3ac213c5b7e0d139970d2159))
* **release:** the inventory's export source and expansions, and a Rekor 5xx at attest is released as the next patch ([#445](https://github.com/mavrovde/viafrei-api/issues/445)) ([ff61999](https://github.com/mavrovde/viafrei-api/commit/ff619997f2ba71d92aaaa549c09f0500c0aa3c65))
* state the API's production private preview, the read paths and the database image ([#451](https://github.com/mavrovde/viafrei-api/issues/451)) ([9aafe1f](https://github.com/mavrovde/viafrei-api/commit/9aafe1fb7e59fb06861fe2ebe1dd1e6be4f86ea2))


### Build and CI

* bump actions/dependency-review-action from 5.0.0 to 5.0.1 ([#418](https://github.com/mavrovde/viafrei-api/issues/418)) ([a21a573](https://github.com/mavrovde/viafrei-api/commit/a21a573192545df33b352a3a1c20a2a44482aa25))
* bump actions/setup-go from 7.0.0 to 7.1.0 ([#419](https://github.com/mavrovde/viafrei-api/issues/419)) ([8b1713b](https://github.com/mavrovde/viafrei-api/commit/8b1713b24d419b43c873f0ed2a446c8ee87e7752))
* bump actions/setup-node from 7.1.0 to 7.2.0 ([#450](https://github.com/mavrovde/viafrei-api/issues/450)) ([ff84f65](https://github.com/mavrovde/viafrei-api/commit/ff84f659bfe4950d4b52e73df901fe747f10c3ac))
* bump docker/login-action from 4.7.0 to 4.8.0 ([#134](https://github.com/mavrovde/viafrei-api/issues/134)) ([c8829fe](https://github.com/mavrovde/viafrei-api/commit/c8829fe774ca0fefa586bab603e18bb86be97d19))
* bump GitHub Actions (codeql-action 4.39.5, cosign-installer 4.1.4, setup-go 7.1.0, dependency-review-action 5.0.1, sbom-action 0.24.4) ([#447](https://github.com/mavrovde/viafrei-api/issues/447)) ([607d86d](https://github.com/mavrovde/viafrei-api/commit/607d86d28a57a3898f1d7b7206d11a53257cc2e0))
* bump github/codeql-action/init from 4.39.4 to 4.39.5 ([#422](https://github.com/mavrovde/viafrei-api/issues/422)) ([fb5eda6](https://github.com/mavrovde/viafrei-api/commit/fb5eda6e701d05a583a5ee7cb033a60de0b9d46f))
* bump github/codeql-action/upload-sarif from 4.39.1 to 4.39.3 ([#198](https://github.com/mavrovde/viafrei-api/issues/198)) ([df4fc76](https://github.com/mavrovde/viafrei-api/commit/df4fc76ac2232210355ead7644892ca28906934e))
* bump github/codeql-action/upload-sarif from 4.39.4 to 4.39.5 ([#420](https://github.com/mavrovde/viafrei-api/issues/420)) ([6155596](https://github.com/mavrovde/viafrei-api/commit/61555968f74c4f262767b8d6464114121d5fdd3b))
* bump sigstore/cosign-installer from 4.1.2 to 4.1.3 ([#131](https://github.com/mavrovde/viafrei-api/issues/131)) ([e4deb0c](https://github.com/mavrovde/viafrei-api/commit/e4deb0c085eb143cf9e02ee1a4ea0e3a8c080da4))
* bump sigstore/cosign-installer from 4.1.3 to 4.1.4 ([#421](https://github.com/mavrovde/viafrei-api/issues/421)) ([ad47bbf](https://github.com/mavrovde/viafrei-api/commit/ad47bbf99d72da9f1c10f83bf5940b29117046db))
* bump SonarSource/sonarqube-scan-action from 8.4.1 to 8.5.0 ([#201](https://github.com/mavrovde/viafrei-api/issues/201)) ([b81a3a6](https://github.com/mavrovde/viafrei-api/commit/b81a3a6d9996f353776ac940868a5f1ce3612d10))
* CI, image publishing, SonarCloud and the release process ([#26](https://github.com/mavrovde/viafrei-api/issues/26)) ([6dd38b5](https://github.com/mavrovde/viafrei-api/commit/6dd38b582c45c8d83f7ed18368c7341ce2d10470))
* CodeQL init and analyze 4.39.3 together, Sonar scan action 8.4.1 ([#157](https://github.com/mavrovde/viafrei-api/issues/157)) ([8e66828](https://github.com/mavrovde/viafrei-api/commit/8e668281ce853aa3c8fbf9cc0dc92f8e7a351428))
* **deps:** bump ws ([#394](https://github.com/mavrovde/viafrei-api/issues/394)) ([fb92bab](https://github.com/mavrovde/viafrei-api/commit/fb92bababa6b6a733d767625c4611794a44819b1))
* every job's ceiling is 30 minutes, and the mutation shards may use it ([#256](https://github.com/mavrovde/viafrei-api/issues/256)) ([6c44bf0](https://github.com/mavrovde/viafrei-api/commit/6c44bf01ad1e1c810a8a1d9d4f064f05650d898e))
* every job's timeout-minutes is 30, the owner's cap for this repository ([#259](https://github.com/mavrovde/viafrei-api/issues/259)) ([ea71996](https://github.com/mavrovde/viafrei-api/commit/ea71996ac1bee0237e2b3e4f6bd44af9a7967884))
* fuzz and load run weekly instead of nightly, platform sync weekly instead of daily; Scorecard and Security no longer run on every push to main (owner: GitHub by minimum) ([#97](https://github.com/mavrovde/viafrei-api/issues/97)) ([9d2b8a0](https://github.com/mavrovde/viafrei-api/commit/9d2b8a09ffa2722754aee0e47a9d187eb26f06e0))
* **integration:** the integration packages run one at a time, so TST-012 judges each test, not its neighbours ([#279](https://github.com/mavrovde/viafrei-api/issues/279)) ([360df75](https://github.com/mavrovde/viafrei-api/commit/360df75f98b40468c1e9fe5059b975ed7b8691a3))
* mutation testing in 4 parallel shards, once per release before publish, never per pull request ([#139](https://github.com/mavrovde/viafrei-api/issues/139)) ([e4a6214](https://github.com/mavrovde/viafrei-api/commit/e4a621403f5adfd5028be23ee81cae407b7c715b))
* **mutation:** a scope row that names its files mutates only those files; every job ends within 15 minutes ([#173](https://github.com/mavrovde/viafrei-api/issues/173)) ([2382881](https://github.com/mavrovde/viafrei-api/commit/2382881499ad65d7941f95cd6c6b9c2e16f0bfd8))
* **mutation:** mutation testing of the domain, access and admission code ([#17](https://github.com/mavrovde/viafrei-api/issues/17)) ([#62](https://github.com/mavrovde/viafrei-api/issues/62)) ([20dcbeb](https://github.com/mavrovde/viafrei-api/commit/20dcbeb3f7439f692846469525960f70a9947279))
* pull every image from a registry that needs no Docker Hub login, same digests ([#470](https://github.com/mavrovde/viafrei-api/issues/470)) ([f2921bc](https://github.com/mavrovde/viafrei-api/commit/f2921bc1924bbf37527ac28c70d5158e8ba41eee))
* **release:** a skip_snyk dispatch input publishes without the Snyk job when Snyk itself cannot run ([#433](https://github.com/mavrovde/viafrei-api/issues/433)) ([78846a9](https://github.com/mavrovde/viafrei-api/commit/78846a9707bfa5e22b4fcd49682d57031333b269))
* **release:** open the release pull request with GITHUB_TOKEN and dispatch CI and Security on it ([#5](https://github.com/mavrovde/viafrei-api/issues/5)) ([#45](https://github.com/mavrovde/viafrei-api/issues/45)) ([838b487](https://github.com/mavrovde/viafrei-api/commit/838b4870c1173b235ea9882191e3dfb768e883f6))
* **release:** publish the docs (OpenAPI reference and guide) to GitHub Pages on each release ([#5](https://github.com/mavrovde/viafrei-api/issues/5)) ([#53](https://github.com/mavrovde/viafrei-api/issues/53)) ([65bab5f](https://github.com/mavrovde/viafrei-api/commit/65bab5fe4e31af447f736ea00c2e72be2ad36a56))
* SAST, secrets, dependency, licence and DAST checks, and Scorecard ([#27](https://github.com/mavrovde/viafrei-api/issues/27)) ([ee69c79](https://github.com/mavrovde/viafrei-api/commit/ee69c79ae80f884202b56e6f5061230edf818f22))
* **security:** every scanner uploads SARIF to code scanning, Snyk Container on the image, Semgrep's OWASP ruleset ([#12](https://github.com/mavrovde/viafrei-api/issues/12)) ([#46](https://github.com/mavrovde/viafrei-api/issues/46)) ([951bffb](https://github.com/mavrovde/viafrei-api/commit/951bffb432846996077bd6ba7035fba0a4af6f7a))
* **security:** one tool per kind of check ([#12](https://github.com/mavrovde/viafrei-api/issues/12), [#5](https://github.com/mavrovde/viafrei-api/issues/5)) ([#54](https://github.com/mavrovde/viafrei-api/issues/54)) ([1309955](https://github.com/mavrovde/viafrei-api/commit/1309955749ae2f5d3fe272b71f875adf08a70d25))
* Snyk runs weekly on main and once per release, before publish ([#99](https://github.com/mavrovde/viafrei-api/issues/99)) ([9f83e93](https://github.com/mavrovde/viafrei-api/commit/9f83e93a50719038641a10dd8a9c3744fa4588a0))

## [2.18.1](https://github.com/mavrovde/viafrei-api/compare/v2.18.0...v2.18.1) (2026-12-21)


### Fixed

* **cards:** a place card that does not answer is logged with its operation, status and problem ([#514](https://github.com/mavrovde/viafrei-api/issues/514)) ([ae3ca57](https://github.com/mavrovde/viafrei-api/commit/ae3ca574866c280b3cfa3f59c5de800d8b52a98d))
* **store:** one family without a licence link, domain or attribution no longer fails the provenance read ([#513](https://github.com/mavrovde/viafrei-api/issues/513)) ([f259de4](https://github.com/mavrovde/viafrei-api/commit/f259de4e020b8f43854459a951943dbfd1c86f0a))

## [2.18.0](https://github.com/mavrovde/viafrei-api/compare/v2.17.2...v2.18.0) (2026-12-21)


### Added

* **store:** an area's punctuality is read from the platform's minute snapshot ([#507](https://github.com/mavrovde/viafrei-api/issues/507)) ([#512](https://github.com/mavrovde/viafrei-api/issues/512)) ([5fdb51e](https://github.com/mavrovde/viafrei-api/commit/5fdb51e51d199c243a22150902c1edaad959013c))
* **weather:** read DWD warnings from the platform's warnings domain; pin viafrei-database 0.24.0 ([#510](https://github.com/mavrovde/viafrei-api/issues/510)) ([bab3ea2](https://github.com/mavrovde/viafrei-api/commit/bab3ea28c2b20f1b17ec10bbcfa752c73f174c3d))


### Fixed

* **translation:** a cancelled read is a client gone, not a deadline, and fills nothing ([#105](https://github.com/mavrovde/viafrei-api/issues/105)) ([#508](https://github.com/mavrovde/viafrei-api/issues/508)) ([77066d2](https://github.com/mavrovde/viafrei-api/commit/77066d2317fed52699f5e1cfedc2ad11b5ce698a))

## [2.17.2](https://github.com/mavrovde/viafrei-api/compare/v2.17.1...v2.17.2) (2026-12-21)


### Fixed

* **translate:** ask a refused sentence again in the next placeholder form ([#105](https://github.com/mavrovde/viafrei-api/issues/105) E1) ([#505](https://github.com/mavrovde/viafrei-api/issues/505)) ([af2e96a](https://github.com/mavrovde/viafrei-api/commit/af2e96a6754cd0e4cc1c60fd88329dc39066a4e7))


### Changed

* **store:** count national warnings per cell first; group map districts under "C" ([#503](https://github.com/mavrovde/viafrei-api/issues/503)) ([5ad5da6](https://github.com/mavrovde/viafrei-api/commit/5ad5da67e186f2b98164d24bb58ea7a1ccd6bdb0))

## [2.17.1](https://github.com/mavrovde/viafrei-api/compare/v2.17.0...v2.17.1) (2026-12-20)


### Changed

* **store:** six plan-gate reds of 2.17.0 read what they answer, rows unchanged ([#501](https://github.com/mavrovde/viafrei-api/issues/501)) ([af8e422](https://github.com/mavrovde/viafrei-api/commit/af8e4227e086373b2e6c44c9ba37eedf0ae1721e))

## [2.17.0](https://github.com/mavrovde/viafrei-api/compare/v2.16.1...v2.17.0) (2026-12-20)


### Added

* **translation:** drain on shutdown, fill stats, local placeholder fills, glossary terms for raw codes ([#105](https://github.com/mavrovde/viafrei-api/issues/105)) ([#498](https://github.com/mavrovde/viafrei-api/issues/498)) ([e0486f7](https://github.com/mavrovde/viafrei-api/commit/e0486f7bda4cc0b88db69ac3b5de359cae47ab68))


### Fixed

* **httpapi:** an answer to accepted terms is no-store and noindex, never cached ([#111](https://github.com/mavrovde/viafrei-api/issues/111)) ([#497](https://github.com/mavrovde/viafrei-api/issues/497)) ([4e6e460](https://github.com/mavrovde/viafrei-api/commit/4e6e460bfea3ef3bcd7301de2744fb4a94ed3373))


### Changed

* **features:** the station page reads its board, lifts and DB's board together ([#500](https://github.com/mavrovde/viafrei-api/issues/500)) ([11423ee](https://github.com/mavrovde/viafrei-api/commit/11423eec2b72dae4ca664b7fc527c2c3c28fe4c3))

## [2.16.1](https://github.com/mavrovde/viafrei-api/compare/v2.16.0...v2.16.1) (2026-12-19)


### Changed

* **store:** settle the site reads' plans - opaque strategies, a gated rare pool, seq scans removed ([#338](https://github.com/mavrovde/viafrei-api/issues/338)) ([#495](https://github.com/mavrovde/viafrei-api/issues/495)) ([cbb315c](https://github.com/mavrovde/viafrei-api/commit/cbb315c3cb70c5beee965f6712b67589712a75a5))

For the deployment: 2 new optional settings and 1 changed default; a deployment that sets `VFAPI_DB_POOL_MIN`, `VFAPI_DB_WARM_CONNECTIONS`, a `VFAPI_TIERS_*_RESERVED`, `VFAPI_TIERS_BULK_MAX_INFLIGHT`, `VFAPI_TIERS_PER_KEY_INFLIGHT` or `VFAPI_TIERS_CRITICAL_PER_KEY_INFLIGHT` must check it: each, and the reserved sum and the critical share plus the key share, must now fit within the permits (`VFAPI_DB_POOL_MAX` less `VFAPI_DB_RARE_POOL_MAX`), or the pod is refused at boot. `VFAPI_DB_RARE_POOL_MAX` (1, 1 to 4): the rare reads (an area's punctuality) run on this many connections taken out of `VFAPI_DB_POOL_MAX`, so the admission permits become `VFAPI_DB_POOL_MAX` less it (16 less 1 = 15); the connection need is unchanged, the boot check stays 2 × (16 + 2 + 1) = 38 within a reader limit of 40. `VFAPI_DB_RARE_QUEUE_LEN` (4, 0 to 64): this many rare reads may wait for that pool; one more is shed with 429 before storage is asked. `VFAPI_TIERS_PER_KEY_INFLIGHT` now defaults to 3 instead of 4 and must be at most the permits: the pod is refused at boot when it is larger (with a pool of 16, 16 refuses and 15 boots). No database release. See docs/configuration.md.

## [2.16.0](https://github.com/mavrovde/viafrei-api/compare/v2.15.0...v2.16.0) (2026-12-18)


### Added

* **fuel:** national figure over its own window (fuel.national_window, default 6 h) ([#493](https://github.com/mavrovde/viafrei-api/issues/493)) ([4db454a](https://github.com/mavrovde/viafrei-api/commit/4db454aede16faab831ad49bdf1d46f6f384ec0e)), closes [#129](https://github.com/mavrovde/viafrei-api/issues/129)


### Fixed

* **store:** split the status connection plan test in two, each under the 2 s test bound ([#339](https://github.com/mavrovde/viafrei-api/issues/339)) ([#494](https://github.com/mavrovde/viafrei-api/issues/494)) ([3b395c0](https://github.com/mavrovde/viafrei-api/commit/3b395c0eb1780a3de2c44ba764ce93bfd6309242))


### Changed

* **store:** register and attribution reads keep their plans on the status connection; one attribution probe a renewal ([#339](https://github.com/mavrovde/viafrei-api/issues/339)) ([#492](https://github.com/mavrovde/viafrei-api/issues/492)) ([a2787f7](https://github.com/mavrovde/viafrei-api/commit/a2787f79b6f33138ed38bbbec1086881a2223a66))
* **store:** stop boards read a stop point's real-time stop refs once, not once per call ([#338](https://github.com/mavrovde/viafrei-api/issues/338)) ([61780e4](https://github.com/mavrovde/viafrei-api/commit/61780e470e334a764817f8bd8195ddbd35876e0f))

For the deployment: 1 new optional setting and 1 changed default; nothing has to be set. `VFAPI_FUEL_NATIONAL_WINDOW` (6h, 30m to 24h): the national fuel figure (getFuelNational) states its grades over prices reported within this window, and `windowSeconds` says which; every other fuel read keeps `VFAPI_FUEL_PRICE_FRESH` (30m). Set it to 30m to keep today's figure. `VFAPI_CACHE_VERSIONS_TTL` now defaults to 2.5s instead of 2s (#339). The connection need is unchanged: the status reads use the existing status pool, so with a pool of 16 the boot check stays 2 × (16 + 2 + 1) = 38 within a reader limit of 40. No database release. See docs/configuration.md.

## [2.15.0](https://github.com/mavrovde/viafrei-api/compare/v2.14.4...v2.15.0) (2026-12-18)

For the deployment: 1 new optional setting, on by default; nothing has to be set. `VFAPI_DB_STATUS_POOL_MAX` (1, 0 to 4): the freshness reads run on their own connections, off the request permits, so an autoanalyse no longer makes every request connection re-plan them (#339). Each pod opens one more storage connection: at boot the check is 2 × (pool + keeper + status) ≤ the reader role's connection limit, so a deployment sized exactly at 2 × (pool + keeper) must raise that limit by 2 or set the new pool to 0, or the pod is refused at boot. Translated answers name the safety terms from the glossary: a cached sentence holding a glossary word gets a new key and stays pending until the translation fill writes it, so allow the fill to run.


### Added

* translated answers take safety terms from a reviewed glossary, and every message translation names them: new fields `terms` (the glossary's words of the message in the language asked) and `leftOut` (whether words outside the glossary stay German until the translation is done) ([#105](https://github.com/mavrovde/viafrei-api/issues/105)) ([08c6db4](https://github.com/mavrovde/viafrei-api/commit/08c6db47d27ad315fed42beeb5451c857460aa22))


### Fixed

* freshness reads keep their plans on their own status connection ([#339](https://github.com/mavrovde/viafrei-api/issues/339)) ([08c6db4](https://github.com/mavrovde/viafrei-api/commit/08c6db47d27ad315fed42beeb5451c857460aa22))
* the release page starts with the version's CHANGELOG block ([08c6db4](https://github.com/mavrovde/viafrei-api/commit/08c6db47d27ad315fed42beeb5451c857460aa22))


### Changed

* stop boards read only the window's real Berlin times of day ([#338](https://github.com/mavrovde/viafrei-api/issues/338)) ([08c6db4](https://github.com/mavrovde/viafrei-api/commit/08c6db47d27ad315fed42beeb5451c857460aa22))

## [2.14.4](https://github.com/mavrovde/viafrei-api/compare/v2.14.3...v2.14.4) (2026-12-18)

For the deployment: 3 new optional settings, on by default; nothing has to be set. `VFAPI_TIERS_CRITICAL_CONTINUING_QUEUE_LEN` (8, 0 to 1024), `VFAPI_TIERS_STANDARD_CONTINUING_QUEUE_LEN` (8, 0 to 1024) and `VFAPI_TIERS_BULK_CONTINUING_QUEUE_LEN` (2, 0 to 1024): this many later reads of a request already granted a permit wait before the new requests' reads of their tier, so the work admission let in is finished rather than refused above the knee (NFR-CAP-003); one more waits as a new request's read, under the tier's queue_len. A tier's queue can now hold queue_len plus this many waiters. 0 turns the precedence off and keeps today's order. No database release. See docs/configuration.md and docs/rate-limits.md.


### Fixed

* **admission:** a later read of an admitted request waits before new requests, bounded per tier (NFR-CAP-003) ([#486](https://github.com/mavrovde/viafrei-api/issues/486)) ([ffcab3f](https://github.com/mavrovde/viafrei-api/commit/ffcab3fbaf456b7f9ee4145a9a4077adeb0ea1a7))

## [2.14.3](https://github.com/mavrovde/viafrei-api/compare/v2.14.2...v2.14.3) (2026-12-18)


For the deployment: 1 new optional setting, 2 changed defaults and a database release for a speed gain. `VFAPI_DB_KEEPER_POOL_MAX` (2, 0 to 16): the kept reads run on their own pool of this many connections, off the request permits (#338). At boot the check now needs 2 × (`VFAPI_DB_POOL_MAX` + `VFAPI_DB_KEEPER_POOL_MAX`) to fit within `VFAPI_DB_READER_CONNECTION_LIMIT`: with a pool of 16 and a limit of 34 the pod needs 36 and refuses to boot (exit 78). Set the limit to at least 2 × (pool + 2), within the reader role's own connection limit, or set `VFAPI_DB_KEEPER_POOL_MAX=0` to keep today's behaviour. `VFAPI_CACHE_VERSIONS_TTL` and `VFAPI_DB_PROVENANCE_SNAPSHOT_TTL` now default to 2s instead of 1s (#339). The stops-near gain needs viafrei-database >= 0.19.0 (migration 0384) applied first; without it the rows are the same, only slower. See docs/configuration.md.


### Fixed

* **parking:** attach SID reports to the national sites they name, behind the SID terms ([#480](https://github.com/mavrovde/viafrei-api/issues/480)) ([9224821](https://github.com/mavrovde/viafrei-api/commit/9224821e80c0c3babb4cc6f06c131555fc900346))


### Changed

* **cache:** the freshness versions read and the static provenance probe every 2 s ([#339](https://github.com/mavrovde/viafrei-api/issues/339)) ([#481](https://github.com/mavrovde/viafrei-api/issues/481)) ([e098bbd](https://github.com/mavrovde/viafrei-api/commit/e098bbd52e247f157a280208db45e9406320e319))
* **store:** stop boards join the family as rows, not arrays; a call's source is checked fresh alone ([#338](https://github.com/mavrovde/viafrei-api/issues/338)) ([f1f94d7](https://github.com/mavrovde/viafrei-api/commit/f1f94d725bb14afc14b539622b50f9a4db8a85a7))
* **store:** stops near reads each mode from its own index; the kept reads get their own connections ([#338](https://github.com/mavrovde/viafrei-api/issues/338)) ([#482](https://github.com/mavrovde/viafrei-api/issues/482)) ([0a7217a](https://github.com/mavrovde/viafrei-api/commit/0a7217aca9de2e7a39c0f472aaf769ee56898080))

## [2.14.2](https://github.com/mavrovde/viafrei-api/compare/v2.14.1...v2.14.2) (2026-12-17)


### Fixed

* **store:** the kept reads hold at most db.kept_max_entries and db.kept_max_bytes ([#475](https://github.com/mavrovde/viafrei-api/issues/475)) ([c5dd6db](https://github.com/mavrovde/viafrei-api/commit/c5dd6dba80a47e255e6d712590ed99a1f32501e3))


### Changed

* **store:** keyed near station pages; Kreis-narrowed area punctuality ([#476](https://github.com/mavrovde/viafrei-api/issues/476)) ([16f43dc](https://github.com/mavrovde/viafrei-api/commit/16f43dce1354d2b2f568906f8d74fdd8b5144a07))
* **store:** national energy as a hashed semi-join; the data status from the versions read ([#339](https://github.com/mavrovde/viafrei-api/issues/339)) ([#477](https://github.com/mavrovde/viafrei-api/issues/477)) ([65b65ba](https://github.com/mavrovde/viafrei-api/commit/65b65babf0e6daf1c201e73d76c02979326b732c))
* **store:** the station list with no position reads its page by name order, and a region by its key's range ([#478](https://github.com/mavrovde/viafrei-api/issues/478)) ([a0739ca](https://github.com/mavrovde/viafrei-api/commit/a0739caa48f9380570fb39548f8b25293fb34a61))

## [2.14.1](https://github.com/mavrovde/viafrei-api/compare/v2.14.0...v2.14.1) (2026-12-17)


### Changed

* **store:** data status once per family; opaque params; renew drifted plans; one charging statement ([#339](https://github.com/mavrovde/viafrei-api/issues/339), [#338](https://github.com/mavrovde/viafrei-api/issues/338), [#337](https://github.com/mavrovde/viafrei-api/issues/337)) ([#473](https://github.com/mavrovde/viafrei-api/issues/473)) ([9e430a0](https://github.com/mavrovde/viafrei-api/commit/9e430a0f580888ea0d5d335fd5ad53ee4b19c914))

For the deployment: 2 new optional settings, both on by default. `VFAPI_DB_PLAN_HISTORY_CHECK` (1m, 0s to 1h; 0s turns it off): how often each pooled connection deallocates its prepared statements whose plans drifted to custom on every call, so they settle on the generic plan again (#338). `VFAPI_DB_STATEMENT_TIMEOUT_STEP` (100ms, 1ms to 1s): a read's statement timeout is its remaining budget rounded down to a multiple of this, never below `db.statement_timeout_floor`, so the database's statement statistics keep about 21 timeout texts instead of one per millisecond; a read is still refused on the exact budget. No new environment is required and no database release. See docs/configuration.md.

## [2.14.0](https://github.com/mavrovde/viafrei-api/compare/v2.13.7...v2.14.0) (2026-12-17)


For the deployment: 12 new optional settings. The eight tuning values default to today's values. The four cache keys turn a new behaviour on by default: the motorway pages are held for 30 s and Germany now for 60 s, each answered as of its read and sent with `stale-while-revalidate`, never past an answer's stale allowance; set a max-age to 0s to turn holding off (those answers are then cached as every other is). The held pages (#468): `VFAPI_CACHE_PAGES_MAX_AGE` (30s, 0s to 5m) and `VFAPI_CACHE_PAGES_STALE_WHILE_REVALIDATE` (60s, 0s to 1h). Germany now (#469): `VFAPI_CACHE_NOW_MAX_AGE` (60s, 0s to 5m) and `VFAPI_CACHE_NOW_STALE_WHILE_REVALIDATE` (60s, 0s to 1h). The tuning values (#467): `VFAPI_REFRESH_PRUNE_INTERVAL` (1h, 1m to 24h), `VFAPI_ADMIN_MAX_BODY_BYTES` (65536, 4096 to 1048576), `VFAPI_DB_MAP_FRAME_FRESH_FOR` (1m, 5s to 10m), `VFAPI_DB_LAND_JAM_PLACE_CHUNK` (60, 6 to 600), `VFAPI_DB_JAM_HISTORY_TTL` (1h, 5m to 24h), `VFAPI_PARKING_COVERAGE_SCAN` (200, 20 to 2000), `VFAPI_TRANSIT_PAGE_LIFT_LIMIT` (500, 50 to 5000) and `VFAPI_TRANSIT_PAGE_BOARD_LIMIT` (1000, 100 to 10000). See docs/configuration.md.

### Security

* the result cache keys an answer by the key's audience too, so an own key's answer (stored, in flight, replayed stale or validated) is never served to a public key ([#469](https://github.com/mavrovde/viafrei-api/issues/469)) ([5e77b56](https://github.com/mavrovde/viafrei-api/commit/5e77b563c890bd2ad007369c0916497f7ada6a40))

### Added

* **config:** eight tuning values become settings, each defaulting to today's value ([#467](https://github.com/mavrovde/viafrei-api/issues/467)) ([dd74f6a](https://github.com/mavrovde/viafrei-api/commit/dd74f6add05a17861a39364c84c46ce8d723e730))


### Changed

* Germany now held and its reports joined per road; the News page's closures kept ([#469](https://github.com/mavrovde/viafrei-api/issues/469)) ([5e77b56](https://github.com/mavrovde/viafrei-api/commit/5e77b563c890bd2ad007369c0916497f7ada6a40))
* the motorway pages - parking corridor once, kept motorway reads, held answers with data ETags ([#468](https://github.com/mavrovde/viafrei-api/issues/468)) ([f3a0ba2](https://github.com/mavrovde/viafrei-api/commit/f3a0ba2bad2bc01075eed7ef33d954d7cb74725d))


### Build and CI

* pull every image from a registry that needs no Docker Hub login, same digests ([#470](https://github.com/mavrovde/viafrei-api/issues/470)) ([f2921bc](https://github.com/mavrovde/viafrei-api/commit/f2921bc1924bbf37527ac28c70d5158e8ba41eee))


### Tests

* three cache tests wait on the request's waiter count, not a fixed sleep ([#472](https://github.com/mavrovde/viafrei-api/issues/472)) ([7042e1c](https://github.com/mavrovde/viafrei-api/commit/7042e1ca1f10934cde02bc6d0709b52a5f5859ca))

## [2.13.7](https://github.com/mavrovde/viafrei-api/compare/v2.13.6...v2.13.7) (2026-12-16)


### Changed

* **store:** charging reads match the families once; tiers.per_key_inflight up to 64 ([#465](https://github.com/mavrovde/viafrei-api/issues/465)) ([ae744f8](https://github.com/mavrovde/viafrei-api/commit/ae744f8f8269392722af821e93b8b96af29b4a30))

## [2.13.6](https://github.com/mavrovde/viafrei-api/compare/v2.13.5...v2.13.6) (2026-12-15)


### Changed

* **store:** DB CPU cut 4 (road record from the road snapshot, parking rules matched once, stale bound only for a reading, charging status from the newest reports) ([b25259e](https://github.com/mavrovde/viafrei-api/commit/b25259e42d2c486a20c96e3086f70281d48c624f))

## [2.13.5](https://github.com/mavrovde/viafrei-api/compare/v2.13.4...v2.13.5) (2026-12-15)


### Changed

* **store:** DB CPU cut 3, needs viafrei-database &gt;= 0.17.0 applied first (reads keep their connection when the client leaves, stop boards, area situations, facilities on the DHID indexes) ([#460](https://github.com/mavrovde/viafrei-api/issues/460)) ([7b8fd70](https://github.com/mavrovde/viafrei-api/commit/7b8fd700c9e57d669a82d42707b4d4a4a7ec43b1))

## [2.13.4](https://github.com/mavrovde/viafrei-api/compare/v2.13.3...v2.13.4) (2026-12-15)


### Changed

* **store:** DB CPU cut 2 (provenance register half by probe, station facilities, the source rules joined once) ([#458](https://github.com/mavrovde/viafrei-api/issues/458)) ([cf004ce](https://github.com/mavrovde/viafrei-api/commit/cf004ce6bb84cba8fd29895fa924c6972f95cca3))

## [2.13.3](https://github.com/mavrovde/viafrei-api/compare/v2.13.2...v2.13.3) (2026-12-15)


### Changed

* **store:** cut the reader's database time with identical answers ([#456](https://github.com/mavrovde/viafrei-api/issues/456)) ([154b330](https://github.com/mavrovde/viafrei-api/commit/154b330c1bc8ae0f9d5aa1ed30062e14475e1523))


### Build and CI

* bump actions/setup-node from 7.1.0 to 7.2.0 ([#450](https://github.com/mavrovde/viafrei-api/issues/450)) ([ff84f65](https://github.com/mavrovde/viafrei-api/commit/ff84f659bfe4950d4b52e73df901fe747f10c3ac))

## [2.13.2](https://github.com/mavrovde/viafrei-api/compare/v2.13.1...v2.13.2) (2026-12-15)


2.13.1 was tagged but never published: its release run stopped at the site inventory's age check (REL-015), which #454 fixes. 2.13.2 is the first published release carrying 2.13.1's changes (#452, #451), listed under 2.13.1 below.

### Fixed

* **release:** freeze the site inventory, as routes.tsv is ([#454](https://github.com/mavrovde/viafrei-api/issues/454)) ([b744d73](https://github.com/mavrovde/viafrei-api/commit/b744d731a8dbaebc0c84164eb7efb389c0337416))

## [2.13.1](https://github.com/mavrovde/viafrei-api/compare/v2.13.0...v2.13.1) (2026-12-15)


### Fixed

* national aggregates - gated parking out, lorry parks of every family, motorway copies folded by site key, confirmations in the ETag ([#452](https://github.com/mavrovde/viafrei-api/issues/452)) ([b0e3216](https://github.com/mavrovde/viafrei-api/commit/b0e3216cfe25c26705c9cd2a461fcf1e5b326bde))


### Documentation

* state the API's production private preview, the read paths and the database image ([#451](https://github.com/mavrovde/viafrei-api/issues/451)) ([9aafe1f](https://github.com/mavrovde/viafrei-api/commit/9aafe1fb7e59fb06861fe2ebe1dd1e6be4f86ea2))

## [2.13.0](https://github.com/mavrovde/viafrei-api/compare/v2.12.2...v2.13.0) (2026-12-14)


### Added

* sharing in the place-cards stops card, faster sharing reads, exact stop alerts ([#449](https://github.com/mavrovde/viafrei-api/issues/449)) ([06a60a9](https://github.com/mavrovde/viafrei-api/commit/06a60a98de2a1fb7d12d30c6ce896c47baa2f478))


### Build and CI

* bump actions/dependency-review-action from 5.0.0 to 5.0.1 ([#418](https://github.com/mavrovde/viafrei-api/issues/418)) ([a21a573](https://github.com/mavrovde/viafrei-api/commit/a21a573192545df33b352a3a1c20a2a44482aa25))
* bump actions/setup-go from 7.0.0 to 7.1.0 ([#419](https://github.com/mavrovde/viafrei-api/issues/419)) ([8b1713b](https://github.com/mavrovde/viafrei-api/commit/8b1713b24d419b43c873f0ed2a446c8ee87e7752))
* bump GitHub Actions (codeql-action 4.39.5, cosign-installer 4.1.4, setup-go 7.1.0, dependency-review-action 5.0.1, sbom-action 0.24.4) ([#447](https://github.com/mavrovde/viafrei-api/issues/447)) ([607d86d](https://github.com/mavrovde/viafrei-api/commit/607d86d28a57a3898f1d7b7206d11a53257cc2e0))
* bump github/codeql-action/init from 4.39.4 to 4.39.5 ([#422](https://github.com/mavrovde/viafrei-api/issues/422)) ([fb5eda6](https://github.com/mavrovde/viafrei-api/commit/fb5eda6e701d05a583a5ee7cb033a60de0b9d46f))
* bump github/codeql-action/upload-sarif from 4.39.4 to 4.39.5 ([#420](https://github.com/mavrovde/viafrei-api/issues/420)) ([6155596](https://github.com/mavrovde/viafrei-api/commit/61555968f74c4f262767b8d6464114121d5fdd3b))
* bump sigstore/cosign-installer from 4.1.3 to 4.1.4 ([#421](https://github.com/mavrovde/viafrei-api/issues/421)) ([ad47bbf](https://github.com/mavrovde/viafrei-api/commit/ad47bbf99d72da9f1c10f83bf5940b29117046db))

## [2.12.2](https://github.com/mavrovde/viafrei-api/compare/v2.12.1...v2.12.2) (2026-12-11)


### Documentation

* **release:** the inventory's export source and expansions, and a Rekor 5xx at attest is released as the next patch ([#445](https://github.com/mavrovde/viafrei-api/issues/445)) ([ff61999](https://github.com/mavrovde/viafrei-api/commit/ff619997f2ba71d92aaaa549c09f0500c0aa3c65))

## [2.12.1](https://github.com/mavrovde/viafrei-api/compare/v2.12.0...v2.12.1) (2026-12-11)


### Fixed

* **release:** the inventory records the site's newest release, 0.11.11 ([#443](https://github.com/mavrovde/viafrei-api/issues/443)) ([217f0bd](https://github.com/mavrovde/viafrei-api/commit/217f0bd883ee2d8b6580f1f236e29cab367745fb))

## [2.12.0](https://github.com/mavrovde/viafrei-api/compare/v2.11.2...v2.12.0) (2026-12-11)


### Added

* Release B, the site's remaining fields ([#441](https://github.com/mavrovde/viafrei-api/issues/441)) ([c2144aa](https://github.com/mavrovde/viafrei-api/commit/c2144aa1d35dfc5a85f4ea9f91257610489abdb8))

## [2.11.2](https://github.com/mavrovde/viafrei-api/compare/v2.11.1...v2.11.2) (2026-12-11)


### Fixed

* **release:** 2.11.1 was tagged but never published: its release run refused at the inventory check (REL-015), so no 2.11.1 image exists. This release is the first image with 2.11.1's changes: the mutation watchdog for vg250 and roads (#437), and the Go 1.27.5 build, which fixes GO-2026-7052, GO-2026-7051, GO-2026-7049, GO-2026-7039, GO-2026-7038 and GO-2026-7037 in the standard library.
* **inventory:** the site inventory is exported again from viafrei-web 0.11.10 ([#439](https://github.com/mavrovde/viafrei-api/issues/439)) ([b05b4bd](https://github.com/mavrovde/viafrei-api/commit/b05b4bd567f637c79f9be59d4b6e7b3ebf81f086))

## [2.11.1](https://github.com/mavrovde/viafrei-api/compare/v2.11.0...v2.11.1) (2026-12-11)


### Fixed

* **deps:** build with Go 1.27.5, which fixes GO-2026-7052, GO-2026-7051, GO-2026-7049, GO-2026-7039, GO-2026-7038 and GO-2026-7037 in the standard library (net/http, net/http/internal/http2, mime/multipart, encoding/json) ([#437](https://github.com/mavrovde/viafrei-api/issues/437)) ([fb6b679](https://github.com/mavrovde/viafrei-api/commit/fb6b679a68a9318a2514275cc59b3718c6a019d9))
* **mutation:** vg250's tests end a looping mutant at 10 s, with roads' watchdog shared ([#437](https://github.com/mavrovde/viafrei-api/issues/437)) ([fb6b679](https://github.com/mavrovde/viafrei-api/commit/fb6b679a68a9318a2514275cc59b3718c6a019d9))

## [2.11.0](https://github.com/mavrovde/viafrei-api/compare/v2.10.2...v2.11.0) (2026-12-10)


### Added

* the site reads only the API, at parity with the digest, on prod-measured plans ([#436](https://github.com/mavrovde/viafrei-api/issues/436)) ([c32f22c](https://github.com/mavrovde/viafrei-api/commit/c32f22ccd591514c34c8a896747d93e43dcc4786))


### Fixed

* **release:** a reversible SNYK_DISABLED switch lets release-please's own release run publish while Snyk cannot run ([#435](https://github.com/mavrovde/viafrei-api/issues/435)) ([c52f4f8](https://github.com/mavrovde/viafrei-api/commit/c52f4f8ccb96dcc545cb1c1077a0654c2cd1e378))


### Build and CI

* **release:** a skip_snyk dispatch input publishes without the Snyk job when Snyk itself cannot run ([#433](https://github.com/mavrovde/viafrei-api/issues/433)) ([78846a9](https://github.com/mavrovde/viafrei-api/commit/78846a9707bfa5e22b4fcd49682d57031333b269))

## [2.10.2](https://github.com/mavrovde/viafrei-api/compare/v2.10.1...v2.10.2) (2026-12-10)


### Fixed

* the stress scenario red after [#430](https://github.com/mavrovde/viafrei-api/issues/430) - provenance keeper, pooled encoders, kept licence gates ([#431](https://github.com/mavrovde/viafrei-api/issues/431)) ([155a7e5](https://github.com/mavrovde/viafrei-api/commit/155a7e5250034e20d7ae887327e2e997b111bf96))


### Changed

* the provenance's register half is read once a second per language, only the data status of the credited families on every answer ([#430](https://github.com/mavrovde/viafrei-api/issues/430)) ([feb3575](https://github.com/mavrovde/viafrei-api/commit/feb3575ee9c6ec6f1ca3f2ae4ff1f137db91b79c))

## [2.10.1](https://github.com/mavrovde/viafrei-api/compare/v2.10.0...v2.10.1) (2026-12-08)


### Fixed

* a shared collator no longer panics concurrent boards; a read's panic no longer ends the process ([#429](https://github.com/mavrovde/viafrei-api/issues/429)) ([5da118b](https://github.com/mavrovde/viafrei-api/commit/5da118b4a3c0d5417f0cb67ee844d1804e635262))
* **inventory:** the site inventory is exported again from viafrei-web 0.11.0 ([#427](https://github.com/mavrovde/viafrei-api/issues/427)) ([cd5aa8e](https://github.com/mavrovde/viafrei-api/commit/cd5aa8ed1605426726c0b9f96fea888690c3ab51))

## [2.10.0](https://github.com/mavrovde/viafrei-api/compare/v2.9.0...v2.10.0) (2026-12-08)


### Added

* the station OSM ODbL notice, the fuel board's national summary and the stop register's credit ([#424](https://github.com/mavrovde/viafrei-api/issues/424)) ([4441132](https://github.com/mavrovde/viafrei-api/commit/4441132bffdeeeb170e5428bf5a0fd89f8b8fcf5))


### Fixed

* Germany now, the whole country's road conditions and a motorway page's heavy reads are kept off the request path; a jam with no second line no longer fails the timeline ([#426](https://github.com/mavrovde/viafrei-api/issues/426)) ([3549160](https://github.com/mavrovde/viafrei-api/commit/35491608c5a5a3613433957e3f6e5d6025092630))

## [2.9.0](https://github.com/mavrovde/viafrei-api/compare/v2.8.0...v2.9.0) (2026-12-07)


### Added

* **places:** the place cards in one read, GET /v1/place-cards ([#416](https://github.com/mavrovde/viafrei-api/issues/416)) ([a48a3b9](https://github.com/mavrovde/viafrei-api/commit/a48a3b9bdfa8ffeb8153c64be5d3ea9ea5806b1b))

## [2.8.0](https://github.com/mavrovde/viafrei-api/compare/v2.7.1...v2.8.0) (2026-12-07)


### Added

* **fuel:** the site's national fuel board, GET /v1/fuel/board ([#414](https://github.com/mavrovde/viafrei-api/issues/414)) ([5004b06](https://github.com/mavrovde/viafrei-api/commit/5004b060d22c0c03b528c6a12879426e7df3f84b))
* site reads, release 2 (parking twins and bays, road lorry block, stop-board facilities, nearby motorways) ([#413](https://github.com/mavrovde/viafrei-api/issues/413)) ([d25536f](https://github.com/mavrovde/viafrei-api/commit/d25536f977c14796820217f19b09e63c38673326))

## [2.7.1](https://github.com/mavrovde/viafrei-api/compare/v2.7.0...v2.7.1) (2026-12-07)


### Fixed

* **mutation:** hung roads mutants end at 10 s and the full run is 24 shards ([#411](https://github.com/mavrovde/viafrei-api/issues/411)) ([7d08bdb](https://github.com/mavrovde/viafrei-api/commit/7d08bdbd0c742e293392f69fcc73b0502605fc77))

## [2.7.0](https://github.com/mavrovde/viafrei-api/compare/v2.6.0...v2.7.0) (2026-12-07)


### Added

* the website's motorway, exit and zone reads — along parts, exit ways, zone words on viafrei-database 0.12.0 ([#408](https://github.com/mavrovde/viafrei-api/issues/408)) ([713f416](https://github.com/mavrovde/viafrei-api/commit/713f416dd73b60f5be63b01d896e4abf5f5122bd))


### Fixed

* **release:** the site inventory is exported from viafrei-web 0.8.1 and its tiles are served ([#410](https://github.com/mavrovde/viafrei-api/issues/410)) ([adcd075](https://github.com/mavrovde/viafrei-api/commit/adcd0758538043dac69a6168d1aabe8fa17c3bd9))

## [2.6.0](https://github.com/mavrovde/viafrei-api/compare/v2.5.4...v2.6.0) (2026-12-05)


### Added

* **map:** motorway lines and states by hour, rail stations and weather districts for the live map ([#110](https://github.com/mavrovde/viafrei-api/issues/110), [#336](https://github.com/mavrovde/viafrei-api/issues/336)) ([#405](https://github.com/mavrovde/viafrei-api/issues/405)) ([72605aa](https://github.com/mavrovde/viafrei-api/commit/72605aa4b46b1ffb6cd22e8b1f7ab6a7b3b919b7))

## [2.5.4](https://github.com/mavrovde/viafrei-api/compare/v2.5.3...v2.5.4) (2026-12-05)


### Changed

* the motorway catalogue, service alerts and provenance answer from kept reads; keepers share read slots; charging addresses in one read ([#402](https://github.com/mavrovde/viafrei-api/issues/402)) ([#403](https://github.com/mavrovde/viafrei-api/issues/403)) ([2b45a9a](https://github.com/mavrovde/viafrei-api/commit/2b45a9a030b5d0ab90dc7ed4680d3788e70e500d))

## [2.5.3](https://github.com/mavrovde/viafrei-api/compare/v2.5.2...v2.5.3) (2026-12-04)


### Fixed

* **release:** the site inventory is exported from viafrei-web 0.4.0, so the release run's inventory age passes ([#399](https://github.com/mavrovde/viafrei-api/issues/399)) ([37ddf3c](https://github.com/mavrovde/viafrei-api/commit/37ddf3ce670a05326c08814b17be3e70048684bd))

## [2.5.2](https://github.com/mavrovde/viafrei-api/compare/v2.5.1...v2.5.2) (2026-12-04)


### Fixed

* **location:** name the nearest Gemeinde within 50 km, as the site does, read nearest-first ([#391](https://github.com/mavrovde/viafrei-api/issues/391)) ([#398](https://github.com/mavrovde/viafrei-api/issues/398)) ([0d9c899](https://github.com/mavrovde/viafrei-api/commit/0d9c89944f35d44b257d1a77e919791e4ae1383e))
* **release:** the docs deploy finds exactly one site artifact, on a first run and on a re-run ([#393](https://github.com/mavrovde/viafrei-api/issues/393)) ([f076a56](https://github.com/mavrovde/viafrei-api/commit/f076a56b0d777a103a7b33864d10c78c6949f482))


### Build and CI

* **deps:** bump ws ([#394](https://github.com/mavrovde/viafrei-api/issues/394)) ([fb92bab](https://github.com/mavrovde/viafrei-api/commit/fb92bababa6b6a733d767625c4611794a44819b1))

## [2.5.1](https://github.com/mavrovde/viafrei-api/compare/v2.5.0...v2.5.1) (2026-12-04)


### Fixed

* **catalogue:** the exit list follows the site's rule: a two-hour window, in force, filed by title, placed as the site places it ([#357](https://github.com/mavrovde/viafrei-api/issues/357)) ([#389](https://github.com/mavrovde/viafrei-api/issues/389)) ([187c11c](https://github.com/mavrovde/viafrei-api/commit/187c11c03fc0c91ff07d5cddbf929cb183fa581b))
* **release:** the site inventory is exported from viafrei-web 0.3.5, so the release run's inventory age passes ([#387](https://github.com/mavrovde/viafrei-api/issues/387)) ([ec419ce](https://github.com/mavrovde/viafrei-api/commit/ec419ce0ee09eb9c2d15ecbf2fedcdf359a6cd83))

## [2.5.0](https://github.com/mavrovde/viafrei-api/compare/v2.4.1...v2.5.0) (2026-12-04)


### Added

* **places:** a city district's GeoNames id (PlaceItem.geonameId), so search can link the district's home page ([#363](https://github.com/mavrovde/viafrei-api/issues/363)) ([#381](https://github.com/mavrovde/viafrei-api/issues/381)) ([b5a0c3d](https://github.com/mavrovde/viafrei-api/commit/b5a0c3d8c32a8f0bb94cfbb81f50986a596be761))
* **places:** a postcode read, one whole postcode at most one row ([#364](https://github.com/mavrovde/viafrei-api/issues/364)) ([#384](https://github.com/mavrovde/viafrei-api/issues/384)) ([846f10c](https://github.com/mavrovde/viafrei-api/commit/846f10cc7237ab7122fde69dcf069611fafe5c9d))
* **places:** read one city district by its GeoNames id ([#385](https://github.com/mavrovde/viafrei-api/issues/385)) ([#386](https://github.com/mavrovde/viafrei-api/issues/386)) ([d317ea6](https://github.com/mavrovde/viafrei-api/commit/d317ea6a9ffe0f68874b41a4d177794dc4183d5f))


### Fixed

* **roads:** a Land's window ahead reads the motorway planning families and lists their plans as works ([#382](https://github.com/mavrovde/viafrei-api/issues/382)) ([#383](https://github.com/mavrovde/viafrei-api/issues/383)) ([ecee25e](https://github.com/mavrovde/viafrei-api/commit/ecee25e5b556d2656333f31d71ad8c98e7edb5d8))


### Changed

* **catalogue:** the exit catalogue is answered from a kept read, warmed by the start lap ([#357](https://github.com/mavrovde/viafrei-api/issues/357)) ([#379](https://github.com/mavrovde/viafrei-api/issues/379)) ([415f1bd](https://github.com/mavrovde/viafrei-api/commit/415f1bd85d9ab51fa5cb719cdc36b606a079dd3e))

## [2.4.1](https://github.com/mavrovde/viafrei-api/compare/v2.4.0...v2.4.1) (2026-12-04)


### Fixed

* **release:** the site inventory is exported from viafrei-web 0.3.4, so the release run's inventory age passes ([#377](https://github.com/mavrovde/viafrei-api/issues/377)) ([c1642f5](https://github.com/mavrovde/viafrei-api/commit/c1642f5835452accd675ba0d2e75105d4c22446f))

## [2.4.0](https://github.com/mavrovde/viafrei-api/compare/v2.3.0...v2.4.0) (2026-12-04)


### Added

* **states:** a Land's own affected stations and its works starting in a window ([#375](https://github.com/mavrovde/viafrei-api/issues/375)) ([ebec4c8](https://github.com/mavrovde/viafrei-api/commit/ebec4c88bc5c61ea7e356f8ebb36e5e700fa2e94))

## [2.3.0](https://github.com/mavrovde/viafrei-api/compare/v2.2.4...v2.3.0) (2026-12-03)


### Added

* **states:** the Land page's map extent and its hour-by-hour jam strip ([#367](https://github.com/mavrovde/viafrei-api/issues/367), [#368](https://github.com/mavrovde/viafrei-api/issues/368)) ([#372](https://github.com/mavrovde/viafrei-api/issues/372)) ([51877f7](https://github.com/mavrovde/viafrei-api/commit/51877f7f8169a5c42131fa7e0ac81303167fe9df))


### Fixed

* **store:** the start lap waits for a kept read the keeper's step has in flight ([#365](https://github.com/mavrovde/viafrei-api/issues/365)) ([#373](https://github.com/mavrovde/viafrei-api/issues/373)) ([6568e72](https://github.com/mavrovde/viafrei-api/commit/6568e72d54b035709643c1889b2de53c96672704))

## [2.2.4](https://github.com/mavrovde/viafrei-api/compare/v2.2.3...v2.2.4) (2026-12-03)


### Changed

* the site slow reads kept off the request path, per audience, with a start lap ([#365](https://github.com/mavrovde/viafrei-api/issues/365)) ([#366](https://github.com/mavrovde/viafrei-api/issues/366)) ([71fe49a](https://github.com/mavrovde/viafrei-api/commit/71fe49aad17c0b7396a5a00e1937e7330d330261))

## [2.2.3](https://github.com/mavrovde/viafrei-api/compare/v2.2.2...v2.2.3) (2026-12-03)


2.2.2 was tagged but never published: its release run stopped at the site inventory's age check, which #361 fixes. 2.2.3 is the first published release carrying 2.2.2's changes (#358, #359), listed under 2.2.2 below.

### Fixed

* **release:** the site inventory is exported from viafrei-web 0.3.3, so the release run's inventory age passes ([#361](https://github.com/mavrovde/viafrei-api/issues/361)) ([91e6346](https://github.com/mavrovde/viafrei-api/commit/91e63463c07401ca9ed6277e2e9d9e1462a70f7e))

## [2.2.2](https://github.com/mavrovde/viafrei-api/compare/v2.2.1...v2.2.2) (2026-12-03)


### Fixed

* **catalogue:** the motorway list is the platform's whole register; a road only the location-code list holds is credited to that list ([#358](https://github.com/mavrovde/viafrei-api/issues/358)) ([6dd179c](https://github.com/mavrovde/viafrei-api/commit/6dd179c86e9c3891e295e9afc73f9616b0e04be9))


### Changed

* **catalogue:** the exit list reads its facility licence sets once per read and each facility's point once ([#357](https://github.com/mavrovde/viafrei-api/issues/357)) ([#359](https://github.com/mavrovde/viafrei-api/issues/359)) ([242ff3a](https://github.com/mavrovde/viafrei-api/commit/242ff3a394c69f6543d5e22ccaff698dc7434ec2))

## [2.2.1](https://github.com/mavrovde/viafrei-api/compare/v2.2.0...v2.2.1) (2026-12-03)


### Fixed

* **roads:** the chain walk's loop condition holds no logical operator, so no mutant of it can hang the release ([#355](https://github.com/mavrovde/viafrei-api/issues/355)) ([73d70d7](https://github.com/mavrovde/viafrei-api/commit/73d70d7e5bc1c7a93b36acac47204c8cfd061741))

## [2.2.0](https://github.com/mavrovde/viafrei-api/compare/v2.1.4...v2.2.0) (2026-12-02)


### Added

* **auth:** the site's own key and quota, and the site and ops scopes ([#343](https://github.com/mavrovde/viafrei-api/issues/343)) ([bd54e54](https://github.com/mavrovde/viafrei-api/commit/bd54e54fb39d6d6d06ecfeaa14e4837611dae987))
* **site:** motorway crossings and road weather, Land facts, place and catalogue reads for the site (groups 3 and 4) ([#352](https://github.com/mavrovde/viafrei-api/issues/352)) ([5279a6a](https://github.com/mavrovde/viafrei-api/commit/5279a6a254514da0cfbaa943ef44282fed3e64fe))
* **site:** roads, places and stations for the site (groups 1 and 2) ([#351](https://github.com/mavrovde/viafrei-api/issues/351)) ([a91f414](https://github.com/mavrovde/viafrei-api/commit/a91f41484b78167f6af0fc4a48dda641191e54b0))
* **site:** speed cameras, car parks and charging along a motorway ([#354](https://github.com/mavrovde/viafrei-api/issues/354)) ([384b283](https://github.com/mavrovde/viafrei-api/commit/384b283915dfbdbeac573652e099cfcb4b2febca))
* the site's fields and parameters, batch 1, and fuel for the site key ([#348](https://github.com/mavrovde/viafrei-api/issues/348)) ([f72304d](https://github.com/mavrovde/viafrei-api/commit/f72304d996ec1b4ae4e809e7ff4ba53bd289f074))


### Dependencies

* CodeQL 4.39.4 together, Sonar 8.5.1, Scorecard 2.6.0, huma 2.41.0 ([#341](https://github.com/mavrovde/viafrei-api/issues/341)) ([71289e7](https://github.com/mavrovde/viafrei-api/commit/71289e7960baa8486af30c919200d34449f33051))

## [2.1.4](https://github.com/mavrovde/viafrei-api/compare/v2.1.3...v2.1.4) (2026-11-30)


### Fixed

* **refresh:** a position is resolved before the subject is checked against the live registry ([#326](https://github.com/mavrovde/viafrei-api/issues/326)) ([b6b0e42](https://github.com/mavrovde/viafrei-api/commit/b6b0e42eb9e0abd98ea61eae645723c1b00f978f))

## [2.1.3](https://github.com/mavrovde/viafrei-api/compare/v2.1.2...v2.1.3) (2026-11-30)


### Fixed

* **roads:** a window ahead reads the planned works of the road's class, and a place reads its city roadworks ([#324](https://github.com/mavrovde/viafrei-api/issues/324)) ([4c13e6d](https://github.com/mavrovde/viafrei-api/commit/4c13e6d4748ab24610ccd70f957a2a51b5fea831))

## [2.1.2](https://github.com/mavrovde/viafrei-api/compare/v2.1.1...v2.1.2) (2026-11-30)


### Fixed

* a fresh ask joins the newest tied settle by numeric id; the refresh and opaque tests wait on events under load ([#322](https://github.com/mavrovde/viafrei-api/issues/322)) ([de70ac0](https://github.com/mavrovde/viafrei-api/commit/de70ac05afff9938d49f097ad14c4928215a52a3))
* motorway conditions read the register twice, not three times; road-wide figures and a parking scope; pharmacy and cash_machine needs ([#320](https://github.com/mavrovde/viafrei-api/issues/320)) ([280eab2](https://github.com/mavrovde/viafrei-api/commit/280eab2ee8823305a26359cb24ab002741792802))
* **store:** pooled connections live 12 hours, so the charging reads settle on their generic plans ([#323](https://github.com/mavrovde/viafrei-api/issues/323)) ([b80a837](https://github.com/mavrovde/viafrei-api/commit/b80a837ae07f0d7937076cb8131a1f9bc43abe8f))

## [2.1.1](https://github.com/mavrovde/viafrei-api/compare/v2.1.0...v2.1.1) (2026-11-29)


### Fixed

* mcp line release, the API side ([#314](https://github.com/mavrovde/viafrei-api/issues/314)) ([6617171](https://github.com/mavrovde/viafrei-api/commit/661717155edf582451194564453342a5d9fbd0e5))
* **meta:** asOf over what charging, places and stations read live; Leipzig trams tested now and tomorrow ([#316](https://github.com/mavrovde/viafrei-api/issues/316)) ([c8d9303](https://github.com/mavrovde/viafrei-api/commit/c8d93033c32f9057055c17ae82b37d1430e43ff4))

## [2.1.0](https://github.com/mavrovde/viafrei-api/compare/v2.0.7...v2.1.0) (2026-11-27)


### Added

* **places:** a city district answers as a locality of its municipality, with partOf, its Kreis and population; its kind changes from municipality to locality, so a kind=municipality filter no longer returns city districts ([#307](https://github.com/mavrovde/viafrei-api/issues/307)) ([e7a8d93](https://github.com/mavrovde/viafrei-api/commit/e7a8d93f6958fa73a25890369cc471d887ab5e82))


### Fixed

* **pois:** around a position the POI search lists the nearest first; without one it keeps the name order ([#309](https://github.com/mavrovde/viafrei-api/issues/309)) ([e7a8d93](https://github.com/mavrovde/viafrei-api/commit/e7a8d93f6958fa73a25890369cc471d887ab5e82))
* **release:** the notes say Breaking API changes only when oasdiff reports one; an empty or unreadable result fails ([#310](https://github.com/mavrovde/viafrei-api/issues/310)) ([e7a8d93](https://github.com/mavrovde/viafrei-api/commit/e7a8d93f6958fa73a25890369cc471d887ab5e82))
* **roads:** the lamp counts an Autobahn closure only while it is in force; a ramp-only closure gives amber ([#304](https://github.com/mavrovde/viafrei-api/issues/304)) ([e7a8d93](https://github.com/mavrovde/viafrei-api/commit/e7a8d93f6958fa73a25890369cc471d887ab5e82))

## [2.0.7](https://github.com/mavrovde/viafrei-api/compare/v2.0.6...v2.0.7) (2026-11-27)


### Fixed

* the 100-question round's API faults - watches, punctuality, boards, asOf, Land areas, webcams ([#302](https://github.com/mavrovde/viafrei-api/issues/302)) ([63f90de](https://github.com/mavrovde/viafrei-api/commit/63f90de801521809192052955cb78841561715a8))

## [2.0.6](https://github.com/mavrovde/viafrei-api/compare/v2.0.5...v2.0.6) (2026-11-27)


### Fixed

* **release:** the API no longer reads the MCP server or the npm package viafrei ([#295](https://github.com/mavrovde/viafrei-api/issues/295)) ([33c0652](https://github.com/mavrovde/viafrei-api/commit/33c0652b4ae17add14c7a75371ecdeb6783ab273))

## [2.0.5](https://github.com/mavrovde/viafrei-api/compare/v2.0.4...v2.0.5) (2026-11-27)


### Fixed

* release 2.0.5 - place resolve candidate read by index, motorway plan texts decompress each payload once ([#292](https://github.com/mavrovde/viafrei-api/issues/292)) ([8b55983](https://github.com/mavrovde/viafrei-api/commit/8b55983ceb9f3d10c1132c021a1b7a2f3406ccbb))

## [2.0.4](https://github.com/mavrovde/viafrei-api/compare/v2.0.3...v2.0.4) (2026-11-27)


### Fixed

* release 2.0.4 - station and place search order, nearby OSM fuel, motorway list read once, HEAD/Allow/empty values, service operations and keyed limits ([#288](https://github.com/mavrovde/viafrei-api/issues/288)) ([e896981](https://github.com/mavrovde/viafrei-api/commit/e89698146bba8e6f32bc4709c78c60ea99c06b5e))

## [2.0.3](https://github.com/mavrovde/viafrei-api/compare/v2.0.2...v2.0.3) (2026-11-26)


### Fixed

* road situation ids, register stations in the place search, release pipeline in four jobs ([#286](https://github.com/mavrovde/viafrei-api/issues/286)) ([262ab83](https://github.com/mavrovde/viafrei-api/commit/262ab835027f0dd2af2b3e8e2ce356712f3d9a60))

## [2.0.2](https://github.com/mavrovde/viafrei-api/compare/v2.0.1...v2.0.2) (2026-11-26)


### Changed

* **store:** affected stations join each stop on its own id, so the stop and its modes are read by index ([#281](https://github.com/mavrovde/viafrei-api/issues/281)) ([dfbd940](https://github.com/mavrovde/viafrei-api/commit/dfbd94067d6718cec1e48531d2242e990baa0f7c))

## [2.0.1](https://github.com/mavrovde/viafrei-api/compare/v2.0.0...v2.0.1) (2026-11-26)


### Fixed

* national, motorway and location reads inside the deadline; meta.language, English warning events, OSM freshness, river station names ([#275](https://github.com/mavrovde/viafrei-api/issues/275)) ([567ea45](https://github.com/mavrovde/viafrei-api/commit/567ea45c6a3b898bcc90186f3dd45add324a58f0))
* affected stations inside the deadline: each station ref is probed on its departure-time index, grouped by byte order ([#262](https://github.com/mavrovde/viafrei-api/issues/262))
* the request log line also carries admissionWaitMs, storageMs (permit-held time, summed over the request's reads) and cutStatement, the named statement a deadline or its statement timeout cut ([#277](https://github.com/mavrovde/viafrei-api/issues/277))

## [2.0.0](https://github.com/mavrovde/viafrei-api/compare/v1.2.2...v2.0.0) (2026-11-26)


### ⚠ BREAKING CHANGES

* GET /v1/stations/{stationId}/page answers 404 not-found for an id that names no station, where it answered 200 with data null.
* GET /v1/stations/{stationId}/page answers a page for a listStations stop that DB's station register does not hold; `data.pageUrl` and the header's `slug` and `stationNo` may now be null (pageUrl is the nested stop URL of the nearest station page that lists the stop, null when none does).

### Fixed

* boards, motorway parking and affected stations inside the deadline; station page 404 and pages for stops outside the register ([#271](https://github.com/mavrovde/viafrei-api/issues/271)) ([030b546](https://github.com/mavrovde/viafrei-api/commit/030b5468b674744c6b9a9781ca5f1503b6990716))

## [1.2.2](https://github.com/mavrovde/viafrei-api/compare/v1.2.1...v1.2.2) (2026-11-26)


### Fixed

* **release:** the API pins no live refresher release; the two meet only in the database ([#258](https://github.com/mavrovde/viafrei-api/issues/258)) ([12dc896](https://github.com/mavrovde/viafrei-api/commit/12dc896bbaf80d0fa05ed8d2d140c882741b543e))


### Build and CI

* every job's timeout-minutes is 30, the owner's cap for this repository ([#259](https://github.com/mavrovde/viafrei-api/issues/259)) ([ea71996](https://github.com/mavrovde/viafrei-api/commit/ea71996ac1bee0237e2b3e4f6bd44af9a7967884))

## [1.2.1](https://github.com/mavrovde/viafrei-api/compare/v1.2.0...v1.2.1) (2026-11-26)


### Fixed

* **mutation:** the full run is cut into cost-balanced units over 20 shards, so the place resolver fits the 15-minute job cap ([#254](https://github.com/mavrovde/viafrei-api/issues/254)) ([940726d](https://github.com/mavrovde/viafrei-api/commit/940726da977b1e8e421f4d547f3e5a83bafbb7d2))


### Build and CI

* every job's ceiling is 30 minutes, and the mutation shards may use it ([#256](https://github.com/mavrovde/viafrei-api/issues/256)) ([6c44bf0](https://github.com/mavrovde/viafrei-api/commit/6c44bf01ad1e1c810a8a1d9d4f064f05650d898e))

## [1.2.0](https://github.com/mavrovde/viafrei-api/compare/v1.1.4...v1.2.0) (2026-11-26)


### Added

* the MCP change list - every answer today's MCP server gives, from the API alone ([#247](https://github.com/mavrovde/viafrei-api/issues/247)) ([63d098b](https://github.com/mavrovde/viafrei-api/commit/63d098be7780fb1fcf1f124b5c1e95cda533991c))


### Fixed

* confirmed-unchanged data reads as current; weather warnings carry the issuer's text ([#222](https://github.com/mavrovde/viafrei-api/issues/222) items 5, 2 part) ([#224](https://github.com/mavrovde/viafrei-api/issues/224)) ([2bb8198](https://github.com/mavrovde/viafrei-api/commit/2bb8198461dadc12534775734c020fac0f02b129))
* **load:** the load stack makes the coming week's partitions, as pgtest does, so a fresh connection's plans no longer shed requests after a repair ([#251](https://github.com/mavrovde/viafrei-api/issues/251)) ([3ac8756](https://github.com/mavrovde/viafrei-api/commit/3ac87561cc4b0d01120996d96d488ff89f8212a2))


### Dependencies

* bump golang.org/x/text from 0.43.0 to 0.44.0 ([#199](https://github.com/mavrovde/viafrei-api/issues/199)) ([14384ba](https://github.com/mavrovde/viafrei-api/commit/14384bacde9d96022495aedb49ecc5e2baad5104))

## [1.1.4](https://github.com/mavrovde/viafrei-api/compare/v1.1.3...v1.1.4) (2026-11-24)


### Fixed

* **store:** station code lookup narrows the stop id over the (key, id) index ([#223](https://github.com/mavrovde/viafrei-api/issues/223)) ([7e3b10e](https://github.com/mavrovde/viafrei-api/commit/7e3b10e6b708b55ffe9422eab5024d5571470d92))

## [1.1.3](https://github.com/mavrovde/viafrei-api/compare/v1.1.2...v1.1.3) (2026-11-24)


### Fixed

* **admission:** only answered reads count towards the wait estimate; the load runner's lock lasts its scenario ([#219](https://github.com/mavrovde/viafrei-api/issues/219)) ([daa6b4c](https://github.com/mavrovde/viafrei-api/commit/daa6b4c6722554669700be00930b8b4651167d56))
* **serve:** bind both listeners before serving, so /healthz never answers while the public address refuses ([#220](https://github.com/mavrovde/viafrei-api/issues/220)) ([748f0dc](https://github.com/mavrovde/viafrei-api/commit/748f0dcff67f35bf4ee2565932013da70f2203f2)), closes [#216](https://github.com/mavrovde/viafrei-api/issues/216)
* the 1.1.2 station, board and facility faults; every statement on its cached plan ([#214](https://github.com/mavrovde/viafrei-api/issues/214)) ([2d57436](https://github.com/mavrovde/viafrei-api/commit/2d574364a1f041de41df223d4f6767c129ba92ac))


### Dependencies

* bump github.com/andybalholm/brotli from 1.2.8 to 1.3.0 ([#202](https://github.com/mavrovde/viafrei-api/issues/202)) ([d63ff5f](https://github.com/mavrovde/viafrei-api/commit/d63ff5f9bdee9367537060347df3366e3af32056))
* bump github.com/moby/moby/api from 1.56.1 to 1.57.0 ([#200](https://github.com/mavrovde/viafrei-api/issues/200)) ([a6d5762](https://github.com/mavrovde/viafrei-api/commit/a6d576280330e4bf42c40ff72c31839e1465728f))


### Build and CI

* bump SonarSource/sonarqube-scan-action from 8.4.1 to 8.5.0 ([#201](https://github.com/mavrovde/viafrei-api/issues/201)) ([b81a3a6](https://github.com/mavrovde/viafrei-api/commit/b81a3a6d9996f353776ac940868a5f1ce3612d10))

## [1.1.2](https://github.com/mavrovde/viafrei-api/compare/v1.1.1...v1.1.2) (2026-11-24)


### Fixed

* the 1.1.1 production faults — departure boards under the published family, charging ids, freshness off the request path, staged search, Hbf ([#207](https://github.com/mavrovde/viafrei-api/issues/207)) ([39c7d0e](https://github.com/mavrovde/viafrei-api/commit/39c7d0e4cf3ad89f645cea56249d6816598a96dd))


### Dependencies

* bump github.com/jackc/pgx/v5 from 5.12.0 to 5.13.0 ([#197](https://github.com/mavrovde/viafrei-api/issues/197)) ([ad92055](https://github.com/mavrovde/viafrei-api/commit/ad920551ad371f48a13f74a93d518b5466dc1003))


### Build and CI

* bump github/codeql-action/upload-sarif from 4.39.1 to 4.39.3 ([#198](https://github.com/mavrovde/viafrei-api/issues/198)) ([df4fc76](https://github.com/mavrovde/viafrei-api/commit/df4fc76ac2232210355ead7644892ca28906934e))

## [1.1.1](https://github.com/mavrovde/viafrei-api/compare/v1.1.0...v1.1.1) (2026-11-24)


### Fixed

* **deps:** read and write viafrei-database 0.5.1 (schema head 339), beside the live refresher 0.1.1 ([#205](https://github.com/mavrovde/viafrei-api/issues/205)) ([465cfcc](https://github.com/mavrovde/viafrei-api/commit/465cfcc3534c901cbbf4ffdb9fad65b9132fc335))

## [1.1.0](https://github.com/mavrovde/viafrei-api/compare/v1.0.2...v1.1.0) (2026-11-24)


### Added

* **store:** base-table SQL with named, plan-stable statements; no contract views ([#203](https://github.com/mavrovde/viafrei-api/issues/203)) ([2105ef4](https://github.com/mavrovde/viafrei-api/commit/2105ef44f4b575cdba55bc426883c9fc2597c43c))

## [1.0.2](https://github.com/mavrovde/viafrei-api/compare/v1.0.1...v1.0.2) (2026-11-23)


### Fixed

* **release:** publish the draft and mark it latest in one call (GitHub refuses latest on a draft) ([#189](https://github.com/mavrovde/viafrei-api/issues/189)) ([f4746cf](https://github.com/mavrovde/viafrei-api/commit/f4746cf21ee4fa7cefcf202e7180f601b23af44e))

## [1.0.1](https://github.com/mavrovde/viafrei-api/compare/v1.0.0...v1.0.1) (2026-11-23)


### Fixed

* **release:** the inventory follows the MCP server's release, and routes.tsv is frozen ([#186](https://github.com/mavrovde/viafrei-api/issues/186)) ([13354a4](https://github.com/mavrovde/viafrei-api/commit/13354a409b6b56e99588e27cfdb249096db78e16))

## [1.0.0](https://github.com/mavrovde/viafrei-api/compare/v0.4.0...v1.0.0) (2026-11-23)


### Added

* 0.5.0 parity, the API-only units of the MCP gap ([#177](https://github.com/mavrovde/viafrei-api/issues/177)) ([6185d31](https://github.com/mavrovde/viafrei-api/commit/6185d3124488da82790c4c1f9cfd979ce6466c4d))


### Fixed

* **accessstore:** an ask is registered before it starts the settle listener ([#172](https://github.com/mavrovde/viafrei-api/issues/172)) ([7e44453](https://github.com/mavrovde/viafrei-api/commit/7e44453e53b7ebf2f32b0bc0e5b9ee514b83f442))
* **docs:** the contrast reads restyle the page once per run, not once per element ([#182](https://github.com/mavrovde/viafrei-api/issues/182)) ([8f90860](https://github.com/mavrovde/viafrei-api/commit/8f90860e64aac4d2bdbed7177e44455280c46e28))
* **docs:** the portal passes the 1.0.0 manual accessibility pass, held by a runner on every page ([#184](https://github.com/mavrovde/viafrei-api/issues/184)) ([517f14e](https://github.com/mavrovde/viafrei-api/commit/517f14ea57beb5c991640010cc86f27acb96d379))
* **openapi:** the document is marshalled once, and repeated headers are defined once (TST-012) ([#175](https://github.com/mavrovde/viafrei-api/issues/175)) ([08747c9](https://github.com/mavrovde/viafrei-api/commit/08747c9b21b8a0f5cd1851c7052b107dd48bb5b6))


### Build and CI

* **mutation:** a scope row that names its files mutates only those files; every job ends within 15 minutes ([#173](https://github.com/mavrovde/viafrei-api/issues/173)) ([2382881](https://github.com/mavrovde/viafrei-api/commit/2382881499ad65d7941f95cd6c6b9c2e16f0bfd8))

## [0.4.0](https://github.com/mavrovde/viafrei-api/compare/v0.3.2...v0.4.0) (2026-11-22)


### ⚠ BREAKING CHANGES

* data.warnings[].level in GET /v1/watch and GET /v1/weather-risk may now be 0, a DWD advance notice (Vorabinformation Unwetter); a client must accept levels 0 to 4.

### Added

* the MCP line's answers: fixed clock, filled credits, weather advance notices, road counts, charging circle and a service key's admission share ([#166](https://github.com/mavrovde/viafrei-api/issues/166)) ([9ab56d6](https://github.com/mavrovde/viafrei-api/commit/9ab56d69dce6ddb772826fe10feb3c4c5c647c03))


### Fixed

* **energy:** the nearest charging sites kept at the limit are the site's, by the sphere distance, then family and origin key ([#161](https://github.com/mavrovde/viafrei-api/issues/161)) ([fe2b53d](https://github.com/mavrovde/viafrei-api/commit/fe2b53d3f88b0fc771362fb427dd7d4121ad2656))
* **params:** NaN and the infinities are refused wherever a float is parsed, with a 400 naming the parameter ([#158](https://github.com/mavrovde/viafrei-api/issues/158)) ([15f0cf8](https://github.com/mavrovde/viafrei-api/commit/15f0cf8c3bcdc665b3563a46c3db714e60ccdaf3))
* **states:** every Land or region key parameter takes the sixteen Länder, 01 to 16 ([#159](https://github.com/mavrovde/viafrei-api/issues/159)) ([6e3ab15](https://github.com/mavrovde/viafrei-api/commit/6e3ab15de5a0e3ef01113f990cdc1206e1e86fe7))


### Build and CI

* CodeQL init and analyze 4.39.3 together, Sonar scan action 8.4.1 ([#157](https://github.com/mavrovde/viafrei-api/issues/157)) ([8e66828](https://github.com/mavrovde/viafrei-api/commit/8e668281ce853aa3c8fbf9cc0dc92f8e7a351428))

## [0.3.2](https://github.com/mavrovde/viafrei-api/compare/v0.3.1...v0.3.2) (2026-11-18)


### Fixed

* **places:** SectorWedges counts its arc steps with a range, so the release mutation run cannot loop without end ([#145](https://github.com/mavrovde/viafrei-api/issues/145)) ([316c594](https://github.com/mavrovde/viafrei-api/commit/316c59469660286d53b5f15cb8368d4a75b86bad))

## [0.3.1](https://github.com/mavrovde/viafrei-api/compare/v0.3.0...v0.3.1) (2026-11-18)


### Changed

* every operation within its latency budget ([#141](https://github.com/mavrovde/viafrei-api/issues/141)), a cold road snapshot never blocks, TST-012 held ([#143](https://github.com/mavrovde/viafrei-api/issues/143)) ([b491eb6](https://github.com/mavrovde/viafrei-api/commit/b491eb6f28d84284e9b6e371236a8f640532d5b3))


### Build and CI

* mutation testing in 4 parallel shards, once per release before publish, never per pull request ([#139](https://github.com/mavrovde/viafrei-api/issues/139)) ([e4a6214](https://github.com/mavrovde/viafrei-api/commit/e4a621403f5adfd5028be23ee81cae407b7c715b))

## [0.3.0](https://github.com/mavrovde/viafrei-api/compare/v0.2.1...v0.3.0) (2026-11-18)


### ⚠ BREAKING CHANGES

* release candidates and builds of main publish no image; verify release images with the narrowed identity regexp in docs/container.md.
* the API needs viafrei-database 0.3.3 or later (schema head 316): it reads the 0.3 read contract and migration 0316's lookups; it runs no DDL itself.

### Added

* **auth:** API keys and the licence gate ([#7](https://github.com/mavrovde/viafrei-api/issues/7)) ([#60](https://github.com/mavrovde/viafrei-api/issues/60)) ([b328629](https://github.com/mavrovde/viafrei-api/commit/b328629b8d4fda066d923a8bf5d27cf73e9d22ab))
* **cache:** serve stored answers with served_stale while storage is down ([#79](https://github.com/mavrovde/viafrei-api/issues/79)) ([#89](https://github.com/mavrovde/viafrei-api/issues/89)) ([a68e955](https://github.com/mavrovde/viafrei-api/commit/a68e955e74e91185be1d2a750c63d9839879f442))
* **console:** owner console for keys with passkey sign-in on a loopback admin listener ([#74](https://github.com/mavrovde/viafrei-api/issues/74)) ([06b84d8](https://github.com/mavrovde/viafrei-api/commit/06b84d8e6aa79b942eecb1b4a4bfa4936f1bdc25)), closes [#61](https://github.com/mavrovde/viafrei-api/issues/61)
* contract 0.3, serve everything the site and the MCP server ask for ([#137](https://github.com/mavrovde/viafrei-api/issues/137)) ([e628721](https://github.com/mavrovde/viafrei-api/commit/e6287212b7f347a3c8e78d9a55ba428abf88bf89))
* **endpoints:** charging and parking near a position, and a composed place overview ([#64](https://github.com/mavrovde/viafrei-api/issues/64)) ([4d18138](https://github.com/mavrovde/viafrei-api/commit/4d1813840bbbe05c482cc1c5baa817032c85df0c)), closes [#10](https://github.com/mavrovde/viafrei-api/issues/10)
* **limits:** rate limits, quotas, priority tiers, load shedding and usage meter ([#65](https://github.com/mavrovde/viafrei-api/issues/65)) ([fa1f49f](https://github.com/mavrovde/viafrei-api/commit/fa1f49f0049c53765d0bdbf91ecce2bf88ef55c7))
* **load:** each run writes its figures; the nightly run on main is compared with the previous one (TST-021) ([#86](https://github.com/mavrovde/viafrei-api/issues/86)) ([ffb3c0a](https://github.com/mavrovde/viafrei-api/commit/ffb3c0a05a48ef28b7326cbfc6a04294be725c3f))
* **perf:** latency budgets, conditional requests, a result cache and plan checks ([#77](https://github.com/mavrovde/viafrei-api/issues/77)) ([9c572bd](https://github.com/mavrovde/viafrei-api/commit/9c572bd182494d24b8103c412c343721443838ce))
* **release:** version sync with the ViaFrei platform, /v1/meta reports the platform version ([#6](https://github.com/mavrovde/viafrei-api/issues/6)) ([#58](https://github.com/mavrovde/viafrei-api/issues/58)) ([15101fd](https://github.com/mavrovde/viafrei-api/commit/15101fddad33bbc3208fed9aa3ee3bb08661308c))
* **roads:** road conditions on a motorway, near a position and by id ([#71](https://github.com/mavrovde/viafrei-api/issues/71)) ([e99fbad](https://github.com/mavrovde/viafrei-api/commit/e99fbadeb10b2bdddfda1b9591825172b7620da1))
* **store:** a circuit breaker in front of storage (NFR-RES-002) ([#84](https://github.com/mavrovde/viafrei-api/issues/84)) ([86abfa9](https://github.com/mavrovde/viafrei-api/commit/86abfa92958f5569d0ebb85ea8503ed1997ae176))
* **store:** share the storage concurrency budget with the other readers of the store ([#69](https://github.com/mavrovde/viafrei-api/issues/69)) ([a5fc447](https://github.com/mavrovde/viafrei-api/commit/a5fc447803daee57a78f0c68cd88ba6a3fa68a6a)), closes [#8](https://github.com/mavrovde/viafrei-api/issues/8)
* **weather,rules:** weather warnings at a position and the driving rules on a topic ([#76](https://github.com/mavrovde/viafrei-api/issues/76)) ([23b3f24](https://github.com/mavrovde/viafrei-api/commit/23b3f24c8f08b86b8c073a16faab8c9d1c222dde))


### Fixed

* **charging:** a reserved charge point is answered occupied, as the MCP capability answers it ([#18](https://github.com/mavrovde/viafrei-api/issues/18)) ([#87](https://github.com/mavrovde/viafrei-api/issues/87)) ([3b4ad4a](https://github.com/mavrovde/viafrei-api/commit/3b4ad4a978917de9c8109ecc172011c42e4c31eb))
* **charging:** a stale or unknown report is no availability, min_kw limits the listed points, and parity is compared at platform 2.6.8 ([#68](https://github.com/mavrovde/viafrei-api/issues/68)) ([a518283](https://github.com/mavrovde/viafrei-api/commit/a518283bb73983102df2757d5702ba5a34080734)), closes [#10](https://github.com/mavrovde/viafrei-api/issues/10)
* **deps:** build with Go 1.27.4, which fixes GO-2026-6859 in net/http ([#72](https://github.com/mavrovde/viafrei-api/issues/72)) ([81f49bc](https://github.com/mavrovde/viafrei-api/commit/81f49bc1837fb1bdfa30d9dcd1e8d891a6bf6637))
* **docs:** the portal loads nothing from a third party (no Google fonts, Redoc served from the site) ([#83](https://github.com/mavrovde/viafrei-api/issues/83)) ([3b12b8c](https://github.com/mavrovde/viafrei-api/commit/3b12b8cc9226a4edc13926818c9517b6a60eecaa))
* **review:** independent review findings on [#64](https://github.com/mavrovde/viafrei-api/issues/64) and [#66](https://github.com/mavrovde/viafrei-api/issues/66) ([#67](https://github.com/mavrovde/viafrei-api/issues/67)) ([627689c](https://github.com/mavrovde/viafrei-api/commit/627689c6c101502cc961f0e548403d62a8ca3140)), closes [#10](https://github.com/mavrovde/viafrei-api/issues/10) [#18](https://github.com/mavrovde/viafrei-api/issues/18)


### Dependencies

* bump github.com/fxamacker/cbor/v2 from 2.9.6 to 2.10.0 ([#135](https://github.com/mavrovde/viafrei-api/issues/135)) ([8cd9f06](https://github.com/mavrovde/viafrei-api/commit/8cd9f06b146c7363a2eb89aff520c17a1c142ca9))
* bump the testcontainers group across 1 directory with 2 updates ([#133](https://github.com/mavrovde/viafrei-api/issues/133)) ([a70ef78](https://github.com/mavrovde/viafrei-api/commit/a70ef786ec281e3320346b1b9dffb57ab2fd020e))
* keep in step with ViaFrei platform 2.6.12 ([#82](https://github.com/mavrovde/viafrei-api/issues/82)) ([dabb42b](https://github.com/mavrovde/viafrei-api/commit/dabb42b4116bb6f500d0cf8c99ab3b9638b51d93))
* keep in step with ViaFrei platform 2.6.13 ([#90](https://github.com/mavrovde/viafrei-api/issues/90)) ([d9f8073](https://github.com/mavrovde/viafrei-api/commit/d9f80734457a5a8d683fe153105f81cc04fe9752))


### Documentation

* developer portal with guide, recorded examples, attribution rules, error codes and versioning policy ([#70](https://github.com/mavrovde/viafrei-api/issues/70)) ([51deafd](https://github.com/mavrovde/viafrei-api/commit/51deafd7faae33ef3ac213c5b7e0d139970d2159))


### Build and CI

* bump docker/login-action from 4.7.0 to 4.8.0 ([#134](https://github.com/mavrovde/viafrei-api/issues/134)) ([c8829fe](https://github.com/mavrovde/viafrei-api/commit/c8829fe774ca0fefa586bab603e18bb86be97d19))
* bump sigstore/cosign-installer from 4.1.2 to 4.1.3 ([#131](https://github.com/mavrovde/viafrei-api/issues/131)) ([e4deb0c](https://github.com/mavrovde/viafrei-api/commit/e4deb0c085eb143cf9e02ee1a4ea0e3a8c080da4))
* fuzz and load run weekly instead of nightly, platform sync weekly instead of daily; Scorecard and Security no longer run on every push to main (owner: GitHub by minimum) ([#97](https://github.com/mavrovde/viafrei-api/issues/97)) ([9d2b8a0](https://github.com/mavrovde/viafrei-api/commit/9d2b8a09ffa2722754aee0e47a9d187eb26f06e0))
* **mutation:** mutation testing of the domain, access and admission code ([#17](https://github.com/mavrovde/viafrei-api/issues/17)) ([#62](https://github.com/mavrovde/viafrei-api/issues/62)) ([20dcbeb](https://github.com/mavrovde/viafrei-api/commit/20dcbeb3f7439f692846469525960f70a9947279))
* **security:** one tool per kind of check ([#12](https://github.com/mavrovde/viafrei-api/issues/12), [#5](https://github.com/mavrovde/viafrei-api/issues/5)) ([#54](https://github.com/mavrovde/viafrei-api/issues/54)) ([1309955](https://github.com/mavrovde/viafrei-api/commit/1309955749ae2f5d3fe272b71f875adf08a70d25))
* Snyk runs weekly on main and once per release, before publish ([#99](https://github.com/mavrovde/viafrei-api/issues/99)) ([9f83e93](https://github.com/mavrovde/viafrei-api/commit/9f83e93a50719038641a10dd8a9c3744fa4588a0))

### In detail

The API serves what the site and the MCP server answer today, from the read
contract of viafrei-database 0.3.3 (schema head 316). Every operation below is new since 0.2; the parity harness
compares each one with the platform's own answers (bundle 2.6.22).

#### Added

* **access:** `getKey` (the presenting key), `listSources` (the sources a key may read: attribution, licence, freshness), `getPressure` (whether the service is saturated now).
* **places:** `listPlaces`, `getPlaceOverview`, `getPlacesCoverage` (with each kind's newest load), `listAddresses`, `listPois`, `listNearby`, `describeLocation` (with the low-emission zone the position lies in).
* **roads:** `listRoadConditions`, `getRoadSituation`, `listMotorways`, `getMotorwayConditions`, `listMotorwayParking`, `listStateRoadConditions`, `listSpeedCameras` (OpenStreetMap's cameras cut by Gemeinde as the platform cuts them), `listLorryRules`, `getDrivingRules`.
* **energy:** `listFuelOptions`, `getFuelStation`, `listChargingOptions`, `getChargingSite`, `listHydrogenOptions`, `listParkingOptions`, `listParkingBays` (reserved and sensor bays near a position), `listSharingOptions`.
* **transit:** `listStations`, `listStationDepartures` (platform changes as the platform states them), `listStationFacilities`, `listTransitDisruptions`, `listAffectedStations` (read from the contract's station disruption), `listStateServiceAlerts`.
* **weather:** `getWeatherRisk`, `listStateWeatherWarnings`.
* **composed:** `getNationalSummary` (Germany now), `getWatch` (a repeated read of a road, a place, a station, a region, the weather or a charger).
* **live:** `createRefresh` and `getRefresh`, for keys of ViaFrei's own audience: a person's view asks for a refresh of one subject of a live source (`fuel-prices-de` by Gemeinde or point, `train-board-de` by EVA number or station name), keyed by the live source registry's key rules (`refresh.sources_file`); a request stores only the public id its key names: a point is resolved to its Gemeinde's AGS in memory, and one no Gemeinde answers is refused with 400 and nothing recorded; requests are kept 30 days after they were asked, in any state, pruned hourly; ids are decimal and an answer states `reused`; concurrent asks about one subject share one request, a request settled inside the source's freshness window answers at once, and the answer waits up to `refresh.wait` (1.2 s) on one listening connection per instance: 201 settled (`refreshed`, `none_due`, `refused`, `failed`) or 202 `pending` with its place in the queue. `getTrainBoard` serves the boards the live refresher stores. `testkit/fakelive` and `cmd/fakelive` settle refreshes by a script for tests and local runs.
* **motorways:** each motorway of `listMotorways` states its lamp, and the catalogue credits the families its index credits.
* **refreshes:** a motorway anchor is stored as `anchor:<BASt LCL code>` (digits only, at most six); `requested_by` names the own service that asked (`site`, `mcp`, or `dev` for any other own key), never anything about the person.

#### Changed

* **database:** tests, the local stack and CI migrate with the signed viafrei-database 0.3.3 image (`database.pin`, by digest); this repository runs no DDL.
* **live:** the on-demand refreshes are proven with the live refresher's release 0.1.0, pinned by digest, which `make live-e2e` runs against the same database release (0.3.3) before a release.
* **sources:** own keys see unreviewed families listed in `listSources`; other keys do not.
* **freshness:** a family with no fixed interval states `staleAfterS` 9007199254740991 (2^53 − 1, an age no data reaches) and `stale` false, also when its `dataAsOf` is null; the field stays a required integer, as in 0.2.
* **tests:** the performance package (`internal/perf`) runs alone (`-p 1`) after the other integration packages, into its own coverage profile; its budgets are unchanged.

#### Fixed

* **places:** the name fold builds its diacritics chain per call; one chain shared by concurrent requests panicked.
* **roads:** a road the register does not hold answers its situations and what was read, never 404; a weather warning is on a motorway when its area holds one of the road's junctions.
* **http:** `/healthz` and `/readyz` stay on the public listener as deprecated aliases.

## [0.2.1](https://github.com/mavrovde/viafrei-api/compare/v0.2.0...v0.2.1) (2026-11-08)


### Fixed

* **release:** create dist/ before the image is built, so the SBOM step can write its file ([#5](https://github.com/mavrovde/viafrei-api/issues/5)) ([#56](https://github.com/mavrovde/viafrei-api/issues/56)) ([b6ac2fa](https://github.com/mavrovde/viafrei-api/commit/b6ac2facbdd3ce9da390ad50d81086a5f39febcd))

## [0.2.0](https://github.com/mavrovde/viafrei-api/compare/v0.1.0...v0.2.0) (2026-11-08)


### Added

* **container:** distroless multi-arch image and local compose stack ([#25](https://github.com/mavrovde/viafrei-api/issues/25)) ([74ad828](https://github.com/mavrovde/viafrei-api/commit/74ad8285d29397dc5b5c1b0aa2b00b966808ff6a))
* **contract:** the OpenAPI conformance harness, in both directions, and the comparison with the last released document (TEST-003, TEST-004, TST-015) ([#44](https://github.com/mavrovde/viafrei-api/issues/44)) ([a3b6ba0](https://github.com/mavrovde/viafrei-api/commit/a3b6ba0986cf48b7cc1520c67d0948379bbf37fe)), closes [#15](https://github.com/mavrovde/viafrei-api/issues/15)
* **fixtures:** recorded checksums verified on every machine, and the generator held to its own inputs (TST-014) ([#43](https://github.com/mavrovde/viafrei-api/issues/43)) ([f1e0831](https://github.com/mavrovde/viafrei-api/commit/f1e0831d1de66adb2df19bfd59951a1d883ed02d)), closes [#13](https://github.com/mavrovde/viafrei-api/issues/13)
* **fixtures:** seeded synthetic fixture generator ([#24](https://github.com/mavrovde/viafrei-api/issues/24)) ([f220f2d](https://github.com/mavrovde/viafrei-api/commit/f220f2d7ed51761ec02a63903c396e704b6660ca))
* service skeleton and configuration layer ([#23](https://github.com/mavrovde/viafrei-api/issues/23)) ([609bbd1](https://github.com/mavrovde/viafrei-api/commit/609bbd134c2b31acc6a236f444f2e2a22e6e1368))
* **test:** requirement-ID test report and draft completion report ([#28](https://github.com/mavrovde/viafrei-api/issues/28)) ([be43174](https://github.com/mavrovde/viafrei-api/commit/be43174d778b90a115b81cd1b7a5e0e82eeba02f))


### Fixed

* **release:** approve the release pull request's own CI and Security runs instead of dispatching new ones ([#5](https://github.com/mavrovde/viafrei-api/issues/5)) ([#51](https://github.com/mavrovde/viafrei-api/issues/51)) ([6490a62](https://github.com/mavrovde/viafrei-api/commit/6490a62814994023a0e92fc28f2b8249a5692dde))
* **release:** check the repository out before the approval script runs ([#5](https://github.com/mavrovde/viafrei-api/issues/5)) ([#52](https://github.com/mavrovde/viafrei-api/issues/52)) ([3ff0af6](https://github.com/mavrovde/viafrei-api/commit/3ff0af62b30f20a3547b5242a4f1294b35db5b7b))


### Dependencies

* PostgreSQL 18 / PostGIS 3.6 for the dev database and the tests ([#38](https://github.com/mavrovde/viafrei-api/issues/38)) ([459c7fb](https://github.com/mavrovde/viafrei-api/commit/459c7fb4efff944e9010660816fa7bc7f4aaa516))
* validator, yaml, login-action, sonarqube-scan-action and codeql-action bumps (Dependabot [#30](https://github.com/mavrovde/viafrei-api/issues/30)-[#33](https://github.com/mavrovde/viafrei-api/issues/33), [#36](https://github.com/mavrovde/viafrei-api/issues/36), [#37](https://github.com/mavrovde/viafrei-api/issues/37), [#39](https://github.com/mavrovde/viafrei-api/issues/39)) ([#40](https://github.com/mavrovde/viafrei-api/issues/40)) ([88a9a83](https://github.com/mavrovde/viafrei-api/commit/88a9a83c456c7f7fa46787b3cfc09cb5de4483ab))


### Build and CI

* CI, image publishing, SonarCloud and the release process ([#26](https://github.com/mavrovde/viafrei-api/issues/26)) ([6dd38b5](https://github.com/mavrovde/viafrei-api/commit/6dd38b582c45c8d83f7ed18368c7341ce2d10470))
* **release:** open the release pull request with GITHUB_TOKEN and dispatch CI and Security on it ([#5](https://github.com/mavrovde/viafrei-api/issues/5)) ([#45](https://github.com/mavrovde/viafrei-api/issues/45)) ([838b487](https://github.com/mavrovde/viafrei-api/commit/838b4870c1173b235ea9882191e3dfb768e883f6))
* **release:** publish the docs (OpenAPI reference and guide) to GitHub Pages on each release ([#5](https://github.com/mavrovde/viafrei-api/issues/5)) ([#53](https://github.com/mavrovde/viafrei-api/issues/53)) ([65bab5f](https://github.com/mavrovde/viafrei-api/commit/65bab5fe4e31af447f736ea00c2e72be2ad36a56))
* SAST, secrets, dependency, licence and DAST checks, and Scorecard ([#27](https://github.com/mavrovde/viafrei-api/issues/27)) ([ee69c79](https://github.com/mavrovde/viafrei-api/commit/ee69c79ae80f884202b56e6f5061230edf818f22))
* **security:** every scanner uploads SARIF to code scanning, Snyk Container on the image, Semgrep's OWASP ruleset ([#12](https://github.com/mavrovde/viafrei-api/issues/12)) ([#46](https://github.com/mavrovde/viafrei-api/issues/46)) ([951bffb](https://github.com/mavrovde/viafrei-api/commit/951bffb432846996077bd6ba7035fba0a4af6f7a))

## 0.1.0 - 2026-11-01

### Added

- Architecture decision ADR-0001: the service is written in Go.
- Repository scaffolding: code owners, issue and pull-request templates.
