// SPDX-License-Identifier: MIT
// Copyright (C) 2026 The go-modbus Authors.

package modbus

import (
	"context"
	"encoding/binary"
	"errors"
	"log/slog"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"sukramj.dev/go-modbus/protocol"
)

// Flags of FuzzClientHostileDevice. The fuzzer picks the response bytes;
// the patch flags let it get past the header checks often enough to reach
// the PDU paths, the others vary how and how often the bytes arrive.
const (
	fuzzPatchTID  byte = 1 << iota // overwrite resp[0:2] with the request's transaction id
	fuzzPatchUnit                  // overwrite resp[6] with the request's unit id
	fuzzPatchLen                   // overwrite resp[4:6] with len(resp)-6
	fuzzDrip                       // serve one byte per Read
	fuzzSecond                     // run a second transaction on the same client
	fuzzCancelled                  // run the first transaction on an already-cancelled context
)

// fuzzTxnTimeout bounds one transaction in wall time. The scripted
// connection never blocks, so anything near it is a hang in the client.
const fuzzTxnTimeout = 5 * time.Second

// FuzzClientHostileDevice drives Client.ReadHoldingRegisters and
// Client.WriteSingleRegister against a device that answers with
// fuzzer-chosen bytes (scriptedConn with a reply hook). Invariants:
//
//   - no panic, and every transaction returns within fuzzTxnTimeout;
//   - the request on the wire is exactly the encoded frame;
//   - error and result agree (registers only on success, exactly the
//     requested count, equal to the PDU's decoding; an FC06 success only
//     on an exact echo; a device exception surfaces as *ExceptionError);
//   - the connection is poisoned exactly when the header could not be
//     read, does not decode, or carries another transaction or unit id,
//     or the PDU is truncated; a fully read frame never poisons it;
//   - the client reads exactly the bytes of one frame (never more than
//     protocol.MaxFrameLen), so what it allocates is bounded;
//   - on a poisoned client the next call reports ErrNotConnected without
//     touching the wire.
//
// A second transaction (fuzzSecond) starts on whatever bytes the first
// left unread, so trailing garbage and pre-sent replies are covered too.
func FuzzClientHostileDevice(f *testing.F) {
	golden := func(name string) []byte {
		b, err := os.ReadFile(filepath.Join("protocol", "testdata", name))
		if err != nil {
			f.Fatal(err)
		}
		return b
	}
	const ids = fuzzPatchTID | fuzzPatchUnit
	fc03resp8 := golden("fc03_resp_addr10000_count8_tid0001_uidf7.bin")
	fc03resp2 := golden("fc03_resp_addr11000_count2_tid0002_uidf7.bin")
	fc06resp := golden("fc06_resp_addr52000_val0001_tid0010_uidf7.bin")
	f.Add(byte(0), uint16(10000), uint16(8), ids, fc03resp8)
	f.Add(byte(0), uint16(11000), uint16(2), ids|fuzzSecond, fc03resp2)
	f.Add(byte(0), uint16(11000), uint16(2), ids|fuzzDrip, fc03resp2)
	f.Add(byte(0), uint16(11000), uint16(2), byte(0), fc03resp2) // TID 2 against the first TID 1
	f.Add(byte(0), uint16(11000), uint16(2), fuzzCancelled, fc03resp2)
	for _, name := range []string{
		"fc03_exc__code1_illegal_function_tid0005_uidf7.bin",
		"fc03_exc__code2_illegal_addr_tid0005_uidf7.bin",
		"fc03_exc__code3_illegal_value_tid0005_uidf7.bin",
		"fc03_exc__code4_slave_failure_tid0005_uidf7.bin",
	} {
		f.Add(byte(0), uint16(11000), uint16(2), ids|fuzzSecond, golden(name))
	}
	f.Add(byte(1), uint16(52000), uint16(1), ids, fc06resp)
	f.Add(byte(1), uint16(52000), uint16(1), ids|fuzzSecond|fuzzDrip, fc06resp)
	f.Add(byte(1), uint16(52000), uint16(2), ids, fc06resp) // echo mismatch
	f.Add(byte(1), uint16(52000), uint16(1), ids|fuzzSecond,
		golden("fc06_exc__code2_illegal_addr_tid0010_uidf7.bin"))
	// Hostile shapes: trailing bytes, length out of range, truncated PDU,
	// a reply that also pre-sends the next one, nothing at all.
	f.Add(byte(0), uint16(11000), uint16(2), ids|fuzzSecond, append(slices.Clone(fc03resp2), 0, 0, 0))
	f.Add(byte(0), uint16(11000), uint16(2), ids, []byte{0, 1, 0, 0, 0xFF, 0xFF, 0xF7, 0x03})
	f.Add(byte(0), uint16(11000), uint16(2), ids, fc03resp2[:len(fc03resp2)-1])
	f.Add(byte(0), uint16(11000), uint16(2), ids|fuzzSecond, append(slices.Clone(fc03resp2), fc03resp2...))
	f.Add(byte(0), uint16(11000), uint16(2), ids|fuzzPatchLen, []byte{0, 0, 0, 0, 0, 0, 0, 0x03, 0x02, 0x12})
	f.Add(byte(1), uint16(0), uint16(0), byte(0), []byte{})

	f.Fuzz(func(t *testing.T, op byte, address, arg uint16, flags byte, resp []byte) {
		conn := newScriptedConn()
		var reqs, replies [][]byte // written and read only under the hang guard's channel sync
		conn.reply = func(req []byte) []byte {
			reqs = append(reqs, slices.Clone(req))
			out := slices.Clone(resp)
			if flags&fuzzPatchTID != 0 && len(out) >= 2 {
				copy(out[0:2], req[0:2])
			}
			if flags&fuzzPatchLen != 0 && len(out) >= 6 {
				binary.BigEndian.PutUint16(out[4:6], uint16(len(out)-6)) //nolint:gosec // fuzz input, wrap-around is part of the test
			}
			if flags&fuzzPatchUnit != 0 && len(out) >= protocol.HeaderLen {
				out[6] = req[6]
			}
			replies = append(replies, out)
			return out
		}
		if flags&fuzzDrip != 0 {
			conn.chunk = 1
		}
		c := New(Config{
			Host: "127.0.0.1", Port: 1, UnitID: testUnitID,
			Timeout: time.Second, Logger: slog.New(slog.DiscardHandler),
		})
		c.lockSlot()
		c.setConnLocked(conn)
		c.unlockSlot()
		defer func() { _ = c.Close() }()

		isRead := op&1 == 0
		ctx := context.Background()
		if flags&fuzzCancelled != 0 {
			cctx, cancel := context.WithCancel(ctx)
			cancel()
			ctx = cctx
		}

		// First transaction: nothing unread on the connection yet.
		out := fuzzRun(ctx, t, c, isRead, address, arg)
		if isRead && (arg == 0 || arg > 125 || int(address)+int(arg) > 0x10000) {
			want := protocol.ErrCountOutOfRange
			if arg != 0 && arg <= 125 {
				want = protocol.ErrAddressOutOfRange
			}
			if !errors.Is(out.err, want) || len(reqs) != 0 || !c.IsConnected() {
				t.Fatalf("invalid count %d: err=%v writes=%d connected=%v", arg, out.err, len(reqs), c.IsConnected())
			}
			return
		}
		if flags&fuzzCancelled != 0 {
			if !errors.Is(out.err, context.Canceled) || len(reqs) != 0 || !c.IsConnected() {
				t.Fatalf("cancelled context: err=%v writes=%d connected=%v", out.err, len(reqs), c.IsConnected())
			}
			return
		}
		served := 0
		unread := fuzzCheck(t, c, conn, out, isRead, address, arg, reqs[0], replies[0], &served)

		if flags&fuzzSecond == 0 {
			return
		}
		poisoned := !c.IsConnected()
		out = fuzzRun(context.Background(), t, c, isRead, address, arg)
		if poisoned {
			if !errors.Is(out.err, ErrNotConnected) || len(reqs) != 1 {
				t.Fatalf("call on a poisoned client: err=%v writes=%d", out.err, len(reqs))
			}
			return
		}
		if len(reqs) != 2 {
			t.Fatalf("second transaction wrote %d frames in total, want 2", len(reqs))
		}
		stream := append(slices.Clone(unread), replies[1]...)
		fuzzCheck(t, c, conn, out, isRead, address, arg, reqs[1], stream, &served)
	})
}

// fuzzOutcome is what one client call returned.
type fuzzOutcome struct {
	regs []uint16
	err  error
}

// fuzzRun runs one call under the hang guard.
func fuzzRun(ctx context.Context, t *testing.T, c *Client, isRead bool, address, arg uint16) fuzzOutcome {
	t.Helper()
	done := make(chan fuzzOutcome, 1)
	go func() {
		if isRead {
			regs, err := c.ReadHoldingRegisters(ctx, address, arg)
			done <- fuzzOutcome{regs, err}
			return
		}
		done <- fuzzOutcome{nil, c.WriteSingleRegister(ctx, address, arg)}
	}()
	timer := time.NewTimer(fuzzTxnTimeout)
	defer timer.Stop()
	select {
	case out := <-done:
		return out
	case <-timer.C:
		t.Fatalf("transaction did not return within %s", fuzzTxnTimeout)
		return fuzzOutcome{}
	}
}

// fuzzCheck holds one completed transaction against an independent model
// of the client. stream is every byte the device has sent that the
// client had not read before this transaction; served carries the
// connection's read counter between calls. It returns the bytes the
// transaction must leave unread.
func fuzzCheck(t *testing.T, c *Client, conn *scriptedConn, out fuzzOutcome,
	isRead bool, address, arg uint16, req, stream []byte, served *int,
) []byte {
	t.Helper()

	// The request on the wire is exactly the encoded frame.
	tid := binary.BigEndian.Uint16(req[0:2])
	var pdu []byte
	if isRead {
		pdu, _ = protocol.EncodeReadHoldingRegisters(address, arg)
	} else {
		pdu = protocol.EncodeWriteSingleRegister(address, arg)
	}
	want, _ := protocol.EncodeFrame(tid, testUnitID, pdu)
	if tid == 0 || !slices.Equal(req, want) {
		t.Fatalf("request frame % x, want % x", req, want)
	}

	// Model of do's framing, written out rather than calling DecodeHeader.
	consumed, poison := len(stream), true
	var sentinel error
	var respPDU []byte
	switch {
	case len(stream) < protocol.HeaderLen:
	case binary.BigEndian.Uint16(stream[2:4]) != 0:
		consumed, sentinel = protocol.HeaderLen, protocol.ErrBadProtocolID
	case binary.BigEndian.Uint16(stream[4:6]) < 2 || binary.BigEndian.Uint16(stream[4:6]) > protocol.MaxPDULen+1:
		consumed, sentinel = protocol.HeaderLen, protocol.ErrLengthOutOfRange
	case binary.BigEndian.Uint16(stream[0:2]) != tid:
		consumed, sentinel = protocol.HeaderLen, ErrTIDMismatch
	case stream[6] != testUnitID:
		consumed, sentinel = protocol.HeaderLen, ErrUnitMismatch
	default:
		end := protocol.HeaderLen + int(binary.BigEndian.Uint16(stream[4:6])) - 1
		if len(stream) >= end {
			consumed, poison, respPDU = end, false, stream[protocol.HeaderLen:end]
		}
	}

	got := conn.servedBytes() - *served
	*served = conn.servedBytes()
	if got != consumed || got > protocol.MaxFrameLen {
		t.Fatalf("client read %d bytes of a %d-byte stream, model says %d (max frame %d)",
			got, len(stream), consumed, protocol.MaxFrameLen)
	}

	if poison {
		if out.err == nil || out.regs != nil {
			t.Fatalf("framing failure accepted: regs=%v err=%v", out.regs, out.err)
		}
		if sentinel != nil && !errors.Is(out.err, sentinel) {
			t.Fatalf("want %v, got %v", sentinel, out.err)
		}
		if c.IsConnected() {
			t.Fatalf("connection not poisoned after framing failure: %v", out.err)
		}
		if !conn.isClosed() {
			t.Fatal("poisoned connection left open")
		}
		return nil
	}
	if !c.IsConnected() {
		t.Fatalf("connection poisoned after a fully read frame: %v", out.err)
	}

	// The PDU was read in full: the outcome is the codec's verdict plus the
	// client's count and echo checks, and never poisons.
	var exc *protocol.ExceptionError
	if isRead {
		regs, err := protocol.DecodeReadHoldingResponse(respPDU)
		if err == nil && len(regs) == int(arg) {
			if out.err != nil || !slices.Equal(out.regs, regs) {
				t.Fatalf("valid FC03 reply: got regs=%v err=%v, want %v", out.regs, out.err, regs)
			}
		} else if out.err == nil || out.regs != nil {
			t.Fatalf("bad FC03 reply %x accepted: regs=%v err=%v", respPDU, out.regs, out.err)
		} else if err == nil && !errors.Is(out.err, ErrCountMismatch) {
			t.Fatalf("FC03 count mismatch surfaced as %v", out.err)
		}
		if errors.As(err, &exc) {
			fuzzSameException(t, exc, out.err)
		}
	} else {
		a, v, err := protocol.DecodeWriteSingleResponse(respPDU)
		if (err == nil && a == address && v == arg) != (out.err == nil) {
			t.Fatalf("FC06 reply %x: client err=%v, codec err=%v echo=(%d,%d) sent=(%d,%d)",
				respPDU, out.err, err, a, v, address, arg)
		}
		if err == nil && out.err != nil && !errors.Is(out.err, ErrEchoMismatch) {
			t.Fatalf("FC06 echo mismatch surfaced as %v", out.err)
		}
		if errors.As(err, &exc) {
			fuzzSameException(t, exc, out.err)
		}
	}
	return stream[consumed:]
}

// fuzzSameException requires got to carry the device exception want.
func fuzzSameException(t *testing.T, want *protocol.ExceptionError, got error) {
	t.Helper()
	var exc *protocol.ExceptionError
	if !errors.As(got, &exc) || *exc != *want {
		t.Fatalf("device exception %v surfaced as %v", want, got)
	}
}
