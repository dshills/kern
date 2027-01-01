import tempfile
import unittest
from pathlib import Path

import refit


class RefitTests(unittest.TestCase):
    def test_native_pairs(self):
        with tempfile.TemporaryDirectory() as tmp:
            binary = refit.compile_bench(Path(tmp))
            mild = refit.run(binary, 8, 256, 2, False)
            severe = refit.run(binary, 8, 256, 2, True)
            # Identical surfaces, different triangle identities.
            self.assertEqual([row[0] for row in mild + severe], [202] * 4)

    def test_invalid_output(self):
        first = "0 1 10 50 100 80\n"
        for tail in ("", first, "1 2 10 50 100 80", "1 1 0 50 100 80", "1 1 10 50 100"):
            with self.subTest(tail=tail), self.assertRaises(ValueError):
                refit.parse(first + tail, 2, 10)

    def test_paired_costs(self):
        # Update premiums 40, 40, 100, query savings 20, 20, 200.
        rows = [(1, 10, 50, 100, 80), (1, 200, 240, 300, 280), (1, 20, 120, 260, 60)]
        self.assertEqual(refit.summarize(rows, 10)[4:], (20, 1))
        self.assertEqual(refit.summarize(rows[:2] + [(1, 1, 2, 3, 4)], 10)[4:], (None, 0))
        self.assertEqual(refit.summarize([(1, 1, 2, 3, 3)], 10)[4:], (None, 0))


if __name__ == "__main__":
    unittest.main()
