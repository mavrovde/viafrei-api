# Versioning and deprecation policy

How the interface changes, and how you are told before anything you rely on
goes away. The normative rules are on the wiki page
[Spec: Compatibility and Versioning](https://github.com/mavrovde/viafrei-api/wiki/Spec-Compatibility-and-Versioning).
Where a rule below is not implemented yet, it says *planned*.

## Two version numbers

| Version | Where you see it | Changes when |
|---|---|---|
| Interface major | the path, `/v1` | only with a breaking change |
| Release version | `/v1/meta` `apiVersion`, image tags, the [changelog](../CHANGELOG.md) | every release, following Semantic Versioning 2.0.0; 0.x releases are pre-releases |

The OpenAPI document's `info.version` describes the v1 interface itself; it is
`1.0.0-draft` until the first public release.

## What is a breaking change

Within `/v1` only non-breaking changes are made.

| Change | Breaking? |
|---|---|
| Adding an operation, an optional parameter, a response member, a warning code, a language, a source family | No |
| Adding a value to an open enumeration | No |
| Removing or renaming an operation, parameter or member | **Yes** |
| Changing a type, a format, a unit, the meaning of a value or a parameter's default | **Yes** |
| Making an optional parameter required, or narrowing accepted values | **Yes** |
| Changing the order of a list, or the status code of a case | **Yes** |
| Removing an enumeration value | **Yes** |
| Tightening a limit below its documented default | **Yes**; raising a limit is not |
| Changing an error `type` URI | **Yes** |
| Fixing a defect that contradicts the specification | No, but it is announced in the changelog |

So that additive changes do not break you:

- **Ignore members you do not know.** New members can appear in any object
  without notice.
- **Tolerate unknown enumeration values** in open enumerations, such as
  warning codes.
- **Branch on problem `type`**, never on `title` or `detail` ([error codes](errors.md)).

Every pull request runs a breaking-change diff of the OpenAPI document
against the default branch and against the last released document; a
breaking change inside `/v1` fails it. The one exception is a fix of a defect
that contradicts the specification and that the diff reports as breaking: it
is listed, line by line as the diff states it, in `api/oasdiff-accepted.txt`
and in the table below, and the changelog names it.

| Accepted | Why |
|---|---|
| `data.warnings[].level` minimum 1 → 0 in `GET /v1/watch` and `GET /v1/weather-risk` (0.4.0) | The DWD's level-0 advance notices (Vorabinformation Unwetter) are warnings of the specification's levels 0 to 4, which the platform lists; the API left them out. A client reading `level` must accept 0. |
| `GET /v1/stations/{stationId}/page` for an id that names no station: 200 with `data: null` → 404 `not-found` | Every other operation that reads one item by its id answers 404 not-found when none has it; the station page answered an empty 200, which a client could not tell from a page. A client must handle the 404. |
| `data.pageUrl`, `data.sections[header].header.stationNo` and `.slug` became nullable in `GET /v1/stations/{stationId}/page` | A stop that listStations answers and DB's register does not hold had no page (the answer was empty). It is now paged from its own name, point, departures and facilities: it has no register number or station slug, and its `pageUrl` is its page under the nearest station page that lists it among the stops around it, or null where no station page lists it. A client reading these fields must accept null. |
| `data.kinds[].kind` in `GET /v1/road-context` lost its closed list of values (2.24.0) | Every enumeration of the contract is open; this one was written as closed. A source brings its own kinds of places with it, so clients must expect kinds they do not know: show them by `name`, or leave them out. |
| A word of `kinds` in `GET /v1/road-context` that no source answers: 400 `invalid-parameter` → 200 without an entry of it and with the warning `unknown_kind` (2.24.0) | The words are no closed list any more, so the service cannot tell a wrong one from one whose source is not connected yet. A client that relied on the 400 must read `meta.warnings`. |
| `kind` of a road situation: the new value `recommendation`, for messages that were `restriction` before (2.27.0) | A strategy that a traffic centre has switched (a suggested detour, traffic guidance) is its recommendation of a route and restricts nobody, so `restriction` contradicted the field's meaning. It is listed, counted as no restriction, and gives the lamp no signal. The enumeration is open. A client that shows restrictions and wants these too must ask `kinds` for both. |
| `id` of such a situation and of `strategies[]`: a new form, `recommendation:` and a digest (2.27.0) | The old id carried the source's internal name. An id is opaque and stays the same as long as the message does; `GET /v1/road-situations/{situationId}` reads the new form and still reads the old one. |
| `kind` in `meta.around.roadContext` of `GET /v1/parking-options`: the new values `motorhome_parking` and `bike_parking` (2.27.0) | Cities publish lists of motorhome places and bicycle stands. The enumeration is open: a client that shows coach places and bays alone must choose them by `kind`, and can say any other by its `kindName`. |
| `publishedSeenAt` and `lastReadAt` of a city's entry may differ (2.27.0) | `lastReadAt` is the last successful check of the source, also when it answered that nothing had changed; it stood still then, which made a list that is checked daily look forgotten. `publishedSeenAt` keeps its old value. |
| `GET /v1/roads/{road}/situations` for a road that does not exist: 200 with an empty list → 404 `not-found` | A road that neither the national location-code list nor any stored message or city roadwork names was answered like a road with nothing on it, so a client could not tell a typing error from a quiet road. A road that exists and has nothing on it still answers 200 with an empty list. A client must handle the 404. |
| `data` became nullable in `GET /v1/fuel-options/{fuelId}` | An address that a filling station's page had before was answered 404, as if it had never been one. It is now answered with the present address in `meta.page` (`state` `moved`), and `data` is null, because only the address may be given for it. Every id and every present address is answered as before. A client that asks by an old address must read `meta.page.slug`. |
| `data.carParks[].name` became nullable in `GET /v1/motorways/{road}/car-parks` | Most car parks of OpenStreetMap have no name, and were left out. They are now listed with `name` null and `nearStreet`, the car park's own street or one of the nearest. A client must accept null and say the street, as "near" it. |
| `name` became nullable for every other place OpenStreetMap maps: `data.needs[].places[]`, `data.junctions.items[]` and `data.osmFuel[]` of `GET /v1/nearby`, `data.junction` of `GET /v1/location`, `data.whereabouts.junction` of `GET /v1/charging-options/{chargingId}`, `GET /v1/motorways/{road}/exits/{exitId}` and `GET /v1/stations/{stationId}/page`, `osmWithoutPrice[]` of `GET /v1/fuel-options`, `nearbyAmenities[]` of the parking lists and `objects[]` of `GET /v1/addresses` | A cash machine, a toilet or a kiosk without a name of its own was left out. It is now listed in its turn with `name` null, which is never filled with an operator or a kind. A client must accept null and say the kind, then `operator` or `brand`, then the street, or `nearStreet` as "near" it; where nothing of that is stated, that the details are unknown. `moreFacts.operator_withheld` says that an operator is stated and not shown. |

## Deprecation and sunset

1. A breaking change ships as a new major path (`/v2`), served **beside** the
   old one.
2. The old major is then deprecated: its answers carry the `Deprecation` and
   `Sunset` headers (*planned*) for at least the notice period, designed as
   183 days (*planned* as a setting).
3. After the sunset date, every operation of the old major answers
   `404 not-found` with a `Link` to its successor for at least 90 further
   days (*planned*).
4. An operation is never removed without a sunset period.

Deprecations and sunsets are announced on the day they take effect in the
[changelog](../CHANGELOG.md), on this portal and in `/v1/meta` under
`deprecations` (*planned*), and by e-mail to every active key holder at the
start of the notice period (*planned*).

## Stability of operations

*Planned:* a new operation may first be offered as beta, marked
`x-stability: beta` and reachable only with keys that opted in; it may
change without notice. Stable operations will be marked
`x-stability: stable`. No operation carries a marker yet; the
[endpoints](https://mavrovde.github.io/viafrei-api/endpoints.html) page lists every operation with its marker once
it has one.
