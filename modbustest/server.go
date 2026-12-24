// SPDX-License-Identifier: MIT
// Copyright (C) 2026 The go-modbus Authors.

// Package modbustest provides an in-process Modbus-TCP responder for
// tests, in the spirit of net/http/httptest.
//
// It is the mock device the go-modbus client tests run against, exported
// so that consumers (go-mtec2mqtt, go-keba2mqtt) can drive their own device
// layers against the same server instead of each keeping a private copy.
// It is not safe for production use: it trusts every frame it receives
// and implements only what the client in the parent package speaks.
package modbustest

import (
	"context"
	"encoding/binary"
	"errors"
	"io"
	"net"
	"strconv"
	"sync"
	"testing"
	"time"

	"sukramj.dev/go-modbus/protocol"
)

// Handler decides how the server replies to a single decoded request
// PDU (function code first). It returns the response PDU (function code
// included) or a non-nil *protocol.ExceptionError. If both are nil the
// connection is closed without a reply — useful for simulating a peer
// that drops mid-request.
type Handler func(req []byte) (pdu []byte, exc *protocol.ExceptionError)

// Server is a minimal Modbus-TCP responder bound to 127.0.0.1 on a free
// port. Construct with [NewServer]; it is closed automatically when the
// test that created it ends.
type Server struct {
	tb       testing.TB
	listener net.Listener
	addr     *net.TCPAddr
	handler  Handler
	// done is closed by Close: it cuts a held-back response short.
	done chan struct{}

	// cfgMu guards the knobs below, which a test may change while the
	// server is already serving.
	cfgMu sync.Mutex
	delay time.Duration
	// mutate, when set, rewrites the fully encoded response frame just
	// before it is written — used to inject wrong transaction-ids,
	// unit-ids or truncated frames. Returning a shorter slice combined
	// with closeAfterReply simulates a peer dying mid-response.
	mutate          func(frame []byte) []byte
	closeAfterReply bool
	// unit, when unitSet, is the only unit id answered (see WithUnitID).
	unit    byte
	unitSet bool

	wg     sync.WaitGroup
	mu     sync.Mutex
	closed bool
	count  int
	conns  map[net.Conn]struct{} // accepted and still served; guarded by mu
}

// NewServer starts a server answering every request through h. The
// server is closed via tb.Cleanup. By default it answers every unit id;
// see [Server.WithUnitID]. A nil h fails the test at once; a handler that
// panics fails it through tb.Errorf and has its connection dropped.
func NewServer(tb testing.TB, h Handler) *Server {
	tb.Helper()
	if h == nil {
		tb.Fatalf("modbustest: NewServer with a nil handler")
		return nil
	}
	var lc net.ListenConfig
	l, err := lc.Listen(context.Background(), "tcp", "127.0.0.1:0")
	if err != nil {
		tb.Fatalf("modbustest: listen: %v", err)
	}
	addr, ok := l.Addr().(*net.TCPAddr)
	if !ok {
		tb.Fatalf("modbustest: listener address is %T, not *net.TCPAddr", l.Addr())
	}
	s := &Server{
		tb:       tb,
		listener: l,
		addr:     addr,
		handler:  h,
		done:     make(chan struct{}),
		conns:    map[net.Conn]struct{}{},
	}
	tb.Cleanup(s.Close)
	s.wg.Add(1)
	go s.acceptLoop()
	return s
}

// Host returns the address the server listens on ("127.0.0.1").
func (s *Server) Host() string { return s.addr.IP.String() }

// Port returns the TCP port the server listens on.
func (s *Server) Port() int { return s.addr.Port }

// Addr returns "host:port".
func (s *Server) Addr() string { return net.JoinHostPort(s.Host(), strconv.Itoa(s.Port())) }

// Requests returns how many request frames the server has decoded so
// far, including ones answered with an exception or dropped.
func (s *Server) Requests() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.count
}

// WithDelay holds back each response by d — used to provoke timeouts.
func (s *Server) WithDelay(d time.Duration) *Server {
	s.cfgMu.Lock()
	defer s.cfgMu.Unlock()
	s.delay = d
	return s
}

// WithMutator installs a response-frame rewriter (see the mutate field).
func (s *Server) WithMutator(fn func(frame []byte) []byte) *Server {
	s.cfgMu.Lock()
	defer s.cfgMu.Unlock()
	s.mutate = fn
	return s
}

// WithUnitID makes the server answer like a Modbus-TCP gateway in front
// of the one device with unit id: a request for another unit gets
// exception 0x0B (gateway target device failed to respond), and a request
// for unit 0, the broadcast address (Modbus Messaging on TCP/IP
// §4.4.1.2), is executed but never answered. Without it every unit id is
// answered, broadcast included. WithUnitID(0) fails the test: the device
// behind a gateway cannot have the broadcast address, and such a server
// would answer nothing.
func (s *Server) WithUnitID(unit byte) *Server {
	if unit == 0 {
		s.tb.Helper()
		s.tb.Fatalf("modbustest: WithUnitID(0): unit 0 is the broadcast address, a gateway's device cannot have it")
	}
	s.cfgMu.Lock()
	defer s.cfgMu.Unlock()
	s.unit, s.unitSet = unit, true
	return s
}

// WithCloseAfterReply drops the connection right after each response —
// combined with a truncating mutator this leaves the client waiting for
// bytes that never arrive.
func (s *Server) WithCloseAfterReply() *Server {
	s.cfgMu.Lock()
	defer s.cfgMu.Unlock()
	s.closeAfterReply = true
	return s
}

// Close stops the listener, closes every accepted connection, also one
// with a request in progress (httptest.Server.Close waits for those), cuts
// a held-back response short, and waits for the serving goroutines to end. A client still connected sees its
// connection closed. Safe to call more than once.
func (s *Server) Close() {
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		return
	}
	s.closed = true
	close(s.done)
	conns := make([]net.Conn, 0, len(s.conns))
	for c := range s.conns {
		conns = append(conns, c)
	}
	s.mu.Unlock()
	_ = s.listener.Close()
	for _, c := range conns {
		_ = c.Close()
	}
	s.wg.Wait()
}

func (s *Server) acceptLoop() {
	defer s.wg.Done()
	for {
		conn, err := s.listener.Accept()
		if err != nil {
			if !errors.Is(err, net.ErrClosed) {
				s.tb.Logf("modbustest: accept loop ended: %v", err)
			}
			return
		}
		s.mu.Lock()
		if s.closed {
			s.mu.Unlock()
			_ = conn.Close()
			return
		}
		s.conns[conn] = struct{}{}
		s.wg.Add(1)
		s.mu.Unlock()
		go s.serve(conn)
	}
}

// knobs is a snapshot of the settings a test may change while serving.
type knobs struct {
	delay      time.Duration
	mutate     func([]byte) []byte
	closeAfter bool
	unit       byte
	unitSet    bool
}

func (s *Server) knobs() knobs {
	s.cfgMu.Lock()
	defer s.cfgMu.Unlock()
	return knobs{s.delay, s.mutate, s.closeAfterReply, s.unit, s.unitSet}
}

// handle runs the handler; a panic fails the consumer's test instead of
// the whole test binary, and ok reports that the handler returned.
func (s *Server) handle(req []byte) (pdu []byte, exc *protocol.ExceptionError, ok bool) {
	defer func() {
		if r := recover(); r != nil {
			s.tb.Errorf("modbustest: handler panicked on request % x: %v", req, r)
			ok = false
		}
	}()
	pdu, exc = s.handler(req)
	return pdu, exc, true
}

func (s *Server) serve(conn net.Conn) {
	defer s.wg.Done()
	defer func() {
		_ = conn.Close()
		s.mu.Lock()
		delete(s.conns, conn)
		s.mu.Unlock()
	}()
	for {
		header := make([]byte, protocol.HeaderLen)
		if _, err := io.ReadFull(conn, header); err != nil {
			// EOF/closed on shutdown or a transient read error —
			// either way, drop the connection.
			return
		}
		h, err := protocol.DecodeHeader(header)
		if err != nil {
			return
		}
		req := make([]byte, h.Length())
		if _, err := io.ReadFull(conn, req); err != nil {
			return
		}
		s.mu.Lock()
		s.count++
		s.mu.Unlock()
		k := s.knobs()
		if k.delay > 0 {
			timer := time.NewTimer(k.delay)
			select {
			case <-timer.C:
			case <-s.done:
				timer.Stop()
				return
			}
		}
		var pdu []byte
		var exc *protocol.ExceptionError
		switch {
		case k.unitSet && h.UnitID == 0:
			// Broadcast: executed, never answered.
			if _, _, ok := s.handle(req); !ok {
				return
			}
			continue
		case k.unitSet && h.UnitID != k.unit:
			exc = Exception(protocol.ExceptionGatewayTargetFailed)
		default:
			var ok bool
			if pdu, exc, ok = s.handle(req); !ok {
				return
			}
		}
		if pdu == nil && exc == nil {
			// Handler signalled "drop the connection mid-request".
			return
		}
		respPDU := pdu
		if exc != nil {
			respPDU = []byte{req[0] | 0x80, exc.ExceptionCode}
		}
		out, err := protocol.EncodeFrame(h.TransactionID, h.UnitID, respPDU)
		if err != nil {
			// A broken handler, not a device behaviour: fail the
			// consumer's test loudly instead of a silent EOF.
			s.tb.Errorf("modbustest: handler returned an unencodable %d-byte PDU: %v", len(respPDU), err)
			return
		}
		if k.mutate != nil {
			out = k.mutate(out)
		}
		if _, err := conn.Write(out); err != nil {
			return
		}
		if k.closeAfter {
			return
		}
	}
}

// FC03 builds a normal FC03 response PDU carrying values. Callers keep
// len(values) within the 125-register FC03 limit.
func FC03(values []uint16) []byte {
	out := make([]byte, 2+len(values)*2)
	out[0] = protocol.FCReadHoldingRegisters
	out[1] = byte(len(values) * 2) //nolint:gosec // bounded by the FC03 limit, see doc comment
	for i, v := range values {
		binary.BigEndian.PutUint16(out[2+i*2:], v)
	}
	return out
}

// FC06 builds a normal FC06 echo response PDU.
func FC06(address, value uint16) []byte {
	return protocol.EncodeWriteSingleRegister(address, value)
}

// Exception returns the exception a [Handler] answers with for code.
func Exception(code byte) *protocol.ExceptionError {
	return &protocol.ExceptionError{ExceptionCode: code}
}
