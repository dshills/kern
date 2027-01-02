"""Check the Linux workflow split without compiling a second test binary."""

from pathlib import Path
import re
import runpy
import unittest
from unittest.mock import patch

SCRIPT = Path(__file__).with_name("ci-tests.py")
ci = runpy.run_path(str(SCRIPT))


class SelectionTests(unittest.TestCase):
    def test_matrix_covers_all_lanes(self):
        workflow = (SCRIPT.parents[1] / ".github/workflows/ci.yml").read_text()
        suites = re.findall(r"^ +suite: \[([^\]]+)\]", workflow, re.M)
        self.assertEqual(suites, [", ".join(ci["LANES"])])

    @patch("subprocess.check_output")
    def test_partition(self, output):
        names = {"TestFixtures", "TestFixturesNew", "TestSelfhostIR", "TestQ",
                 "TestZ", "TestA", "Example", "FuzzCheck"}
        output.return_value = "\n".join(sorted(names)) + "\nBenchmarkNew\nok pkg\n"
        seen = set()
        for group in ci["LANES"][1:]:
            args, selected = ci["selection"](group)
            self.assertEqual(args[:2], ["./tests", "-run"])
            self.assertEqual({n for n in names if re.search(args[2], n)}, selected)
            self.assertFalse(seen & selected)
            seen.update(selected)
        self.assertEqual(seen, names)

    @patch("subprocess.check_output", return_value="ok pkg\n")
    def test_empty_listing_fails(self, _output):
        with self.assertRaises(SystemExit):
            ci["selection"]("selfhost")

    @patch("subprocess.check_output")
    def test_packages(self, output):
        root = "github.com/dshills/kern"
        output.return_value = f"{root}/tests\n{root}/tests/helper\n{root}/cmd/kern\n"
        self.assertEqual(ci["selection"]("packages"),
                         ([root + "/tests/helper", root + "/cmd/kern"], set()))


if __name__ == "__main__":
    unittest.main()
