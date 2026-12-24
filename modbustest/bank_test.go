// SPDX-License-Identifier: MIT
// Copyright (C) 2026 The go-modbus Authors.

package modbustest_test

import (
	"context"
	"errors"
	"slices"
	"testing"
	"time"

	"sukramj.dev/go-modbus"
	"sukramj.dev/go-modbus/modbustest"
	"sukramj.dev/go-modbus/protocol"
)

func dial(t *testing.T, srv *modbustest.Server) *modbus.Client {
	t.Helper()
	c := modbus.New(modbus.Config{Host: srv.Host(), Port: srv.Port(), UnitID: 255, Timeout: time.Second})
	if err := c.Connect(t.Context()); err != nil {
		t.Fatalf("connect: %v", err)
	}
	t.Cleanup(func() { _ = c.Close() })
	return c
}

func TestBankServesUint32AndRecordsWrites(t *testing.T) {
	t.Parallel()
	var hooked []uint16
	bank := modbustest.NewBank().
		SetUint32(1000, 0x0001_0003).
		ReadOnly(1000, 1001).
		OnWrite(func(a, _ uint16) { hooked = append(hooked, a) })
	srv := modbustest.NewServer(t, bank.Handle)
	c := dial(t, srv)
	ctx := context.Background()

	regs, err := c.ReadHoldingRegisters(ctx, 1000, 2)
	if err != nil {
		t.Fatalf("read: %v", err)
	}
	if !slices.Equal(regs, []uint16{1, 3}) {
		t.Fatalf("read = %v, want [1 3]", regs)
	}
	if err := c.WriteSingleRegister(ctx, 5004, 16000); err != nil {
		t.Fatalf("write: %v", err)
	}
	if got := bank.Writes(); !slices.Equal(got, []modbustest.Write{{Address: 5004, Value: 16000}}) {
		t.Fatalf("writes = %v", got)
	}
	if v, ok := bank.Get(5004); !ok || v != 16000 {
		t.Fatalf("bank 5004 = %d/%v, want 16000", v, ok)
	}
	if !slices.Equal(hooked, []uint16{5004}) {
		t.Fatalf("hook saw %v", hooked)
	}
	if srv.Requests() != 2 {
		t.Fatalf("requests = %d, want 2", srv.Requests())
	}
}

func TestBankRefusals(t *testing.T) {
	t.Parallel()
	bank := modbustest.NewBank().SetUint32(1000, 7).ReadOnly(1000).MaxRead(2)
	srv := modbustest.NewServer(t, bank.Handle)
	c := dial(t, srv)
	ctx := context.Background()

	cases := []struct {
		name string
		call func() error
		code byte
	}{
		{"unknown address", func() error { _, err := c.ReadHoldingRegisters(ctx, 2000, 2); return err }, protocol.ExceptionIllegalDataAddress},
		{"over max read", func() error { _, err := c.ReadHoldingRegisters(ctx, 1000, 3); return err }, protocol.ExceptionIllegalDataValue},
		{"read-only write", func() error { return c.WriteSingleRegister(ctx, 1000, 1) }, protocol.ExceptionIllegalDataAddress},
	}
	for _, tc := range cases {
		err := tc.call()
		exc, ok := errors.AsType[*protocol.ExceptionError](err)
		if !ok {
			t.Fatalf("%s: err = %v, want an exception", tc.name, err)
		}
		if exc.ExceptionCode != tc.code {
			t.Errorf("%s: code = %#x, want %#x", tc.name, exc.ExceptionCode, tc.code)
		}
	}
	if len(bank.Writes()) != 0 {
		t.Fatalf("refused write was recorded: %v", bank.Writes())
	}
}

// AP §6.3: a range that runs past register 65535 is ILLEGAL DATA ADDRESS;
// it must not wrap around to register 0.
func TestBankReadDoesNotWrap(t *testing.T) {
	t.Parallel()
	bank := modbustest.NewBank().Set(0xFFFF, 0xAAAA).Set(0, 0xBBBB)
	pdu, exc := bank.Handle([]byte{protocol.FCReadHoldingRegisters, 0xFF, 0xFF, 0x00, 0x02})
	if pdu != nil || exc == nil || exc.ExceptionCode != protocol.ExceptionIllegalDataAddress {
		t.Fatalf("read 65535+2 = % x / %v, want ILLEGAL DATA ADDRESS", pdu, exc)
	}
	if pdu, exc := bank.Handle([]byte{protocol.FCReadHoldingRegisters, 0xFF, 0xFF, 0x00, 0x01}); exc != nil || len(pdu) != 4 {
		t.Fatalf("read 65535+1 = % x / %v", pdu, exc)
	}
}

// AP §6.3: an FC03 quantity outside 1..125 is ILLEGAL DATA VALUE, also
// when no MaxRead cap is set (zero means the protocol limit).
func TestBankReadQuantityProtocolLimit(t *testing.T) {
	t.Parallel()
	bank := modbustest.NewBank()
	for a := range 200 {
		bank.Set(uint16(a), 1) //nolint:gosec // a < 200
	}
	for _, count := range []uint16{126, 0x7FFF, 0xFFFF} {
		pdu, exc := bank.Handle([]byte{0x03, 0, 0, byte(count >> 8), byte(count)})
		if pdu != nil || exc == nil || exc.ExceptionCode != protocol.ExceptionIllegalDataValue {
			t.Errorf("count %d: got %x/%v, want ILLEGAL DATA VALUE", count, pdu, exc)
		}
	}
	if pdu, exc := bank.Handle([]byte{0x03, 0, 0, 0, 125}); exc != nil || len(pdu) != 252 {
		t.Fatalf("count 125: got %d bytes / %v", len(pdu), exc)
	}
}

// AP §6: the function code is checked before the request's length, so an
// unsupported function with a longer PDU (FC16) is ILLEGAL FUNCTION.
func TestBankChecksFunctionBeforeLength(t *testing.T) {
	t.Parallel()
	bank := modbustest.NewBank()
	fc16 := []byte{0x10, 0, 0, 0, 1, 2, 0, 7}
	if _, exc := bank.Handle(fc16); exc == nil || exc.ExceptionCode != protocol.ExceptionIllegalFunction {
		t.Fatalf("FC16 with its real length: got %v, want ILLEGAL FUNCTION", exc)
	}
	for _, req := range [][]byte{{0x03, 0, 0, 0}, {0x06, 0, 0, 0, 1, 9}} {
		if _, exc := bank.Handle(req); exc == nil || exc.ExceptionCode != protocol.ExceptionIllegalDataValue {
			t.Errorf("% x: got %v, want ILLEGAL DATA VALUE", req, exc)
		}
	}
	if _, exc := bank.Handle(nil); exc == nil || exc.ExceptionCode != protocol.ExceptionIllegalFunction {
		t.Errorf("empty request: got %v, want ILLEGAL FUNCTION", exc)
	}
}

// SetUint32 at 0xFFFF has no register for its low word; it panics instead
// of wrapping to register 0 (MB-P2-api-02).
func TestBankSetUint32RefusesLastRegister(t *testing.T) {
	t.Parallel()
	b := modbustest.NewBank()
	func() {
		defer func() {
			if recover() == nil {
				t.Error("SetUint32(0xFFFF) did not panic")
			}
		}()
		b.SetUint32(0xFFFF, 0x0001_0002)
	}()
	if v, ok := b.Get(0); ok {
		t.Fatalf("SetUint32(0xFFFF) wrote register 0 = %#x", v)
	}
	if _, ok := b.Get(0xFFFF); ok {
		t.Fatal("SetUint32(0xFFFF) wrote its high word before refusing")
	}
}
