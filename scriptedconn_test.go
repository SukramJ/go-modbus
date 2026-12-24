// SPDX-License-Identifier: MIT
// Copyright (C) 2026 The go-modbus Authors.

package modbus

import (
	"encoding/binary"
	"io"
	"net"
	"os"
	"sync"
	"time"

	"sukramj.dev/go-modbus/modbustest"
	"sukramj.dev/go-modbus/protocol"
)

// --- scriptedConn -----------------------------------------------------------

// scriptedConn is an in-memory net.Conn stand-in that answers every FC03
// request from Client.do and, unlike a real socket, lets a test pin the
// exact instant at which a response is "fully read". That is what makes
// the stale-cancel-hook regression reproducible: the cancellation has to
// land in the few microseconds between the last successful read and
// do()'s return.
//
// It models the one socket behaviour the cancel hook relies on: a
// deadline in the past aborts pending and subsequent I/O with
// os.ErrDeadlineExceeded, while a fresh future deadline re-arms it.
type scriptedConn struct {
	mu        sync.Mutex
	buf       []byte
	expired   bool
	expiredCh chan struct{}
	// forced counts SetDeadline calls with a non-future deadline, i.e.
	// exactly the hook's "abort now" signal.
	forced int
	// delay holds every Read back before it serves bytes — widens the
	// window in which a stray deadline can kill an in-flight read.
	delay time.Duration
	// afterFinalRead runs right after the read that drains the buffer,
	// i.e. once the client has consumed the whole response frame.
	afterFinalRead func()
	closed         bool
	// reply, when set, replaces the canned FC03 answer: it receives the
	// client's request frame and returns the exact bytes the "device"
	// sends back (the hostile-device fuzz target scripts it).
	reply func(req []byte) []byte
	// chunk, when > 0, caps the bytes one Read serves (a dripping peer).
	chunk int
	// served counts the bytes Read handed to the client.
	served int
	// closedCh is closed by Close: like a real socket, closing aborts a
	// Read that is waiting with net.ErrClosed.
	closedCh chan struct{}
	// waiting, when set, receives one value each time a Read starts to
	// wait out delay — the instant a test may interrupt the transaction.
	waiting chan struct{}
	// failWrite and failSetDeadline, when set, are returned by Write and by
	// a SetDeadline with a future deadline (a socket the OS gave up on).
	failWrite       error
	failSetDeadline error
	// honourDeadline, when set, lets a future deadline expire on its own
	// like a real socket's (a timer); otherwise only a forced deadline
	// expires the connection.
	honourDeadline bool
	timer          *time.Timer
	// beforeRead, when set, runs at the start of every Read with the
	// number of Reads before it — the instant a test (or the fuzzer) may
	// interrupt the transaction at a chosen read.
	beforeRead func(n int)
	reads      int
	// writes counts Write calls, failed ones included.
	writes int
}

func newScriptedConn() *scriptedConn {
	return &scriptedConn{expiredCh: make(chan struct{}), closedCh: make(chan struct{})}
}

func (s *scriptedConn) setDelay(d time.Duration) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.delay = d
}

func (s *scriptedConn) setAfterFinalRead(fn func()) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.afterFinalRead = fn
}

// forcedDeadlines reports how often something forced an immediate
// deadline on this connection.
func (s *scriptedConn) forcedDeadlines() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.forced
}

// writeCount reports how often Write was called.
func (s *scriptedConn) writeCount() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.writes
}

func (s *scriptedConn) Read(p []byte) (int, error) {
	s.mu.Lock()
	before, idx := s.beforeRead, s.reads
	s.reads++
	s.mu.Unlock()
	if before != nil {
		before(idx)
	}
	s.mu.Lock()
	expired, closed, ch, delay, waiting := s.expired, s.closed, s.expiredCh, s.delay, s.waiting
	s.mu.Unlock()
	if closed {
		return 0, net.ErrClosed
	}
	if expired {
		return 0, os.ErrDeadlineExceeded
	}
	if delay > 0 {
		timer := time.NewTimer(delay)
		defer timer.Stop()
		if waiting != nil {
			waiting <- struct{}{}
		}
		select {
		case <-timer.C:
		case <-ch:
			return 0, os.ErrDeadlineExceeded
		case <-s.closedCh:
			return 0, net.ErrClosed
		}
	}

	s.mu.Lock()
	switch {
	case s.closed:
		s.mu.Unlock()
		return 0, net.ErrClosed
	case s.expired:
		s.mu.Unlock()
		return 0, os.ErrDeadlineExceeded
	case len(s.buf) == 0:
		s.mu.Unlock()
		return 0, io.EOF
	}
	if s.chunk > 0 && len(p) > s.chunk {
		p = p[:s.chunk]
	}
	n := copy(p, s.buf)
	s.buf = s.buf[n:]
	s.served += n
	hook := s.afterFinalRead
	drained := len(s.buf) == 0
	s.mu.Unlock()

	if drained && hook != nil {
		hook()
	}
	return n, nil
}

// Write decodes the outgoing MBAP frame and queues a matching FC03
// reply, so the client's transaction-id and unit-id checks pass — or,
// when reply is set, whatever bytes reply returns for the request.
func (s *scriptedConn) Write(p []byte) (int, error) {
	s.mu.Lock()
	s.writes++
	if s.expired {
		s.mu.Unlock()
		return 0, os.ErrDeadlineExceeded
	}
	if s.closed {
		s.mu.Unlock()
		return 0, net.ErrClosed
	}
	if s.failWrite != nil {
		err := s.failWrite
		s.mu.Unlock()
		return 0, err
	}
	reply := s.reply
	s.mu.Unlock()

	if reply != nil {
		out := reply(p)
		s.mu.Lock()
		defer s.mu.Unlock()
		s.buf = append(s.buf, out...)
		return len(p), nil
	}

	tid := binary.BigEndian.Uint16(p[0:2])
	unit := p[6]
	count := binary.BigEndian.Uint16(p[10:12])
	pdu := modbustest.FC03(make([]uint16, count))
	frame := make([]byte, protocol.HeaderLen+len(pdu))
	binary.BigEndian.PutUint16(frame[0:2], tid)
	binary.BigEndian.PutUint16(frame[4:6], uint16(len(pdu)+1))
	frame[6] = unit
	copy(frame[protocol.HeaderLen:], pdu)

	s.mu.Lock()
	defer s.mu.Unlock()
	s.buf = append(s.buf, frame...)
	return len(p), nil
}

// servedBytes reports how many bytes Read has handed out so far.
func (s *scriptedConn) servedBytes() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.served
}

// isClosed reports whether Close has been called.
func (s *scriptedConn) isClosed() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.closed
}

func (s *scriptedConn) SetDeadline(t time.Time) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return net.ErrClosed
	}
	if t.IsZero() || t.After(time.Now()) {
		if s.failSetDeadline != nil {
			return s.failSetDeadline
		}
		if s.expired {
			s.expired = false
			s.expiredCh = make(chan struct{})
		}
		if s.timer != nil {
			s.timer.Stop()
			s.timer = nil
		}
		if s.honourDeadline && !t.IsZero() {
			ch := s.expiredCh
			s.timer = time.AfterFunc(time.Until(t), func() {
				s.mu.Lock()
				defer s.mu.Unlock()
				if s.expiredCh == ch && !s.expired {
					s.expired = true
					close(ch)
				}
			})
		}
		return nil
	}
	s.forced++
	if !s.expired {
		s.expired = true
		close(s.expiredCh)
	}
	return nil
}

func (s *scriptedConn) SetReadDeadline(t time.Time) error  { return s.SetDeadline(t) }
func (s *scriptedConn) SetWriteDeadline(t time.Time) error { return s.SetDeadline(t) }

func (s *scriptedConn) Close() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return net.ErrClosed
	}
	s.closed = true
	close(s.closedCh)
	return nil
}

func (s *scriptedConn) LocalAddr() net.Addr { return &net.TCPAddr{IP: net.IPv4(127, 0, 0, 1), Port: 1} }

func (s *scriptedConn) RemoteAddr() net.Addr {
	return &net.TCPAddr{IP: net.IPv4(127, 0, 0, 1), Port: 2}
}
