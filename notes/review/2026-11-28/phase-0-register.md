# Phase 0 — the dispositions

Branch `review/p0`; the pull request is squashed, its single commits stay
retrievable through the pull request's reference. Sources:
`phase-0-evidence.md` (IDs 01–19), `threat-model.md` (IDs 20–49),
`phase-0-verify.md` (verdicts, IDs 50–59), `phase-0-fix.md` (the fix wave,
with the test or guard of each row), `decisions.md` rows 9–16. Severity is the
verifier's for every medium and for the sampled lows; the rest is the
reviewer's.

MB-P0-sup-20 was held back until this pull request (#6) merged and is
published below (phase 1, MB-P1-doc-52). The threat model and the
verification are published with this pull request.

| ID | Disposition | Test or guard |
| --- | --- | --- |
| MB-P0-err-01 (low; survivor of err-20) | fixed `0e956a1`: `failLocked` wraps `ErrNotConnected` when `Close` retired the socket, else `ctx.Err()`, else `context.DeadlineExceeded` when the context's deadline was the socket deadline and the I/O error is a timeout; the I/O error stays wrapped. `CHANGELOG.md` behaviour change + migration note (decisions 4, 15) | `lifecycle_test.go`: `TestCancelMidFlightReportsContextCanceled`, `TestContextDeadlineMidFlightReportsDeadlineExceeded`, `TestCloseMidFlightReportsNotConnected`, `TestTimeoutAloneIsNoContextError`; real-socket tests in `client_test.go` now assert the class (`Timeout` alone stays `os.ErrDeadlineExceeded` only) |
| MB-P0-err-20 | duplicate of err-01 (verifier) | — |
| MB-P0-conc-20 (low) | fixed `0e956a1`: `Close` swaps the lock-free view to nil and closes the socket instead of forcing a deadline; a closed socket cannot be re-armed by `do`'s `SetDeadline`. Whoever swaps the view owns the close (no double close with `poisonLocked`) | `TestCloseCannotBeUndoneByTransactionDeadline` (gate conn parks `do`'s `SetDeadline`; bound 1 s, measured 8.0 s before) |
| MB-P0-conc-21 (low) | fixed `0e956a1` (decision 15): `Connect` dials outside `mu`; `Close` cancels a running dial through a per-epoch context; a socket that arrives after `Close` is closed and `Connect` returns `ErrNotConnected`; of two racing `Connect` calls the first installed socket wins | `TestCloseDoesNotWaitForDial`, `TestDialFinishingAfterCloseIsDiscarded`, `TestConcurrentConnectKeepsOneSocket`; all lifecycle tests pass `go test -race -count=10` |
| MB-P0-peer-20 (low; survivor of peer-01) | accepted (decision 15), docs `d73fc4e`: `README.md` "Consistency checks" replaces the "can never desynchronise silently" sentence and states that a well-formed unsolicited frame with the next transaction id is taken as the next answer; `SECURITY.md` lists it as out of scope | — (accepted behaviour; `FuzzClientHostileDevice` keeps modelling it, seed "reply followed by a pre-sent second reply") |
| MB-P0-peer-01 | duplicate of peer-20 (verifier) | — |
| MB-P0-err-02 (low; survivor of err-21) | fixed `ab71179`: `protocol.ErrLengthOutOfRange`, `protocol.ErrPDUTooLong`, `modbus.ErrCountMismatch`, `modbus.ErrEchoMismatch`; tests match with `errors.Is`, the `contains` helper is gone | standing guard `TestEveryErrorfWrapsASentinel` (`errwrap_test.go`, in `make check`): parses every non-test source and fails on a `fmt.Errorf` without `%w`; the client fuzz model now asserts `ErrBadProtocolID`, `ErrLengthOutOfRange`, `ErrCountMismatch`, `ErrEchoMismatch` |
| MB-P0-err-21 | duplicate of err-02 (verifier) | — |
| MB-P0-wire-01 (note; survivor of wire-20) | fixed `ab71179`: an exception PDU must be exactly 2 bytes (AP §7), else `ErrLengthMismatch`, frame consumed, no poison. pymodbus 3.13.1 accepts `83 02 FF` and `83 02 DE AD BE EF` as exception 2 (checked in the cross-check venv); the codec follows the specification, the difference is in `CHANGELOG.md`. Golden frames regenerated: byte-identical; `make cross-check` 13/13 | `TestExceptionPDUMustBeTwoBytes`; `FuzzDecodeReadHoldingResponse` and `FuzzDecodeWriteSingleResponse` assert "an accepted exception is two bytes" (`requireExactException`) |
| MB-P0-wire-20 | duplicate of wire-01 (verifier) | — |
| MB-P0-wire-50 (note) | docs `d73fc4e`: `Config.UnitID` states that the unit-id echo is required (TCP §3.1.3), that §4.4.1.3 would let a direct device ignore it, and that such a device is not supported; no code change (verifier) | — |
| MB-P0-api-20 (low) | docs `d73fc4e` (decision 15): `Config.UnitID` documents unit 0 as broadcast behind a serial gateway (TCP §4.4.1.2) and 255 / the device id for a direct device; README bullet. go-mtec2mqtt's `MODBUS_SLAVE` default goes to the consumer wave | — |
| MB-P0-api-21 (note) | fixed `0e956a1`: `Connect` returns `ErrInvalidConfig` for an empty host, a port outside 1..65535 or a negative `Timeout`, before dialling (`New` keeps its signature); `CHANGELOG.md` behaviour change | `TestConnectRejectsInvalidConfig` |
| MB-P0-api-22 (note) | fixed `ab71179`: `EncodeReadHoldingRegisters` refuses address + count past 65535 with `protocol.ErrAddressOutOfRange`; no wire change for valid input (goldens identical, cross-check 13/13); `CHANGELOG.md` behaviour change | `TestFC03AddressRangeOverflow`; `FuzzFrameRoundTrip` asserts accept ⇔ in range; `FuzzClientHostileDevice` expects the sentinel and no write |
| MB-P0-doc-22 (note) | docs `d73fc4e`: README "A failed FC06 may have been applied", `WriteSingleRegister` doc comment | — |
| MB-P0-doc-02 (note; survivor of doc-21) | fixed `0e956a1` (`client.go` comments on the lock-free view and `IsConnected`) and `d73fc4e` (the test comment): no consumer endpoint is named any more | — |
| MB-P0-doc-21 | duplicate of doc-02 (verifier) | — |
| MB-P0-doc-01 (low) | docs `d73fc4e`: `generate_vectors.py` says the frames are hand-packed with `struct` and anchored by `cross_check.py`, points to `requirements.txt` and `make cross-check`, and gives the real naming pattern including `fc06_exc` | — |
| MB-P0-doc-20 (note) | docs `d73fc4e`: `SECURITY.md` (private vulnerability reporting, supported versions, the trust model of decision 6, what is in and out of scope) and a README "Security" section | — |
| MB-P0-test-01 (low) | fixed `578db40`: `scriptedConn` knobs `failWrite`, `failSetDeadline`; the `EncodeFrame` branch in `do` stays as a commented defence (unreachable through the API) | `TestSetDeadlineFailurePoisons`, `TestWriteFailurePoisons` (teeth: mutant without the poison fails both) |
| MB-P0-test-02 (note) | fixed `75da44f`: a handler PDU the codec cannot frame fails the consumer's test via `tb.Errorf`; malformed header, length 0 and truncated PDU are covered. The listen failure and the non-TCP listener address stay untested (not reachable on loopback) | `TestServerReportsOversizeHandlerPDU`, `TestServerDropsMalformedRequests` |
| MB-P0-test-03 (low) | fixed `ab71179`: both exception tests and the echo-mismatch test end with `requireConnectionInSync` (still connected, the next transaction reaches the wire) | `requireConnectionInSync`; `FuzzClientHostileDevice` ("a fully read frame never poisons") |
| MB-P0-test-04 (low) | fixed `a3d67b2` (before this wave): `FuzzClientHostileDevice` in `make fuzz-smoke` | `make fuzz-smoke` (CI job `fuzz-smoke`) |
| MB-P0-test-05 (note) | fixed `477865d`: `TEST_TIMEOUT ?= 120s` in the `Makefile` for `make test` and `make cover-check`; `ci.yml` passes the same value from `env.TEST_TIMEOUT` | — |
| MB-P0-test-20 (low) | fixed `75da44f`: `Bank.read` answers ILLEGAL DATA ADDRESS for a range past 65535 | `TestBankReadDoesNotWrap` |
| MB-P0-test-21 (low) | fixed `75da44f`: `Server.Close` tracks and closes accepted connections and interrupts a `WithDelay` hold (done channel instead of `time.Sleep`) | `TestServerCloseClosesOpenConnections`, `TestServerCloseInterruptsDelay` (bound 2 s) |
| MB-P0-test-50 (note) | fixed `0e956a1` and `ab71179`: mid-flight cancellation, context deadline and `Close` have dedicated deterministic tests on `scriptedConn` (channels, no sleeps); the fuzz model now asserts the header sentinels | `lifecycle_test.go`; `FuzzClientHostileDevice` |
| MB-P0-sup-01 (note) | fixed `477865d`: `.golangci.yaml` `gofumpt.extra.group-params: true`; golangci-lint 2.14.0 prints no deprecation warning | `make lint` |
| MB-P0-sup-02 (low; survivor of sup-25) | fixed `477865d`: CI jobs `cover` (`make cover-check`) and `vuln` (`govulncheck` v1.8.0), plus a weekly schedule | CI jobs `cover`, `vuln` |
| MB-P0-sup-25 | duplicate of sup-02 (verifier) | — |
| MB-P0-sup-03 (low) | fixed `d3deb96` and `477865d`: `protocol/testdata/requirements.txt` pins `pymodbus==3.13.1` by wheel hash (no dependencies); `make cross-check` installs it with `--require-hashes` into `.venv-cross-check` and runs `cross_check.py`; CI job `cross-check`; README, CLAUDE.md and the script say how | CI job `cross-check` |
| MB-P0-sup-21 (low) | fixed `0cd54c7`, `7d35fcb` (decision 9): auto-merge only for a `go_modules` or `github_actions` semver-patch or semver-minor update outside the family; a major and a null or unknown type are never queued. `7d35fcb` replaced the first version with the family's one gate (go-mqtt, go-hamqtt, go-hamapping carry the same file); this repository holds no PAT, so action updates may auto-merge (decision 9) | — (runs only on GitHub) |
| MB-P0-sup-22 (low) | deferred to the owner (decision 10): `sha_pinning_required` is a repository setting; the exact `gh api` call is prepared, not run. Every `uses:` is SHA-pinned with a version comment | — |
| MB-P0-sup-23 (low) | workflow half fixed `477865d` (`release-on-tag.yml` on `v*` only); tag ruleset and immutable releases deferred to the owner (decision 10), calls prepared, not run | — |
| MB-P0-sup-24 (note) | deferred to the owner (decision 10): required checks pinned to app 15368, including the new `cover` and `cross-check`; call prepared, not run | — |
| MB-P0-sup-26 (note) | fixed `477865d`: `persist-credentials: false` on every checkout (ci, codeql, release); the release step takes its token from `env` | — |
| MB-P0-sup-27 (note) | fixed `477865d`: `goimports` pinned (`GOIMPORTS_VERSION ?= v0.39.0`) like the other tools; tracked hooks via `core.hooksPath` accepted (threat model: owner-reviewed changes only) | — |
| MB-P0-sup-20 (low) | fixed `0cd54c7`, `7d35fcb` (decision 9): the auto-merge job runs only for a pull request authored and triggered by `dependabot[bot]`; workflow-level `contents`/`pull-requests: write` (one job); patch or minor `go_modules` or `github_actions` updates outside the family only | — (runs only on GitHub) |

## Guards at `7d35fcb`

`make check` 0, `make cover-check` 0 (root 98.0 %, `modbustest` 96.0 %,
`protocol` 100 %), `make fuzz-smoke` 0 (five targets), `CGO_ENABLED=0
GOARCH=386 go test ./...` 0; the implementer's run at `c14d50d` adds `go test
-race -count=10 ./...` 0 and `make cross-check` 13/13. `actionlint` v1.7.12
over every workflow 0. The new CI jobs and the Dependabot gate run only on
GitHub.

## Open after the merge

Decision 10's settings (`held/phase-0-settings.md`, run by the owner after
the merge, because the required checks name the new jobs); the consumer wave
(go-mtec2mqtt's `MODBUS_SLAVE` default, the bridges on the new error
classes — decision 15, row api-20 and err-01).
