# Phase 2, run 1 — full-cut read (go-modbus)

- **Code:** `review/p2` at `55517cb` (main after phase 1, #8); the worktree
  stayed clean (no tracked file changed). Gates, probes and red tests ran in
  a `git archive HEAD` copy:
  `/tmp/claude-1000/-home-markus-Dokumente-GitHub/deb05221-8dcf-4271-a32d-e1a5bfa45806/scratchpad/modbus-p2/`
  (below: `modbus-p2/`); the red tests are also kept in
  `…/scratchpad/red-p2/`.
- **Delta read:** `git diff 12f089f..55517cb` (47 files, +2404 −589), every
  changed line of code, tests, workflows, Makefile and docs; notes as needed.
- **Toolchain:** go1.27.4 linux/amd64, golangci-lint 2.14.0, gofumpt
  v0.12.0, Python 3.14.2, pymodbus 3.13.1; every Go run `GOMAXPROCS=2`,
  `-p 2`, fuzz `-parallel=2`.
- **Date:** 2026-11-29.
- **Inputs:** `README.md` (plan), `decisions.md` (1–20), `phase-1-register.md`,
  `phase-1-fix.md`, `phase-1-fix-held.md`, `phase-1-premerge.md`,
  `phase-1-W.md`, `phase-1-W-held.md`, `CLAUDE.md`; `threat-model.md` by its
  headings; consumers `../go-mtec2mqtt` (`b98904c`) and `../go-keba2mqtt`
  (`c727b3d`) read-only; repository settings by `gh api` GETs.
- **Marks:** **M** measured (test, probe or `gh api` run, line read at HEAD),
  **I** inferred. Spec: Modbus Application Protocol v1.1b3 ("AP"), Modbus
  Messaging on TCP/IP Implementation Guide v1.0b ("TCP"); section numbers as
  in phase 0/1, not re-read from the PDFs.

## Guards and probes

| Run | Result |
| --- | --- |
| `make check` | exit 0: vet, gofumpt clean, golangci-lint 0 issues, `go test -race` 3 packages ok |
| `make cover-check` | exit 0: root 99.4 %, `modbustest` 95.5 %, `protocol` 100.0 % |
| `make fuzz-smoke` | exit 0: `./protocol` 4 targets, root 2 targets (`FuzzClientInterrupted` 20 k execs, `FuzzClientHostileDevice` 76 k execs), 10 s each |
| `go test -race -count=5 -timeout=600s ./...` | 3 packages ok (root 7.4 s) |
| `CGO_ENABLED=0 GOARCH=386 go test ./...` | 3 packages ok |
| `make cross-check` | exit 0: generator in place without drift, 21/21 frames match pymodbus 3.13.1; every `.bin` is also loaded by `protocol/mbap_test.go` |
| `modbus-p2/p2_probe_test.go` (`TestP2CloseVsInstall`) | 6 / 100 000 runs end connected after `Close` returned (conc-01); 0 / 100 000 with the proposed fix applied in the copy, race suite green |
| `modbus-p2/modbustest/p2_probe_test.go` | **2 red**: `WithUnitID(0)` never answers its own unit (api-01); `SetUint32(0xFFFF, …)` writes register 0 (api-02) |
| `gh api` GETs (settings) | see "Supply chain" below |

### What held (no finding)

- **Slot semaphore (`client.go:101`, `:263-285`).** Lock = send, unlock =
  receive on a cap-1 channel; orders like `sync.Mutex`, `-race` clean ×5.
  A receive that frees the buffer hands the slot to the oldest blocked
  sender inside the runtime, so the non-blocking first attempt in
  `acquireSlot` cannot barge past a queued `Close` (`lockSlot`) or caller:
  FIFO holds. Every acquire is paired with one `defer unlockSlot()`; no
  path takes it twice in one goroutine. No goroutine or timer per wait.
- **`do` (`:374-449`).** Slot → `liveLocked` → `ctx.Err` → TID → past
  deadline check (`:398-404`, returns before `SetDeadline`, no poison) →
  hook armed after `SetDeadline` → disarmed before the slot is released
  (LIFO defers). A queued caller whose context ends gives up in
  `acquireSlot` without touching the wire; one whose slot and done
  context race is caught by `:386`.
- **Dial classing (`:169`, `:203-223`).** `ctxBound` is computed before the
  dial from the same `min(ctx, Timeout)` the dialer takes; epoch-cut dials
  are classed first (`:171-176`); a caller-cancelled dial carries the
  context error, a `Config.Timeout` dial `os.ErrDeadlineExceeded` only, the
  net error by `%v`; other dial errors stay wrapped. Consumers: go-keba2mqtt
  `internal/coordinator/write.go:191-198` and go-mtec2mqtt
  `internal/coordinator/coordinator.go:1175-1186` treat
  `context.DeadlineExceeded` as final; a device-side `Connect` timeout is
  now `os.ErrDeadlineExceeded` and stays transient there — the change helps
  both.
- **`Connect` install wait (`:181-185`).** Wrapped once (err-150 guard);
  the socket is closed on give-up.
- **Wire.** No codec logic changed in the delta (`protocol/mbap.go`:
  comments and two exception messages only); the phase-1 W list of what
  held stands. The 8 new golden frames read by hand: 125-register
  response length field `0x00FD`, 259 bytes; exception PDUs 2 bytes; FC06
  at `ffff ffff`.
- **`modbustest`.** The panic recovery (`server.go:220-229`) does not
  swallow `runtime.Goexit`; `tb.Errorf` from the serve goroutine is legal
  and runs before cleanup ends (`Close` waits for the serve goroutines).
  `heldServer`'s release is registered after `NewServer`'s cleanup, so it
  runs first (LIFO). `Bank.Handle` order matches AP §6.3/§6.6 (function,
  quantity, address).
- **Consumers.** go-mtec2mqtt aliases `Client`, `Config` and the three
  transport sentinels and uses `errors.AsType[*protocol.ExceptionError]`;
  go-keba2mqtt wraps the client in `keba.Device` and tests on
  `modbustest.Bank`. Neither uses an identifier the delta changed; neither
  calls `WithUnitID` or compares exception message text.

## Supply chain (read-only `gh api`)

- **M:** `actions/permissions`: `allowed_actions: selected`,
  `sha_pinning_required: true`; `selected-actions`: GitHub-owned plus
  `dependabot/fetch-metadata@*`, `softprops/action-gh-release@*` — exactly
  the third-party actions in use (decision 19). `fork-pr-contributor-approval`:
  `all_external_contributors`. `workflow`: default `read`, cannot approve
  reviews. Branch protection: 8 required checks pinned to app 15368 incl.
  `cover` and `cross-check`, strict, `enforce_admins` on, conversation
  resolution on, no force push or deletion. Ruleset "release tags" on
  `refs/tags/v*` (creation, update, deletion, non-fast-forward; bypass admin
  role 5). Immutable releases on. Secrets 0, environments 0. Secret
  scanning and push protection on; private vulnerability reporting on.
- **M:** every `uses:` pinned to a full SHA with a version comment; every
  job has `timeout-minutes`; `persist-credentials: false` on every
  checkout; no `${{ }}` of an event field reaches a `run:` script
  (`dependabot-auto-merge.yml` passes them through `env`).
- **M:** the last main runs (`ci`, `codeql` at `55517cb`) are green.

## Findings

| ID | Severity | Status | Where |
| --- | --- | --- | --- |
| MB-P2-conc-01 | low | open | `client.go:187-198`, `:246-261` |
| MB-P2-api-01 | low | open | `modbustest/server.go:133-144`, `:270-277` |
| MB-P2-doc-01 | low | open | `notes/review/2026-11-28/phase-1-register.md:10`, `phase-1-fix.md:72`, `phase-1-W.md:75`, `:86-88`, `phase-1-verify.md:1-5`, `phase-1-premerge.md:1-3` |
| MB-P2-api-02 | note | open | `modbustest/bank.go:53-61` |
| MB-P2-test-01 | note | open | `fuzz_interrupt_test.go:59-60`, `:104-117` |
| MB-P2-sup-01 | note | open | `.github/workflows/codeql.yml:37-43` |
| MB-P2-doc-02 | note | open | `CHANGELOG.md:6`, `:34` |
| MB-P2-doc-03 | note | open | `notes/review/2026-11-28/phase-1-fix.md:102`, `.github/workflows/ci.yml:146` |

No high, no medium. None of the rows is a security item the peer can
trigger, so there is no `held/phase-2-run1-held.md`.

### MB-P2-conc-01 — a `Connect` installing across a concurrent `Close` stays connected; the comment's invariant does not hold

- **Severity:** low. **Status:** open.
- **Where:** `client.go:187-198` (epoch re-check, then `setConnLocked`),
  `:246-261` (`Close`: cancel epoch, `active.Swap(nil)`, then `lockSlot`).
- **Claim:**
  - **M** (reading): the comment at `:187-189` says "Close cancels the epoch
    before it retires the installed socket, so either it sees this one or
    this sees its cancel". The interleaving *Connect checks epoch (`:190`)
    → Close cancels the epoch (`:248`) → Close swaps `active` (still nil,
    `:253`) → Connect stores (`:198`)* satisfies neither: `Close` then takes
    the slot, `liveLocked` finds `active == conn` and keeps it.
  - **M** (`modbus-p2/p2_probe_test.go`, `TestP2CloseVsInstall`): dial
    returns at once, `Close` started after the dial returned; in 6 of
    100 000 runs both return with `Connect` = nil and `IsConnected()` true
    after `Close` returned, the socket open.
  - **I:** linearizable as "Close, then Connect" (the calls overlap), so no
    contract in `README.md` or `CHANGELOG.md` is broken; the cost is a
    reconnect loop racing a shutdown `Close` leaving one socket open after
    `Close` returned — for go-keba2mqtt's P40, which expects a single
    client, until the process exits. Both consumers stop their watchdog
    through the run context before the deferred `Close`, so the window is
    not hit today.
- **Reference:** the comment itself; CHANGELOG "a socket that arrives after
  `Close` is discarded".
- **Proposed fix (tested in the copy: 0 / 100 000, race suite green):**
  after `c.setConnLocked(conn)` re-check `epoch.Err()`; if cancelled,
  `c.poisonLocked()` and return the "closed during connect" error wrapping
  `ErrNotConnected` (cancel precedes Swap precedes Store precedes the
  check, so one of the two now always sees the other). Correct the comment.
  Guard: a deterministic test needs a hook between the check and the store
  (e.g. the `dial` seam's sibling, a test-only `beforeInstall func()`);
  otherwise keep the stress probe as a `-count`-bounded test.
- **Red test:** `…/scratchpad/red-p2/root_p2_probe_test.go` (statistical).

### MB-P2-api-01 — `WithUnitID(0)` makes the mock answer nothing

- **Severity:** low. **Status:** open.
- **Where:** `modbustest/server.go:270-277` (the broadcast case is tested
  before the configured unit), doc `:133-138`.
- **Claim:**
  - **M** (`modbus-p2/modbustest/p2_probe_test.go`,
    `TestP2WithUnitIDZeroNeverAnswers`): `WithUnitID(0)` and a client with
    `UnitID: 0` → `read header: … i/o timeout`; every other unit gets 0x0B.
    The server is silent for every request, and the doc does not say so.
  - **I:** go-mtec2mqtt's unit id defaults to 0 today (decision 15 moves
    the default in the consumer wave); a consumer test that writes
    `WithUnitID(cfg.UnitID)` gets timeouts, not a gateway.
- **Reference:** decision 15 (unit 0 documented as broadcast); the
  `WithUnitID` doc.
- **Proposed fix:** fail the test in `WithUnitID(0)` (`tb.Fatalf`: "unit 0
  is the broadcast address, a gateway's device cannot have it"), or treat
  0 as "answer unit 0" and say so; either with a doc line and a test.
- **Red test:** `…/scratchpad/red-p2/modbustest_p2_probe_test.go`.

### MB-P2-doc-01 — the held phase-1 row was published but its placeholders were not replaced

- **Severity:** low (the same class as MB-P1-doc-52, a second time).
  **Status:** open.
- **Where:** `phase-1-register.md:10` (`MB-P1-conc-01 | → 37e9b91`, no
  closing status); `phase-1-fix.md:72` (`(held) MB-P1-conc-01 | → 37e9b91`);
  `phase-1-W.md:75`, `:86-88` ("(held) … open", "Held in
  `held/phase-1-W-held.md` until its fix merges"); `phase-1-verify.md:1-5`
  and `phase-1-premerge.md:1-3` ("held … Untracked") — all tracked at
  `55517cb`.
- **Claim:** **M** (reading): `phase-1-W-held.md` and `phase-1-fix-held.md`
  were committed with #8, but the rows they were to replace still carry the
  placeholders, and two tracked files call themselves untracked. The plan's
  "Done" ("every finding … has one of the closing statuses"; "held rows are
  published with the pull request that carries their fix") is not met for
  conc-01 in the register. **I:** the phase-1 publication step has no
  check; the class recurred after doc-52 was fixed.
- **Reference:** `README.md` (plan), "Status" and "Done".
- **Proposed fix:** register row → "fixed `37e9b91` (#8)"; replace the
  placeholders in `phase-1-fix.md` and `phase-1-W.md` with the held text;
  drop the "held/Untracked" headers. Guard: a step in the fix wave's
  pre-merge read — `grep -rn '(held)\|Untracked' notes/review/` empty for
  every row whose fix is in the pull request.

### MB-P2-api-02 — `Bank.SetUint32` at 0xFFFF writes its low word to register 0

- **Severity:** note. **Status:** open.
- **Where:** `modbustest/bank.go:59` (`address+1` wraps).
- **Claim:** **M** (`TestP2SetUint32Wraps`): `SetUint32(0xFFFF, 0x00010002)`
  sets register 0 to 2. `Bank.read` refuses to wrap (`:140-142`); the
  setter does it silently. **I:** a test helper, no consumer sets 0xFFFF.
- **Proposed fix:** refuse (`panic` with a message, as a programming error
  in a test) or document; test.

### MB-P2-test-01 — `FuzzClientInterrupted` states an invariant it does not assert

- **Severity:** note. **Status:** open.
- **Where:** `fuzz_interrupt_test.go:59-60` ("a waiting second caller
  returns … without writing a frame"), `:104-117`.
- **Claim:** **M** (reading): nothing counts writes; only the second
  caller's error class is checked. **I:** with the slot held by the first
  caller a write is impossible today; a regression that let a queued caller
  write would surface as a TID mismatch on the first call, not as this
  invariant.
- **Proposed fix:** count `Write` calls in `scriptedConn` and assert the
  count is unchanged across the second caller, or drop the clause.

### MB-P2-sup-01 — CodeQL does not scan the workflows

- **Severity:** note. **Status:** open.
- **Where:** `.github/workflows/codeql.yml:37-43` (`languages: go`).
- **Claim:** **M** (reading): the `pull_request_target` workflow
  (`dependabot-auto-merge.yml`) and the `contents: write` release workflow
  are checked by reading only. **I:** CodeQL's `actions` language covers
  expression injection and untrusted checkout in exactly these.
- **Proposed fix:** a second matrix entry `actions` (`build-mode: none`),
  GitHub-owned, inside decision 19's allow-list; or accept with the reason.

### MB-P2-doc-02 — `CHANGELOG.md` before the release

- **Severity:** note. **Status:** open.
- **Where:** `CHANGELOG.md:6` (`## [Unreleased]`), `:34` (a blank line
  splits the "Changed" list).
- **Claim:** **M** (reading): `release-on-tag.yml` extracts `## [x.y.z]`
  and fails without it, so the release commit must rename the section
  (decision 3). The content is an `Added` (`WithUnitID`) plus behaviour
  changes with migration notes and no API break → **I:** `0.3.0`. The
  section otherwise matches the delta (each phase-1 code change has a
  line; `Header.Length` is doc-only).
- **Proposed fix:** in the release pull request: `## [0.3.0] - <date>`,
  remove the blank line at `:34`, add a fresh empty `[Unreleased]` only if
  wanted.

### MB-P2-doc-03 — the phase-1 notes name a Python patch the workflow does not pin

- **Severity:** note. **Status:** open.
- **Where:** `phase-1-fix.md:102` ("runs on Python 3.14.2"),
  `ci.yml:146` (`python-version: "3.14"`, the comment at `:141-143` says
  minor only).
- **Claim:** **M** (reading): the workflow pins the minor by design; the
  disposition overstates it.
- **Proposed fix:** "Python 3.14 (minor pinned)" in `phase-1-fix.md`.

## Phase-1 rows re-checked

Each closed row re-read at `55517cb`; "guard" is the standing test or gate
found and run.

| Row | Verdict |
| --- | --- |
| MB-P1-conc-01 | fixed: slot semaphore as designed (above); guards `TestQueuedCallHonoursItsContext`, `TestConnectDoesNotWaitForTransaction`, `FuzzClientInterrupted` (second caller) — all green. Register status missing: MB-P2-doc-01 |
| MB-P1-err-01 | fixed `client.go:398-404`; `TestPastContextDeadlineDoesNotPoison` |
| MB-P1-err-02 | fixed `:169`, `:203-223`; `TestConnectTimeoutClassedByDeadlineOwner` (both net shapes, deterministic) |
| MB-P1-err-150 | fixed `:181-185`; `TestConnectContextEndsWhileWaitingForSlot` counts the prefix |
| MB-P1-test-01 (+53) | fixed: 8 frames, cross-checked 21/21 here, each loaded by a Go test |
| MB-P1-test-02 (+54) | fixed: `TestConcurrentCallsNeverPipeline` counts on the client side |
| MB-P1-test-03 (+52) | fixed: drop test asserts class and poison; truncation asserts `io.ErrUnexpectedEOF` |
| MB-P1-test-04 | fixed: `heldServer` signal instead of sleeps; two absence windows remain, accepted with a comment |
| MB-P1-test-05 | fixed: `FuzzClientInterrupted` in `make fuzz-smoke` (one unasserted clause: MB-P2-test-01) |
| MB-P1-test-50 | fixed: generator restored; `make cross-check` reruns it and fails on drift (run here, no drift) |
| MB-P1-test-51 | fixed: `deadlineOnly` + `honourDeadline`; `TestSocketDeadlineFromContextReportsDeadlineExceeded` |
| MB-P1-test-55 | fixed: `errwrap_test.go` walks the module, checks `errors.New` outside package `var` |
| MB-P1-test-56 | fixed for the client (`TestCloseBetweenDialAndInstallDiscardsSocket`); the window after the install's epoch check is MB-P2-conc-01 |
| MB-P1-test-57 | fixed: `test-cover` uses `TEST_TIMEOUT` |
| MB-P1-api-01 | fixed by doc (`protocol/mbap.go:73-87`) |
| MB-P1-api-50 | fixed `bank.go:135`; `TestBankReadQuantityProtocolLimit` |
| MB-P1-api-51 | fixed `server.go:133-144`, `:270-277`; `TestServerWithUnitID` (unit 0 as the configured unit: MB-P2-api-01) |
| MB-P1-api-52 | fixed `bank.go:109-127`; `TestBankChecksFunctionBeforeLength` |
| MB-P1-api-53 | fixed `server.go:73-76`, `:185-187`, `:218-229`; `TestNewServerRejectsNilHandler`, `TestServerReportsPanickingHandler` |
| MB-P1-wire-01 | fixed (messages); `TestExceptionErrorMessages` |
| MB-P1-doc-50, -51, -53 | fixed (README, `mbap.go:12-14`, AI_POLICY, `.gitignore`, codeql comment) |
| MB-P1-doc-52 | fixed for phase 0; the same class recurred for phase 1: MB-P2-doc-01 |
| MB-P1-sup-50 | fixed: `run-fuzz` fails on an empty target list (`Makefile:112-123`), printed counts seen here |
| MB-P1-sup-51 | fixed: `ci.yml:168-178` (upload on failure; not exercised) |
| MB-P1-sup-52, -53, -54, -55, -56 | fixed in the workflows as described; sup-54's Python note: MB-P2-doc-03 |
| Decision 19 / fork approval | applied: allow-list and `all_external_contributors` read back by `gh api` |

## Not checked

- The Modbus PDFs (section numbers from phase 0/1).
- Windows and macOS socket behaviour (Linux only; CI's matrix is green at
  `55517cb`).
- The workflows' runtime paths that only run on GitHub (upload on fuzz
  failure, the release job, `pull_request_target`); read, not exercised.
- A real device or gateway.
- `threat-model.md` beyond its headings; older notes by grep only.

## File coverage

Every tracked file at `55517cb` (75), lines by `wc -l`.

| File | Lines | Read |
| --- | --- | --- |
| `.claude/settings.json` | 2 | read |
| `.githooks/pre-commit` | 36 | read |
| `.github/CODEOWNERS` | 3 | read |
| `.github/FUNDING.yml` | 15 | read |
| `.github/SPONSORING.md` | 4 | read |
| `.github/dependabot.yml` | 37 | read |
| `.github/workflows/ci.yml` | 176 | read |
| `.github/workflows/codeql.yml` | 48 | read |
| `.github/workflows/dependabot-auto-merge.yml` | 53 | read |
| `.github/workflows/release-on-tag.yml` | 95 | read |
| `.gitignore` | 36 | read |
| `.golangci.yaml` | 111 | read (settings; exclusions skimmed) |
| `AI_POLICY.md` | 82 | read |
| `CHANGELOG.md` | 121 | read |
| `CLAUDE.md` | 90 | read |
| `LICENSE` | 21 | read |
| `Makefile` | 170 | read |
| `README.md` | 141 | read |
| `SECURITY.md` | 43 | read |
| `client.go` | 541 | read |
| `client_test.go` | 807 | delta in full; unchanged lines by grep (read in phase 1) |
| `errwrap_test.go` | 110 | read |
| `fuzz_interrupt_test.go` | 159 | read |
| `fuzz_test.go` | 311 | delta, fuzzRun and setup in full; model unchanged since phase 1; run |
| `go.mod` | 3 | read |
| `lifecycle_test.go` | 545 | delta in full (lines 324–545); lines 1–323 unchanged since phase 1, by grep |
| `modbustest/bank.go` | 168 | read |
| `modbustest/bank_test.go` | 144 | delta in full; rest unchanged |
| `modbustest/lifecycle_test.go` | 210 | delta in full; rest unchanged |
| `modbustest/server.go` | 331 | read |
| `modbustest/server_test.go` | 115 | delta and TestServerWithUnitID in full; rest unchanged |
| `notes/review/2026-11-28/README.md` | 173 | read |
| `notes/review/2026-11-28/decisions.md` | 46 | read |
| `notes/review/2026-11-28/phase-0-evidence.md` | 338 | by grep (held markers, status) |
| `notes/review/2026-11-28/phase-0-fix.md` | 112 | by grep (held markers, status) |
| `notes/review/2026-11-28/phase-0-register.md` | 70 | by grep (held markers, status) |
| `notes/review/2026-11-28/phase-0-settings.md` | 103 | by grep (held markers, status) |
| `notes/review/2026-11-28/phase-0-verify.md` | 259 | by grep (held markers, status) |
| `notes/review/2026-11-28/phase-1-T.md` | 486 | by grep (held markers, status) |
| `notes/review/2026-11-28/phase-1-W-held.md` | 52 | read |
| `notes/review/2026-11-28/phase-1-W.md` | 268 | read |
| `notes/review/2026-11-28/phase-1-fix-held.md` | 12 | read |
| `notes/review/2026-11-28/phase-1-fix.md` | 133 | read |
| `notes/review/2026-11-28/phase-1-premerge.md` | 73 | read |
| `notes/review/2026-11-28/phase-1-register.md` | 47 | read |
| `notes/review/2026-11-28/phase-1-verify.md` | 70 | by grep (held markers, status) |
| `notes/review/2026-11-28/threat-model.md` | 520 | headings only |
| `protocol/fuzz_test.go` | 108 | unchanged since phase 1; run (fuzz-smoke) |
| `protocol/mbap.go` | 259 | read |
| `protocol/mbap_test.go` | 436 | delta in full; fixture loader; rest unchanged |
| `protocol/testdata/cross_check.py` | 173 | read |
| `protocol/testdata/fc03_exc__code10_gateway_path_tid0005_uidf7.bin` | 1 | via Go golden tests + cross-check (bytes: 9) |
| `protocol/testdata/fc03_exc__code11_gateway_target_tid0005_uidf7.bin` | 0 | via Go golden tests + cross-check (bytes: 9) |
| `protocol/testdata/fc03_exc__code1_illegal_function_tid0005_uidf7.bin` | 0 | via Go golden tests + cross-check (bytes: 9) |
| `protocol/testdata/fc03_exc__code2_illegal_addr_tid0005_uidf7.bin` | 0 | via Go golden tests + cross-check (bytes: 9) |
| `protocol/testdata/fc03_exc__code3_illegal_value_tid0005_uidf7.bin` | 0 | via Go golden tests + cross-check (bytes: 9) |
| `protocol/testdata/fc03_exc__code4_slave_failure_tid0005_uidf7.bin` | 0 | via Go golden tests + cross-check (bytes: 9) |
| `protocol/testdata/fc03_exc__code5_acknowledge_tid0005_uidf7.bin` | 0 | via Go golden tests + cross-check (bytes: 9) |
| `protocol/testdata/fc03_exc__code6_server_busy_tid0005_uidf7.bin` | 0 | via Go golden tests + cross-check (bytes: 9) |
| `protocol/testdata/fc03_exc__code8_memory_parity_tid0005_uidf7.bin` | 0 | via Go golden tests + cross-check (bytes: 9) |
| `protocol/testdata/fc03_req__addr00000_count125_tid0004_uidf7.bin` | 0 | via Go golden tests + cross-check (bytes: 12) |
| `protocol/testdata/fc03_req__addr10000_count8_tid0001_uidf7.bin` | 0 | via Go golden tests + cross-check (bytes: 12) |
| `protocol/testdata/fc03_req__addr11000_count2_tid0002_uidf7.bin` | 0 | via Go golden tests + cross-check (bytes: 12) |
| `protocol/testdata/fc03_req__addr31000_count6_tid0003_uidf7.bin` | 0 | via Go golden tests + cross-check (bytes: 12) |
| `protocol/testdata/fc03_resp_addr00000_count125_tid0004_uidf7.bin` | 2 | via Go golden tests + cross-check (bytes: 259) |
| `protocol/testdata/fc03_resp_addr10000_count8_tid0001_uidf7.bin` | 0 | via Go golden tests + cross-check (bytes: 25) |
| `protocol/testdata/fc03_resp_addr11000_count2_tid0002_uidf7.bin` | 0 | via Go golden tests + cross-check (bytes: 13) |
| `protocol/testdata/fc06_exc__code2_illegal_addr_tid0010_uidf7.bin` | 0 | via Go golden tests + cross-check (bytes: 9) |
| `protocol/testdata/fc06_req__addr52000_val0001_tid0010_uidf7.bin` | 0 | via Go golden tests + cross-check (bytes: 12) |
| `protocol/testdata/fc06_req__addr65535_valffff_tid0011_uidf7.bin` | 0 | via Go golden tests + cross-check (bytes: 12) |
| `protocol/testdata/fc06_resp_addr52000_val0001_tid0010_uidf7.bin` | 0 | via Go golden tests + cross-check (bytes: 12) |
| `protocol/testdata/fc06_resp_addr65535_valffff_tid0011_uidf7.bin` | 0 | via Go golden tests + cross-check (bytes: 12) |
| `protocol/testdata/generate_vectors.py` | 174 | read |
| `protocol/testdata/requirements.txt` | 6 | read |
| `scriptedconn_test.go` | 275 | read in full except unchanged helpers 60–99 |
