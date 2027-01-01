# Resilience audit profile

What a resilience audit of this module starts from. It is the input of the
owner's `resilience-audit` method, which several repositories share and which is
kept outside this one. The page describes structure, promises and decisions.
It never names an open finding.

go-modbus is a library: it has no process, no installation and no file. "State"
is what a `modbus.Client` holds in memory, "events" are what it promises the
host to survive. The hosts are go-keba2mqtt and go-mtec2mqtt. The behaviour
itself is in the [README](../../README.md), "Behaviour worth knowing", and is
not repeated here. "Not stated" means that neither the documentation nor the
code answers the question.

## What a user would lose

1. **The truth about a write.** A setpoint that the host believes to be set, or
   not set, while the device holds another value.
2. **Fresh values.** A call that never ends would leave the bridge with old ones.
3. **The connection slot of the device**, when a socket stays open unused.

Nothing is stored, so nothing is lost with a restart.

## State

| State | Where it is kept | Written when | Can it be recreated | Version mark | Code |
| --- | --- | --- | --- | --- | --- |
| The TCP connection | memory, `Client.conn` and `Client.active` | `Connect`; dropped by `Close` and by a failed transaction | yes, by `Connect` | none | `setConnLocked`, `poisonLocked` in `client.go` |
| Transaction id | memory, `Client.nextTID`, 16 bits, never 0 | with every request | yes, starts at 1 again in a new `Client` | none | `nextTransactionID` in `client.go` |

## Supported upgrades

No release writes a file, so no state has to be upgraded. What changes with a
release is the API and the class of an error; the
[changelog](../../CHANGELOG.md) marks such a change with a migration note.

| From | To | Way back | Where it is promised |
| --- | --- | --- | --- |
| Any release, v0.1.0 to v0.4.1 | a later one | the former version in the host's `go.mod` | the API is v0.x; a breaking change is made in both bridges in step (`CLAUDE.md`, "API stability") |

## Decided by the owner

Decided on 2027-01-01. Where a table on this page says "not stated" on one of these
points, the documentation does not state it yet and this decision counts.

- **Upgrade:** from every release. Versions may be skipped. A step by hand is allowed
  where the documentation names it, for example a renamed option.
- **Way back:** only with a copy made before the update. An older release must not
  silently damage newer data. Ways back that are already documented stay valid.
- **Power cut, full disk, missing peer:** what was confirmed stays, files stay
  readable, and the service goes on without a person or a restart. A library
  must make this possible for its host.

## Dependencies

| Needs | If it is gone at start | If it goes while running | Code |
| --- | --- | --- | --- |
| The device or gateway | `New` opens nothing; `Connect` ends with an error after `Config.Timeout` (5 s by default) or the context's deadline | the call on the wire ends with an error within the same limit, the connection is dropped, and every later call reports `ErrNotConnected` until the host calls `Connect` | `connect`, `do`, `failLocked` in `client.go` |
| Name resolution | part of the dial, with the same limit; the name is resolved again at every `Connect` | not applicable | `connect` in `client.go` |
| A device that closes an idle connection | not applicable | noticed by the next call, not before; `IsConnected` says yes until then | `IsConnected` in `client.go` |
| The host's observer | optional | the caller waits for it; the transaction slot is free meanwhile. A panic in it is logged | `notify` in `observer.go` |

## Promises

| Event | What the documentation promises | Where |
| --- | --- | --- |
| The device does not answer | the call ends by the tighter of `Config.Timeout` and the context's deadline | README, "Timeouts" |
| The connection breaks | it is torn down; the next call reports `ErrNotConnected`. No retry, no reconnect, no pause between requests: that is the host's | README, introduction |
| A write fails after it was sent | it may have been applied; the host repeats it or reads back | README, "A failed FC06 may have been applied" |
| A wrong or damaged answer | an error, never a value; an error in the header drops the connection, a complete frame that is refused does not | README, "Consistency checks" |
| Stop of the host: a cancelled context | the call on the wire ends at once | README, "Cancellation" |
| `Close` during a call or a dial | does not wait for the device; afterwards no call is on the wire and no socket is open | README, "Cancellation"; `Close` in `client.go` |
| `Connect` after `Close` | opens a new connection; the host stops its reconnect loop first. README | `Close` in `client.go` |
| A clock that jumps | not stated | |
| Months of running | not stated | |

## Growth

| What grows with time or use | Limit | Code |
| --- | --- | --- |
| Requests on the wire | one per client | `slot` in `client.go` |
| Calls that wait for their turn | not stated; each leaves with its own context | `acquireSlot` in `client.go` |
| Memory for one answer | one frame, at most 260 bytes | `DecodeHeader` in `protocol/mbap.go` |
| Transaction ids | wrap after 65535 and leave out 0 | `nextTransactionID` in `client.go` |

## Checks that already run

| Check | Covers | Does not cover |
| --- | --- | --- |
| `lifecycle_test.go` | cancel, deadline and `Close` during a call, a dial and the installation of the socket; a waiting call leaves with its context | real sockets: it runs on a scripted connection |
| `TestTimeoutPoisonsConnection`, `TestConnectionDropDuringResponse` in `client_test.go` | a device that is silent or hangs up: the next call reports `ErrNotConnected` | a second `Connect` to a device that came back |
| `TestDialFinishingAfterCloseIsDiscarded` | `Connect` after `Close` works | the same over a real socket |
| `TestObserverMayCallBack` | an observer that calls the client again | an observer that waits for long |
| `FuzzClientHostileDevice`, `FuzzClientInterrupted` (CI job `fuzz-smoke`) | any answer, and an interruption at any read, with a second caller waiting | |
| CI job `test` (`go test -race` on Linux and Windows) | data races in the tests above | |

No check counts the goroutines or sockets that stay behind, and none reconnects
many times in a row.

## Accepted by decision

| Limit | Where it is recorded |
| --- | --- |
| No retry, reconnect, backoff or pacing in the library | README, introduction; `CLAUDE.md`, "No policy in the transport" |
| A failed write may have been applied | README |
| A device may answer before it was asked | README, "Consistency checks" |
| A write without an answer resets the connection; if that reset is lost, a device that serves one client stays occupied until its own timeout. Owner, 2027-01-01 | README |
| A cancelled call costs the connection | `do` in `client.go` |

## Slices

The topic letters are those of the method's catalogue: D start and stop, E lost
dependencies, F long runs, G locks and callbacks, H load, I notice and repair.
A to C have no slice, since there is no stored state.

| # | Slice (event, process) | Files | Catalogue topics | Last audit |
| --- | --- | --- | --- | --- |
| 1 | The device goes, stays silent and comes back, again and again for months | `client.go`, `observer.go`, `protocol/mbap.go` | E, F, I | 2027-01-01, on 06021b2 |
| 2 | The host stops, or its callers and its observer get in each other's way | `client.go`, `observer.go` | D, G, H | 2027-01-01, on 06021b2 |
