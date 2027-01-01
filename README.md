# go-modbus

A minimal, dependency-free, pure-Go **Modbus-TCP client** shared by the
bridges [go-mtec2mqtt](https://github.com/SukramJ/go-mtec2mqtt) and
[go-keba2mqtt](https://github.com/SukramJ/go-keba2mqtt).

It speaks exactly what those bridges need and nothing more:

- **FC03** Read Holding Registers and **FC06** Write Single Register, plus
  every exception response, over the MBAP framing (Modbus-TCP).
- One TCP connection, strictly sequential request/response: concurrent
  callers are serialised, so the device never has more than one request
  of this client to answer.
- **No retry, no reconnect, no pacing.** A broken connection is torn down
  ("poisoned") and the next call reports `ErrNotConnected`; reconnecting,
  backoff and device-specific request pacing belong to the caller, where
  they can be tested without a socket.

Zero third-party dependencies, including in tests.

## Packages

| Package | |
| --- | --- |
| `modbus` (root) | `Client` — `Connect`, `Close`, `IsConnected`, `ReadHoldingRegisters`, `WriteSingleRegister` |
| `protocol` | the MBAP/PDU codec: pure functions over byte slices, fuzzed, and anchored byte-for-byte to hand-packed golden frames that are cross-checked against pymodbus |
| `modbustest` | an in-process mock device for tests (`Server`, `Bank`), in the spirit of `net/http/httptest` |

## Usage

```go
c := modbus.New(modbus.Config{
    Host:    "192.168.1.50",
    Port:    502,
    UnitID:  255,
    Timeout: 5 * time.Second,
})
if err := c.Connect(ctx); err != nil {
    return err
}
defer c.Close()

regs, err := c.ReadHoldingRegisters(ctx, 1000, 2) // one UINT32
if err != nil {
    if exc, ok := errors.AsType[*protocol.ExceptionError](err); ok {
        // the device answered with a Modbus exception; the connection is fine
        _ = exc.ExceptionCode
    }
    return err
}
value := uint32(regs[0])<<16 | uint32(regs[1])

err = c.WriteSingleRegister(ctx, 5004, 16000) // echo is verified
```

Behaviour worth knowing:

- **Timeouts** — every round-trip is bounded by the tighter of the
  context deadline and `Config.Timeout` (default 5 s), and so is the
  dial in `Connect`. A device that misses `Config.Timeout` yields an
  error matching `os.ErrDeadlineExceeded` only; a context deadline yields
  `context.DeadlineExceeded`.
- **Cancellation** — cancelling the context aborts a transaction that is
  parked in socket I/O immediately (a forced deadline), not after the
  timeout, and the error matches `context.Canceled` (an expired context
  deadline: `context.DeadlineExceeded`). `Close` closes the socket under
  a transaction in flight, which then reports `ErrNotConnected`; `Close`
  never waits for the device or for a running `Connect`. Calls are
  serialised; a call waiting for another caller's transaction gives up as
  soon as its own context ends.
- **Consistency checks** — a mismatched protocol id, transaction id, unit
  id, length, register count or FC03/FC06 echo is an error, each with a
  sentinel (`errors.Is`). Errors in the MBAP header and I/O errors poison
  the connection; a frame that was read in full but rejected leaves it in
  sync and usable. The client reads exactly one frame per transaction, so
  bytes a device sends unasked stay in the socket: garbage poisons the
  next call, but a well-formed frame carrying the next (predictable)
  transaction id is taken as the answer to the next request. A device can
  therefore answer before it was asked; this is accepted, since the device
  is the source of the data anyway (see [Security](#security)).
- **A failed FC06 may have been applied** — when a write times out, is
  cancelled or loses its connection after the request went out, the
  device may or may not have executed it. FC06 is idempotent: repeat it,
  or read the register back. The connection is then reset, so that the
  system does not deliver the old write after a newer one. If that one
  reset is lost in a broken network, the device keeps the connection until
  its own timeout; one that serves a single client refuses the next
  `Connect` so long.
- **`Close` is not final** — a later `Connect` opens a new connection. Stop
  your reconnect loop first, then close.
- **Unit id 0** is the broadcast address behind a Modbus serial gateway;
  set `Config.UnitID` explicitly (see its doc comment).
- **`IsConnected` never blocks** behind an in-flight transaction — it is
  safe to call from health endpoints.

## Observing transactions

`Config.Observer` receives one `modbus.Event` per transaction and per
connection change — for a request log or a diagnostic report, without
turning on debug logging:

```go
c := modbus.New(modbus.Config{
    Host: "192.168.1.50", Port: 502, UnitID: 255,
    Observer: func(ev modbus.Event) {
        // ev.Kind: request, connected, connect_failed, disconnected
        // request: Function, UnitID, TransactionID, Address, Quantity,
        //          Duration, Sent, Exception, Err
    },
})
```

An event carries the head of a request only: never the value of an FC06
write and never the registers an FC03 read returned. A transaction that
poisons the connection is followed by a `disconnected` event with the
same error; `Close` reports `disconnected` with a nil error. The
observer runs synchronously on the caller's goroutine after the
transaction slot is released, so it may call back into the client, but
the caller waits for it.

## Testing against a mock device

```go
bank := modbustest.NewBank().
    SetUint32(1000, 3).   // UINT32 holding register at 1000/1001
    ReadOnly(1000, 1001).
    MaxRead(2)            // a device answering at most two words per request
srv := modbustest.NewServer(t, bank.Handle)

c := modbus.New(modbus.Config{Host: srv.Host(), Port: srv.Port(), UnitID: 255})
// ...
bank.Writes() // every FC06 the device accepted, in order
```

`Server` also takes a hand-written `Handler` and offers fault injection:
`WithDelay`, `WithMutator` (rewrite the response frame — wrong ids,
truncation), `WithCloseAfterReply` and `WithUnitID` (answer like a
gateway in front of one device: exception 0x0B for another unit, no
answer to a unit-0 broadcast).

## Development

```sh
make setup       # install pinned tooling + git hooks
make check       # vet + fmt-check + lint + test (the local gate; run it before you push)
make fuzz-smoke  # 10 s per fuzz target (codec and client)
make cover-check # per-package coverage floor (90 %; script/ is exempt)
```

`protocol/testdata/` holds golden MBAP frames, packed by hand
(`generate_vectors.py`) and checked byte for byte against pymodbus'
encoder (`cross_check.py`). `make cross-check` first reruns the generator
in place and fails if a frame changed or is not committed, then runs the
check in a throwaway virtual environment with the pinned pymodbus
(`protocol/testdata/requirements.txt`); run it with every codec change.

## Security

Modbus/TCP has no authentication and no integrity protection. The client
trusts its caller and nothing on the wire: the device, a gateway and
anything on the network path are treated as hostile. What the checks
above guarantee is consistency and bounded resources — every response is
at most one 260-byte frame, every call ends by its deadline, a broken
stream is torn down — not authenticity: anyone who can see and inject
traffic on the path can forge register values and FC06 echoes. Run it on
a trusted network segment (a VLAN for the devices, or a TLS-terminating
gateway); the TLS profile on port 802 is not implemented. How to report a
vulnerability: [SECURITY.md](SECURITY.md).

## License

MIT — see [LICENSE](LICENSE). Where the files and the facts come from:
[docs/provenance.md](docs/provenance.md).
