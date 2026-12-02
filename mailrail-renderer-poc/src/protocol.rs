//! El framing versionado y prefijado por longitud que usan Mailrail y el
//! proceso renderizador.
//!
//! El renderizador es un proceso aparte para que una dependencia que escribe en
//! `stdout` no pueda corromper el protocolo. Los frames viajan por un canal
//! dedicado (fd 1 duplicado antes de arrancar Blitz, con `stderr` movido a fd 1),
//! y cada frame lleva su longitud y se describe a sí mismo. Los payloads binarios
//! (PNG, bytes de imagen) viajan en frames binarios; los frames JSON solo llevan
//! metadatos y mensajes de control.
//!
//! ```text
//! offset  size  campo
//! 0       4     frame_length (u32 BE): bytes tras este campo, cabecera + payload
//! 4       4     magia "MRP1"
//! 8       1     versión del protocolo (1)
//! 9       1     tipo (1 json de solicitud, 2 json de respuesta, 3 binario de
//!                solicitud, 4 binario de respuesta)
//! 10      2     flags (u16 BE, hoy siempre cero)
//! 12      8     secuencia (u64 BE, monótona por dirección)
//! 20      8     id de solicitud (u64 BE, 0 si no hay solicitud)
//! 28      4     longitud del payload (u32 BE)
//! 32      ...   payload
//! ```
//!
//! La cabecera ocupa 32 bytes; `frame_length` es `28 + payload_length`. Un lector
//! rechaza una longitud declarada por encima del límite configurado antes de
//! reservarla, así un frame malformado o hostil no puede hacer que el renderizador
//! reserve memoria.

use std::fmt;
use std::io::{self, Read, Write};

/// Bytes de magia en el offset 4 de cada frame.
pub const MAGIC: [u8; 4] = *b"MRP1";
/// La única versión de protocolo que habla esta compilación.
pub const VERSION: u8 = 1;
/// Bytes de cabecera antes del payload.
pub const HEADER_BYTES: usize = 32;
/// Payload máximo por defecto en ambas direcciones: 16 MiB.
pub const DEFAULT_MAX_FRAME_BYTES: usize = 16 * 1024 * 1024;

/// Qué transporta un frame.
#[derive(Debug, Clone, Copy, PartialEq, Eq)]
#[repr(u8)]
pub enum FrameKind {
    /// Cuerpo de solicitud: un objeto JSON.
    RequestJson = 1,
    /// Cuerpo de respuesta: un objeto JSON.
    ResponseJson = 2,
    /// Payload binario de solicitud que sigue a su solicitud JSON.
    RequestBinary = 3,
    /// Payload binario de respuesta que precede a su respuesta JSON.
    ResponseBinary = 4,
}

impl FrameKind {
    pub fn from_u8(raw: u8) -> Option<Self> {
        match raw {
            1 => Some(FrameKind::RequestJson),
            2 => Some(FrameKind::ResponseJson),
            3 => Some(FrameKind::RequestBinary),
            4 => Some(FrameKind::ResponseBinary),
            _ => None,
        }
    }

    pub fn as_str(self) -> &'static str {
        match self {
            FrameKind::RequestJson => "request-json",
            FrameKind::ResponseJson => "response-json",
            FrameKind::RequestBinary => "request-binary",
            FrameKind::ResponseBinary => "response-binary",
        }
    }
}

/// Un frame en el cable.
#[derive(Debug, Clone, PartialEq, Eq)]
pub struct Frame {
    pub version: u8,
    pub kind: FrameKind,
    pub flags: u16,
    pub sequence: u64,
    pub request_id: u64,
    pub payload: Vec<u8>,
}

impl Frame {
    /// Un frame JSON; el llamador serializa el objeto.
    pub fn json(kind: FrameKind, sequence: u64, request_id: u64, payload: Vec<u8>) -> Self {
        Self {
            version: VERSION,
            kind,
            flags: 0,
            sequence,
            request_id,
            payload,
        }
    }

    /// Un frame binario.
    pub fn binary(kind: FrameKind, sequence: u64, request_id: u64, payload: Vec<u8>) -> Self {
        Self::json(kind, sequence, request_id, payload)
    }

    /// Escribe este frame y rechaza un payload mayor que `max_payload`.
    pub fn write<W: Write>(&self, writer: &mut W, max_payload: usize) -> Result<(), FrameError> {
        if self.payload.len() > max_payload {
            return Err(FrameError::too_large(self.request_id, self.payload.len(), max_payload));
        }
        let frame_length = HEADER_BYTES - 4 + self.payload.len();
        let frame_length = u32::try_from(frame_length).map_err(|_| {
            FrameError::too_large(self.request_id, self.payload.len(), max_payload)
        })?;
        let payload_length = u32::try_from(self.payload.len()).map_err(|_| {
            FrameError::too_large(self.request_id, self.payload.len(), max_payload)
        })?;

        let mut header = [0_u8; HEADER_BYTES];
        header[0..4].copy_from_slice(&frame_length.to_be_bytes());
        header[4..8].copy_from_slice(&MAGIC);
        header[8] = self.version;
        header[9] = self.kind as u8;
        header[10..12].copy_from_slice(&self.flags.to_be_bytes());
        header[12..20].copy_from_slice(&self.sequence.to_be_bytes());
        header[20..28].copy_from_slice(&self.request_id.to_be_bytes());
        header[28..32].copy_from_slice(&payload_length.to_be_bytes());
        writer
            .write_all(&header)
            .and_then(|()| writer.write_all(&self.payload))
            .and_then(|()| writer.flush())
            .map_err(|error| FrameError::io(self.request_id, error))
    }

    /// Lee un frame, o `None` cuando el flujo termina limpiamente entre frames.
    pub fn read<R: Read>(reader: &mut R, max_payload: usize) -> Result<Option<Frame>, FrameError> {
        let mut length_bytes = [0_u8; 4];
        let mut filled = 0_usize;
        while filled < length_bytes.len() {
            match reader.read(&mut length_bytes[filled..]) {
                Ok(0) if filled == 0 => return Ok(None),
                Ok(0) => {
                    return Err(FrameError::malformed(
                        0,
                        "stream ended inside the length prefix".to_string(),
                    ))
                }
                Ok(read) => filled += read,
                Err(error) if error.kind() == io::ErrorKind::Interrupted => continue,
                Err(error) => return Err(FrameError::io(0, error)),
            }
        }
        let frame_length = u32::from_be_bytes(length_bytes) as usize;
        let request_id = 0;
        if frame_length < HEADER_BYTES - 4 {
            return Err(FrameError::malformed(
                request_id,
                format!("frame length {frame_length} is shorter than the header"),
            ));
        }
        let payload_length = frame_length - (HEADER_BYTES - 4);
        if payload_length > max_payload {
            // Lee solo la cabecera fija, nunca el payload declarado, para que el
            // error pueda nombrar la solicitud sin reservar lo que se pidió.
            let mut header = [0_u8; HEADER_BYTES - 4];
            reader
                .read_exact(&mut header)
                .map_err(|error| FrameError::io(0, error))?;
            let mut id = [0_u8; 8];
            id.copy_from_slice(&header[16..24]);
            return Err(FrameError::too_large(
                u64::from_be_bytes(id),
                payload_length,
                max_payload,
            ));
        }

        let mut body = vec![0_u8; frame_length];
        reader
            .read_exact(&mut body)
            .map_err(|error| FrameError::io(request_id, error))?;

        let (request_id, declared_payload) = match body.len() {
            len if len >= HEADER_BYTES - 4 => {
                let mut id = [0_u8; 8];
                id.copy_from_slice(&body[16..24]);
                let mut declared = [0_u8; 4];
                declared.copy_from_slice(&body[24..28]);
                (u64::from_be_bytes(id), u32::from_be_bytes(declared) as usize)
            }
            _ => {
                return Err(FrameError::malformed(
                    request_id,
                    "frame is shorter than its header".to_string(),
                ))
            }
        };

        if body[0..4] != MAGIC {
            return Err(FrameError::malformed(
                request_id,
                format!("bad magic {:?}, expected MRP1", &body[0..4]),
            ));
        }
        if declared_payload != payload_length {
            return Err(FrameError::malformed(
                request_id,
                format!(
                    "payload length {declared_payload} disagrees with frame length {payload_length}"
                ),
            ));
        }
        let version = body[4];
        let Some(kind) = FrameKind::from_u8(body[5]) else {
            return Err(FrameError::malformed(
                request_id,
                format!("unknown frame kind {}", body[5]),
            ));
        };
        let mut flags = [0_u8; 2];
        flags.copy_from_slice(&body[6..8]);
        let mut sequence = [0_u8; 8];
        sequence.copy_from_slice(&body[8..16]);

        Ok(Some(Frame {
            version,
            kind,
            flags: u16::from_be_bytes(flags),
            sequence: u64::from_be_bytes(sequence),
            request_id,
            payload: body[HEADER_BYTES - 4..].to_vec(),
        }))
    }
}

/// Por qué no se pudo leer o escribir un frame.
#[derive(Debug, Clone, PartialEq, Eq)]
pub struct FrameError {
    /// Id de solicitud cuando la cabecera era legible; si no, 0.
    pub request_id: u64,
    /// Código estable para la respuesta de error estructurada.
    pub code: &'static str,
    /// Detalle legible; nunca se interpola por sí solo en un frame.
    pub message: String,
    /// Verdadero cuando el flujo no se puede resincronizar.
    pub fatal: bool,
}

impl FrameError {
    fn io(request_id: u64, error: io::Error) -> Self {
        Self {
            request_id,
            code: "io_error",
            message: error.to_string(),
            fatal: true,
        }
    }

    pub fn malformed(request_id: u64, message: String) -> Self {
        Self {
            request_id,
            code: "malformed_frame",
            message,
            fatal: true,
        }
    }

    pub fn too_large(request_id: u64, declared: usize, max: usize) -> Self {
        Self {
            request_id,
            code: "frame_too_large",
            message: format!("declared {declared} bytes, limit is {max}"),
            fatal: true,
        }
    }

    pub fn unsupported_version(request_id: u64, version: u8) -> Self {
        Self {
            request_id,
            code: "unsupported_version",
            message: format!("protocol version {version}, server speaks {VERSION}"),
            fatal: true,
        }
    }
}

impl fmt::Display for FrameError {
    fn fmt(&self, formatter: &mut fmt::Formatter<'_>) -> fmt::Result {
        write!(formatter, "{}: {}", self.code, self.message)
    }
}

impl std::error::Error for FrameError {}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn a_frame_round_trips_with_its_header() {
        let frame = Frame::json(FrameKind::RequestJson, 7, 42, b"{\"op\":\"x\"}".to_vec());
        let mut bytes = Vec::new();
        frame.write(&mut bytes, 1024).expect("frame writes");
        assert_eq!(
            u32::from_be_bytes(bytes[0..4].try_into().unwrap()) as usize,
            bytes.len() - 4
        );
        assert_eq!(&bytes[4..8], &MAGIC);
        assert_eq!(bytes[8], VERSION);

        let mut reader = io::Cursor::new(bytes);
        let read = Frame::read(&mut reader, 1024)
            .expect("frame reads")
            .expect("one frame");
        assert_eq!(read, frame);
        assert!(Frame::read(&mut reader, 1024).expect("clean EOF").is_none());
    }

    #[test]
    fn a_declared_length_above_the_limit_is_rejected_before_allocating() {
        // Cabecera fija completa y ningún payload: el lector puede inspeccionar
        // la cabecera para nombrar la solicitud, pero no debe reservar los 4 GiB
        // que pide el campo de longitud.
        let mut bytes = Vec::new();
        bytes.extend_from_slice(&(u32::MAX).to_be_bytes());
        bytes.extend_from_slice(&MAGIC);
        bytes.push(VERSION);
        bytes.push(FrameKind::RequestJson as u8);
        bytes.extend_from_slice(&0_u16.to_be_bytes());
        bytes.extend_from_slice(&0_u64.to_be_bytes());
        bytes.extend_from_slice(&99_u64.to_be_bytes());
        bytes.extend_from_slice(&(u32::MAX - 28).to_be_bytes());
        let error = Frame::read(&mut io::Cursor::new(bytes), 1024).unwrap_err();
        assert_eq!(error.code, "frame_too_large");
        assert_eq!(error.request_id, 99);
        assert!(error.fatal);
    }

    #[test]
    fn a_bad_magic_is_a_fatal_malformed_frame() {
        let frame = Frame::json(FrameKind::RequestJson, 0, 9, b"{}".to_vec());
        let mut bytes = Vec::new();
        frame.write(&mut bytes, 1024).expect("frame writes");
        bytes[4] = b'X';
        let error = Frame::read(&mut io::Cursor::new(bytes), 1024).unwrap_err();
        assert_eq!(error.code, "malformed_frame");
        assert_eq!(error.request_id, 9);
        assert!(error.fatal);
    }

    #[test]
    fn writing_above_the_limit_is_refused() {
        let frame = Frame::binary(FrameKind::ResponseBinary, 1, 5, vec![0; 64]);
        let error = frame.write(&mut Vec::new(), 16).unwrap_err();
        assert_eq!(error.code, "frame_too_large");
        assert_eq!(error.request_id, 5);
    }
}
