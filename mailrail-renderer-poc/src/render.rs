//! Blitz on the CPU: layout, local resources and rasterisation.
//!
//! No window, no display server, no GPU and no network. The document is built
//! with a [`LocalNetProvider`] that records every resource Blitz attempts and
//! answers from local bytes only: a `cid:` part the message carries, a `data:`
//! URI the document carries, or a file listed in a [`ResourceMap`]. Anything
//! else — a remote URL, an unsupported scheme — is refused, and the JSON says
//! so. There is no HTTP client in this process, so "nothing is fetched" is an
//! observable property, not a promise.
//!
//! JavaScript never runs: the dependency set contains no script engine. Blitz
//! parses `<script>` as an element and stops there.

use std::collections::{BTreeMap, BTreeSet};
use std::path::Path;
use std::sync::{Arc, Mutex};

use anyrender_vello_cpu::VelloCpuImageRenderer;
use blitz_dom::net::Resource as BlitzResource;
use blitz_dom::{local_name, BaseDocument, DocumentConfig, Point};
use blitz_html::HtmlDocument;
use blitz_traits::net::{BoxedHandler, Bytes, NetCallback, NetProvider, Request, Url};
use blitz_traits::shell::{ColorScheme, Viewport};

use crate::fixture::Fixture;
use crate::markers::{self, Marker};
use crate::resources::{decode_data_url, ResourceMap, ResourceOrigin};

/// A viewport in CSS pixels.
#[derive(Debug, Clone, Copy, PartialEq, Eq)]
pub struct Size {
    pub width: u32,
    pub height: u32,
}

impl Size {
    pub fn new(width: u32, height: u32) -> Self {
        Self { width, height }
    }
}

/// What to do with an image that has no local bytes.
#[derive(Debug, Clone, Copy, PartialEq, Eq, Default)]
pub enum BlockedImages {
    /// Leave the engine's own behaviour: a reserved box with nothing in it.
    #[default]
    None,
    /// Replace the image with a Mailrail marker before layout.
    Markers,
}

impl BlockedImages {
    pub fn parse(raw: &str) -> Option<Self> {
        match raw {
            "none" => Some(BlockedImages::None),
            "markers" => Some(BlockedImages::Markers),
            _ => None,
        }
    }

    pub fn as_str(self) -> &'static str {
        match self {
            BlockedImages::None => "none",
            BlockedImages::Markers => "markers",
        }
    }
}

/// How one document should be laid out.
#[derive(Debug, Clone, Copy, PartialEq)]
pub struct RenderOptions {
    pub viewport: Size,
    /// Requested document-space y of the first visible row, as a scroll offset.
    pub offset_y: f64,
    /// Mailrail's own policy for images without local bytes.
    pub blocked_images: BlockedImages,
}

impl RenderOptions {
    pub fn new(viewport: Size) -> Self {
        Self {
            viewport,
            offset_y: 0.0,
            blocked_images: BlockedImages::None,
        }
    }

    pub fn with_offset_y(mut self, offset_y: f64) -> Self {
        self.offset_y = offset_y;
        self
    }

    pub fn with_blocked_images(mut self, blocked_images: BlockedImages) -> Self {
        self.blocked_images = blocked_images;
        self
    }
}

/// One resource request and what this process answered with.
#[derive(Debug, Clone, PartialEq, Eq)]
pub struct Delivery {
    /// The URL Blitz resolved the reference to.
    pub url: String,
    /// Bytes the provider handed to the decoder.
    pub bytes: usize,
    /// Media type the local source declared.
    pub media_type: String,
    /// Where the bytes came from.
    pub origin: ResourceOrigin,
}

/// Every URL Blitz asked for, and what this process delivered.
///
/// `bytes_delivered` counts network bytes and is always zero: this process has
/// no HTTP client. Local bytes are counted separately in `deliveries`, so a
/// reader can tell "nothing was fetched" from "nothing was available".
#[derive(Debug, Clone, Default)]
pub struct NetworkLog {
    inner: Arc<Mutex<NetworkLogData>>,
}

#[derive(Debug, Clone, Default)]
struct NetworkLogData {
    requests: Vec<String>,
    bytes_delivered: usize,
    deliveries: Vec<Delivery>,
    failures: Vec<(String, String)>,
    map: Option<String>,
}

impl NetworkLog {
    /// URLs in the order Blitz requested them.
    pub fn requests(&self) -> Vec<String> {
        self.inner
            .lock()
            .expect("network log poisoned")
            .requests
            .clone()
    }

    /// Bytes delivered over the network: always zero.
    pub fn bytes_delivered(&self) -> usize {
        self.inner
            .lock()
            .expect("network log poisoned")
            .bytes_delivered
    }

    /// Local bytes handed to the renderer, per URL.
    pub fn deliveries(&self) -> Vec<Delivery> {
        self.inner
            .lock()
            .expect("network log poisoned")
            .deliveries
            .clone()
    }

    /// Requests that were answered with bytes the decoder rejected.
    pub fn failures(&self) -> Vec<(String, String)> {
        self.inner
            .lock()
            .expect("network log poisoned")
            .failures
            .clone()
    }

    /// How the resources were supplied, for the evidence.
    pub fn map_source(&self) -> Option<String> {
        self.inner
            .lock()
            .expect("network log poisoned")
            .map
            .clone()
    }

    /// The name of the provider that answered the requests.
    pub fn provider(&self) -> &'static str {
        if self.map_source().is_some() {
            "mailrail-renderer-poc LocalNetProvider (local files only, no network)"
        } else {
            "mailrail-renderer-poc LocalNetProvider (fixture-local bytes only, no network)"
        }
    }

    fn record(&self, url: String) {
        self.inner
            .lock()
            .expect("network log poisoned")
            .requests
            .push(url);
    }

    fn deliver(&self, delivery: Delivery) {
        self.inner
            .lock()
            .expect("network log poisoned")
            .deliveries
            .push(delivery);
    }

    fn fail(&self, url: String, reason: String) {
        self.inner
            .lock()
            .expect("network log poisoned")
            .failures
            .push((url, reason));
    }

    fn set_map(&self, source: String) {
        self.inner
            .lock()
            .expect("network log poisoned")
            .map = Some(source);
    }
}

/// Why an `<img>` has no bytes.
#[derive(Debug, Clone, Copy, PartialEq, Eq)]
pub enum BlockReason {
    /// An `http`, `https` or protocol-relative URL with no local entry.
    Remote,
    /// A `cid:` reference the fixture does not carry.
    UnresolvedCid,
    /// Bytes were attached but the decoder rejected them.
    Undecodable,
    /// A URL scheme this proof of concept never resolves.
    UnsupportedScheme,
}

impl BlockReason {
    /// Stable identifier used in the JSON output.
    pub fn as_str(self) -> &'static str {
        match self {
            BlockReason::Remote => "remote-blocked",
            BlockReason::UnresolvedCid => "cid-unresolved",
            BlockReason::Undecodable => "image-undecodable",
            BlockReason::UnsupportedScheme => "scheme-unsupported",
        }
    }
}

/// Bytes de una sola imagen que este proceso está dispuesto a enviar por el
/// canal binario. El límite se aplica al guardar, no al responder: así la
/// memoria retenida por documento también está acotada.
pub const MAX_IMAGE_PAYLOAD_BYTES: usize = 1 << 20;

/// Tipos cuyo contenido puede viajar en un frame binario. Es la lista que el
/// cliente puede decodificar; cualquier otro tipo se informa sin bytes en vez de
/// enviar algo que el otro extremo no sabría interpretar.
pub const IMAGE_PAYLOAD_MEDIA_TYPES: [&str; 3] = ["image/png", "image/jpeg", "image/gif"];

/// One `<img>` in the document and whether bytes were available for it.
#[derive(Debug, Clone)]
pub struct ImageResource {
    pub src: String,
    pub available: bool,
    pub bytes: Option<usize>,
    pub media_type: Option<String>,
    pub block_reason: Option<BlockReason>,
    /// Encoded bytes exactly as the fixture delivered them, when they exist and
    /// fit in [`MAX_IMAGE_PAYLOAD_BYTES`]. `None` is not an error: an engine or a
    /// resource that cannot provide them simply has no pixels to send.
    pub payload: Option<Arc<Vec<u8>>>,
}

/// A net provider that answers from local bytes and refuses everything else.
///
/// Every request is recorded. A `cid:` reference resolves from the message, a
/// `data:` URI is decoded from the document, and anything else is looked up in
/// the resource map. There is no HTTP client here, so a remote URL that has no
/// map entry keeps its reserved box and gets no bytes.
pub struct LocalNetProvider {
    log: NetworkLog,
    map: Option<Arc<ResourceMap>>,
    cid: Arc<BTreeMap<String, crate::fixture::Resource>>,
    sink: Arc<Mutex<Vec<BlitzResource>>>,
    /// Bytes de imagen ya entregados, por URL resuelta. `get_images` los
    /// devuelve sin volver a leer el disco ni a decodificar un `data:` URI.
    payloads: Arc<Mutex<BTreeMap<String, Arc<Vec<u8>>>>>,
}

/// The provider the default engine has always used: the same one, with no map.
pub type BlockingNetProvider = LocalNetProvider;

impl LocalNetProvider {
    pub fn new(log: NetworkLog) -> Self {
        Self::with_resources(log, None, BTreeMap::new())
    }

    pub fn with_resources(
        log: NetworkLog,
        map: Option<Arc<ResourceMap>>,
        cid: BTreeMap<String, crate::fixture::Resource>,
    ) -> Self {
        if let Some(source) = map.as_ref().and_then(|map| map.source()) {
            log.set_map(source.to_string());
        }
        Self {
            log,
            map,
            cid: Arc::new(cid),
            sink: Arc::new(Mutex::new(Vec::new())),
            payloads: Arc::new(Mutex::new(BTreeMap::new())),
        }
    }

    fn sink(&self) -> Arc<Mutex<Vec<BlitzResource>>> {
        Arc::clone(&self.sink)
    }

    fn payloads(&self) -> Arc<Mutex<BTreeMap<String, Arc<Vec<u8>>>>> {
        Arc::clone(&self.payloads)
    }

    /// What this local source offers for `url`, without touching the network.
    fn resolve(&self, url: &str) -> Option<Result<(Vec<u8>, String, ResourceOrigin), String>> {
        if let Some(key) = cid_key(url) {
            return Some(match self.cid.get(&key) {
                Some(resource) => Ok((
                    resource.bytes.clone(),
                    resource.content_type.clone(),
                    ResourceOrigin::Cid,
                )),
                None => Err("cid-unresolved".to_string()),
            });
        }
        let lower = url.trim().to_ascii_lowercase();
        if lower.starts_with("data:") {
            return Some(
                decode_data_url(url)
                    .map(|(bytes, media)| (bytes, media, ResourceOrigin::DataUri)),
            );
        }
        match self.map.as_ref().and_then(|map| map.read(url).transpose()) {
            Some(result) => Some(result.map(|(bytes, media)| (bytes, media, ResourceOrigin::Map))),
            None => None,
        }
    }
}

impl NetProvider<BlitzResource> for LocalNetProvider {
    fn fetch(&self, doc_id: usize, request: Request, handler: BoxedHandler<BlitzResource>) {
        let url = request.url.to_string();
        self.log.record(url.clone());

        let Some(resolved) = self.resolve(&url) else {
            // No local source: the handler is dropped, so no bytes exist and
            // the element keeps whatever box its markup declared.
            return;
        };

        match resolved {
            Ok((bytes, media_type, origin)) => {
                let delivered = Delivery {
                    url: url.clone(),
                    bytes: bytes.len(),
                    media_type: media_type.clone(),
                    origin,
                };
                // Solo las imágenes que este proceso puede enviar se guardan: un
                // tipo que el cliente no decodifica o un payload por encima del
                // límite no se retiene para luego negarlo.
                let lower = media_type.trim().to_ascii_lowercase();
                if IMAGE_PAYLOAD_MEDIA_TYPES.contains(&lower.as_str())
                    && bytes.len() <= MAX_IMAGE_PAYLOAD_BYTES
                {
                    if let Ok(mut payloads) = self.payloads.lock() {
                        payloads.insert(url.clone(), Arc::new(bytes.clone()));
                    }
                }
                self.log.deliver(delivered);

                let sink = self.sink();
                let log = self.log.clone();
                let failing_url = url.clone();
                let callback: Arc<dyn NetCallback<BlitzResource>> =
                    Arc::new(move |_doc_id: usize, result: Result<BlitzResource, Option<String>>| {
                        match result {
                            Ok(resource) => {
                                if let Ok(mut sink) = sink.lock() {
                                    sink.push(resource);
                                }
                            }
                            Err(reason) => log.fail(
                                failing_url.clone(),
                                reason.unwrap_or_else(|| "decoder rejected the bytes".to_string()),
                            ),
                        }
                    });
                handler.bytes(doc_id, Bytes::from(bytes), callback);
            }
            Err(reason) => self.log.fail(url.clone(), reason),
        }
    }
}

/// A laid-out document, ready to be inspected or painted.
pub struct Scene {
    document: HtmlDocument,
    pub viewport: Size,
    /// Offset the caller asked for, before Blitz clamped it.
    pub requested_offset_y: f64,
    /// Scroll offset Blitz actually applied after clamping to the document.
    pub scroll_y: f64,
    /// Document size in CSS pixels.
    pub document_size: Size,
    pub network: NetworkLog,
    /// `src` of every `<img>`, keyed by node id.
    pub images: BTreeMap<usize, ImageResource>,
    /// Markers Mailrail drew in place of blocked images.
    pub markers: Vec<Marker>,
    /// The blocked-image policy that ran.
    pub blocked_images: BlockedImages,
    /// Blitz entrega los recursos de forma asíncrona desde su proveedor de red;
    /// conservar el sink permite que un [`Scene::relayout`] posterior cargue lo
    /// que pida un viewport nuevo sin volver a parsear el documento.
    sink: Arc<Mutex<Vec<BlitzResource>>>,
    /// Bytes codificados de cada imagen entregada, por URL resuelta, para que
    /// `get_images` pueda enviarlos sin volver a resolverlos.
    payloads: Arc<Mutex<BTreeMap<String, Arc<Vec<u8>>>>>,
    /// El fixture original, para reconstruir el estado por imagen tras un
    /// relayout.
    fixture: Fixture,
    /// URL base contra la que se resuelven las referencias relativas.
    base_url: String,
}

impl Scene {
    /// The laid-out document.
    pub fn document(&self) -> &HtmlDocument {
        &self.document
    }

    /// El fixture con el que se construyó este documento.
    pub fn fixture(&self) -> &Fixture {
        &self.fixture
    }

    /// Repite el layout para un viewport o scroll nuevos sin volver a parsear el
    /// documento. Esto es lo que permite a un renderizador persistente reutilizar
    /// un documento Blitz entre muchos renders del mismo mensaje.
    pub fn relayout(&mut self, viewport: Size, offset_y: f64) -> Result<(), String> {
        let Size { width, height } = viewport;
        if width == 0 || height == 0 {
            return Err(format!(
                "render: viewport must have a visible size, got {width}x{height}"
            ));
        }
        if !offset_y.is_finite() {
            return Err(format!(
                "render: offset must be a finite number, got {offset_y}"
            ));
        }

        // Un scroll absoluto no debe heredar el offset del viewport anterior:
        // se limpia antes de cambiar el viewport y se aplica el pedido después
        // de que el layout produzca la nueva altura del documento.
        self.document.set_viewport_scroll(Point::ZERO);
        self.document
            .set_viewport(Viewport::new(width, height, 1.0, ColorScheme::Light));
        self.document.resolve(0.0);
        load_pending(&mut self.document, &self.sink);

        self.document.set_viewport_scroll(Point::ZERO);
        if offset_y != 0.0 {
            self.document.scroll_viewport_by(0.0, -offset_y);
        }
        let scroll_y = self.document.viewport_scroll().y;
        let root_layout = self.document.root_element().final_layout.size;

        self.viewport = viewport;
        self.requested_offset_y = offset_y;
        self.scroll_y = scroll_y;
        self.document_size = Size::new(
            root_layout.width.max(0.0).round() as u32,
            root_layout.height.max(0.0).round() as u32,
        );
        let payloads = match self.payloads.lock() {
            Ok(payloads) => payloads.clone(),
            Err(poisoned) => poisoned.into_inner().clone(),
        };
        self.images = describe_images(
            &self.document,
            &self.fixture,
            &self.network,
            &self.base_url,
            &payloads,
        );
        Ok(())
    }
}

/// Carga cada recurso que pidió Blitz y vuelve a maquetar, con un límite para
/// que un recurso que pide otro recurso no pueda entrar en bucle.
fn load_pending(document: &mut HtmlDocument, sink: &Arc<Mutex<Vec<BlitzResource>>>) {
    for _ in 0..4 {
        let pending = match sink.lock() {
            Ok(mut sink) => std::mem::take(&mut *sink),
            Err(poisoned) => std::mem::take(&mut *poisoned.into_inner()),
        };
        if pending.is_empty() {
            break;
        }
        for resource in pending {
            document.load_resource(resource);
        }
        document.resolve(0.0);
    }
}

/// Lay out `fixture` at `options.viewport`, resolving only local resources.
pub fn build(fixture: &Fixture, options: RenderOptions) -> Result<Scene, String> {
    build_with_resources(fixture, options, None, crate::resources::DEFAULT_ORIGIN)
}

/// Lay out `fixture` with a resource map supplying the document's URLs locally.
///
/// `origin` replaces the [`crate::resources::ORIGIN_TOKEN`] a generated document
/// carries, so the same derivative can be rendered offline or by the local
/// server without rewriting it.
pub fn build_with_resources(
    fixture: &Fixture,
    options: RenderOptions,
    resources: Option<&ResourceMap>,
    origin: &str,
) -> Result<Scene, String> {
    let Size { width, height } = options.viewport;
    if width == 0 || height == 0 {
        return Err(format!(
            "render: viewport must have a visible size, got {width}x{height}"
        ));
    }
    if !options.offset_y.is_finite() {
        return Err(format!(
            "render: offset must be a finite number, got {}",
            options.offset_y
        ));
    }

    let network = NetworkLog::default();
    let map = resources.map(|map| Arc::new(map.clone()));
    let provider = LocalNetProvider::with_resources(
        network.clone(),
        map.clone(),
        fixture.resources.clone(),
    );
    let sink = provider.sink();
    let payloads = provider.payloads();
    let base_url = base_url(fixture)?;

    // Mailrail's own blocked-image policy is a document preparation step: it
    // runs before parsing, so no engine change is involved.
    let mut html = crate::resources::substitute_origin(&fixture.html, origin);
    let mut markers = Vec::new();
    if options.blocked_images == BlockedImages::Markers {
        let fixture = fixture.clone();
        let map = map.clone();
        let marked = markers::apply(&html, &move |src: &str| {
            locally_available(src, &fixture, map.as_deref())
        });
        html = marked.html;
        markers = marked.markers;
    }

    let mut document = HtmlDocument::from_html(
        &html,
        DocumentConfig {
            viewport: Some(Viewport::new(width, height, 1.0, ColorScheme::Light)),
            base_url: Some(base_url.clone()),
            net_provider: Some(Arc::new(provider)),
            ..Default::default()
        },
    );

    // Style, layout and shaping. Every resource request happens here; the ones
    // with local bytes land in the sink, the rest are refused.
    document.resolve(0.0);

    // Load what came back, then lay out again so intrinsic sizes, stylesheets
    // and fonts take part in the result. Four passes is more than any fixture
    // needs (a stylesheet can request a font, which is the deepest chain here).
    load_pending(&mut document, &sink);

    // Scroll after layout: Blitz clamps the offset to the document it just laid
    // out, which is what makes the reported offset trustworthy.
    if options.offset_y != 0.0 {
        document.scroll_viewport_by(0.0, -options.offset_y);
    }
    let scroll_y = document.viewport_scroll().y;
    let root_layout = document.root_element().final_layout.size;

    let payloads = match payloads.lock() {
        Ok(payloads) => payloads.clone(),
        Err(poisoned) => poisoned.into_inner().clone(),
    };
    let images = describe_images(&document, fixture, &network, &base_url, &payloads);

    Ok(Scene {
        viewport: Size::new(width, height),
        requested_offset_y: options.offset_y,
        scroll_y,
        document_size: Size::new(
            root_layout.width.max(0.0).round() as u32,
            root_layout.height.max(0.0).round() as u32,
        ),
        network,
        images,
        markers,
        blocked_images: options.blocked_images,
        sink,
        payloads,
        fixture: fixture.clone(),
        base_url,
        document,
    })
}

/// Whether a document URL will have local bytes, used by the marker policy.
fn locally_available(src: &str, fixture: &Fixture, map: Option<&ResourceMap>) -> bool {
    let trimmed = src.trim();
    if trimmed.is_empty() {
        return false;
    }
    if let Some(key) = cid_key(trimmed) {
        return fixture.resources.contains_key(&key);
    }
    if trimmed.to_ascii_lowercase().starts_with("data:") {
        return decode_data_url(trimmed).is_ok();
    }
    map.is_some_and(|map| map.contains_url(trimmed))
}

/// Per-image bookkeeping: which node asked for which URL and what it got.
fn describe_images(
    document: &BaseDocument,
    fixture: &Fixture,
    network: &NetworkLog,
    base_url: &str,
    payloads: &BTreeMap<String, Arc<Vec<u8>>>,
) -> BTreeMap<usize, ImageResource> {
    let mut pending: Vec<(usize, String)> = Vec::new();
    collect_images(document, document.root_element().id, &mut pending);

    let deliveries: BTreeSet<String> = network
        .deliveries()
        .into_iter()
        .map(|delivery| delivery.url)
        .collect();
    let failures: BTreeMap<String, String> = network.failures().into_iter().collect();
    let media_types: BTreeMap<String, (usize, String)> = network
        .deliveries()
        .into_iter()
        .map(|delivery| (delivery.url, (delivery.bytes, delivery.media_type)))
        .collect();

    let mut report = BTreeMap::new();
    for (node_id, src) in pending {
        let url = resolve_src(base_url, &src);
        let payload = payloads.get(&url).cloned();
        let entry = match deliveries.contains(&url) {
            true => match failures.get(&url) {
                Some(_) => ImageResource {
                    src: src.clone(),
                    available: false,
                    bytes: media_types.get(&url).map(|(bytes, _)| *bytes),
                    media_type: media_types.get(&url).map(|(_, media)| media.clone()),
                    block_reason: Some(BlockReason::Undecodable),
                    payload,
                },
                None => ImageResource {
                    src: src.clone(),
                    available: true,
                    bytes: media_types.get(&url).map(|(bytes, _)| *bytes),
                    media_type: media_types.get(&url).map(|(_, media)| media.clone()),
                    block_reason: None,
                    payload,
                },
            },
            false => ImageResource {
                src: src.clone(),
                available: false,
                bytes: None,
                media_type: None,
                block_reason: Some(block_reason_for(&src, fixture)),
                payload: None,
            },
        };
        report.insert(node_id, entry);
    }
    report
}

/// Resolve an `src` the way Blitz does, so a request and a node agree.
fn resolve_src(base_url: &str, src: &str) -> String {
    match Url::parse(base_url).and_then(|base| base.join(src)) {
        Ok(url) => url.to_string(),
        Err(_) => src.trim().to_string(),
    }
}

fn block_reason_for(src: &str, fixture: &Fixture) -> BlockReason {
    let lower = src.trim().to_ascii_lowercase();
    if lower.starts_with("http://")
        || lower.starts_with("https://")
        || lower.starts_with("//")
        || lower.starts_with("www.")
    {
        BlockReason::Remote
    } else if lower.starts_with("cid:") {
        if cid_key(src).is_some_and(|key| fixture.resources.contains_key(&key)) {
            BlockReason::Undecodable
        } else {
            BlockReason::UnresolvedCid
        }
    } else if lower.starts_with("data:") {
        BlockReason::Undecodable
    } else {
        BlockReason::UnsupportedScheme
    }
}

/// The `cid:` id a URL points at, if it points at one.
fn cid_key(src: &str) -> Option<String> {
    let rest = src.trim().strip_prefix("cid:")?;
    let trimmed = rest.trim_start_matches('<').trim_end_matches('>');
    Some(trimmed.trim().to_string())
}

fn collect_images(document: &BaseDocument, node_id: usize, out: &mut Vec<(usize, String)>) {
    let Some(node) = document.get_node(node_id) else {
        return;
    };
    if let Some(element) = node.element_data() {
        if element.name.local == local_name!("img") {
            let src = element.attr(local_name!("src")).unwrap_or_default().to_string();
            out.push((node_id, src));
        }
    }
    for child in &node.children {
        collect_images(document, *child, out);
    }
}

/// A rasterised document: straight (not premultiplied) RGBA8, top row first.
#[derive(Debug, Clone, PartialEq, Eq)]
pub struct Raster {
    pub width: u32,
    pub height: u32,
    pub rgba: Vec<u8>,
}

/// Paint a laid-out scene at scale 1.0.
pub fn rasterise(scene: &Scene) -> Raster {
    let Size { width, height } = scene.viewport;
    let mut rgba = anyrender::render_to_buffer::<VelloCpuImageRenderer, _>(
        |painter| blitz_paint::paint_scene(painter, scene.document(), 1.0, width, height),
        width,
        height,
    );

    // vello_cpu rasterises premultiplied alpha; PNG consumers expect straight.
    for pixel in rgba.chunks_exact_mut(4) {
        let alpha = pixel[3] as u32;
        if alpha != 0 && alpha != 0xff {
            for channel in &mut pixel[..3] {
                *channel = ((*channel as u32 * 255 + alpha / 2) / alpha).min(255) as u8;
            }
        }
    }

    Raster {
        width,
        height,
        rgba,
    }
}

/// Encode straight RGBA8 as a PNG file.
pub fn write_png(path: &Path, raster: &Raster) -> Result<(), String> {
    if let Some(parent) = path.parent() {
        if !parent.as_os_str().is_empty() {
            std::fs::create_dir_all(parent)
                .map_err(|error| format!("render: cannot create {}: {error}", parent.display()))?;
        }
    }
    let file = std::fs::File::create(path)
        .map_err(|error| format!("render: cannot create {}: {error}", path.display()))?;
    let mut encoder = png::Encoder::new(std::io::BufWriter::new(file), raster.width, raster.height);
    encoder.set_color(png::ColorType::Rgba);
    encoder.set_depth(png::BitDepth::Eight);
    let mut writer = encoder
        .write_header()
        .map_err(|error| format!("render: cannot write {}: {error}", path.display()))?;
    writer
        .write_image_data(&raster.rgba)
        .map_err(|error| format!("render: cannot write {}: {error}", path.display()))
}

/// Decode PNG bytes into straight RGBA8 (used by the tests and by the
/// comparison, which has no image decoder of its own).
pub fn decode_png(bytes: &[u8]) -> Result<Raster, String> {
    let mut reader = png::Decoder::new(bytes)
        .read_info()
        .map_err(|error| format!("png: {error}"))?;
    let mut buffer = vec![0; reader.output_buffer_size()];
    let info = reader
        .next_frame(&mut buffer)
        .map_err(|error| format!("png: {error}"))?;
    buffer.truncate(info.buffer_size());

    let rgba = match info.color_type {
        png::ColorType::Rgba => buffer,
        png::ColorType::Rgb => expand(&buffer, 3),
        png::ColorType::Grayscale => expand(&buffer, 1),
        png::ColorType::GrayscaleAlpha => {
            let mut out = Vec::with_capacity(buffer.len() / 2 * 4);
            for pixel in buffer.chunks_exact(2) {
                out.extend_from_slice(&[pixel[0], pixel[0], pixel[0], pixel[1]]);
            }
            out
        }
        png::ColorType::Indexed => {
            return Err("png: indexed colour needs a palette expansion".to_string())
        }
    };

    Ok(Raster {
        width: info.width,
        height: info.height,
        rgba,
    })
}

/// Encode straight RGBA8 as PNG bytes in memory.
pub fn encode_png(raster: &Raster) -> Result<Vec<u8>, String> {
    let mut out = Vec::new();
    {
        let mut encoder = png::Encoder::new(&mut out, raster.width, raster.height);
        encoder.set_color(png::ColorType::Rgba);
        encoder.set_depth(png::BitDepth::Eight);
        let mut writer = encoder
            .write_header()
            .map_err(|error| format!("png: cannot start the encoder: {error}"))?;
        writer
            .write_image_data(&raster.rgba)
            .map_err(|error| format!("png: cannot encode: {error}"))?;
    }
    Ok(out)
}

fn expand(source: &[u8], channels: usize) -> Vec<u8> {
    let mut out = Vec::with_capacity(source.len() / channels * 4);
    for pixel in source.chunks_exact(channels) {
        match channels {
            1 => out.extend_from_slice(&[pixel[0], pixel[0], pixel[0], 0xff]),
            3 => out.extend_from_slice(&[pixel[0], pixel[1], pixel[2], 0xff]),
            _ => unreachable!("only greyscale and RGB are expanded"),
        }
    }
    out
}

/// The base URL relative references resolve against.
///
/// It is a `file:` directory so Blitz can resolve a relative `src` without
/// panicking. Nothing is read through it: the net provider answers from the
/// resource map instead.
fn base_url(fixture: &Fixture) -> Result<String, String> {
    let directory = fixture
        .path
        .parent()
        .filter(|parent| !parent.as_os_str().is_empty())
        .unwrap_or_else(|| Path::new("."));
    let absolute = std::path::absolute(directory)
        .map_err(|error| format!("render: cannot resolve {}: {error}", directory.display()))?;
    Url::from_directory_path(&absolute)
        .map(|url| url.to_string())
        .map_err(|_| {
            format!(
                "render: cannot build a file URL for {}",
                absolute.display()
            )
        })
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn a_data_uri_is_decoded_without_a_network() {
        assert!(decode_data_url("data:image/png;base64,aGVsbG8=").is_ok());
        assert!(decode_data_url("data:image/png;base64,zzz").is_err());
    }

    #[test]
    fn every_block_reason_has_a_stable_name() {
        assert_eq!(BlockReason::Remote.as_str(), "remote-blocked");
        assert_eq!(BlockReason::UnresolvedCid.as_str(), "cid-unresolved");
        assert_eq!(BlockReason::Undecodable.as_str(), "image-undecodable");
        assert_eq!(BlockReason::UnsupportedScheme.as_str(), "scheme-unsupported");
    }

    #[test]
    fn a_src_is_resolved_against_the_document_base() {
        let base = "file:///tmp/fixtures/";
        assert_eq!(
            resolve_src(base, "https://x.invalid/a.png"),
            "https://x.invalid/a.png"
        );
        assert_eq!(
            resolve_src(base, "cid:rail-map@example.invalid"),
            "cid:rail-map@example.invalid"
        );
        assert_eq!(resolve_src(base, "images/a.png"), format!("{base}images/a.png"));
    }
}
