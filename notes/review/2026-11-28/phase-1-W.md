# Phase 1 W — the wire and the client (go-modbus)

- **Code:** `review/p1` at `12f089f` (origin/main after phase 0, #6); the
  worktree stayed clean (no tracked file changed). Probes and red tests
  ran in a `git archive HEAD` copy:
  `/tmp/claude-1000/-home-markus-Dokumente-GitHub/deb05221-8dcf-4271-a32d-e1a5bfa45806/scratchpad/modbus-W/`
  (below: `modbus-W/`).
- **Toolchain:** go1.27.4 linux/amd64; every run `GOMAXPROCS=2 go test -p 2`,
  fuzz `-parallel=2`.
- **Date:** 2026-11-29.
- **Scope (full cut):** `client.go`, `protocol/mbap.go` (the only non-test
  sources in the root and `protocol/`), their tests and fuzz targets, the 13
  golden frames; `modbustest/server.go:183-228` read only to judge a client
  test. Inputs: `README.md` (plan, row W), `decisions.md` (1–16, row 15),
  `threat-model.md`, `phase-0-evidence.md`, `-register.md`, `-verify.md`,
  `-fix.md`, `held/*`.
- **Marks:** **M** measured (test or probe run, line read at HEAD),
  **I** inferred. Spec: Modbus Application Protocol v1.1b3 ("AP"), Modbus
  Messaging on TCP/IP Implementation Guide v1.0b ("TCP"); section numbers
  as verified in phase 0 (`phase-0-verify.md`), not re-read from the PDFs
  in this session.

## Guards and probes

| Run | Result |
| --- | --- |
| `go test -race -count=1 ./...` at HEAD | 3 packages ok |
| `FuzzClientHostileDevice`, 20 s | PASS, 161 k execs, 0 new interesting |
| `FuzzDecodeReadHoldingResponse`, 10 s | PASS |
| `modbus-W/w_probe_test.go` (real TCP, raw listener as device) | all PASS — see "What held" |
| `modbus-W/w_probe2_test.go` | `Connect` error classes (err-02); goroutines 2 → 2 over 2 000 cancelled calls |
| `modbus-W/w_red_test.go`, `w_red2_test.go`, `w_red3_test.go` | **4 red tests, all FAIL at HEAD** (conc-01 ×2, err-01, err-02) |

### What held (no finding)

Each **M** by a probe in `modbus-W/w_probe_test.go` or by reading at HEAD:

- **Slow-loris:** one byte per 100 ms, `Timeout` 500 ms → `read header: i/o
  timeout` at 501 ms, poisoned. The deadline is absolute per transaction
  (`client.go:340-343`).
- **Half-close after 8 bytes** (FIN): `read pdu: unexpected EOF` in 0.3 ms,
  poisoned, no wait for the timeout.
- **Stale answer after a timeout, then reconnect:** the late frame dies with
  the poisoned socket; the next transaction on the new socket gets its own
  answer.
- **8 concurrent callers × 50 calls, the device corrupting every third unit
  id, callers reconnecting:** no caller ever got another caller's registers
  (`-race` clean).
- **`Close` during an FC06 the device never answers** (`Timeout` 10 s):
  `Close` back in < 200 ms, the write reports `ErrNotConnected`.
- **Codec against the spec:** `MaxPDULen` 253 (AP §4.1), MBAP length
  accepted `2..254` (ADU ≤ 260, TCP §3.1.3), FC03 quantity 1..125 and
  address + quantity ≤ 65536 (AP §6.3), FC03 byte count non-zero, even and
  equal to the PDU remainder (≤ 250 by construction), FC06 response exactly
  5 bytes with the echo checked by the client (AP §6.6), exception PDU
  exactly 2 bytes (AP §7, phase-0 wire-01 holds), every AP §7 exception code
  named. The 125/123/2000/1968 limits for FC16/FC01/FC15 do not apply: the
  module implements FC03 and FC06 only.
- **Golden frames** (hex read by hand): addresses 10000 = `2710`, 11000 =
  `2af8`, 31000 = `7918`, 52000 = `cb20`; length fields 6 (request), 7 and
  0x13 (2- and 8-register responses), 3 (exceptions); FC06 response equals
  the request. All correct.
- **Resources:** ≤ 7 + 253 bytes read and allocated per transaction (fuzz
  model, phase 0); no goroutine per call (`context.AfterFunc` runs only on
  cancel; 2 → 2 goroutines over 2 000 cancelled calls).
- **Phase-0 fixes re-read:** err-01 (`failLocked`, `client.go:395-408`),
  conc-20 (`Close` closes, `:214-229`), conc-21 (dial outside `mu`,
  `:146-191`), err-02 sentinels, wire-01, api-21, api-22, test-01, test-03:
  in place and tested; one incomplete edge of err-01 is err-02 below.

## Findings

| ID | Severity | Status | Where |
| --- | --- | --- | --- |
| MB-P1-conc-01 | medium | open | `client.go:319`, `:150-152`, `:93-95`, `:325-327` |
| MB-P1-err-01 | low | open | `client.go:340-343`, `:358-359` |
| MB-P1-err-02 | low | open | `client.go:129`, `:165`, `:172-173` |
| MB-P1-test-01 | low | open | `protocol/testdata/*.bin`, `protocol/mbap_test.go:31-253` |
| MB-P1-test-02 | note | open | `client_test.go:665-704` |
| MB-P1-test-03 | note | open | `client_test.go:489-505`, `:608-623` |
| MB-P1-test-04 | note | open | `client_test.go:379-445` |
| MB-P1-test-05 | note | open | `fuzz_test.go:94-169` |
| MB-P1-api-01 | note | open | `protocol/mbap.go:69-79` |
| MB-P1-wire-01 | note | open | `protocol/mbap.go:37-48`, `:101-106` |

### MB-P1-conc-01 — callers queued behind a slow device ignore their context

- **Severity:** medium. **Status:** open.
- **Where:** `client.go:319` (`do` takes `c.mu` with `sync.Mutex.Lock`, not
  context-aware), `client.go:150-152` (`Connect`'s "already connected"
  check takes `c.mu` too); the comments `client.go:93-95` ("never held
  across a dial … so neither waits for the device") and `:325-327` ("calls
  queued on c.mu … abort immediately on shutdown").
- **Claim:**
  - **M** (`modbus-W/w_red_test.go`, `TestW_QueuedCallerHonoursItsDeadline`):
    one call parked on a device that holds its answer (scriptedConn, 4 s
    per read); a second call with a 100 ms context deadline returns after
    **8.0 s** with `modbus: context deadline exceeded` — it cannot leave
    the mutex queue, and its context is checked only once it holds `mu`
    (`:328`).
  - **M** (`TestW_ConnectHonoursContextBehindTransaction`): `Connect(ctx)`
    with a 100 ms context on a connected client returns `nil` after **8.0 s**:
    the pre-check waits for the in-flight transaction, contrary to the
    `mu` comment.
  - **I:** the bound is `Config.Timeout` × the number of live callers
    ahead (operators may raise `Timeout` to minutes, `client.go:74-76`).
    A hostile or broken device (R2) that answers every request just
    inside `Timeout` holds every other caller — a write triggered from
    the consumer's web UI, a health probe's read — past its own deadline,
    defeating the "effective deadline = min(ctx, Timeout)" contract
    (`client.go:447-456`) for all but the caller on the wire. At shutdown
    the run context usually also ends the in-flight call (hook), so the
    shutdown path is not affected; per-request deadlines and cancelled
    HTTP request contexts are.
  - **I** (consumers): go-mtec2mqtt's watchdog calls `Connect` only when
    `IsConnected()` is false (`internal/coordinator/coordinator.go:1079-1084`),
    so the `Connect` site is not hit today; neither consumer passes a
    deadline context to a call yet (phase-0 verify), so the measured harm
    is latent.
- **Reference:** `context` package contract (a blocking call returns
  promptly once its context is done); TCP guide §4.4.1 (one outstanding
  transaction is the client's choice, not a reason to ignore the caller).
- **Proposed fix:** replace `mu` for transactions with a one-slot
  semaphore (`sem chan struct{}`, cap 1) acquired with
  `select { case c.sem <- struct{}{}: case <-ctx.Done(): return nil, fmt.Errorf("modbus: %w", ctx.Err()) }`;
  keep `conn` guarded under it. `Connect`'s pre-check reads the lock-free
  view (`c.active.Load() != nil`), and its install step acquires the slot
  with the same `select`. Correct the `mu` comment. No API change.
- **Red tests:** `/tmp/claude-1000/-home-markus-Dokumente-GitHub/deb05221-8dcf-4271-a32d-e1a5bfa45806/scratchpad/modbus-W/w_red_test.go`
  (both fail at `12f089f`: 8.0 s each against a 1 s bound).

(Held in `held/phase-1-W-held.md` while open; published after its
fix `37e9b91` merged with #8, MB-P2-doc-01.)

### MB-P1-err-01 — a context already past its deadline poisons a healthy connection

- **Severity:** low. **Status:** open.
- **Where:** `client.go:328` (fast path checks `ctx.Err()` only),
  `:340-343` (`effectiveDeadline` may return a time in the past),
  `:358-359` (the write fails, `failLocked` poisons).
- **Claim:**
  - **M** (`modbus-W/w_red2_test.go`, `TestW_PastDeadlineDoesNotPoison`): a
    context whose deadline has passed but whose `Err()` is still nil (the
    window between the deadline and the context's own timer firing,
    modelled by a wrapper context) gets past the fast path; `do` sets a
    past socket deadline, the write fails before a byte leaves
    (`modbus: write: context deadline exceeded: i/o timeout`) and the
    connection is **poisoned** — the next call reports `ErrNotConnected`
    and the consumer reconnects, although the device was never touched.
  - **I:** with a real `context.WithTimeout` the window is the timer's
    latency (microseconds to a scheduler tick under load); a consumer that
    chains a group read on one short-deadline context hits it at the tail.
    Cost: one needless reconnect, no wrong data.
- **Reference:** decision 15 (a call ended by the caller is reported as
  the caller's); `do`'s own comment `:325-327` (a call that cannot run
  must not touch the wire).
- **Proposed fix:** after `effectiveDeadline`, `if ctxBound && !deadline.After(time.Now()) { return nil, fmt.Errorf("modbus: %w", context.DeadlineExceeded) }`
  before `SetDeadline`, without poisoning.
- **Red test:** `modbus-W/w_red2_test.go`.

### MB-P1-err-02 — `Config.Timeout` on the dial reports `context.DeadlineExceeded` (incomplete MB-P0-err-01)

- **Severity:** low. **Status:** open.
- **Where:** `client.go:129` (`net.Dialer{Timeout: cfg.Timeout}`),
  `:165` (dial), `:172-173` (the error wrapped as is).
- **Claim:**
  - **M** (`modbus-W/w_red3_test.go`, `TestW_ConnectTimeoutAloneIsNoContextError`;
    `w_probe2_test.go`): a dial to an unroutable address cut by
    `Config.Timeout` alone (Background context) returns
    `modbus: dial …: i/o timeout` that **matches `context.DeadlineExceeded`**
    and does **not** match `os.ErrDeadlineExceeded` — `net` implements the
    dialer timeout as an internal context deadline. A transaction cut by
    the same `Timeout` reports the opposite (`os.ErrDeadlineExceeded`, no
    context error; `client_test.go:221-226`, `lifecycle_test.go:523-537`).
  - **I:** `CLAUDE.md` ("Errors") and decision 15 say a context error means
    the caller ended the call. A consumer that skips logging or retry on
    `context.DeadlineExceeded` treats an unreachable device at connect as
    its own deadline. Neither consumer branches on the class of a `Connect`
    error today (go-mtec2mqtt logs it, `coordinator.go:1084-1087`).
  - MB-P0-err-01 fixed the class for transactions only; `Connect` was not
    in its tests.
- **Reference:** decision 15; `CLAUDE.md` "Errors".
- **Proposed fix:** dial without `Dialer.Timeout`, on
  `context.WithTimeoutCause(dctx, c.cfg.Timeout, errDialTimeout)`; when the
  dial fails and `ctx.Err() == nil` and the epoch is live, wrap
  `os.ErrDeadlineExceeded` instead of the dial error's context class
  (keep the text). Or document `Connect`'s classes explicitly. Red test
  needs an unroutable address (it skips where `10.255.255.1` answers).
- **Red test:** `modbus-W/w_red3_test.go`.

### MB-P1-test-01 — the golden frames anchor no boundary frame

- **Severity:** low. **Status:** open.
- **Where:** `protocol/testdata/*.bin` (13 frames), `protocol/mbap_test.go:31-253`.
- **Claim:** **M** (listing, hex): the largest response is 8 registers
  (`0x13`); there is no 125-register FC03 response (length 253, ADU 259, the
  `MaxPDULen` edge the decoder and `DecodeHeader` bound), no frame at MBAP
  length 254, no exception code beyond 01–04 (05, 06, 08, 0A, 0B — the
  gateway codes 0A/0B are what a consumer behind a gateway sees), no FC06
  at register 0xFFFF. **I:** `make cross-check` therefore never checks the
  codec at its limits against pymodbus; the limits are held only by
  hand-written unit tests and fuzz invariants written from the same reading
  of the spec.
- **Reference:** `CLAUDE.md` "Wire correctness is anchored externally";
  AP §4.1, §6.3, §7.
- **Proposed fix:** add to `generate_vectors.py` and `cross_check.py`: FC03
  request and response for 125 registers, FC03 exceptions 05/06/08/0A/0B,
  FC06 request/response at 0xFFFF / 0xFFFF; golden tests for each.

### MB-P1-test-02 — the serialisation test's in-flight assertion is vacuous

- **Severity:** note. **Status:** open.
- **Where:** `client_test.go:665-704`; `modbustest/server.go:191-228`.
- **Claim:** **M** (reading): the mock serves one connection strictly in
  sequence (read header, read PDU, handle, write, loop), so its in-flight
  counter can never exceed 1 whatever the client does — a pipelining
  client would pass `maxInflight == 1`. **I:** the test still fails for a
  broken client through the TID check (answers go to the wrong reader),
  but not for the reason its comment states.
- **Proposed fix:** count on the client side (a `scriptedConn` that
  records a second `Write` before the first response was read), or assert
  in the server that no second request header is already buffered.

### MB-P1-test-03 — two failure tests assert only `err != nil`

- **Severity:** note. **Status:** open.
- **Where:** `client_test.go:489-505` (`TestConnectionDropDuringResponse`:
  no class, no poison check, a non-EOF error is only logged),
  `:608-623` (`TestTruncatedResponsePoisonsConnection`: no class).
- **Claim:** **M** (reading). A regression that reports a drop as success-
  shaped or as `ErrNotConnected` without poisoning passes. **I:** the fuzz
  model covers the truncation, not the drop.
- **Proposed fix:** `errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF)`
  plus `requireNextCallNotConnected` in both.

### MB-P1-test-04 — timing by sleep in three client tests

- **Severity:** note. **Status:** open.
- **Where:** `client_test.go:408-445` (`TestIsConnectedDoesNotBlockOnInflightTransaction`,
  `time.Sleep(50ms)` "let the read take the transaction lock" — if it has
  not, the assertion is vacuous), `:379-404` (deadline-hook tests sleep
  50 ms to observe absence), `:447-487` (`TestCloseInterruptsInflightTransaction`,
  50 ms sleep, 500 ms bound).
- **Claim:** **I** (reading): vacuous or flaky under load on the three CI
  OSes; `lifecycle_test.go` already shows the channel-based pattern
  (`parkedRead`).
- **Proposed fix:** move them onto `scriptedConn` with the `waiting`
  channel; T judges flake history.

### MB-P1-test-05 — the client fuzz target models no interruption or second caller

- **Severity:** note. **Status:** open.
- **Where:** `fuzz_test.go:94-169`.
- **Claim:** **M** (reading): the hostile device answers instantly
  (scriptedConn never blocks); cancellation is only "already cancelled".
  Mid-flight cancel, context deadline, `Close` and concurrent callers are
  covered by deterministic unit tests only, which is why conc-01 and err-01
  were not found by fuzzing (I).
- **Proposed fix:** a flag that interrupts the call at a fuzzer-chosen read
  (cancel, `Close`, or deadline) with the class asserted, and one that runs
  a second caller with its own short deadline (conc-01's invariant).

### MB-P1-api-01 — `Header.Length()` is not the MBAP length field

- **Severity:** note. **Status:** open.
- **Where:** `protocol/mbap.go:69-79`.
- **Claim:** **M** (reading): the MBAP field "Length" counts unit id + PDU
  (TCP §3.1.3); `Header.Length()` returns the PDU length (field − 1). The
  comment says so, the name invites an off-by-one in a consumer that
  builds frames from `protocol`.
- **Proposed fix:** rename to `PDULen()` (API break, decision 4: a
  `CHANGELOG.md` line), or keep and note it in the type comment's first
  line.

### MB-P1-wire-01 — exception names follow the pre-v1.1b3 wording

- **Severity:** note. **Status:** open.
- **Where:** `protocol/mbap.go:37-48` (`ExceptionSlaveDeviceFailure`,
  `ExceptionSlaveDeviceBusy`), `:101-106` (names).
- **Claim:** **I, unverified against the PDF:** AP v1.1b3 calls 04/06
  "SERVER DEVICE FAILURE" / "SERVER DEVICE BUSY"; the code uses the older
  "slave" wording. Wire bytes are unaffected.
- **Proposed fix:** the verifier checks AP §7 in the PDF; if confirmed,
  add `ExceptionServerDeviceFailure`/`Busy` and the spec's names (keep or
  drop the old identifiers per decision 4).

## Not checked

- The Modbus PDFs were not re-read in this session; section numbers rest
  on `phase-0-verify.md` (wire-01 is flagged I for that reason).
- Windows and macOS socket behaviour (half-close, RST timing) — Linux only.
- A real device or gateway; pymodbus cross-check not rerun (no codec
  change at HEAD since phase 0's 13/13).
- `modbustest/*` beyond the serve loop — unit T.

## File coverage

Read completely at `12f089f`:

| File | Lines |
| --- | --- |
| `client.go` | 477 |
| `protocol/mbap.go` | 251 |
| `client_test.go` | 705 |
| `lifecycle_test.go` | 324 |
| `scriptedconn_test.go` | 243 |
| `errwrap_test.go` | 72 |
| `fuzz_test.go` | 311 |
| `protocol/mbap_test.go` | 369 |
| `protocol/fuzz_test.go` | 108 |
| `protocol/testdata/*.bin` (13 golden frames) | 155 bytes |

Read in part: `modbustest/server.go:183-228` (for test-02).
