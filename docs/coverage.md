# Test coverage

Every package of every layer is held at **100 % of its statements**: domain,
application, HTTP adapters and middleware, repositories, configuration, the
command lines and the test kit itself. CI fails below that, package by
package, in the **Coverage gate** job.

## How it is measured

Four kinds of profile are merged. A block counts as covered when any of them ran it.

| Profile | Produced by | Reaches |
|---|---|---|
| `coverage-unit.out` | `go test -coverpkg=./...` in three parts side by side (`test/unit-shards.tsv`) | everything a unit or handler test can reach |
| `coverage-integration.out` | `go test -tags integration -coverpkg=./...` against a throwaway PostGIS container (testcontainers), in six parts side by side (`test/integration-shards.tsv` names each package that holds an integration test in one part, and the store in three, split by test name) | the store, the generated queries and the container harness |
| `coverage-perf.out` | `go test -p 1 -tags integration -coverpkg=./... ./internal/perf`, alone, as its budgets time the queries | the query budgets |
| `coverage-boot.out` | `scripts/boot-coverage.sh`: every main package built with `-cover` and run once | `func main()` itself |

`internal/testkit/shardplan` first judges the parts together: each package
finished once in each of its parts. The store's parity (each named statement
beside the frozen view statement it replaced) covers no statement these do not;
it runs before a release (`release-checks.yml`, `make parity`).

`internal/testkit/covergate` merges them, prints the table per package (also in
the job summary) and writes the merged `coverage.out`, which is the profile
SonarCloud reads. A profile with no block fails the gate rather than passing it,
and a main package the boot script has no invocation for fails the script.

Run it locally with `make coverage` (the integration leg needs a container
runtime).

## Exclusions

Only generated code may be left out, and only through
`test/coverage-exclusions.txt`: one line per entry, a glob over the
module-relative file path followed by the reason. An entry without a reason, or
one that no longer matches a measured file, fails the gate. The file lists
nothing today.

## Making unreachable branches go away

A branch that cannot fail by construction (marshalling a value the program
built, a constant URL) goes through `internal/invariant` (`Must`, `Check`),
which panics with the cause, instead of an error return that no test can
reach.

## Mutation testing

Coverage shows which lines ran, not whether a test would notice a wrong
answer. Mutation testing does (TST-002): [Gremlins](https://github.com/go-gremlins/gremlins)
v0.6.0 changes one operator at a time (a negated condition, a moved
boundary, `&&` for `||`, `continue` for `break`, …), runs the package's tests,
and a mutant the tests do not kill is reported.

| Run | When | Mutants scored | Fails |
|---|---|---|---|
| full | once a night on `main` (`mutation-nightly.yml`), unless a run on the same commit passed already; or by hand. No release starts it or waits for it | every in-scope mutant | below 70 %, or a stale equivalent entry |
| since the last release | before every release, on its pull request (`release-checks.yml`); without a green run nothing is tagged or published | every mutant of the packages that changed since the last tag and, for a patch, of those whose code or tests depend on one that did (`scripts/mutation.sh select`); for a patch a changed `go.mod`, scope or mutation tool makes it a full run | as the full run |
| changed code | by hand only: `scripts/mutation.sh pr origin/main report.md` | the changed code lines of in-scope files; a changed test file puts its whole package under test | below 80 %, or zero mutants for changed in-scope code |

No other pull request runs mutation testing.

Above 70 % a survivor is listed in the report and turns no run red.

A red night opens an issue, "The nightly mutation run is red", or comments it
while it is open (`scripts/mutation-night.sh`). No release goes on over it: the
release checks and the image job refuse with its number. They refuse too when
the newest completed run on `main` is older than 48 hours or there is none, when
it did not succeed and its report job did not either (no issue tells of it), and
when GitHub does not answer. Repair the tests on `main`, close the issue with
that, and start the refused job again; no second full run is needed. Before the
first night, and after nights that did not run, start one by hand. The
next night judges every mutant again, and so does
`gh workflow run mutation-nightly.yml --ref main`.

The scope is `test/mutation/scope.tsv`: the domain, the authenticator and
key lifecycle, the key check and the limits at the HTTP edge, the admission,
rate and metering code, and the plan check. A change that touches no in-scope code mutates
nothing and says so.

`internal/testkit/mutgate` scores the Gremlins reports:
score = killed ÷ (generated − equivalent). Not viable mutants (they do not
compile) are reported, not scored. A mutant that lived, was not covered or
timed out is listed as not detected in the report and the job summary; a
timeout never raises the score, because it is more often a busy runner than
a hang (the script gives each mutant 30 times the clean test time).

An **equivalent mutant** changes no behaviour, so no test can kill it. It is
listed in `test/mutation/equivalent.tsv` with its location
(`file:line:column`, as the report prints it), the mutator, the reason and
the reviewer who agreed; an entry without a reason or a reviewer is refused,
and one naming a mutant the tests kill fails the gate. Prefer a refactor
that removes the equivalent mutant: the file lists nothing today, because
each survivor of the first run was either killed by a new test or removed
by restructuring (a `switch`'s case expressions are reported as not covered,
so the rules use `if` chains).

A run is cut into parallel jobs of about the same cost, at most ten at a
time before a release (eight in the nightly run), so that a release's checks
never hold more than nineteen runners.
`mutgate` cuts the scope into units, one Gremlins run each: a package under a
scope root, or, for a package too costly for one run, a group of its files,
and for a file too costly alone, a group of its mutators. A unit's run
excludes the other files of its package and every subdirectory (`-E`) and
switches the other mutators off, so the units are disjoint and together
every in-scope mutant: each is mutated once. The cost of a unit is an
estimate in runner seconds, its mutants (counted from the source the way
Gremlins finds them) times the seconds per mutant of their mutator in their
file, their file or their package (`test/mutation/cost.tsv`, the most
specific row), plus the start of the run. The rows are the unit times of a
real release run: a mutant that lives runs all its package's tests, one that
never ends costs Gremlins' timeout, so the cost differs by file and mutator
far more than by package. Mutation
shard k of n mutates the units `mutgate -plan -shard k/n` deals
it: the costliest first, each to the shard with the least so far. The
Mutation testing job then gathers the shards' reports into one full-mode
gate, so the score and the findings are those of one full run. A bad `K/N`
or a shard that selects no unit is exit 2. The gather is exit 2 when a unit
has no report or has two, and the gate is exit 2 on a report that holds a
mutant of another unit; it is red unless every shard ended green.
`internal/testkit/mutgate/shard_test.go` proves the units of the real scope
disjoint and complete, the shards none empty and each within the
budget of 7 minutes of work; the plan takes the least number that keeps it. One mutator of one file is a unit nothing cuts
further, so one above the budget is red with "its tests must get cheaper":
a mutant that never ends costs Gremlins' timeout (30 times the coverage
run), and the tests of a loop give it its own deadline instead
(`internal/domain/places/loop_bounds_test.go`, #255), or the package's
tests a watchdog over the whole test binary: a loop mutant that also writes
on every turn grows by tens of MiB a second, and a few of them under
Gremlins' own timeout filled a runner's memory until the 2.7.0 release's
shard was cancelled, and in 2.11.0 the vg250 path parser's mutants killed
shard 10's runner twice; `internal/testkit/watchdog`, armed in the TestMain
of `internal/domain/roads` and `internal/domain/vg250`, ends such a run
after 10 s (per `-count` pass; vg250 30 s under `-race`, which mutation
never uses) with exit status 1, which Gremlins counts as
killed, and leaves a fuzz run unbounded. A conformance test
holds `mutation.yml` to the
plan, the matrix and the fan-in.

Run it locally with `scripts/mutation.sh pr origin/main` or
`scripts/mutation.sh full`; or run the shards side by side with
`scripts/mutation.sh shard K/N DIR/shard-K` and gather them with
`scripts/mutation.sh gather DIR`. The script runs Gremlins as
`go run github.com/go-gremlins/gremlins/cmd/gremlins@v0.6.0`, as CI runs its
other tools: the version is verified against the checksum database and never
enters the service's dependencies.
