# Security audit profile

What a security audit of this library starts from. It is the input of the
owner's `security-audit` method, which several repositories share and which is
kept outside this one. The page describes structure, assumptions and decisions.
It never names an open finding.
Report a vulnerability as [SECURITY.md](../../SECURITY.md) says; its trust
model is not repeated here.

go-modbus is a library. "Entry points" are the functions that take bytes from
the network, and an "attacker" is whoever can send them through a consumer
(go-mtec2mqtt, go-keba2mqtt).

## What is worth protecting

1. **The registers of the device.** A write changes an inverter or a charging
   station; it must be the one the caller asked for, and its result must be true.
2. **Truth of the values read.** Consumers control batteries and charging by them.
3. **Availability of the consumer process.**

## Attackers

| Attacker | Has | In scope |
| --- | --- | --- |
| Compromised or imitated device or gateway | every byte the client reads | yes, the reference attacker |
| Someone on the path | reads and changes the stream; Modbus/TCP has no protection | crashes, hangs and resource use; not forged values |
| The program that uses the library | host, port, unit id, register addresses | no, but a trap in the interface is a result |

## Entry points

| Entry point | Default | Protection | Code |
| --- | --- | --- | --- |
| Response header | on | exact read, protocol id, length 2..254, transaction id, unit id; any mismatch closes the connection | `do` in `client.go`, `DecodeHeader` in `protocol/mbap.go` |
| Response body | on | at most one frame, function code, byte count, count and echo against the request | `readHolding`, `writeSingle` in `client.go`, the `Decode…` functions in `protocol/mbap.go` |
| Mock device | tests only | loopback listener, needs a `testing.TB` | `modbustest/` |

## Outbound connections

| To | Trust | Code |
| --- | --- | --- |
| Device or gateway named by the caller | none; plain TCP | `Connect` in `client.go` |

## Expected from libraries

| Module | Expectation |
| --- | --- |
| Go standard library only | a connection deadline ends a blocked read or write |

## Expected by consumers

- A hostile device cannot make a call run past its deadline or the client panic.
- An answer to another request, unit or register is an error, not a value.

## Checks that already run

| Check | Covers | Does not cover |
| --- | --- | --- |
| Fuzzing in CI (`make fuzz-smoke`) | codec, client against a hostile device, cancellation at every read | |
| Golden frames, cross-check against pymodbus | the encoding | |
| gosec through golangci-lint, CodeQL, govulncheck (also weekly) | data flow, advisories | |
| Coverage gate, race detector | all packages except `script/` | |

## Accepted by decision

| Decision | Where it is recorded |
| --- | --- |
| No authentication or integrity protection; the network segment has to provide it | `SECURITY.md`, README "Security" |
| A device can answer before it was asked, since transaction ids are predictable | README, "Behaviour worth knowing" |
| A failed write may have been applied; the caller repeats or reads back | README, "Behaviour worth knowing" |
| No retry, reconnect or pacing in the library | README |

## Slices

The topic letters are those of the method's catalogue: E parsers, J concurrency,
K supply chain.

| # | Slice | Files | Topics | Last audit |
| --- | --- | --- | --- | --- |
| 1 | The whole library | `client.go`, `observer.go`, `protocol/`, `modbustest/` | E, J | 2026-12-30, `4967799` |
| 2 | Delivery | `.github/`, `.githooks/`, `Makefile`, `script/`, `protocol/testdata/*.py` | K | 2026-12-30, `4967799` |
