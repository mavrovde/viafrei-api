# API keys and the licence gate

How a request is authenticated, what a key may read, and how the operator
manages keys. The normative rules are on the wiki page
[Spec: Authentication and Authorisation](https://github.com/mavrovde/viafrei-api/wiki/Spec-Authentication-and-Authorisation);
every setting named here is listed with its default and bounds in
[configuration.md](configuration.md).

## Presenting a key

```http
GET /v1/key
Authorization: Bearer vf_live_<keyId>_<secret><checksum>
```

`X-API-Key: <key>` is accepted too. A key in the query string is refused
with `400 key-in-query` before anything else runs, and is never checked:
treat such a key as exposed and rotate it.

| Answer | When |
|---|---|
| `401 missing-key` | no key; carries `WWW-Authenticate: Bearer realm="viafrei-api"` |
| `401 invalid-key` | malformed, wrong checksum, unknown id, wrong secret, or a key of the other environment (`auth.environment`); one answer for all of them |
| `401 key-expired`, `401 key-revoked` | the key is past its expiry, or revoked |
| `403 scope-denied` | the operation's scope is not in the key's plan |
| `429 rate-limited` | more than `auth.failure_limit` failed checks from one address in `auth.failure_window`; `Retry-After` says when to try again |
| `404 feature-disabled` | the instance runs without an access store (`access.url` unset): every keyed operation is off |

`GET /v1/key` returns the key's id, plan, expiry and the source families the
licence gate lets it receive, with their attribution. During the last
`auth.expiry_warning_days` before expiry, `meta.warnings` carries
`key_expiring`.

## Storage

Keys, plans and audit records live in the API's own
access store, schema `access`. A key is stored
as HMAC-SHA-256 of its secret under `auth.pepper`, which is held outside the
store. The full key is printed once, at issue or rotation, and is not
recoverable afterwards by anyone.

This repository holds no DDL. The `access` schema and the `api_access` role
come with the platform's schema: the viafrei-database release that
[`database.pin`](../database.pin) names, applied by that release's own
migrator (`migrate`), as `compose.yaml`'s `db-migrate` service does. The
owner of the database then lets the role log in with its password:

```sh
psql "$OWNER_URL" -c "alter role api_access login password '…'"
```

The service then needs `VFAPI_ACCESS_URL` (the `api_access` role) and
`VFAPI_AUTH_PEPPER` (at least 32 bytes), each from the environment or a
`_FILE`. The role may read and change plans and keys and append audit
records; it can neither change nor delete an audit record. Old records leave
only through `keys prune`, never younger than 30 days.

`0003_limits.sql` (schema version 2) adds each plan's rate, burst and
quotas and the usage table, one row per key, hour and operation. A store
upgraded from version 1 gives every existing plan a rate and burst of 1
and no quota until `keys plan` sets the real values. The role may add to
usage rows but not delete them; `keys prune` removes those older than
`metering.retention_days`, never younger than 30 days.

`0004_console.sql` (schema version 3) adds the owner console's passkeys
(public keys and counters only) and its enrolment codes (stored as their MAC
under `auth.pepper`), and lets the audit record the console's actions.

Pepper rotation: set the new value as `auth.pepper` and the old one as
`auth.pepper_previous`. A key that still matches under the old pepper is
re-MACed under the new one on its first use. An open console enrolment code
does not survive a pepper rotation; print a new one.

## The licence gate

A source family is served to a key only when all of these hold; anything
else is denied:

1. the family is not in `sources.disabled`, and its terms need no accepting
   while `sources.terms_gated_off` is set (the one switch that turns the
   Toll Collect SID's lorry-park occupancy off for every key; a parking
   answer then says that a source's data is unavailable, which is not the
   same as no data);
2. the read contract holds the family back from no key (its `hold_reason` is
   empty; a family is held, for example, while the API's own terms its
   licence asks for do not exist yet);
3. the family is for every key, or the key is one of ViaFrei's own: a family
   whose `audience` is `own` (licences that permit only ViaFrei's own
   display) is read by keys of audience `own` alone, and so is every family
   whose terms a person must accept (the Toll Collect SID's lorry-park
   occupancy), whatever its `audience`, the plan or the request's
   `accept_terms`: the site and the MCP server put the terms to their end
   user, and no other key gets a figure through the API (data steward
   2026-12-21);
4. the family is in the key's plan; the plans of ViaFrei's own two services,
   `site` and `mcp`, may name `*` in place of the families: every family the
   register publishes, a new one too, for a key of audience `own`. It widens
   the plan alone, every other rule here decides as before. In any other
   plan, for any other key or beside another name, `*` is the name of no
   family and grants nothing;
5. the plan's use class (`consumer`, `non_commercial`, `commercial`) is one
   the family's terms permit: those the source's own configuration states in
   the database (`source_facts`), else those of the source register. A family
   with neither permits no use ([below](#what-a-sources-settings-decide));
6. when the terms require acceptance, the request accepted the current terms
   (`accept_terms`, the family's terms gate such as `sid-terms-1`). Acceptance
   is never a property of the key (owner decision 2026-11-16): the caller's
   end user accepts the terms, and each request says so; see
   [attribution](attribution.md).

### What a source's settings decide

A source's settings are its row of `source_facts`, written by whatever reads
the source. A change of them changes the answers without a release of the API
or of the database; the source register and the name patterns stand for a
source that has none.

| Fact | Decides | Without it |
|---|---|---|
| `topic` | the domain the source answers for: any of `accessibility` (lifts, escalators, step-free stops), `energy`, `parking`, `places`, `roads`, `transit`, `weather`, `rules`, `service` | the first pattern of `contract_source_domains` its key matches |
| `licence.use_classes` | the uses it may be given for | the register's, for a source without facts |
| `licence.credit` | the credit line | the register's |
| `licence.changes` | the statement that the data was changed | the register's |
| `notes` | the notes shown word for word, each `{"kind": "condition" or "purpose", "lang": "de", "body": "…"}` | the register's note of that kind in that language, so a note the settings leave out is still shown. An answer tells each kind once: in its language, else in German, else in English, else in the language there is; a purpose note always in German where there is one |

- `accessibility` is a part of `transit`: a source of the topic `transit`
  whose key matches the pattern of `accessibility` stays there. Any other
  topic that is a domain counts before the pattern.
- A topic that is no domain holds a source without a register row; one with a
  row is answered under its pattern's domain.
- Of every other term (audience, class, hold, terms gate, share-alike, no
  redistribution) that both the settings and the register or its rule state,
  the stricter one is applied, and what a source rule holds back stays held
  whatever the settings say.
- A source whose settings lack a topic, the use classes or the list of notes,
  or state one in another form, a note without its language or text among
  them, is held.

The log names each source whose settings and register row differ and in what,
and, once for each version of the register, how many sources have neither a
topic that is a domain nor a pattern but the last, which every key matches,
with the names of those that were not among them before (none at the first read
after a start).

A figure of a family whose terms a person must accept is given only beside
its notes: when neither its settings nor the register state a condition note
or a purpose note for the family, a parking
answer gives no report of it (no state, no percentage), does not credit it, and says that a source's data is unavailable
because a register note is missing, which is neither "no data" nor a source
switched off (data steward 2026-12-22). The condition note must be there in
the answer's language. The purpose note is the provider's own German clause: it
is read in German whatever language is asked, so it is
the same text in every language and never a translation, and a purpose stated
in another language alone does not release the figure, nor does a condition the
answer can only tell in another language than its own.

Deploy order: the viafrei-database release that carries the two purpose rows
of the Toll Collect SID must be on production before an API release with this
rule. Without the German purpose row the API withholds every SID figure and
says so in each parking answer.

The report of such a family states the occupancy percentage, a state
and its instant; its `free` and `total` are null (the source publishes neither),
and no free-space figure is derived. A lorry park's capacity is the site's
`capacityTruck`: static data of the site's own source family, credited by
that family's own line in `meta.attribution`.

The allowed set is passed into the storage read, so a denied family is never
read. Every returned item is checked against the set again; a violation
aborts the answer with `500 internal` and is logged as an error.

The read contract also states the licence envelope per row. A row is never
served when its `display_class` is `withhold` (its publisher marked it
confidential, or the steward withholds it), when its `hold_reason` is set,
or when its `audience` is `own` and the key's is not. The refusals the gate
records are `disabled`, `held`, `audience_own`, `not_in_plan`,
`use_class_forbidden` and `terms_not_accepted`; a family the register does
not name is refused as `unknown_family`.

## The operator's key tool

Run on the host, with `VFAPI_ACCESS_URL` and `VFAPI_AUTH_PEPPER` set. Every
action and its audit record (action, key id, plan before and after, actor,
reason, instant; never the secret, the MAC or an address) are written in one
transaction.

```sh
viafrei-api keys plan   -name standard -use-class commercial -tier standard -scopes roads,energy -sources src-a,src-b \
                        -rate 10 -burst 20 -quota-day 50000 -quota-month 1000000 -actor ops
viafrei-api keys issue  -plan standard -label "Example GmbH" -contact ops@example.test -actor ops
viafrei-api keys issue  -plan mcp -label "ViaFrei MCP" -contact ops@example.test -audience own -actor ops
viafrei-api keys rotate -id <keyId> -actor ops          # the old secret stays valid for auth.rotation_overlap
viafrei-api keys revoke -id <keyId> -reason "leaked" -actor ops
viafrei-api keys move   -id <keyId> -plan pro -actor ops
viafrei-api keys prune  -actor ops                      # audit records past audit.retention_days, usage past metering.retention_days
viafrei-api keys usage  -id <keyId> -hours 24           # usage per hour and operation; without -id, every key
```

An own key's plan names the service a refresh records as its requester:
`site` and `mcp` are those services' own plans, and any other own plan (a
development or test key) is recorded as `dev`. The site's key is issued as
[The site's key](#the-sites-key) shows; the MCP server's like it, on plan
`mcp`.

A key expires after `auth.default_expiry` unless `-expires` is given (at
most 1 095 days). A key is for the public unless `-audience own` issues it
for ViaFrei's own callers (its web and MCP), which may read the families
and rows the licence envelope keeps for them; any other audience is
refused. A revocation, a plan move or a plan change
reaches every running instance within `auth.revocation_propagation`, and at
the latest after `auth.key_cache_ttl`.

A plan's `-rate` (requests per second) and `-burst` are its token bucket,
each 1 to 100 000; `-quota-day` and `-quota-month` are quota units, 0 for
none. `-tier` is `critical`, `standard` or `bulk`, the plan's priority in
front of storage. See [rate limits](rate-limits.md).

Exit status: 0 done, 1 refused by the store, 2 a usage or input error, 78 a
configuration error.

### Scopes

A plan's `-scopes` are any of `places`, `roads`, `energy`, `parking`,
`transit`, `accessibility`, `weather`, `rules` and `history` (the feature
families), `site` (reserved for the site's page endpoints: a whole page's
data and the page lists of its sitemaps: `GET /v1/germany/now` and
`GET /v1/catalogue/{kind}` require it, a catalogue kind its own scope as
well) and
`ops` (the service's own operational figures: `GET /v1/ops/statements`,
see [Per-statement plan statistics](performance.md#per-statement-plan-statistics)).
`site` and `ops` grant no source family: what a key receives is always its
plan's `-sources` under the licence gate above. One allowance rides on
`site`, under the data steward's conditions of 2026-12-01 for Tankerkönig's
fuel prices (MTS-K): `listFuelOptions` lists at most 10 stations to any key
(the provider's cap of a consumer list), and up to 25 to a key with `site`
(the stations the current site renderer considers around a page, stating
only its own summary of them), within a radius of at most 10 000 m and at
most `fuel.site_areas_per_minute` such areas a key a minute (`429
rate-limited` beyond; 60 by default). That count is kept in each
replica's memory, so the ceiling holds per replica: n replicas allow n
times it (production runs one). A key that may read no fuel family is refused `403
source-not-permitted` by `listFuelOptions` and `getFuelStation`, never
answered empty; their answers are sent `private, no-store` and never kept
in the API's cache. The licence is re-checked every quarter and whenever
Tankerkönig changes its terms or the MTS-K notes.

## The site's key

The site reads the API with a key of its own, on a plan of its own, under
the same licence gate as any other key; it has no other way in (every
operation that answers data needs a key). The code knows no site key: the
key, its plan and its quota are access-store data, so changing them is a
`keys plan` or `keys move`, which reaches every instance within
`auth.revocation_propagation`, never a build.

```sh
viafrei-api keys plan  -name site -use-class consumer -tier critical \
                       -scopes places,roads,energy,parking,transit,accessibility,weather,rules,site \
                       -sources '*' \
                       -rate R -burst B -quota-day D -actor ops
viafrei-api keys issue -plan site -label "ViaFrei web" -contact ops@example.test -audience own -actor ops
```

`'*'` (quoted for the shell) is every family the register publishes (rule 4
of the licence gate), so a new source needs no change of the plan. The tool
refuses it in any other plan than `site` and `mcp`. An instance older than
this rule reads it as the name of no family and would refuse every source:
change the plan only when every instance runs a release that knows it, and
change it back before going back to an older one.

Its quota is the plan's own, counted per key: a used-up MCP key leaves the
site's quota intact, and the reverse. The one value to tune is
`-quota-day`, set from a counted estimate:

    D = pages a day × API requests a page × 2 (headroom)

where pages a day is the busiest day the edge served and API requests a
page the site's reads for its heaviest page type after its own cache. `-rate`
and `-burst` follow the same count per second at the edge's busiest second.
The month quota stays 0 (none), so the day quota is the only quota value.
At exactly the quota the next request is refused `429 quota-exceeded` with
`Retry-After` until the day's reset in `quota.reset_tz`.

Under load the site's key and the MCP server's share the storage permits
(see [rate limits](rate-limits.md), gate 4): on the critical tier each may
hold `tiers.critical.per_key_inflight` permits, so size it to let both hold
their share of the permits (`db.pool_max` less `db.rare_pool_max`) at once.

## The owner console

The same key lifecycle runs in a browser: the owner console, a small
server-rendered site on a second listener. It is off unless `admin.enabled`
is set, needs `access.url`, and listens on `admin.listen_addr`, which must
be a loopback address (`127.0.0.0/8` or `::1`); any other address is
refused at boot, and the listener checks again when it opens. It is never
on the public listener. Every `admin.*` key is in the
[configuration reference](configuration.md).

How to reach it depends on where the service runs. In each case you open
`admin.origin` (`http://localhost:8081` by default) in the browser.

- **The binary on a host:** forward a local port to the host's loopback
  over SSH (`ssh -L 8081:127.0.0.1:8081 <host>`).
- **A container with host networking** (`--network host`, Linux): the
  container's loopback is the host's, so the same SSH forward works.
- **A container on a bridge network:** run a forwarder inside the
  container's own network namespace (for example a sidecar that shares it,
  `--network container:<name>`). It accepts the SSH-forwarded connection
  and connects to the console's loopback address there. The forwarder must
  accept connections from the host's loopback only: publish its own port
  (not the console's) on the host's loopback, for example
  `-p 127.0.0.1:8082:8082` on the container whose namespace it shares,
  because the console sees every connection it forwards as a loopback peer.

Publishing the console's port (`-p`, or `ports:` in Compose) does not work,
and this is by design. A published port needs the listener on `0.0.0.0`,
which is refused at boot. The peer the console would see is the bridge
gateway, which is not a loopback address, so every request would be refused
too.

The owner signs in with a passkey (WebAuthn, user verification required,
discoverable credentials). A passkey is enrolled with a one-time code:

```sh
viafrei-api console enrol    -owner alice -actor ops   # prints the code once; valid once, for admin.enrolment_ttl
viafrei-api console passkeys                           # owner, id, fingerprint, enrolled, last used
viafrei-api console remove   -id <id> -actor ops       # removes one passkey
```

Open `/enrol` on the console, enter the code and create the passkey; then
sign in at `/signin`. A second passkey for the same owner is enrolled the
same way, under the owner's existing user handle.

The console shows the keys, plans and passkeys and the newest
`admin.audit_page` audit records, and offers every change of the key tool:
create or change a plan, issue (the key is shown once, on the page that
answers the issue), rotate (likewise), revoke with a reason, move, prune.
Each change is asked for, shown on a confirmation
page, and made only when confirmed. It runs the same use cases as
`viafrei-api keys`, audited in the same transaction, with `console:<owner>`
as the actor. Enrolments, added and removed passkeys and sign-ins are
audited too.

What the console holds every request to:

- **The loopback and its own host.** A request from any other address is
  refused, and so is a request whose `Host` is not the host of
  `admin.origin`, which keeps a DNS-rebinding page out.
- **Its own origin for every change.** A `POST` without an `Origin` header
  equal to `admin.origin`, or with `Sec-Fetch-Site` other than
  `same-origin`, is refused.
- **A session and its CSRF token.** The session is a `__Host-` cookie
  (`Secure`, `HttpOnly`, `SameSite=Strict`) that lasts `admin.session_ttl`
  from sign-in and is held in memory only, so a restart signs everyone
  out; at most `admin.max_sessions` exist. Every change form carries the
  session's CSRF token, compared in constant time.
- **Single-use challenges and confirmations.** A sign-in or enrolment
  challenge lives `admin.challenge_ttl` and is gone after its first answer,
  right or wrong; a confirmation lives `admin.confirm_ttl`, is bound to
  the session that asked and is used once. At most `admin.max_pending` are
  held.
- **A sign-in limit.** At most `admin.signin_limit` sign-in and enrolment
  attempts (begun or failed) per `admin.signin_window`, from all browsers
  together; one more is answered `429` with `Retry-After`. The limit is
  global, not per client, because every client is on the loopback. Any
  local process that can reach the console can use up the limit and lock
  the owner out until the window ends, which is a local denial of service.
  It cannot sign in. If that happens, find the process on the host.
- **A passkey that verifies.** The client data must name `admin.origin`,
  the authenticator data `admin.rp_id`, the user must be verified, the
  user handle must be the passkey owner's, and a signature counter that
  does not move forward (a cloned authenticator, a replay, a concurrent
  sign-in) is refused. The store applies the same rule when it records the
  sign-in. An authenticator that keeps no counter answers 0 every time and
  is accepted.
- **A session no longer than its passkey.** A session is ended as soon as
  the passkey it was signed in with is removed; its next request is
  answered as signed out.
- **One passkey per authenticator.** Enrolling a further passkey for an
  owner excludes the passkeys the owner already holds, so an authenticator
  that has one is not enrolled twice.
- **A strict page.** `Content-Security-Policy` allows only the console's
  own script and style and no framing; every answer is `no-store` and
  sends no referrer.

No page, log line or audit record of the console carries the pepper, a
MAC, an enrolment code, a session or CSRF token, or a client address; the
full key appears once, on the page that answers its issue or rotation.
net/http's own error lines (a recovered panic, a TLS handshake error) name
the peer, so the console's server writes them with every network address
removed.

An enrolment code is used once. When a new code is offered, used and
expired codes are deleted.

Browsers treat `http://localhost` as a secure context, so the default
origin works through a tunnel. Older Safari/WebKit releases do not: they
refuse to store a `Secure` cookie, and so the `__Host-` session cookie,
from `http://localhost`. There the sign-in succeeds but the next page asks
you to sign in again. Use a current browser, or serve the console over
TLS as described next.

For another name, serve the console behind TLS on the loopback, set
`admin.origin` to its `https://` origin and `admin.rp_id` to that host or a
parent domain. A passkey works only under the relying-party id it was
enrolled with. The TLS terminator in front of the console must itself
accept loopback clients only. The console sees the terminator as its peer,
so a terminator that listens on another address extends the console to
whoever can reach that address, and the loopback guarantee no longer
holds.
