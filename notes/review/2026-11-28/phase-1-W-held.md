# Phase 1 W — held rows (go-modbus)

Held (`held/` is in `.git/info/exclude`) until the pull request that fixes
the row merges; then the row replaces its placeholder in
`notes/review/2026-11-28/phase-1-W.md`. HEAD `12f089f` (`review/p1`),
2026-11-29. Scratchpad = `/tmp/claude-1000/-home-markus-Dokumente-GitHub/deb05221-8dcf-4271-a32d-e1a5bfa45806/scratchpad`.

## MB-P1-conc-01 — callers queued behind a slow device ignore their context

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
