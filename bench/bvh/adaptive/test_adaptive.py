import tempfile
from pathlib import Path
import unittest

import adaptive as bench


class AdaptiveTests(unittest.TestCase):
    def test_accounting(self):
        rows = bench.parse("0 50 10 20 30 40 50 60 5 0 1000000 3\n"
                           "1 50 11 21 31 41 51 61 6 1 6000000 3", 2, 100)
        self.assertEqual(bench.totals(rows), (62, 142, 225, 14))
        with self.assertRaises(ValueError):
            bench.summarize([rows, [rows[0], dict(rows[1], rebuild=0)]])

    def test_invalid_output(self):
        line = "0 50 10 20 30 40 50 60 5 0 1000000 3"
        second = "\n1" + line[1:]
        for output in ("", line, line + "\n" + line, line.replace("60 5", "60 55") + second,
                       line + second.replace(" 50 ", " 49 ", 1)):
            with self.assertRaises(ValueError):
                bench.parse(output, 2, 100)

    def test_persistent_tree(self):
        with tempfile.TemporaryDirectory(dir=bench.HERE) as tmp:
            binary = bench.compile_bench(Path(tmp))
            for rays, hits, decisions in [
                (1024, 831, [0, 0, 0, 0]),
                (16384, 13249, [0, 1, 0, 1]),
            ]:
                rows = bench.run(binary, 16, rays, [0, 11, 11, 0], 1, bench.THRESHOLD[16])
                self.assertEqual([r["rebuild"] for r in rows], decisions)
                self.assertEqual(rows[0]["hits"], hits)
                self.assertGreater(rows[1]["ratio_ppm"], 6000000)
                if decisions[1]:
                    self.assertLess(abs(rows[2]["ratio_ppm"] - 1000000), 1000)


if __name__ == "__main__":
    unittest.main()
