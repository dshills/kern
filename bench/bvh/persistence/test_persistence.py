import tempfile
from pathlib import Path
import unittest

import persistence as bench


class PersistenceTests(unittest.TestCase):
    line = "0 50 10 20 30 40 50 60 5 0 1000000 3 70 80 6 0 1000000 4"

    def test_accounting_and_repeatability(self):
        rows = bench.parse(self.line + "\n1" + self.line[1:], 2, 100)
        self.assertEqual(bench.totals(rows), (60, 140, 223, 304))
        for key in ("arebuild", "drebuild", "aratio_ppm", "dratio_ppm"):
            with self.assertRaises(ValueError):
                bench.summarize([rows, [rows[0], dict(rows[1], **{key: 1})]])

    def test_malformed_measurements(self):
        for output in ("", self.line, self.line + "\n" + self.line,
                       self.line + "\n1" + self.line[1:].replace("80 6", "80 71"),
                       self.line + "\n1" + self.line[1:].replace("6 0", "6 2")):
            with self.assertRaises(ValueError):
                bench.parse(output, 2, 100)

    def test_native_decisions(self):
        with tempfile.TemporaryDirectory(dir=bench.HERE) as tmp:
            binary = bench.compile_bench(Path(tmp))
            # A good frame breaks the first streak. After the build, even
            # an immediate return to rest needs two new poor frames.
            slots = [0, 11, 0, 11, 11, 0, 0, 0]
            rows = bench.run(binary, 16, 16384, slots, 1, bench.THRESHOLD[16])
            self.assertEqual(rows[0]["hits"], 13249)
            self.assertEqual([r["arebuild"] for r in rows], [0, 1, 1, 1, 0, 1, 0, 0])
            self.assertEqual([r["drebuild"] for r in rows], [0, 0, 0, 0, 1, 0, 1, 0])
            self.assertLess(abs(rows[-1]["dratio_ppm"] - 1000000), 1000)
            rows = bench.run(binary, 16, 1024, slots, 3, bench.THRESHOLD[16])
            self.assertEqual(rows[0]["hits"], 831)
            self.assertFalse(any(r["arebuild"] or r["drebuild"] for r in rows))


if __name__ == "__main__":
    unittest.main()
