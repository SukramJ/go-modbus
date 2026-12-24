// SPDX-License-Identifier: MIT
// Copyright (C) 2026 The go-modbus Authors.

package modbus

import (
	"context"
	"errors"
	"log/slog"
	"net"
	"sync"
	"testing"
	"time"
)

// Interruptions of FuzzClientInterrupted.
const (
	interruptCancel   byte = iota // the caller cancels its context
	interruptDeadline             // the caller's context deadline expires
	interruptClose                // Close is called
	interruptKinds
)

// manualDeadline is a context with a deadline that the test, not a timer,
// expires: Deadline reports a time inside Config.Timeout (so it is the
// socket deadline), Done closes when expire is called.
type manualDeadline struct {
	context.Context //nolint:containedctx // test stand-in for a context
	d               time.Time
	done            chan struct{}
	once            sync.Once
}

func newManualDeadline(d time.Time) *manualDeadline {
	return &manualDeadline{Context: context.Background(), d: d, done: make(chan struct{})}
}

func (m *manualDeadline) Deadline() (time.Time, bool) { return m.d, true }
func (m *manualDeadline) Done() <-chan struct{}       { return m.done }
func (m *manualDeadline) expire()                     { m.once.Do(func() { close(m.done) }) }

func (m *manualDeadline) Err() error {
	select {
	case <-m.done:
		return context.DeadlineExceeded
	default:
		return nil
	}
}

// FuzzClientInterrupted interrupts a transaction at a fuzzer-chosen read
// (the device drips one byte per Read) by a cancel, a context deadline or
// Close, optionally while a second caller with its own short deadline
// waits for the slot. Invariants:
//
//   - the interrupted call reports who ended it: context.Canceled,
//     context.DeadlineExceeded or ErrNotConnected, and no other of the
//     three; the connection is poisoned;
//   - a waiting second caller returns with its own context's error while
//     the first call is still on the wire, without writing a frame;
//   - Close returns, and the client is disconnected afterwards.
func FuzzClientInterrupted(f *testing.F) {
	for kind := range interruptKinds {
		f.Add(kind, byte(0), uint16(1), false)
		f.Add(kind, byte(7), uint16(2), true)
		f.Add(kind, byte(255), uint16(125), true)
	}
	f.Fuzz(func(t *testing.T, kind, at byte, count uint16, second bool) {
		kind %= interruptKinds
		count = 1 + count%125
		reads := 7 + 2 + 2*int(count) // one byte per Read
		at = byte(int(at) % reads)

		conn := newScriptedConn()
		conn.chunk = 1
		c := New(Config{
			Host: "127.0.0.1", Port: 1, UnitID: testUnitID,
			Timeout: time.Minute, Logger: slog.New(slog.DiscardHandler),
		})
		c.lockSlot()
		c.setConnLocked(conn)
		c.unlockSlot()

		var ctx context.Context
		var interrupt func()
		closed := make(chan error, 1)
		switch kind {
		case interruptCancel:
			cctx, cancel := context.WithCancel(context.Background())
			ctx, interrupt = cctx, cancel
		case interruptDeadline:
			m := newManualDeadline(time.Now().Add(time.Minute / 2))
			ctx, interrupt = m, m.expire
		default:
			ctx = context.Background()
			interrupt = func() { go func() { closed <- c.Close() }() }
		}

		var secondErr error
		conn.beforeRead = func(n int) {
			if n != int(at) {
				return
			}
			if second {
				before := conn.writeCount()
				sctx, cancel := context.WithTimeout(context.Background(), time.Millisecond)
				defer cancel()
				out := make(chan error, 1)
				go func() {
					_, err := c.ReadHoldingRegisters(sctx, 11000, 1)
					out <- err
				}()
				select {
				case secondErr = <-out:
				case <-time.After(fuzzTxnTimeout):
					t.Error("queued caller ignored its deadline")
				}
				if n := conn.writeCount() - before; n != 0 {
					t.Errorf("queued caller wrote %d frame(s) while the first call held the wire", n)
				}
			}
			conn.mu.Lock()
			expiredCh, closedCh := conn.expiredCh, conn.closedCh
			conn.mu.Unlock()
			interrupt()
			// Wait until the interruption reached the socket, so this Read
			// sees it.
			select {
			case <-expiredCh:
			case <-closedCh:
			case <-time.After(fuzzTxnTimeout):
				t.Error("interruption never reached the socket")
			}
		}

		out := fuzzRun(ctx, t, c, true, 0, count)
		if second {
			if !errors.Is(secondErr, context.DeadlineExceeded) || errors.Is(secondErr, ErrNotConnected) {
				t.Fatalf("queued caller: want its own context.DeadlineExceeded, got %v", secondErr)
			}
		}
		want := []error{context.Canceled, context.DeadlineExceeded, ErrNotConnected}[kind]
		for i, other := range []error{context.Canceled, context.DeadlineExceeded, ErrNotConnected} {
			if errors.Is(out.err, other) != (i == int(kind)) {
				t.Fatalf("interrupt %d at read %d: want %v only, got %v", kind, at, want, out.err)
			}
		}
		if out.regs != nil || c.IsConnected() {
			t.Fatalf("interrupted call: regs=%v connected=%v", out.regs, c.IsConnected())
		}
		if kind == interruptClose {
			select {
			case err := <-closed:
				if err != nil && !errors.Is(err, net.ErrClosed) {
					t.Fatalf("Close: %v", err)
				}
			case <-time.After(fuzzTxnTimeout):
				t.Fatal("Close did not return")
			}
		}
		_ = c.Close()
	})
}
