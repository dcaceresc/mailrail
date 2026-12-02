//! Minimal MIME reader for the fixture corpus.
//!
//! The proof of concept only needs the two things a mail renderer needs from a
//! message: the `text/html` body part and the `cid:` resources it references.
//! Parsing that by hand keeps the crate free of a MIME dependency and makes the
//! "nothing is fetched" rule easy to audit: every byte comes from this file.
//!
//! Supported transfer encodings: `7bit`, `8bit`, `binary`, `quoted-printable`
//! and `base64`. Nested `multipart/*` entities are walked recursively. Anything
//! else is reported as an error instead of being guessed.

use base64::Engine as _;

/// One leaf (non-multipart) body part of a message.
#[derive(Debug, Clone, PartialEq, Eq)]
pub struct MimePart {
    /// Lowercased media type, for example `text/html` or `image/png`.
    pub content_type: String,
    /// `Content-ID` without the angle brackets, when the part carries one.
    pub content_id: Option<String>,
    /// `Content-Type` charset parameter, lowercased.
    pub charset: Option<String>,
    /// Decoded bytes of the part.
    pub body: Vec<u8>,
}

/// The leaf parts of one message, in document order.
#[derive(Debug, Clone, Default, PartialEq, Eq)]
pub struct Mail {
    pub parts: Vec<MimePart>,
}

impl Mail {
    /// The part a message viewer would render: the first `text/html` leaf.
    pub fn html(&self) -> Option<&MimePart> {
        self.parts
            .iter()
            .find(|part| part.content_type == "text/html")
    }

    /// The first `text/plain` leaf, when the message has no `text/html` one.
    pub fn text(&self) -> Option<&MimePart> {
        self.parts
            .iter()
            .find(|part| part.content_type == "text/plain")
    }

    /// Every leaf whose media type starts with `image/`.
    pub fn images(&self) -> impl Iterator<Item = &MimePart> {
        self.parts
            .iter()
            .filter(|part| part.content_type.starts_with("image/"))
    }
}

/// Parse a message into its leaf parts.
pub fn parse_message(raw: &[u8]) -> Result<Mail, String> {
    let text = String::from_utf8_lossy(raw);
    let normalized = text.replace("\r\n", "\n");
    let mut mail = Mail::default();
    parse_entity(&normalized, &mut mail)?;
    if mail.parts.is_empty() {
        return Err("mime: message has no body parts".to_string());
    }
    Ok(mail)
}

fn parse_entity(entity: &str, mail: &mut Mail) -> Result<(), String> {
    let (head, body) = split_headers(entity);
    let content_type = header(head, "content-type").unwrap_or_else(|| "text/plain".to_string());
    let media_type = content_type
        .split(';')
        .next()
        .unwrap_or(&content_type)
        .trim()
        .to_ascii_lowercase();

    if media_type.starts_with("multipart/") {
        let boundary = parameter(&content_type, "boundary")
            .ok_or_else(|| format!("mime: {media_type} without a boundary parameter"))?;
        for part in split_multipart(body, &boundary)? {
            parse_entity(&part, mail)?;
        }
        return Ok(());
    }

    let encoding = header(head, "content-transfer-encoding")
        .unwrap_or_else(|| "7bit".to_string())
        .trim()
        .to_ascii_lowercase();
    let decoded = decode_transfer_encoding(&encoding, body)?;
    mail.parts.push(MimePart {
        content_type: media_type,
        content_id: header(head, "content-id").map(|value| normalize_content_id(&value)),
        charset: parameter(&content_type, "charset").map(|value| value.to_ascii_lowercase()),
        body: decoded,
    });
    Ok(())
}

/// Split an entity into its header block and body at the first blank line.
fn split_headers(entity: &str) -> (&str, &str) {
    match entity.find("\n\n") {
        Some(index) => (&entity[..index], &entity[index + 2..]),
        None => (entity, ""),
    }
}

/// Read one header value, unfolding continuation lines.
///
/// Only the matching header's continuations are joined; a folded line that
/// belongs to a different header can never leak into the value.
fn header(head: &str, name: &str) -> Option<String> {
    let mut result: Option<String> = None;
    let mut capturing = false;
    for line in head.lines() {
        if line.starts_with(' ') || line.starts_with('\t') {
            if capturing {
                if let Some(value) = result.as_mut() {
                    value.push(' ');
                    value.push_str(line.trim());
                }
            }
            continue;
        }
        let (key, value) = match line.split_once(':') {
            Some(pair) => pair,
            None => {
                capturing = false;
                continue;
            }
        };
        capturing = key.trim().eq_ignore_ascii_case(name) && result.is_none();
        if capturing {
            result = Some(value.trim().to_string());
        }
    }
    result
}

/// Read one `; name=value` parameter from a header value, unquoting it.
fn parameter<'a>(value: &'a str, name: &str) -> Option<&'a str> {
    for section in value.split(';').skip(1) {
        let (key, raw) = match section.split_once('=') {
            Some(pair) => pair,
            None => continue,
        };
        if !key.trim().eq_ignore_ascii_case(name) {
            continue;
        }
        let raw = raw.trim();
        let unquoted = raw
            .strip_prefix('"')
            .and_then(|rest| rest.strip_suffix('"'))
            .unwrap_or(raw);
        return Some(unquoted);
    }
    None
}

fn normalize_content_id(raw: &str) -> String {
    raw.trim()
        .trim_start_matches('<')
        .trim_end_matches('>')
        .trim()
        .to_string()
}

/// Split a multipart body on its boundary lines, dropping the preamble.
fn split_multipart(body: &str, boundary: &str) -> Result<Vec<String>, String> {
    let delimiter = format!("--{boundary}");
    let closing = format!("--{boundary}--");
    let mut parts: Vec<String> = Vec::new();
    let mut current: Option<String> = None;

    for line in body.lines() {
        let trimmed = line.trim_end();
        if trimmed == delimiter {
            if let Some(part) = current.take() {
                parts.push(part);
            }
            current = Some(String::new());
            continue;
        }
        if trimmed == closing {
            if let Some(part) = current.take() {
                parts.push(part);
            }
            break;
        }
        if let Some(part) = current.as_mut() {
            part.push_str(trimmed);
            part.push('\n');
        }
    }
    if let Some(part) = current.take() {
        parts.push(part);
    }

    if parts.is_empty() {
        return Err(format!("mime: no parts found for boundary {boundary}"));
    }
    Ok(parts)
}

fn decode_transfer_encoding(encoding: &str, body: &str) -> Result<Vec<u8>, String> {
    match encoding {
        "7bit" | "8bit" | "binary" | "" => Ok(body.as_bytes().to_vec()),
        "quoted-printable" => Ok(decode_quoted_printable(body)),
        "base64" => {
            let compact: String = body.chars().filter(|c| !c.is_ascii_whitespace()).collect();
            base64::engine::general_purpose::STANDARD
                .decode(compact.as_bytes())
                .map_err(|error| format!("mime: invalid base64 body: {error}"))
        }
        other => Err(format!("mime: unsupported transfer encoding {other}")),
    }
}

fn decode_quoted_printable(body: &str) -> Vec<u8> {
    let bytes = body.as_bytes();
    let mut out = Vec::with_capacity(bytes.len());
    let mut index = 0;
    while index < bytes.len() {
        if bytes[index] != b'=' {
            out.push(bytes[index]);
            index += 1;
            continue;
        }
        // Soft line break: "=" at the end of a line joins both lines.
        if bytes.get(index + 1) == Some(&b'\n') {
            index += 2;
            continue;
        }
        if index + 2 < bytes.len() {
            if let (Some(high), Some(low)) = (hex_digit(bytes[index + 1]), hex_digit(bytes[index + 2]))
            {
                out.push(high * 16 + low);
                index += 3;
                continue;
            }
        }
        // A stray "=" is literal data, not a malformed escape.
        out.push(b'=');
        index += 1;
    }
    out
}

fn hex_digit(byte: u8) -> Option<u8> {
    match byte {
        b'0'..=b'9' => Some(byte - b'0'),
        b'a'..=b'f' => Some(byte - b'a' + 10),
        b'A'..=b'F' => Some(byte - b'A' + 10),
        _ => None,
    }
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn decodes_quoted_printable_soft_breaks_and_escapes() {
        let decoded = decode_quoted_printable("a=3Db=\nc\r\nd");
        assert_eq!(String::from_utf8(decoded).unwrap(), "a=bc\r\nd");
    }

    #[test]
    fn header_values_unfold_only_their_own_continuations() {
        let head = concat!(
            "Content-Type: text/html;\n",
            " charset=\"utf-8\"\n",
            "Content-ID: <a@example.invalid>\n",
            " <b@example.invalid>\n",
        );
        assert_eq!(
            header(head, "content-type").as_deref(),
            Some("text/html; charset=\"utf-8\"")
        );
        assert_eq!(
            header(head, "content-id").as_deref(),
            Some("<a@example.invalid> <b@example.invalid>")
        );
    }

    #[test]
    fn keeps_stray_equals_signs() {
        let decoded = decode_quoted_printable("100=%=zz");
        assert_eq!(String::from_utf8(decoded).unwrap(), "100=%=zz");
    }

    #[test]
    fn parses_multipart_related_with_binary_part() {
        let raw = concat!(
            "From: sender@example.invalid\r\n",
            "MIME-Version: 1.0\r\n",
            "Content-Type: multipart/related;\r\n",
            " boundary=\"b0undary\"\r\n",
            "\r\n",
            "--b0undary\r\n",
            "Content-Type: text/html; charset=\"utf-8\"\r\n",
            "Content-Transfer-Encoding: quoted-printable\r\n",
            "\r\n",
            "<p>a=3Db</p>\r\n",
            "--b0undary\r\n",
            "Content-Type: image/png\r\n",
            "Content-ID: <rail@example.invalid>\r\n",
            "Content-Transfer-Encoding: base64\r\n",
            "\r\n",
            "aGVsbG8=\r\n",
            "--b0undary--\r\n",
        );
        let mail = parse_message(raw.as_bytes()).unwrap();
        assert_eq!(mail.parts.len(), 2);
        let html = mail.html().unwrap();
        assert_eq!(html.body, b"<p>a=b</p>\n");
        assert_eq!(html.charset.as_deref(), Some("utf-8"));
        let image = mail.images().next().unwrap();
        assert_eq!(image.content_type, "image/png");
        assert_eq!(image.content_id.as_deref(), Some("rail@example.invalid"));
        assert_eq!(image.body, b"hello");
    }

    #[test]
    fn rejects_multipart_without_boundary() {
        let error = parse_message(b"Content-Type: multipart/mixed\n\nbody").unwrap_err();
        assert!(error.contains("without a boundary"), "{error}");
    }

    #[test]
    fn rejects_unknown_transfer_encoding() {
        let raw = "Content-Type: text/html\nContent-Transfer-Encoding: x-uuencode\n\nbody";
        let error = parse_message(raw.as_bytes()).unwrap_err();
        assert!(error.contains("unsupported transfer encoding"), "{error}");
    }
}
