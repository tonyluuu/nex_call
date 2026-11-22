import json
import os
import tempfile
import unittest

from xiaozhi_status import dialogue_lines, next_xiaozhi_control, read_xiaozhi_status, write_xiaozhi_control


class XiaozhiStatusTest(unittest.TestCase):
    def test_missing_file(self):
        self.assertEqual(read_xiaozhi_status("/no/such/xiaozhi-status"), {})

    def test_binding_code(self):
        with tempfile.TemporaryDirectory() as d:
            path = os.path.join(d, "xiaozhi-status")
            with open(path, "w", encoding="utf-8") as f:
                json.dump({"phase": "binding", "code": "654321", "message": "xiaozhi.me"}, f)
            self.assertEqual(read_xiaozhi_status(path), {
                "phase": "binding",
                "code": "654321",
                "message": "xiaozhi.me",
            })

    def test_control_keeps_voice_and_bumps_restart(self):
        voice, restart = next_xiaozhi_control(True, 2, {"restart": True})
        self.assertEqual((voice, restart), (True, 3))
        voice, restart = next_xiaozhi_control(True, 3, {"voice": False})
        self.assertEqual((voice, restart), (False, 3))
        with self.assertRaises(ValueError):
            next_xiaozhi_control(True, 0, {"voice": "no"})

    def test_write_control(self):
        with tempfile.TemporaryDirectory() as d:
            path = os.path.join(d, "xiaozhi-control")
            write_xiaozhi_control(path, False, 4)
            with open(path, encoding="utf-8") as f:
                self.assertEqual(json.load(f), {"voice": False, "restart": 4})

    def test_dialogue_lines(self):
        lines = dialogue_lines([
            {"role": "user", "text": " 你好 "},
            {"role": "assistant", "text": "我在"},
            {"role": "other", "text": "跳过"},
            {"role": "user", "text": "  "},
        ])
        self.assertEqual(lines, [
            {"role": "user", "text": "你好"},
            {"role": "assistant", "text": "我在"},
        ])
        stamped = dialogue_lines([
            {"role": "user", "text": "你好", "time": 1700000000000},
            {"role": "assistant", "text": "我在", "time": True},
            {"role": "user", "text": "在吗", "time": 1.5},
        ])
        self.assertEqual(stamped, [
            {"role": "user", "text": "你好", "time": 1700000000000},
            {"role": "assistant", "text": "我在"},
            {"role": "user", "text": "在吗"},
        ])
        spoken = dialogue_lines([
            {"role": "assistant", "text": "% get_weather..."},
            {"role": "assistant", "text": " get_weather({\"city\":\"北京\"}) "},
            {"role": "assistant", "text": "北京现在多云。"},
        ])
        self.assertEqual(spoken, [{"role": "assistant", "text": "北京现在多云。"}])

    def test_status_keeps_dialogue(self):
        with tempfile.TemporaryDirectory() as d:
            path = os.path.join(d, "xiaozhi-status")
            with open(path, "w", encoding="utf-8") as f:
                json.dump({
                    "phase": "speaking",
                    "lines": [{"role": "user", "text": "你好"}, {"role": "assistant", "text": "我在"}],
                }, f)
            self.assertEqual(read_xiaozhi_status(path)["lines"], [
                {"role": "user", "text": "你好"},
                {"role": "assistant", "text": "我在"},
            ])

    def test_ignores_garbage(self):
        with tempfile.TemporaryDirectory() as d:
            path = os.path.join(d, "xiaozhi-status")
            with open(path, "w", encoding="utf-8") as f:
                f.write("not-json")
            self.assertEqual(read_xiaozhi_status(path), {})


if __name__ == "__main__":
    unittest.main()
