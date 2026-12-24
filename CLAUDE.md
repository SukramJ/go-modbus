# CLAUDE.md — AI Assistant Guide for go-modbus

## Project Overview

**go-modbus** is a minimal, dependency-free, pure-Go **Modbus-TCP client
library**: an MBAP/PDU codec for FC03 (Read Holding Registers) and FC06
(Write Single Register), a single-connection sequential client, and an
exported mock device for tests. It is a **library module**, not a daemon —
no `main` package, no binaries, no Docker image, no config file.

The code was extracted from go-mtec2mqtt's `internal/modbus` when
go-keba2mqtt needed the same transport. Both bridges import it as a
regular `go.mod` dependency.

## Key Characteristics

- **Language**: Go 1.27+ (see `go.mod`).
- **Module path**: `sukramj.dev/go-modbus`.
- **License: MIT.** Every Go source file starts with:
  ```go
  // SPDX-License-Identifier: MIT
  // Copyright (C) 2026 The go-modbus Authors.
  ```
  (`AUTHORS`); a file with a portion of another project names it on the
  second line. [`docs/provenance.md`](docs/provenance.md) has the rules for
  heads and sources, `script/headercheck` checks them with the tests.
- **Zero third-party dependencies** — deliberately, including in tests.
  `go.mod` has no `require` block; keep it that way.
- **Scope is narrow on purpose.** Only the function codes a consumer
  actually speaks. Add a function code when a bridge needs it, with
  golden frames and a fuzz target, not speculatively.
- **No policy in the transport.** No retry, reconnect, backoff or request
  pacing: the client poisons a broken connection and reports
  `ErrNotConnected`; consumers own resilience and device-specific pacing
  (e.g. the KEBA P40's 0.5 s read / 5 s write intervals live in
  go-keba2mqtt).

## Repository Structure

```
client.go               package modbus: Config, Client (Connect/Close/IsConnected/ReadHoldingRegisters/WriteSingleRegister), deadline hook
observer.go             Config.Observer events: Event, EventKind, request/connection reporting (no register values)
observer_test.go        observer events against modbustest.Server
client_test.go          client behaviour against modbustest.Server
lifecycle_test.go       cancel / context deadline / Close / dial interleavings, forced through scriptedConn
errwrap_test.go         standing guard: every fmt.Errorf in the module wraps an error (%w), every errors.New is a package-level sentinel
scriptedconn_test.go    in-memory net.Conn that pins the exact instant a read completes (cancel-hook races)
protocol/mbap.go        MBAP header + FC03/FC06 PDU encode/decode, ExceptionError
protocol/*_test.go      golden-frame tests and fuzz targets
fuzz_test.go            client fuzz target against a hostile device (scriptedConn with a reply hook)
fuzz_interrupt_test.go  client fuzz target: cancel / context deadline / Close at a chosen read, a queued caller
protocol/testdata/      golden frames (generate_vectors.py, hand-packed) + cross_check.py against pymodbus (requirements.txt)
modbustest/server.go    exported mock device: Server, Handler, FC03/FC06/Exception helpers
modbustest/bank.go      Bank: simulated holding-register file (read-only addresses, read cap, write log, write hook)
.github/workflows/      ci.yml (lint, test matrix, cover, vuln, fuzz-smoke, cross-check), codeql.yml, release-on-tag.yml (v* tags), dependabot-auto-merge.yml
SECURITY.md             reporting channel and trust model
docs/provenance.md      where the files and the Modbus facts come from; checked by script/headercheck
.githooks/              pre-commit hook blocking direct commits on main/master
```

## Development Commands

All defined in the `Makefile` (`make help` lists them):

```sh
make setup       # install pinned gofumpt/golangci-lint/govulncheck/goimports, git hooks
make test        # go test -race -count=1 -timeout=$(TEST_TIMEOUT) ./... (120s, as in CI)
make check       # vet + fmt-check + lint + test — the local gate (no hook runs it; run it before you push)
make fuzz-smoke  # 10 s per Fuzz target in ./protocol and the root (CI gate)
make fuzz        # FUZZTIME (default 5m) per target
make cover-check # per-package coverage gate (COVER_MIN, default 90; script/ is exempt; CI job cover)
make vuln        # govulncheck (CI job vuln)
make cross-check # rerun the generator (no drift), then the golden frames against the pinned pymodbus (CI job cross-check)
```

## Code Conventions

- **Formatting**: `gofumpt` + `goimports -local sukramj.dev/go-modbus`.
- **Logging**: `log/slog` only; the client logs connect/disconnect at info.
  Per-request detail goes to `Config.Observer`, not the log; an
  `Event` must never gain a field carrying register contents.
- **Errors**: sentinel errors are wrapped, never compared with `==`;
  every `fmt.Errorf` wraps with `%w` and every `errors.New` is a
  package-level sentinel (`errwrap_test.go` enforces both);
  device exceptions surface as `*protocol.ExceptionError` (`errors.AsType`).
  A call ended by the caller wraps `context.Canceled` /
  `context.DeadlineExceeded`, one ended by `Close` wraps `ErrNotConnected`.
- **Wire correctness is anchored externally**: change the codec only
  together with golden frames regenerated and `make cross-check` green.
- **Git hooks**: `make hooks` blocks direct commits on `main`/`master`.
- **Commit style**: Conventional Commits with a scope
  (`feat(client): …`, `fix(protocol): …`, `chore(deps): …`).
- **Releases**: add a `## [x.y.z] - date` section to `CHANGELOG.md`, then
  tag `vx.y.z`; `release-on-tag.yml` publishes that section as the
  GitHub release (it fails if the section is missing). Consumers pin the
  exact version.
- **API stability**: v0.x. Exported names are used by both bridges; a
  breaking change means updating go-mtec2mqtt and go-keba2mqtt in step.
