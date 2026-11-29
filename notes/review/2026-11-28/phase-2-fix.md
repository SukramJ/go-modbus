# Phase 2, run 1 — fix dispositions (go-modbus)

Branch `review/p2`, base `55517cb`, 2026-11-29. Inputs: `phase-2-run1.md`,
`phase-2-run1-verify.md` (copied from `held/`, no held item: the verifier
states it holds nothing secret; committed in `1a1c19d`), red tests of the
run (`…/scratchpad/red-p2/`). Decision 20: every confirmed low and every
actionable note fixed. All Go runs `GOMAXPROCS=3`.

| ID | Disposition | Red test | Guard |
| --- | --- | --- | --- |
| MB-P2-conc-01 (low) | fixed `e47849a`: `Connect` re-checks the epoch after `setConnLocked`; if `Close` cancelled it in between, `poisonLocked` retires the socket and `Connect` returns "closed during connect" wrapping `ErrNotConnected`. Ordering: `Close` cancels ≺ swaps `active`; `Connect` stores ≺ reads the epoch, so one side always retires the socket. The comment at the pre-install check (was `client.go:187-189`) corrected; the new one states the argument. Two nil test seams (`beforeInstall`, `afterRetire`) make the window deterministic. `CHANGELOG.md` line extended | `TestCloseDuringInstallDiscardsSocket` (`lifecycle_test.go`): failed before the fix, deterministically ("want ErrNotConnected, got <nil>", 3/3); the run's statistical probe `TestP2CloseVsInstall` 0 / 200 000 after the fix | the same test (deterministic, no sleeps), `-race -count=5` |
| MB-P2-api-01 (low) | fixed `698b6c6`: `WithUnitID(0)` fails the test via `tb.Fatalf` ("unit 0 is the broadcast address …"), the verifier's smaller variant (decision 15); doc and `CHANGELOG.md` "Added" line say so (`WithUnitID` is unreleased, no migration) | `TestWithUnitIDZeroFailsTheTest` (`modbustest/lifecycle_test.go`, `fatalTB`): failed before ("server reported []") | the same test |
| MB-P2-api-02 (note) | fixed `7a4a914`: `Bank.SetUint32(0xFFFF, …)` panics (a programming error in a test) before writing either word; doc line; `CHANGELOG.md` line. The CHANGELOG line for api-01 landed in this commit too (one file staged once) | `TestBankSetUint32RefusesLastRegister` (`modbustest/bank_test.go`): failed before (no panic, register 0 = 0x2) | the same test |
| MB-P2-test-01 (note) | fixed `06702dc`: `scriptedConn` counts `Write` calls; `FuzzClientInterrupted` asserts the count is unchanged across the queued second caller. Test-only, no CHANGELOG line | — (test gap, not a code defect). Mutant check: `do` without the slot → "queued caller wrote 1 frame(s) while the first call held the wire" | `FuzzClientInterrupted` (in `make fuzz-smoke`) |
| MB-P2-doc-01 (low) | fixed `f9b5729`: `phase-1-W.md` table row and section replaced by the text of `phase-1-W-held.md`; `phase-1-fix.md` row replaced by the row of `phase-1-fix-held.md` (with #8); `phase-1-register.md` row → "fixed `37e9b91` (#8) …"; the "held … Untracked" headers of `phase-1-verify.md` and `phase-1-premerge.md` rewritten | `make notes-check` failed before ("MB-P1-conc-01 is published in a *-held.md file, but its placeholder remains", 3 lines) | `make notes-check`, part of `make check` (`5515ef7`: README, CLAUDE.md): fails when a `(held) ID` placeholder (a table row or heading in `notes/`) remains while a tracked `*-held.md` names the ID. Keyed on the published held file, not on `held/`: `held/` is untracked and keeps its files after publication, so "held/ has no file" would never fire locally and always in CI |
| MB-P2-sup-01 (note) | fixed `9bb41cb`: `codeql.yml` has no matrix, so a second job `codeql (actions)` (`languages: actions`, `build-mode: none`, same SHA pins, `persist-credentials: false`, `timeout-minutes: 15`). The required check `codeql (go)` keeps its name. Not added to branch protection (a settings change, owner's) | — | yamllint (key-duplicates on) clean; runs on the pull request |
| MB-P2-doc-02 (note) | fixed in the release-prep commit (last on the branch): `## [Unreleased]` → `## [0.3.0] - 2026-11-29`, the stray blank line in "Changed" removed (decision 3) | — | `release-on-tag.yml` fails without the section |
| MB-P2-doc-03 (note) | fixed `f9b5729`: `phase-1-fix.md` "Python 3.14 (minor pinned)" | — | — |

## Gates (at the head before the release-prep commit)

| Run | Result |
| --- | --- |
| `make check` (incl. `notes-check`) | exit 0, golangci-lint 0 issues |
| `make cover-check` | root 99.4 %, `modbustest` 95.6 %, `protocol` 100.0 % |
| `go test -race -count=5 -timeout=600s ./...` | 3 packages ok |
| `make cross-check` | 21/21 frames match pymodbus, no drift |
| `make fuzz-smoke` | 6 targets ok |
| `yamllint -d '{extends: relaxed, rules: {key-duplicates: enable, line-length: disable}}' .github` | clean |

Not run: `actionlint` (not installed); the `codeql (actions)` job runs only
on GitHub.
