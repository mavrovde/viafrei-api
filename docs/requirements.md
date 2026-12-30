# Requirement report

Every test that verifies a numbered requirement of the
[technical specification](https://github.com/mavrovde/viafrei-api/wiki/Technical-Specification)
says so with its first line (TEST-001):

```go
func TestReadyzFailsWithoutStorage(t *testing.T) {
	req.Covers(t, "FR-SVC-004")
	...
}
```

`req.Covers` writes one `REQ-ID: <id>` line into the test's output, so
`go test -json` records it under the test's name. `cmd/reqreport` then maps
the test results to the requirement catalogue (TEST-002).

## Inputs

| File | What it is |
|---|---|
| `test/requirements/catalogue.tsv` | Every requirement of the [Traceability Matrix](https://github.com/mavrovde/viafrei-api/wiki/Spec-Traceability-Matrix): ID, keyword (MUST, SHOULD, MAY), verification method, test level and the page that defines it. Generated from a wiki checkout with `make catalogue WIKI=<path>`; never edited by hand. |
| `test/requirements/scope/X.Y.Z.txt` | The milestone's scope: the automated MUST rows (methods Unit, Handler, Contract, Mapping, Parity, Security, Config, Lint) that must carry a passing test from that milestone on. The newest file is the milestone in progress. A milestone adds IDs to the next file; it never removes one without a recorded decision. |
| `go test -json` output | One file per level: `unit` and `integration` in CI. |

## What fails the build

`reqreport check` exits 1 and names each finding:

- an in-scope requirement without a passing test;
- a test that carries an ID the catalogue does not hold (a typo guard);
- a scope entry that is not in the catalogue, not a MUST row, or verified by a
  method that does not run on every pull request (Load, Docs, Review, Ops,
  Threat);
- a failed test;
- a leaf test that ran longer than 2 s (TST-012), or a test with subtests that
  took longer than 10 s beside them: what it does itself is the world its
  subtests share, a database as a rule, made once. The machines that
  run the tests are shared: `reqreport again` runs each test past the bound
  twice more in the job that measured it, and the median of the three is judged
  (`check -again`). What is still past it is measured three times more in the
  job that judges, on another machine (`again -first`, `check -elsewhere`), and
  the lower of the two medians is judged: a slow test is slow on both machines,
  and a slow machine alone fails nothing. A test the first machine alone found
  slow is named in the report. Neither bound is ever widened, and tests past
  it that took more than two minutes together, with their subtests, are judged
  by the time they have. Each measurement is a process of its own, so what a
  process does once counts in each. The leaf is held to 2 s and what a
  parent takes itself to 10 s; the total of a table of subtests is held only by
  the timeouts of its package and its job.

  The second machine can be slow as well. It is asked only about a test the
  first found slow, so it never fails one the first found quick, and it is not
  excused: past the bound on both is a finding, which states both medians,
  because nothing tells a slow machine from slow code there. Running the
  `Coverage gate` job again measures on a third machine.

It exits 2, never 0, when it cannot read an input: an empty or malformed
catalogue, an empty scope, a result file with no test result or with a line
that is not test JSON (TST-011). Its last line says what it read: the
catalogue rows, the scope, the tests and result files, and how many
requirements are covered.

## Outputs

CI's `Coverage gate` job writes the report after the unit and integration
tests of every tree, prints it into the job summary and puts it into the
`coverage` artifact:

- `requirement-report.md`: the findings, every in-scope row with its test
  count, and every covered requirement with each test, its level, result and
  time.
- `test-completion-report.md`: a draft of the test completion report in the
  shape of the wiki's
  [Test Documentation Templates](https://github.com/mavrovde/viafrei-api/wiki/Test-Documentation-Templates),
  section 2, with every figure this run knows filled in and the rest marked
  *to complete*. The maintainers complete it for the release
  ([RELEASING.md](RELEASING.md)).

Locally, `make report` runs the unit tests and writes `requirement-report.md`.
Integration-only requirements show as uncovered there; CI reads both levels.

## The catalogue and the wiki

CI never reads the wiki, so nothing checks automatically that
`catalogue.tsv` still matches the Traceability Matrix. The check is manual:
after a change to a spec page, regenerate the catalogue from a wiki checkout
with `make catalogue WIKI=<path>` and commit the diff, if any, with the change
that needs it. A review of a pull request that cites a new requirement ID
checks that the catalogue holds it; `reqreport check` refuses an unknown ID.
