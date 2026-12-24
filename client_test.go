// SPDX-License-Identifier: MIT
// Copyright (C) 2026 The go-modbus Authors.

package modbus

import (
	"context"
	"encoding/binary"
	"errors"
	"io"
	"net"
	"os"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"sukramj.dev/go-modbus/modbustest"
	"sukramj.dev/go-modbus/protocol"
)

const testUnitID byte = 0xF7 // 247, same as the M-TEC default

func newTestClient(t *testing.T, port int) *Client {
	t.Helper()
	c := New(Config{
		Host:    "127.0.0.1",
		Port:    port,
		UnitID:  testUnitID,
		Timeout: 500 * time.Millisecond,
	})
	t.Cleanup(func() { _ = c.Close() })
	return c
}

// --- happy path -------------------------------------------------------------

func TestReadHoldingRegistersHappy(t *testing.T) {
	want := []uint16{0xFFFF, 0xFE0C} // I32 −500
	srv := modbustest.NewServer(t, func(req []byte) ([]byte, *protocol.ExceptionError) {
		if req[0] != protocol.FCReadHoldingRegisters {
			t.Errorf("unexpected FC: 0x%02x", req[0])
		}
		return modbustest.FC03(want), nil
	})
	c := newTestClient(t, srv.Port())
	ctx := context.Background()
	if err := c.Connect(ctx); err != nil {
		t.Fatal(err)
	}
	got, err := c.ReadHoldingRegisters(ctx, 11000, 2)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 || got[0] != want[0] || got[1] != want[1] {
		t.Fatalf("got %v, want %v", got, want)
	}
}

// The largest legal read (125 registers, a 259-byte response frame) goes
// through the client end to end.
func TestReadHoldingRegistersLargestResponse(t *testing.T) {
	want := make([]uint16, 125)
	for i := range want {
		want[i] = uint16(i * 0x0101) //nolint:gosec // i < 125
	}
	srv := modbustest.NewServer(t, func([]byte) ([]byte, *protocol.ExceptionError) {
		return modbustest.FC03(want), nil
	})
	c := newTestClient(t, srv.Port())
	ctx := context.Background()
	if err := c.Connect(ctx); err != nil {
		t.Fatal(err)
	}
	got, err := c.ReadHoldingRegisters(ctx, 0, 125)
	if err != nil {
		t.Fatal(err)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("reg[%d]: got 0x%04x, want 0x%04x", i, got[i], want[i])
		}
	}
	requireConnectionInSync(t, c)
}

func TestWriteSingleRegisterHappy(t *testing.T) {
	srv := modbustest.NewServer(t, func(req []byte) ([]byte, *protocol.ExceptionError) {
		// Echo what the client sent, per FC06 spec.
		return modbustest.FC06(0xCB20 /* 52000 */, 0x0001), nil
	})
	c := newTestClient(t, srv.Port())
	ctx := context.Background()
	if err := c.Connect(ctx); err != nil {
		t.Fatal(err)
	}
	if err := c.WriteSingleRegister(ctx, 52000, 1); err != nil {
		t.Fatal(err)
	}
}

// --- exception responses ----------------------------------------------------

func TestReadHoldingExceptionBubbles(t *testing.T) {
	srv := modbustest.NewServer(t, func(req []byte) ([]byte, *protocol.ExceptionError) {
		return nil, &protocol.ExceptionError{
			Function:      protocol.FCReadHoldingRegisters,
			ExceptionCode: protocol.ExceptionIllegalDataAddress,
		}
	})
	c := newTestClient(t, srv.Port())
	if err := c.Connect(context.Background()); err != nil {
		t.Fatal(err)
	}
	_, err := c.ReadHoldingRegisters(context.Background(), 60000, 1)
	var exc *protocol.ExceptionError
	if !errors.As(err, &exc) {
		t.Fatalf("want *ExceptionError, got %v", err)
	}
	if exc.ExceptionCode != protocol.ExceptionIllegalDataAddress {
		t.Fatalf("unexpected code: %+v", exc)
	}
	requireConnectionInSync(t, c)
}

func TestWriteSingleExceptionBubbles(t *testing.T) {
	srv := modbustest.NewServer(t, func(req []byte) ([]byte, *protocol.ExceptionError) {
		return nil, &protocol.ExceptionError{
			Function:      protocol.FCWriteSingleRegister,
			ExceptionCode: protocol.ExceptionIllegalDataAddress,
		}
	})
	c := newTestClient(t, srv.Port())
	if err := c.Connect(context.Background()); err != nil {
		t.Fatal(err)
	}
	err := c.WriteSingleRegister(context.Background(), 60000, 1)
	var exc *protocol.ExceptionError
	if !errors.As(err, &exc) {
		t.Fatalf("want *ExceptionError, got %v", err)
	}
	if exc.ExceptionCode != protocol.ExceptionIllegalDataAddress {
		t.Fatalf("unexpected code: %+v", exc)
	}
	requireConnectionInSync(t, c)
}

// --- connection state -------------------------------------------------------

func TestConnectFailure(t *testing.T) {
	// A cancelled context makes DialContext fail deterministically —
	// dialing a "known closed" port instead would race against the OS
	// re-issuing it to a concurrent listener.
	c := New(Config{Host: "127.0.0.1", Port: 1, UnitID: testUnitID})
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if err := c.Connect(ctx); err == nil {
		t.Fatal("want dial error with cancelled context, got nil")
	}
	if c.IsConnected() {
		t.Fatal("failed Connect must not mark the client connected")
	}
}

func TestConnectRejectsInvalidConfig(t *testing.T) {
	for name, cfg := range map[string]Config{
		"empty host":       {Port: 502},
		"port zero":        {Host: "127.0.0.1"},
		"port too large":   {Host: "127.0.0.1", Port: 65536},
		"negative timeout": {Host: "127.0.0.1", Port: 502, Timeout: -time.Second},
	} {
		c := New(cfg)
		c.dial = func(context.Context, string, string) (net.Conn, error) {
			t.Errorf("%s: dialled despite an invalid config", name)
			return nil, errors.New("unexpected dial")
		}
		if err := c.Connect(context.Background()); !errors.Is(err, ErrInvalidConfig) {
			t.Errorf("%s: want ErrInvalidConfig, got %v", name, err)
		}
	}
}

func TestWriteWithoutConnect(t *testing.T) {
	c := New(Config{Host: "127.0.0.1", Port: 1, UnitID: testUnitID})
	if err := c.WriteSingleRegister(context.Background(), 52000, 1); !errors.Is(err, ErrNotConnected) {
		t.Fatalf("want ErrNotConnected, got %v", err)
	}
}

func TestReadHoldingRegistersInvalidCount(t *testing.T) {
	c := New(Config{Host: "127.0.0.1", Port: 1, UnitID: testUnitID})
	if _, err := c.ReadHoldingRegisters(context.Background(), 0, 0); !errors.Is(err, protocol.ErrCountOutOfRange) {
		t.Fatalf("want ErrCountOutOfRange, got %v", err)
	}
}

func TestReadWithoutConnect(t *testing.T) {
	c := New(Config{Host: "127.0.0.1", Port: 1, UnitID: testUnitID})
	_, err := c.ReadHoldingRegisters(context.Background(), 0, 1)
	if !errors.Is(err, ErrNotConnected) {
		t.Fatalf("want ErrNotConnected, got %v", err)
	}
}

func TestConnectIdempotent(t *testing.T) {
	srv := modbustest.NewServer(t, func([]byte) ([]byte, *protocol.ExceptionError) {
		return modbustest.FC03([]uint16{0x0001}), nil
	})
	c := newTestClient(t, srv.Port())
	ctx := context.Background()
	if err := c.Connect(ctx); err != nil {
		t.Fatal(err)
	}
	if err := c.Connect(ctx); err != nil {
		t.Fatalf("second connect should be no-op, got %v", err)
	}
	if !c.IsConnected() {
		t.Fatal("expected IsConnected=true")
	}
}

func TestCloseIdempotent(t *testing.T) {
	c := New(Config{Host: "127.0.0.1", Port: 1, UnitID: testUnitID})
	if err := c.Close(); err != nil {
		t.Fatal(err)
	}
	if err := c.Close(); err != nil {
		t.Fatal(err)
	}
}

// --- failure modes ---------------------------------------------------------

func TestTimeoutPoisonsConnection(t *testing.T) {
	srv := modbustest.NewServer(t, func([]byte) ([]byte, *protocol.ExceptionError) {
		return modbustest.FC03([]uint16{0}), nil
	}).WithDelay(200 * time.Millisecond)

	c := New(Config{
		Host:    "127.0.0.1",
		Port:    srv.Port(),
		UnitID:  testUnitID,
		Timeout: 50 * time.Millisecond,
	})
	t.Cleanup(func() { _ = c.Close() })
	if err := c.Connect(context.Background()); err != nil {
		t.Fatal(err)
	}
	_, err := c.ReadHoldingRegisters(context.Background(), 11000, 1)
	if !errors.Is(err, os.ErrDeadlineExceeded) {
		t.Fatalf("want os.ErrDeadlineExceeded, got %v", err)
	}
	if errors.Is(err, context.DeadlineExceeded) || errors.Is(err, context.Canceled) || errors.Is(err, ErrNotConnected) {
		t.Fatalf("Config.Timeout alone misreported as a caller's error: %v", err)
	}
	// After a timeout the next request must observe ErrNotConnected so
	// callers can decide whether to reconnect — exactly the contract the
	// resilience layer relies on.
	if _, err := c.ReadHoldingRegisters(context.Background(), 11000, 1); !errors.Is(err, ErrNotConnected) {
		t.Fatalf("after timeout, want ErrNotConnected, got %v", err)
	}
}

func TestContextDeadlineTighterThanTimeout(t *testing.T) {
	srv := modbustest.NewServer(t, func([]byte) ([]byte, *protocol.ExceptionError) {
		return modbustest.FC03([]uint16{0}), nil
	}).WithDelay(300 * time.Millisecond)

	c := New(Config{
		Host:    "127.0.0.1",
		Port:    srv.Port(),
		UnitID:  testUnitID,
		Timeout: 5 * time.Second, // larger than ctx deadline
	})
	t.Cleanup(func() { _ = c.Close() })
	if err := c.Connect(context.Background()); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()
	start := time.Now()
	_, err := c.ReadHoldingRegisters(ctx, 11000, 1)
	elapsed := time.Since(start)
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("want context.DeadlineExceeded from a tight ctx deadline, got %v", err)
	}
	if elapsed > 200*time.Millisecond {
		t.Fatalf("ctx deadline ignored — elapsed %s", elapsed)
	}
}

func TestAlreadyCancelledContextFailsFast(t *testing.T) {
	srv := modbustest.NewServer(t, func([]byte) ([]byte, *protocol.ExceptionError) {
		return modbustest.FC03([]uint16{0x0001}), nil
	})
	c := newTestClient(t, srv.Port())
	if err := c.Connect(context.Background()); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := c.ReadHoldingRegisters(ctx, 11000, 1); !errors.Is(err, context.Canceled) {
		t.Fatalf("want context.Canceled, got %v", err)
	}
	// A cancelled call must not touch the wire, so the connection stays
	// healthy for the next caller.
	if _, err := c.ReadHoldingRegisters(context.Background(), 11000, 1); err != nil {
		t.Fatalf("connection unusable after cancelled call: %v", err)
	}
}

func TestContextCancelInterruptsInflightIO(t *testing.T) {
	srv, received, _ := heldServer(t)

	c := New(Config{
		Host:    "127.0.0.1",
		Port:    srv.Port(),
		UnitID:  testUnitID,
		Timeout: 5 * time.Second, // no deadline pressure — only cancel can interrupt
	})
	t.Cleanup(func() { _ = c.Close() })
	if err := c.Connect(context.Background()); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	go func() {
		<-received // the read waits for the device
		cancel()
	}()
	start := time.Now()
	_, err := c.ReadHoldingRegisters(ctx, 11000, 1)
	elapsed := time.Since(start)
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("want context.Canceled, got %v", err)
	}
	if elapsed > time.Second {
		t.Fatalf("cancellation ignored — elapsed %s", elapsed)
	}
	// The forced deadline surfaces as an I/O error, which must take the
	// usual poison path so the resilience layer reconnects.
	requireNextCallNotConnected(t, c)
}

// --- cancel-hook lifetime ---------------------------------------------------

// newScriptedClient wires a Client to an in-memory connection so a test
// can drive the exact read/deadline interleaving a real socket only
// produces by chance.
func newScriptedClient(t *testing.T, conn net.Conn) *Client {
	t.Helper()
	c := New(Config{Host: "127.0.0.1", Port: 1, UnitID: testUnitID, Timeout: 5 * time.Second})
	c.lockSlot()
	c.setConnLocked(conn)
	c.unlockSlot()
	t.Cleanup(func() { _ = c.Close() })
	return c
}

func TestCancelHookCannotPoisonNextTransaction(t *testing.T) {
	conn := newScriptedConn()
	c := newScriptedClient(t, conn)

	// Each round cancels the first transaction's context at the exact
	// moment its response has been fully read — the window in which the
	// hook used to outlive do() — and then runs a deliberately slow
	// second transaction on a context of its own. A leftover hook forces
	// an immediate deadline on the shared socket and aborts it.
	const rounds = 25
	for i := range rounds {
		ctx, cancel := context.WithCancel(context.Background())
		conn.setAfterFinalRead(cancel)
		if _, err := c.ReadHoldingRegisters(ctx, 11000, 1); err != nil {
			cancel()
			t.Fatalf("round %d: first transaction failed: %v", i, err)
		}
		conn.setAfterFinalRead(nil)

		conn.setDelay(10 * time.Millisecond)
		_, err := c.ReadHoldingRegisters(context.Background(), 11000, 1)
		conn.setDelay(0)
		cancel()
		if err != nil {
			t.Fatalf("round %d: stale cancel hook of the previous transaction killed a fresh-context read: %v", i, err)
		}
	}
}

func TestDeadlineHookForcesDeadlineWhileArmed(t *testing.T) {
	conn := newScriptedConn()
	ctx, cancel := context.WithCancel(context.Background())
	h := armDeadlineHook(ctx, conn)
	defer h.disarm()

	cancel()
	giveUp := time.After(2 * time.Second)
	for conn.forcedDeadlines() == 0 {
		select {
		case <-giveUp:
			t.Fatal("armed hook did not force a deadline after cancel")
		default:
			time.Sleep(time.Millisecond)
		}
	}
}

func TestDeadlineHookIgnoresCancelAfterDisarm(t *testing.T) {
	conn := newScriptedConn()
	ctx, cancel := context.WithCancel(context.Background())
	h := armDeadlineHook(ctx, conn)
	h.disarm()

	cancel()
	// An absence is observed over a window: a slow machine makes this
	// check weaker, never flaky (it cannot fail for a correct hook).
	time.Sleep(50 * time.Millisecond)
	if n := conn.forcedDeadlines(); n != 0 {
		t.Fatalf("disarmed hook forced %d deadline(s) on the socket", n)
	}
}

func TestDeadlineHookDisarmWaitsForRunningHook(t *testing.T) {
	conn := newScriptedConn()
	ctx, cancel := context.WithCancel(context.Background())
	h := armDeadlineHook(ctx, conn)

	cancel()   // the hook may already be running
	h.disarm() // must not return while it is mid-flight
	before := conn.forcedDeadlines()
	time.Sleep(50 * time.Millisecond) // an absence window, as above
	if after := conn.forcedDeadlines(); after != before {
		t.Fatalf("hook touched the socket after disarm returned (%d → %d)", before, after)
	}
}

// heldServer is a device that holds every FC03 answer until release is
// released (or the test ends). received gets a value once a request has
// arrived, i.e. once the client is waiting on the socket: tests interrupt
// on that signal instead of sleeping.
func heldServer(t *testing.T) (srv *modbustest.Server, received chan struct{}, release func()) {
	t.Helper()
	received = make(chan struct{}, 1)
	held := make(chan struct{})
	srv = modbustest.NewServer(t, func([]byte) ([]byte, *protocol.ExceptionError) {
		select {
		case received <- struct{}{}:
		default:
		}
		<-held
		return modbustest.FC03([]uint16{0}), nil
	})
	var once sync.Once
	release = func() { once.Do(func() { close(held) }) }
	t.Cleanup(release) // runs before the server's Close
	return srv, received, release
}

// --- lock-free connection state ---------------------------------------------

func TestIsConnectedDoesNotBlockOnInflightTransaction(t *testing.T) {
	srv, received, release := heldServer(t)
	c := New(Config{
		Host:    "127.0.0.1",
		Port:    srv.Port(),
		UnitID:  testUnitID,
		Timeout: 5 * time.Second,
	})
	t.Cleanup(func() { _ = c.Close() })
	if err := c.Connect(context.Background()); err != nil {
		t.Fatal(err)
	}

	done := make(chan error, 1)
	go func() {
		_, err := c.ReadHoldingRegisters(context.Background(), 11000, 1)
		done <- err
	}()
	<-received // the read holds the transaction slot and waits for the device

	start := time.Now()
	connected := c.IsConnected()
	elapsed := time.Since(start)
	if !connected {
		t.Fatal("IsConnected must report the live socket during a transaction")
	}
	// Health checks call this on every tick — it must not queue
	// behind a transaction that may run for Config.Timeout.
	if elapsed > 50*time.Millisecond {
		t.Fatalf("IsConnected blocked %s on the transaction slot", elapsed)
	}
	release()
	if err := <-done; err != nil {
		t.Fatalf("in-flight read: %v", err)
	}
}

func TestCloseInterruptsInflightTransaction(t *testing.T) {
	srv, received, _ := heldServer(t)

	c := New(Config{
		Host:    "127.0.0.1",
		Port:    srv.Port(),
		UnitID:  testUnitID,
		Timeout: 60 * time.Second, // shutdown must not wait this out
	})
	if err := c.Connect(context.Background()); err != nil {
		t.Fatal(err)
	}

	done := make(chan error, 1)
	go func() {
		_, err := c.ReadHoldingRegisters(context.Background(), 11000, 1)
		done <- err
	}()
	<-received // the read blocks on the socket

	start := time.Now()
	if err := c.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
	if elapsed := time.Since(start); elapsed > lifecycleBound {
		t.Fatalf("Close waited %s for the in-flight transaction", elapsed)
	}
	select {
	case err := <-done:
		if !errors.Is(err, ErrNotConnected) {
			t.Fatalf("transaction interrupted by Close: want ErrNotConnected, got %v", err)
		}
	case <-time.After(lifecycleBound):
		t.Fatal("Close did not interrupt the in-flight transaction")
	}
	if c.IsConnected() {
		t.Fatal("client must report disconnected after Close")
	}
}

func TestConnectionDropDuringResponse(t *testing.T) {
	srv := modbustest.NewServer(t, func([]byte) ([]byte, *protocol.ExceptionError) {
		return nil, nil // signal: close without reply
	})
	c := newTestClient(t, srv.Port())
	if err := c.Connect(context.Background()); err != nil {
		t.Fatal(err)
	}
	_, err := c.ReadHoldingRegisters(context.Background(), 11000, 1)
	if err == nil {
		t.Fatal("expected error on dropped connection")
	}
	// The device ended the call: an EOF on Linux and macOS, a reset on
	// some platforms, but never a caller's class.
	if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) || errors.Is(err, ErrNotConnected) {
		t.Fatalf("device drop misreported as the caller's: %v", err)
	}
	if !errors.Is(err, io.EOF) && !errors.Is(err, io.ErrUnexpectedEOF) {
		t.Logf("drop surfaced as %v (acceptable)", err)
	}
	requireNextCallNotConnected(t, c)
}

func TestWriteSingleEchoMismatch(t *testing.T) {
	srv := modbustest.NewServer(t, func([]byte) ([]byte, *protocol.ExceptionError) {
		// Echo a different value than the client sent.
		return modbustest.FC06(0xCB20, 0x0002), nil
	})
	c := newTestClient(t, srv.Port())
	if err := c.Connect(context.Background()); err != nil {
		t.Fatal(err)
	}
	err := c.WriteSingleRegister(context.Background(), 52000, 1)
	if !errors.Is(err, ErrEchoMismatch) {
		t.Fatalf("want ErrEchoMismatch, got %v", err)
	}
	// The frame was fully read, so the stream is in sync and the
	// connection stays up.
	requireConnectionInSync(t, c)
}

// requireNextCallNotConnected asserts the poison contract: after a
// framing/transport error the very next call must observe
// ErrNotConnected so the resilience layer knows to reconnect.
func requireNextCallNotConnected(t *testing.T, c *Client) {
	t.Helper()
	if _, err := c.ReadHoldingRegisters(context.Background(), 11000, 1); !errors.Is(err, ErrNotConnected) {
		t.Fatalf("connection not poisoned: want ErrNotConnected, got %v", err)
	}
}

// requireConnectionInSync asserts the other half of the poison contract:
// a frame that was read in full but rejected (exception, echo or count
// mismatch) leaves the stream in sync, so the connection stays up and
// the next transaction runs on it.
func requireConnectionInSync(t *testing.T, c *Client) {
	t.Helper()
	if !c.IsConnected() {
		t.Fatal("a fully read frame poisoned the connection")
	}
	before := c.nextTID.Load()
	_, err := c.ReadHoldingRegisters(context.Background(), 11000, 1)
	if errors.Is(err, ErrNotConnected) || c.nextTID.Load() == before {
		t.Fatalf("next transaction did not reach the wire: %v", err)
	}
	if !c.IsConnected() {
		t.Fatalf("next transaction found the stream out of sync: %v", err)
	}
}

func TestTIDMismatchPoisonsConnection(t *testing.T) {
	srv := modbustest.NewServer(t, func([]byte) ([]byte, *protocol.ExceptionError) {
		return modbustest.FC03([]uint16{0x0001}), nil
	}).WithMutator(func(frame []byte) []byte {
		frame[0] ^= 0xFF // corrupt the transaction-id
		return frame
	})
	c := newTestClient(t, srv.Port())
	if err := c.Connect(context.Background()); err != nil {
		t.Fatal(err)
	}
	_, err := c.ReadHoldingRegisters(context.Background(), 11000, 1)
	if !errors.Is(err, ErrTIDMismatch) {
		t.Fatalf("want ErrTIDMismatch, got %v", err)
	}
	requireNextCallNotConnected(t, c)
}

func TestUnitMismatchPoisonsConnection(t *testing.T) {
	srv := modbustest.NewServer(t, func([]byte) ([]byte, *protocol.ExceptionError) {
		return modbustest.FC03([]uint16{0x0001}), nil
	}).WithMutator(func(frame []byte) []byte {
		frame[6] ^= 0xFF // corrupt the unit-id
		return frame
	})
	c := newTestClient(t, srv.Port())
	if err := c.Connect(context.Background()); err != nil {
		t.Fatal(err)
	}
	_, err := c.ReadHoldingRegisters(context.Background(), 11000, 1)
	if !errors.Is(err, ErrUnitMismatch) {
		t.Fatalf("want ErrUnitMismatch, got %v", err)
	}
	requireNextCallNotConnected(t, c)
}

func TestBadProtocolIDPoisonsConnection(t *testing.T) {
	srv := modbustest.NewServer(t, func([]byte) ([]byte, *protocol.ExceptionError) {
		return modbustest.FC03([]uint16{0x0001}), nil
	}).WithMutator(func(frame []byte) []byte {
		frame[2] = 0x01 // MBAP protocol-id must be 0
		return frame
	})
	c := newTestClient(t, srv.Port())
	if err := c.Connect(context.Background()); err != nil {
		t.Fatal(err)
	}
	_, err := c.ReadHoldingRegisters(context.Background(), 11000, 1)
	if !errors.Is(err, protocol.ErrBadProtocolID) {
		t.Fatalf("want ErrBadProtocolID, got %v", err)
	}
	requireNextCallNotConnected(t, c)
}

func TestTruncatedResponsePoisonsConnection(t *testing.T) {
	srv := modbustest.NewServer(t, func([]byte) ([]byte, *protocol.ExceptionError) {
		return modbustest.FC03([]uint16{0x0001}), nil
	}).WithMutator(func(frame []byte) []byte {
		return frame[:len(frame)-1] // header intact, PDU one byte short
	}).WithCloseAfterReply()
	c := newTestClient(t, srv.Port())
	if err := c.Connect(context.Background()); err != nil {
		t.Fatal(err)
	}
	_, err := c.ReadHoldingRegisters(context.Background(), 11000, 1)
	if !errors.Is(err, io.ErrUnexpectedEOF) {
		t.Fatalf("truncated response: want io.ErrUnexpectedEOF, got %v", err)
	}
	requireNextCallNotConnected(t, c)
}

func TestFC03OversizedResponseRejected(t *testing.T) {
	srv := modbustest.NewServer(t, func([]byte) ([]byte, *protocol.ExceptionError) {
		// Well-formed frame carrying 4 registers instead of the 2 the
		// client asked for — a stale buffer replayed under a fresh TID.
		return modbustest.FC03([]uint16{0x0001, 0x0002, 0x0003, 0x0004}), nil
	})
	c := newTestClient(t, srv.Port())
	if err := c.Connect(context.Background()); err != nil {
		t.Fatal(err)
	}
	_, err := c.ReadHoldingRegisters(context.Background(), 11000, 2)
	if !errors.Is(err, ErrCountMismatch) {
		t.Fatalf("want ErrCountMismatch, got %v", err)
	}
	// The frame was fully consumed, so the stream is still in sync — a
	// request whose count matches the canned reply must succeed.
	if _, err := c.ReadHoldingRegisters(context.Background(), 11000, 4); err != nil {
		t.Fatalf("stream desynced after count mismatch: %v", err)
	}
}

func TestFC03UndersizedResponseRejected(t *testing.T) {
	srv := modbustest.NewServer(t, func([]byte) ([]byte, *protocol.ExceptionError) {
		return modbustest.FC03([]uint16{0x0001}), nil
	})
	c := newTestClient(t, srv.Port())
	if err := c.Connect(context.Background()); err != nil {
		t.Fatal(err)
	}
	_, err := c.ReadHoldingRegisters(context.Background(), 11000, 2)
	if !errors.Is(err, ErrCountMismatch) {
		t.Fatalf("want ErrCountMismatch, got %v", err)
	}
	if _, err := c.ReadHoldingRegisters(context.Background(), 11000, 1); err != nil {
		t.Fatalf("stream desynced after count mismatch: %v", err)
	}
}

// --- concurrency ------------------------------------------------------------

func TestConcurrentReadsAreSerialised(t *testing.T) {
	var inflight atomic.Int32
	var maxInflight atomic.Int32

	srv := modbustest.NewServer(t, func([]byte) ([]byte, *protocol.ExceptionError) {
		cur := inflight.Add(1)
		for {
			m := maxInflight.Load()
			if cur <= m || maxInflight.CompareAndSwap(m, cur) {
				break
			}
		}
		time.Sleep(20 * time.Millisecond)
		inflight.Add(-1)
		return modbustest.FC03([]uint16{0xABCD}), nil
	})

	c := newTestClient(t, srv.Port())
	if err := c.Connect(context.Background()); err != nil {
		t.Fatal(err)
	}

	const N = 6
	errs := make(chan error, N)
	for range N {
		go func() {
			_, err := c.ReadHoldingRegisters(context.Background(), 11000, 1)
			errs <- err
		}()
	}
	for i := range N {
		if err := <-errs; err != nil {
			t.Fatalf("goroutine %d: %v", i, err)
		}
	}
	// A smoke test on a real socket: modbustest serves one connection
	// strictly in sequence, so maxInflight cannot exceed 1 whatever the
	// client does; a pipelining client fails here on ErrTIDMismatch.
	// TestConcurrentCallsNeverPipeline checks the property itself.
	if got := maxInflight.Load(); got != 1 {
		t.Fatalf("transactions were not serialised: max in-flight = %d", got)
	}
}

// Where pipelining is visible: on the client's side of the socket. A
// request written before the previous response was read in full is a
// second transaction on the wire.
func TestConcurrentCallsNeverPipeline(t *testing.T) {
	conn := newScriptedConn()
	conn.setDelay(2 * time.Millisecond) // widen the window between write and read
	var mu sync.Mutex
	outstanding, maxOutstanding := 0, 0
	conn.reply = func(req []byte) []byte {
		mu.Lock()
		outstanding++
		maxOutstanding = max(maxOutstanding, outstanding)
		mu.Unlock()
		pdu := modbustest.FC03([]uint16{0xABCD})
		frame := make([]byte, protocol.HeaderLen+len(pdu))
		copy(frame[0:2], req[0:2])
		binary.BigEndian.PutUint16(frame[4:6], uint16(len(pdu)+1)) //nolint:gosec // 4 bytes
		frame[6] = req[6]
		copy(frame[protocol.HeaderLen:], pdu)
		return frame
	}
	conn.setAfterFinalRead(func() {
		mu.Lock()
		outstanding--
		mu.Unlock()
	})
	c := newScriptedClient(t, conn)

	const N = 8
	errs := make(chan error, N)
	for range N {
		go func() {
			_, err := c.ReadHoldingRegisters(context.Background(), 11000, 1)
			errs <- err
		}()
	}
	for range N {
		if err := <-errs; err != nil {
			t.Fatal(err)
		}
	}
	mu.Lock()
	defer mu.Unlock()
	if maxOutstanding != 1 {
		t.Fatalf("a request was written before the previous response was read: %d outstanding", maxOutstanding)
	}
}
