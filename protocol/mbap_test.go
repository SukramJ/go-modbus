// SPDX-License-Identifier: MIT
// Copyright (C) 2026 The go-modbus Authors.

package protocol

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// Goldenfiles are validated bit-for-bit against pymodbus by the
// testdata/cross_check.py script. The Go codec is correct iff it
// reproduces and parses those same bytes.
const fixturesDir = "testdata"

func loadFixture(t *testing.T, name string) []byte {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(fixturesDir, name+".bin"))
	if err != nil {
		t.Fatalf("read fixture %s: %v", name, err)
	}
	return b
}

// --- encoding round-trips ---------------------------------------------------

func TestEncodeFC03Request(t *testing.T) {
	cases := []struct {
		name string
		tid  uint16
		uid  byte
		addr uint16
		cnt  uint16
		fix  string
	}{
		{"addr10000_count8", 0x0001, 0xF7, 10000, 8, "fc03_req__addr10000_count8_tid0001_uidf7"},
		{"addr11000_count2", 0x0002, 0xF7, 11000, 2, "fc03_req__addr11000_count2_tid0002_uidf7"},
		{"addr31000_count6", 0x0003, 0xF7, 31000, 6, "fc03_req__addr31000_count6_tid0003_uidf7"},
		{"addr0_count125_max", 0x0004, 0xF7, 0, 125, "fc03_req__addr00000_count125_tid0004_uidf7"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			pdu, err := EncodeReadHoldingRegisters(tc.addr, tc.cnt)
			if err != nil {
				t.Fatalf("encode pdu: %v", err)
			}
			frame, err := EncodeFrame(tc.tid, tc.uid, pdu)
			if err != nil {
				t.Fatalf("encode frame: %v", err)
			}
			want := loadFixture(t, tc.fix)
			if !bytes.Equal(frame, want) {
				t.Fatalf("wire mismatch\n got: % x\nwant: % x", frame, want)
			}
		})
	}
}

func TestEncodeFC06Request(t *testing.T) {
	cases := []struct {
		tid       uint16
		addr, val uint16
		fix       string
	}{
		{0x0010, 52000, 1, "fc06_req__addr52000_val0001_tid0010_uidf7"},
		{0x0011, 0xFFFF, 0xFFFF, "fc06_req__addr65535_valffff_tid0011_uidf7"},
	}
	for _, tc := range cases {
		frame, err := EncodeFrame(tc.tid, 0xF7, EncodeWriteSingleRegister(tc.addr, tc.val))
		if err != nil {
			t.Fatalf("encode frame: %v", err)
		}
		want := loadFixture(t, tc.fix)
		if !bytes.Equal(frame, want) {
			t.Fatalf("%s: wire mismatch\n got: % x\nwant: % x", tc.fix, frame, want)
		}
	}
}

// maxRegs are the registers of the largest legal FC03 response golden
// frame (the same values as generate_vectors.py's MAX_REGS).
func maxRegs() []uint16 {
	regs := make([]uint16, maxReadCount)
	for i := range regs {
		regs[i] = uint16(i * 0x0101) //nolint:gosec // i < 125
	}
	return regs
}

// The largest legal FC03 response sits next to the MaxPDULen bound: PDU
// 252 bytes, MBAP length field 253, frame 259 bytes.
func TestLargestFC03ResponseFrame(t *testing.T) {
	frame := loadFixture(t, "fc03_resp_addr00000_count125_tid0004_uidf7")
	if len(frame) != HeaderLen+2+2*maxReadCount || frame[4] != 0 || frame[5] != 253 {
		t.Fatalf("golden frame shape: %d bytes, length field %d", len(frame), int(frame[4])<<8|int(frame[5]))
	}
	h, err := DecodeHeader(frame)
	if err != nil {
		t.Fatal(err)
	}
	if h.Length() != 252 || h.TransactionID != 0x0004 || h.UnitID != 0xF7 {
		t.Fatalf("unexpected header: %+v len=%d", h, h.Length())
	}
	pdu := frame[HeaderLen:]
	regs, err := DecodeReadHoldingResponse(pdu)
	if err != nil {
		t.Fatal(err)
	}
	want := maxRegs()
	if len(regs) != len(want) {
		t.Fatalf("len: got %d, want %d", len(regs), len(want))
	}
	for i := range regs {
		if regs[i] != want[i] {
			t.Fatalf("reg[%d]: got 0x%04x, want 0x%04x", i, regs[i], want[i])
		}
	}
	again, err := EncodeFrame(0x0004, 0xF7, pdu)
	if err != nil || !bytes.Equal(again, frame) {
		t.Fatalf("re-encode: %v\n got: % x\nwant: % x", err, again, frame)
	}
}

func TestFC03CountOutOfRange(t *testing.T) {
	for _, n := range []uint16{0, 126, 1000} {
		if _, err := EncodeReadHoldingRegisters(0, n); !errors.Is(err, ErrCountOutOfRange) {
			t.Fatalf("count=%d: expected ErrCountOutOfRange, got %v", n, err)
		}
	}
}

// AP §6.3: starting address + quantity beyond the 65536-register space is
// an ILLEGAL DATA ADDRESS on the device; the encoder refuses to send it.
func TestFC03AddressRangeOverflow(t *testing.T) {
	for _, c := range []struct{ addr, count uint16 }{{0xFFFF, 2}, {0xFF90, 125}, {0x8000, 125}} {
		_, err := EncodeReadHoldingRegisters(c.addr, c.count)
		if int(c.addr)+int(c.count) > 0x10000 {
			if !errors.Is(err, ErrAddressOutOfRange) {
				t.Errorf("addr=%d count=%d: want ErrAddressOutOfRange, got %v", c.addr, c.count, err)
			}
		} else if err != nil {
			t.Errorf("addr=%d count=%d: in range, got %v", c.addr, c.count, err)
		}
	}
	if _, err := EncodeReadHoldingRegisters(0xFFFF, 1); err != nil {
		t.Fatalf("last register alone: %v", err)
	}
	if _, err := EncodeReadHoldingRegisters(0xFF83, 125); err != nil {
		t.Fatalf("125 registers ending at 65535: %v", err)
	}
}

func TestEncodeFrameEmptyPDU(t *testing.T) {
	if _, err := EncodeFrame(1, 1, nil); !errors.Is(err, ErrEmptyPDU) {
		t.Fatalf("want ErrEmptyPDU, got %v", err)
	}
}

func TestEncodeFrameOversizedPDU(t *testing.T) {
	if _, err := EncodeFrame(1, 1, make([]byte, MaxPDULen+1)); !errors.Is(err, ErrPDUTooLong) {
		t.Fatalf("want ErrPDUTooLong for a PDU above MaxPDULen, got %v", err)
	}
}

// --- header decoding --------------------------------------------------------

func TestDecodeHeader(t *testing.T) {
	frame := loadFixture(t, "fc03_req__addr11000_count2_tid0002_uidf7")
	h, err := DecodeHeader(frame)
	if err != nil {
		t.Fatal(err)
	}
	if h.TransactionID != 0x0002 || h.UnitID != 0xF7 || h.Length() != 5 {
		t.Fatalf("unexpected header: %+v len=%d", h, h.Length())
	}
}

func TestDecodeHeaderShort(t *testing.T) {
	if _, err := DecodeHeader([]byte{0x00, 0x01, 0x00}); !errors.Is(err, ErrShortFrame) {
		t.Fatalf("want ErrShortFrame, got %v", err)
	}
}

func TestDecodeHeaderBadProtocolID(t *testing.T) {
	bad := []byte{0x00, 0x01, 0x00, 0x01 /* nonzero */, 0x00, 0x06, 0xF7}
	if _, err := DecodeHeader(bad); !errors.Is(err, ErrBadProtocolID) {
		t.Fatalf("want ErrBadProtocolID, got %v", err)
	}
}

func TestDecodeHeaderDeclaredLengthOutOfRange(t *testing.T) {
	for _, declared := range []uint16{0, 1, MaxPDULen + 2, 0xFFFF} {
		buf := []byte{0x00, 0x01, 0x00, 0x00, byte(declared >> 8), byte(declared), 0xF7}
		if _, err := DecodeHeader(buf); !errors.Is(err, ErrLengthOutOfRange) {
			t.Errorf("declared=%d: want ErrLengthOutOfRange, got %v", declared, err)
		}
	}
}

// --- response decoding ------------------------------------------------------

func TestDecodeFC03Response(t *testing.T) {
	cases := []struct {
		name string
		fix  string
		want []uint16
	}{
		{
			"i32_minus500",
			"fc03_resp_addr11000_count2_tid0002_uidf7",
			[]uint16{0xFFFF, 0xFE0C},
		},
		{
			"str_mtec_sn",
			"fc03_resp_addr10000_count8_tid0001_uidf7",
			[]uint16{0x4D2D, 0x5445, 0x432D, 0x534E, 0x0000, 0x0000, 0x0000, 0x0000},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			frame := loadFixture(t, tc.fix)
			h, err := DecodeHeader(frame)
			if err != nil {
				t.Fatal(err)
			}
			pdu := frame[HeaderLen : HeaderLen+h.Length()]
			regs, err := DecodeReadHoldingResponse(pdu)
			if err != nil {
				t.Fatal(err)
			}
			if len(regs) != len(tc.want) {
				t.Fatalf("len: got %d, want %d", len(regs), len(tc.want))
			}
			for i := range regs {
				if regs[i] != tc.want[i] {
					t.Fatalf("reg[%d]: got 0x%04x, want 0x%04x", i, regs[i], tc.want[i])
				}
			}
		})
	}
}

func TestDecodeFC06Response(t *testing.T) {
	cases := []struct {
		fix       string
		addr, val uint16
	}{
		{"fc06_resp_addr52000_val0001_tid0010_uidf7", 52000, 1},
		{"fc06_resp_addr65535_valffff_tid0011_uidf7", 0xFFFF, 0xFFFF},
	}
	for _, tc := range cases {
		frame := loadFixture(t, tc.fix)
		h, err := DecodeHeader(frame)
		if err != nil {
			t.Fatal(err)
		}
		addr, val, err := DecodeWriteSingleResponse(frame[HeaderLen : HeaderLen+h.Length()])
		if err != nil {
			t.Fatal(err)
		}
		if addr != tc.addr || val != tc.val {
			t.Fatalf("%s: got addr=%d val=%d, want %d/%d", tc.fix, addr, val, tc.addr, tc.val)
		}
	}
}

func TestDecodeFC03Exception(t *testing.T) {
	cases := []struct {
		fix  string
		code byte
	}{
		{"fc03_exc__code1_illegal_function_tid0005_uidf7", ExceptionIllegalFunction},
		{"fc03_exc__code2_illegal_addr_tid0005_uidf7", ExceptionIllegalDataAddress},
		{"fc03_exc__code3_illegal_value_tid0005_uidf7", ExceptionIllegalDataValue},
		{"fc03_exc__code4_slave_failure_tid0005_uidf7", ExceptionSlaveDeviceFailure},
		{"fc03_exc__code5_acknowledge_tid0005_uidf7", ExceptionAcknowledge},
		{"fc03_exc__code6_server_busy_tid0005_uidf7", ExceptionSlaveDeviceBusy},
		{"fc03_exc__code8_memory_parity_tid0005_uidf7", ExceptionMemoryParityError},
		{"fc03_exc__code10_gateway_path_tid0005_uidf7", ExceptionGatewayPathUnavailable},
		{"fc03_exc__code11_gateway_target_tid0005_uidf7", ExceptionGatewayTargetFailed},
	}
	for _, tc := range cases {
		t.Run(tc.fix, func(t *testing.T) {
			frame := loadFixture(t, tc.fix)
			h, err := DecodeHeader(frame)
			if err != nil {
				t.Fatal(err)
			}
			pdu := frame[HeaderLen : HeaderLen+h.Length()]
			_, err = DecodeReadHoldingResponse(pdu)
			var exc *ExceptionError
			if !errors.As(err, &exc) {
				t.Fatalf("want *ExceptionError, got %T (%v)", err, err)
			}
			if exc.Function != FCReadHoldingRegisters || exc.ExceptionCode != tc.code {
				t.Fatalf("unexpected exception: %+v", exc)
			}
		})
	}
}

func TestDecodeFC06Exception(t *testing.T) {
	frame := loadFixture(t, "fc06_exc__code2_illegal_addr_tid0010_uidf7")
	h, err := DecodeHeader(frame)
	if err != nil {
		t.Fatal(err)
	}
	_, _, err = DecodeWriteSingleResponse(frame[HeaderLen : HeaderLen+h.Length()])
	var exc *ExceptionError
	if !errors.As(err, &exc) {
		t.Fatalf("want *ExceptionError, got %T (%v)", err, err)
	}
	if exc.Function != FCWriteSingleRegister || exc.ExceptionCode != ExceptionIllegalDataAddress {
		t.Fatalf("unexpected exception: %+v", exc)
	}
}

// --- malformed payloads -----------------------------------------------------

func TestDecodeFC03BadByteCount(t *testing.T) {
	// Function-code byte then a deliberately odd byte-count
	pdu := []byte{0x03, 0x03, 0xAA, 0xBB, 0xCC}
	if _, err := DecodeReadHoldingResponse(pdu); !errors.Is(err, ErrOddByteCount) {
		t.Fatalf("want ErrOddByteCount, got %v", err)
	}
}

func TestDecodeFC03ShortPDU(t *testing.T) {
	if _, err := DecodeReadHoldingResponse([]byte{0x03}); !errors.Is(err, ErrShortPDU) {
		t.Fatalf("want ErrShortPDU, got %v", err)
	}
}

func TestDecodeFC03ZeroByteCount(t *testing.T) {
	// Spec-invalid: an FC03 response must carry at least one register.
	if _, err := DecodeReadHoldingResponse([]byte{0x03, 0x00}); !errors.Is(err, ErrShortPDU) {
		t.Fatalf("want ErrShortPDU for zero byte-count, got %v", err)
	}
}

func TestDecodeFC03LengthMismatch(t *testing.T) {
	// byte-count says 4, but only 2 data bytes follow.
	pdu := []byte{0x03, 0x04, 0xAA, 0xBB}
	if _, err := DecodeReadHoldingResponse(pdu); !errors.Is(err, ErrLengthMismatch) {
		t.Fatalf("want ErrLengthMismatch, got %v", err)
	}
}

func TestDecodeFC06LengthMismatch(t *testing.T) {
	if _, _, err := DecodeWriteSingleResponse([]byte{0x06, 0x00, 0x01}); !errors.Is(err, ErrLengthMismatch) {
		t.Fatalf("want ErrLengthMismatch, got %v", err)
	}
}

func TestRequireFunctionShortExceptionPDU(t *testing.T) {
	// Exception function code but the exception-code byte is missing.
	err := requireFunction([]byte{0x83}, FCReadHoldingRegisters)
	if !errors.Is(err, ErrShortPDU) {
		t.Fatalf("want ErrShortPDU, got %v", err)
	}
}

// AP §7 and the §6.x error tables: an exception response is exactly the
// function code with the high bit set and one exception-code byte.
func TestExceptionPDUMustBeTwoBytes(t *testing.T) {
	for _, pdu := range [][]byte{{0x83, 0x02, 0xFF}, {0x83, 0x02, 0xDE, 0xAD, 0xBE, 0xEF}} {
		if _, err := DecodeReadHoldingResponse(pdu); !errors.Is(err, ErrLengthMismatch) {
			t.Errorf("FC03 % x: want ErrLengthMismatch, got %v", pdu, err)
		}
	}
	if _, _, err := DecodeWriteSingleResponse([]byte{0x86, 0x02, 0x00}); !errors.Is(err, ErrLengthMismatch) {
		t.Errorf("FC06 3-byte exception: want ErrLengthMismatch, got %v", err)
	}
}

func TestRequireFunctionEmptyPDU(t *testing.T) {
	if err := requireFunction(nil, FCReadHoldingRegisters); !errors.Is(err, ErrEmptyPDU) {
		t.Fatalf("want ErrEmptyPDU, got %v", err)
	}
}

func TestExceptionErrorMessages(t *testing.T) {
	cases := []struct {
		code byte
		want string
	}{
		{ExceptionIllegalFunction, "illegal function"},
		{ExceptionIllegalDataAddress, "illegal data address"},
		{ExceptionIllegalDataValue, "illegal data value"},
		{ExceptionSlaveDeviceFailure, "server device failure"},
		{ExceptionAcknowledge, "acknowledge"},
		{ExceptionSlaveDeviceBusy, "server device busy"},
		{ExceptionMemoryParityError, "memory parity error"},
		{ExceptionGatewayPathUnavailable, "gateway path unavailable"},
		{ExceptionGatewayTargetFailed, "gateway target failed to respond"},
		{0x7F, "unknown"},
	}
	for _, tc := range cases {
		e := &ExceptionError{Function: FCReadHoldingRegisters, ExceptionCode: tc.code}
		if got := e.Error(); !strings.Contains(got, tc.want) {
			t.Errorf("code 0x%02x: message %q does not contain %q", tc.code, got, tc.want)
		}
	}
}

func TestDecodeFC03WrongFunction(t *testing.T) {
	pdu := []byte{0x04, 0x02, 0x00, 0x01}
	err := requireFunction(pdu, FCReadHoldingRegisters)
	if !errors.Is(err, ErrWrongFunction) {
		t.Fatalf("want ErrWrongFunction, got %v", err)
	}
}

// --- round-trip via encoder + decoder --------------------------------------

func TestRoundTripFC03(t *testing.T) {
	req, err := EncodeReadHoldingRegisters(31000, 6)
	if err != nil {
		t.Fatal(err)
	}
	frame, err := EncodeFrame(42, 247, req)
	if err != nil {
		t.Fatal(err)
	}
	h, err := DecodeHeader(frame)
	if err != nil {
		t.Fatal(err)
	}
	if h.TransactionID != 42 || h.UnitID != 247 || h.Length() != len(req) {
		t.Fatalf("header mismatch: %+v", h)
	}
}
