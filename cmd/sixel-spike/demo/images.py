import base64
from concurrent.futures import ThreadPoolExecutor
from email import policy
from email.parser import BytesParser
from html import escape
from html.parser import HTMLParser
from http.client import HTTPException
from urllib.parse import urlsplit
from urllib.request import HTTPRedirectHandler, ProxyHandler, Request, build_opener

HOST = 'raw.githubusercontent.com'
IMAGE_LIMIT = 1024 * 1024
MESSAGE_LIMIT = 2 * IMAGE_LIMIT
MAX_REMOTE = 12
MAX_LINKS = 40
LINK_SCHEMES = ('https', 'http', 'mailto')
MAX_INLINE_EXPANSION = 16 * IMAGE_LIMIT
SIGNATURES = {'image/png': b'\x89PNG\r\n\x1a\n', 'image/jpeg': b'\xff\xd8\xff', 'image/gif': b'GIF8'}


def allowed(url):
    try:
        u = urlsplit(url)
        return (u.scheme == 'https' and u.netloc == HOST and u.path.startswith('/')
                and '?' not in url and '#' not in url and url.isascii()
                and not any(ord(c) <= 32 or ord(c) == 127 for c in url))
    except ValueError:
        return False


def image_data(data, mime):
    if mime not in SIGNATURES or len(data) > IMAGE_LIMIT or not data.startswith(SIGNATURES[mime]):
        raise ValueError('Unsupported or oversized image')
    return f'data:{mime};base64,' + base64.b64encode(data).decode('ascii')


class NoRedirect(HTTPRedirectHandler):
    def redirect_request(self, *_):
        return None


def download_image(url, open_request=None):
    if not allowed(url):
        raise ValueError('Image URL is outside the demo policy')
    if open_request is None:
        open_request = build_opener(ProxyHandler({}), NoRedirect()).open
    request = Request(url, headers={'Accept': ', '.join(SIGNATURES)})
    with open_request(request, timeout=4) as response:
        mime = response.headers.get('Content-Type', '').split(';', 1)[0].strip().lower()
        length = response.headers.get('Content-Length')
        if length is not None:
            length = int(length)
            if not 0 < length <= IMAGE_LIMIT:
                raise ValueError('Image Content-Length is outside the demo limit')
        data = response.read(IMAGE_LIMIT + 1)
        if length is not None and len(data) != length:
            raise ValueError('Image body does not match its Content-Length')
        return image_data(data, mime)


def valid_link(url):
    if not url or len(url) > 2048 or not url.isascii():
        return False
    if any(ord(c) <= 32 or ord(c) == 127 for c in url):
        return False
    try:
        parsed = urlsplit(url)
    except ValueError:
        return False
    if parsed.scheme == 'mailto':
        return bool(parsed.path) and not parsed.netloc
    return parsed.scheme in LINK_SCHEMES and bool(parsed.hostname)


class Images(HTMLParser):
    def __init__(self, source, resources):
        super().__init__(convert_charrefs=False)
        self.output, self.remote, self.links = [], [], []
        self.resources = resources
        self.inline_budget = MAX_INLINE_EXPANSION
        self.feed(source)
        self.close()

    def handle_starttag(self, tag, attrs):
        if tag == 'a':
            href = dict(attrs).get('href') or ''
            if valid_link(href) and href not in self.links and len(self.links) < MAX_LINKS:
                self.links.append(href)
        if tag != 'img':
            self.output.append(self.get_starttag_text())
            return
        attr = dict(attrs)
        src = attr.pop('src', '') or ''
        attr.pop('srcset', None)
        if allowed(src) and src not in self.remote and len(self.remote) < MAX_REMOTE:
            self.remote.append(src)
        resolved = self.resources.get(src)
        if resolved and len(resolved) <= self.inline_budget:
            attr['src'] = resolved
            self.inline_budget -= len(resolved)
        self.output.append('<img' + ''.join(f' {k}="{escape(v or "", quote=True)}"' for k, v in attr.items()) + '>')

    handle_startendtag = handle_starttag

    def handle_endtag(self, tag):
        self.output.append(f'</{tag}>')

    def handle_data(self, data):
        self.output.append(data)

    def handle_entityref(self, name):
        self.output.append(f'&{name};')

    def handle_charref(self, name):
        self.output.append(f'&#{name};')


class Message:
    def __init__(self, label, source, inline=None):
        self.label, self.source, self.inline = label, source, inline or {}
        self.remote = tuple(Images(source, {}).remote)
        self.links = tuple(Images(source, {}).links)
        self.loaded = None

    def link_labels(self):
        labels = []
        for number, url in enumerate(self.links, 1):
            host = 'mail' if url.startswith('mailto:') else urlsplit(url).hostname
            labels.append((number, host, url))
        return tuple(labels)

    @classmethod
    def from_file(cls, path):
        if path.suffix.lower() not in {'.html', '.htm', '.eml'}:
            raise ValueError('Expected an HTML file or multipart/related .eml')
        with path.open('rb') as f:
            raw = f.read(MESSAGE_LIMIT + 1)
        if len(raw) > MESSAGE_LIMIT:
            raise ValueError('Message exceeds the demo size limit')
        if path.suffix.lower() != '.eml':
            return cls(path.name, raw.decode('utf-8'))
        msg = BytesParser(policy=policy.default).parsebytes(raw)
        body = msg.get_body(preferencelist=('html',))
        if msg.get_content_type() != 'multipart/related' or body is None:
            raise ValueError('Expected a multipart/related message with an HTML body')
        inline = {}
        for part in msg.iter_parts():
            cid = part.get('Content-ID')
            if cid and part.get_content_type() in SIGNATURES:
                inline['cid:' + str(cid).strip('<>')] = image_data(part.get_payload(decode=True), part.get_content_type())
        return cls(path.name, body.get_content(), inline)

    def html(self):
        return ''.join(Images(self.source, self.inline | (self.loaded or {})).output)

    def load_remote(self, fetch):
        if self.loaded is not None:
            return

        def load(url):
            try:
                return fetch(url)
            except (OSError, ValueError, HTTPException):
                return None

        with ThreadPoolExecutor(max_workers=4) as pool:
            self.loaded = {url: data for url, data in zip(self.remote, pool.map(load, self.remote)) if data}
