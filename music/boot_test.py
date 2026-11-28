import os
import tempfile
import unittest

from boot import already_chimed, mark_chimed, read_boot_id


class BootChimeTest(unittest.TestCase):
    def test_once_per_boot(self):
        with tempfile.TemporaryDirectory() as d:
            path = os.path.join(d, ".boot-chime")
            self.assertFalse(already_chimed(path, "boot-a"))
            mark_chimed(path, "boot-a")
            self.assertTrue(already_chimed(path, "boot-a"))
            self.assertFalse(already_chimed(path, "boot-b"))
            self.assertFalse(os.path.exists(path + ".tmp"))

    def test_garbage_file_means_not_chimed(self):
        with tempfile.TemporaryDirectory() as d:
            path = os.path.join(d, ".boot-chime")
            with open(path, "wb") as f:
                f.write(b"\xff\xfe")
            self.assertFalse(already_chimed(path, "boot-a"))

    def test_unknown_boot_id_does_not_chime(self):
        with tempfile.TemporaryDirectory() as d:
            self.assertTrue(already_chimed(os.path.join(d, ".boot-chime"), ""))

    def test_read_boot_id(self):
        with tempfile.TemporaryDirectory() as d:
            path = os.path.join(d, "boot_id")
            with open(path, "w") as f:
                f.write("1234-abcd\n")
            self.assertEqual(read_boot_id(path), "1234-abcd")
            self.assertEqual(read_boot_id(os.path.join(d, "missing")), "")


if __name__ == "__main__":
    unittest.main()
