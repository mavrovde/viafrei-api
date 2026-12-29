# Examples

Every operation in the [API reference](https://mavrovde.github.io/viafrei-api/reference.html) and on the
[endpoints](https://mavrovde.github.io/viafrei-api/endpoints.html) page shows a request and the answer the service
gives to it. These examples are not written by hand: they are recorded from
the service itself, running on **synthetic fixtures**, and they are checked
again on every change (DX-003).

## Where they come from

- One file per operation in `api/examples/`, named after its `operationId`.
  Each holds a title, the request (`GET` target), the key it is asked with
  (plan, scopes and source families, or none for an open operation), the
  attribution rule, the expected status and the answer.
- The answers are made from the generated fixture set (profile `tiny`, seed
  `1`). Its publishers, stations, prices and values are **fictional**: source
  families are named `src-alpha-…` to `src-eta-…` and every URL ends in
  `.example`. Some names in the answers are real: Länder, large cities, main
  stations, motorway numbers and a few junctions. What an example says about
  them (a jam, a delay, a price, a count) is invented.
- Two kinds of row are planted on top of the set before the examples run,
  and only there: charge-point reports made minutes before the examples'
  clock, so a documented charging site shows a live point; and the road
  lamps' sight, which the set does not carry (each junction placed in the
  state whose boundary holds it, every such state covered by
  `src-alpha-roads`, and every source current at the clock confirmed two
  minutes before it).
- `make generate` embeds them into `api/openapi.json`: as the response
  example (`examples.example`), as a `curl` code sample (`x-codeSamples`),
  as the request (`x-example-request`) and as the attribution rule
  (`x-attribution`).

## How they are checked

| Check | Where it runs | What fails it |
|---|---|---|
| Every example names an operation of the document, with its documented status | unit tests | an example for an operation that no longer exists or answers another status |
| Docs lint | unit tests | an operation without a description, a `curl` sample, an attribution rule or a success example; a keyed data answer whose example carries no `meta.attribution` with publisher, licence and text |
| Examples run | integration tests | an operation without an example; an answer that differs from the recorded one; an answer that does not validate against the document |
| Generated files | `make check-generated` | `api/openapi.json` not regenerated after an example changed |

So an example cannot go stale: changing an answer without re-recording its
example fails the integration tests, and adding an operation without one
fails both the docs lint and the example run.

## Recording after a change

```sh
make docs-examples RECORD=1   # re-record every answer from the fixtures
make generate                 # embed them into api/openapi.json
make docs-examples            # the same run, now as a check
make docs                     # build the portal into site/
```

Review the diff of `api/examples/` like code: it is exactly what users will
read. A new operation needs a new file in `api/examples/` (copy one of the
same kind, set the request and key, then record).
