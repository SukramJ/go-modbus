// SPDX-License-Identifier: MIT
// Copyright (C) 2026 The go-modbus Authors.

package modbustest_test

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	"sukramj.dev/go-modbus"
	"sukramj.dev/go-modbus/modbustest"
	"sukramj.dev/go-modbus/protocol"
)

// closeBound is how long Server.Close may take; it fails the test, it is
// never waited for.
const closeBound = 2 * time.Second

// closeWithin runs srv.Close and fails if it has not returned in time.
func closeWithin(t *testing.T, srv *modbustest.Server) {
	t.Helper()
	done := make(chan struct{})
	go func() { srv.Close(); close(done) }()
	select {
	case <-done:
	case <-time.After(closeBound):
		t.Fatalf("Server.Close still blocked after %s", closeBound)
	}
}

func TestServerCloseClosesOpenConnections(t *testing.T) {
	t.Parallel()
	srv := modbustest.NewServer(t, modbustest.NewBank().Set(0, 1).Handle)
	// No t.Cleanup for the client: a consumer test that never closes its
	// client is exactly the case under test.
	c := modbus.New(modbus.Config{Host: srv.Host(), Port: srv.Port(), UnitID: 255, Timeout: time.Second})
	defer func() { _ = c.Close() }()
	if err := c.Connect(t.Context()); err != nil {
		t.Fatal(err)
	}
	if _, err := c.ReadHoldingRegisters(t.Context(), 0, 1); err != nil {
		t.Fatal(err) // the server has accepted and is serving the connection
	}
	closeWithin(t, srv)
	if _, err := c.ReadHoldingRegisters(t.Context(), 0, 1); err == nil {
		t.Fatal("connection still served after Server.Close")
	}
}

func TestServerCloseInterruptsDelay(t *testing.T) {
	t.Parallel()
	srv := modbustest.NewServer(t, modbustest.NewBank().Set(0, 1).Handle).WithDelay(time.Hour)
	c := modbus.New(modbus.Config{Host: srv.Host(), Port: srv.Port(), UnitID: 255, Timeout: time.Hour})
	defer func() { _ = c.Close() }()
	if err := c.Connect(t.Context()); err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() {
		_, err := c.ReadHoldingRegisters(context.Background(), 0, 1)
		done <- err
	}()
	giveUp := time.Now().Add(closeBound)
	for srv.Requests() == 0 { // the request is being held back
		if time.Now().After(giveUp) {
			t.Fatal("request never reached the server")
		}
		time.Sleep(time.Millisecond)
	}
	closeWithin(t, srv)
	select {
	case err := <-done:
		if err == nil {
			t.Fatal("held-back request answered after Server.Close")
		}
	case <-time.After(closeBound):
		t.Fatal("client still waiting after Server.Close")
	}
}

// recordTB captures Errorf so a test can see what the server reports to
// the consumer's test; everything else goes to the real test.
type recordTB struct {
	testing.TB
	mu   sync.Mutex
	errs []string
}

func (r *recordTB) Errorf(format string, args ...any) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.errs = append(r.errs, fmt.Sprintf(format, args...))
}

func (r *recordTB) recorded() []string {
	r.mu.Lock()
	defer r.mu.Unlock()
	return append([]string(nil), r.errs...)
}

func TestServerReportsOversizeHandlerPDU(t *testing.T) {
	t.Parallel()
	rec := &recordTB{TB: t}
	srv := modbustest.NewServer(rec, func([]byte) ([]byte, *protocol.ExceptionError) {
		return make([]byte, protocol.MaxPDULen+1), nil
	})
	c := dial(t, srv)
	if _, err := c.ReadHoldingRegisters(t.Context(), 0, 1); err == nil {
		t.Fatal("oversize handler PDU produced an answer")
	}
	srv.Close()
	if errs := rec.recorded(); len(errs) != 1 {
		t.Fatalf("server reported %q, want one error about the handler's PDU", errs)
	}
}

// rawExchange writes b on a fresh connection and returns what the server
// sends back before it closes the connection.
func rawExchange(t *testing.T, srv *modbustest.Server, b []byte) []byte {
	t.Helper()
	var d net.Dialer
	conn, err := d.DialContext(t.Context(), "tcp", srv.Addr())
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = conn.Close() }()
	_ = conn.SetDeadline(time.Now().Add(closeBound))
	if _, err := conn.Write(b); err != nil {
		t.Fatal(err)
	}
	if tc, ok := conn.(*net.TCPConn); ok {
		_ = tc.CloseWrite()
	}
	got, err := io.ReadAll(conn)
	if err != nil && !errors.Is(err, net.ErrClosed) {
		var ne net.Error
		if errors.As(err, &ne) && ne.Timeout() {
			t.Fatal("server neither answered nor closed the connection")
		}
	}
	return got
}

func TestServerDropsMalformedRequests(t *testing.T) {
	t.Parallel()
	srv := modbustest.NewServer(t, modbustest.NewBank().Set(0, 1).Handle)
	for name, frame := range map[string][]byte{
		"bad protocol id": {0, 1, 0, 1, 0, 6, 0xFF, 0x03, 0, 0, 0, 1},
		"length 0":        {0, 1, 0, 0, 0, 0, 0xFF},
		"truncated pdu":   {0, 1, 0, 0, 0, 6, 0xFF, 0x03, 0},
	} {
		if got := rawExchange(t, srv, frame); len(got) != 0 {
			t.Errorf("%s: server answered % x", name, got)
		}
	}
	if n := srv.Requests(); n != 0 {
		t.Fatalf("malformed frames counted as %d requests", n)
	}
}

// fatalTB records Fatalf and ends the goroutine, as testing.T does.
type fatalTB struct {
	recordTB
}

func (f *fatalTB) Fatalf(format string, args ...any) {
	f.Errorf(format, args...)
	runtime.Goexit()
}

func TestNewServerRejectsNilHandler(t *testing.T) {
	t.Parallel()
	rec := &fatalTB{recordTB: recordTB{TB: t}}
	done := make(chan struct{})
	go func() {
		defer close(done)
		modbustest.NewServer(rec, nil)
	}()
	<-done
	if errs := rec.recorded(); len(errs) != 1 {
		t.Fatalf("nil handler: server reported %q, want one fatal error", errs)
	}
}

// WithUnitID(0) would make the server answer nothing at all (unit 0 is the
// broadcast address), so it fails the test instead (MB-P2-api-01).
func TestWithUnitIDZeroFailsTheTest(t *testing.T) {
	t.Parallel()
	rec := &fatalTB{recordTB: recordTB{TB: t}}
	done := make(chan struct{})
	go func() {
		defer close(done)
		modbustest.NewServer(rec, modbustest.NewBank().Handle).WithUnitID(0)
	}()
	<-done
	if errs := rec.recorded(); len(errs) != 1 || !strings.Contains(errs[0], "broadcast") {
		t.Fatalf("WithUnitID(0): server reported %q, want one fatal error about broadcast", errs)
	}
}

// A panicking handler fails the consumer's test and drops the
// connection; it does not take the test binary down.
func TestServerReportsPanickingHandler(t *testing.T) {
	t.Parallel()
	rec := &recordTB{TB: t}
	srv := modbustest.NewServer(rec, func(req []byte) ([]byte, *protocol.ExceptionError) {
		_ = req[10] // a handler that indexes past a short PDU
		return nil, nil
	})
	c := dial(t, srv)
	if _, err := c.ReadHoldingRegisters(t.Context(), 0, 1); err == nil {
		t.Fatal("panicking handler produced an answer")
	}
	srv.Close()
	if errs := rec.recorded(); len(errs) != 1 || !strings.Contains(errs[0], "panic") {
		t.Fatalf("server reported %q, want one error about the handler's panic", errs)
	}
}
