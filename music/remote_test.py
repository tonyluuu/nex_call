import functools
import http.server
import os
import tempfile
import threading
import unittest

from remote import RemoteError, clean_title, clean_url, download, speech_actions


class CleanTest(unittest.TestCase):
    def test_accepts_http_and_https(self):
        self.assertEqual(clean_url(" https://example.com/a.mp3 "), "https://example.com/a.mp3")
        self.assertEqual(clean_url("http://10.0.0.2:8000/a.mp3"), "http://10.0.0.2:8000/a.mp3")

    def test_rejects_other_urls(self):
        for raw in (None, 3, "", "file:///etc/passwd", "ftp://example.com/a.mp3", "https:///a.mp3", "a.mp3"):
            with self.assertRaises(RemoteError, msg=repr(raw)):
                clean_url(raw)

    def test_title(self):
        self.assertEqual(clean_title(" 晴天 "), "晴天")
        self.assertEqual(clean_title(None), "小智点播")
        self.assertEqual(len(clean_title("长" * 200)), 80)


class SpeechActionsTest(unittest.TestCase):
    def test_pause_when_speaking_starts(self):
        self.assertEqual(speech_actions(False, True, False, False), ["pause"])

    def test_resume_when_speaking_ends(self):
        self.assertEqual(speech_actions(True, False, False, False), ["resume"])

    def test_ready_song_waits_for_speech(self):
        self.assertEqual(speech_actions(True, True, False, True), [])
        self.assertEqual(speech_actions(True, False, False, True), ["resume", "play"])
        self.assertEqual(speech_actions(False, False, False, True), ["play"])

    def test_call_blocks_resume_and_play(self):
        self.assertEqual(speech_actions(True, False, True, True), [])
        self.assertEqual(speech_actions(False, True, True, False), ["pause"])

    def test_nothing_while_idle(self):
        self.assertEqual(speech_actions(False, False, False, False), [])
        self.assertEqual(speech_actions(True, True, False, False), [])


class Quiet(http.server.SimpleHTTPRequestHandler):
    def log_message(self, *args):
        pass


class DownloadTest(unittest.TestCase):
    def setUp(self):
        self.src = tempfile.TemporaryDirectory()
        self.dst = tempfile.TemporaryDirectory()
        with open(os.path.join(self.src.name, "song.mp3"), "wb") as f:
            f.write(b"x" * 200000)
        open(os.path.join(self.src.name, "empty.mp3"), "wb").close()
        with open(os.path.join(self.src.name, "page.html"), "w") as f:
            f.write("<!DOCTYPE html><p>no copyright</p>")
        handler = functools.partial(Quiet, directory=self.src.name)
        self.server = http.server.ThreadingHTTPServer(("127.0.0.1", 0), handler)
        threading.Thread(target=self.server.serve_forever, daemon=True).start()
        self.base = "http://127.0.0.1:%d/" % self.server.server_address[1]

    def tearDown(self):
        self.server.shutdown()
        self.server.server_close()
        self.src.cleanup()
        self.dst.cleanup()

    def test_download(self):
        dest = os.path.join(self.dst.name, "now.mp3")
        self.assertEqual(download(self.base + "song.mp3", dest), 200000)
        self.assertEqual(os.path.getsize(dest), 200000)
        self.assertFalse(os.path.exists(dest + ".part"))

    def test_too_large(self):
        dest = os.path.join(self.dst.name, "now.mp3")
        with self.assertRaises(RemoteError):
            download(self.base + "song.mp3", dest, max_bytes=1000)
        self.assertFalse(os.path.exists(dest))
        self.assertFalse(os.path.exists(dest + ".part"))

    def test_missing_and_empty(self):
        dest = os.path.join(self.dst.name, "now.mp3")
        for name in ("missing.mp3", "empty.mp3", "page.html"):
            with self.assertRaises(RemoteError, msg=name):
                download(self.base + name, dest)
        self.assertFalse(os.path.exists(dest))

    def test_cancelled(self):
        dest = os.path.join(self.dst.name, "now.mp3")
        with self.assertRaises(RemoteError):
            download(self.base + "song.mp3", dest, cancelled=lambda: True)
        self.assertFalse(os.path.exists(dest))


if __name__ == "__main__":
    unittest.main()
