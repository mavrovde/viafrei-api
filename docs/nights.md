# What runs at night

Heavy tests run once a night, on `main`, and nowhere else: no pull request, no
release proposal, no tag and no push runs one. Heavy are mutation testing,
fuzzing, the store's parity with the frozen views, the scan of a running stack
(DAST), and the load, fault and soak runs. A pull request runs the unit,
integration and contract tests, the linters, the licence, security and image
checks, the latency budgets, the start of the stack on a real database and the
coverage gate.

| Workflow | Runs | Parts | Machines at once | About |
|---|---|---|---|---|
| `mutation-nightly.yml` | every mutant of the scope ([coverage](coverage.md#mutation-testing)) | the packages | 8 | 55 min |
| `fuzz-nightly.yml` | every fuzz target for 5 minutes; Schemathesis with 500 examples an operation ([security checks](security-checks.md)) | a target each, `schema-1` to `schema-4` (a quarter of the operations each), `schema-links` (the walk over all of them) | 4 | 55 min |
| `load-nightly.yml` | soak, spike, stress and every fault ([load tests](load-tests.md)) | `soak`, `spike-stress`, `faults-a`, `faults-b` | 4 | 20 min, 35 when a second machine is asked |
| `checks-nightly.yml` | the store's parity ([parity](parity.md)) and DAST | `parity-1` to `parity-6`, `zap` | 4 | 20 min |

All four start at 05:17 Berlin time and end about 06:15; GitHub may start a
scheduled run up to 45 minutes late. The account's 20 jobs are shared by several
repositories, whose nights are over by then, and the four together hold 20
(`TestTheNightHoldsTwentyJobsAtMost`).

## One mechanism

`scripts/night.sh` decides for each of them (`scripts/night.test.sh`):

- **Nothing new, nothing run.** A night is left out, and counts as green, when the
  newest run passed and judged every part on this very commit. After a green
  repeat on a later commit the next night therefore runs in full.
- **A part that was cut** by its time limit, or whose machine broke, says nothing
  about the code. The night repeats it once by itself, in a run of its own. When
  that is green, the night is green. A night somebody cancelled by hand is not
  repeated by itself.
- **A red night** opens one issue, "The night is red: …", or comments it while it
  is open. The next green run closes it.
- **A release goes out when it is ready; the nights are its insurance.** It waits
  for no night. Only a fault a night found stops it, because a known fault is not
  ready: repair it on `main`, repeat the red parts there, and release then. That
  holds until a later run is green, however old the finding is and whatever was
  cut or cancelled since.
- **Everything else is a notice** in the summary of the release's job, and the
  release goes on: a night that never ran, is still running, was cut, was
  cancelled or lost its machine, a check that could not be made (a scan without a
  report: exit 2, after one repeat), a last green night older than 48 hours, an
  answer GitHub does not give.

```sh
gh workflow run load-nightly.yml --ref main                     # a whole night by hand
gh workflow run load-nightly.yml --ref main -f repeat=<run id>  # the red parts of that run, on main as it is now
```

A finding is not repeated away: on the commit it was made on, its repeat is
refused, and only what was cut may be repeated there. A whole night by hand, and GitHub's own
"Re-run", judge anew on any commit and are not refused.

**What a green night does not say.** It speaks for the commit it ran on. A release
may hold changes that no night has seen yet: what was merged since the last night,
and, after a repeat, what the parts that were not repeated would say of the
repair. The next night judges them, and what it finds then stops the release after.

A repeat takes what passed from the run it repeats, so what judges the parts
together (the load comparison, the parity of every statement, the mutation score)
judges all of them. For mutation testing it runs the packages that changed since
the red night, those that depend on them, and those with a unit that left no
report. Only the newest run on `main` is repeated, within 48 hours; else start a
whole night. When every part passed and what judges them together did not, a
repeat runs every part.

