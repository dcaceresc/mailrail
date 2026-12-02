package renderclient

import (
	"bytes"
	"encoding/binary"
	"io"
	"strings"
	"testing"
)

func TestFrameRoundTripsWithItsDocumentedHeader(t *testing.T) {
	encoded, err := encodeFrame(frame{kind: frameRequestJSON, sequence: 9, requestID: 42, payload: []byte(`{"op":"x"}`)}, 1024)
	if err != nil {
		t.Fatalf("encode: %v", err)
	}
	if got, want := len(encoded), headerBytes+len(`{"op":"x"}`); got != want {
		t.Fatalf("frame is %d bytes, want %d", got, want)
	}
	if declared := int(binary.BigEndian.Uint32(encoded[0:4])); declared != len(encoded)-4 {
		t.Fatalf("frame_length = %d, want %d", declared, len(encoded)-4)
	}
	if string(encoded[4:8]) != magic {
		t.Fatalf("magic = %q", encoded[4:8])
	}
	if encoded[8] != ProtocolVersion {
		t.Fatalf("version = %d", encoded[8])
	}
	if encoded[9] != byte(frameRequestJSON) {
		t.Fatalf("kind = %d", encoded[9])
	}
	if flags := binary.BigEndian.Uint16(encoded[10:12]); flags != 0 {
		t.Fatalf("flags = %d", flags)
	}
	if sequence := binary.BigEndian.Uint64(encoded[12:20]); sequence != 9 {
		t.Fatalf("sequence = %d", sequence)
	}
	if id := binary.BigEndian.Uint64(encoded[20:28]); id != 42 {
		t.Fatalf("request id = %d", id)
	}
	if payloadLength := binary.BigEndian.Uint32(encoded[28:32]); int(payloadLength) != len(`{"op":"x"}`) {
		t.Fatalf("payload length = %d", payloadLength)
	}
	reader := bytes.NewReader(encoded)
	decoded, err := decodeFrame(reader, 1024)
	if err != nil {
		t.Fatalf("decode: %v", err)
	}
	if decoded.kind != frameRequestJSON || decoded.sequence != 9 || decoded.requestID != 42 || string(decoded.payload) != `{"op":"x"}` {
		t.Fatalf("round trip lost fields: %+v", decoded)
	}
	if _, err := decodeFrame(reader, 1024); err != io.EOF {
		t.Fatalf("a second read must report a clean end, got %v", err)
	}
}

func TestFrameRefusesAnOversizedLengthBeforeReadingThePayload(t *testing.T) {
	// Solo se entrega la cabecera fija. Un lector que reservara el payload declarado
	// informaría una truncación en vez del rechazo real.
	header := make([]byte, headerBytes)
	binary.BigEndian.PutUint32(header[0:4], 0xFFFFFFF0)
	copy(header[4:8], magic)
	header[8] = ProtocolVersion
	header[9] = byte(frameResponseJSON)
	binary.BigEndian.PutUint64(header[20:28], 77)
	binary.BigEndian.PutUint32(header[28:32], 0xFFFFFFF0-frameOverhead)
	_, err := decodeFrame(bytes.NewReader(header), 4096)
	protocol, ok := err.(*ProtocolError)
	if !ok {
		t.Fatalf("oversized frame error is %T, want *ProtocolError", err)
	}
	if protocol.Code != "frame_too_large" || !protocol.Fatal {
		t.Fatalf("error = %+v, want a fatal frame_too_large", protocol)
	}
	if !strings.Contains(protocol.Message, "77") {
		t.Fatalf("refusal does not name the request: %q", protocol.Message)
	}
}

func TestFrameRefusesBrokenHeaders(t *testing.T) {
	valid := func() []byte {
		encoded, err := encodeFrame(frame{kind: frameResponseJSON, sequence: 1, requestID: 5, payload: []byte("{}")}, 1024)
		if err != nil {
			t.Fatalf("encode: %v", err)
		}
		return encoded
	}
	for name, testCase := range map[string]struct {
		mutate func([]byte) []byte
		code   string
	}{
		"magic":   {func(b []byte) []byte { copy(b[4:8], "XXXX"); return b }, "malformed_frame"},
		"version": {func(b []byte) []byte { b[8] = 2; return b }, "unsupported_version"},
		"kind":    {func(b []byte) []byte { b[9] = 9; return b }, "malformed_frame"},
		"length disagreement": {func(b []byte) []byte {
			binary.BigEndian.PutUint32(b[28:32], 99)
			return b
		}, "malformed_frame"},
		"short frame": {func(b []byte) []byte {
			binary.BigEndian.PutUint32(b[0:4], 4)
			return b
		}, "malformed_frame"},
		"truncated payload": {func(b []byte) []byte { return b[:len(b)-1] }, "truncated_frame"},
	} {
		t.Run(name, func(t *testing.T) {
			_, err := decodeFrame(bytes.NewReader(testCase.mutate(valid())), 1024)
			protocol, ok := err.(*ProtocolError)
			if !ok {
				t.Fatalf("error is %T (%v), want *ProtocolError", err, err)
			}
			if protocol.Code != testCase.code {
				t.Fatalf("code = %q, want %q", protocol.Code, testCase.code)
			}
			if !protocol.Fatal {
				t.Fatal("a broken header must be fatal")
			}
		})
	}
}

func TestEncodeRefusesAPayloadAboveTheLimit(t *testing.T) {
	_, err := encodeFrame(frame{kind: frameRequestJSON, payload: bytes.Repeat([]byte("a"), 64)}, 16)
	protocol, ok := err.(*ProtocolError)
	if !ok {
		t.Fatalf("error is %T, want *ProtocolError", err)
	}
	if protocol.Code != "frame_too_large" {
		t.Fatalf("code = %q", protocol.Code)
	}
}
