# Phase 1, unit T — test support, tests, supply chain, docs (go-modbus)

- **Code:** branch `review/p1` at `12f089f` (origin/main after phase 0,
  #6); worktree clean before and after. Read-only: no tracked file
  changed, nothing committed, no setting changed (`gh api` GETs only).
  Probes and mutants ran in a `git archive HEAD` copy under
  `…/scratchpad/modbus-T/` (mutants in `…/scratchpad/mbm/`).
- **Toolchain:** go1.27.4 linux/amd64; Python 3.14.2 (`ast.parse`, the
  baseline generator).
- **Date:** 2026-11-29.
- **Machine:** 5 cores shared with other agents; every Go run with
  `GOMAXPROCS=2 go test -p 2` (one stress run with `GOMAXPROCS=1 -p 1`).
- **Scope (full cut):** `modbustest/*`, every `*_test.go`,
  `protocol/testdata/*` (scripts and the 13 golden frames), `.github/`
  (4 workflows, Dependabot, funding), `Makefile`, `.githooks/`,
  `.golangci.yaml`, `go.mod`, `.gitignore`, `.claude/settings.json`,
  `README.md`, `CHANGELOG.md`, `CLAUDE.md`, `AI_POLICY.md`, `SECURITY.md`,
  repository settings. `client.go` and `protocol/mbap.go` read for context
  only (unit W owns their correctness).
- **Marks:** **M** measured (line read at HEAD, command, probe, mutant or
  `gh api` read), **I** inferred.

## Guards and probes

| Run | Exit | Summary |
| --- | --- | --- |
| `go test -race -count=1 ./...` | 0 | 3 packages ok (root 2.5 s) |
| `go test -race -count=20 -timeout=600s ./...` | 0 | 60 package runs ok, root 29 s; no `DATA RACE` |
| `GOMAXPROCS=1 go test -race -count=50` over every timing-bounded root test (`Tighter`, `IsConnectedDoesNot`, `CloseInterrupts`, `ContextCancel`, `CancelHook`, `DeadlineHook`, `MidFlight`, `Dial`, `Connect`) | 0 | 64 s, no failure |
| merged profile `-coverpkg=./...` | 0 | 97.5 %; never reached: `client.go:181-183`, `:337-338`, `:404`; `modbustest/server.go:70-71`, `:74-75`, `:166-169`, `:239-240` |
| CI history (`gh run list -L 100`) | — | 13 `ci`, 18 `codeql` runs, no failure; last `main` run 46228895130 all eight jobs green, cross-check 13/13 |
| `python3 -I protocol/testdata/generate_vectors.py` | 1 | **SyntaxError** line 35 (MB-P1-test-50) |
| baseline generator (`848ec48`) into a scratch dir, `cmp` against the 13 `.bin` | 0 | all identical: the golden frames themselves are intact |
| `make fuzz-smoke FUZZ_PKGS=./protocol` with a compile error in `protocol/fuzz_test.go` | **0** | prints the compile error, runs no target (MB-P1-sup-50) |

Mutants (each in the scratch copy, reverted):

| Mutant | Test | Result |
| --- | --- | --- |
| `do` releases `mu` right after taking the conn | `TestConcurrentReadsAreSerialised` ×5 | fails, but on `ErrTIDMismatch`, never on its `maxInflight` assertion (MB-P1-test-54) |
| deadline hook without the `done` flag | `TestDeadlineHook*`, `TestCancelHookCannotPoisonNextTransaction` | 200/200 runs fail; both tests have teeth |
| `failLocked` without the `ctxBound` case (`client.go:403`) | root package ×30 | **4/30** fail (`TestContextDeadlineTighterThanTimeout`) (MB-P1-test-51) |

Repository settings read 2026-11-29 (M): decision 10 is applied — ruleset
"release tags" (`refs/tags/v*`, creation/update/deletion/non-fast-forward,
bypass: admin role, always); immutable releases on (v0.1.0, v0.2.0 stay
mutable); `enforce_admins` on; `sha_pinning_required: true`,
`allowed_actions: all`; default workflow token `read`, Actions cannot
approve; required checks `lint`, `test (ubuntu|macos|windows-latest)`,
`fuzz-smoke`, `codeql (go)`, `cover`, `cross-check`, all `app_id: 15368`,
strict, 0 reviews, conversation resolution; they match the job names in
`ci.yml`/`codeql.yml` exactly (`vuln` not required, by decision); no
environments, no Actions or Dependabot secrets; secret scanning and push
protection on; private vulnerability reporting on; Dependabot security
updates on; open alerts: code scanning 0, secret scanning 0, Dependabot 0;
fork PR approval `first_time_contributors`. Every `uses:` SHA resolves to
the tag in its comment (checkout v7.0.1, setup-go v7.0.0, codeql-action
v4.39.3 via annotated tag, fetch-metadata v3.1.0, action-gh-release
v3 = v3.0.4). No `pull_request_target` job checks out or runs PR code; no
`${{ }}` expression reaches a `run:` script except `env.*` values set in
the workflow itself.

## Findings

No finding is an open security item, so there is no
`held/phase-1-T-held.md`.

| ID | Severity | Where |
| --- | --- | --- |
| MB-P1-test-50 | **medium** | `protocol/testdata/generate_vectors.py` |
| MB-P1-sup-50 | low | `Makefile:109-115` |
| MB-P1-sup-51 | low | `.github/workflows/ci.yml:138-150` |
| MB-P1-test-51 | low | `client.go:403-404`; `client_test.go:235-261` |
| MB-P1-test-52 | low | `client_test.go:489-505`, `:608-623` |
| MB-P1-test-53 | low | `protocol/testdata/`, `cross_check.py:57-134` |
| MB-P1-api-50 | low | `modbustest/bank.go:290-295`, `:348-355`, `:389-394` |
| MB-P1-api-51 | low | `modbustest/server.go:198-228` |
| MB-P1-doc-51 | low | `README.md:43-47` |
| MB-P1-test-54 | note | `client_test.go:665-705` |
| MB-P1-test-55 | note | `errwrap_test.go:264-276` |
| MB-P1-test-56 | note | `client.go:180-183`; `modbustest/server.go:164-169`, `:238-240` |
| MB-P1-test-57 | note | `Makefile:66-68` |
| MB-P1-api-52 | note | `modbustest/bank.go:373-386` |
| MB-P1-api-53 | note | `modbustest/server.go:65-88`, `:157-163`, `:219` |
| MB-P1-doc-50 | note | `README.md:26`; `protocol/mbap.go:12-13` |
| MB-P1-doc-52 | note | `phase-0-register.md`, `phase-0-fix.md`; `held/phase-0-fix-held.md` |
| MB-P1-doc-53 | note | `AI_POLICY.md:28`, `:67-69`; `.gitignore:20-23`; `codeql.yml:43-45`; `README.md:104`; `CLAUDE.md:61` |
| MB-P1-sup-52 | note | `ci.yml:26-28`; every job |
| MB-P1-sup-53 | note | `ci.yml:31`, `codeql.yml:25`, `go.mod:3` |
| MB-P1-sup-54 | note | `release-on-tag.yml:76`; `ci.yml:128-136` |
| MB-P1-sup-55 | note | `dependabot.yml:11-12`, `:32-33`; `dependabot-auto-merge.yml:43` |
| MB-P1-sup-56 | note | `release-on-tag.yml:4-7`, `:18-25`; ruleset 28322318 |

### MB-P1-test-50 — the golden-frame generator does not run (regression of MB-P0-doc-01)

- **Severity:** medium. **Status:** open.
- **Where:** `protocol/testdata/generate_vectors.py:4-142` and every
  function docstring (`:88-115`, `:147-174`, `:206-233`, `:266-293`,
  `:325-352`, `:384-411`).
- **Claim:**
  - M: `python3 -I protocol/testdata/generate_vectors.py` →
    `SyntaxError: unterminated string literal (detected at line 35)`. The
    file has 509 lines (131 at `848ec48`): the new module docstring was
    written over every `"""` of the file — the module docstring now
    appears five times, the old one (with "We synthesise the bytes
    directly from pymodbus' encoders") is still in it, and each function
    body starts with a stray copy (`:88-115` before
    `"""Wrap a Modbus PDU …"""`). Introduced by #6 (`git log` on the file:
    `12f089f`, the squash of `d73fc4e`, the MB-P0-doc-01 fix).
  - M: the frames themselves are intact — the baseline generator
    reproduces all 13 `.bin` byte for byte, and `cross_check.py` passes in
    CI (run 46228895130).
  - I: `CLAUDE.md` ("Wire correctness is anchored externally") and the
    plan require a codec change to come with regenerated golden frames;
    the documented way to regenerate them is broken, and nothing notices:
    `make cross-check` and the `cross-check` job run only `cross_check.py`,
    and no gate parses `generate_vectors.py`. The register's claim for
    MB-P0-wire-01 ("Golden frames regenerated: byte-identical") cannot
    have been run against the file as merged. A phase-1 codec fix by
    unit W hits this at once.
- **Reference:** `phase-0-register.md` rows MB-P0-doc-01, MB-P0-wire-01;
  `CLAUDE.md` "Code Conventions".
- **Fix:** restore the baseline body and apply the doc-01 docstring once
  (module docstring only; the six function docstrings as at `848ec48`).
  Standing guard: `make cross-check` first runs the generator into a temp
  directory and `cmp`s every `.bin` against `protocol/testdata/` (fails
  on a syntax error, on drift, and on a frame the generator no longer
  writes); the CI job inherits it.

### MB-P1-sup-50 — `fuzz-smoke` is green when nothing was fuzzed

- **Severity:** low. **Status:** open.
- **Where:** `Makefile:109-115` (and `fuzz`, `:118-124`; same shape in
  `cover-check`, `:129`).
- **Claim:** M: with a compile error in `protocol/fuzz_test.go`,
  `make fuzz-smoke FUZZ_PKGS=./protocol` prints the compiler error and
  exits 0. The target list comes from `$(go test $pkg -list '^Fuzz' | grep
  '^Fuzz')` inside a `for` word list, where `-e`/`pipefail` do not apply;
  a failing `go test -list` or a package with no `Fuzz*` left yields an
  empty loop. I: today the required `test` job catches a compile error,
  so the gap is a required check that can report green while running zero
  targets (a renamed or deleted target, a build-tag split, a typo in
  `FUZZ_PKGS`).
- **Reference:** MB-P0-test-04 (the target joined `fuzz-smoke`).
- **Fix:** collect the list first (`fns=$$(go test … -list '^Fuzz')` as
  its own command, so `-e` stops on failure), fail when it is empty, and
  print the count run per package; the same for `go list` in
  `cover-check`.

### MB-P1-sup-51 — a fuzz-smoke failure loses its input

- **Severity:** low. **Status:** open.
- **Where:** `.github/workflows/ci.yml:138-150`.
- **Claim:** M: the job runs `make fuzz-smoke` and nothing after it. I: on
  a failure `go test -fuzz` writes the crashing input to
  `testdata/fuzz/<Target>/<hash>` on the runner and prints only its path;
  the bytes are gone with the runner, so the finding cannot be reproduced
  or committed as a seed unless the fuzzer finds it again locally.
- **Fix:** an `actions/upload-artifact` step (SHA-pinned) with
  `if: failure()` over `**/testdata/fuzz/**`.

### MB-P1-test-51 — the "socket deadline was the context's" branch is guarded by chance

- **Severity:** low. **Status:** open.
- **Where:** `client.go:403-404` (`ctxBound && errors.Is(err,
  os.ErrDeadlineExceeded)`); `client_test.go:235-261`;
  `lifecycle_test.go:84-99`.
- **Claim:** M: with that case removed, the root package failed 4 of 30
  runs, always in `TestContextDeadlineTighterThanTimeout`; the merged
  profile of a green run shows `:404` unreached. The real-socket test
  races the socket deadline against the context's own timer (both 50 ms);
  `TestContextDeadlineMidFlightReportsDeadlineExceeded` never reaches the
  branch because `scriptedConn` does not expire on its deadline — only the
  hook's forced deadline ends the read, by which time `ctx.Err()` is set
  (the `:401` case). I: a regression that reports a context-deadline
  expiry as a bare device timeout (MB-P0-err-01's class) passes CI most of
  the time.
- **Reference:** MB-P0-err-01 (fix `0e956a1`).
- **Fix:** a deterministic test: a context whose `Deadline()` reports a
  near time but whose `Done()` fires only after the call returned (a small
  test type), on a `scriptedConn` that honours a future deadline with a
  timer; assert `context.DeadlineExceeded`. Teeth: the mutant above.

### MB-P1-test-52 — two failure-mode tests assert only "some error"

- **Severity:** low. **Status:** open.
- **Where:** `client_test.go:489-505` (`TestConnectionDropDuringResponse`),
  `:608-623` (`TestTruncatedResponsePoisonsConnection`).
- **Claim:** M: the drop test checks `err != nil`, then only *logs* when
  the error is neither `io.EOF` nor `io.ErrUnexpectedEOF`, and does not
  assert the poison (`requireNextCallNotConnected` is absent); the
  truncation test asserts the poison but not the error class. I: a
  regression that leaves a dropped connection installed, or reports a
  device drop as `context.Canceled`/`ErrNotConnected`, passes both.
- **Fix:** drop test: `requireNextCallNotConnected`, and assert the error
  is none of `context.Canceled`, `context.DeadlineExceeded`,
  `ErrNotConnected`; truncation test: `errors.Is(err,
  io.ErrUnexpectedEOF)` (the mock closes after the short frame).

### MB-P1-test-53 — the largest legal response is pinned nowhere

- **Severity:** low. **Status:** open.
- **Where:** `protocol/testdata/` (13 frames), `protocol/mbap_test.go:153-192`,
  `protocol/testdata/cross_check.py:57-134`.
- **Claim:** M: the golden responses carry 2 and 8 registers; no golden
  frame, unit test or seed carries a 125-register FC03 response (PDU 252
  bytes, frame 259 bytes, length field 253), the one legal frame next to
  the `MaxPDULen` bound. `cross_check.py` checks a fixed list and does not
  fail on a `.bin` it does not know (a new frame added without a
  cross-check line goes unchecked). I: an off-by-one in the length bound
  that rejects 253 would be caught only by fuzzing.
- **Fix:** golden `fc03_resp_addr00000_count125_…` (generator, cross-check,
  `TestDecodeFC03Response`, a client test through `modbustest`), and a
  cross-check that enumerates `*.bin` and fails on an unchecked one.

### MB-P1-api-50 — `Bank` answers a quantity above 125 with a test failure, not ILLEGAL DATA VALUE

- **Severity:** low. **Status:** open.
- **Where:** `modbustest/bank.go:290-295` (field comment "zero means the
  protocol limit"), `:348-355` (`MaxRead`), `:389-394` (`read`);
  `server.go:228-233`.
- **Claim:** M (reading): with `MaxRead` 0 the only quantity check is
  `count == 0`; a request for 126…65535 registers builds `FC03(values)`
  (`server.go:249-257`, byte count `byte(len*2)` truncates past 127) and a
  PDU over 253 bytes, so the server calls `tb.Errorf("modbustest: handler
  returned an unencodable … PDU")` and drops the connection. A real device
  answers exception 03 (AP §6.3: quantity 1…0x7D). The field comment
  promises the protocol limit. I: unreachable through this module's
  client (it refuses > 125 before the wire), reachable by a consumer that
  drives the mock with raw frames; the test then fails blaming the
  handler.
- **Fix:** `if count == 0 || count > 125 || (maxRead > 0 && …)` →
  ILLEGAL DATA VALUE; red test via `bank.Handle` with count 126 and
  0x7FFF.

### MB-P1-api-51 — the mock answers every unit id, broadcast included

- **Severity:** low. **Status:** open.
- **Where:** `modbustest/server.go:198-228`.
- **Claim:** M: the server never looks at `h.UnitID`; it echoes whatever
  unit the request carried (`:228`) and answers unit 0 like any other.
  A Modbus-TCP gateway answers an unknown unit with exception 0x0A/0x0B or
  not at all, and answers no broadcast (unit 0) request (TCP §4.4.1.2,
  cited by `client.go:61-65`). I: the misconfiguration decision 15 and
  MB-P0-api-20 document — a consumer left at `UnitID` 0 — passes every
  consumer test against the mock (go-mtec2mqtt `internal/modbus/reader_test.go`,
  go-keba2mqtt `internal/keba/keba_test.go` use it), so the consumer wave
  cannot add a test for it.
- **Reference:** MB-P0-api-20, decision 15.
- **Fix:** `Server.WithUnitID(id byte)`: a request for another unit gets
  exception 0x0B (gateway target failed to respond), a unit-0 request is
  executed but not answered; default unchanged (any unit), documented.

### MB-P1-doc-51 — the README example indexes `regs` after an unchecked error

- **Severity:** low. **Status:** open.
- **Where:** `README.md:43-47`.
- **Claim:** M: after `ReadHoldingRegisters` the example handles only the
  `*ExceptionError` case and then reads `regs[0]`, `regs[1]`; on any other
  error `regs` is nil and the copied snippet panics. I: the README is
  what a consumer copies.
- **Fix:** `if err != nil { if exc, ok := …; ok { … }; return err }`
  before the decode.

### MB-P1-test-54 — the serialisation test's own assertion cannot fail

- **Severity:** note. **Status:** open.
- **Where:** `client_test.go:665-705`.
- **Claim:** M: `modbustest.Server.serve` handles one connection strictly
  in order (`server.go:191-244`: read, handle, write, loop), so
  `maxInflight` is 1 whatever the client does. Mutant (lock dropped in
  `do`): the test fails, but on `ErrTIDMismatch` from the interleaved
  reads, not on `maxInflight`.
- **Fix:** count it where pipelining is visible: a `scriptedConn` that
  records a second `Write` before the first response was read, or assert
  `TID` order on the wire; keep the real-socket run as a smoke test.

### MB-P1-test-55 — the error-wrap guard reads a fixed list of directories

- **Severity:** note. **Status:** open.
- **Where:** `errwrap_test.go:264-276`.
- **Claim:** M: the guard globs `.`, `protocol`, `modbustest` only, and
  inspects only `fmt.Errorf` (an `errors.New` built inside a function, or
  a `%w` of a non-sentinel, passes). I: a new package is unguarded until
  someone edits the list.
- **Fix:** walk the module (`filepath.WalkDir`, skip `testdata` and
  dot-directories) and fail on `errors.New` outside a package-level `var`.

### MB-P1-test-56 — blocks no test reaches

- **Severity:** note. **Status:** open.
- **Where:** `client.go:180-183` (the epoch re-check under `mu` in
  `Connect`); `modbustest/server.go:164-169` (connection accepted after
  `Close`), `:238-240` (write failure).
- **Claim:** M (merged profile): never reached. `client.go:180-183` is
  the second half of the MB-P0-conc-21 fix (a `Close` between the dial's
  return and `mu`); no test forces that window (the existing tests cover
  the first check, `:166-171`). I: the two `server.go` blocks are race
  windows of a test helper.
- **Fix:** a lifecycle test with a dialer that returns the conn and then
  blocks on a channel the test releases after `Close` — e.g. a `dial`
  wrapper that calls `c.Close()` itself just before returning.

### MB-P1-test-57 — `test-cover` has no timeout (incomplete MB-P0-test-05)

- **Severity:** note. **Status:** open.
- **Where:** `Makefile:66-68`.
- **Claim:** M: `test`, `cover-check` and CI use `TEST_TIMEOUT`;
  `test-cover` still runs with Go's 10-minute default.
- **Fix:** `-timeout=$(TEST_TIMEOUT)` there too.

### MB-P1-api-52 — `Bank` checks the length before the function code

- **Severity:** note. **Status:** open.
- **Where:** `modbustest/bank.go:373-386`.
- **Claim:** M: a request of any length other than 5 bytes answers
  ILLEGAL DATA VALUE (03) before the function code is looked at, so an
  unsupported function with a longer PDU (FC16, FC23) gets 03 instead of
  ILLEGAL FUNCTION (01), which AP §6 state diagrams check first.
  `TestServerMutatorAndUnknownFunction` (`server_test.go:71-74`) tests
  FC16 with a contrived 5-byte body. I: matters only for a consumer that
  probes function support through the mock.
- **Fix:** switch on `req[0]` first; length check inside the FC03/FC06
  cases.

### MB-P1-api-53 — a broken handler takes the whole test binary down

- **Severity:** note. **Status:** open.
- **Where:** `modbustest/server.go:65-88` (`NewServer` accepts a nil
  handler), `:219` (handler call, no `recover`), `:157-163` (any `Accept`
  error ends the loop).
- **Claim:** M (reading): a nil handler or one that panics (e.g. indexes
  `req[1:5]` of a 1-byte PDU) panics in the serving goroutine, which
  aborts the test binary with a stack trace instead of failing the one
  test; a transient `Accept` error silently stops the server. I: the
  oversize-PDU case was turned into a `tb.Errorf` in phase 0 for the same
  reason.
- **Fix:** `tb.Fatal` on a nil handler in `NewServer`; `recover` around
  the handler → `tb.Errorf` and drop the connection; `tb.Logf` when the
  accept loop ends for anything but `net.ErrClosed`.

### MB-P1-doc-50 — "pymodbus-generated" survives in two places (incomplete MB-P0-doc-01)

- **Severity:** note. **Status:** open.
- **Where:** `README.md:26`; `protocol/mbap.go:12-13`.
- **Claim:** M: both still call the golden frames "pymodbus-generated";
  they are hand-packed and checked against pymodbus (`README.md:109-111`
  says so). The 0.1.0 `CHANGELOG.md` line is history and stays.
- **Fix:** "hand-packed golden frames, cross-checked against pymodbus".

### MB-P1-doc-52 — the held phase-0 row was not published, and its text is off

- **Severity:** note. **Status:** open.
- **Where:** `phase-0-register.md` (the "(held) MB-P0-sup-20" row and the
  "held back until this pull request merges" line), `phase-0-fix.md`
  (no sup-20 row); `held/phase-0-fix-held.md`.
- **Claim:** M: #6 merged, but the register still carries the
  placeholder and `held/phase-0-fix-held.md` is untracked; the plan
  ("Done": held rows published with the PR that fixes them) is not met.
  M: the held disposition says "job-scoped `contents`/`pull-requests:
  write`, workflow `permissions: {}`" and "never github-actions"; the
  merged file has both permissions at workflow level
  (`dependabot-auto-merge.yml:14-16`, no job `permissions`) and auto-merges
  `github_actions` (`:31-35`) — the register's sup-21 row (and decision 9)
  describe the file correctly. I: one job, so the effective permissions
  are the same; the record is wrong, not the gate.
- **Fix:** publish the row with the text corrected (or move the
  permissions to the job, as the text says), drop the placeholder.

### MB-P1-doc-53 — text copied from sibling repositories

- **Severity:** note. **Status:** open.
- **Where:** `AI_POLICY.md:67-69` ("fuzz-smoke and e2e jobs in CI": no
  e2e job), `:28` (issue and PR templates: none in `.github/`);
  `.gitignore:20-23` (e2e certs, mosquitto password file);
  `codeql.yml:43-45` ("the `build` CI job": no such job);
  `README.md:104` "the pre-push gate", `CLAUDE.md:61`
  "pre-commit/pre-push gate" (the only hook blocks commits on `main`;
  nothing runs `make check` before a commit or push).
- **Claim:** M by reading each against the tree.
- **Fix:** correct the sentences; "the local gate" for `make check`.

### MB-P1-sup-52 — CI concurrency and timeouts

- **Severity:** note. **Status:** open.
- **Where:** `ci.yml:26-28`, `codeql.yml:20-22`; every job.
- **Claim:** M: the scheduled run and a push on `main` share the group
  `ci-refs/heads/main` with `cancel-in-progress: true`, so a merge during
  Monday's run cancels the weekly `vuln` pass (the one meant to catch
  advisories without a push); no job sets `timeout-minutes` (default
  360). I: low impact today, the next push reruns everything.
- **Fix:** group by `${{ github.workflow }}-${{ github.event_name }}-${{ github.ref }}`
  or `cancel-in-progress: ${{ github.event_name == 'pull_request' }}`;
  `timeout-minutes: 15` per job.

### MB-P1-sup-53 — the Go version lives in three places no bot tracks

- **Severity:** note. **Status:** open.
- **Where:** `ci.yml:31`, `codeql.yml:25`, `go.mod:3`.
- **Claim:** M: three literal `1.27.4`; Dependabot (`gomod`, no
  `require`) updates none of them. I: a standard-library advisory turns
  `vuln` red (not required) and is fixed by hand in three files.
- **Fix:** `go-version-file: go.mod` in every `setup-go` step; one place
  to bump.

### MB-P1-sup-54 — two pins less precise than the rest

- **Severity:** note. **Status:** open.
- **Where:** `release-on-tag.yml:76`; `ci.yml:128-136`.
- **Claim:** M: `action-gh-release@8a0cd65… # v3` — the SHA is `v3.0.4`,
  the comment names the moving major tag; every other pin names the exact
  release. M: the `cross-check` job uses the runner's `python3` (no
  `setup-python`), so the interpreter that runs pymodbus moves with the
  runner image. I: harmless while pymodbus has no compiled parts.
- **Fix:** `# v3.0.4`; `actions/setup-python` (SHA-pinned) with a fixed
  `python-version`.

### MB-P1-sup-55 — Dependabot's reviewers key and the auto-merge push

- **Severity:** note. **Status:** open.
- **Where:** `dependabot.yml:11-12`, `:32-33`;
  `dependabot-auto-merge.yml:43`.
- **Claim:** I: GitHub has announced the retirement of `reviewers` in
  `dependabot.yml` in favour of `CODEOWNERS`, and there is no `CODEOWNERS`
  file (M), so Dependabot pull requests may arrive without a reviewer. I:
  a merge performed by `GITHUB_TOKEN` (`gh pr merge --auto`) does not
  trigger `push` workflows, so an auto-merged Actions bump gets no `ci`
  / `codeql` run on `main` until the next push or the weekly schedule
  (its PR run is required, so it was tested before the merge).
- **Fix:** `.github/CODEOWNERS` with `* @SukramJ`, drop `reviewers`;
  accept the push gap (the PR run is the gate) and say so in the workflow
  comment.

### MB-P1-sup-56 — the release does not check where the tag points

- **Severity:** note. **Status:** open.
- **Where:** `release-on-tag.yml:4-7`, `:18-25`; ruleset 28322318.
- **Claim:** M: the job publishes for any `v*` tag on any commit; it does
  not verify that the commit is on `main` or that `ci` passed on it. M:
  only the admin role may create `v*` tags (bypass "always"), so only the
  owner can trigger it. I: the remaining risk is a tag put on a branch
  commit by mistake; immutable releases then freeze it.
- **Fix:** a first step `git merge-base --is-ancestor "$GITHUB_SHA"
  origin/main` (with `fetch-depth: 0`, already set) and fail otherwise.

## Files read in full

| File | Lines |
| --- | --- |
| `modbustest/server.go` | 267 |
| `modbustest/bank.go` | 158 |
| `modbustest/server_test.go` | 81 |
| `modbustest/bank_test.go` | 106 |
| `modbustest/lifecycle_test.go` | 165 |
| `client_test.go` | 705 |
| `lifecycle_test.go` | 324 |
| `scriptedconn_test.go` | 243 |
| `fuzz_test.go` | 311 |
| `errwrap_test.go` | 72 |
| `protocol/mbap_test.go` | 369 |
| `protocol/fuzz_test.go` | 108 |
| `protocol/testdata/generate_vectors.py` | 509 |
| `protocol/testdata/cross_check.py` | 138 |
| `protocol/testdata/requirements.txt` | 6 |
| `protocol/testdata/*.bin` (13 frames, hex-dumped) | 9–25 bytes each |
| `.github/workflows/ci.yml` | 150 |
| `.github/workflows/codeql.yml` | 50 |
| `.github/workflows/dependabot-auto-merge.yml` | 47 |
| `.github/workflows/release-on-tag.yml` | 84 |
| `.github/dependabot.yml` | 41 |
| `.github/FUNDING.yml` | 15 |
| `.github/SPONSORING.md` | 4 |
| `Makefile` | 156 |
| `.githooks/pre-commit` | 36 |
| `.golangci.yaml` | 111 |
| `go.mod` | 3 |
| `.gitignore` | 41 |
| `.claude/settings.json` | 2 |
| `README.md` | 130 |
| `CHANGELOG.md` | 88 |
| `CLAUDE.md` | 88 |
| `AI_POLICY.md` | 82 |
| `SECURITY.md` | 43 |
| `LICENSE` | 21 |
| `client.go` (context, unit W's) | 477 |
| `protocol/mbap.go` (context, unit W's) | 251 |
