# Phase 1 — pre-merge read of the fix wave (go-modbus)

Discusses MB-P1-conc-01, held in `held/` while open and published after
its fix merged (#8). 2026-11-29, phase-1 verifier (Opus), read-only: nothing changed or
committed. Runs in a `git archive HEAD` copy
`/tmp/claude-1000/-home-markus-Dokumente-GitHub/deb05221-8dcf-4271-a32d-e1a5bfa45806/scratchpad/verify-pm-mb/`,
`GOMAXPROCS=2 go test -p 2`.

- **HEAD:** `review/p1` at `dfc0869` (12f089f..HEAD: 20 commits, incl.
  `cd57cc4` sup-51/sup-54 and `dfc0869` their dispositions).
- **Worktree not clean:** `notes/review/2026-11-28/decisions.md` modified,
  `phase-1-T.md` and `phase-1-W.md` untracked — the unit reports and the
  decisions change are not on the branch yet (the catalog committed its S/G
  reports). Commit them before the PR (W's with the `(held)` placeholder).

## Runs

| Run | Result |
| --- | --- |
| `go test -race -count=3 -timeout 600s ./...` | 3 packages ok (root 60.6 s) |
| W's red tests at HEAD (`w_red*_test.go` copied in) | all four PASS (queued caller and Connect return within the bound; past deadline does not poison; dial class) |
| dial probe, 40 + 40 dials to 10.255.255.1 | `Config.Timeout` only: 40× `os.ErrDeadlineExceeded`, 0× context; caller's 30 ms context: 40× `context.DeadlineExceeded`, 0× os (was 39/1 and racy at 12f089f) |
| `python3 -I protocol/testdata/generate_vectors.py` in the copy, `diff -rq` against the tree | no difference (generator restored, 21 frames) |

## Medium or above

None. MB-P1-conc-01 is fixed as designed.

## MB-P1-conc-01 (held) — fix read (`37e9b91`, `client.go`)

- **Mutual exclusion and memory order:** `slot chan struct{}` cap 1; send =
  lock, receive = unlock. Go's memory model: the k-th receive on a channel
  of capacity 1 is synchronized before the (k+1)-th send completes, so it
  orders like `sync.Mutex`; `-race` understands it (3× green).
- **`acquireSlot`:** non-blocking try, then `select` on send vs
  `ctx.Done()`; no goroutine, no timer, nothing to leak. A free slot and a
  done context can race in the second `select`; `do` re-checks `ctx.Err()`
  after `liveLocked()` (kept). Every acquire is paired with `defer
  unlockSlot()`; the error path returns before taking it — no
  double-release.
- **`Connect`:** pre-check is `c.active.Load() != nil` (no wait); the
  install step acquires with the context and closes the dialled socket if
  the context ends first (`TestConnectContextEndsWhileWaitingForSlot`).
  The install can only wait behind a transaction finishing on a retired or
  poisoned socket, or another install, or `Close` — all short.
- **`Close`:** closes the socket first, then `lockSlot()` unconditionally;
  queued callers ahead of it (FIFO) take the slot, find `liveLocked() ==
  nil` and return `ErrNotConnected` at once, so Close waits only for that.
  No path takes the slot twice in one goroutine; no deadlock found.
- **Guard:** `FuzzClientInterrupted` (in `make fuzz-smoke`) with the
  mutant check described in `held/phase-1-fix-held.md`; deterministic
  lifecycle tests. Right.

## Other rows read

| Row | Verdict |
| --- | --- |
| MB-P1-err-01 | closed: `do` returns `context.DeadlineExceeded` without poisoning when `ctxBound && !deadline.After(now)` (it runs after `nextTransactionID`, so one TID is skipped — harmless) |
| MB-P1-err-02 | closed: `dialError` classes a timeout by `ctxBound` computed before the dial (same min the dialer takes), wraps the net error with `%v`; deterministic tests replace `c.dial` (`TestConnectTimeoutClassedByDeadlineOwner`); measured above |
| MB-P1-test-50 | closed: generator restored; `make cross-check` runs it in place and fails on drift, syntax error or an uncommitted frame (the verifier's guard) |
| MB-P1-test-01 (+ T test-53) | closed: 8 new frames (125-register response, exceptions 05/06/08/0A/0B, FC06 at 0xFFFF) |
| MB-P1-sup-56 | closed: `release-on-tag.yml` requires `merge-base --is-ancestor "$GITHUB_SHA" origin/main` (checkout has `fetch-depth: 0`, so `origin/main` exists) |

## New

| ID | sev | Finding | Fix |
| --- | --- | --- | --- |
| MB-P1-err-150 | note | A `Connect` whose context ends while it waits for the slot reports `modbus: dial <addr>: modbus: context deadline exceeded` — `acquireSlot` already prefixes `modbus:` (`client.go` `acquireSlot`, wrapped again in `Connect`). | Wrap without the second prefix (`fmt.Errorf("modbus: dial %s: %w", addr, ctx.Err())` in `Connect`, or let `acquireSlot` return the bare context error). |

No held wording in tracked files or commit messages: `CHANGELOG.md` and
`README.md` describe the behaviour ("a call waiting for its turn gives up as
soon as its own context ends"), the commit subject is "a queued call honours
its own context"; neither names a peer that could exploit it.
