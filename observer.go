// SPDX-License-Identifier: MIT
// Copyright (C) 2026 The go-modbus Authors.

package modbus

import (
	"errors"
	"log/slog"
	"runtime/debug"
	"time"

	"sukramj.dev/go-modbus/protocol"
)

// EventKind classifies an [Event].
type EventKind uint8

// The kinds of [Event] a [Client] reports to [Config.Observer].
const (
	// EventRequest: one ReadHoldingRegisters or WriteSingleRegister call
	// ended, successfully or not.
	EventRequest EventKind = iota + 1
	// EventConnected: Connect installed a new socket.
	EventConnected
	// EventConnectFailed: Connect returned an error (invalid config, dial
	// failure, Close during the dial).
	EventConnectFailed
	// EventDisconnected: the socket was dropped, by Close (Err nil) or
	// because a transaction failed in a way that poisons it (Err is the
	// cause, the same error the [EventRequest] before it carries).
	EventDisconnected
)

// String returns the kind's name, as used in logs and diagnostic reports.
func (k EventKind) String() string {
	switch k {
	case EventRequest:
		return "request"
	case EventConnected:
		return "connected"
	case EventConnectFailed:
		return "connect_failed"
	case EventDisconnected:
		return "disconnected"
	default:
		return "unknown"
	}
}

// Event is what a [Client] reports to [Config.Observer]: the head of one
// transaction or one connection change.
//
// An Event never carries register contents in either direction: not the
// value of an FC06 write (it may be a setpoint or a PIN-like code the
// consumer considers sensitive) and not the registers an FC03 read
// returned (the caller already has them and decides what to record).
// Addr names the device; a consumer that publishes events treats it as an
// identifier.
type Event struct {
	Kind EventKind
	// Addr is the device address as dialled, "host:port".
	Addr string
	// Start is when the call began; Duration how long it took (for
	// EventRequest including the wait for the transaction slot; for
	// EventConnected and EventConnectFailed the dial). Duration is zero
	// for EventDisconnected, whose Start is when the connection was lost.
	Start    time.Time
	Duration time.Duration
	// Err is nil on success. For EventRequest and EventConnectFailed it is
	// the error the call returned.
	Err error

	// The fields below are set for EventRequest only.

	// Function is the request's function code
	// ([protocol.FCReadHoldingRegisters] or [protocol.FCWriteSingleRegister]).
	Function byte
	// UnitID is the unit id the request was addressed to ([Config.UnitID]).
	UnitID byte
	// TransactionID is the MBAP transaction id the request went out with;
	// 0 when the call ended before one was assigned (context ended, not
	// connected, request refused by the codec).
	TransactionID uint16
	// Address is the first register; Quantity the number of registers
	// (the requested count for FC03, 1 for FC06).
	Address  uint16
	Quantity uint16
	// Sent reports that the request frame was written to the socket. A
	// failed FC06 with Sent set may have been applied by the device.
	Sent bool
	// Exception is the device's Modbus exception code (protocol.Exception*),
	// 0 when the device did not answer with an exception.
	Exception byte
}

// trace collects what a transaction learns on the way, for the event.
type trace struct {
	tid     uint16
	sent    bool
	dropped bool
	// droppedAt is when the connection was lost, set with dropped.
	droppedAt time.Time
}

// observeRequest reports one finished transaction, and the loss of the
// connection when it poisoned it. It runs after the slot is released, on
// the caller's goroutine.
func (c *Client) observeRequest(start time.Time, fc byte, address, quantity uint16, tr *trace, err error) {
	if tr.dropped {
		c.logger.Info("modbus.disconnected", slog.String("addr", c.addr), slog.Any("error", err))
	}
	if c.cfg.Observer == nil {
		return
	}
	ev := Event{
		Kind:          EventRequest,
		Addr:          c.addr,
		Start:         start,
		Duration:      time.Since(start),
		Err:           err,
		Function:      fc,
		UnitID:        c.cfg.UnitID,
		TransactionID: tr.tid,
		Address:       address,
		Quantity:      quantity,
		Sent:          tr.sent,
	}
	if exc, ok := errors.AsType[*protocol.ExceptionError](err); ok {
		ev.Exception = exc.ExceptionCode
	}
	c.notify(ev)
	if tr.dropped {
		c.notify(Event{Kind: EventDisconnected, Addr: c.addr, Start: tr.droppedAt, Err: err})
	}
}

// observeConn reports a connection change.
func (c *Client) observeConn(kind EventKind, start time.Time, err error) {
	if c.cfg.Observer == nil {
		return
	}
	ev := Event{Kind: kind, Addr: c.addr, Start: start, Err: err}
	if kind != EventDisconnected {
		ev.Duration = time.Since(start)
	}
	c.notify(ev)
}

// notify calls the observer. A bug in the host's diagnostics must not take the
// result of a transaction, or the process, with it.
func (c *Client) notify(ev Event) {
	defer func() {
		if r := recover(); r != nil {
			c.logger.Error("modbus.observer_panic", slog.String("event", ev.Kind.String()),
				slog.Any("panic", r), slog.String("stack", string(debug.Stack())))
		}
	}()
	c.cfg.Observer(ev)
}
