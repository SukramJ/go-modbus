// SPDX-License-Identifier: MIT
// Copyright (C) 2026 The go-modbus Authors.

// Package modbus is a minimal, dependency-free Modbus-TCP client shared
// by the bridges go-mtec2mqtt and go-keba2mqtt.
//
// The package implements only the function codes those bridges use (FC03
// Read-Holding-Registers, FC06 Write-Single-Register) on top of the
// byte-deterministic codec in [protocol]. It is a pure transport: one TCP
// connection, sequential request/reply, no retry and no reconnect.
// Resilience (backoff, circuit breaker, watchdog) belongs to the caller,
// so this package stays trivially testable.
package modbus

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"os"
	"strconv"
	"sync"
	"sync/atomic"
	"time"

	"sukramj.dev/go-modbus/protocol"
)

// Default timeout used when [Config.Timeout] is zero.
const defaultTimeout = 5 * time.Second

// Transport-level errors. Wrap rather than match by ==.
var (
	ErrNotConnected = errors.New("modbus: not connected")
	ErrTIDMismatch  = errors.New("modbus: transaction-id mismatch (stale response?)")
	ErrUnitMismatch = errors.New("modbus: unit-id mismatch in response")
	// ErrCountMismatch: a well-framed FC03 response carried another
	// quantity than requested. The connection stays up.
	ErrCountMismatch = errors.New("modbus: FC03 register count mismatch")
	// ErrEchoMismatch: an FC06 response did not echo the request. The
	// connection stays up.
	ErrEchoMismatch = errors.New("modbus: FC06 echo mismatch")
	// ErrInvalidConfig is returned by Connect for a Config no device can
	// be reached with (empty host, port outside 1..65535, negative Timeout).
	ErrInvalidConfig = errors.New("modbus: invalid config")
)

// Config holds the parameters for [New].
type Config struct {
	// Host is the device (or Modbus gateway) hostname or IP.
	Host string
	// Port is the Modbus-TCP port, usually 502.
	Port int
	// UnitID is the Modbus unit id the device answers to (e.g. 247 for an
	// M-TEC inverter, 255 for a KEBA KeContact P40). It goes on the wire
	// as given; there is no default.
	//
	// Leave it at 0 only on purpose: behind a Modbus-TCP-to-serial gateway
	// unit 0 is the broadcast address (Modbus Messaging on TCP/IP §4.4.1.2),
	// so an FC06 reaches every device on the bus, none answers, and the
	// call times out. A device spoken to directly over TCP is usually
	// addressed as 255 (0xFF, "non-significant") or its own id.
	//
	// The response must carry the same unit id (§3.1.3); any other value
	// is [ErrUnitMismatch] and poisons the connection. §4.4.1.3 tells a
	// client to disregard the unit id of a device reached directly; this
	// client is stricter and does not accept a response that fails to echo
	// it, so such a device is not supported. Behind a gateway the check is what keeps one device's
	// answer from being taken for another's.
	UnitID byte
	// Timeout caps the I/O wait for one full request/response round-trip.
	// Zero falls back to [defaultTimeout].
	Timeout time.Duration
	// Logger is optional; nil → slog.Default().
	Logger *slog.Logger
	// Observer is optional; when set it receives one [Event] per
	// transaction and per connection change, for diagnostics (a request
	// log, a diagnostic report). It runs synchronously on the goroutine of
	// the call that caused the event, after the call released the
	// transaction slot, so it may call back into the Client; it must not
	// block for long, since the caller waits for it. A panic in it is logged
	// and does not reach the caller. Events of concurrent callers arrive in
	// no particular order: a loss can be reported after the reconnect that
	// followed it, and Event.Start tells. [Client.IsConnected] is the state. Events never carry register
	// values (see [Event]).
	Observer func(Event)
}

// Client is a Modbus-TCP transport. The zero value is unusable — call
// [New]. Connect on a connected client and Close on a closed one do
// nothing. All methods are safe for concurrent use.
//
// Concurrent callers of ReadHoldingRegisters / WriteSingleRegister are
// serialised on the wire: one request is outstanding at a time, so the
// device never has to hold a second one. A call waiting for its turn gives
// up as soon as its own context ends.
type Client struct {
	cfg    Config
	logger *slog.Logger
	addr   string

	// slot is a one-place semaphore that serialises transactions and
	// guards conn. A transaction waits for it together with its context,
	// so a queued call leaves when its context ends instead of waiting for
	// the call on the wire. It is never held across a dial; Connect's
	// "already connected" check reads the lock-free view; Close waits only
	// for a transaction on the socket it has closed. None of them waits for
	// the device.
	slot    chan struct{}
	running atomic.Pointer[transaction] // the one on the wire, for Close
	conn    *net.Conn                   // the installed connection; live while active == conn
	nextTID atomic.Uint32               // logical uint16 — see nextTransactionID

	// active is the lock-free view of conn for the callers that must never
	// queue behind a wire transaction: IsConnected (health checks and
	// status polling of the caller), Connect's "already connected" check
	// and Close (shutdown). do holds the slot for a full round-trip — up
	// to [Config.Timeout], which operators may raise to minutes. Whoever
	// swaps active away from a connection owns closing it, so Close and
	// poisonLocked never close one twice; a conn that active no longer
	// points to was retired by Close.
	active atomic.Pointer[net.Conn]

	// epoch is cancelled by Close, which then starts a new one: a dial
	// that began before Close is cut short and its socket discarded.
	epochMu     sync.Mutex
	epoch       context.Context //nolint:containedctx // lifetime signal, not a request context
	epochCancel context.CancelFunc

	// dial opens the TCP connection; tests replace it to hold a dial open.
	dial func(ctx context.Context, network, address string) (net.Conn, error)

	// Test seams, nil in production: beforeInstall runs in Connect after
	// its last epoch check, holding the slot; afterRetire runs in Close
	// after it swapped the socket away, before it takes the slot.
	beforeInstall func()
	afterRetire   func()
}

// New constructs a Client; it does not open a TCP connection. Call
// [Client.Connect] before issuing any reads or writes. The configuration
// is validated by Connect.
func New(cfg Config) *Client {
	if cfg.Timeout == 0 {
		cfg.Timeout = defaultTimeout
	}
	if cfg.Logger == nil {
		cfg.Logger = slog.Default()
	}
	dialer := &net.Dialer{Timeout: cfg.Timeout}
	c := &Client{
		cfg:    cfg,
		logger: cfg.Logger,
		addr:   net.JoinHostPort(cfg.Host, strconv.Itoa(cfg.Port)),
		dial:   dialer.DialContext,
		slot:   make(chan struct{}, 1),
	}
	c.epoch, c.epochCancel = context.WithCancel(context.Background())
	return c
}

// Connect opens the TCP socket. Returns nil if already connected.
//
// The dial runs without holding the transaction lock, so Close never
// waits for it: a Close during the dial cuts it short, and Connect then
// reports an error wrapping [ErrNotConnected]. When two Connect calls
// race, the first socket installed wins and the other is closed.
func (c *Client) Connect(ctx context.Context) error {
	start := time.Now()
	installed, err := c.connect(ctx)
	switch {
	case err != nil:
		c.observeConn(EventConnectFailed, start, err)
	case installed:
		c.logger.Info("modbus.connected", slog.String("addr", c.addr))
		c.observeConn(EventConnected, start, nil)
	}
	return err
}

// connect is Connect without the events; installed reports that this call
// put a new socket in place.
func (c *Client) connect(ctx context.Context) (bool, error) {
	if err := c.validate(); err != nil {
		return false, err
	}
	if c.active.Load() != nil {
		return false, nil
	}

	c.epochMu.Lock()
	epoch := c.epoch
	c.epochMu.Unlock()
	dctx, cancel := context.WithCancel(ctx)
	defer cancel()
	stop := context.AfterFunc(epoch, cancel) //nolint:contextcheck // epoch only signals Close; the dial runs on dctx, derived from ctx
	defer stop()

	_, ctxBound := c.effectiveDeadline(ctx)
	conn, err := c.dial(dctx, "tcp", c.addr)
	if epoch.Err() != nil {
		if conn != nil {
			_ = conn.Close()
		}
		return false, fmt.Errorf("modbus: dial %s: closed during connect: %w", c.addr, ErrNotConnected)
	}
	if err != nil {
		return false, c.dialError(ctx, ctxBound, err)
	}

	if err := c.acquireSlot(ctx); err != nil {
		_ = conn.Close()
		// acquireSlot's error already says "modbus:"; wrap the cause once.
		return false, fmt.Errorf("modbus: dial %s: %w", c.addr, errors.Unwrap(err))
	}
	defer c.unlockSlot()
	// A free slot is taken although ctx has ended.
	if err := ctx.Err(); err != nil {
		_ = conn.Close()
		return false, fmt.Errorf("modbus: dial %s: %w", c.addr, err)
	}
	// Re-checked holding the slot, so a Close that has already cancelled
	// the epoch is caught before the install. A Close that cancels it
	// later is caught by the check after the install below.
	if epoch.Err() != nil {
		_ = conn.Close()
		return false, fmt.Errorf("modbus: dial %s: closed during connect: %w", c.addr, ErrNotConnected)
	}
	if c.liveLocked() != nil {
		_ = conn.Close() // a concurrent Connect won
		return false, nil
	}
	if c.beforeInstall != nil {
		c.beforeInstall()
	}
	c.setConnLocked(conn)
	// Close cancels the epoch before it swaps active away, and this stores
	// active before it reads the epoch: either Close's swap retires this
	// socket, or this sees the cancel and retires it itself. Checked before
	// the install only, a Close that cancelled and swapped (still empty)
	// in between would leave the socket installed after it returned.
	if epoch.Err() != nil {
		c.poisonLocked()
		return false, fmt.Errorf("modbus: dial %s: closed during connect: %w", c.addr, ErrNotConnected)
	}
	return true, nil
}

// dialError names who ended a failed dial, as failLocked does for a
// transaction. net reports a dial timeout either as the poller's
// os.ErrDeadlineExceeded or as an error matching context.DeadlineExceeded
// (its dialer timeout is a context deadline), whichever fires first, so a
// timeout is classed by who owned the deadline: the caller's context (its
// error) or Config.Timeout (os.ErrDeadlineExceeded only). The net error
// then keeps its text but is not wrapped, so its own class cannot leak.
// Any other dial error is wrapped as is.
func (c *Client) dialError(ctx context.Context, ctxBound bool, err error) error {
	timeout := errors.Is(err, os.ErrDeadlineExceeded) || errors.Is(err, context.DeadlineExceeded)
	switch {
	case ctx.Err() != nil:
		return fmt.Errorf("modbus: dial %s: %w: %v", c.addr, ctx.Err(), err) //nolint:errorlint // the net error's own class must not leak
	case !timeout:
		return fmt.Errorf("modbus: dial %s: %w", c.addr, err)
	case ctxBound:
		return fmt.Errorf("modbus: dial %s: %w: %v", c.addr, context.DeadlineExceeded, err) //nolint:errorlint // see above
	default:
		return fmt.Errorf("modbus: dial %s: %w: %v", c.addr, os.ErrDeadlineExceeded, err) //nolint:errorlint // see above
	}
}

// validate rejects a configuration no device can be reached with.
func (c *Client) validate() error {
	switch {
	case c.cfg.Host == "":
		return fmt.Errorf("%w: empty host", ErrInvalidConfig)
	case c.cfg.Port < 1 || c.cfg.Port > 65535:
		return fmt.Errorf("%w: port %d outside 1..65535", ErrInvalidConfig, c.cfg.Port)
	case c.cfg.Timeout < 0:
		return fmt.Errorf("%w: negative timeout %s", ErrInvalidConfig, c.cfg.Timeout)
	}
	return nil
}

// Close tears down the TCP connection. Safe to call repeatedly.
//
// Close closes the socket first, without the transaction lock: a
// transaction parked in Read/Write on it fails at once and reports an
// error wrapping [ErrNotConnected], and no deadline the transaction sets
// can undo a closed socket. A Connect still dialling is cut short. Close
// then waits for the interrupted transaction to unwind, so once it
// returns no call is on the wire of the connection it closed.
//
// Close is not final: a later Connect opens a new connection. A host that
// stops ends its own reconnect loop first.
func (c *Client) Close() error {
	c.epochMu.Lock()
	c.epochCancel()
	c.epoch, c.epochCancel = context.WithCancel(context.Background())
	c.epochMu.Unlock()

	var err error
	at := time.Now()
	p := c.active.Swap(nil)
	if p != nil {
		err = (*p).Close()
		c.logger.Info("modbus.disconnected", slog.String("addr", c.addr))
	}
	if c.afterRetire != nil {
		c.afterRetire()
	}
	// A transaction on a connection opened meanwhile is not Close's.
	if t := c.running.Load(); t != nil && t.conn != c.active.Load() {
		<-t.done
	}
	if p != nil {
		c.observeConn(EventDisconnected, at, nil)
	}
	return err
}

// lockSlot takes the transaction slot unconditionally (tests).
func (c *Client) lockSlot() { c.slot <- struct{}{} }

// unlockSlot releases the transaction slot.
func (c *Client) unlockSlot() { <-c.slot }

// acquireSlot takes the transaction slot or gives up when ctx ends first,
// with an error wrapping ctx's error. A free slot is always taken, also
// when ctx has already ended; a slot that frees up just as
// ctx ends may be taken too, and the caller checks ctx afterwards.
func (c *Client) acquireSlot(ctx context.Context) error {
	select {
	case c.slot <- struct{}{}:
		return nil
	default:
	}
	select {
	case c.slot <- struct{}{}:
		return nil
	case <-ctx.Done():
		return fmt.Errorf("modbus: %w", ctx.Err())
	}
}

// IsConnected reports whether the client currently holds a TCP socket.
// Note: a "yes" here means the socket exists in our bookkeeping; the
// peer may still have closed it without us noticing yet.
//
// Reads the lock-free view on purpose: health checks call this on every
// tick and must not block behind an in-flight wire transaction.
func (c *Client) IsConnected() bool {
	return c.active.Load() != nil
}

// transaction is the one on the wire; done is closed when it has left.
type transaction struct {
	conn *net.Conn
	done chan struct{}
}

// setConnLocked installs conn and publishes it to the lock-free view.
// Caller must hold the slot.
func (c *Client) setConnLocked(conn net.Conn) {
	p := &conn
	c.conn = p
	c.active.Store(p)
}

// liveLocked returns the installed connection, or nil when there is none
// or Close has retired it (Close already closed it; it is forgotten
// here). Caller must hold the slot.
func (c *Client) liveLocked() net.Conn {
	if c.conn != nil && c.active.Load() != c.conn {
		c.conn = nil
	}
	if c.conn == nil {
		return nil
	}
	return *c.conn
}

// ReadHoldingRegisters issues FC03 and returns the raw 16-bit values.
// On a Modbus exception the returned error is a *protocol.ExceptionError
// — use errors.As to inspect it.
func (c *Client) ReadHoldingRegisters(ctx context.Context, address, count uint16) ([]uint16, error) {
	start := time.Now()
	var tr trace
	regs, err := c.readHolding(ctx, address, count, &tr)
	c.observeRequest(start, protocol.FCReadHoldingRegisters, address, count, &tr, err)
	return regs, err
}

func (c *Client) readHolding(ctx context.Context, address, count uint16, tr *trace) ([]uint16, error) {
	req, err := protocol.EncodeReadHoldingRegisters(address, count)
	if err != nil {
		return nil, err
	}
	respPDU, err := c.do(ctx, req, tr)
	if err != nil {
		return nil, err
	}
	regs, err := protocol.DecodeReadHoldingResponse(respPDU)
	if err != nil {
		return nil, err
	}
	// A well-framed response may still carry a different quantity than
	// requested (stale buffer replayed under a fresh TID by a buggy
	// gateway). The frame was fully consumed, so the stream stays in
	// sync — reject without poisoning, mirroring the FC06 echo check.
	if len(regs) != int(count) {
		return nil, fmt.Errorf("%w: returned %d, requested %d", ErrCountMismatch, len(regs), count)
	}
	return regs, nil
}

// WriteSingleRegister issues FC06. On success the device echoes the
// request; we verify the echo and surface a mismatch as an error
// ([ErrEchoMismatch]).
//
// A call that fails after the request was written — a timeout, a
// cancelled context, Close, a dropped connection — does not say whether
// the device applied the write: it may have. What has not reached the device
// by then is discarded: the connection is reset, not closed in order, so that
// the system does not deliver the old value after a newer one. FC06 sets a register to an
// absolute value, so repeating it is safe; read the register back when
// the outcome matters.
func (c *Client) WriteSingleRegister(ctx context.Context, address, value uint16) error {
	start := time.Now()
	var tr trace
	err := c.writeSingle(ctx, address, value, &tr)
	c.observeRequest(start, protocol.FCWriteSingleRegister, address, 1, &tr, err)
	return err
}

func (c *Client) writeSingle(ctx context.Context, address, value uint16, tr *trace) error {
	req := protocol.EncodeWriteSingleRegister(address, value)
	respPDU, err := c.do(ctx, req, tr)
	if err != nil {
		return err
	}
	gotAddr, gotVal, err := protocol.DecodeWriteSingleResponse(respPDU)
	if err != nil {
		return err
	}
	if gotAddr != address || gotVal != value {
		return fmt.Errorf("%w: got addr=%d val=%d, sent addr=%d val=%d",
			ErrEchoMismatch, gotAddr, gotVal, address, value)
	}
	return nil
}

// do runs one MBAP request → response round-trip holding the transaction
// slot. On any I/O or framing error the socket is torn down so the
// caller observes a clean "not connected" state on the next call;
// reconnect is the caller's responsibility.
// tr records the transaction id, the write and a poisoned connection
// for the event.
func (c *Client) do(ctx context.Context, pdu []byte, tr *trace) ([]byte, error) {
	if err := c.acquireSlot(ctx); err != nil {
		return nil, err
	}
	defer c.unlockSlot()
	conn := c.liveLocked()
	if conn == nil {
		return nil, ErrNotConnected
	}
	running := &transaction{conn: c.conn, done: make(chan struct{})}
	c.running.Store(running)
	defer func() {
		c.running.Store(nil)
		close(running.done)
	}()
	// Fail fast on a context that has ended: a caller that reads several
	// ranges in a row stops at once on shutdown instead of running a full
	// wire transaction for each.
	if err := ctx.Err(); err != nil {
		return nil, fmt.Errorf("modbus: %w", err)
	}

	tid := c.nextTransactionID()
	tr.tid = tid
	frame, err := protocol.EncodeFrame(tid, c.cfg.UnitID, pdu)
	if err != nil {
		// Unreachable through the API (both request PDUs are 5 bytes);
		// kept as a defence should a longer request be added.
		return nil, err
	}

	deadline, ctxBound := c.effectiveDeadline(ctx)
	if ctxBound && !deadline.After(time.Now()) {
		// The context's deadline has passed though its timer has not marked
		// it done yet: the call cannot run, and nothing has touched the
		// wire, so the connection stays up.
		return nil, fmt.Errorf("modbus: %w", context.DeadlineExceeded)
	}
	if err := conn.SetDeadline(deadline); err != nil {
		return nil, c.failLocked(ctx, ctxBound, "set deadline", err, tr)
	}

	// Interrupt in-flight I/O on cancellation: a daemon's run context
	// typically carries no deadline (signal.NotifyContext), so without this
	// hook a blocked Write/ReadFull would run until now+Timeout after
	// SIGTERM. Forcing an immediate deadline surfaces a timeout error that
	// takes the failLocked path. The hook captures the conn value — not
	// the c.conn field, which is nilled holding the slot by poisonLocked — and is
	// armed after the SetDeadline above so a cancellation firing in
	// between cannot be overwritten. disarm runs before the slot is released
	// (defers unwind LIFO), so the hook can never reach the transaction
	// of the next caller.
	hook := armDeadlineHook(ctx, conn)
	defer hook.disarm()

	// Until a write is answered its bytes may wait in the system's send buffer.
	// A connection closed in order is still sent to its end, and after an
	// interruption of the network the device could carry the old write out
	// after a newer one on the next connection. Linger 0 discards them,
	// whoever closes the socket, the end of the process included. The price:
	// a reset is sent once, and if it is lost the device keeps the connection
	// until its own timeout. A late read does no harm, hence not for FC03.
	lingerer, _ := conn.(interface{ SetLinger(sec int) error })
	if lingerer != nil && pdu[0] == protocol.FCWriteSingleRegister {
		_ = lingerer.SetLinger(0) // fails on a closed socket only, as Write then does
	}

	if _, err := conn.Write(frame); err != nil {
		return nil, c.failLocked(ctx, ctxBound, "write", err, tr)
	}
	tr.sent = true

	header := make([]byte, protocol.HeaderLen)
	if _, err := io.ReadFull(conn, header); err != nil {
		return nil, c.failLocked(ctx, ctxBound, "read header", err, tr)
	}
	h, err := protocol.DecodeHeader(header)
	if err != nil {
		c.dropLocked(tr)
		return nil, err
	}
	if h.TransactionID != tid {
		c.dropLocked(tr)
		return nil, fmt.Errorf("%w: got %d, want %d", ErrTIDMismatch, h.TransactionID, tid)
	}
	if h.UnitID != c.cfg.UnitID {
		c.dropLocked(tr)
		return nil, fmt.Errorf("%w: got %d, want %d", ErrUnitMismatch, h.UnitID, c.cfg.UnitID)
	}

	respPDU := make([]byte, h.Length())
	if _, err := io.ReadFull(conn, respPDU); err != nil {
		return nil, c.failLocked(ctx, ctxBound, "read pdu", err, tr)
	}
	if lingerer != nil && pdu[0] == protocol.FCWriteSingleRegister {
		_ = lingerer.SetLinger(-1)
	}
	return respPDU, nil
}

// failLocked poisons the connection after an I/O error and names who
// ended the transaction: Close ([ErrNotConnected]), the caller's context
// (its context.Canceled or context.DeadlineExceeded), or else the device
// and [Config.Timeout] (the bare I/O error, os.ErrDeadlineExceeded on a
// timeout). The I/O error stays wrapped in every case. ctxBound reports
// that the context's deadline, not Timeout, was the socket deadline: a
// socket can expire a hair before the context's own timer marks it done.
// Caller must hold the slot.
func (c *Client) failLocked(ctx context.Context, ctxBound bool, op string, err error, tr *trace) error {
	retired := c.active.Load() != c.conn
	c.dropLocked(tr)
	switch {
	case retired:
		return fmt.Errorf("modbus: %s: %w: %w", op, ErrNotConnected, err)
	case ctx.Err() != nil:
		return fmt.Errorf("modbus: %s: %w: %w", op, ctx.Err(), err)
	case ctxBound && errors.Is(err, os.ErrDeadlineExceeded):
		return fmt.Errorf("modbus: %s: %w: %w", op, context.DeadlineExceeded, err)
	default:
		return fmt.Errorf("modbus: %s: %w", op, err)
	}
}

// deadlineHook forces an immediate deadline on one connection when a
// transaction's context is cancelled, and can be disarmed race-free.
//
// context.AfterFunc's own stop is not enough: it reports that the hook
// had already started but does not wait for it. A cancellation arriving
// at the very tail of a transaction could therefore expire the deadline
// after do() had released the slot — killing the unrelated next transaction of
// another caller on the same socket.
type deadlineHook struct {
	mu   sync.Mutex
	done bool
	stop func() bool
}

// armDeadlineHook registers the cancellation hook for conn on ctx.
func armDeadlineHook(ctx context.Context, conn net.Conn) *deadlineHook {
	h := &deadlineHook{}
	h.stop = context.AfterFunc(ctx, func() {
		h.mu.Lock()
		defer h.mu.Unlock()
		if h.done {
			return
		}
		_ = conn.SetDeadline(time.Now())
	})
	return h
}

// disarm blocks any future hook run and waits out one already in flight.
// Once it returns, no SetDeadline from this hook can reach the socket.
func (h *deadlineHook) disarm() {
	h.mu.Lock()
	h.done = true
	h.mu.Unlock()
	h.stop()
}

// effectiveDeadline takes the tighter of (ctx deadline, now + Timeout)
// and reports whether the context's deadline won. Pure helper, no
// mutation, no I/O.
func (c *Client) effectiveDeadline(ctx context.Context) (time.Time, bool) {
	d := time.Now().Add(c.cfg.Timeout)
	if cd, ok := ctx.Deadline(); ok && cd.Before(d) {
		return cd, true
	}
	return d, false
}

// poisonLocked drops the current connection so the next call surfaces
// ErrNotConnected instead of attempting another I/O on a half-broken
// socket. It reports whether it retired the connection itself (false when
// there was none or Close had already retired it). Caller must hold the
// slot.
func (c *Client) poisonLocked() bool {
	dropped := c.conn != nil && c.active.CompareAndSwap(c.conn, nil)
	if dropped {
		_ = (*c.conn).Close()
	}
	c.conn = nil
	return dropped
}

// dropLocked is poisonLocked that notes the loss and its time for the event.
func (c *Client) dropLocked(tr *trace) {
	at := time.Now() // before the loss can be seen, and a reconnect begin
	if c.poisonLocked() {
		tr.dropped, tr.droppedAt = true, at
	}
}

// nextTransactionID returns a non-zero uint16. We avoid 0 so the value
// can double as a "not yet assigned" sentinel in logs and debug dumps.
func (c *Client) nextTransactionID() uint16 {
	for {
		v := uint16(c.nextTID.Add(1) & 0xFFFF) //nolint:gosec // narrowed on purpose
		if v != 0 {
			return v
		}
	}
}
