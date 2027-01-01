import tempfile
import unittest
from pathlib import Path

import cloth


class ClothTests(unittest.TestCase):
    def test_native_cycle(self):
        # The binary checks each complete hit. These additional fingerprints
        # catch a frozen pose or rays that no longer follow the sheet.
        with tempfile.TemporaryDirectory() as tmp:
            binary = cloth.compile_bench(Path(tmp))
            for peak, expected in [
                (30, [192360, 192313, 192279, 192313, 192360, 192363]),
                (165, [192253, 192655, 196446, 192655, 192253, 192363]),
            ]:
                with self.subTest(peak=peak):
                    rows, sums = cloth.run(binary, 32, 256, 6, peak)
                    self.assertEqual([row[0] for row in rows], [176] * 6)
                    self.assertEqual(sums, expected)

    def test_invalid_output(self):
        first = "0 7 42 10 50 100 80\n"
        for tail in ("", first, "1 8 42 10 50 100 80", "1 7 42 0 50 100 80",
                     "1 7 -1 10 50 100 80", "1 7 42 10 50 100"):
            with self.subTest(tail=tail), self.assertRaises(ValueError):
                cloth.parse(first + tail, 2, 10)

    def test_paired_totals(self):
        rows, sums = cloth.parse("0 7 42 10 50 100 80\n1 7 44 10 50 200 80", 2, 10)
        self.assertEqual(sums, [42, 44])
        self.assertEqual(cloth.summarize(rows, 10)[-1], 1)


if __name__ == "__main__":
    unittest.main()
