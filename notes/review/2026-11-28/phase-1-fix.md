# Phase 1 — fix wave (go-modbus)

Branch `review/p1`, from `12f089f`. One implementer, no sub-agents.
Inputs: `phase-1-W.md`, `phase-1-T.md` and the phase-1 verification; the
verifier's verdicts, duplicates, severities and better fixes were applied
(err-02's deterministic classing and test, test-50's in-place guard).
Decision 20: every confirmed medium, low and actionable note is fixed; a
note without an action is accepted with a reason. Duplicates are closed
through their survivor. A held row joins this table when its pull
request merges.

## Commits

| Commit | Subject |
| --- | --- |
| `0557605` | fix(protocol): restore the golden-frame generator, gate it in cross-check |
| `37e9b91` | fix(client): a queued call honours its own context |
| `a8909d4` | fix(client): a past context deadline does not poison the connection |
| `0821f8b` | fix(client): class a dial timeout by who owned the deadline |
| `9e51fd2` | test(protocol): golden frames at the codec's limits |
| `96b5580` | test(client): fuzz interruptions at a chosen read and a queued caller |
| `0f5e22d` | test(client): assertions with teeth, no sleeps for ordering |
| `6dac1e3` | test: the error-wrap guard walks the whole module and checks errors.New |
| `78c20d4` | fix(modbustest): Bank enforces the FC03 limit and checks the function first |
| `6aa9d1d` | feat(modbustest): WithUnitID; a broken handler fails the test, not the binary |
| `824b1a2` | fix(protocol): exception names as in v1.1b3; document Header.Length |
| `9eaafbc` | docs(readme): example checks the error first, current gate and server options |
| `0f09448` | build: fuzz gates fail when nothing was fuzzed; timeout for test-cover |
| `7ecad98` | ci: keep main runs, job timeouts, Go version from go.mod, release only main |
| `c9d582d` | ci(dependabot): review requests through CODEOWNERS, note the push gap |
| `7554329` | docs: drop text copied from sibling repositories |
| `849e36e` | docs(review): publish MB-P0-sup-20 with the text matching the merged workflow |
| `cd57cc4` | ci: keep failing fuzz inputs, fixed Python for the cross-check |

## Red runs

Each code defect's test was written and run against the code before its
fix (output in the session scratchpad, `red-*.txt`):

- `TestPastContextDeadlineDoesNotPoison`: `modbus: write: context deadline
  exceeded: i/o timeout`, connection poisoned.
- `TestConnectTimeoutClassedByDeadlineOwner` (fake dialer, both error
  shapes net produces): `Config.Timeout` alone reported as
  `context.DeadlineExceeded` (context shape); a context deadline reported
  as `i/o timeout` without the context class (poll shape).
- `TestBankReadQuantityProtocolLimit`: count 126 answered with a 252-byte
  register dump, 0x7FFF and 0xFFFF with ILLEGAL DATA ADDRESS;
  `TestBankChecksFunctionBeforeLength`: FC16 with its real length answered
  ILLEGAL DATA VALUE.
- `TestServerWithUnitID` (API stubbed): another unit answered;
  `TestServerReportsPanickingHandler`: the handler's panic aborted the
  test binary.
- `TestExceptionErrorMessages` with the v1.1b3 names: failed on "slave
  device failure/busy".
- `make cross-check` with the generator of `12f089f`: exit 2 (it did not
  run); with a stray `.bin`: exit 2; `cross_check.py` with an unchecked
  `.bin`: exit 1.
- `make fuzz-smoke` with a compile error in `protocol/`: fails (was exit
  0); with a package without targets: fails.
- Guards on existing behaviour, teeth shown by a mutant:
  `TestSocketDeadlineFromContextReportsDeadlineExceeded` (failLocked
  without the `ctxBound` case: 5/5 fail, was 4/30 by chance);
  `TestConcurrentCallsNeverPipeline` (slot released right after taking
  the connection: fails); the error-wrap guard (a temporary package with
  `errors.New` in a function and an unwrapped `fmt.Errorf`: both
  reported).

## Dispositions

| ID | Disposition | Test or guard |
| --- | --- | --- |
| MB-P1-conc-01 (medium) | fixed `37e9b91` (#8; "fix(client): a queued call honours its own context"), the verifier's fix: `Client.mu` replaced by `slot`, a one-place semaphore (`chan struct{}`, cap 1). `do` takes it with `acquireSlot(ctx)` — a non-blocking attempt first (an uncontended call behaves exactly as before, including `ErrNotConnected` before a context error), then a `select` with `ctx.Done()`; the `ctx.Err()` check after taking the slot stays (a free slot and a done ctx can race). `Connect`'s "already connected" check reads `c.active.Load()`; its install step takes the slot with `acquireSlot(ctx)` and closes the dialled socket if the context ends first. `Close` takes the slot unconditionally after closing the socket (it still waits for the interrupted transaction to unwind). Channel waiters are FIFO, so fairness is no worse than `sync.Mutex`. The `Client` and `do` comments are corrected. No API change; `CHANGELOG.md` line and README sentence written neutrally | Red: `TestQueuedCallHonoursItsContext` and `TestConnectDoesNotWaitForTransaction` (`lifecycle_test.go`, W's two red tests adapted) failed at `12f089f` after 8.0 s each (queued call: `modbus: context deadline exceeded` after the transaction ahead; `Connect` returned nil after 8.0 s), green after the fix (0.10 s / 0.00 s). The first also asserts that a cancelled queued call reports `context.Canceled` and leaves the connection up. Standing guard: `FuzzClientInterrupted` (`96b5580`, in `make fuzz-smoke`) runs a second caller with a 1 ms deadline while the first holds the slot; mutant (`acquireSlot` = unconditional `lockSlot`) fails it ("queued caller ignored its deadline"). `TestConnectContextEndsWhileWaitingForSlot` covers the install-step give-up |
| MB-P1-err-01 (low) | fixed `a8909d4`: a context whose deadline has passed returns `context.DeadlineExceeded` before `SetDeadline`, without poisoning; `CHANGELOG.md` | `TestPastContextDeadlineDoesNotPoison` |
| MB-P1-err-02 (low) | fixed `0821f8b` (verifier's fix): a dial timeout is classed by who owned the deadline — the caller's context (its error) or `Config.Timeout` (`os.ErrDeadlineExceeded` only); the net error keeps its text (`%v`), other dial errors stay wrapped; `CHANGELOG.md` behaviour change + migration note, README | `TestConnectTimeoutClassedByDeadlineOwner` (deterministic, no network) |
| MB-P1-test-01 (low; survivor of test-53) | fixed `9e51fd2`: golden frames for the largest FC03 response (125 registers, length 253, 259 bytes), FC03 exceptions 05/06/08/0A/0B, FC06 at 0xFFFF/0xFFFF; pymodbus agrees (21/21); Go golden tests and a 125-register read through the client. No codec change, the 13 old frames unchanged. MBAP length 254 is unreachable for FC03/FC06 (largest PDU 252), stated in the generator | `cross_check.py` fails on a `.bin` it does not check |
| MB-P1-test-53 | duplicate of test-01 (verifier) | — |
| MB-P1-test-02 (note; survivor of test-54) | fixed `0f5e22d`: pipelining counted on the client's side (`scriptedConn`, a request written before the previous response was read); the real-socket test stays as a smoke test with a corrected comment | `TestConcurrentCallsNeverPipeline` |
| MB-P1-test-54 | duplicate of test-02 (verifier) | — |
| MB-P1-test-03 (low, verifier; survivor of test-52) | fixed `0f5e22d`: the drop test asserts the poison and that the error is none of `context.Canceled`, `context.DeadlineExceeded`, `ErrNotConnected`; the truncation test asserts `io.ErrUnexpectedEOF` | the two tests |
| MB-P1-test-52 | duplicate of test-03 (verifier) | — |
| MB-P1-test-04 (note) | fixed `0f5e22d`: the IsConnected, Close and cancel tests interrupt on a "request received" signal from a holding device (`heldServer`) instead of a sleep. The two deadline-hook tests keep a 50 ms window: accepted, an absence can only be observed over a window, and a slow machine makes them weaker, never flaky (comment in the test) | — |
| MB-P1-test-05 (note) | fixed `96b5580`: `FuzzClientInterrupted` cuts a dripping transaction at a fuzzer-chosen read by cancel, context deadline or `Close` and asserts the class and the poison; optionally a second caller with its own short deadline waits for the slot (`scriptedConn.beforeRead`) | `make fuzz-smoke` (2 root targets) |
| MB-P1-api-01 (note) | fixed `824b1a2` by documentation: `Header` and `Length()` say it is the PDU length, the MBAP field minus one. The rename to `PDULen()` was not made: the row offers the doc fix, and no other break shares a release with it (decision 4) | — |
| MB-P1-wire-01 (note) | fixed `824b1a2`: messages "server device failure" / "server device busy" (AP v1.1b3 §7); identifiers unchanged and documented; `CHANGELOG.md` | `TestExceptionErrorMessages` |
| MB-P1-test-50 (medium) | fixed `0557605`: body of `848ec48` restored with the doc-01 module docstring once (139 lines, frames byte-identical) | `make cross-check` (and so the CI job) runs the generator in place, then `git diff --exit-code` and `git status --porcelain` on `protocol/testdata/*.bin` |
| MB-P1-sup-50 (low) | fixed `0f09448`: the target list is its own command (`-e` stops on a build failure), an empty list fails, the count per package is printed; `cover-check` fails on an empty package list | the recipes themselves (red runs above) |
| MB-P1-sup-51 (low) | fixed `cd57cc4` (after the coordinator's go-ahead: GitHub-owned, covered by decision 19, already used in go-ha-catalog): on a failure the `fuzz-smoke` job uploads `testdata/fuzz/` and `protocol/testdata/fuzz/` (`actions/upload-artifact` `cf430e0…` # v7.0.2, 30 days); permissions stay `contents: read` | — (runs only on GitHub) |
| MB-P1-test-51 (low) | fixed `a8909d4`: `deadlineOnly` context (deadline, never done) and `scriptedConn.honourDeadline` reach failLocked's `ctxBound` case deterministically | `TestSocketDeadlineFromContextReportsDeadlineExceeded` (mutant 5/5) |
| MB-P1-api-50 (low) | fixed `78c20d4`: `Bank` answers a quantity above 125 with ILLEGAL DATA VALUE without a `MaxRead` cap; field and method docs; `CHANGELOG.md` | `TestBankReadQuantityProtocolLimit` |
| MB-P1-api-51 (low) | fixed `6aa9d1d`: `Server.WithUnitID(id)` — another unit gets exception 0x0B, unit 0 is executed and not answered; default unchanged; `CHANGELOG.md` (Added), README | `TestServerWithUnitID` |
| MB-P1-doc-51 (low) | fixed `9eaafbc`: the example returns on any error before indexing `regs` | — |
| MB-P1-test-55 (note) | fixed `6dac1e3`: the guard walks the module (testdata and dot-directories skipped) and fails on `errors.New` outside a package-level var. A `%w` of a non-sentinel is not detected: accepted, it needs type information the AST guard does not have | `TestEveryErrorfWrapsASentinel` |
| MB-P1-test-56 (note) | fixed `0f5e22d` for the client: the epoch re-check after the dial and the give-up while waiting for the slot are covered. `modbustest/server.go`'s connection-accepted-after-Close and write-failure blocks: accepted, race windows of the test helper with no consumer-visible behaviour | `TestCloseBetweenDialAndInstallDiscardsSocket`, `TestConnectContextEndsWhileWaitingForSlot` |
| MB-P1-test-57 (note) | fixed `0f09448`: `test-cover` uses `TEST_TIMEOUT` | — |
| MB-P1-api-52 (note) | fixed `78c20d4`: `Bank.Handle` checks the function code first, then length; `CHANGELOG.md` | `TestBankChecksFunctionBeforeLength` |
| MB-P1-api-53 (note) | fixed `6aa9d1d`: `NewServer` fails the test for a nil handler; a panicking handler → `tb.Errorf`, connection dropped; an accept loop ending for anything but `net.ErrClosed` is logged; `CHANGELOG.md` | `TestNewServerRejectsNilHandler`, `TestServerReportsPanickingHandler` |
| MB-P1-doc-50 (note) | fixed `824b1a2` (`protocol/mbap.go`) and `9eaafbc` (README): "hand-packed golden frames, cross-checked against pymodbus" | — |
| MB-P1-doc-52 (note) | fixed `849e36e`: MB-P0-sup-20 published in `phase-0-register.md` and `phase-0-fix.md` with the text of the merged workflow (author and actor checks, workflow-level permissions, `go_modules` and `github_actions`); the stale held text that #6 had appended to `phase-0-fix.md` is gone. The permissions were not moved to the job (a workflow permission change is not this wave's to make; one job, same effect) | — |
| MB-P1-doc-53 (note) | fixed `7554329`, `9eaafbc`, `7ecad98`: `AI_POLICY.md` (no templates, no e2e job), `.gitignore` (e2e entries), "the local gate" in README, CLAUDE.md and the Makefile help, `codeql.yml` (no `build` job) | — |
| MB-P1-sup-52 (note) | fixed `7ecad98`: concurrency groups per event, `cancel-in-progress` only for pull requests; `timeout-minutes` on every job (15, CodeQL 30; release and auto-merge 15) | — |
| MB-P1-sup-53 (note) | fixed `7ecad98`: `go-version-file: go.mod` in every `setup-go` step | — |
| MB-P1-sup-54 (note) | fixed `7ecad98`: `# v3.0.4` (annotated tag dereferenced to the pinned SHA); `cd57cc4`: the `cross-check` job runs on Python 3.14 (minor pinned) from `actions/setup-python` `6d4fd22…` # v7.1.0 (same go-ahead as sup-51) | — |
| MB-P1-sup-55 (note) | fixed `c9d582d`: `.github/CODEOWNERS` (`* @SukramJ`), `reviewers` dropped; the push gap accepted and stated in the workflow comment | — |
| MB-P1-sup-56 (note) | fixed `7ecad98`: the release fails unless the tagged commit is an ancestor of `origin/main` | — |

`CHANGELOG.md` carries a line for every behaviour or API change above
(decision 4); there is no API break.

## Guards at the end of the wave

HEAD `849e36e`, go1.27.4 linux/amd64, golangci-lint 2.14.0, gofumpt
v0.12.0; every Go run `GOMAXPROCS=2`, `-p 2`.

| Guard | Exit | Summary |
| --- | --- | --- |
| `make check` | 0 | vet, gofumpt clean, golangci-lint 0 issues, `go test -race` 3 packages ok |
| `make cover-check` | 0 | root 99.4 %, `modbustest` 95.5 %, `protocol` 100.0 % (floor 90) |
| `go test -race -count=10 -timeout=600s ./...` | 0 | 3 packages ok (root 14.0 s for ten runs) |
| `CGO_ENABLED=0 GOARCH=386 go test -count=1 ./...` | 0 | 3 packages ok |
| `make fuzz-smoke` (`GOFLAGS=-parallel=2`) | 0 | `./protocol` 4 targets, root 2 targets, 10 s each |
| `make cross-check` | 0 | generator in place without drift; 21/21 golden frames match pymodbus 3.13.1 (rerun after `cd57cc4`) |

## After the pre-merge read

| ID | Disposition | Guard |
| --- | --- | --- |
| MB-P1-err-150 (note, pre-merge read) | fixed by the coordinator: a `Connect` that gives up waiting for the slot wraps the context error once ("modbus:" once) | `TestConnectContextEndsWhileWaitingForSlot` counts the prefix (red before) |

## Not done here

- The workflow changes run only on GitHub; they were YAML-parsed, not
  exercised.
- No push, no version bump, no tag.
