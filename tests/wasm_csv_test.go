package tests

import (
	"bytes"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// The library exports a Writer to Reader round trip and both constructors.
// round_trip returns 0, or the number of the step that went wrong.
const wasmCSVLibrary = `module lib
import "std/csv"
import "std/str"

func emit(w: edit[csv.Writer], buf: edit[]u8) -> Result[(), csv.Full] {
    w.field(buf, "id")?
    w.field(buf, "say \"hi\"")?
    w.end_record(buf)?
    w.field(buf, "")?
    w.field(buf, "x,\r\ny")?
    w.end_record(buf)?
    w.field(buf, "")?
    return w.end_record(buf)
}

// matches reports whether got is field i and ends its record as written.
func matches(i: u32, got: view[]u8, last: bool) -> bool {
    if i == 0u32 { return str.equal(got, "id") && !last }
    if i == 1u32 { return str.equal(got, "say \"hi\"") && last }
    if i == 2u32 { return len(got) == 0usize && !last }
    if i == 3u32 { return str.equal(got, "x,\r\ny") && last }
    return i == 4u32 && len(got) == 0usize && last
}

extern "C" func round_trip() -> u32 {
    buf := zero[[64]u8]()
    w := csv.Writer.new(44u8, true)
    match emit(w, buf) {
        Ok(done) => {}
        Err(full) => return 1u32
    }
    n := w.written()
    if !str.equal(buf[0usize:n], "id,\"say \"\"hi\"\"\"\r\n,\"x,\r\ny\"\r\n\"\"\r\n") { return 2u32 }
    scratch := zero[[64]u8]()
    r := csv.Reader.new(44u8)
    seen := 0u32
    while true {
        match r.next(buf[0usize:n]) {
            Ok(found) => match found {
                Some(f) => {
                    match csv.unescape(csv.text(buf[0usize:n], f), scratch) {
                        Some(size) => { if !matches(seen, scratch[0usize:size], f.last) { return 10u32 + seen } }
                        None => return 3u32
                    }
                    seen = seen + 1u32
                }
                None => break
            }
            Err(e) => return 4u32
        }
    }
    if seen != 5u32 { return 5u32 }
    return 0u32
}

extern "C" func reader(delimiter: u32) { r := csv.Reader.new(u8(delimiter)) }
extern "C" func writer(delimiter: u32) { w := csv.Writer.new(u8(delimiter), false) }
`

const wasmCSVHost = `
import assert from "node:assert/strict";
import {readFileSync} from "node:fs";
import {openLibrary} from "../examples/wasm64/host.mjs";
const [path, arch] = process.argv.slice(1);
const mod = new WebAssembly.Module(readFileSync(path));
const open = () => openLibrary(mod, {round_trip: [], reader: ["u32"], writer: ["u32"]}, arch);
assert.equal(open().call("round_trip"), 0);
for (const name of ["reader", "writer"]) {
  for (const delimiter of [0, 9, 44, 255]) open().call(name, delimiter);
  for (const delimiter of [10, 13, 34]) {
    assert.throws(() => open().call(name, delimiter), err => {
      assert.equal(err.kind, "explicit", name + " " + delimiter);
      assert.match(err.file, /std\/csv\.kern$/);
      return true;
    });
  }
}`

// std/csv has no host dependency, so Reader and Writer must be available to
// Wasm libraries of both widths. A rejected delimiter still traps there.
func TestWasmCSV(t *testing.T) {
	for _, arch := range []string{"wasm32", "wasm64"} {
		t.Run(arch, func(t *testing.T) { testWasmCSV(t, arch) })
	}
}

func testWasmCSV(t *testing.T, arch string) {
	dir, write, run := selfhostJSONProject(t)
	write("lib.kern", wasmCSVLibrary)
	write("kern.mod", `{"entry":"lib.kern","target":"`+arch+`"}`)
	// Availability is a check of the source and needs no Wasm toolchain.
	run(0, new(any), "check")

	targets, err := exec.CommandContext(t.Context(), "clang", "--print-targets").Output()
	_, ld := exec.LookPath("wasm-ld")
	if err != nil || !bytes.Contains(targets, []byte(arch)) || ld != nil {
		if os.Getenv("KERN_REQUIRE_"+strings.ToUpper(arch)) == "1" {
			t.Fatalf("missing %s Clang or wasm-ld", arch)
		}
		t.Skipf("requires %s Clang and wasm-ld", arch)
	}
	node, err := exec.LookPath("node")
	engine := err == nil
	if arch == "wasm64" {
		engine = engine && exec.CommandContext(t.Context(), node, "-e", `new WebAssembly.Memory({address:"i64",initial:1n}).grow(1n)`).Run() == nil
	}
	for _, opt := range []string{"debug", "release"} {
		module := filepath.Join(dir, opt+".wasm")
		sourceCommand(t, dir, nil, 0, "build", "--opt="+opt, "-o", module)
		if !engine {
			t.Logf("%s %s built but not run: no engine", arch, opt)
			continue
		}
		if out, err := exec.CommandContext(t.Context(), node, "--input-type=module", "-e", wasmCSVHost, module, arch).CombinedOutput(); err != nil {
			t.Fatalf("%s: %v\n%s", opt, err, out)
		}
	}
}
