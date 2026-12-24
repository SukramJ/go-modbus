// SPDX-License-Identifier: MIT
// Copyright (C) 2026 The go-modbus Authors.

package modbus

import (
	"context"
	"errors"
	"fmt"
	"os"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"sukramj.dev/go-modbus/modbustest"
	"sukramj.dev/go-modbus/protocol"
)

// recorder collects the events a Client reports.
type recorder struct {
	mu     sync.Mutex
	events []Event
}

func (r *recorder) observe(ev Event) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.events = append(r.events, ev)
}

func (r *recorder) take() []Event {
	r.mu.Lock()
	defer r.mu.Unlock()
	out := r.events
	r.events = nil
	return out
}

func (r *recorder) kinds() []EventKind {
	evs := r.take()
	ks := make([]EventKind, 0, len(evs))
	for _, ev := range evs {
		ks = append(ks, ev.Kind)
	}
	return ks
}

func observedClient(t *testing.T, srv *modbustest.Server) (*Client, *recorder) {
	t.Helper()
	rec := &recorder{}
	c := New(Config{
		Host:     srv.Host(),
		Port:     srv.Port(),
		UnitID:   testUnitID,
		Timeout:  300 * time.Millisecond,
		Observer: rec.observe,
	})
	t.Cleanup(func() { _ = c.Close() })
	return c, rec
}

func requireKinds(t *testing.T, got []EventKind, want ...EventKind) {
	t.Helper()
	if !slices.Equal(got, want) {
		t.Fatalf("events %v, want %v", got, want)
	}
}

func TestObserverRequestEvents(t *testing.T) {
	bank := modbustest.NewBank().Set(100, 7).Set(101, 8)
	srv := modbustest.NewServer(t, bank.Handle)
	c, rec := observedClient(t, srv)
	ctx := context.Background()

	if err := c.Connect(ctx); err != nil {
		t.Fatal(err)
	}
	if err := c.Connect(ctx); err != nil { // already connected: no event
		t.Fatal(err)
	}
	evs := rec.take()
	if len(evs) != 1 || evs[0].Kind != EventConnected || evs[0].Err != nil ||
		evs[0].Addr != srv.Addr() || evs[0].Start.IsZero() {
		t.Fatalf("connect events %+v", evs)
	}

	if _, err := c.ReadHoldingRegisters(ctx, 100, 2); err != nil {
		t.Fatal(err)
	}
	if err := c.WriteSingleRegister(ctx, 101, 4711); err != nil {
		t.Fatal(err)
	}
	evs = rec.take()
	if len(evs) != 2 {
		t.Fatalf("got %d events, want 2: %+v", len(evs), evs)
	}
	rd, wr := evs[0], evs[1]
	if rd.Kind != EventRequest || rd.Function != protocol.FCReadHoldingRegisters ||
		rd.Address != 100 || rd.Quantity != 2 || rd.UnitID != testUnitID ||
		rd.TransactionID == 0 || !rd.Sent || rd.Err != nil || rd.Exception != 0 || rd.Duration < 0 {
		t.Fatalf("read event %+v", rd)
	}
	if wr.Function != protocol.FCWriteSingleRegister || wr.Address != 101 || wr.Quantity != 1 ||
		wr.TransactionID == rd.TransactionID || !wr.Sent || wr.Err != nil {
		t.Fatalf("write event %+v", wr)
	}
	// The written value appears nowhere in the event.
	if strings.Contains(fmt.Sprintf("%+v", wr), "4711") {
		t.Fatalf("write event carries the value: %+v", wr)
	}

	if err := c.Close(); err != nil {
		t.Fatal(err)
	}
	_ = c.Close() // already closed: no event
	evs = rec.take()
	if len(evs) != 1 || evs[0].Kind != EventDisconnected || evs[0].Err != nil {
		t.Fatalf("close events %+v", evs)
	}
}

func TestObserverException(t *testing.T) {
	srv := modbustest.NewServer(t, func([]byte) ([]byte, *protocol.ExceptionError) {
		return nil, &protocol.ExceptionError{
			Function: protocol.FCReadHoldingRegisters, ExceptionCode: protocol.ExceptionIllegalDataAddress,
		}
	})
	c, rec := observedClient(t, srv)
	ctx := context.Background()
	if err := c.Connect(ctx); err != nil {
		t.Fatal(err)
	}
	rec.take()
	_, err := c.ReadHoldingRegisters(ctx, 9, 1)
	evs := rec.take()
	if len(evs) != 1 || evs[0].Exception != protocol.ExceptionIllegalDataAddress ||
		!errors.Is(evs[0].Err, err) || !evs[0].Sent {
		t.Fatalf("events %+v (err %v)", evs, err)
	}
}

// A transaction that poisons the connection is followed by a
// disconnected event carrying the same cause.
func TestObserverPoisonedConnection(t *testing.T) {
	srv := modbustest.NewServer(t, modbustest.NewBank().Set(0, 1).Handle).
		WithMutator(func(frame []byte) []byte {
			frame[6]++ // unit id
			return frame
		})
	c, rec := observedClient(t, srv)
	ctx := context.Background()
	if err := c.Connect(ctx); err != nil {
		t.Fatal(err)
	}
	rec.take()
	_, err := c.ReadHoldingRegisters(ctx, 0, 1)
	if !errors.Is(err, ErrUnitMismatch) {
		t.Fatalf("err %v", err)
	}
	evs := rec.take()
	if len(evs) != 2 || evs[0].Kind != EventRequest || evs[1].Kind != EventDisconnected ||
		!errors.Is(evs[0].Err, ErrUnitMismatch) || !errors.Is(evs[1].Err, ErrUnitMismatch) {
		t.Fatalf("events %+v", evs)
	}

	// The next call fails before the wire: no id, not sent, no second drop.
	_, err = c.ReadHoldingRegisters(ctx, 0, 1)
	if !errors.Is(err, ErrNotConnected) {
		t.Fatalf("err %v", err)
	}
	evs = rec.take()
	if len(evs) != 1 || evs[0].TransactionID != 0 || evs[0].Sent {
		t.Fatalf("events %+v", evs)
	}
	// Close after the poison retires nothing: no event.
	_ = c.Close()
	requireKinds(t, rec.kinds())
}

func TestObserverTimeout(t *testing.T) {
	srv := modbustest.NewServer(t, modbustest.NewBank().Set(0, 1).Handle).WithDelay(time.Second)
	c, rec := observedClient(t, srv)
	ctx := context.Background()
	if err := c.Connect(ctx); err != nil {
		t.Fatal(err)
	}
	rec.take()
	if err := c.WriteSingleRegister(ctx, 0, 2); !errors.Is(err, os.ErrDeadlineExceeded) {
		t.Fatalf("err %v", err)
	}
	evs := rec.take()
	if len(evs) != 2 || !evs[0].Sent || !errors.Is(evs[0].Err, os.ErrDeadlineExceeded) ||
		evs[1].Kind != EventDisconnected {
		t.Fatalf("events %+v", evs)
	}
}

func TestObserverConnectFailed(t *testing.T) {
	rec := &recorder{}
	c := New(Config{Host: "", Port: 502, Observer: rec.observe})
	err := c.Connect(context.Background())
	evs := rec.take()
	if len(evs) != 1 || evs[0].Kind != EventConnectFailed || !errors.Is(evs[0].Err, ErrInvalidConfig) ||
		!errors.Is(err, ErrInvalidConfig) {
		t.Fatalf("events %+v (err %v)", evs, err)
	}

	srv := modbustest.NewServer(t, modbustest.NewBank().Handle)
	addr := srv.Port()
	srv.Close()
	c = New(Config{Host: "127.0.0.1", Port: addr, Timeout: 300 * time.Millisecond, Observer: rec.observe})
	if err := c.Connect(context.Background()); err == nil {
		t.Fatal("connect to a closed port succeeded")
	}
	requireKinds(t, rec.kinds(), EventConnectFailed)
}

// A refused request (codec) is reported without touching the wire.
func TestObserverCodecRefusal(t *testing.T) {
	srv := modbustest.NewServer(t, modbustest.NewBank().Handle)
	c, rec := observedClient(t, srv)
	ctx := context.Background()
	if err := c.Connect(ctx); err != nil {
		t.Fatal(err)
	}
	rec.take()
	_, err := c.ReadHoldingRegisters(ctx, 65535, 2)
	evs := rec.take()
	if !errors.Is(err, protocol.ErrAddressOutOfRange) || len(evs) != 1 ||
		evs[0].Sent || evs[0].TransactionID != 0 || evs[0].Quantity != 2 {
		t.Fatalf("events %+v (err %v)", evs, err)
	}
	if srv.Requests() != 0 {
		t.Fatalf("device saw %d requests", srv.Requests())
	}
}

// The observer runs after the slot is released, so it may call back.
func TestObserverMayCallBack(t *testing.T) {
	srv := modbustest.NewServer(t, modbustest.NewBank().Set(0, 1).Handle)
	var c *Client
	var nested atomic.Bool
	connected := make(chan bool, 1)
	c = New(Config{
		Host: srv.Host(), Port: srv.Port(), UnitID: testUnitID, Timeout: time.Second,
		Observer: func(ev Event) {
			if ev.Kind == EventRequest && nested.CompareAndSwap(false, true) {
				_, err := c.ReadHoldingRegisters(context.Background(), 0, 1)
				connected <- err == nil
			}
		},
	})
	t.Cleanup(func() { _ = c.Close() })
	ctx := context.Background()
	if err := c.Connect(ctx); err != nil {
		t.Fatal(err)
	}
	done := make(chan struct{})
	go func() {
		defer close(done)
		_, _ = c.ReadHoldingRegisters(ctx, 0, 1)
	}()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("observer callback deadlocked")
	}
	if !<-connected {
		t.Fatal("nested read failed")
	}
}

func TestEventKindString(t *testing.T) {
	for k, want := range map[EventKind]string{
		EventRequest: "request", EventConnected: "connected", EventConnectFailed: "connect_failed",
		EventDisconnected: "disconnected", 0: "unknown",
	} {
		if got := k.String(); got != want {
			t.Errorf("%d: %q, want %q", k, got, want)
		}
	}
}
