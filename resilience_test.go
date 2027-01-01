// SPDX-License-Identifier: MIT
// Copyright (C) 2026 The go-modbus Authors.

package modbus

import (
	"context"
	"errors"
	"io"
	"net"
	"os"
	"testing"
	"time"
)

// silentServer accepts one connection, reads one request of 12 bytes, never
// answers, and reports how the connection ended.
func silentServer(t *testing.T) (cfg Config, ended <-chan error) {
	t.Helper()
	l, err := (&net.ListenConfig{}).Listen(t.Context(), "tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = l.Close() })
	end := make(chan error, 1)
	go func() {
		conn, err := l.Accept()
		if err != nil {
			end <- err
			return
		}
		defer func() { _ = conn.Close() }()
		if _, err := io.ReadFull(conn, make([]byte, 12)); err != nil {
			end <- err
			return
		}
		_ = conn.SetReadDeadline(time.Now().Add(2 * time.Second))
		_, err = conn.Read(make([]byte, 1))
		end <- err
	}()
	addr := l.Addr().(*net.TCPAddr)
	return Config{Host: "127.0.0.1", Port: addr.Port, UnitID: 1, Timeout: 100 * time.Millisecond}, end
}

// A write without an answer may still sit in the kernel's buffer. Closed
// normally, the kernel goes on sending it, and it can reach the device after a
// newer write on the next connection.
func TestUnansweredWriteAbortsTheConnection(t *testing.T) {
	t.Parallel()
	cfg, end := silentServer(t)
	c := New(cfg)
	if err := c.Connect(t.Context()); err != nil {
		t.Fatal(err)
	}
	if err := c.WriteSingleRegister(context.Background(), 5004, 16000); !errors.Is(err, os.ErrDeadlineExceeded) {
		t.Fatalf("write = %v", err)
	}
	if err := <-end; err == nil || errors.Is(err, io.EOF) || errors.Is(err, os.ErrDeadlineExceeded) {
		t.Errorf("the connection ended with %v, want a reset", err)
	}
}

// Close during a write resets too; an unanswered read and an idle connection
// end in order.
func TestOnlyAWriteAbortsTheConnection(t *testing.T) {
	t.Parallel()
	cfg, end := silentServer(t)
	c := New(cfg)
	if err := c.Connect(t.Context()); err != nil {
		t.Fatal(err)
	}
	if _, err := c.ReadHoldingRegisters(t.Context(), 5004, 1); !errors.Is(err, os.ErrDeadlineExceeded) {
		t.Fatalf("read = %v", err)
	}
	if err := <-end; !errors.Is(err, io.EOF) {
		t.Errorf("after a read the connection ended with %v, want EOF", err)
	}

	cfg, end = silentServer(t)
	cfg.Timeout = 5 * time.Second
	sent := make(chan struct{})
	c = New(cfg)
	if err := c.Connect(t.Context()); err != nil {
		t.Fatal(err)
	}
	go func() {
		defer close(sent)
		_ = c.WriteSingleRegister(context.Background(), 5004, 16000)
	}()
	time.Sleep(50 * time.Millisecond) // the server has the request
	_ = c.Close()
	<-sent
	if err := <-end; err == nil || errors.Is(err, io.EOF) || errors.Is(err, os.ErrDeadlineExceeded) {
		t.Errorf("after Close during a write the connection ended with %v, want a reset", err)
	}
}

// An answered write leaves a connection that closes in order.
func TestAnsweredWriteClosesInOrder(t *testing.T) {
	t.Parallel()
	conn := &lingerConn{scriptedConn: newScriptedConn()}
	conn.reply = func(req []byte) []byte { return req }
	c := newScriptedClient(t, conn.scriptedConn)
	c.lockSlot()
	c.setConnLocked(conn)
	c.unlockSlot()
	if err := c.WriteSingleRegister(t.Context(), 1, 2); err != nil {
		t.Fatal(err)
	}
	if len(conn.set) != 2 || conn.set[0] != 0 || conn.set[1] != -1 {
		t.Errorf("SetLinger calls %v, want 0 then -1", conn.set)
	}
}

type lingerConn struct {
	*scriptedConn
	set []int
}

func (l *lingerConn) SetLinger(sec int) error { l.set = append(l.set, sec); return nil }

func TestPanickingObserverKeepsTheResult(t *testing.T) {
	t.Parallel()
	conn := newScriptedConn()
	c := newScriptedClient(t, conn)
	c.cfg.Observer = func(Event) { panic("observer bug") }
	if regs, err := c.ReadHoldingRegisters(t.Context(), 0, 1); err != nil || len(regs) != 1 {
		t.Errorf("read = %v, %v", regs, err)
	}
	if err := c.Close(); err != nil {
		t.Error(err)
	}
}

func TestConnectRefusesAnEndedContext(t *testing.T) {
	t.Parallel()
	conn := newScriptedConn()
	c := New(Config{Host: "127.0.0.1", Port: 1, UnitID: testUnitID})
	ctx, cancel := context.WithCancel(t.Context())
	c.dial = func(context.Context, string, string) (net.Conn, error) { cancel(); return conn, nil }
	if err := c.Connect(ctx); !errors.Is(err, context.Canceled) {
		t.Errorf("Connect = %v", err)
	}
	if c.IsConnected() || !conn.isClosed() {
		t.Error("the socket was kept")
	}
}

// Close returns although another goroutine has reconnected and reads.
func TestCloseDoesNotWaitForANewerConnection(t *testing.T) {
	t.Parallel()
	c := newScriptedClient(t, newScriptedConn())
	next := newScriptedConn()
	c.dial = func(context.Context, string, string) (net.Conn, error) { return next, nil }
	var read <-chan error
	c.afterRetire = func() {
		c.afterRetire = nil
		if err := c.Connect(context.Background()); err != nil {
			t.Error(err)
		}
		read = parkedRead(context.Background(), t, c, next)
	}
	closed := make(chan error, 1)
	go func() { closed <- c.Close() }()
	if err := result(t, closed); err != nil {
		t.Error(err)
	}
	_ = c.Close()
	_ = result(t, read)
}

// The loss carries its own time, so that a host can put it before the
// reconnect that overtook its report.
func TestDisconnectedCarriesTheTimeOfTheLoss(t *testing.T) {
	t.Parallel()
	conn := newScriptedConn()
	conn.failWrite = net.ErrClosed
	c := newScriptedClient(t, conn)
	c.dial = func(context.Context, string, string) (net.Conn, error) { return newScriptedConn(), nil }
	var lost, connected time.Time
	c.cfg.Observer = func(ev Event) {
		switch ev.Kind {
		case EventRequest: // another caller reconnects before the loss is reported
			if err := c.Connect(context.Background()); err != nil {
				t.Error(err)
			}
		case EventConnected:
			connected = ev.Start
		case EventConnectFailed:
		case EventDisconnected:
			lost = ev.Start
		}
	}
	_, _ = c.ReadHoldingRegisters(t.Context(), 0, 1)
	if lost.IsZero() || connected.IsZero() || lost.After(connected) {
		t.Errorf("lost at %v, connected at %v", lost, connected)
	}
}
