// SPDX-License-Identifier: MIT
// Copyright (C) 2026 The go-modbus Authors.

package modbus

import (
	"context"
	"errors"
	"net"
	"os"
	"strings"
	"sync"
	"testing"
	"time"
)

// The tests in this file pin what a call reports when the caller, not the
// device, ends it (cancel, context deadline, Close) and that Close never
// waits for a transaction or a dial. They run on scriptedConn so each
// interleaving is forced through channels rather than hoped for with
// sleeps; the bounds below are failure limits, never waits.

// lifecycleBound is how long Close or an interrupted call may take. The
// scripted device holds its answer back for lifecycleDeviceDelay, so a
// Close or call that waits for the device, instead of cutting it short,
// overshoots the bound by seconds.
const (
	lifecycleBound       = time.Second
	lifecycleDeviceDelay = 4 * time.Second
)

// parkedRead starts an FC03 on c whose device answer is held back, and
// returns once the read is waiting on the socket.
func parkedRead(ctx context.Context, t *testing.T, c *Client, conn *scriptedConn) <-chan error {
	t.Helper()
	waiting := make(chan struct{}, 1)
	conn.mu.Lock()
	conn.waiting = waiting
	conn.mu.Unlock()
	conn.setDelay(lifecycleDeviceDelay)
	done := make(chan error, 1)
	go func() {
		_, err := c.ReadHoldingRegisters(ctx, 11000, 1)
		done <- err
	}()
	select {
	case <-waiting:
	case err := <-done:
		t.Fatalf("read returned before it reached the socket: %v", err)
	}
	return done
}

// result waits for an interrupted call, failing past lifecycleBound.
func result(t *testing.T, done <-chan error) error {
	t.Helper()
	select {
	case err := <-done:
		return err
	case <-time.After(lifecycleBound):
		t.Fatalf("interrupted call still running after %s", lifecycleBound)
		return nil
	}
}

func TestCancelMidFlightReportsContextCanceled(t *testing.T) {
	conn := newScriptedConn()
	c := newScriptedClient(t, conn)
	ctx, cancel := context.WithCancel(context.Background())
	done := parkedRead(ctx, t, c, conn)
	cancel()
	err := result(t, done)
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("cancelled call: want context.Canceled, got %v", err)
	}
	if !errors.Is(err, os.ErrDeadlineExceeded) {
		t.Fatalf("cancelled call lost its i/o cause: %v", err)
	}
	if errors.Is(err, ErrNotConnected) {
		t.Fatalf("cancel is not Close: %v", err)
	}
	requireNextCallNotConnected(t, c)
}

func TestContextDeadlineMidFlightReportsDeadlineExceeded(t *testing.T) {
	conn := newScriptedConn()
	c := newScriptedClient(t, conn)
	waiting := make(chan struct{}, 1)
	conn.waiting = waiting
	conn.setDelay(lifecycleDeviceDelay)
	ectx, ecancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer ecancel()
	_, err := c.ReadHoldingRegisters(ectx, 11000, 1)
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("expired context: want context.DeadlineExceeded, got %v", err)
	}
	if errors.Is(err, context.Canceled) {
		t.Fatalf("expired context reported as cancel: %v", err)
	}
}

func TestCloseMidFlightReportsNotConnected(t *testing.T) {
	conn := newScriptedConn()
	c := newScriptedClient(t, conn)
	done := parkedRead(context.Background(), t, c, conn)
	start := time.Now()
	if err := c.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
	if d := time.Since(start); d > lifecycleBound {
		t.Fatalf("Close waited %s for the in-flight transaction", d)
	}
	err := result(t, done)
	if !errors.Is(err, ErrNotConnected) {
		t.Fatalf("call cut short by Close: want ErrNotConnected, got %v", err)
	}
	if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("Close is not a context error: %v", err)
	}
	if c.IsConnected() {
		t.Fatal("client connected after Close")
	}
}

// gateConn parks the first future SetDeadline of a transaction until the
// connection is closed or an immediate deadline is forced on it: exactly
// the window in which do holds mu but has not yet set its own deadline.
type gateConn struct {
	*scriptedConn
	once    sync.Once
	parked  chan struct{} // closed when SetDeadline is parked
	release chan struct{} // closed by Close or a forced deadline
	relOnce sync.Once
}

func newGateConn() *gateConn {
	return &gateConn{scriptedConn: newScriptedConn(), parked: make(chan struct{}), release: make(chan struct{})}
}

func (g *gateConn) open() { g.relOnce.Do(func() { close(g.release) }) }

func (g *gateConn) SetDeadline(t time.Time) error {
	if !t.IsZero() && !t.After(time.Now()) {
		err := g.scriptedConn.SetDeadline(t)
		g.open()
		return err
	}
	first := false
	g.once.Do(func() { first = true })
	if first {
		close(g.parked)
		<-g.release
	}
	return g.scriptedConn.SetDeadline(t)
}

func (g *gateConn) Close() error {
	err := g.scriptedConn.Close()
	g.open()
	return err
}

func TestCloseCannotBeUndoneByTransactionDeadline(t *testing.T) {
	g := newGateConn()
	g.setDelay(lifecycleDeviceDelay)
	c := newScriptedClient(t, g)
	done := make(chan error, 1)
	go func() {
		_, err := c.ReadHoldingRegisters(context.Background(), 11000, 1)
		done <- err
	}()
	<-g.parked // do holds mu and is about to set its deadline

	start := time.Now()
	if err := c.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
	if d := time.Since(start); d > lifecycleBound {
		t.Fatalf("Close waited %s: the transaction's deadline overrode it", d)
	}
	if err := result(t, done); !errors.Is(err, ErrNotConnected) {
		t.Fatalf("call cut short by Close: want ErrNotConnected, got %v", err)
	}
}

// heldDial replaces c's dialer with one that blocks until its context ends
// or release is closed, then returns conn (nil: the context's error).
func heldDial(c *Client, conn net.Conn) (entered, release chan struct{}) {
	entered, release = make(chan struct{}), make(chan struct{})
	c.dial = func(ctx context.Context, _, _ string) (net.Conn, error) {
		close(entered)
		select {
		case <-release:
			return conn, nil
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-time.After(lifecycleDeviceDelay): // a blackholed address
			return nil, os.ErrDeadlineExceeded
		}
	}
	return entered, release
}

func TestCloseDoesNotWaitForDial(t *testing.T) {
	c := New(Config{Host: "127.0.0.1", Port: 1, UnitID: testUnitID, Timeout: 30 * time.Second})
	entered, _ := heldDial(c, nil)
	done := make(chan error, 1)
	go func() { done <- c.Connect(context.Background()) }()
	<-entered

	start := time.Now()
	if err := c.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
	if d := time.Since(start); d > lifecycleBound {
		t.Fatalf("Close waited %s for a dial", d)
	}
	if err := result(t, done); !errors.Is(err, ErrNotConnected) {
		t.Fatalf("Connect cut short by Close: want ErrNotConnected, got %v", err)
	}
	if c.IsConnected() {
		t.Fatal("client connected after Close")
	}
}

func TestDialFinishingAfterCloseIsDiscarded(t *testing.T) {
	c := New(Config{Host: "127.0.0.1", Port: 1, UnitID: testUnitID, Timeout: 30 * time.Second})
	conn := newScriptedConn()
	entered, release := heldDial(c, conn)
	// A dialer that ignores its context: the socket arrives after Close.
	inner := c.dial
	c.dial = func(_ context.Context, network, address string) (net.Conn, error) {
		return inner(context.Background(), network, address)
	}
	done := make(chan error, 1)
	go func() { done <- c.Connect(context.Background()) }()
	<-entered
	closed := make(chan error, 1)
	go func() { closed <- c.Close() }()
	if err := result(t, closed); err != nil {
		t.Fatalf("Close: %v", err)
	}
	close(release)
	if err := result(t, done); !errors.Is(err, ErrNotConnected) {
		t.Fatalf("Connect overtaken by Close: want ErrNotConnected, got %v", err)
	}
	if c.IsConnected() || !conn.isClosed() {
		t.Fatalf("socket dialled across Close kept: connected=%v closed=%v", c.IsConnected(), conn.isClosed())
	}
	// A Connect after Close works again.
	c.dial = func(context.Context, string, string) (net.Conn, error) { return newScriptedConn(), nil }
	if err := c.Connect(context.Background()); err != nil || !c.IsConnected() {
		t.Fatalf("Connect after Close: %v", err)
	}
}

func TestConcurrentConnectKeepsOneSocket(t *testing.T) {
	c := New(Config{Host: "127.0.0.1", Port: 1, UnitID: testUnitID})
	t.Cleanup(func() { _ = c.Close() })
	late, early := newScriptedConn(), newScriptedConn()
	entered, release := heldDial(c, late)
	done := make(chan error, 1)
	go func() { done <- c.Connect(context.Background()) }()
	<-entered
	// The second Connect dials and installs while the first is still dialling.
	c2dial := c.dial
	c.dial = func(context.Context, string, string) (net.Conn, error) { return early, nil }
	if err := c.Connect(context.Background()); err != nil {
		t.Fatal(err)
	}
	c.dial = c2dial
	close(release)
	if err := result(t, done); err != nil {
		t.Fatalf("losing Connect: %v", err)
	}
	if !late.isClosed() || early.isClosed() || !c.IsConnected() {
		t.Fatalf("want the first installed socket kept: late closed=%v early closed=%v", late.isClosed(), early.isClosed())
	}
}

func TestTimeoutAloneIsNoContextError(t *testing.T) {
	conn := newScriptedConn()
	c := newScriptedClient(t, conn)
	// The device misses Config.Timeout: the forced deadline stands in for
	// the socket's own expiry.
	done := parkedRead(context.Background(), t, c, conn)
	_ = conn.SetDeadline(time.Now())
	err := result(t, done)
	if !errors.Is(err, os.ErrDeadlineExceeded) {
		t.Fatalf("device timeout: want os.ErrDeadlineExceeded, got %v", err)
	}
	if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) || errors.Is(err, ErrNotConnected) {
		t.Fatalf("device timeout misreported: %v", err)
	}
}

// The write side of the poison contract: a socket that refuses the
// deadline or the request is torn down like one that fails a read.
func TestSetDeadlineFailurePoisons(t *testing.T) {
	conn := newScriptedConn()
	conn.failSetDeadline = errors.New("set deadline refused")
	c := newScriptedClient(t, conn)
	_, err := c.ReadHoldingRegisters(context.Background(), 11000, 1)
	if !errors.Is(err, conn.failSetDeadline) {
		t.Fatalf("want the SetDeadline error, got %v", err)
	}
	if !conn.isClosed() {
		t.Fatal("socket left open after a failed SetDeadline")
	}
	requireNextCallNotConnected(t, c)
}

func TestWriteFailurePoisons(t *testing.T) {
	conn := newScriptedConn()
	conn.failWrite = errors.New("broken pipe")
	c := newScriptedClient(t, conn)
	err := c.WriteSingleRegister(context.Background(), 52000, 1)
	if !errors.Is(err, conn.failWrite) {
		t.Fatalf("want the write error, got %v", err)
	}
	if !conn.isClosed() {
		t.Fatal("socket left open after a failed write")
	}
	requireNextCallNotConnected(t, c)
}

// A call waiting for the transaction slot honours its own context: it does
// not wait for the call ahead of it to finish.
func TestQueuedCallHonoursItsContext(t *testing.T) {
	conn := newScriptedConn()
	c := newScriptedClient(t, conn)
	done := parkedRead(context.Background(), t, c, conn) // the device holds its answer

	ctx, cancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
	defer cancel()
	start := time.Now()
	_, err := c.ReadHoldingRegisters(ctx, 11000, 1)
	if d := time.Since(start); d > lifecycleBound {
		t.Fatalf("queued call with a 100 ms deadline returned after %s (err=%v)", d, err)
	}
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("queued call: want context.DeadlineExceeded, got %v", err)
	}

	// A cancelled queued call reports its cancel and leaves the call on the
	// wire untouched.
	cctx, ccancel := context.WithCancel(context.Background())
	queued := make(chan error, 1)
	go func() {
		_, err := c.ReadHoldingRegisters(cctx, 11000, 1)
		queued <- err
	}()
	ccancel()
	if err := result(t, queued); !errors.Is(err, context.Canceled) {
		t.Fatalf("cancelled queued call: want context.Canceled, got %v", err)
	}
	if !c.IsConnected() {
		t.Fatal("a queued call that never reached the wire poisoned the connection")
	}
	_ = c.Close()
	<-done
}

// Connect on a connected client returns at once, even while a transaction
// holds the slot.
func TestConnectDoesNotWaitForTransaction(t *testing.T) {
	conn := newScriptedConn()
	c := newScriptedClient(t, conn)
	done := parkedRead(context.Background(), t, c, conn)

	ctx, cancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
	defer cancel()
	start := time.Now()
	err := c.Connect(ctx)
	if d := time.Since(start); d > lifecycleBound {
		t.Fatalf("Connect on a connected client waited %s behind a transaction (err=%v)", d, err)
	}
	if err != nil {
		t.Fatalf("Connect on a connected client: %v", err)
	}
	_ = c.Close()
	<-done
}

// deadlineOnly reports deadline d but is never done: it models the window
// between a context's deadline and its own timer marking it done.
type deadlineOnly struct {
	context.Context //nolint:containedctx // test stand-in for a context
	d               time.Time
}

func (c deadlineOnly) Deadline() (time.Time, bool) { return c.d, true }

// A context whose deadline has passed while it is not done yet must not
// reach the socket: the call wrote nothing, so the connection stays up.
func TestPastContextDeadlineDoesNotPoison(t *testing.T) {
	conn := newScriptedConn()
	c := newScriptedClient(t, conn)
	ctx := deadlineOnly{context.Background(), time.Now().Add(-time.Millisecond)}
	_, err := c.ReadHoldingRegisters(ctx, 11000, 1)
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("past deadline: want context.DeadlineExceeded, got %v", err)
	}
	if !c.IsConnected() || conn.isClosed() {
		t.Fatalf("a call that wrote nothing poisoned the connection: %v", err)
	}
	if got := conn.servedBytes(); got != 0 {
		t.Fatalf("past deadline reached the wire: %d bytes served", got)
	}
	requireConnectionInSync(t, c)
}

// When the context's deadline, not Config.Timeout, is the socket deadline,
// a socket that expires before the context's own timer fires is still the
// caller's deadline (failLocked's ctxBound case). deadlineOnly is never
// done, so only that case can name the class.
func TestSocketDeadlineFromContextReportsDeadlineExceeded(t *testing.T) {
	conn := newScriptedConn()
	conn.honourDeadline = true
	conn.setDelay(lifecycleDeviceDelay)
	c := newScriptedClient(t, conn)
	ctx := deadlineOnly{context.Background(), time.Now().Add(50 * time.Millisecond)}
	start := time.Now()
	_, err := c.ReadHoldingRegisters(ctx, 11000, 1)
	if d := time.Since(start); d > lifecycleBound {
		t.Fatalf("socket deadline not honoured: %s", d)
	}
	if !errors.Is(err, context.DeadlineExceeded) || !errors.Is(err, os.ErrDeadlineExceeded) {
		t.Fatalf("socket deadline set by the context: want context.DeadlineExceeded and the i/o cause, got %v", err)
	}
	requireNextCallNotConnected(t, c)
}

// A dial timeout is classed by who owned the deadline, whatever shape net
// gives it: Config.Timeout alone is os.ErrDeadlineExceeded only, a tighter
// context deadline is context.DeadlineExceeded (decision 15).
func TestConnectTimeoutClassedByDeadlineOwner(t *testing.T) {
	shapes := map[string]error{
		"context shape": &net.OpError{Op: "dial", Net: "tcp", Err: context.DeadlineExceeded},
		"poll shape":    &net.OpError{Op: "dial", Net: "tcp", Err: os.ErrDeadlineExceeded},
	}
	for name, dialErr := range shapes {
		t.Run(name, func(t *testing.T) {
			c := New(Config{Host: "127.0.0.1", Port: 1, UnitID: testUnitID, Timeout: 50 * time.Millisecond})
			c.dial = func(context.Context, string, string) (net.Conn, error) { return nil, dialErr }

			err := c.Connect(context.Background())
			if errors.Is(err, context.DeadlineExceeded) || !errors.Is(err, os.ErrDeadlineExceeded) {
				t.Errorf("Config.Timeout alone: want os.ErrDeadlineExceeded only, got %v", err)
			}

			ctx, cancel := context.WithTimeout(context.Background(), 10*time.Millisecond)
			defer cancel()
			err = c.Connect(ctx)
			if !errors.Is(err, context.DeadlineExceeded) {
				t.Errorf("context deadline: want context.DeadlineExceeded, got %v", err)
			}
		})
	}

	// Not a timeout: the dial error stays wrapped as is.
	c := New(Config{Host: "127.0.0.1", Port: 1, UnitID: testUnitID})
	refused := &net.OpError{Op: "dial", Net: "tcp", Err: errors.New("connection refused")}
	c.dial = func(context.Context, string, string) (net.Conn, error) { return nil, refused }
	if err := c.Connect(context.Background()); !errors.Is(err, refused) {
		t.Errorf("refused dial: want the dial error wrapped, got %v", err)
	}
}

// A Close that lands after the dial returned but before Connect installed
// the socket (Connect waiting for the slot) discards the socket too.
func TestCloseBetweenDialAndInstallDiscardsSocket(t *testing.T) {
	c := New(Config{Host: "127.0.0.1", Port: 1, UnitID: testUnitID})
	conn := newScriptedConn()
	dialled := make(chan struct{})
	c.dial = func(context.Context, string, string) (net.Conn, error) {
		close(dialled)
		return conn, nil
	}
	c.lockSlot() // Connect must wait for the slot to install
	done := make(chan error, 1)
	go func() { done <- c.Connect(context.Background()) }()
	<-dialled
	// Let Connect pass its first epoch check and wait for the slot; if it
	// has not yet, that check catches the Close instead, with the same
	// outcome.
	time.Sleep(20 * time.Millisecond)
	// Taken before Close starts: read afterwards it may already be the
	// fresh epoch Close installs, which nothing ever cancels.
	old := currentEpoch(c)
	closed := make(chan error, 1)
	go func() { closed <- c.Close() }()
	waitEpochCancelled(old, t)
	c.unlockSlot()
	if err := result(t, done); !errors.Is(err, ErrNotConnected) {
		t.Fatalf("Connect overtaken by Close: want ErrNotConnected, got %v", err)
	}
	if err := result(t, closed); err != nil {
		t.Fatalf("Close: %v", err)
	}
	if c.IsConnected() || !conn.isClosed() {
		t.Fatalf("socket installed across Close: connected=%v closed=%v", c.IsConnected(), conn.isClosed())
	}
}

// TestCloseDuringInstallDiscardsSocket pins the window after Connect's last
// epoch check: Close cancels the epoch and swaps the (still empty) active
// view away before Connect installs its socket. Close must still win —
// Connect reports ErrNotConnected and the socket is closed, not left
// installed after Close returned (MB-P2-conc-01).
func TestCloseDuringInstallDiscardsSocket(t *testing.T) {
	c := New(Config{Host: "127.0.0.1", Port: 1, UnitID: testUnitID})
	conn := newScriptedConn()
	c.dial = func(context.Context, string, string) (net.Conn, error) { return conn, nil }
	retired := make(chan struct{})
	var once sync.Once
	c.afterRetire = func() { once.Do(func() { close(retired) }) }
	closed := make(chan error, 1)
	c.beforeInstall = func() {
		go func() { closed <- c.Close() }()
		<-retired // Close has cancelled the epoch and swapped active
	}
	if err := c.Connect(context.Background()); !errors.Is(err, ErrNotConnected) {
		t.Fatalf("Connect overtaken by Close at install: want ErrNotConnected, got %v", err)
	}
	if err := result(t, closed); err != nil {
		t.Fatalf("Close: %v", err)
	}
	if c.IsConnected() || !conn.isClosed() {
		t.Fatalf("socket left installed after Close: connected=%v closed=%v", c.IsConnected(), conn.isClosed())
	}
}

// currentEpoch is the client's epoch at the time of the call.
func currentEpoch(c *Client) context.Context {
	c.epochMu.Lock()
	defer c.epochMu.Unlock()
	return c.epoch
}

// waitEpochCancelled waits until Close has cancelled the epoch old, taken
// with currentEpoch before Close started.
func waitEpochCancelled(old context.Context, t *testing.T) { //nolint:thelper // revive wants the context first
	t.Helper()
	select {
	case <-old.Done():
	case <-time.After(lifecycleBound):
		t.Fatal("Close did not cancel the epoch")
	}
}

// A Connect whose context ends while it waits for the slot to install the
// socket gives up with its context's error and closes the socket.
func TestConnectContextEndsWhileWaitingForSlot(t *testing.T) {
	c := New(Config{Host: "127.0.0.1", Port: 1, UnitID: testUnitID})
	conn := newScriptedConn()
	c.dial = func(context.Context, string, string) (net.Conn, error) { return conn, nil }
	c.lockSlot()
	defer c.unlockSlot()
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Millisecond)
	defer cancel()
	err := c.Connect(ctx)
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("want context.DeadlineExceeded, got %v", err)
	}
	// MB-P1-err-150: one "modbus:" prefix, not one per wrapping layer.
	if n := strings.Count(err.Error(), "modbus:"); n != 1 {
		t.Errorf("error %q carries %d \"modbus:\" prefixes, want 1", err, n)
	}
	if c.IsConnected() || !conn.isClosed() {
		t.Fatalf("socket kept: connected=%v closed=%v", c.IsConnected(), conn.isClosed())
	}
}
