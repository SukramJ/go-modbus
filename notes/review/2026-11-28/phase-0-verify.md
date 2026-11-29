# Phase 0 — verification (go-modbus, held)

Held: discusses the held row MB-P0-sup-20 of `held/threat-model.md`.
Untracked (`held/` in `.git/info/exclude`). Written 2026-11-29 by the phase-0
verifier (Opus), read-only: no tracked file changed, no setting changed,
nothing committed. Probes ran in `git archive HEAD` exports under
`…/scratchpad/verify-p0/` (`mb/`, mutant copy `mbm/`); the threat model's
probes (`…/scratchpad/modbus-tm/src/probe*_tm_test.go`) were replayed there.
Spec text from the Modbus Organization PDFs (fetched 2026-11-29, extracted
with `pdftotext` to `…/scratchpad/verify-p0/spec/{ap,tcp}.txt`).

- **HEAD:** `review/p0` at `bc71cb4` (baseline `848ec48`); `client.go`,
  `protocol/`, `modbustest/` unchanged since `cd90091` (`git diff --stat`
  empty); new `fuzz_test.go`, `scriptedconn_test.go` hooks, `Makefile`
  `FUZZ_PKGS` committed in `a3d67b2`.
- **Inputs:** `phase-0-evidence.md` (01–19), `held/threat-model.md` (20–49).
- **Marks:** **M** measured (line read at HEAD, command or probe run,
  `gh api` read), **I** inferred.
- **Scope:** every medium (err-01/err-20); lows conc-20, conc-21 (probe
  replayed alongside), peer-20, api-20, test-21, wire-01/wire-20, sup-23
  (settings read); the spec section numbers; `FuzzClientHostileDevice`.

## Verdicts

| ID | Author | Verdict | Severity |
| --- | --- | --- | --- |
| MB-P0-err-01 | evidence | severity changed; survivor, absorbs err-20 | medium → **low** |
| MB-P0-err-20 | threat model | duplicate of err-01 (merged, struck) | — |
| MB-P0-conc-20 | threat model | confirmed (probe replayed) | low |
| MB-P0-conc-21 | threat model | confirmed (probe replayed) | low |
| MB-P0-peer-20 | threat model | confirmed; survivor, absorbs peer-01 | low |
| MB-P0-peer-01 | evidence | duplicate of peer-20 (merged, struck) | — |
| MB-P0-api-20 | threat model | confirmed with corrections (spec sections) | low |
| MB-P0-test-21 | threat model | confirmed with corrections (usual cleanup order does not hang) | low |
| MB-P0-wire-01 | evidence | severity changed; survivor, absorbs wire-20 | low → **note** |
| MB-P0-wire-20 | threat model | duplicate of wire-01 (merged, struck) | — |
| MB-P0-err-21 | threat model | duplicate of err-02 (merged, struck) | — |
| MB-P0-doc-21 | threat model | duplicate of doc-02 (merged, struck) | — |
| MB-P0-sup-25 | threat model | duplicate of sup-02 (merged, struck) | — |
| MB-P0-sup-23 | threat model | confirmed with corrections (immutable releases off too) | low |
| MB-P0-test-04 | evidence | confirmed: `FuzzClientHostileDevice` sound, smoke green, teeth replayed | low (closes with the phase-0 PR) |
| MB-P0-wire-50 | verifier (new) | new | note |
| MB-P0-test-50 | verifier (new) | new | note |

Duplicates and survivors:

- **err-01 survives err-20.** err-01 is lower and also covers `Close`;
  err-20 adds the context-deadline case and the consumer call sites, folded in
  (with the corrections below).
- **peer-20 survives peer-01** (exception to "lower wins"): peer-20 is the
  more complete row — it adds the unsolicited pre-answer probe, the
  `README.md:59-61` contradiction and the FC06 consequence; peer-01 is a note
  that defers to the threat model.
- **wire-01 survives wire-20**: same line, same claim; wire-01 has the probe
  and the fuzz-assertion fix; wire-20's "cross-check pymodbus on a 3-byte
  exception PDU" is folded into the fix.
- **err-02 survives err-21**: err-02 lists four sites, err-21 one of them
  (`mbap.go:139-141`).
- **doc-02 survives doc-21**: same comment (`client.go:73-79`); doc-21 adds
  `:144-146` (folded).
- **sup-02 survives sup-25**: sup-02 covers `govulncheck` and the coverage
  floor, sup-25 only `govulncheck`.

## MB-P0-err-01 — medium → low — severity changed (survivor of err-20)

- M (replay, `TestProbeCancelErrorType`): cancel mid-flight →
  `modbus: read header: read tcp …: i/o timeout`,
  `errors.Is(err, context.Canceled)` false, `errors.Is(err,
  os.ErrDeadlineExceeded)` true; a 50 ms context deadline →
  `errors.Is(err, context.DeadlineExceeded)` false.
- M (new probe, `Close` 50 ms into a call parked on a 2 s device): returns
  after 51 ms with `i/o timeout`; `errors.Is` `ErrNotConnected` false,
  `net.ErrClosed` false, `os.ErrDeadlineExceeded` true.
- M (code): `client.go:222-224` wraps `ctx.Err()` only before the wire;
  `:251-279` wrap the raw I/O error; the hook `:298-307` forces
  `SetDeadline(time.Now())`; `Close` `:124-127` does the same. The test
  `client_test.go:279-283` asserts only `err != nil`.
- **Consumer call sites (corrections, M by reading the sibling checkouts,
  go-keba2mqtt `c727b3d`, go-mtec2mqtt `b98904c`):**
  - go-keba2mqtt `internal/coordinator/poll.go:96` skips `context.Canceled`
    — but the error never arrives raw: `internal/keba/device.go:208-211`
    replaces any read error with `ctx.Err()` when the context is done. **The
    poll path is not affected.**
  - go-keba2mqtt `internal/coordinator/write.go:191-198` (`isTransient`, line
    `:196` cited correctly): the `i/o timeout` counts as transient; the retry
    loop `runRetrying` (`write.go:172-188`) then logs one `write_retry` warn
    and returns `ctx.Err()` at its `select` (`:183-185`). Effect: **one
    misleading warn line per in-flight write at shutdown**, no retry.
  - go-mtec2mqtt `internal/coordinator/coordinator.go:1175-1184`
    (`isTransientWriteErr`; the cited `:1181` is its `context.Canceled` case)
    and `dispatchWriteRetrying` `:1145-1166`: same shape, same single warn,
    then `ctx.Err()` at `:1161-1162`.
  - The threat model's "a ctx-deadline expiry counts as transient and is
    retried" does not occur today: neither consumer passes a context with a
    deadline to a Modbus call (`grep WithTimeout|WithDeadline` finds only
    the 2 s stop contexts, `keba coordinator.go:283`, `mtec coordinator.go:483`).
- Why low: both consumers already re-check `ctx.Err()`, so the measured
  harm is a log line; the defect is the library's error contract
  (`CLAUDE.md` "Errors") and a trap for a future caller. The fix is unchanged
  (wrap `ctx.Err()` with `%w` after the hook fired; `Close` → wrap
  `ErrNotConnected` or `net.ErrClosed`; red tests for all three, and
  `Config.Timeout` alone stays `os.ErrDeadlineExceeded`); API-visible →
  `CHANGELOG.md` line.

## MB-P0-conc-20 — low — confirmed

- M (replay, `TestProbeCloseRaceWindow`): `Close took 1.501s (Timeout 1.5s)`.
  The gate conn parks `do`'s first future `SetDeadline` (`client.go:233`)
  after `Close` has forced its past deadline (`:126`) and blocked on `mu`
  (`:128`); released, `do` overwrites it. Probe read: sound.
- I: window small on a real socket, bounded by `Timeout`. Low stands.

## MB-P0-conc-21 — low — confirmed

- M (replay, `TestProbeCloseDuringDial`): `Close during dial took 1.4s`;
  `Connect` holds `mu` over `DialContext` (`client.go:101-108`).

## MB-P0-peer-20 — low — confirmed (survivor of peer-01)

- M (replay): `TestProbeTrailingFrameForgesNext` → `first=[1] second=[bad0],
  <nil> (device never answered #2)`; `TestProbeUnsolicitedPreAnswer` →
  `[1337] err=<nil>`.
- M: `README.md:59-61`: "framing errors poison the connection so the stream
  can never desynchronise silently" — contradicted by the probes. TIDs are a
  counter from 1 (`client.go:71`, `:342-349`).
- M (spec): TCP Implementation Guide §4.4.1.3 "Process MODBUS Confirmation":
  "If the Transaction Identifier doesn't refer to any MODBUS pending
  transaction, the response must be discarded." The client has one pending
  transaction at a time, so a pre-sent frame with the next TID is
  indistinguishable on the wire (I).
- Fix and owner question unchanged (README correction recommended; the
  pre-write unread-bytes probe as option).

## MB-P0-api-20 — low — confirmed with corrections

- M: `Config.UnitID byte` (`client.go:47-49`), sent as is
  (`client.go:227`); go-mtec2mqtt `internal/config/config.go:44`
  `ModbusSlave byte`, no default in code (the template and README set 247,
  `config-template.yaml:4`); go-keba2mqtt defaults to 255 and `keba-util`
  accepts `--unit 0` (`cmd/keba-util/main.go:165-170`).
- Correction (spec): the threat model cited "TCP §4.4.2" for unit 0/0xFF;
  the text is in **§4.4.1.2** (client, "Build a MODBUS Request"): "Address 0
  is used as broadcast address", "0xFF is recommended for the Unit Identifier
  as non-significant value", "Remark: The value 0 is also accepted to
  communicate directly to a MODBUS/TCP device". "Modbus over Serial Line
  §2.2" was not fetched: **unverified**, and not needed (§4.4.1.2 says it).
- I: the gateway broadcast effect stays inferred.

## MB-P0-test-21 — low — confirmed with corrections

- M (replay, `TestProbeServerCloseHangs`): `Server.Close` still blocked after
  1 s with an idle client connection, returned after 2.001 s when the client
  closed. `modbustest/server.go:128-138` closes the listener, then `wg.Wait()`.
- Correction (I from `server.go:77`, `tb.Cleanup(s.Close)`): cleanups run
  LIFO, so the usual order — server first, then a client with its own
  `t.Cleanup(c.Close)` — closes the client first and does not hang. It hangs
  only when the consumer's test never closes its client. Low stands.

## MB-P0-wire-01 — low → note — severity changed (survivor of wire-20)

- M (replay, `TestProbeExceptions`): `83 02 DE AD BE EF` → `*ExceptionError`
  "illegal data address", connection kept. `protocol/mbap.go:224-228` checks
  only `len(pdu) < 2`.
- M (spec): AP §7 "MODBUS Exception Responses" (p. 47) defines the two fields
  (function code with MSB set, exception code); the per-function tables fix
  the size, e.g. §6.3: "Error: Error code 1 Byte 0x83; Exception code 1 Byte".
  Section number AP §7 confirmed.
- Why note: the frame is fully consumed (no desync), the caller gets the
  device's exception code, and no consumer branches on the difference; this is
  a spec-strictness item. Fix unchanged (`len(pdu) == 2`, fuzz assertion, and
  wire-20's pymodbus cross-check of a 3-byte exception PDU before the golden
  decision).

## MB-P0-sup-23 — low — confirmed with corrections

- M (`gh api`): rulesets `[]`; `release-on-tag.yml:3-6` fires on `'**'`.
- Correction: immutable releases are **off** here too
  (`immutable-releases` → `enabled: false`; v0.2.0, v0.1.0 `immutable:
  false`); the threat model's settings call should add
  `gh api -X PUT repos/SukramJ/go-modbus/immutable-releases`, as
  go-ha-catalog's sup-27 does.
- M (for sup-24, not sampled otherwise): required checks here have
  `app_id: null`, go-ha-catalog's are pinned to 15368 — the family is not
  uniform.

## MB-P0-test-04 — `FuzzClientHostileDevice` — confirmed sound

- M: `make fuzz-smoke` in the export: exit 0 in 56 s, five targets, the new
  one `ok` (10 s). `Makefile:8-9` sets `SHELL := bash`, `.SHELLFLAGS := -euo
  pipefail -c`, so a failing target inside the `for` loops stops the recipe
  (checked: a red first target ended `make` with exit 2 before the next ran);
  CI runs `make fuzz-smoke` (`ci.yml:92-93`).
- M (teeth, replayed): mutant without `c.poisonLocked()` at the unit-id check
  (`client.go:270-271`) → `fuzz_test.go:147: connection not poisoned after
  framing failure: … unit-id mismatch` after 0.11 s.
- M (reading `fuzz_test.go:202-293`): poisoning is asserted both ways — on a
  modelled framing failure `IsConnected()` must be false **and** the scripted
  conn closed (`:255-260`); after a fully read frame the client must stay
  connected (`:263-265`); a poisoned client must answer `ErrNotConnected`
  without writing (`:154-158`). The header model is written byte by byte
  (`:221-239`), independent of `DecodeHeader`; bytes read are checked against
  the model and `MaxFrameLen` (`:241-246`).
- Limits (see test-50): the protocol-id and length rejections carry no
  sentinel to assert (err-02), and cancellation is covered only for an
  already-cancelled context.

## MB-P0-wire-50 — note — new: unit-id strictness vs. the TCP guide

- M (spec): TCP §3.1.3: the unit id "must be returned with the same value in
  the response by the server"; TCP §4.4.1.3: for a server directly on TCP/IP
  "the Unit Identifier carried in the MBAP header is not significant (value
  0xFF) and must be discarded."
- M (code): `client.go:270-273` poisons on any unit-id mismatch.
- I: a directly connected device that does not echo the unit id (allowed by
  §4.4.1.3) is unusable with this client; behind a gateway the check is right.
  No consumer device is known to do this. Fix: document the choice in
  `Config.UnitID` (or an opt-out); no code change proposed.

## MB-P0-test-50 — note — new: the hostile-device target cannot reach mid-flight cancellation

- M: `scriptedConn` never blocks (`fuzz_test.go:32-34`), and the only
  cancellation flag is `fuzzCancelled`, a context cancelled before the call
  (`:126-145`). The deadline hook (`client.go:298-307`) and `Close` during a
  call are therefore outside the target.
- I: err-01's fix needs its own deterministic red tests (as the evidence
  proposes); the fuzz target is not the guard for that class.

## Spec section numbers (threat model, cited from memory)

| Cited | Verdict | Source (M) |
| --- | --- | --- |
| AP §7, exception PDU = fc\|0x80 + one code | **confirmed** (§7 "MODBUS Exception Responses"; size from the §6.x error tables) | ap.txt 2944 ff., §6.3 error table |
| AP §7 codes 01–06, 08, 0A, 0B | confirmed (table follows §7) | ap.txt 3000 ff. |
| AP §4.1, PDU ≤ 253 | confirmed (§4.1, "= 253 bytes"; "TCP MODBUS ADU = 253 + MBAP (7) = 260") | ap.txt 250-258 |
| AP §6.3, byte count 2×N, N 1..125, start+quantity → 02 | confirmed (§6.3 tables and Figure 13 state diagram) | ap.txt 842-932 |
| TCP §3.1.3, length counts unit id + PDU | **confirmed** ("a byte count of the following fields, including the Unit Identifier and data fields") | tcp.txt 247-288 |
| TCP §3.1.3, ADU ≤ 260 | **corrected**: the 260 comes from AP §4.1, not TCP §3.1.3 | ap.txt 258 |
| TCP §4.4, unknown TID discarded | **corrected** to §4.4.1.3 "Process MODBUS Confirmation" (§4.4 is the whole application layer; §4.4.1.1 is client design) | tcp.txt 1371-1377 |
| TCP §4.4.2, unit 0 / 0xFF | **corrected** to §4.4.1.2 (client); §4.4.2 is the server | tcp.txt 1335-1362 |
| Serial Line §2.2, 0 = broadcast | **unverified** (not fetched); the same fact is in TCP §4.4.1.2 | — |
| TCP §1–§3 no authentication; Modbus/TCP Security on port 802 | **unverified** (not read) | — |

## Not sampled

sup-20 (held), sup-21, sup-22, sup-24, sup-26, sup-27, api-21, api-22,
test-20, doc-20, doc-22, and the evidence lows/notes other than err-01,
wire-01, peer-01, test-04: not re-verified; verified by their fixes' red
tests per the plan.

## Public or held

Must stay **held** until its fix merges: **MB-P0-sup-20** only (auto-merge
gate on `github.actor`; same line as go-ha-catalog's CR-P0-sup-26, one family
sweep).

May be **public** now: every other row of the threat model and of this file,
and the whole `phase-0-evidence.md`. This file itself can be published with
the sup-20 paragraph removed (it names sup-20 only in the hold list and the
"Not sampled" line).
