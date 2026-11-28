# Whole-codebase review, November 2026

Owner decision 2026-11-28: the five libraries under `sukramj.dev`
(go-ha-catalog, go-modbus, go-mqtt, go-hamqtt, go-hamapping) get a review
modelled on go-fabric's Review II (`go-fabric/notes/review/2026-11-13/`) as
go-fabric-ui and go-ha2fabric adapted it. Goal: every weakness found and
eliminated, over every aspect. This repository goes first, together with
go-ha-catalog (decision 2, bottom-up).

go-modbus is a dependency-free Modbus-TCP client: an MBAP/PDU codec for
FC03 and FC06, one sequential client per connection, and an exported mock
device. The device on the other end of the socket is the attacker
(decision 6); go-mtec2mqtt and go-keba2mqtt are the consumers.

This file is the plan. It holds no finding. Every statement about the code
carries a `file:line` read at the baseline; every size is an estimate and
says so.

## Pins and baseline

| Pin | Value | Source |
| --- | --- | --- |
| Baseline HEAD | `848ec486baac0fb781ef41246c6a4d0b30b83a08` (origin/main after #5, 2026-11-28) | `git rev-parse origin/main` after `git fetch` |
| Review branch | `review/p0`, worktree `../go-modbus-review` | — |
| Version | `v0.2.0` (latest tag) | `git describe --tags`, `CHANGELOG.md` |
| Go | `1.27.4`; no `require` block (decision of the repository) | `go.mod` |
| Wire reference | Modbus Application Protocol v1.1b3 and Modbus Messaging on TCP/IP v1.0b; golden frames from pymodbus (`protocol/testdata/generate_vectors.py`) | `CLAUDE.md`, "Code Conventions" |
| Consumers | go-mtec2mqtt, go-keba2mqtt (both at `v0.2.0`) | `grep` over the sibling `go.mod` files |

## Owner decisions

`decisions.md` carries them: rows 1–8 are the family decisions of
2026-11-28, the same in all five repositories.

| Decision | Choice |
| --- | --- |
| Cut | **Compact, three phases** (decision 1): 0 basis, 1 full pass, 2 convergence |
| Order | go-ha-catalog and go-modbus first, then go-mqtt, go-hamqtt, go-hamapping (decision 2); the go-fabric-server audit after all five (decision 5) |
| Releases | **One tag at the end** of this repository's review (decision 3); then go-mtec2mqtt and go-keba2mqtt lift it in the consumer wave |
| API | **Breaks allowed** with a `CHANGELOG.md` line and a migration note (decision 4) |
| Trust | **The caller trusted, the peer not** (decision 6): the Modbus device or gateway, and anything on the path to it, is hostile |
| Process | As go-ha2fabric (decision 7): Opus for every role, at most five agents for review and verification (counted with go-ha-catalog), at most two implementers, no sub-agents in implementer briefs, one fresh session per phase, one fix pull request per phase, open security items held back, owner questions as a wizard |

## What is in this directory, and what is not

The plan (this file), the owner's decisions (`decisions.md`), the threat
model (`threat-model.md`, phase 0), the dispositions of every finding
(`phase-<N>-register.md`) and the working reports
(`phase-<N>-<unit>.md`). Inventories go to
`notes/reads/read-review-p<N>-<unit>.md`.

A report that mentions a security item still open is not committed until the
pull request that fixes it. Meanwhile held files live in `held/` of the review
worktree, untracked and listed in `.git/info/exclude`.

## The tree the phases are sized from

Measured at the baseline with `git ls-files | xargs wc -l`.

| Area | Lines | Read by |
| --- | --- | --- |
| `client.go` (Config, Client, `do`, deadline hook, poisoning) | 349 | phase 1 W |
| `protocol/mbap.go` (MBAP header, FC03/FC06 PDUs, `ExceptionError`) | 232 | phase 1 W |
| `modbustest/server.go`, `modbustest/bank.go` (exported mock device) | 381 | phase 1 T |
| tests (`client_test.go`, `scriptedconn_test.go`, `protocol/*_test.go`, `modbustest/*_test.go`) | 1 441 | phase 1 T; W reads the tests of its files |
| `protocol/testdata/*.py` (pymodbus vectors, cross-check) | 269 | phase 1 T |
| `.github/workflows/` (4), `dependabot.yml`, `Makefile`, `.golangci.yaml`, `.githooks/` | 500 (about) | phase 1 T |
| `README.md`, `CLAUDE.md`, `CHANGELOG.md`, `AI_POLICY.md` | 290 | phase 1 T |

Facts the cut rests on, read at the baseline:

- **Response framing.** `do` reads the 7-byte header, checks protocol ID,
  transaction ID and unit ID, and poisons the connection on any mismatch
  (`client.go:255-275`); `DecodeHeader` bounds the declared length to
  `2..MaxPDULen+1` (`protocol/mbap.go:138-141`, `MaxPDULen = 253` at `:25`)
  before `do` allocates and reads the PDU (`client.go:277-282`).
- **Cancellation.** A per-transaction deadline hook forces an immediate
  deadline on cancel and is disarmed race-free (`client.go:291-320`); the
  effective deadline is the earlier of the context's and `Timeout`
  (`:322`), default 5 s (`:32`).
- **No policy.** No retry, reconnect or pacing in the transport
  (`CLAUDE.md`, "Key Characteristics"); a broken connection reports
  `ErrNotConnected`.
- **Fuzz.** Four standing targets in `protocol/fuzz_test.go` (`:15`, `:33`,
  `:54`, `:67`); `make fuzz-smoke` runs in CI (`ci.yml:83-93`). No target
  drives `Client.do` against a hostile byte stream.
- **CI.** Test matrix ubuntu, macOS, Windows (`ci.yml:65-81`);
  `cover-check` (90 % per package) is not part of `make check`
  (`Makefile:114`); `goimports` installed `@latest` on purpose
  (`Makefile:38-47`).
- **Dependabot.** `dependabot-auto-merge.yml` arms auto-merge for every
  non-major update (`:19-20`).

## Phases

| Phase | Content |
| --- | --- |
| 0 Basis | Pin the baseline (above). Mechanical evidence, each with HEAD and a summary line: `make check`, `make cover-check` plus an error-path reading, `make vuln`, `make fuzz-smoke` and one longer `make fuzz` run, `GOARCH=386 go test ./...`, `protocol/testdata/cross_check.py` against pymodbus where the machine allows. Fuzz: a standing target for the client against a hostile device (scripted connection), joining `make fuzz-smoke`. The threat model, new (`threat-model.md`): a hostile or broken device (lengths, IDs, exceptions, slow-loris, half-close), a hostile path (spoofed responses on plain TCP), cancellation and shutdown, the consumer's misuse of the API (concurrent callers, `Close` during a call), the supply chain |
| 1 Full pass | Every file, adversarial and supply chain in one phase (units below) |
| 2 Convergence | A full-cut run over the HEAD of the day with the delta since the last phase, repeated until one yields no new high or medium; then the release (decision 3) |

### Phase 1 units

| Unit | Files | Model |
| --- | --- | --- |
| W, the wire and the client | `client.go`, `protocol/mbap.go` and their tests; every frame a hostile device can send, written as failing tests; the codec against the Modbus specification and the golden frames | Opus |
| T, test support, tests, supply chain, docs | `modbustest/*`, all tests (assert something, negative cases, flakes on the three OSes), `protocol/testdata/*.py`, workflows, Dependabot, `Makefile`, hooks, `.golangci.yaml`, repository settings read by `gh api`, the docs against the code | Opus |
| verifier | every high and medium; a sample of the lows (about one in five per unit, at least two) | Opus |

go-ha-catalog runs its phase 1 in the same session; the five-agent cap
counts both repositories together.

## Aspects

Wire correctness against the specification · hostile device (lengths, IDs,
exceptions, timing) · cancellation, deadlines and poisoning · concurrency of
one client shared by callers · resource bounds · error paths and their
types · API and the consumers' needs (no policy in the transport) · the mock
device's fidelity · tests and guards · supply chain and release · docs
against code.

## Method per phase

As go-ha2fabric's plan, "Method per phase": map (script, a map never a
citation) → review (findings into `phase-<N>-<unit>.md`: ID, severity,
`file:line`, claim, reference line, proposed fix; measured and inferred
apart) → verify (one verifier; highs and mediums re-read and refuted or
confirmed; a low or note verified by its fix's red regression test, plus a
sample) → fix (branch `review/p<N>`, red test first, at most two
implementers on disjoint paths, one standing guard per defect class,
`make check` and `make cover-check` before the pull request, one pull request
per phase; a codec change only with regenerated golden frames). Repository
settings changes go to the owner as exact `gh api` calls before they run.
Decisions go to the owner as a wizard, the recommendation first.

## Agents per phase (estimates)

| Phase | Review and verification | Fix wave |
| --- | --- | --- |
| 0 | 1 evidence and fuzz, 1 threat model, 1 verifier (Opus) | ≤ 2 |
| 1 | W, T, verifier (Opus) | ≤ 2 |
| 2 | 1 full-cut reader, 1 verifier per run (Opus) | ≤ 2 |

## Finding IDs

`MB-P<N>-<theme>-<nn>`. Themes:

| Theme | Covers |
| --- | --- |
| `wire` | MBAP and PDU encoding and decoding against the specification |
| `peer` | what a hostile or broken device can make the client do |
| `conc` | races, the deadline hook, `Close` during a call |
| `bound` | allocations, timeouts, read sizes |
| `err` | error paths: swallowed error, wrong sentinel, connection not poisoned |
| `api` | the exported surface, `modbustest` as a public package |
| `test` | tests and guards |
| `sup` | workflows, Dependabot, release, repository settings |
| `doc` | docs against code |

Status: open / fixed (#PR) / struck (reason) / accepted (decision number,
and where it is documented) / upstream (issue elsewhere).

## Done

Every finding down to note has one of the closing statuses; every defect
class found has one standing guard in `make check`, `make fuzz-smoke` or a
workflow; a convergence run yields no new high or medium; held rows are
published with the pull request that carries their fix; the release is
tagged (decision 3) and the lift in go-mtec2mqtt and go-keba2mqtt is planned.

## Open questions for the owner

None open. Decided on 2026-11-28 as decisions 1–8 (`decisions.md`).
