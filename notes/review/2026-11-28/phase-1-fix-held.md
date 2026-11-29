# Phase 1 — fix dispositions, held rows (go-modbus)

Held (`held/` is in `.git/info/exclude`) until the phase-1 pull request
merges; then this row replaces the placeholder in
`notes/review/2026-11-28/phase-1-fix.md`. Branch `review/p1`, 2026-11-29.

| ID | Disposition | Test or guard |
| --- | --- | --- |
| MB-P1-conc-01 (medium) | fixed `37e9b91` ("fix(client): a queued call honours its own context"), the verifier's fix: `Client.mu` replaced by `slot`, a one-place semaphore (`chan struct{}`, cap 1). `do` takes it with `acquireSlot(ctx)` — a non-blocking attempt first (an uncontended call behaves exactly as before, including `ErrNotConnected` before a context error), then a `select` with `ctx.Done()`; the `ctx.Err()` check after taking the slot stays (a free slot and a done ctx can race). `Connect`'s "already connected" check reads `c.active.Load()`; its install step takes the slot with `acquireSlot(ctx)` and closes the dialled socket if the context ends first. `Close` takes the slot unconditionally after closing the socket (it still waits for the interrupted transaction to unwind). Channel waiters are FIFO, so fairness is no worse than `sync.Mutex`. The `Client` and `do` comments are corrected. No API change; `CHANGELOG.md` line and README sentence written neutrally | Red: `TestQueuedCallHonoursItsContext` and `TestConnectDoesNotWaitForTransaction` (`lifecycle_test.go`, W's two red tests adapted) failed at `12f089f` after 8.0 s each (queued call: `modbus: context deadline exceeded` after the transaction ahead; `Connect` returned nil after 8.0 s), green after the fix (0.10 s / 0.00 s). The first also asserts that a cancelled queued call reports `context.Canceled` and leaves the connection up. Standing guard: `FuzzClientInterrupted` (`96b5580`, in `make fuzz-smoke`) runs a second caller with a 1 ms deadline while the first holds the slot; mutant (`acquireSlot` = unconditional `lockSlot`) fails it ("queued caller ignored its deadline"). `TestConnectContextEndsWhileWaitingForSlot` covers the install-step give-up |

Consumers: no change needed; neither passes a deadline context today
(phase-0 verify), so the fix is latent for them until they do.
