# Changelog

All notable changes to this project are documented in this file. The
format follows [Keep a Changelog](https://keepachangelog.com/en/1.1.0/).

## [Unreleased]

## [0.4.2] - 2027-01-01

### Changed

- A write (FC06) without an answer resets the connection instead of closing it
  in order. The system went on sending the old write, which could reach the
  device after a newer one.
- A panic in `Config.Observer` is logged and no longer ends the process.
- The `disconnected` event carries the time of the loss, not of the report, and
  the loss of a connection is logged.

### Fixed

- `Close` no longer waits for a transaction on a connection opened meanwhile.
- `Connect` no longer succeeds for a context that has ended.
- `Connect` no longer logs while it holds up the other calls.

## [0.4.1] - 2026-12-24

### Changed

- The heads of the files name "The go-modbus Authors" (`AUTHORS`);
  `docs/provenance.md` has the rules and `script/headercheck` checks them.
- Comments and pages: statements about Modbus, pymodbus, the two consumers
  and this module checked against their sources, and corrected.

## [0.4.0] - 2026-12-19

### Added

- `Config.Observer` and `modbus.Event`: one event per transaction
  (`EventRequest`: function code, unit id, transaction id, start
  address, quantity, duration, whether the frame was sent, Modbus
  exception code, error) and per connection change (`EventConnected`,
  `EventConnectFailed`, `EventDisconnected` — also when a failed
  transaction poisons the connection). Events never carry register
  values: no FC06 value, no FC03 result. The observer runs after the
  transaction slot is released, on the caller's goroutine. For the
  diagnostic reports of the go-*2mqtt bridges (go-bridgeui `diagreport`).

## [0.3.1] - 2026-12-13

### Changed

- Go 1.27.5 (`go.mod`).

## [0.3.0] - 2026-11-29

### Added

- Sentinels for every rejection, matchable with `errors.Is`:
  `protocol.ErrLengthOutOfRange` (MBAP length field outside 2..254),
  `protocol.ErrPDUTooLong` (`EncodeFrame`), `protocol.ErrAddressOutOfRange`
  (below), `modbus.ErrCountMismatch` (FC03 quantity differs from the
  request) and `modbus.ErrEchoMismatch` (FC06 echo differs). The message
  texts changed; match the sentinels, not the text.
- `modbustest.Server.WithUnitID(id)`: the mock answers like a gateway in
  front of one device — another unit gets exception 0x0B, a unit-0
  (broadcast) request is executed but not answered. Without it every
  unit id is answered, as before. `WithUnitID(0)` fails the test: a
  server for the broadcast address would answer nothing.

### Changed

- **Behaviour change:** an exception response must be exactly two bytes
  (function code | 0x80, exception code; Modbus Application Protocol
  §7). A longer one is now `protocol.ErrLengthMismatch` instead of an
  `*protocol.ExceptionError`; the frame is consumed and the connection
  stays up. pymodbus 3.13 accepts such a PDU; this codec follows the
  specification. *Migration:* none for a conforming device.
- **Behaviour change:** `protocol.EncodeReadHoldingRegisters` (and so
  `ReadHoldingRegisters`) refuses a range that runs past register 65535
  with `protocol.ErrAddressOutOfRange` before anything is sent; a device
  answers such a request with ILLEGAL DATA ADDRESS. *Migration:* split a
  read that crosses the end of the address space.
- **Behaviour change:** a call ended by the caller now says so.
  Cancelling the context during a transaction returns an error matching
  `context.Canceled`; a context deadline that expires mid-transaction
  matches `context.DeadlineExceeded`; a call cut short by `Close` matches
  `ErrNotConnected`. The I/O error stays wrapped, so
  `errors.Is(err, os.ErrDeadlineExceeded)` still holds for the first two.
  A device that misses `Config.Timeout` is reported as before
  (`os.ErrDeadlineExceeded` only). *Migration:* code that treated every
  `os.ErrDeadlineExceeded` as a device timeout should test
  `context.Canceled`, `context.DeadlineExceeded` and `ErrNotConnected`
  first, typically to skip retry and warn logging at shutdown.
- `Close` closes the socket instead of forcing a deadline on it, so a
  transaction that has not yet set its own deadline can no longer make
  `Close` wait up to `Config.Timeout`.
- `Connect` dials without holding the transaction lock. `Close` no longer
  waits for a running dial: it cuts the dial short and that `Connect`
  returns an error wrapping `ErrNotConnected`; a socket that arrives after
  `Close` is discarded, also when `Close` runs while `Connect` installs
  it, so no socket stays open after `Close` returned. When two `Connect`
  calls race, the first socket installed wins.
- `modbustest.Server.Close` closes every accepted connection and cuts a
  `WithDelay` hold short; it no longer
  hangs while a client is still connected. A handler returning a PDU the
  codec cannot frame now fails the test through `tb.Errorf` instead of a
  silent EOF.
- `modbustest.Bank` answers a read that runs past register 65535 with
  ILLEGAL DATA ADDRESS instead of wrapping to register 0.
- `modbustest.Bank.SetUint32(0xFFFF, …)` panics instead of writing its
  low word to register 0.
- **Behaviour change:** `Connect` validates the `Config` and returns an
  error wrapping the new `ErrInvalidConfig` for an empty host, a port
  outside 1..65535 or a negative `Timeout`, without dialling.
  *Migration:* none for a working configuration; a caller that relied on
  `Connect` failing at the dial for such values now gets the error
  earlier.
- A call waiting for another caller's transaction honours its own
  context: it returns an error matching `context.Canceled` or
  `context.DeadlineExceeded` as soon as its context ends, instead of once
  the transaction ahead of it is done. `Connect` on a connected client
  returns at once, also while a transaction is on the wire.
- A call whose context deadline has already passed returns an error
  matching `context.DeadlineExceeded` before anything is sent, and the
  connection stays up; it no longer fails the write and drops a healthy
  connection.
- **Behaviour change:** a `Connect` that times out is classed like a
  transaction: cut by `Config.Timeout` alone it matches
  `os.ErrDeadlineExceeded` and no longer, intermittently,
  `context.DeadlineExceeded`; cut by the caller's context it matches that
  context's error. The net error's text stays in the message but is no
  longer wrapped for a timeout. *Migration:* test
  `context.DeadlineExceeded` first, as for a transaction.
- `modbustest.Bank` answers an FC03 quantity above 125 with ILLEGAL DATA
  VALUE also without a `MaxRead` cap (it built an unencodable response
  and failed the test), and checks the function code before the
  request's length, so an unsupported function with a longer PDU (FC16)
  answers ILLEGAL FUNCTION instead of ILLEGAL DATA VALUE.
- `modbustest.NewServer` fails the test at once for a nil handler; a
  handler that panics fails the test through `tb.Errorf` and has its
  connection dropped instead of aborting the test binary; an accept loop
  that ends for another reason than `Close` is logged.
- `*protocol.ExceptionError` messages name codes 04 and 06 as in Modbus
  Application Protocol v1.1b3: "server device failure" and "server device
  busy" (were "slave …"). The identifiers are unchanged; match the code,
  not the text.

## [0.2.0] - 2026-11-26

### Changed

- **Breaking:** the module path is now `sukramj.dev/go-modbus` (was
  `github.com/SukramJ/go-modbus`). Update imports and `go.mod`; the
  vanity path resolves to the same repository.

## [0.1.0] - 2026-10-25

### Added

- First release, extracted from go-mtec2mqtt's `internal/modbus` so the
  `go-*2mqtt` bridges share one Modbus-TCP implementation.
- `modbus.Client`: FC03 Read Holding Registers and FC06 Write Single
  Register over MBAP, with context- and timeout-bounded round-trips,
  immediate abort of in-flight I/O on cancellation and on `Close`,
  transaction-id / unit-id / quantity / echo verification, and a
  lock-free `IsConnected`.
- `protocol`: the pure MBAP/PDU codec, its fuzz targets and the golden
  frames it is checked against, packed by hand and compared with pymodbus.
- `modbustest`: the mock device the client tests use, exported —
  `Server` (handler, delay, frame mutator, close-after-reply, request
  count) and `Bank`, a simulated holding-register file with read-only
  addresses, a per-request read cap and a write log.
