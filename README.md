<div align="center">

# ViaFrei API

**Live German mobility data over HTTP: traffic, charging, fuel, parking, departures, weather.**

[Website](https://viafrei.de) · [Documentation](https://mavrovde.github.io/viafrei-api/) · [Wiki](https://github.com/mavrovde/viafrei-api/wiki) · [Changelog](CHANGELOG.md)

![status](https://img.shields.io/badge/status-private%20preview-blue)
![openapi](https://img.shields.io/badge/OpenAPI-3.1-green)
![licence](https://img.shields.io/badge/licence-Apache--2.0-blue)

</div>

## What it is

ViaFrei API is a Go service that answers questions about mobility in Germany from the ViaFrei database, each data answer with its publishers, licences and attribution. It runs at `https://api.viafrei.de` as a **private preview**: it answers ViaFrei's own clients, the website and the MCP server, and refuses every other caller. Keys for other applications are not issued yet.

| Domain | What you can ask |
|---|---|
| Roads | What is happening on a motorway, a federal road, in a Land or near a position: closures, roadworks, plans |
| Energy | Where to refuel or charge near a position or along a motorway, with prices and availability where they are published |
| Parking | Car and lorry parking, with occupancy where it is published |
| Public transport | Departures, disruptions and service alerts |
| Stations | Lifts and escalators, in service or not |
| Weather | Official weather warnings at a position, on a motorway or in a Land |
| Places | Places, addresses and points of interest, by name or position |
| Driving rules | The German rules on a topic, for lorries too |

Every operation, with a request and a recorded answer, is on the [endpoints](https://mavrovde.github.io/viafrei-api/endpoints.html) page.

## The ViaFrei projects

| Project | What it does |
|---|---|
| **viafrei-api** (this one) | the one service that reads the database for the website and the MCP server |
| [viafrei-web](https://github.com/mavrovde/viafrei-web) | the website [viafrei.de](https://viafrei.de); it reads this API |
| [viafrei-mcp](https://github.com/mavrovde/viafrei-mcp) | the MCP server for AI assistants; it reads this API |
| [viafrei-database](https://github.com/mavrovde/viafrei-database) | the schema and its migrator, as a signed image; [`database.pin`](database.pin) names the release this repository is tested with |
| [viafrei-translator](https://github.com/mavrovde/viafrei-translator) | the translation of German messages; this API is its client |
| [viafrei-status](https://github.com/mavrovde/viafrei-status) | the page of status.viafrei.de |

## Quick start

You need Docker with Compose. Everything runs on your machine, on synthetic data.

```sh
cp .env.example .env              # replace both placeholders
make up                           # build, start, wait until healthy
curl -s localhost:8080/v1/meta    # versions of the running service
make down                         # stop; make reset also deletes the database volume
```

An operation that answers data needs a key, and the local stack starts without a key store. [Getting started](docs/getting-started.md) goes on from here to the first keyed answer:

```http
GET /v1/charging-options?at=50.82,6.0&radius_m=20000&limit=2
Authorization: Bearer <your key>
```

```jsonc
{
  "data": [ ... ],
  "meta": { "requestId": "...", "attribution": [ { "publisher": "...", "licence": "...", "text": "..." } ], ... },
  "links": { "self": "..." }
}
```

## How it behaves

- **Attribution in every data answer.** `meta.attribution` names the sources, `meta.notes` their conditions. A source whose licence does not permit a key's use is not read for that key ([attribution](docs/attribution.md)).
- **A deadline of 2 seconds.** A request that cannot be answered in time is refused with `503`.
- **Limits.** Today a request is refused with `429` and `Retry-After` when its address or key asks faster than its rate, when the key's quota is used up, or when the service is busy ([rate limits](docs/rate-limits.md)).
- **Errors** are [RFC 9457](https://www.rfc-editor.org/rfc/rfc9457) problems with a stable type ([error codes](docs/errors.md)).
- **The contract** is [`api/openapi.json`](api/openapi.json), OpenAPI 3.1, generated from the code. How it may change, and which exceptions were made, is in [versioning](docs/versioning.md).

## Configuration

The service reads environment variables with the prefix `VFAPI_` and, optionally, a YAML file named by `VFAPI_CONFIG_FILE`. [docs/configuration.md](docs/configuration.md) lists every key with its default and bounds. An unknown key or a value out of bounds stops the service at start-up with exit status 78. The one required value is the database URL of the read-only role:

```sh
make build                                      # bin/viafrei-api; needs the Go version of go.mod
export VFAPI_DB_URL_FILE=/run/secrets/db_url    # or VFAPI_DB_URL=postgres://...
bin/viafrei-api config check                    # validate and exit
VFAPI_CALLERS_ALLOW_CIDR=127.0.0.0/8,::1/128 \
  bin/viafrei-api                               # serve on localhost:8080, health on localhost:8082
```

`VFAPI_CALLERS_ALLOW_CIDR` names the networks whose callers are answered. Empty, the default, refuses everyone with `403`. The other subcommands are listed at the top of [`cmd/viafrei-api/main.go`](cmd/viafrei-api/main.go).

The release image is `ghcr.io/mavrovde/viafrei-api`, for `linux/amd64`. [docs/container.md](docs/container.md) shows how to run it, what a deployment needs and how to verify its signature.

## Tests

```sh
make test               # unit and handler tests
make test-integration   # adds tests against a throwaway PostGIS container
make local-round        # lint, generated files, tests and coverage, before a push
```

Tests never reach a live data source or production, and the generated test data is synthetic ([test data](docs/test-data.md)). CI holds every package at 100 % statement coverage ([coverage](docs/coverage.md)).

## Releases

[release-please](https://github.com/googleapis/release-please) keeps a release pull request from the Conventional Commits on `main`. Merging it tags `vX.Y.Z` and publishes the signed image with its SBOM and provenance, `openapi.json` and the documentation. [docs/RELEASING.md](docs/RELEASING.md) is the maintainers' checklist, with rollback and hotfixes.

## Documentation

The guide is published with every release at [mavrovde.github.io/viafrei-api](https://mavrovde.github.io/viafrei-api/); `make docs` builds it into `site/`.

| For | Read |
|---|---|
| users of the API | [getting started](docs/getting-started.md) · [endpoints](https://mavrovde.github.io/viafrei-api/endpoints.html) · [API reference](https://mavrovde.github.io/viafrei-api/reference.html) · [attribution](docs/attribution.md) · [error codes](docs/errors.md) · [rate limits](docs/rate-limits.md) · [versioning](docs/versioning.md) |
| operators | [configuration](docs/configuration.md) · [container](docs/container.md) · [keys and the licence gate](docs/access-keys.md) · [performance and caching](docs/performance.md) |
| contributors | [coverage and mutation tests](docs/coverage.md) · [contract conformance](docs/contract-conformance.md) · [examples](docs/examples.md) · [test data](docs/test-data.md) · [requirement report](docs/requirements.md) · [load tests](docs/load-tests.md) · [security checks](docs/security-checks.md) · [accessibility](docs/accessibility.md) · [MCP parity](docs/parity.md) · [SQL plans](docs/perf/sql-plans.md) |

The [wiki](https://github.com/mavrovde/viafrei-api/wiki) holds the design: the [technical specification](https://github.com/mavrovde/viafrei-api/wiki/Technical-Specification) with its numbered requirements, the [architecture](https://github.com/mavrovde/viafrei-api/wiki/Architecture-Overview), the [decisions](https://github.com/mavrovde/viafrei-api/wiki/Spec-Architecture-Decisions), the [testing strategy](https://github.com/mavrovde/viafrei-api/wiki/Testing-Strategy) and the [roadmap](https://github.com/mavrovde/viafrei-api/wiki/Roadmap).

## Data and attribution

The data comes from many publishers, each under its own licence. Every answer names the publisher, the licence and the attribution text of each source family in `meta.attribution`, and the licences' conditions in `meta.notes`; showing them with the data is a condition of use. The rules are in [docs/attribution.md](docs/attribution.md).

## Licence

The code in this repository is licensed under the [Apache License 2.0](LICENSE). That licence covers the code only: the data the API answers with keeps its publishers' licences, and the code gives no right to it. [NOTICE](NOTICE) lists the material of other publishers in this repository.

## Security

Report a vulnerability through GitHub's [private vulnerability reporting](https://github.com/mavrovde/viafrei-api/security/advisories/new), not in a public issue. [SECURITY.md](SECURITY.md) has the response times.

## Contributing

Questions and ideas go to the [issues](https://github.com/mavrovde/viafrei-api/issues), code through pull requests, as the [development process](https://github.com/mavrovde/viafrei-api/wiki/Development-Process) describes.
