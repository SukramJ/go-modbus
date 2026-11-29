# Phase 2 run 1 — verification (go-modbus)

Single verifier (Opus), 2026-11-29, read-only; HEAD `55517cb` (review/p2).
Inputs: `notes/review/2026-11-28/phase-2-run1.md`, the code at HEAD, the red
tests of `…/scratchpad/red-p2/`. Red tests rerun in a fresh `git archive
55517cb` copy:
`/tmp/claude-1000/-home-markus-Dokumente-GitHub/deb05221-8dcf-4271-a32d-e1a5bfa45806/scratchpad/verify-p2-modbus/`,
`GOMAXPROCS=2 go test -p 2`. No `make check`. Marks: **M** measured, **I**
inferred, **U** unverified. No held content, so this file holds nothing
secret; it sits in `held/` only as the brief asks.

## Runs

| Run | Result |
| --- | --- |
| `TestP2CloseVsInstall` ×1, then `-count=6` | 0, then 2, 1, 1, 4, 2, 0 per 100 000 → 10 / 700 000 end connected after `Close` returned (run reported 6 / 100 000) |
| `TestP2WithUnitIDZeroNeverAnswers` | red: `read header: … i/o timeout` |
| `TestP2SetUint32Wraps` | red: register 0 = 0x2 |

## Rows

| ID | sev → verified | verdict | evidence | fix comment |
| --- | --- | --- | --- | --- |
| MB-P2-conc-01 | low → low | confirmed | M reproduced (above); M reading `client.go:187-198` (epoch check, then `setConnLocked`), `:246-261` (cancel → `Swap(nil)` → `lockSlot`), `liveLocked` `:308-316` keeps `c.conn` because `active == c.conn`. I: a leaked open socket after a shutdown `Close`, no on-wire call; a later `Connect` reuses it, so no second socket | right and minimal: after `setConnLocked`, `if epoch.Err() != nil { c.poisonLocked(); return …ErrNotConnected }`. Ordering argument holds (cancel ≺ Swap in `Close`; Store ≺ Err check in `Connect`; both via mutex/atomics, so one side always sees the other). A double `Close` of the conn (Swap took it, poison closes again) is harmless. Correct the comment `:187-189` |
| MB-P2-api-01 | low → low | confirmed | M red test; M `server.go:270-275` broadcast case precedes the unit match, doc `:133-138` silent on `WithUnitID(0)` | either variant fine; `tb.Fatalf` on 0 is the smaller and matches decision 15 |
| MB-P2-doc-01 | low → low | confirmed | M `phase-1-register.md:10` `MB-P1-conc-01 \| → 37e9b91`; `phase-1-verify.md:1-4` and `phase-1-premerge.md:1-3` say "held … Untracked" while `git ls-files` lists them and the held files | as proposed; the grep guard is the right one |
| MB-P2-api-02 (note) | note → note | confirmed | M red test; `bank.go:59` `address+1` wraps | as proposed |
| MB-P2-test-01 (note) | note → note | confirmed | M `fuzz_interrupt_test.go:59-60` states "without writing a frame"; no write counter in the file | as proposed |
| MB-P2-sup-01 (note) | note → note | confirmed | M `codeql.yml:40` `languages: go` only | as proposed |
| MB-P2-doc-03 (note) | note → note | confirmed | M `ci.yml:146` `python-version: "3.14"`, comment `:141-143` minor only | as proposed |

## Missed in the phase-1 delta (IDs 100+: err-150)

Re-read `Connect` `:153-199`, `Close`, `acquireSlot`, `do` `:374-410`.
`Connect` does not re-check `ctx.Err()` after `acquireSlot` (the helper's
doc says the caller does); harmless — the dial already succeeded, installing
is not a wire call. Nothing new of severity low or above.

No confirmed high or medium.

converged: yes
