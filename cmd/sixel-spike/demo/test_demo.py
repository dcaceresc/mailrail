import base64
import http.client
import io
from pathlib import Path
import re
from types import SimpleNamespace
import unittest
from unittest.mock import Mock, patch

from images import IMAGE_LIMIT, Message, NoRedirect, download_image
import reader
from reader import Demo, Geometry, chrome

ROOT = Path(__file__).parent
URL = 'https://raw.githubusercontent.com/example/mail/main/image.png'
OTHER = 'https://raw.githubusercontent.com/example/mail/main/other.png'
PNG = b'\x89PNG\r\n\x1a\nfixture'


class ReaderTests(unittest.TestCase):
    def test_body_fits_stacked_geometry_and_tracks_panel_width(self):
        wide = Geometry(180, 50, 7, 16)
        narrow = Geometry(80, 24, 7, 16)
        self.assertLess(wide.list_bottom, wide.body_row)
        self.assertGreater(wide.body_col, 1)
        self.assertEqual(wide.width, (180 - wide.body_col) * 7)
        self.assertLessEqual(wide.body_row + wide.height // 16, 50)
        self.assertLess(narrow.width, wide.width)
        self.assertEqual(Geometry(54, 16, 7, 16).width, 0)
        self.assertEqual(Geometry(80, 24, 0, 0).width, 0)

    def test_asks_before_download_and_keeps_permission_per_message(self):
        fetch = Mock(return_value='data:image/png;base64,' + base64.b64encode(PNG).decode())
        first = Message('first', f'<img src="{URL}">')
        second = Message('second', f'<img src="{OTHER}">')
        demo = Demo([first, second], fetch)
        self.assertIn('blocked', demo.notice())
        self.assertNotIn(URL, demo.message.html())
        demo.handle('y')
        demo.handle('i')
        self.assertIn('only for this message', demo.notice())
        demo.handle('n')
        fetch.assert_not_called()
        self.assertIn('blocked', demo.notice())
        demo.handle('i')
        demo.handle('y')
        fetch.assert_called_once_with(URL)
        self.assertIn('data:image/png;base64,', demo.message.html())
        demo.handle('down')
        demo.handle('t')
        demo.handle('tab')
        self.assertIn('blocked', demo.notice())
        self.assertNotIn(OTHER, demo.message.html())
        demo.handle('y')
        demo.handle('tab')
        self.assertIn('1/1', demo.notice())
        fetch.assert_called_once_with(URL)

    def test_cannot_confirm_when_prompt_cannot_be_shown(self):
        fetch = Mock()
        demo = Demo([Message('first', f'<img src="{URL}">')], fetch)
        output = io.BytesIO()
        with patch.multiple(reader,
                            terminal_geometry=Mock(return_value=Geometry(80, 8, 7, 16)),
                            sys=SimpleNamespace(stdout=SimpleNamespace(buffer=output)),
                            os=Mock(isatty=Mock(return_value=True), read=Mock(side_effect=(b'i', b'y', b'q'))),
                            termios=Mock(), tty=Mock(), select=Mock(select=Mock(return_value=([0], [], [])))):
            reader.interactive(demo, (7, 16))
        fetch.assert_not_called()
        frame = output.getvalue()
        self.assertIn(b'External images cannot be authorized here.', frame)
        self.assertTrue(all(int(row) <= 8 for row in re.findall(rb'\x1b\[(\d+);\d+H', frame)))

    def test_bad_http_body_does_not_close_the_session(self):
        wire = (b'HTTP/1.1 200 OK\r\nContent-Type: image/png\r\n'
                b'Transfer-Encoding: chunked\r\n\r\n20\r\n' + PNG)
        response = http.client.HTTPResponse(Mock(makefile=Mock(return_value=io.BytesIO(wire))))
        response.begin()
        transport = Mock(return_value=response)
        demo = Demo([Message('first', f'<img src="{URL}">')], lambda url: download_image(url, transport))
        demo.handle('i')
        demo.handle('y')
        transport.assert_called_once()
        self.assertIn('0/1', demo.notice())
        self.assertNotIn('data:image', demo.message.html())

    def test_repeated_image_embeddings_respect_expansion_limit(self):
        image = 'data:image/png;base64,' + base64.b64encode(PNG).decode()
        msg = Message('repeat', f'<img src="{URL}">' * 20)
        msg.load_remote(Mock(return_value=image))
        with patch('images.MAX_INLINE_EXPANSION', len(image) * 2):
            self.assertEqual(msg.html().count(image), 2)

    def test_embedded_mime_png_is_resolved_without_fetching(self):
        msg = Message.from_file(ROOT / 'inline.eml')
        self.assertEqual(msg.remote, ())
        self.assertIn('data:image/png;base64,', msg.html())
        self.assertNotIn('cid:', msg.html())


class DownloadTests(unittest.TestCase):
    def test_download_rejects_other_hosts_queries_and_non_images(self):
        use = Mock()
        for url in [URL+'?id=unique', URL+'?', URL+'#', 'http://raw.githubusercontent.com/a.png',
                    'https://raw.githubusercontent.com.evil.invalid/a.png',
                    'https://user@raw.githubusercontent.com/a.png']:
            with self.subTest(url=url):
                with self.assertRaises(ValueError):
                    download_image(url, use)
        use.assert_not_called()

        response = io.BytesIO(b'<html>not an image</html>')
        response.headers = {'Content-Type': 'image/png'}
        with self.assertRaises(ValueError):
            download_image(URL, Mock(return_value=response))

    def test_rejects_truncated_fixed_length_image(self):
        wire = b'HTTP/1.1 200 OK\r\nContent-Type: image/png\r\nContent-Length: 40\r\n\r\n' + PNG
        response = http.client.HTTPResponse(Mock(makefile=Mock(return_value=io.BytesIO(wire))))
        response.begin()
        transport = Mock(return_value=response)
        with self.assertRaises(ValueError):
            download_image(URL, transport)
        transport.assert_called_once()

    def test_redirects_and_overlong_payloads_are_rejected(self):
        self.assertIsNone(NoRedirect().redirect_request(None, None, 302, '', {}, OTHER))
        response = io.BytesIO(PNG + b'x' * IMAGE_LIMIT)
        response.headers = {'Content-Type': 'image/png'}
        with self.assertRaises(ValueError):
            download_image(URL, Mock(return_value=response))

    def test_download_encodes_verified_bytes(self):
        response = io.BytesIO(PNG)
        response.headers = {'Content-Type': 'image/png'}
        use = Mock(return_value=response)
        self.assertEqual(download_image(URL, use), 'data:image/png;base64,' + base64.b64encode(PNG).decode())
        request = use.call_args.args[0]
        self.assertEqual(request.full_url, URL)
        self.assertNotIn('Cookie', request.headers)
        self.assertNotIn('Referer', request.headers)


class LinkTests(unittest.TestCase):
    SOURCE = (f'<a href="{URL}">Track</a> <a href="mailto:help@example.invalid">Help</a> '
              '<a href="javascript:alert(1)">Bad</a> <a href="data:text/html,x">Bad</a> '
              f'<a href="{URL}">Track again</a>')

    def test_only_supported_links_are_listed_once(self):
        msg = Message('links', self.SOURCE)
        self.assertEqual(msg.links, (URL, 'mailto:help@example.invalid'))
        self.assertEqual(msg.link_labels(), ((1, 'raw.githubusercontent.com', URL), (2, 'mail', 'mailto:help@example.invalid')))

    def test_opening_a_link_requires_an_approved_visible_prompt(self):
        opened = Mock()
        demo = Demo([Message('links', self.SOURCE)], open_link=opened)
        demo.handle('o')
        opened.assert_not_called()
        self.assertTrue(demo.asking_link)
        demo.handle('n')
        demo.handle('l')
        self.assertTrue(demo.links_open)
        demo.handle('down')
        demo.handle('enter')
        self.assertTrue(demo.asking_link)
        demo.handle('n')
        opened.assert_not_called()
        self.assertTrue(demo.links_open)
        demo.handle('enter')
        demo.handle('y')
        opened.assert_called_once_with('mailto:help@example.invalid')
        demo.handle('down')
        self.assertEqual(demo.link_index, 1)
        demo.handle('tab')
        self.assertEqual((demo.links_open, demo.link_index, demo.asking_link), (False, 0, False))
        opened.assert_called_once()

    def test_link_prompt_states_the_full_destination(self):
        demo = Demo([Message('links', self.SOURCE)], open_link=Mock())
        demo.handle('l')
        demo.handle('enter')
        notice = demo.notice()
        self.assertIn(URL, notice)
        self.assertIn('[y] Open  [n] Cancel', notice)

    def test_link_panel_stays_inside_a_short_terminal(self):
        demo = Demo([Message('links', self.SOURCE)], open_link=Mock())
        demo.handle('l')
        frame = chrome(demo, Geometry(80, 8, 7, 16))
        self.assertIn(b'Enlarge the terminal', frame)
        self.assertTrue(all(int(row) <= 8 for row in re.findall(rb'\x1b\[(\d+);\d+H', frame)))


if __name__ == '__main__':
    unittest.main()
