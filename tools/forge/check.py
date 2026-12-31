"""Black-box tests for a built Forge. Each test has an isolated working directory."""
from pathlib import Path
import subprocess
import sys
import tempfile
import time
import unittest

FORGE = Path(sys.argv.pop(1)).resolve() if len(sys.argv) > 1 else Path("dist/forge").resolve()


class Forge(unittest.TestCase):
    def setUp(self):
        tmp = tempfile.TemporaryDirectory()
        self.addCleanup(tmp.cleanup)
        self.root = Path(tmp.name)

    def write(self, name, text):
        (self.root / name).write_text(text)

    def read(self, name):
        return (self.root / name).read_text()

    def build(self, *args, fail=False):
        run = subprocess.run([FORGE, *args], cwd=self.root, text=True, capture_output=True, timeout=20)
        self.assertEqual(run.returncode > 0, fail, run)
        self.assertGreaterEqual(run.returncode, 0, run)
        if fail:
            self.assertTrue(run.stderr.strip(), run)
        return run.stdout

    def test_diamond(self):
        self.write("src", "abc")
        rules = ("final: left right | cat left right > final\n"
                 "left: base | tr a-z A-Z < base > left\n"
                 "right: base | cp base right\n"
                 "base: src | cp src base\n"
                 "other: missing | false\n")
        self.write("Forgefile", rules)
        preview = self.build("-n")
        self.assertEqual(preview.count("cp src base"), 1)
        self.assertFalse((self.root / ".forge").exists())
        self.assertFalse((self.root / "base").exists())
        self.assertEqual(self.build("-j", "1").count("cp src base"), 1)
        self.assertEqual(self.read("final"), "ABCabc")
        self.assertIn("up to date", self.build())
        self.write("left", "tampered")
        self.assertEqual(self.build("-j2").splitlines(),
                         ["tr a-z A-Z < base > left", "cat left right > final"])
        self.write("src", "abcd")
        self.build("right", "left")
        self.assertEqual(self.build().splitlines(), ["cat left right > final"])
        self.assertEqual(self.read("final"), "ABCDabcd")
        self.write("Forgefile", rules.replace("cp base right", "cat base base > right"))
        self.assertEqual(len(self.build().splitlines()), 2)
        self.assertEqual(self.read("final"), "ABCDabcdabcd")
        self.assertEqual(len(self.build("-B").splitlines()), 4)
        (self.root / "right").unlink()
        self.assertEqual(len(self.build().splitlines()), 2)

    def test_alternate_manifest_and_pipes(self):
        self.write("custom", "# comment\r\n-x: | printf xyz | tr x X > ./-x\r\n")
        self.build("-f", "custom", "--", "-x")
        self.assertEqual(self.read("-x"), "Xyz")
        self.build(fail=True)

    def test_invalid_before_launch(self):
        for rule in ["a: b | true\nb: a | true", "a: | true\na: | true", "a: | ",
                     "bad", "../a: | true", "a: missing | touch a", ".forge/state: | true"]:
            with self.subTest(rule=rule):
                self.write("Forgefile", "first: | touch first\n" + rule + "\n")
                self.build("first", rule.split(":")[0], fail=True)
                self.assertFalse((self.root / "first").exists())
        self.write("Forgefile", "a: | touch a\n")
        for args in [["-j"], ["-j0"], ["-j", "no"], ["-f"], ["-Z"], ["absent"]]:
            self.build(*args, fail=True)
        self.assertFalse((self.root / "a").exists())

    def test_failure_and_retry(self):
        self.write("Forgefile", "final: obj | cp obj final\nobj: | echo made >> log; touch obj; test ! -e fail\n")
        self.write("fail", "")
        self.build(fail=True)
        self.assertFalse((self.root / "final").exists())
        (self.root / "fail").unlink()
        self.build()
        self.assertEqual(self.read("log"), "made\nmade\n")
        self.write("fail", "")
        self.build("-B", fail=True)
        (self.root / "fail").unlink()
        self.build()
        self.assertEqual(self.read("log").count("made"), 4)
        self.write("Forgefile", "missing: | true\n")
        self.build(fail=True)

    def test_changed_input(self):
        self.write("source", "start")
        self.write("Forgefile", "x: source | cp source x; echo edited >> source\n")
        self.build(fail=True)
        self.assertIn("cp source", self.build("-n"))

    def test_parallel_and_lock(self):
        # Each child needs the other's marker before either can finish.
        # Release from the parent keeps the lock test independent of timing.
        self.write("Forgefile", "both: a b | cat a b > both\n" + "".join(
            f"{x}: | touch ready{x}; i=0; while [ ! -f release ]; do "
            f"i=$((i+1)); [ $i -lt 500 ] || exit 1; sleep .02; done; echo {x} > {x}\n"
            for x in "ab"))
        with subprocess.Popen([FORGE, "-j2"], cwd=self.root, stdout=subprocess.PIPE,
                              stderr=subprocess.PIPE, text=True) as proc:
            try:
                until = time.monotonic() + 5
                while not all((self.root / ("ready" + x)).exists() for x in "ab"):
                    self.assertLess(time.monotonic(), until, "two jobs did not overlap")
                    time.sleep(.01)
                self.assertFalse((self.root / "both").exists())
                self.build(fail=True)
            finally:
                self.write("release", "")
                log = proc.communicate(timeout=15)
            self.assertEqual(proc.returncode, 0, log)
        self.assertEqual(self.read("both"), "a\nb\n")

    def test_preserve_unselected(self):
        self.write("Forgefile", "a: | echo a > a\nb: | echo b > b\n")
        self.build("a")
        self.build("b")
        self.assertIn("up to date", self.build("a", "b"))
        self.write(".forge/state", "old format")
        self.assertEqual(len(self.build("a", "b").splitlines()), 2)

    def test_deep_plan(self):
        size = 10000
        self.write("Forgefile", "".join(
            f"t{i}: t{i+1} | echo {i}\n" for i in range(size-1)) +
            f"t{size-1}: | echo {size-1}\n")
        self.assertEqual(self.build("-n").splitlines(),
                         [f"echo {i}" for i in reversed(range(size))])
        self.assertFalse((self.root / ".forge").exists())

    def test_wide_graph(self):
        names = [f"t{i}" for i in range(64)]
        self.write("Forgefile", "all: " + " ".join(names) + " | cat t* > all\n" +
                   "".join(f"{x}: | echo {x} > {x}\n" for x in names))
        self.build("-j8")
        self.assertCountEqual(self.read("all").splitlines(), names)
        self.assertIn("up to date", self.build())


if __name__ == "__main__":
    unittest.main(verbosity=2)
