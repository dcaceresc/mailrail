import argparse
import base64
from dataclasses import dataclass
import fcntl
import json
import os
from pathlib import Path
import re
import select
import struct
import subprocess
import sys
import termios
import tty

from images import Message, download_image

ROOT = Path(__file__).parent
CLEAR = '\x1b[2J\x1b[H'


@dataclass(frozen=True)
class Geometry:
    cols: int
    rows: int
    cell_width: int
    cell_height: int

    @property
    def body_col(self):
        return 24 if self.cols >= 76 else 2

    @property
    def list_bottom(self):
        return 2 + max(2, (self.rows - 5) // 3)

    @property
    def body_row(self):
        return self.list_bottom + 6

    @property
    def width(self):
        if self.cols < 55 or self.rows < 18 or not self.cell_width or not self.cell_height:
            return 0
        return min(1600, (self.cols - self.body_col) * self.cell_width)

    @property
    def height(self):
        if not self.width:
            return 0
        room = min(900, (self.rows - self.body_row) * self.cell_height)
        return room // 6 * 6


class Demo:
    def __init__(self, messages, fetch=download_image):
        self.messages, self.fetch = messages, fetch
        self.index = self.offset = 0
        self.asking = self.hidden = False

    @property
    def message(self):
        return self.messages[self.index]

    def notice(self):
        msg = self.message
        if self.asking:
            return '[y] Load only for this message  [n] Cancel'
        if msg.loaded is not None:
            return f'External images: {len(msg.loaded)}/{len(msg.remote)} loaded for this message'
        if msg.remote:
            return f'{len(msg.remote)} external images blocked  [i] Load external images'
        return 'No supported external images'

    def handle(self, key, before_download=lambda: None, *, can_confirm=True):
        if not can_confirm:
            self.asking = False
            if key in ('i', 'y'):
                return
        if self.asking:
            if key == 'y':
                self.asking = False
                before_download()
                self.message.load_remote(self.fetch)
            elif key in ('n', 'esc'):
                self.asking = False
            return
        if key == 'i' and self.message.remote and self.message.loaded is None:
            self.asking = True
        elif key == 'tab':
            self.index = (self.index + 1) % len(self.messages)
            self.offset = 0
        elif key == 't':
            self.hidden = not self.hidden
        elif key in ('up', 'down'):
            self.offset = max(0, self.offset + (100 if key == 'down' else -100))


def rasterize(source, width, height, offset):
    commands = [['node', str(ROOT / 'render.mjs'), *map(str, (width, height, offset))],
                ['magick', '-limit', 'memory', '64MiB', '-limit', 'disk', '0', 'png:-', '-colors', '128', 'sixel:-']]
    result = json.loads(subprocess.check_output(commands[0], input=source.encode(), stderr=subprocess.DEVNULL, timeout=12))
    raster = subprocess.check_output(commands[1], input=base64.b64decode(result['data']), stderr=subprocess.DEVNULL, timeout=5)
    if not raster.startswith(b'\x1bP') or not raster.endswith(b'\x1b\\'):
        raise ValueError('Encoder returned no SIXEL raster')
    return result['offset'], raster


def terminal_geometry(metrics):
    rows, cols, width, height = struct.unpack('HHHH', fcntl.ioctl(1, termios.TIOCGWINSZ, b'\0' * 8))
    if width and height and cols and rows:
        metrics = (width // cols, height // rows)
    return Geometry(cols, rows, *metrics)


def query_cell_size():
    sys.stdout.write('\x1b[16t')
    sys.stdout.flush()
    if select.select([0], [], [], .25)[0]:
        m = re.fullmatch(rb'\x1b\[6;(\d+);(\d+)t', os.read(0, 128))
        if m:
            return (int(m[2]), int(m[1]))
    return (0, 0)


def put(row, col, text, cols, color=39):
    # Los nombres de archivo nunca deben introducir controles de terminal.
    text = ''.join(c if c.isascii() and c.isprintable() else '?' for c in text)
    return f'\x1b[{row};{col}H\x1b[{color}m{text[:max(0, cols-col)]}\x1b[0m'


def chrome(demo, g, status=None):
    out = [CLEAR]
    def line(row, col, value, color=39):
        if 1 <= row <= g.rows and col < g.cols:
            out.append(put(row, col, value, g.cols, color))
    line(1, 2, 'Mailrail    |    SIXEL reader demo', 36)
    if not g.height:
        line(2, 2, 'Enlarge the terminal or provide its cell size.')
        line(3, 2, 'External images cannot be authorized here.', 33)
        line(g.rows, 2, 'q quit', 37)
        return ''.join(out).encode()
    if g.body_col > 2:
        line(3, 2, 'Account', 90)
        line(4, 2, 'Local preview')
        line(6, 2, '> Inbox', 36)
    x = g.body_col
    line(3, x, 'Inbox', 90)
    for i, msg in enumerate(demo.messages):
        if i + 4 <= g.list_bottom:
            line(i+4, x, ('> ' if i == demo.index else '  ') + msg.label, 36 if i == demo.index else 39)
    line(g.list_bottom+1, x, '-' * g.cols, 90)
    line(g.body_row-4, x, 'Subject  ' + demo.message.label)
    line(g.body_row-3, x, 'From     Local example', 90)
    line(g.body_row-2, x, 'External image host will see your IP address' if demo.asking else 'Message body', 37)
    line(g.body_row-1, x, status or demo.notice(), 33 if demo.message.remote else 90)
    line(g.rows, 2, 'Up/Down scroll | Tab switch email | i images | t toggle | q quit', 37)
    return ''.join(out).encode()


def interactive(demo, metrics):
    if not os.isatty(0) or not os.isatty(1):
        raise ValueError('The demo requires an interactive terminal')
    saved = termios.tcgetattr(0)
    tty.setraw(0)
    out = sys.stdout.buffer
    def write(frame):
        out.write(frame)
        out.flush()
    try:
        write(b'\x1b[?1049h\x1b[?25l')
        if not metrics:
            metrics = query_cell_size()
        last = None
        cache = None
        keys = {b'\x1b[A': 'up', b'\x1b[B': 'down', b'\x1b': 'esc', b'\t': 'tab'}
        while True:
            g = terminal_geometry(metrics)
            if g != last:
                cache = None
            if not g.height:
                demo.asking = False
            block = b''
            note = None
            if demo.hidden:
                note = 'SIXEL preview hidden  [t] Show graphics'
            elif g.height:
                key = (demo.index, demo.message.loaded is not None, demo.offset, g)
                if cache is None or cache[0] != key:
                    try:
                        demo.offset, block = rasterize(demo.message.html(), g.width, g.height, demo.offset)
                        cache = ((demo.index, demo.message.loaded is not None, demo.offset, g), block)
                    except (ValueError, subprocess.SubprocessError, OSError, KeyError):
                        note = 'SIXEL render unavailable. See demo/README.md for prerequisites.'
                else:
                    block = cache[1]
            if terminal_geometry(metrics) != g:
                continue
            if note and not demo.asking and g.height:
                block = put(g.body_row, g.body_col, note, g.cols, 90).encode()
            elif block:
                block = f'\x1b[{g.body_row};{g.body_col}H'.encode() + block
            write(chrome(demo, g) + block)
            last = g
            data = None
            while terminal_geometry(metrics) == g:
                if select.select([0], [], [], .15)[0]:
                    # Un byte por gesto simple; solo las flechas usan escape seguido de dos bytes.
                    data = os.read(0, 1)
                    if data == b'\x1b' and select.select([0], [], [], .02)[0]:
                        data += os.read(0, 2)
                    break
            if data in (b'', b'q', b'\x03'):
                return
            if data:
                visible = terminal_geometry(metrics) == g and bool(g.height)
                demo.handle(keys.get(data, data.decode('ascii', 'ignore')),
                            lambda: write(chrome(demo, g, 'Loading external images...')), can_confirm=visible)
    finally:
        write(b'\x1b[?25h\x1b[?1049l')
        termios.tcsetattr(0, termios.TCSADRAIN, saved)


def main():
    parser = argparse.ArgumentParser(description='Mailrail stacked SIXEL reader demo (Linux, local files only)')
    parser.add_argument('message', type=Path, help='UTF-8 HTML or multipart/related .eml')
    parser.add_argument('--cell-pixels', metavar='WIDTHxHEIGHT', help='override missing terminal cell measurements')
    args = parser.parse_args()
    metrics = None
    if args.cell_pixels:
        m = re.fullmatch(r'([1-9]\d?)x([1-9]\d?)', args.cell_pixels)
        if not m:
            parser.error('--cell-pixels expects WIDTHxHEIGHT, for example 8x16')
        metrics = tuple(map(int, m.groups()))
    try:
        demo = Demo([Message.from_file(args.message), Message.from_file(ROOT / 'inline.eml')])
        interactive(demo, metrics)
    except (ValueError, OSError) as exc:
        parser.exit(1, f'{exc}\n')


if __name__ == '__main__':
    main()
