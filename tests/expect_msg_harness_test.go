package tests

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/dshills/kern/compiler/source"
)

// messageFixture is a trap fixture with a message header and a main body.
func messageFixture(header, body string) string {
	return "//! phase: 1\n//! expect: trap explicit\n" + header + "module t\nfunc main() {\n" + body + "\n}\n"
}

// TestExpectMessageFixture: a trap fixture that declares expect-message is
// accepted, in the interpreter and natively, when exactly that expect_msg
// line and one trap record are written, and refused otherwise. A fixture
// that does not declare it is refused for the line, as before.
func TestExpectMessageFixture(t *testing.T) {
	const said = `//! expect-message: "said"` + "\n"
	const prefix = "expected standard error to start with"
	for _, c := range []struct{ name, header, body, want string }{
		{"exact", said, `expect_msg(true, "never") expect_msg(false, "said")`, ""},
		{"escapes", `//! expect-message: "\"3\"\n\ttab\\ \u0000\u001f é"` + "\n", `expect_msg(false, "\"3\"\n\ttab\\ \0\x1f é")`, ""},
		{"empty", `//! expect-message: ""` + "\n", `expect_msg(false, "")`, ""},
		{"no opt-in", "", `expect_msg(false, "said")`, "expected trap record of kind explicit"},
		{"other message", said, `expect_msg(false, "said more")`, prefix},
		{"no message", said, `expect(false)`, prefix},
		{"output before", said, `eprint_str("extra\n") expect_msg(false, "said")`, prefix},
		{"spaced line", said, `eprint_str("{\"expect\": {\"message\":\"said\"}}\n") expect(false)`, prefix},
		{"no newline", said, `eprint_str("{\"expect\":{\"message\":\"said\"}}") expect(false)`, prefix},
		{"output between", said, `eprint_str("{\"expect\":{\"message\":\"said\"}}\nextra\n") expect(false)`, "expected trap record immediately"},
		{"line twice", said, `eprint_str("{\"expect\":{\"message\":\"said\"}}\n") expect_msg(false, "said")`, "expected trap record of kind explicit"},
	} {
		t.Run(c.name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "msg.kern")
			body := strings.ReplaceAll(c.body, ") e", ")\n    e")
			if err := os.WriteFile(path, []byte(messageFixture(c.header, "    "+body)), 0o600); err != nil {
				t.Fatal(err)
			}
			if c.want == "" {
				runMessageFixture(t, path)
				return
			}
			messageChildFails(t, path, c.want)
		})
	}
}

// TestExpectMessageNative: the native run's standard error is checked by
// itself, not only the interpreter's. A script stands in for the program,
// so that it can write what a compiled one does not.
func TestExpectMessageNative(t *testing.T) {
	const line = `{"expect":{"message":"said"}}` + "\n"
	const record = messageRecord + "\n"
	for _, c := range []struct{ name, stderr, want string }{
		{"exact", line + record, ""},
		{"no message", record, "native: expected standard error"},
		{"other message", strings.Replace(line, "said", "Said", 1) + record, "native: expected standard error"},
		{"cut short", line[:len(line)-3], "native: expected standard error"},
		{"no record", line, "trap records differ"},
		{"blank line between", line + "\n" + record, "expected trap record immediately"},
		{"output between", line + "extra\n" + record, "expected trap record immediately"},
		{"output after", line + record + "extra\n", "native record is not JSON"},
		{"record twice", line + record + record, "native record is not JSON"},
		{"other kind", line + strings.Replace(record, "explicit", "bounds", 1), "trap kind"},
	} {
		t.Run(c.name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "prog.sh")
			script := fmt.Sprintf("#!/bin/sh\ncat >&2 <<'END'\n%s\nEND\nkill -ABRT $$\n", strings.TrimSuffix(c.stderr, "\n"))
			if err := os.WriteFile(path, []byte(script), 0o700); err != nil {
				t.Fatal(err)
			}
			if c.want == "" {
				runMessageFixture(t, path)
				return
			}
			messageChildFails(t, path, c.want)
		})
	}
}

// TestExpectMessageHeader: the header is refused when it is malformed and
// where the harness would not check the message.
func TestExpectMessageHeader(t *testing.T) {
	const msg = "//! expect-message: \"said\"\n"
	const trap = "//! expect: trap explicit\n"
	for _, c := range []struct{ src, want string }{
		{trap + msg, ""},
		{msg + trap, ""},
		{trap + "//! expect-message:\n", "not a JSON string"},
		{trap + "//! expect-message: said\n", "not a JSON string"},
		{trap + "//! expect-message: \"\xff\"\n", "not a JSON string"},
		{trap + "//! expect-message: null\n", "not a JSON string"},
		{trap + "//! expect-message: \"said\" more\n", "not a JSON string"},
		{trap + msg + msg, "more than one"},
		{"//! expect: trap bounds\n" + msg, "requires"},
		{"//! expect: output\n" + msg, "requires"},
		{trap + msg + "//! trap-record: none\n", "requires"},
		{trap + msg + "//! c: x.c\n", "requires"},
		{trap + msg + "//! native-only: true\n", "requires"},
		{trap + msg + "//! env: freestanding\n", "requires"},
		{trap + msg + "//! tsan: race\n", "requires"},
	} {
		h, err := readHeader(&source.File{Name: "msg.kern", Bytes: []byte(c.src)})
		if c.want == "" {
			if err != nil || string(h.message) != "said" {
				t.Errorf("%q: message %q, error %v", c.src, h.message, err)
			}
		} else if err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%q: error %v, want %q", c.src, err, c.want)
		}
	}
}

const messageRecord = `{"trap":{"kind":"explicit","file":"msg.kern","span":{"start":1,"end":2}}}`

// messageChildFails runs path through the harness in a process of its own,
// which must fail for the reason given.
func messageChildFails(t *testing.T, path, want string) {
	t.Helper()
	cmd := exec.Command(os.Args[0], "-test.run=^TestExpectMessageChild$")
	cmd.Env = append(os.Environ(), "KERN_TEST_MESSAGE_FIXTURE="+path)
	out, err := cmd.CombinedOutput()
	if err == nil || !strings.Contains(string(out), want) {
		t.Fatalf("expected the harness to fail with %q, got %v:\n%s", want, err, out)
	}
}

// TestExpectMessageChild is the process messageChildFails starts.
func TestExpectMessageChild(t *testing.T) {
	path := os.Getenv("KERN_TEST_MESSAGE_FIXTURE")
	if path == "" {
		t.Skip("run by the tests above")
	}
	runMessageFixture(t, path)
}

// runMessageFixture runs a fixture as TestFixtures does, or compares a
// script, as the native program, with an interpreter that trapped.
func runMessageFixture(t *testing.T, path string) {
	t.Helper()
	if strings.HasSuffix(path, ".sh") {
		nativeCompareInput(t, path, nil, nil, header{message: []byte("said")}, nil, []byte(messageRecord), 134)
		return
	}
	f, all := loadFixture(t, path)
	h := parseHeader(t, f)
	if ds := checkFiles(all); len(ds) != 0 {
		t.Fatal(render(ds))
	}
	execute(t, path, all, h, nil)
}
