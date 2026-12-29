# Attribution and licence rules

The data the API serves comes from many publishers, each under its own
licence. Their terms decide what the API may return and to whom, and they
bind **you** when you display or pass on the data. The normative rules are on
the wiki page
[Spec: Data Licensing and Attribution](https://github.com/mavrovde/viafrei-api/wiki/Spec-Data-Licensing-and-Attribution).

## What every answer carries

Every data answer names each source family that contributed, in
`meta.attribution`, one entry per family:

| Member | Meaning |
|---|---|
| `family` | the source family's stable id |
| `domain` | the domain it answers for (`energy`, `parking`, `places`, …) |
| `publisher` | the publisher, as its licence asks to be named |
| `text` | the attribution notice you must show |
| `licence`, `licenceUrl` | the licence's name and canonical URL |
| `shareAlike`, `shareAlikeOffer` | share-alike data, and where the derived database is offered under the same licence |
| `termsUrl` | terms you must follow or accept, when any |

`meta.notes.condition` and `meta.notes.purpose` hold the conditions and
purposes the licences attach, **verbatim and untranslated**. They are legal
conditions, not captions.

An illustrative entry (the values are fictional):

```json
{
  "family": "src-alpha-energy",
  "domain": "energy",
  "publisher": "Example Data Office",
  "text": "Data: Example Data Office, Example Licence 1.0",
  "licence": "Example Licence 1.0",
  "licenceUrl": "https://licences.example/1.0",
  "shareAlike": false,
  "shareAlikeOffer": null,
  "termsUrl": null
}
```

Each operation also states its attribution rule in the OpenAPI document
(`x-attribution`), shown on the [endpoints](https://mavrovde.github.io/viafrei-api/endpoints.html) page.

## Your obligations as a client

1. **Show the attribution with the data.** Wherever you display data from an
   answer, show the `text` of every `meta.attribution` entry that
   contributed to what you display, in a place your users can see.
2. **Pass the notes on.** Show every `meta.notes.condition` and
   `meta.notes.purpose` text with the data, unchanged. You may add a
   translation beside a note, never in place of it.
3. **Respect the purpose.** Data whose note restricts its purpose (for
   example "for consumer information only") may be used for that purpose
   only. Your key's plan names your use class; the API serves such data only
   to plans whose use class the terms permit.
4. **Accept terms per request, only after your user has.** Some families
   (the truck-parking occupancy of Toll Collect's Stellplatz-Informationsdienst)
   answer only to a request that accepts their terms. Without
   `accept_terms`, their sites are listed without the restricted values
   (`termsRequired: true`) and `meta.terms` carries the terms: their text per
   language, verbatim (the German one binding), the provider's own terms, and
   `parameter` and `accept`, the query parameter and the value that accept
   them. Show that text to the person who will see the data, and pass
   `accept_terms=<accept>` only after that person has accepted it, as the
   MCP server asks its user by elicitation; never accept on the user's
   behalf. The answer to a request that accepts them carries the data and
   the family's condition note (`meta.notes.condition`), which you show
   verbatim with it. Terms that are not the current ones are refused with
   `403 terms-not-accepted`, whose `terms` member carries the current text.
   These families are served to ViaFrei's own keys only (its site and its
   MCP server): any other key is answered without their values and without
   the offer in `meta.terms`, whatever it passes in `accept_terms`.
   Nothing is stored with your key: every request states its own
   acceptance, and an operation whose data no terms gate ignores the
   parameter.
5. **Share alike.** When an entry has `shareAlike: true`, a database you
   publish that is derived from that data must be offered under the same
   licence. The obligation passes to you with the data; `shareAlikeOffer`
   shows where our own derived database is offered.
6. **Do not cache beyond the terms.** Follow `Cache-Control`, and keep data
   no longer than the terms behind its attribution allow.
7. **Do not strip.** Attribution, notes and the share-alike flag are part of
   the answer. No option of the API removes them, and your application must
   not remove them before display either.

## When a family is withheld

The licence gate serves a family only when the read contract does not hold
it back, it is not kept for ViaFrei's own keys, your key's plan includes it,
your use class is permitted and the request accepted any terms required.

```mermaid
flowchart TD
  A[Source family could answer] --> H{Held back, or kept for ViaFrei's own keys?}
  H -- yes --> W[Withheld]
  H -- no --> B{In the key's plan?}
  B -- no --> W
  B -- yes --> D{Use class permitted?}
  D -- no --> W
  D -- yes --> E{Terms required and not accepted?}
  E -- yes --> T[Listed without restricted values]
  E -- no --> S[Served, with its attribution]
```

Text description: the gate asks four questions of every source family that
could answer, in order. If the read contract holds the family back or keeps
it for ViaFrei's own keys, if it is not in your key's plan, or if your use
class is not permitted, the family is withheld. Otherwise, if its terms must be accepted and the request has not
accepted them, its items are listed without the restricted values. In every
other case the family is served, with its attribution.

A family that could have answered but was withheld is named by the warning
`withheld` in `meta.warnings` (`partial` there says that a source or a part did not
answer); when no family may answer, the request is
refused with `403 source-not-permitted` or
`403 terms-not-accepted` ([error codes](errors.md)). `GET /v1/key` lists the
families your key may receive. Inside a family that is served, a row the
read contract withholds (confidential, held back, or kept for ViaFrei's own
keys) is never answered.

## Terms of use

The API's terms of use require you to pass attribution and notes on to your
users wherever you display the data. They are linked from the OpenAPI
document (`info.license`) and will be versioned and published with the first
public release.

## How a new source reaches the answers

The API holds no list of sources. Which answers read a source follows from
the database: from the rows it has and from the facts stated of it. Both are
read again while the service runs, so a source that is registered, or that is
no longer to be shown, reaches the answers without a release. The only
sources named in the code are registers the answers are built on; each is
listed with its reason in `test/scope/source_names.tsv`, and a test refuses
any other.

A source of roadworks that does not state which questions about the future it
answers (`planned_for`) is still found:

- around a place, now, and around a place in a period ahead when its rows are
  in one of the two tables of city roadworks;
- by its id, and in the list of its road's situations, now.

It is **not** found in a period ahead on a motorway, a federal road, a state
road or in a Land; nor in a period ahead around a place when its rows are in
the table of road messages, which also holds accidents and traffic
strategies: from such a row alone nobody can tell that it is a planned work.
