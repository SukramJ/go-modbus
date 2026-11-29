# Phase 1 — verification (go-modbus, held)

Held: covers the held row MB-P1-conc-01 (`held/phase-1-W-held.md`).
Untracked (`held/` in `.git/info/exclude`). Written 2026-11-29 by the single
phase-1 verifier (Opus), read-only: no tracked file changed, no setting
changed, nothing committed.

- **HEAD:** `review/p1` at `12f089f`.
- **Replays:** a fresh `git archive HEAD` copy in
  `/tmp/claude-1000/-home-markus-Dokumente-GitHub/deb05221-8dcf-4271-a32d-e1a5bfa45806/scratchpad/verify-W/`
  (diffed against `modbus-W/`: identical except W's five `w_*_test.go`, copied
  in); my own probe `v_dial_test.go` there. Every run `GOMAXPROCS=2 go test -p 2
  -count=1`, go1.27.4 linux/amd64.
- **Inputs:** `phase-1-W.md`, `held/phase-1-W-held.md`, `phase-1-T.md`;
  context `README.md`, `decisions.md`, `phase-0-register.md`,
  `held/phase-0-verify.md`.
- **Marks:** **M** measured, **I** inferred, **U** spec/library behaviour from
  knowledge, not re-read today (the phase-0 spec extracts are no longer in the
  scratchpad).
- **Scope:** W: conc-01 (medium), all three lows (err-01, err-02, test-01),
  notes test-02, test-03, wire-01 (6 of 9). T: test-50 (medium, fix and guard
  only — the defect was confirmed by the coordinator), sup-50, test-57,
  doc-51 (3 of 22) plus the T/W overlap rows test-52, test-53, test-54.

## Red tests replayed

| Test | Result here |
| --- | --- |
| `TestW_QueuedCallerHonoursItsDeadline` | **FAIL** (red): 8.007 s, `modbus: context deadline exceeded` |
| `TestW_ConnectHonoursContextBehindTransaction` | **FAIL** (red): 8.006 s, `err=nil` |
| `TestW_PastDeadlineDoesNotPoison` | **FAIL** (red): `modbus: write: context deadline exceeded: i/o timeout`, connection poisoned |
| `TestW_ConnectTimeoutAloneIsNoContextError` | **flaky**: PASS in run 1, FAIL in run 2 |
| `v_dial_test.go` (mine, 40 dials each to 10.255.255.1, 30 ms) | `Config.Timeout` only: 39× `context.DeadlineExceeded`, 1× `os.ErrDeadlineExceeded`; caller context 30 ms: 40× ctx class. An earlier 5-sample run had 1 of 5 caller-deadline dials as `os.ErrDeadlineExceeded`, **not** the context class |

## Unit W — verdicts

| ID | Unit sev → verified | Verdict | Evidence | Fix comment |
| --- | --- | --- | --- | --- |
| MB-P1-conc-01 (held) | medium → **medium** | confirmed | **M** `client.go:319` `c.mu.Lock()` (not context-aware) before the `ctx.Err()` check `:328`; `:150-152` `Connect` takes `mu` for the "already connected" check; comment `:93-95` claims neither Connect nor Close waits for the device; red tests replayed (8.0 s against a 100 ms context). **I** who: the device/gateway (untrusted, decision 6) answering each request just inside `Timeout` (operators may raise it to minutes, `:74-76`); effect: every other caller's context is ignored for `Timeout` × callers ahead — a write from a web UI or a health probe misses its own deadline, and `Connect(ctx)` on a connected client blocks with `nil`. Consumers pass no deadline contexts today (phase 0), so harm is latent; kept at medium because it breaks the library's documented contract (`effectiveDeadline` min(ctx, Timeout), `:447-456`) from the peer side, not just an error class (cf. err-01 of phase 0, downgraded for class-only). | Right and minimal: a 1-slot `chan struct{}` acquired with `select` on `ctx.Done()`; `Close` acquires it unconditionally (it keeps "waits for the interrupted transaction to unwind", `:208-213`); `Connect`'s pre-check reads `c.active.Load()`. Keep the `ctx.Err()` check after acquiring (a ready slot and a done ctx can race in `select`). Channel send waiters are FIFO, so fairness does not get worse than `sync.Mutex`. Correct `:93-95`. |
| MB-P1-err-01 | low → **low** | confirmed | **M** `:328` checks `ctx.Err()` only; `:340-343` `effectiveDeadline` may return a past time; `:358-359` write fails → `failLocked` poisons; red test replayed. **I** the window is the context timer's latency; cost one needless reconnect, no wrong data. | Right: `if ctxBound && !deadline.After(time.Now())` → `fmt.Errorf("modbus: %w", context.DeadlineExceeded)` without poison, before `SetDeadline`. The same `expiredButNotDone` test type serves T's test-51 (one helper). |
| MB-P1-err-02 | low → **low** | confirmed **with correction**: the class is racy in both directions, and the red test is flaky | **M** `:129` `net.Dialer{Timeout: cfg.Timeout}`, `:165`, `:172-173` wraps the dial error as is; probe above: a `Timeout`-only dial matches `context.DeadlineExceeded` ~97 %, `os.ErrDeadlineExceeded` the rest; a caller-deadline dial was once reported as `os.ErrDeadlineExceeded` (not the context class). **U** cause: net's connect either hits the fd's poll deadline (`os.ErrDeadlineExceeded`) or the `ctx.Done` branch (its `timeoutError` `Is` `context.DeadlineExceeded`). Decision 15 is violated both ways, intermittently. | The proposed `WithTimeoutCause` alone does not fix it: the wrapped net error still `Is` `context.DeadlineExceeded`. Minimal: keep the dialer; on a dial error that is a timeout (`errors.Is(err, os.ErrDeadlineExceeded) \|\| errors.Is(err, context.DeadlineExceeded)`), classify by who owned the deadline — compute `deadline, ctxBound := c.effectiveDeadline(ctx)` before the dial; `ctx.Err() != nil` or `ctxBound` → wrap `context.DeadlineExceeded`; else wrap `os.ErrDeadlineExceeded` and include the net error with `%v` (not `%w`). Red test: replace `c.dial` with a fake returning each of the two error shapes (deterministic, no network); keep the blackhole probe as a smoke test only. |
| MB-P1-test-01 | low → **low** | confirmed; **survivor**, absorbs T's MB-P1-test-53 | **M** 13 `.bin` sizes: largest response 25 B (8 registers); a 125-register **request** exists (`fc03_req__addr00000_count125…`), no 125-register response, no length-254 frame, exceptions 01–04 only. | Right; fold in T's "cross-check enumerates `*.bin` and fails on an unchecked frame". Blocked by test-50 (the generator must run first). |
| MB-P1-test-02 | note → **note** | confirmed; **survivor**, absorbs T's MB-P1-test-54 | **M** `modbustest/server.go:191-244` one connection served strictly in sequence; `client_test.go:665-704` `maxInflight` can only be 1. T's mutant (lock dropped) fails on `ErrTIDMismatch`, never on `maxInflight` — fold that evidence in. | Right. |
| MB-P1-test-03 | note → **low** | confirmed; **survivor**, absorbs T's MB-P1-test-52 (T rated low) | **M** `client_test.go:489-505` (drop: only logs a non-EOF error, no `requireNextCallNotConnected`), `:608-623` (truncation: poison asserted, class not). **I** a regression leaving a dropped connection installed passes → low, as T argued. | Merge both fixes: drop test asserts poison and that the error is none of `context.Canceled`, `context.DeadlineExceeded`, `ErrNotConnected`; truncation test `errors.Is(err, io.ErrUnexpectedEOF)`. |
| MB-P1-wire-01 | note → **note** | confirmed (U) | **M** `protocol/mbap.go:37-48`, `:96-106` "slave device failure/busy". **U** AP v1.1b3 §7 names 04/06 "SERVER DEVICE FAILURE"/"SERVER DEVICE BUSY" (the 2012 rewording); PDF not re-read today. | Minimal: change the two strings in `exceptionName`; rename the identifiers only if bundled with another break (api-01) in the same release, with a `CHANGELOG.md` line. |

W's remaining notes (test-04, test-05, api-01) not sampled. T's
`GOMAXPROCS=1 -count=50` run of the timing tests saw no flake, which lowers
test-04's urgency but not its point (vacuous-if-slow assertions).

**W, new:** none. Checked and clean beyond W's list: `Close` with callers
queued (they get `mu` after the socket is closed and return `ErrNotConnected`
at `:321-323`); the hook disarm order (`:355-356`); `nextTransactionID` wrap.

## Unit T — verdicts (batch 2)

| ID | Unit sev → verified | Verdict | Evidence | Fix comment |
| --- | --- | --- | --- | --- |
| MB-P1-test-50 | medium → **medium** | confirmed (defect by the coordinator: 509 lines, `SyntaxError` line 35; baseline 131 lines); fix and guard checked | **M** `git show 848ec48:…/generate_vectors.py`: stdlib only (`struct`, `pathlib`), writes in place to `OUT = Path(__file__).parent`, no `--out`; `git log`: only `088ab7b` and `12f089f` touch it, so restoring `848ec48`'s body is exact. **M** `Makefile:146-150` `cross-check` runs only `cross_check.py`; `ci.yml` job `cross-check` runs `make cross-check`. Medium holds: the documented regeneration path of the only external wire anchor is broken, and the phase-0 register records a regeneration (wire-01) that could not have run. | Restore + docstring once: right. Guard: right target, simpler shape — the generator needs no venv and no `--out`: in `make cross-check` (so CI inherits it) run `$(PYTHON) -I protocol/testdata/generate_vectors.py >/dev/null` then `git diff --exit-code -- protocol/testdata` and `test -z "$$(git status --porcelain -- protocol/testdata)"` (drift, syntax error and a stray new frame all fail). A temp-dir `cmp` needs an `--out` flag first; only worth it if the in-place write is unwanted locally. |
| MB-P1-sup-50 | low → **low** | confirmed (sample) | **M** `Makefile:8-9` `SHELL bash`, `.SHELLFLAGS -euo pipefail`; `:109-115` the target list is a command substitution in a `for` word list, whose status `-e` ignores; T's measured exit 0 with a compile error. A failing fuzz run itself does stop the loop (`-e`). | Right; also print the per-package count so an empty list is visible in the log. |
| MB-P1-test-57 | note → **note** | confirmed (sample) | **M** `Makefile:66-68` `test-cover` without `-timeout`. | Right. |
| MB-P1-doc-51 | low → **low** | confirmed (sample) | **M** `README.md:43-47` reads `regs[0]` after handling only the `*ExceptionError` case. | Right. |
| MB-P1-test-52 | low | **duplicate** of W's MB-P1-test-03 (struck; survivor raised to low) | same lines `client_test.go:489-505`, `:608-623` | — |
| MB-P1-test-53 | low | **duplicate** of W's MB-P1-test-01 (struck; its cross-check enumeration folded in) | same gap (no 125-register response) | — |
| MB-P1-test-54 | note | **duplicate** of W's MB-P1-test-02 (struck; the mutant evidence folded in) | same test `client_test.go:665-705` | — |

Related, not duplicates: T's test-51 (the `ctxBound` branch reached by
chance) and W's err-01 (past deadline poisons) share one test helper
(`expiredButNotDone`); T's sup-55 and the catalog's CR-P1-sup-25 are the same
`dependabot.yml` `reviewers` line (one family sweep).
