"""Unit tests for setting a parameter from its display string. Runs without Live."""
import math
import unittest

from test_mixer_db import patch_common

find = patch_common.find_value_for_display


def seconds(v):
    """1 ms to 10 s, shown the way Live does."""
    ms = 10 ** (4 * v)
    return "%.1f ms" % ms if ms < 1000 else "%.2f s" % (ms / 1000)


def ms_at(v):
    return 10 ** (4 * v)


class FindValueForDisplay(unittest.TestCase):
    def test_converts_between_ms_and_s(self):
        for target, want in (("500 ms", 500), ("0.5 s", 500), ("1500ms", 1500), ("2 sec", 2000), ("250", 250)):
            status, raw = find(seconds, 0.0, 1.0, target)
            self.assertEqual(status, "set", target)
            self.assertAlmostEqual(ms_at(raw) / want, 1.0, places=2, msg=target)

    def test_converts_between_hz_and_khz(self):
        def hz(v):
            f = 20 + v * 19980
            return "%.0f Hz" % f if f < 1000 else "%.2f kHz" % (f / 1000)

        for target in ("2000 Hz", "2 kHz", "2000"):
            status, raw = find(hz, 0.0, 1.0, target)
            self.assertEqual(status, "set")
            self.assertAlmostEqual(20 + raw * 19980, 2000, delta=6)

    def test_bare_number_keeps_the_only_unit(self):
        status, raw = find(lambda v: "%.1f s" % (v * 10), 0.0, 1.0, "5")
        self.assertEqual(status, "set")
        self.assertAlmostEqual(raw, 0.5, places=2)

    def test_refuses_values_out_of_range(self):
        for target in ("20 s", "0.1 ms", "inf s"):
            self.assertEqual(find(seconds, 0.0, 1.0, target), ("out_of_range", None), target)
        self.assertEqual(find(lambda v: "%.0f %%" % (v * 100), 0.0, 1.0, "150 %"), ("out_of_range", None))

    def test_ends_of_the_range(self):
        self.assertEqual(find(seconds, 0.0, 1.0, "10 s"), ("set", 1.0))
        self.assertEqual(find(seconds, 0.0, 1.0, "1 ms"), ("set", 0.0))
        # Within the rounding of what the end shows.
        self.assertEqual(find(lambda v: "%.0f %%" % (v * 99.8), 0.0, 1.0, "100.4"), ("set", 1.0))

    def test_falling_and_infinite_ranges(self):
        status, raw = find(lambda v: "%.1f" % (10 - 10 * v), 0.0, 1.0, "2.5")
        self.assertEqual(status, "set")
        self.assertAlmostEqual(raw, 0.75, places=2)

        def gain(v):
            return "-inf dB" if v <= 0 else "%.1f dB" % (20 * math.log10(v))

        status, raw = find(gain, 0.0, 1.0, "-6 dB")
        self.assertEqual(status, "set")
        self.assertAlmostEqual(raw, 0.5, places=2)
        self.assertEqual(find(gain, 0.0, 1.0, "3 dB"), ("out_of_range", None))

    def test_what_cannot_be_compared(self):
        self.assertIsNone(find(seconds, 0.0, 1.0, "fast"))
        self.assertIsNone(find(seconds, 0.0, 1.0, "100 Hz"))
        self.assertIsNone(find(lambda v: "On" if v else "Off", 0.0, 1.0, "1"))


if __name__ == "__main__":
    unittest.main()
