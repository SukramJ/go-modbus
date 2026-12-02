# Phase 1 — register (go-modbus)

Every phase-1 finding of units W and T, the verifier and the pre-merge read,
with its closing status. Dispositions, commits and guards in detail:
`phase-1-fix.md` (and `phase-1-fix-held.md` for the held row); verdicts in
`phase-1-verify.md`, `phase-1-premerge.md`.

| ID | Status (from `phase-1-fix.md`) |
| --- | --- |
| MB-P1-conc-01 | fixed `37e9b91` (#8): `Client.mu` replaced by `slot`, a one-place semaphore taken with the caller's context; a queued call and `Connect` on a connected client return when their own context ends; guards `TestQueuedCallHonoursItsContext`, `TestConnectDoesNotWaitForTransaction`, `FuzzClientInterrupted` |
| MB-P1-err-01 | fixed `a8909d4`: a context whose deadline has passed returns `context.DeadlineExceeded` before `SetDeadline`, without poisoning; `CHANGELOG.md` |
| MB-P1-err-02 | fixed `0821f8b` (verifier's fix): a dial timeout is classed by who owned the deadline — the caller's context (its error) or `Config.Timeout` (`os.ErrDeadlineExc |
| MB-P1-test-01 | fixed `9e51fd2`: golden frames for the largest FC03 response (125 registers, length 253, 259 bytes), FC03 exceptions 05/06/08/0A/0B, FC06 at 0xFFFF/0xFFFF; pymo |
| MB-P1-test-53 | duplicate of test-01 (verifier) |
| MB-P1-test-02 | fixed `0f5e22d`: pipelining counted on the client's side (`scriptedConn`, a request written before the previous response was read); the real-socket test stays a |
| MB-P1-test-54 | duplicate of test-02 (verifier) |
| MB-P1-test-03 | fixed `0f5e22d`: the drop test asserts the poison and that the error is none of `context.Canceled`, `context.DeadlineExceeded`, `ErrNotConnected`; the truncatio |
| MB-P1-test-52 | duplicate of test-03 (verifier) |
| MB-P1-test-04 | fixed `0f5e22d`: the IsConnected, Close and cancel tests interrupt on a "request received" signal from a holding device (`heldServer`) instead of a sleep. The t |
| MB-P1-test-05 | fixed `96b5580`: `FuzzClientInterrupted` cuts a dripping transaction at a fuzzer-chosen read by cancel, context deadline or `Close` and asserts the class and th |
| MB-P1-api-01 | fixed `824b1a2` by documentation: `Header` and `Length()` say it is the PDU length, the MBAP field minus one. The rename to `PDULen()` was not made: the row off |
| MB-P1-wire-01 | fixed `824b1a2`: messages "server device failure" / "server device busy" (AP v1.1b3 §7); identifiers unchanged and documented; `CHANGELOG.md` |
| MB-P1-test-50 | fixed `0557605`: body of `848ec48` restored with the doc-01 module docstring once (139 lines, frames byte-identical) |
| MB-P1-sup-50 | fixed `0f09448`: the target list is its own command (`-e` stops on a build failure), an empty list fails, the count per package is printed; `cover-check` fails  |
| MB-P1-sup-51 | fixed `cd57cc4` (after the coordinator's go-ahead: GitHub-owned, covered by decision 19, already used in go-ha-catalog): on a failure the `fuzz-smoke` job uploa |
| MB-P1-test-51 | fixed `a8909d4`: `deadlineOnly` context (deadline, never done) and `scriptedConn.honourDeadline` reach failLocked's `ctxBound` case deterministically |
| MB-P1-api-50 | fixed `78c20d4`: `Bank` answers a quantity above 125 with ILLEGAL DATA VALUE without a `MaxRead` cap; field and method docs; `CHANGELOG.md` |
| MB-P1-api-51 | fixed `6aa9d1d`: `Server.WithUnitID(id)` — another unit gets exception 0x0B, unit 0 is executed and not answered; default unchanged; `CHANGELOG.md` (Added), REA |
| MB-P1-doc-51 | fixed `9eaafbc`: the example returns on any error before indexing `regs` |
| MB-P1-test-55 | fixed `6dac1e3`: the guard walks the module (testdata and dot-directories skipped) and fails on `errors.New` outside a package-level var. A `%w` of a non-sentin |
| MB-P1-test-56 | fixed `0f5e22d` for the client: the epoch re-check after the dial and the give-up while waiting for the slot are covered. `modbustest/server.go`'s connection-ac |
| MB-P1-test-57 | fixed `0f09448`: `test-cover` uses `TEST_TIMEOUT` |
| MB-P1-api-52 | fixed `78c20d4`: `Bank.Handle` checks the function code first, then length; `CHANGELOG.md` |
| MB-P1-api-53 | fixed `6aa9d1d`: `NewServer` fails the test for a nil handler; a panicking handler → `tb.Errorf`, connection dropped; an accept loop ending for anything but `ne |
| MB-P1-doc-50 | fixed `824b1a2` (`protocol/mbap.go`) and `9eaafbc` (README): "hand-packed golden frames, cross-checked against pymodbus" |
| MB-P1-doc-52 | fixed `849e36e`: MB-P0-sup-20 published in `phase-0-register.md` and `phase-0-fix.md` with the text of the merged workflow (author and actor checks, workflow-le |
| MB-P1-doc-53 | fixed `7554329`, `9eaafbc`, `7ecad98`: `AI_POLICY.md` (no templates, no e2e job), `.gitignore` (e2e entries), "the local gate" in README, CLAUDE.md and the Make |
| MB-P1-sup-52 | fixed `7ecad98`: concurrency groups per event, `cancel-in-progress` only for pull requests; `timeout-minutes` on every job (15, CodeQL 30; release and auto-merg |
| MB-P1-sup-53 | fixed `7ecad98`: `go-version-file: go.mod` in every `setup-go` step |
| MB-P1-sup-54 | fixed `7ecad98`: `# v3.0.4` (annotated tag dereferenced to the pinned SHA); `cd57cc4`: the `cross-check` job runs on Python 3.14.2 from `actions/setup-python` ` |
| MB-P1-sup-55 | fixed `c9d582d`: `.github/CODEOWNERS` (`* @SukramJ`), `reviewers` dropped; the push gap accepted and stated in the workflow comment |
| MB-P1-sup-56 | fixed `7ecad98`: the release fails unless the tagged commit is an ancestor of `origin/main` |
| MB-P1-err-150 | fixed by the coordinator: a `Connect` that gives up waiting for the slot wraps the context error once ("modbus:" once) |

Open after the merge: none in this repository. Decision 19's allow-list and
the fork approval setting run with the owner's settings script (go-ha-catalog
`held/phase-1-settings.sh`, all five libraries).

## Lift wave (2026-12-02, done)

| Consumer | Took | Pull request, merge commit |
| --- | --- | --- |
| go-mtec2mqtt | v0.3.0; `MODBUS_SLAVE` defaults to 247 when absent (decision 15, api-20), an explicit 0 is kept; error classes (err-01): a read cut short by shutdown is no longer a warning | #99 `5ffc6c8` |
| go-keba2mqtt | v0.3.0; error classes (err-01) needed no change, pinned by a test against `modbustest` | #19 `8ba7e4e` |

Follow-up (owner L2-5, note only): `keba-util --unit 0` (the broadcast
address) is accepted.

Releases of the wave, each on the owner's go: go-ha2fabric 0.8.0 (#91
`6c5788d`), go-daikin2mqtt v0.19.0 (#120 `d2e55f5`), go-homeconnect2mqtt
v0.21.0 (#86 `7fa0d8b`), go-keba2mqtt v0.5.0 (#20 `dd3260c`), go-mtec2mqtt
v4.2.0 (#100 `24cf1c9`), go-unifi2mqtt v3.2.0 (#65 `cf02801`),
go-zendure2mqtt v0.17.0 (#88 `ddcb289`). openccu-loom is merged and not
released (owner, 2026-12-02).
