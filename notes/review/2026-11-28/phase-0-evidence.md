# Phase 0 — mechanical evidence (go-modbus)

- **Code:** baseline `848ec48`; guards run on branch `review/p0` at HEAD
  `cd90091` (one notes-only commit on top), HEAD unchanged before and
  after every guard. The new fuzz target and the `Makefile` change are
  in the working tree, uncommitted (list at the end); `make check`,
  `make fuzz-smoke` and `make fuzz` ran again with them (same HEAD).
- **Toolchain:** go1.27.4 linux/amd64 (`go.mod` go 1.27.4), gofumpt
  v0.12.0, golangci-lint 2.14.0, govulncheck v1.8.0 (the `Makefile` pins);
  Python 3.14.2 with pymodbus 3.13.1 (and 3.16.2 as a drift check) in a
  scratch venv.
- **Date:** 2026-11-28. Guards 23:20:37–23:23:49 (sequential, one job at a
  time); with the new target: `make check` 23:27:48, `make fuzz-smoke`
  23:28:09, `make fuzz` (5 min per target) 23:29:17–23:54:28.
- **Machine:** 5 cores, 19 GB, Linux 7.0.0; a go-ha-catalog agent ran
  heavy commands and a threat-model agent read this worktree in parallel.
  Every fuzz run used two workers (`GOMAXPROCS=2`, which sets the
  `-parallel` default of `go test -fuzz`; the `Makefile` recipes pass no
  `-parallel`).

## Guards

| Guard | Exit | Duration | Summary |
| --- | --- | --- | --- |
| `make check` | 0 | 25 s | vet clean; gofumpt clean; golangci-lint **0 issues** (two warnings: `extra-rules` deprecated, MB-P0-sup-01); `go test -race`: 3 packages ok (root 5.7 s, `modbustest` 1.2 s, `protocol` 1.1 s) |
| `make cover-check` | 0 | 13 s | root 95.8 %, `modbustest` 95.4 %, `protocol` 100.0 % (floor 90) |
| `make vuln` | 0 | 3 s | govulncheck: **No vulnerabilities found** (no dependencies; standard library of go1.27.4) |
| `make race` | — | — | no such target; `make test` is already `-race` |
| `go test -race -count=1 ./...` | 0 | 7 s | no `DATA RACE`; 3 packages ok |
| `go test -race -count=10 ./...` (flake probe) | 0 | 49 s | 30 package runs ok; root 47.1 s for ten runs (4.7 s each, `make test` allows 60 s) |
| `CGO_ENABLED=0 GOARCH=386 go test -count=1 ./...` | 0 | 7 s | 3 packages ok |
| `make fuzz-smoke` (baseline) | 0 | 53 s | four `./protocol` targets, 10 s each, all ok (61 k–191 k execs) |
| `protocol/testdata/cross_check.py`, pymodbus 3.13.1 | 0 | 2 s | **13/13 golden frames match** (4 FC03 requests, 2 FC03 responses, 4 FC03 exceptions, FC06 request, response, exception) |
| same, pymodbus 3.16.2 (latest) | 0 | 2 s | 13/13 match; no drift since 3.13 |
| `make check` (with the new target) | 0 | 21 s | golangci-lint **0 issues**; 3 packages ok |
| `make fuzz-smoke` (with the new target) | 0 | 68 s | five targets ok; `FuzzClientHostileDevice` 52 k execs in 10 s, 21 new interesting inputs |
| `make fuzz`, `FUZZTIME=5m` (with the new target) | 0 | 1511 s | five targets, 5 min each, all PASS; 3.29 M–6.08 M execs per target (table below) |

pymodbus version: `cross_check.py` names "pymodbus 3.13" (comment above the
FC06 vectors); `generate_vectors.py:11` says the pin lives in "the
aiomtec2mqtt venv", a repository not on this machine. 3.13.1 is the last
3.13 release, so it was pinned for the run (MB-P0-sup-03).

## Fuzz targets

| Target | Package | Parse site | Execs (5 min, 2 workers) | Result |
| --- | --- | --- | --- | --- |
| `FuzzDecodeHeader` | `protocol` | `DecodeHeader` (`mbap.go:131-147`) | 4.28 M | ok, 0 new interesting |
| `FuzzDecodeReadHoldingResponse` | `protocol` | `DecodeReadHoldingResponse` (`mbap.go:176-200`) | 4.25 M | ok, 2 new interesting |
| `FuzzDecodeWriteSingleResponse` | `protocol` | `DecodeWriteSingleResponse` (`mbap.go:204-212`) | 4.48 M | ok, 0 new interesting |
| `FuzzFrameRoundTrip` | `protocol` | `EncodeReadHoldingRegisters` → `EncodeFrame` → `DecodeHeader` | 6.08 M | ok, 0 new interesting |
| `FuzzClientHostileDevice` (**new**) | root | `Client.do` framing (`client.go:213-281`), FC03/FC06 result checks (`:167-207`) | 3.29 M | ok, 6 new interesting (56 corpus entries) |

### The new target, `FuzzClientHostileDevice` (`fuzz_test.go`)

The device answers every request with fuzzer-chosen bytes through
`scriptedConn` (`scriptedconn_test.go`), which gained a `reply` hook (the
request frame in, the device's bytes out), a `chunk` cap (one byte per
`Read`, a dripping peer) and a `served` counter. Inputs: operation (FC03 or
FC06), address, count or value, flags, response bytes. Flags patch the
request's transaction id, unit id or a matching length into the response
(so the fuzzer gets past the header often enough to reach the PDU paths),
drip the bytes, run a second transaction on whatever the first left unread,
or start on an already-cancelled context. Seeds: every response and
exception golden frame under `protocol/testdata/`, plus trailing bytes, a
length of 0xFFFF, a truncated PDU, a reply followed by a pre-sent second
reply, and nothing at all (19 seeds).

Invariants, each held against an independent model of `do` (the header is
modelled byte by byte, not through `DecodeHeader`):

- no panic; every call returns within 5 s (hang guard; the scripted
  connection never blocks, `Timeout` is 1 s);
- the request on the wire is exactly `EncodeFrame(tid, unit, pdu)`, `tid ≠ 0`;
- registers only on success, exactly the requested count, equal to the
  codec's decoding of the PDU; an FC06 success only on an exact echo; a
  device exception surfaces as the same `*protocol.ExceptionError`;
- the connection is poisoned (and the socket closed) exactly when the
  header is short, does not decode, or carries another transaction or unit
  id (`ErrTIDMismatch`, `ErrUnitMismatch`), or the PDU is truncated; a fully
  read frame never poisons;
- the client reads exactly one frame's bytes and never more than
  `protocol.MaxFrameLen` (260) per transaction — the allocation bound,
  since `do` allocates what it reads (`client.go:256`, `:275`);
- a poisoned client answers the next call with `ErrNotConnected` and does
  not write; an invalid FC03 count and a cancelled context fail before the
  wire and leave the connection up.

Teeth, measured before the long run: with the poison at the unit-id check
removed (`client.go:271`), the target failed after 1.0 s; with the FC03
count check disabled (`client.go:184`), after 0.6 s. Both mutants were
reverted and their crash files deleted.

`make fuzz-smoke` and `make fuzz` iterate `FUZZ_PKGS ?= ./protocol .`
(`Makefile`), one `go test -fuzz` per target as before; the CI step name
(`ci.yml:92`), `CLAUDE.md` and `README.md` say so.

Crash seeds: none. Neither the 10 s smoke nor the 5-minute run found a
failing input, so nothing was kept under `testdata/fuzz`.

## Error-path coverage

Merged profile of `go test -race -covermode=atomic -coverpkg=./... ./...`
at `cd90091` (a block counts as reached when any test binary reached it),
without the new target. Total 96.8 %.

- **`client.go`** (`do` 86.8 %, every other function 100 %): three blocks no
  test reaches, all in `do` —
  - `:229-230` `EncodeFrame` error: unreachable through the API (both
    request PDUs are 5 bytes, `mbap.go:155`, `:164`);
  - `:234-236` `SetDeadline` failure → poison: never exercised;
  - `:252-254` `Write` failure → poison: never exercised.

  The read-side poison paths (`:258-260`, `:263-265`, `:267-269`,
  `:271-273`, `:277-279`) are covered by the mismatch and truncation tests
  (`client_test.go:465-577`).
- **`protocol/mbap.go`**: 100 %, every error branch reached (the
  `protocol` package alone also reaches 100 %).
- **`modbustest/server.go`** (`NewServer` 84.6 %, `serve` 88.2 %):
  `:66-67` listen failure, `:70-71` non-TCP listener address, `:170-171`
  `DecodeHeader` error, `:174-175` short request PDU, `:194-195`
  `EncodeFrame` error (handler PDU over 253 bytes), `:200-201` write
  failure. Test-helper paths; only `:170-175` are reachable by a client of
  this module, and this module's client never sends such frames.

Reached but not asserted: the FC06 echo mismatch and both exception tests
(`client_test.go:74-116`, `:483-496`) do not check that the connection
survives a fully read but rejected frame (MB-P0-test-03).

## Probes

A throwaway test in a scratch copy of the tree (`git archive HEAD`), not in
the repository:

- Cancelling the context of an FC03 call parked on a 2 s device delay
  returns `modbus: read header: read tcp …: i/o timeout`;
  `errors.Is(err, context.Canceled)` is **false**,
  `errors.Is(err, os.ErrDeadlineExceeded)` true (MB-P0-err-01).
- `DecodeReadHoldingResponse([]byte{0x83, 0x02, 0xFF, 0xFF, 0xFF})` returns
  the exception "illegal data address": a five-byte exception PDU is
  accepted (MB-P0-wire-01).
- `DecodeHeader` with a declared length of 0xFFFF returns
  "declared length 65535 out of range", which wraps no sentinel
  (MB-P0-err-02).

## Findings

M = measured in this phase, I = inferred from reading. No finding is an
open security item: no input made the client panic, hang past its
deadline, read more than one frame or allocate more than 260 bytes per
transaction, so nothing is held.

### MB-P0-err-01 — cancellation and `Close` surface as a device timeout

- **Severity:** medium.
- **Where:** `client.go:251-279` (I/O errors wrapped as `modbus: write`,
  `read header`, `read pdu`), the hook `:298-307`, `Close` `:124-127`.
- **Claim:** when the caller cancels the context, or calls `Close`, during
  a transaction, the hook or `Close` forces an expired deadline and the
  call returns the resulting `os.ErrDeadlineExceeded` (M, probe above). The
  error carries neither `context.Canceled` nor `ErrNotConnected`, so a
  consumer cannot tell "I shut down" from "the device timed out" (I): its
  resilience layer counts a shutdown as a device failure and logs it as one.
  The test (`client_test.go:279-283`) asserts only `err != nil`.
- **Fix:** in `do`, when an I/O error follows `ctx.Err() != nil`, wrap both
  (`fmt.Errorf("modbus: read header: %w: %w", ctx.Err(), err)`); have `Close`
  mark the client closing so an interrupted call wraps `ErrNotConnected`
  (or `net.ErrClosed`). Red tests: `errors.Is(err, context.Canceled)` after
  a cancel, `errors.Is(err, ErrNotConnected)` after `Close`.

### MB-P0-err-02 — three rejection paths carry no sentinel

- **Severity:** low.
- **Where:** `protocol/mbap.go:140` (declared length out of range),
  `:119` (PDU too long), `client.go:185` (FC03 count mismatch), `:203`
  (FC06 echo mismatch).
- **Claim:** these are `fmt.Errorf` without `%w` (M, probe for `:140`); a
  consumer can only match the text, and the module's own tests do
  (`client_test.go:493`, `:593`, `:612`, `contains(err.Error(), …)`).
  `CLAUDE.md` ("Errors") promises wrapped sentinels.
- **Fix:** `ErrLengthOutOfRange` (or wrap `ErrLengthMismatch`) in the codec;
  `ErrCountMismatch` and `ErrEchoMismatch` in the client; tests switch to
  `errors.Is`.

### MB-P0-wire-01 — exception PDUs of any length are accepted

- **Severity:** low.
- **Where:** `protocol/mbap.go:224-228`.
- **Claim:** `requireFunction` turns any PDU of two or more bytes whose
  function code is `fc|0x80` into an `*ExceptionError` (M, probe); the
  Modbus Application Protocol v1.1b3 §7 defines the exception response as
  exactly function code and exception code. The frame is fully consumed, so
  the stream stays in sync; a broken device is reported as a well-formed
  exception instead of a malformed one (I).
- **Fix:** require `len(pdu) == 2` for an exception, else
  `ErrLengthMismatch`; extend `FuzzDecodeReadHoldingResponse` and
  `FuzzDecodeWriteSingleResponse` with "an accepted exception is two bytes";
  golden frames unchanged.

### MB-P0-peer-01 — bytes after a frame are read as the next reply

- **Severity:** note.
- **Where:** `client.go:256-280`, transaction ids `:342-348`.
- **Claim:** the client reads exactly one frame (M, fuzz model); trailing
  bytes stay in the socket and are read as the next transaction's header.
  Garbage poisons the next call (correct). A frame for the next transaction
  id — sequential from 1, so predictable — is accepted as the answer to the
  next request (M, seed "reply followed by a pre-sent second reply"). A
  hostile device gains nothing by this it does not already have; for an
  on-path attacker on plain TCP it is the spoofing item of the threat model
  (I).
- **Fix:** none in the transport proposed here; the threat model decides
  (option: drain readable bytes before a write, or randomise the first
  transaction id).

### MB-P0-test-01 — write-side poison paths untested

- **Severity:** low.
- **Where:** `client.go:234-236` (`SetDeadline` failure), `:252-254`
  (`Write` failure); `:229-230` unreachable.
- **Claim:** no test reaches the two poison paths (M, profile); a
  regression that drops `poisonLocked` there leaves a half-written
  request on a live socket. `:229-230` cannot be reached through the API (I).
- **Fix:** `scriptedConn` knobs `failWrite`, `failSetDeadline`; two tests
  calling `requireNextCallNotConnected`. Keep `:229-230` as defence and
  say so in a comment, or drop it.

### MB-P0-test-02 — `modbustest` error paths untested

- **Severity:** note.
- **Where:** `modbustest/server.go:66-67`, `:70-71`, `:170-171`,
  `:174-175`, `:194-195`, `:200-201`.
- **Claim:** six error blocks of the exported mock device no test reaches
  (M); `:194-195` silently drops the connection when a handler returns a
  PDU over 253 bytes, which a consumer's test would see as an unexplained
  EOF (I).
- **Fix:** a test for an oversize handler PDU and a malformed request
  header; consider `tb.Errorf` on `:194-195` so a broken handler fails the
  consumer's test loudly (phase 1 T).

### MB-P0-test-03 — the "rejected but in sync" half of the poison contract is asserted once

- **Severity:** low.
- **Where:** `client_test.go:74-116` (exception tests), `:483-496` (FC06
  echo mismatch).
- **Claim:** only the FC03 count-mismatch tests (`:579-617`) assert that a
  fully read but rejected frame leaves the connection usable (M). A
  regression that poisons on an exception or on an echo mismatch passes the
  unit tests; `FuzzClientHostileDevice` now catches it (I, by its model).
- **Fix:** a follow-up call in those three tests.

### MB-P0-test-04 — no standing target against a hostile byte stream (closed in the working tree)

- **Severity:** low.
- **Where:** `protocol/fuzz_test.go` (four codec targets), `Makefile:99-111`
  (baseline).
- **Claim:** at the baseline no fuzz target drove `Client.do` (M; plan,
  "Facts"). `FuzzClientHostileDevice` with the `scriptedConn` hooks and
  `FUZZ_PKGS` closes it, uncommitted.
- **Fix:** commit the working-tree files in the phase-0 fix pull request.

### MB-P0-test-05 — local test timeout half of CI's

- **Severity:** note.
- **Where:** `Makefile:58` (`-timeout=60s`), `ci.yml:81` (`-timeout=120s`).
- **Claim:** the two gates disagree (M); the root package needs 4.7 s per
  race run here, so neither is close today.
- **Fix:** one value in both.

### MB-P0-sup-01 — deprecated gofumpt setting in the lint config

- **Severity:** note.
- **Where:** `.golangci.yaml:101` (`extra-rules: true`).
- **Claim:** golangci-lint 2.14.0 warns "`extra-rules` is deprecated,
  please use `extra.group-params`" twice per run (M).
- **Fix:** `extra: { group-params: true }`, rerun `make check`.

### MB-P0-sup-02 — coverage floor and govulncheck are local only

- **Severity:** low.
- **Where:** `.github/workflows/ci.yml` (jobs lint, test, fuzz-smoke);
  `Makefile` comment above the tool pins ("CI does not run it yet") and
  `cover-check` "NOT part of `check`".
- **Claim:** CI runs neither `make cover-check` nor `make vuln` (M,
  reading); a pull request can drop a package under 90 % or pull in a
  vulnerable toolchain path without a red check (I).
- **Fix:** add both as CI jobs (`govulncheck` pinned as in the `Makefile`).

### MB-P0-sup-03 — the pymodbus reference is not pinned in the repository and not run

- **Severity:** low.
- **Where:** `protocol/testdata/generate_vectors.py:11-13`,
  `cross_check.py` (no requirements file; no workflow runs it).
- **Claim:** the version the golden frames are anchored to lives "in the
  aiomtec2mqtt venv", outside this repository (M); the cross-check passes
  with 3.13.1 and 3.16.2 today (M), but nothing reruns it when the codec
  changes (I), although `CLAUDE.md` requires codec changes to come with a
  cross-check.
- **Fix:** `protocol/testdata/requirements.txt` with `pymodbus==3.13.1`
  (or the current release), a `make cross-check` target creating a venv, and
  a CI job on changes under `protocol/`.

### MB-P0-doc-01 — `generate_vectors.py` describes another script

- **Severity:** low.
- **Where:** `protocol/testdata/generate_vectors.py:8-9`, `:18-21`.
- **Claim:** the docstring says the bytes are synthesised "directly from
  pymodbus' encoders", but the script imports only `struct` and `pathlib`
  (`:25-28`) and packs the frames by hand (M); `cross_check.py:5-6` calls
  them "hand-rolled", which is right. The naming convention
  (`fc03_exc__code<c>__________tid…`) matches no file
  (`fc03_exc__code2_illegal_addr_tid0005_uidf7.bin`) and omits `fc06_exc`
  (M).
- **Fix:** docstring: hand-packed, anchored by `cross_check.py`; the real
  naming pattern.

### MB-P0-doc-02 — a library comment names a consumer's endpoints

- **Severity:** note.
- **Where:** `client.go:73-79`.
- **Claim:** the comment justifies the lock-free mirrors with "/api/health
  and every SSE event" — go-mtec2mqtt's endpoints, not this library's (M).
- **Fix:** "health checks and status polling of the consumer".

## Files

Left in the working tree, uncommitted:

- `fuzz_test.go` (new, SPDX header) — `FuzzClientHostileDevice`;
- `scriptedconn_test.go` — `reply`, `chunk`, `served`, `servedBytes`,
  `isClosed`;
- `Makefile` — `FUZZ_PKGS`, both fuzz recipes iterate it;
- `.github/workflows/ci.yml` — fuzz-smoke step name;
- `CLAUDE.md`, `README.md` — the fuzz-smoke lines, `fuzz_test.go` in the
  structure list;
- `notes/review/2026-11-28/phase-0-evidence.md` (this file).

No `held/` file: no open security item.
