// Package renderclient habla el protocolo de frames documentado del renderizador
// persistente (docs/renderer/ipc-protocol.md).
//
// El renderizador es un único proceso duradero al que se llega por stdin/stdout
// con frames prefijados por longitud: cabecera de 32 bytes y después un payload
// JSON o binario. Nada de lo que devuelve el motor se da por bueno:
//
//   - una longitud declarada se rechaza antes de reservar sus bytes;
//   - se cruzan magia, versión, tipo y los dos campos de longitud;
//   - una respuesta debe llevar el id que se pidió;
//   - la geometría se valida contra el viewport antes de dibujarla y el texto con
//     caracteres de control se rechaza.
//
// Los payloads binarios siguen siendo binarios. Una respuesta de render es un
// frame binario con el PNG seguido de sus metadatos JSON, nunca Base64 en JSON.
package renderclient

import (
	"encoding/binary"
	"fmt"
	"io"
)

const (
	// ProtocolVersion es la única versión de frame que habla este cliente.
	ProtocolVersion uint8 = 1
	// DefaultMaxFrameBytes acota el payload de un frame en ambas direcciones.
	DefaultMaxFrameBytes = 16 << 20

	magic = "MRP1"
	// headerBytes es la cabecera fija anterior a cada payload.
	headerBytes = 32
	// frameOverhead es la cabecera sin su campo de longitud inicial, porque
	// frame_length cuenta todo lo que sigue a frame_length.
	frameOverhead = headerBytes - 4
	// maxBinaryFrames acota los frames binarios de una respuesta. Con los bytes
	// de imagen, una respuesta lleva uno por imagen seleccionada; el tope real lo
	// pone el presupuesto de bytes y la cuenta de `<img>`.
	maxBinaryFrames = 64
)

// frameKind es el byte de tipo de frame.
type frameKind uint8

const (
	frameRequestJSON    frameKind = 1
	frameResponseJSON   frameKind = 2
	frameRequestBinary  frameKind = 3
	frameResponseBinary frameKind = 4
)

func (k frameKind) String() string {
	switch k {
	case frameRequestJSON:
		return "request-json"
	case frameResponseJSON:
		return "response-json"
	case frameRequestBinary:
		return "request-binary"
	case frameResponseBinary:
		return "response-binary"
	}
	return fmt.Sprintf("unknown(%d)", byte(k))
}

// frame es un frame del protocolo, prefijado por longitud.
type frame struct {
	kind      frameKind
	sequence  uint64
	requestID uint64
	payload   []byte
}

// ProtocolError es un frame o un payload que el cliente rechazó. Code es estable
// para que llamadores y pruebas ramifiquen por él, igual que el cliente Rust.
type ProtocolError struct {
	Code    string
	Message string
	// Fatal indica que el flujo ya no se puede resincronizar.
	Fatal bool
}

func (e *ProtocolError) Error() string {
	if e == nil {
		return ""
	}
	return "renderclient: " + e.Code + ": " + e.Message
}

func protocolErrorf(code string, fatal bool, format string, args ...any) *ProtocolError {
	return &ProtocolError{Code: code, Message: fmt.Sprintf(format, args...), Fatal: fatal}
}

// encodeFrame construye un frame y rechaza un payload por encima del límite. El
// límite se comprueba también aquí: un cliente que solo confiara en el lector
// podría enviar un mensaje que el servidor debe rechazar.
func encodeFrame(f frame, maxPayload int) ([]byte, error) {
	if maxPayload <= 0 {
		maxPayload = DefaultMaxFrameBytes
	}
	if len(f.payload) > maxPayload {
		return nil, protocolErrorf("frame_too_large", true, "payload is %d bytes, limit is %d", len(f.payload), maxPayload)
	}
	out := make([]byte, headerBytes+len(f.payload))
	binary.BigEndian.PutUint32(out[0:4], uint32(frameOverhead+len(f.payload)))
	copy(out[4:8], magic)
	out[8] = ProtocolVersion
	out[9] = byte(f.kind)
	// Los flags siguen a cero: el protocolo no define ninguno todavía.
	binary.BigEndian.PutUint64(out[12:20], f.sequence)
	binary.BigEndian.PutUint64(out[20:28], f.requestID)
	binary.BigEndian.PutUint32(out[28:32], uint32(len(f.payload)))
	copy(out[headerBytes:], f.payload)
	return out, nil
}

// decodeFrame lee un frame. io.EOF solo se devuelve para un final limpio entre
// frames; cualquier otra cosa es un rechazo y el llamador debe tratarla como una
// sesión rota.
func decodeFrame(r io.Reader, maxPayload int) (frame, error) {
	if maxPayload <= 0 {
		maxPayload = DefaultMaxFrameBytes
	}
	var length [4]byte
	if _, err := io.ReadFull(r, length[:]); err != nil {
		if err == io.EOF {
			return frame{}, io.EOF
		}
		if err == io.ErrUnexpectedEOF {
			return frame{}, protocolErrorf("truncated_frame", true, "stream ended inside the length prefix")
		}
		return frame{}, protocolErrorf("io_error", true, "%v", err)
	}
	frameLength := int(binary.BigEndian.Uint32(length[:]))
	if frameLength < frameOverhead {
		return frame{}, protocolErrorf("malformed_frame", true, "frame length %d is shorter than the header", frameLength)
	}
	payloadLength := frameLength - frameOverhead
	if payloadLength > maxPayload {
		// Solo se lee la cabecera fija. El payload nunca se reserva, así que una
		// longitud hostil no puede hacer que este proceso lo asigne.
		head := make([]byte, frameOverhead)
		if _, err := io.ReadFull(r, head); err != nil {
			return frame{}, protocolErrorf("truncated_frame", true, "stream ended inside the header")
		}
		id := binary.BigEndian.Uint64(head[16:24])
		return frame{}, protocolErrorf("frame_too_large", true, "request %d declared %d payload bytes, limit is %d", id, payloadLength, maxPayload)
	}
	body := make([]byte, frameLength)
	if _, err := io.ReadFull(r, body); err != nil {
		return frame{}, protocolErrorf("truncated_frame", true, "%v", err)
	}
	if string(body[0:4]) != magic {
		return frame{}, protocolErrorf("malformed_frame", true, "bad magic %q", body[0:4])
	}
	if declared := int(binary.BigEndian.Uint32(body[24:28])); declared != payloadLength {
		return frame{}, protocolErrorf("malformed_frame", true, "payload length %d disagrees with frame length %d", declared, payloadLength)
	}
	if body[4] != ProtocolVersion {
		return frame{}, protocolErrorf("unsupported_version", true, "server speaks version %d, client speaks %d", body[4], ProtocolVersion)
	}
	kind := frameKind(body[5])
	switch kind {
	case frameRequestJSON, frameResponseJSON, frameRequestBinary, frameResponseBinary:
	default:
		return frame{}, protocolErrorf("malformed_frame", true, "unknown frame kind %d", body[5])
	}
	return frame{
		kind:      kind,
		sequence:  binary.BigEndian.Uint64(body[8:16]),
		requestID: binary.BigEndian.Uint64(body[16:24]),
		payload:   body[headerBytes-4:],
	}, nil
}
