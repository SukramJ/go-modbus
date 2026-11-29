# Threat model, phase 0 — go-modbus

Held (`held/` is in `.git/info/exclude`). Rows marked **hold** stay
unpublished until the pull request that fixes them merges; the rest may be
committed as `notes/review/2026-11-28/threat-model.md` with the phase 0
pull request.

Marks: **M** measured (probe run or `gh api` read at the date below),
**I** inferred from reading. Every `file:line` is at the pin.
Spec sections are cited from Modbus Application Protocol v1.1b3 ("AP") and
Modbus Messaging on TCP/IP Implementation Guide v1.0b ("TCP"); the section
numbers were not re-read from the PDFs in this session and are **I** — the
verifier confirms the ones a finding rests on (AP §7, TCP §3.1.3, TCP §4.4).

## Pins

| Pin | Value |
| --- | --- |
| Code | `cd90091` (= baseline `848ec48` + notes); probes ran on a `git archive cd90091` export |
| Go | 1.27.4 linux/amd64, `-race` |
| Repository settings | `gh api` reads of `SukramJ/go-modbus`, 2026-11-28 |
| fetch-metadata | `25dd0e34f4fe68f24cc83900b1fe3fe149efef98` = tag `v3.1.0` (`gh api .../tags`) |
| Probes | `…/scratchpad/modbus-tm/src/probe_tm_test.go`, `probe2_tm_test.go`; output `…/scratchpad/modbus-tm/probe-out.keep.txt` (scratchpad = `/tmp/claude-1000/-home-markus-Dokumente-GitHub/69ba852c-33f6-437d-aac4-8b49e79de2c3/scratchpad`) |

Note: during this read another phase-0 agent was changing tracked files in
the worktree (`ci.yml`, `CLAUDE.md`, `Makefile`, `README.md`,
`scriptedconn_test.go`, new `fuzz_test.go`). This report cites
`cd90091` only (`git show cd90091:<file>`).

## Assets

| Asset | Why it matters |
| --- | --- |
| A1 Correctness of returned register values | Consumers publish them and act on them (battery, wallbox) |
| A2 Correctness of FC06 outcome | A write reported "ok" that did not happen, or a write that went elsewhere (broadcast) |
| A3 Liveness of the consumer | A call, `Close` or shutdown that blocks; a goroutine or memory leak per call |
| A4 Error classification | Consumers branch on `errors.Is` (`context.Canceled`, `ErrNotConnected`, `*ExceptionError`) for retry and logging |
| A5 Integrity of the released module | Every bridge pins it; a tampered main/tag reaches them on the next lift |

## Trust boundaries and actors (decision 6)

| Actor | Trust | Reach |
| --- | --- | --- |
| R1 Consuming code (go-mtec2mqtt, go-keba2mqtt) | trusted, but can misuse the API | `Config`, call arguments, concurrency, `Close` timing |
| R2 The Modbus device or gateway | **hostile** | every byte on the socket, timing, FIN/RST |
| R3 Anything on the path (LAN, a Modbus gateway, Wi-Fi) | **hostile** | injects, drops, delays; plain TCP |
| R4 Supply chain: GitHub Actions, Dependabot, a fork pull request, the toolchain | partly trusted | `main`, tags, releases |

Boundary B1 is the socket read in `Client.do` (`client.go:256-280`); B2 the
codec (`protocol/mbap.go:131-232`); B3 the repository (workflows, settings).

## Surface 1 — a hostile or broken device (R2)

`do` sets one absolute deadline for the whole round trip
(`client.go:232-236`), writes the frame (`:251`), reads exactly 7 header
bytes (`:256-260`), validates the header (`:261-273`), allocates exactly
the declared PDU length and reads it (`:275-279`). Any I/O or framing error
poisons (`:333-338`). Decode errors after a fully read frame do **not**
poison (`:176-186`, `:198-205`): the stream is still in sync.

### MBAP length field (TCP §3.1.3: length counts the unit id and the PDU; ADU ≤ 260 bytes, so length ≤ 254; AP §4.1 PDU ≤ 253)

`DecodeHeader` accepts `2..254` (`protocol/mbap.go:138-141`, `MaxPDULen = 253` at `:25`).

| Length | Result (M, `TestProbeLengthField`) | Poisoned |
| --- | --- | --- |
| 0, 1 | `declared length N out of range` | yes |
| 2 | PDU of one byte → `ErrShortPDU` | no (frame consumed) |
| 3 | `ErrLengthMismatch` | no |
| 254 | 253-byte PDU read, `ErrLengthMismatch` (byte count 2) | no |
| 255, 65535 | `out of range` before any allocation | yes |

Allocation is bounded at 253 bytes per response by construction (I) and
the decode allocates at most 125 `uint16` (`mbap.go:195`). Correct against
the spec. The length error has no sentinel (MB-P0-err-21).

### Protocol, transaction, unit id

Protocol id ≠ 0 → `ErrBadProtocolID`, poison (`mbap.go:135-137`,
`client.go:261-265`); TID ≠ sent → `ErrTIDMismatch`, poison (`:266-269`);
unit ≠ configured → `ErrUnitMismatch`, poison (`:270-273`). All before the
PDU is read, so a mismatching header never allocates. Tests exist
(`client_test.go:508-560`). TCP §4.4 (client design) says a response
whose TID matches no pending transaction is discarded; poisoning is the
stricter choice and is consistent with "no policy" (I).

### Function code and exceptions (AP §7: exception PDU = `fc|0x80` + one exception code byte; codes 01–06, 08, 0A, 0B)

M, `TestProbeExceptions`, FC03 request:

| Response PDU | Result | Poisoned |
| --- | --- | --- |
| `83 01`, `83 05`, `83 06`, `83 0B` | `*ExceptionError` with the right name | no |
| `83 00`, `83 FF` | `*ExceptionError`, name "unknown" | no |
| `83` (length 1) | `ErrShortPDU`, not an `*ExceptionError` | no |
| `83 02 DE AD BE EF` (trailing bytes) | accepted as `*ExceptionError` | no — **MB-P0-wire-20** |
| `86 02` (FC06's exception to an FC03) | `ErrWrongFunction` | no |
| `04 …` | `ErrWrongFunction` | no |

`requireFunction` checks only `len >= 2` for an exception (`mbap.go:224-228`).
Every exception code of AP §7 has a constant (`mbap.go:38-48`) and a name
(`:87-110`). Function code mismatch never poisons — correct, the frame was
consumed.

### Byte count vs. length vs. requested quantity (AP §6.3: byte count = 2 × N, N ≤ 125)

Odd, zero, or disagreeing with the PDU length → error (`mbap.go:184-194`);
disagreeing with the requested quantity → error without poisoning
(`client.go:184-186`). M: `03 04 0001 0002` for a 1-register request →
"FC03 returned 2 registers, requested 1"; `03 04 0001` →
`ErrLengthMismatch`. FC06 echo mismatch → error (`client.go:202-205`,
test `client_test.go:483`).

### Trailing bytes beyond the declared frame, unsolicited and late responses

- **Late response after a timeout** (M, `TestProbeLateResponseAfterTimeout`):
  the timed-out transaction poisons the socket (`client.go:257-259`), the
  next call reports `ErrNotConnected`, and after `Connect` the late answer
  is gone with the old socket. A stale response can never be matched to
  the next transaction **after a timeout**.
- **Duplicate response** (I): it stays in the buffer, carries the previous
  TID, the next header check fails, poison. Caught.
- **Crafted extra frame with TID+1** (M, `TestProbeTrailingFrameForgesNext`):
  the device writes the correct answer to #1 followed by a frame with
  TID #2; request #2 is answered from the buffer (`[bad0]`, `err=nil`)
  although the device never answered it. Likewise a frame sent before any
  request with TID 1 is taken as the answer to the first request
  (`TestProbeUnsolicitedPreAnswer`: `[1337]`). TIDs are a per-client
  counter starting at 1 (`client.go:71`, `:342-349`), so the next TID is
  predictable to the device and to the path. For the device this adds no
  power (it can answer #2 with the same bytes when asked); it matters for
  (a) the README promise that the stream "can never desynchronise
  silently" (`README.md:59-61`), which is not true, and (b) an FC06 being
  reported as applied before the device has seen it. **MB-P0-peer-20.**

### Timing: slow-loris, half-close, RST, short reads

- Slow-loris, one byte per 100 ms, Timeout 1 s, 259-byte frame (M,
  `TestProbeSlowLoris`): aborted at 1.004 s with `i/o timeout`, poisoned.
  The deadline is absolute per transaction (`client.go:232-233`), not per
  read, so trickling bytes cannot extend it.
- Short reads are handled by `io.ReadFull` (`client.go:257`, `:276`).
- FIN after the header (M): `read pdu: EOF`, 24 ms, poisoned. FIN before
  the reply: `read header: EOF`, poisoned. RST after the header:
  `connection reset by peer`, poisoned. None waits for the timeout.
- An exception `05 ACKNOWLEDGE` / `06 BUSY` is surfaced as an
  `*ExceptionError`; no retry (by design, `CLAUDE.md` "No policy").

## Surface 2 — a hostile path (R3)

Modbus/TCP has no authentication or integrity (TCP §1–§3; the separate
"Modbus/TCP Security" profile with TLS on port 802 is not implemented).
An on-path attacker can read every register value, rewrite responses
(with matching TID/unit — they see the request), forge FC06 echoes, inject
FC06 requests of their own on the same TCP stream, or RST the connection.
The client detects only inconsistency (header, byte count, echo), not
forgery. An off-path attacker would have to guess the TCP sequence
window, which modern stacks make impractical (I). Random TIDs would not
help against an on-path attacker who sees the request.

**Accepted** under decision 6 as inherent to the protocol, but nowhere
written down: the README promises "integrity checks" (`README.md:59-61`)
without saying they are consistency checks. **MB-P0-doc-20** proposes the
statement (plain TCP, trusted network segment, no TLS; consumers that need
it put the device behind a VLAN or a TLS gateway).

## Surface 3 — cancellation, deadlines, poisoning, concurrency

### Deadline and hook

- Effective deadline = min(ctx deadline, now + Timeout)
  (`client.go:322-328`), set once before the write (`:232-236`). M:
  `TestContextDeadlineTighterThanTimeout` exists (`client_test.go:211`).
- The cancel hook (`client.go:291-318`): `context.AfterFunc` starts no
  goroutine until the context is done; `disarm` sets `done` under `h.mu`
  and so waits out a running hook; the hook captures the `conn` value. A
  cancellation between the `ctx.Err()` check (`:222`) and the arm (`:248`)
  fires the hook at once (AfterFunc on a done context) (I). Correct; the
  regression test pins the tail race (`client_test.go:308`).
- **What a cancelled call returns** (M, `TestProbeCancelErrorType`): a
  cancel mid-flight returns `modbus: read header: … i/o timeout`;
  `errors.Is(err, context.Canceled)` is **false**, `errors.Is(err,
  os.ErrDeadlineExceeded)` true. A context deadline mid-flight:
  `errors.Is(err, context.DeadlineExceeded)` **false**. Only a context
  already done before `do` gets `context.Canceled` (`client.go:222-224`).
  The consumers branch on exactly these: go-keba2mqtt
  `internal/coordinator/poll.go:96` (skip logging on Canceled),
  `write.go:196` (`isTransient`), go-mtec2mqtt
  `internal/coordinator/coordinator.go:1181` (`isTransientWriteErr`: a
  ctx-deadline expiry counts as transient and is retried). **MB-P0-err-20.**
- **State after a cancelled call**: poisoned (`ErrNotConnected` next);
  after a pre-cancelled call: untouched and usable (M, existing test
  `client_test.go:239`).

### `Close` during a call

`Close` forces `SetDeadline(now)` on the lock-free `activeConn`
(`client.go:125-127`), then takes `mu` (`:128`). If `do` already holds
`mu` but has not yet reached its own `SetDeadline(deadline)` (`:233`),
`do` overwrites the forced deadline with now + Timeout and `Close` waits
for the full transaction. M with a forced interleaving
(`TestProbeCloseRaceWindow`, a conn wrapper that parks the first future
`SetDeadline` until `Close` has forced its deadline): `Close took 1.501s
(Timeout 1.5s)`. The same window opens when another caller acquires `mu`
between `Close`'s `SetDeadline` and `Close`'s `Lock` after a successful
transaction (no poison in between). The window is small on a real socket
(I), the delay bounded by Timeout, which operators may raise to minutes
(`client.go:74-77`). **MB-P0-conc-20.**

`Close` during `Connect`: `Connect` holds `mu` across `DialContext`
(`client.go:102-108`), so `Close` waits for the dial. M
(`TestProbeCloseDuringDial`, blackholed 10.255.255.1, Timeout 1.5 s):
`Close` returned after 1.4 s. **MB-P0-conc-21.**

### Concurrent callers on one Client

Documented as safe and serialised (`client.go:61-63`, `README.md:11-13`);
`mu` guards `conn` (`:69-70`), `nextTID` is atomic (`:71`), `IsConnected`
and `Close` use atomic mirrors (`:80-81`, `:151-162`). M
(`TestProbeConcurrency`): 16 goroutines × 200 calls with random
`Close`/`Connect` and 1–5 ms context deadlines under `-race`: no data race
in the library (the only race report of the probe run was in the probe's
own variable in `TestProbeAPIMisuse`). Queued callers fail fast on a done
context (`client.go:222`). Note that after a `Close` a concurrent caller
can `Connect` again: shutdown ordering is the consumer's (I, no finding).

## Surface 4 — resource bounds

M (`TestProbeAllocsAndGoroutines`, canned conn, 125 registers, cancellable
context): 9 allocations per call; goroutine count 2 before and after 10 000
calls (no goroutine per call; `AfterFunc` spawns only on cancel). Per
response: 7-byte header, ≤ 253-byte PDU, ≤ 125 `uint16` (I from
`client.go:256`, `:275`, `mbap.go:195`). Error paths close the socket
(`poisonLocked`, `client.go:333-338`) and the deferred `disarm` runs on
every return (`:249`) (I). `Timeout` has no upper bound and a negative
`Timeout` is accepted (M: `Connect` fails at once with `i/o timeout`) —
caller-owned, MB-P0-api-21. No finding of class `bound`.

## Surface 5 — `modbustest` as an exported package

- Listens on `127.0.0.1:0` only (`modbustest/server.go:63-64`), needs a
  `testing.TB` (`:61`, cleanup `:77`), warns "not safe for production"
  (`:10-11`). A consumer cannot expose it to the network without forking
  it (I). Importing it from non-test code links `testing` but registers no
  flags at init (Go ≥ 1.13) (I). Acceptable to ship.
- Unbounded: one goroutine per accepted connection (`:147-148`), no read
  deadline (`:161-175`), `time.Sleep(delay)` uninterruptible
  (`:180-182`). **`Server.Close` closes the listener but not the accepted
  connections, then `wg.Wait()`s for them** (`:128-138`). M
  (`TestProbeServerCloseHangs`): with one idle client connection open,
  `Close` was still blocked after 1 s and returned only when the client
  side closed (2.0 s). A consumer test that does not close its client
  before the server's cleanup hangs until `go test -timeout`.
  **MB-P0-test-21.**
- Fidelity: `Bank.read` computes `address+uint16(i)` with wrap-around
  (`bank.go:130`). M: FC03 at 65535, quantity 2 returns `[aaaa bbbb]`
  (registers 65535 and 0); a real device answers ILLEGAL DATA ADDRESS (AP
  §6.3 error table: start + quantity beyond the address space → 02).
  **MB-P0-test-20.**
- `Exception()` leaves `Function` zero (`server.go:226-228`); the server
  derives it from the request (`:190`), so the wire is right (I). No
  finding.

## Surface 6 — consumer misuse of the API (R1)

| Misuse | Behaviour | M/I | Row |
| --- | --- | --- | --- |
| Zero `Config` | `addr ":0"`, dial refused; `UnitID 0`, `Timeout` 5 s | M | api-21 |
| `UnitID` left 0 | sent as unit 0 on the wire. Through a serial gateway unit 0 is the **broadcast** address (Modbus over Serial Line §2.2; TCP §4.4.2 allows 0 only for a directly addressed TCP device): an FC06 reaches every slave on the bus, none answers, the client times out and poisons. go-mtec2mqtt has no default for `MODBUS_SLAVE` (`internal/config/config.go:44`, no default found); go-keba2mqtt defaults to 255 (`defaults.go:55-57`) but `keba-util --unit 0` is accepted (`cmd/keba-util/main.go:165-169`) | M (wire), I (gateway) | api-20 |
| `UnitID 255` | sent; TCP §4.4.2 recommends 0xFF for a direct device | M | — |
| Quantity 0 or > 125 | `ErrCountOutOfRange` before I/O (`mbap.go:151-154`) | M (existing tests) | — |
| `address + quantity > 65536` | sent unchecked (`mbap.go:150-160`); answered by the mock with wrapped data | M | api-22 |
| Negative `Timeout` | every call fails at once | M | api-21 |
| Concurrent use, `Close` during a call | see Surface 3 | M | conc-20, conc-21 |
| FC06 after a timeout | the write may have been applied; FC06 is idempotent, so retry is safe, but nothing says so | I | doc-22 |

## Surface 7 — supply chain and release (R4)

Read at the pin and with `gh api` (M):

| Item | State |
| --- | --- |
| Workflow permissions | `ci.yml:17-18` read; `codeql.yml:16-18` read + security-events; `release-on-tag.yml:8-9` contents write; `dependabot-auto-merge.yml:6-8` contents + pull-requests write |
| Action pinning | every `uses:` is a full SHA (`ci.yml:43,44,72,73,87,88`, `codeql.yml:32,33,38,46`, `release-on-tag.yml:24,72`, `dependabot-auto-merge.yml:17`); `dependabot-auto-merge.yml:17` has no version comment (it is `v3.1.0`) |
| `pull_request_target` | `dependabot-auto-merge.yml:4`; no checkout, no PR code executed; gate `github.actor == 'dependabot[bot]'` (`:12`) |
| fetch-metadata `v3.1.0` | refuses unless the PR author **and** the first commit's author are `dependabot[bot]` and the commit is verified (`src/dependabot/verified_commits.ts:27-54` at the SHA); `update-type` is the max over the group (`src/dependabot/output.ts:21,79-86`), null when unknown → `!= semver-major` is true |
| Dependabot | gomod (no `require`, so nothing to update) and github-actions grouped `*`, cooldown 7 days (`dependabot.yml:1-41`) |
| Branch protection `main` | required checks `lint`, `test (×3)`, `fuzz-smoke`, `codeql (go)`, strict, all `app_id: null`; reviews required: **0**; `enforce_admins: false`; conversation resolution on; no force push / deletion |
| Rulesets | none (`repos/…/rulesets` → `[]`); **no tag protection** |
| Actions permissions | enabled, `allowed_actions: all`, `sha_pinning_required: false`; default workflow token `read`; Actions cannot approve PRs |
| Repo | public, owner `SukramJ` (User), auto-merge allowed, squash only, delete branch on merge |
| Security | secret scanning + push protection on; Dependabot security updates on; private vulnerability reporting on; open alerts: code scanning 0, secret scanning 0, Dependabot 0; no `SECURITY.md` |
| Release | `release-on-tag.yml` on any tag (`:5-6`), gated on `repository_owner == 'SukramJ'` (`:19`, true today), body from `CHANGELOG.md`; checkout keeps the write token in `.git/config` (`:23-27`, no `persist-credentials: false`) |
| Local tooling | `goimports@latest` (`Makefile:38-39,47`); govulncheck pinned but not in CI (`Makefile:33-36`); `.githooks/pre-commit` only blocks commits on main (`:19-34`), enabled by `make setup` via `core.hooksPath` (`Makefile:51-54`) |

Analysis:

- The auto-merge gate on `github.actor` is the pattern the "Dependabot
  confused deputy" research abuses (an attacker makes Dependabot the actor
  of an event on the attacker's pull request). Here it is caught by
  fetch-metadata's author and signature checks; if that ever regresses,
  the remaining walls are thin: 0 required reviews, and required checks
  that a fork pull request satisfies with its own edited `ci.yml` (job
  names are what count, `app_id` null). **MB-P0-sup-20.**
- Every non-major Actions bump is merged without a human (after the 7-day
  cooldown) and then runs in `release-on-tag.yml` with `contents: write`.
  A compromised action release that survives 7 days (tj-actions class)
  reaches `main` unseen. **MB-P0-sup-21.**
- Tags are unprotected: a moved tag does not change what consumers get
  once `sum.golang.org` has recorded it (I), but a new tag is a release.
  **MB-P0-sup-23.**

## Findings

| ID | Severity | Where | Claim | M/I | Hold |
| --- | --- | --- | --- | --- | --- |
| MB-P0-err-20 | medium | `client.go:251-279` (I/O error wraps) vs `:222-224` | A cancel or context deadline that interrupts I/O is reported as `os.ErrDeadlineExceeded`, not `context.Canceled`/`DeadlineExceeded`; consumers' branches on these miss it | M | no |
| MB-P0-conc-20 | low | `client.go:124-131`, `:232-236` | `Close`'s forced deadline can be overwritten by a transaction that has `mu` but not yet set its deadline; `Close` then waits up to Timeout | M (forced interleaving) | no |
| MB-P0-conc-21 | low | `client.go:101-115`, `:128` | `Close` during `Connect` waits for the dial (up to Timeout) because `Connect` holds `mu` across `DialContext` | M | no |
| MB-P0-peer-20 | low | `client.go:250-280`; `README.md:59-61` | Extra bytes after a frame, or a frame sent before the request, are taken as the answer to the next transaction when they carry the predictable next TID; the README says desync is impossible | M | no |
| MB-P0-api-20 | low | `client.go:47-49`, `:227` | `UnitID` zero value goes on the wire as 0, the serial broadcast address behind a gateway: an FC06 reaches every slave, unanswered | M wire / I gateway | no |
| MB-P0-test-20 | low | `modbustest/bank.go:128-135` | `Bank.read` wraps past 65535 instead of answering ILLEGAL DATA ADDRESS | M | no |
| MB-P0-test-21 | low | `modbustest/server.go:126-138`, `:158-182` | `Server.Close` does not close accepted connections and waits for them; a consumer test that keeps its client open hangs | M | no |
| MB-P0-sup-20 | low | `.github/workflows/dependabot-auto-merge.yml:4,12` + branch protection | Auto-merge gate on `github.actor` under `pull_request_target`; only fetch-metadata's own checks stand between a fork PR and auto-merge with 0 required reviews | M (settings, action source); I (attack) | **hold** |
| MB-P0-sup-21 | low | `dependabot-auto-merge.yml:18-20`; `dependabot.yml:26-41` | Every non-major Actions update merges unreviewed and then runs with `contents: write` in the release workflow; unknown update type also arms | M | no |
| MB-P0-sup-22 | low | Actions settings | `sha_pinning_required: false`, `allowed_actions: all`; pinning is convention only | M | no |
| MB-P0-sup-23 | low | `release-on-tag.yml:3-6`; rulesets `[]` | No tag ruleset; any tag triggers a release; tags can be moved or deleted | M | no |
| MB-P0-err-21 | low | `protocol/mbap.go:139-141` | Declared-length error has no sentinel; callers cannot `errors.Is` it | M | no |
| MB-P0-api-22 | note | `protocol/mbap.go:150-160` | `address + count > 65536` is sent unchecked | M | no |
| MB-P0-api-21 | note | `client.go:86-98` | `New` validates nothing: empty host, port 0, negative Timeout | M | no |
| MB-P0-wire-20 | note | `protocol/mbap.go:224-228` | Exception PDU accepted with trailing bytes (AP §7: exactly 2 bytes) | M | no |
| MB-P0-sup-24 | note | branch protection | Required checks with `app_id: null` accept a status of that name from any source | M | no |
| MB-P0-sup-25 | note | `Makefile:33-36`; `ci.yml` | `govulncheck` not in CI (stdlib advisories matter to consumers) | M | no |
| MB-P0-sup-26 | note | `release-on-tag.yml:23-27` | Checkout persists the `contents: write` token for the later steps | M | no |
| MB-P0-sup-27 | note | `Makefile:38-47`, `:51-54` | `goimports@latest` on the developer machine; tracked hooks run via `core.hooksPath` | M | no |
| MB-P0-doc-20 | note | `README.md:59-61`; no `SECURITY.md` | No security statement: plain TCP, integrity checks are consistency checks, how to report | M | no |
| MB-P0-doc-21 | note | `client.go:73-79`, `:144-146` | Comments name a consumer's `/api/health` and SSE stream inside the library | M | no |
| MB-P0-doc-22 | note | `README.md:54-58`; `client.go:190-192` | Not stated that a timed-out or cancelled FC06 may have been applied | I | no |

### Details and proposed fixes

**MB-P0-err-20 — medium.** Attack path: the consumer cancels at shutdown
or its context deadline expires mid-transaction; the error is
`i/o timeout`. go-keba2mqtt logs it at warn (`poll.go:96` misses it) and
treats it as transient (`write.go:196`); go-mtec2mqtt's
`isTransientWriteErr` (`coordinator.go:1181`) retries a write whose
deadline expired. Fix: in `do`, on any I/O error after the hook was armed,
`if cerr := ctx.Err(); cerr != nil { return nil, fmt.Errorf("modbus: %w: %w", cerr, err) }`
(both stay matchable); a `Close`-caused abort wraps `ErrNotConnected`
(or `net.ErrClosed`). Red tests: cancel mid-flight → `errors.Is(err,
context.Canceled)`; ctx deadline → `context.DeadlineExceeded`;
`Config.Timeout` alone → neither (stays `os.ErrDeadlineExceeded`).
API-visible (error class) → `CHANGELOG.md` line.

**MB-P0-conc-20 — low.** Fix (recommended): `Close` closes the active
connection directly instead of forcing a deadline —
`net.Conn.Close` is safe concurrently with `Read`/`Write` and unblocks
them with `net.ErrClosed`, which no later `SetDeadline` can undo; `do`
then poisons as today. Alternative: a `closing` atomic set by `Close`
and re-checked by `do` after its `SetDeadline`. Red test: the gate-conn
interleaving of the probe, asserting `Close` < 100 ms.

**MB-P0-conc-21 — low.** Fix: dial outside `mu` (dial, then lock, then
install unless closed or already connected, else close the new conn), or
let `Close` cancel an in-flight dial through a context owned by the
client. Or document "Close waits for a running Connect" (owner question
Q3).

**MB-P0-peer-20 — low.** Fix options: (a) before each `Write`, a
non-blocking probe for unread bytes (`SetReadDeadline(past)`, `Read` one
byte; `n > 0` → desync → poison), cost one syscall per transaction; (b)
accept and correct the README sentence to "framing errors poison; a peer
that sends unsolicited frames with a valid next transaction id is not
detected". Recommended: (b) now, (a) only if the owner wants the
stronger guarantee (owner question Q2).

**MB-P0-api-20 — low.** Fix options: (a) document in `Config.UnitID`
that 0 is broadcast behind a gateway and that a direct device uses 255
or its own id; (b) `WriteSingleRegister` refuses unit 0 with an error
unless a `Config.AllowBroadcast` is set (API change). Recommended (a)
plus a note for the consumer wave (go-mtec2mqtt default for
`MODBUS_SLAVE`). Owner question Q4.

**MB-P0-test-20 — low.** Fix: in `Bank.read`, `if int(address)+int(count) > 0x10000 { return nil, Exception(ExceptionIllegalDataAddress) }`; red test at 65535/2.

**MB-P0-test-21 — low.** Fix: the server tracks accepted conns and
`Close` closes them after the listener (as `httptest.Server.Close`
does), and the delay waits on a done channel instead of `time.Sleep`.
Red test: the probe's open-client case returns within 100 ms.

**MB-P0-sup-20 — low, hold.** Not exploitable at the pin (fetch-metadata
v3.1.0 refuses a non-Dependabot author), but the workflow itself trusts
the event actor. Fix in the workflow:
`if: github.event.pull_request.user.login == 'dependabot[bot]' && github.repository == 'SukramJ/go-modbus'`,
and the version comment `# v3.1.0` on `:17`. Branch protection cannot
require a review per author, so a required review would also block the
Dependabot auto-merge; the settings half is therefore sup-24 (checks
pinned to GitHub Actions) and the owner's choice in Q1. The same
pattern is likely in every repository of the family (the consumer
workflows list `dependabot-auto-merge.yml` too); the fix should be one
sweep.

**MB-P0-sup-21 — low.** Options: auto-merge only `semver-patch` and
only for `github-actions` with a release older than the cooldown, or
drop auto-merge for Actions (the gomod ecosystem has nothing to update
here). Also guard the null case: `if: steps.meta.outputs.update-type == 'version-update:semver-patch' || steps.meta.outputs.update-type == 'version-update:semver-minor'`.
Owner question Q1.

**MB-P0-sup-22 — low.** Settings call (NOT run):

```sh
gh api -X PUT repos/SukramJ/go-modbus/actions/permissions \
  -F enabled=true -f allowed_actions=all -F sha_pinning_required=true
```

All current `uses:` are SHA-pinned (M), so nothing breaks.

**MB-P0-sup-23 — low.** Settings call (NOT run):

```sh
gh api -X POST repos/SukramJ/go-modbus/rulesets --input - <<'EOF'
{"name":"release tags","target":"tag","enforcement":"active",
 "conditions":{"ref_name":{"include":["refs/tags/v*"],"exclude":[]}},
 "rules":[{"type":"deletion"},{"type":"non_fast_forward"},{"type":"update"}],
 "bypass_actors":[]}
EOF
```

and narrow the trigger to `tags: ['v*']` in `release-on-tag.yml:5-6`.

**MB-P0-err-21 — note-level fix, low.** Add `ErrBadLength` and wrap it in
`mbap.go:140`.

**MB-P0-api-22 — note.** Reject in `EncodeReadHoldingRegisters` when
`int(address)+int(count) > 0x10000` (`ErrCountOutOfRange` or a new
`ErrAddressRange`); goldens unchanged (no wire change for valid input).

**MB-P0-api-21 — note.** `Connect` returns an error for empty host, port
outside 1..65535 and `Timeout < 0` (no signature change); or document.

**MB-P0-wire-20 — note.** `requireFunction`: exception PDU must be
exactly 2 bytes, else `ErrLengthMismatch` (frame consumed, no poison).
Needs a golden-frame decision: pymodbus behaviour on a 3-byte exception
PDU to be cross-checked (`cross_check.py`).

**MB-P0-sup-24 — note.** Settings call (NOT run), pins the checks to
GitHub Actions (app id 15368):

```sh
gh api -X PATCH repos/SukramJ/go-modbus/branches/main/protection/required_status_checks --input - <<'EOF'
{"strict":true,"checks":[
 {"context":"lint","app_id":15368},
 {"context":"test (ubuntu-latest)","app_id":15368},
 {"context":"test (macos-latest)","app_id":15368},
 {"context":"test (windows-latest)","app_id":15368},
 {"context":"fuzz-smoke","app_id":15368},
 {"context":"codeql (go)","app_id":15368}]}
EOF
```

This does not stop a fork pull request from editing its own `ci.yml`
(GitHub runs the PR's workflow file for `pull_request`); only a required
review or the merge permission does (owner is the only writer).

**MB-P0-sup-25 — note.** A weekly `govulncheck` job (pinned, as
`Makefile:42`), not a required check.

**MB-P0-sup-26 — note.** `persist-credentials: false` on the release
checkout (`release-on-tag.yml:24`); `softprops/action-gh-release` gets
the token through `env` (`:79-80`).

**MB-P0-sup-27 — note.** Pin `goimports` (e.g. the `x/tools` version of
the day) like the other tools; hooks: accepted (owner-reviewed changes
only).

**MB-P0-doc-20 — note.** README section "Security": trust model
(decision 6), plain Modbus/TCP without integrity, what the checks catch
and what not (peer-20), report via GitHub private vulnerability
reporting (enabled, M); optionally a short `SECURITY.md`.

**MB-P0-doc-21 — note.** Reword to "health checks and status streams of
the caller".

**MB-P0-doc-22 — note.** README "Behaviour worth knowing": an FC06 that
times out or is cancelled may or may not have been applied; FC06 is
idempotent, read back or retry.

## Not findings (checked, holds)

- Length bounds, header checks and poisoning match the spec and the
  plan's facts (Surface 1, M).
- Slow-loris, FIN, RST, short reads: bounded by one absolute deadline,
  poisoned (M).
- A late response after a timeout cannot reach the next transaction (M).
- No goroutine per call, 9 allocations per FC03 of 125 registers, no
  leak over 10 000 calls (M); no data race under `-race` with concurrent
  callers, `Close` and `Connect` (M).
- `modbustest` binds to loopback only and requires a `testing.TB` (I);
  safe to ship as a test package.
- Workflows: least-privilege at workflow level, all actions SHA-pinned,
  no PR code runs under `pull_request_target` (M).

## Candidate owner questions (recommendation first)

1. **Dependabot auto-merge for Actions** (sup-20, sup-21): (a, recommended)
   keep auto-merge, gate on the PR author, patch and minor only with an
   explicit allow-list of update types, family-wide sweep; (b) drop
   auto-merge for Actions in the libraries; (c) leave as is.
2. **Desync guarantee** (peer-20): (a, recommended) correct the README and
   document as accepted; (b) add the pre-write unread-bytes probe (one
   syscall per transaction).
3. **`Close` vs. a running `Connect`** (conc-21): (a, recommended) dial
   outside the lock so `Close` never waits for a dial; (b) document it.
4. **Unit id 0** (api-20): (a, recommended) document in `Config.UnitID`
   and fix the go-mtec2mqtt default in the consumer wave; (b) refuse
   FC06 to unit 0 without an explicit opt-in (API break).
5. **Repository settings** (sup-22, sup-23, sup-24): (a, recommended) run
   the three `gh api` calls above (SHA pinning required, tag ruleset,
   checks pinned to GitHub Actions) here and in the four sibling
   libraries; (b) only SHA pinning; (c) none.
