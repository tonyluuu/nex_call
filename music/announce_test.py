import unittest

import announce


class AnnounceTextTest(unittest.TestCase):
    def test_default_sentence(self):
        self.assertEqual(
            announce.render_announce("", "张三"),
            "收到来自张三的通话，即将自动接听",
        )

    def test_custom_template(self):
        self.assertEqual(
            announce.render_announce("来电：{name}", "alice"),
            "来电：alice",
        )

    def test_strips_newlines_and_limits_length(self):
        text = "收到\n来自{name}" + "啊" * 100
        cleaned = announce.clean_template(text)
        self.assertNotIn("\n", cleaned)
        self.assertLessEqual(len(cleaned), announce.MAX_TEXT)

    def test_empty_name_fallback(self):
        self.assertEqual(announce.clean_name(" \n{}"), "有人")

    def test_name_length(self):
        self.assertEqual(len(announce.clean_name("名" * 40)), announce.MAX_NAME)

    def test_unknown_sound_falls_back(self):
        self.assertEqual(announce.clean_sound("nope"), "single")
        self.assertEqual(announce.clean_sound("phone"), "phone")
        self.assertEqual(announce.clean_sound("none"), "single")

    def test_choice_accepts_none(self):
        self.assertEqual(announce.clean_choice("none", "single"), "none")
        self.assertEqual(announce.clean_choice("low", "single"), "low")
        self.assertEqual(announce.clean_choice(None, "double"), "double")

    def test_announce_choice_migrates_old_switch(self):
        self.assertEqual(announce.announce_choice({}), "single")
        self.assertEqual(announce.announce_choice({"announceSound": "phone"}), "phone")
        self.assertEqual(announce.announce_choice({"announceEnabled": False, "announceSound": "phone"}), "none")
        self.assertEqual(announce.announce_choice({"announceEnabled": True, "announceSound": "none"}), "none")

    def test_boot_choice(self):
        self.assertEqual(announce.boot_choice({}), "double")
        self.assertEqual(announce.boot_choice({"bootSound": "none"}), "none")
        self.assertEqual(announce.boot_choice({"bootSound": "bogus"}), "double")


if __name__ == "__main__":
    unittest.main()