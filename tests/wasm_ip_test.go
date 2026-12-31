package tests

import (
	"bytes"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"math/rand"
	"net/netip"
	"path/filepath"
	"strings"
	"testing"
)

// Inputs cross the Wasm boundary through host-reserved memory so release builds
// cannot constant-fold std/net's parse_ip or v6_text, exercising both 32-bit and
// 64-bit RawPtr/usize widths. parse_ip returns 0 for None (leaving dst untouched), 4 for V4
// (writing 4 bytes to dst), or 6 for V6 (writing 16 bytes to dst).
const wasmIPParseLibrary = `module lib
import "std/net"

contract { requires "src addresses n readable bytes, dst addresses 16 writable bytes, and src and dst are disjoint" }
func parse_into(src: RawPtr[u8], n: usize, dst: RawPtr[u8]) -> u32 {
    var res: Option[net.IpAddr] = None
    unsafe {
        with text := ptr_view_seq(src, n) {
            res = net.parse_ip(text)
        }
    }
    match res {
        Some(ip) => match ip {
            V4(b) => {
                unsafe {
                    with buf := ptr_edit_seq(dst, 4usize) {
                        for i in 0usize..4usize { buf[i] = b[i] }
                    }
                }
                return 4u32
            }
            V6(b) => {
                unsafe {
                    with buf := ptr_edit_seq(dst, 16usize) {
                        for i in 0usize..16usize { buf[i] = b[i] }
                    }
                }
                return 6u32
            }
        }
        None => return 0u32
    }
}

extern "C" func parse_ip(src: RawPtr[u8], n: usize, dst: RawPtr[u8]) -> u32 {
    return parse_into(src, n, dst)
}

contract { requires "src addresses 16 readable bytes, dst addresses 39 writable bytes, and src and dst are disjoint" }
func text_into(src: RawPtr[u8], dst: RawPtr[u8]) -> usize {
    unsafe {
        b := ptr_load(ptr_cast[[16]u8, u8](src))
        with text := ptr_edit(ptr_cast[[39]u8, u8](dst)) { return net.v6_text(text, b) }
    }
}

contract { requires "src holds 4 or 16 address bytes, dst holds 39 writable bytes, and the buffers are disjoint" }
func address_into(src: RawPtr[u8], dst: RawPtr[u8], family: u32) -> usize {
    unsafe {
        var ip: net.IpAddr = net.v4(0u8, 0u8, 0u8, 0u8)
        if family == 4u32 {
            ip = net.IpAddr.V4(ptr_load(ptr_cast[[4]u8, u8](src)))
        } else {
            ip = net.IpAddr.V6(ptr_load(ptr_cast[[16]u8, u8](src)))
        }
        with text := ptr_edit(ptr_cast[[39]u8, u8](dst)) { return net.ip_text(text, ip) }
    }
}

extern "C" func ip_text(src: RawPtr[u8], dst: RawPtr[u8], family: u32) -> usize {
    return address_into(src, dst, family)
}

extern "C" func v6_text(src: RawPtr[u8], dst: RawPtr[u8]) -> usize {
    return text_into(src, dst)
}
`

const wasmIPHostBody = `
import assert from "node:assert/strict";
import {readFileSync} from "node:fs";
import {openLibrary} from "../examples/wasm64/host.mjs";

const [path, arch] = process.argv.slice(1);
const word = arch === "wasm64" ? BigInt : Number;
const lib = openLibrary(
  new WebAssembly.Module(readFileSync(path)),
  {parse_ip: ["usize", "usize", "usize"], v6_text: ["usize", "usize"], ip_text: ["usize", "usize", "u32"]},
  arch,
  {parse_ip: "u32", v6_text: "usize", ip_text: "usize"},
);

const SENTINEL = 0xa5;
const SRC_CAP = 128;
const base = lib.reserve(256);
const srcPtr = base;
const dstPtr = base + word(SRC_CAP);

function checkParse(inputBytes, wantKind, wantBytes, label) {
  assert.ok(inputBytes.length <= SRC_CAP, "input fits scratch: " + label);
  const src = lib.view(srcPtr, SRC_CAP);
  src.fill(0x5a);
  src.set(inputBytes, 0);
  lib.view(dstPtr, 16).fill(SENTINEL);

  const gotKind = lib.call("parse_ip", srcPtr, word(inputBytes.length), dstPtr);
  assert.equal(gotKind, wantKind, "kind for " + label);

  const dst = [...lib.view(dstPtr, 16)];
  if (wantKind === 0) {
    assert.deepEqual(dst, Array(16).fill(SENTINEL), "dst untouched on None for " + label);
  } else {
    const n = wantKind === 4 ? 4 : 16;
    assert.deepEqual(dst.slice(0, n), [...wantBytes], "bytes for " + label);
    assert.deepEqual(dst.slice(n), Array(16 - n).fill(SENTINEL), "trailing sentinel for " + label);
  }
}

// Each formatter's 39-byte buffer lies between two guards. Everything outside the
// returned length, in the buffer and the guards, must keep the sentinel.
const GUARD = 16;
const TEXT_CAP = 39;
const guardPtr = dstPtr + word(32);

function checkText(name, addr, canon, ...args) {
  lib.view(srcPtr, addr.length).set(addr);
  const region = lib.view(guardPtr, GUARD + TEXT_CAP + GUARD);
  region.fill(SENTINEL);
  const n = Number(lib.call(name, srcPtr, guardPtr + word(GUARD), ...args));
  assert.equal(n, canon.length, name + " length for " + canon);
  const want = Buffer.alloc(region.length, SENTINEL);
  want.write(canon, GUARD, "latin1");
  assert.deepEqual(Buffer.from(region), want, name + " bytes and guards for " + canon);
  assert.deepEqual(Buffer.from(lib.view(srcPtr, addr.length)), addr, name + " source for " + canon);
}

for (const tc of CASES) {
  const input = Buffer.from(tc.in, "base64");
  const want = tc.bytes ? Buffer.from(tc.bytes, "base64") : null;
  checkParse(input, tc.kind, want, JSON.stringify(input.toString("latin1")));
  if (tc.kind !== 0) {
    // Go net/netip's canonical form must also parse to the identical address.
    const canon = Buffer.from(tc.canon, "latin1");
    checkParse(canon, tc.kind, want, "canon " + tc.canon);
    checkText("ip_text", want, tc.canon, tc.kind);
    if (tc.kind === 6) checkText("v6_text", want, tc.canon);
  }
}
`

type ipDiffCase struct {
	Input []byte `json:"in"`
	Kind  uint32 `json:"kind"` // 0 = None, 4 = V4, 6 = V6
	Bytes []byte `json:"bytes,omitempty"`
	Canon string `json:"canon,omitempty"`
}

// oracleIPCase computes the expected Kern std/net parse_ip and format_ip result
// from Go's net/netip. Per Kern's contract, parse_ip accepts numeric IPv4 and
// RFC 4291 IPv6 text without brackets, ports, or zone identifiers.
func oracleIPCase(input []byte) ipDiffCase {
	addr, err := netip.ParseAddr(string(input))
	if err != nil || addr.Zone() != "" {
		return ipDiffCase{Input: input, Kind: 0}
	}
	if addr.Is4() {
		a4 := addr.As4()
		return ipDiffCase{Input: input, Kind: 4, Bytes: append([]byte(nil), a4[:]...), Canon: addr.String()}
	}
	a16 := addr.As16()
	return ipDiffCase{Input: input, Kind: 6, Bytes: append([]byte(nil), a16[:]...), Canon: addr.String()}
}

func ipDiffCases(t *testing.T) []ipDiffCase {
	t.Helper()
	var cases []ipDiffCase
	seen := map[string]bool{}
	add := func(b []byte) {
		k := string(b)
		if seen[k] {
			return
		}
		seen[k] = true
		cases = append(cases, oracleIPCase(b))
	}
	addStr := func(s string) { add([]byte(s)) }

	// IPv4 extremes and representative values.
	for _, s := range []string{
		"0.0.0.0", "255.255.255.255", "127.0.0.1", "192.0.2.255",
		"10.20.30.40", "1.0.255.9", "99.100.199.200", "0.255.0.255",
	} {
		addStr(s)
	}

	// Canonical IPv6 compression: tied zero runs (leftmost wins), strictly longer
	// later runs, edge zeros (leading, trailing, single-zero non-compression, all
	// zeros), case normalization, leading-zero stripping, and IPv4-mapped/embedded.
	for _, s := range []string{
		"::", "0:0:0:0:0:0:0:0", "0000:0000:0000:0000:0000:0000:0000:0000",
		"0000::0000", "::0", "0::", "0::0", "0000:0000::0000:0000",
		"::1", "0:0:0:0:0:0:0:1", "::0:0:0:0:0:1", "::0:0:0:0:0:0:1",
		"1::", "1:0:0:0:0:0:0:0", "1:0:0:0:0:0:0::",
		"0:1:0:0:0:0:0:0", "0:0:0:0:0:0:1:0",
		"::1:2:3:4:5:6:7", "0:1:2:3:4:5:6:7",
		"1:2:3:4:5:6:7::", "1:2:3:4:5:6:7:0",
		"1::2:3:4:5:6:7", "1:0:2:3:4:5:6:7",
		"1:2:3::4:5:6:7", "0:1:0:2:0:3:0:4", "1:0:2:0:3:0:4:0",
		"0:0:1:2:3:4:5:6", "::1:2:3:4:5:6",
		"1:2:3:4:5:6:0:0", "1:2:3:4:5:6::",
		"fe80::", "fe80:0:0:0:0:0:0:0", "ff01::101",
		// Tied zero runs (RFC 5952 §4.2.3: first longest run compresses).
		"2001:db8:0:0:1:0:0:1", "2001:0DB8:0000:0000:0001:0000:0000:0001",
		"0:0:1:0:0:2:0:0", "1:0:0:2:0:0:3:4", "1:0:0:0:2:0:0:0",
		"0:0:0:1:2:0:0:0", "0:0:0:1:0:0:0:2", "1:0:2:0:0:3:0:0",
		// Longer later run beats shorter earlier run.
		"0:0:1:0:0:0:2:3", "1:0:0:2:0:0:0:3", "1:2:0:0:3:0:0:0",
		"0:0:1:2:0:0:0:0", "0:0:0:0:1:2:0:0", "0:1:0:0:2:0:0:0",
		// Uppercase hex and leading zeros within groups.
		"FFFF:FFFF:FFFF:FFFF:FFFF:FFFF:FFFF:FFFF",
		"000a:00bC:0DeF:0000:0001:0010:0100:1000",
		"2001:0DB8:0000:0000:0008:0800:200C:417A",
		// IPv4-mapped (::ffff:a.b.c.d) and non-mapped IPv4-embedded IPv6.
		"::ffff:192.0.2.1", "0:0:0:0:0:ffff:192.0.2.1",
		"0000:0000:0000:0000:0000:FFFF:192.0.2.1", "0:0:0:0::ffff:192.0.2.1",
		"0000:0000:0000:0000:0000:ffff:192.168.100.200", "::ffff:c000:0201",
		"::ffff:0.0.0.0", "::ffff:0:0", "0:0:0:0:0:ffff:0:0",
		"::ffff:0:1", "::ffff:100:0", "::ffff:7f00:1",
		"::ffff:255.255.255.255", "::ffff:ffff:ffff",
		"::ffff:0.1.0.2", "0:0:0:0:0:ffff:1:2",
		"::192.0.2.1", "0:0:0:0:0:0:192.0.2.1", "::0.0.0.0", "::0.0.0.1", "::1.2.3.4",
		"64:ff9b::192.0.2.33", "1:2:3:4:5:6:192.0.2.1",
		"1:2:3:4:5::192.0.2.1", "1::2:3:4:5:1.2.3.4",
		// Near-misses for IPv4-mapped: must stay pure hex in canonical form.
		"0:0:0:0:1:ffff:192.0.2.1", "::fffe:192.0.2.1",
		"::ffff:0:192.0.2.1", "1::ffff:1.2.3.4",
	} {
		addStr(s)
	}

	// Exhaustively cover all 256 zero/non-zero patterns across 8 IPv6 groups so
	// every leading, trailing, interior, single, tied, and unequal zero run is
	// checked against Go net/netip.
	for mask := 0; mask < 256; mask++ {
		var parts [8]string
		for g := 0; g < 8; g++ {
			if (mask>>g)&1 == 0 {
				parts[g] = "0"
			} else {
				parts[g] = fmt.Sprintf("%x", (g+1)*0x111+0xa)
			}
		}
		addStr(strings.Join(parts[:], ":"))
	}

	// Invalid forms per Kern's parse_ip contract, including forms rejected by
	// both Go and Kern plus IPv6 zones (accepted by net/netip, rejected by Kern).
	zoneInputs := []string{"fe80::1%eth0", "fe80::1%en0", "fe80::1%1", "::1%0", "::%lo"}
	for _, z := range zoneInputs {
		a, err := netip.ParseAddr(z)
		if err != nil || a.Zone() == "" {
			t.Fatalf("expected net/netip to accept scoped address %q", z)
		}
		addStr(z)
	}
	for _, s := range []string{
		"", " ", " 1.2.3.4", "1.2.3.4 ", "\t::1", "::1\n",
		"1.2.3.4\x00", "::1\x00", "1.\x00.3.4", "1.2.3.\x80", "::\xff",
		// Invalid IPv4.
		"01.2.3.4", "1.02.3.4", "1.2.03.4", "1.2.3.04", "00.0.0.0", "0.0.0.00", "000.0.0.0", "0000.0.0.0",
		"256.0.0.1", "1.256.0.1", "1.2.3.999", "1000.0.0.0", "1.2.3.4294967296",
		"1", "1.2", "1.2.3", "1.2.3.4.5",
		".1.2.3.4", "1.2.3.4.", "1..2.3", "1.2..3.4", "...",
		"+1.2.3.4", "-1.2.3.4", "0x1.2.3.4", "1.2.3.a", "/.0.0.0", ":.0.0.0",
		"1.2.3.4:80", "1.2.3.4/24", "[1.2.3.4]", "127.0.0.1%lo",
		// Invalid IPv6.
		"[::1]", "[::1]:80", "::1/128", "[::]", "fe80::1%",
		"1::2::3", "::1::", "::::", "0::0::0", strings.Repeat(":", 64),
		":::", "1:::", ":::1", "1:::2",
		":", ":1:2:3:4:5:6:7", ":1::", "1:2:3:4:5:6:7:", "::1:",
		"1:2:3:4:5:6:7", "1:2:3:4:5:6:7:8:9",
		"1:2:3:4:5:6:7:8::", "::1:2:3:4:5:6:7:8", "1:2:3:4::5:6:7:8",
		"::0:0:0:0:0:0:0:1", "1:0:0:0:0:0:0:0::",
		"12345::", "::00000", "00001:2:3:4:5:6:7:8",
		"g::", "1:2:3:4:5:6:7:8g", "+1::", "-1::", "::/", "::@", "::G", "::`",
		"1:2:3:4:5:6:7:1.2.3.4", "1:2:3:4:5:6::1.2.3.4", "0:0:0:0:0:ffff::192.0.2.1",
		"0000:0000:0000:0000:0000:ffff:192.168.100.2001",
		"1::2:3:4:5:6:1.2.3.4", "1:2:3:4:5:1.2.3.4",
		"1.2.3.4::", "::1.2.3.4:5", "::1.2.3", "::1.2.3.4.5",
		"::ffff:256.0.0.1", "::ffff:01.2.3.4", "::1.2.3.4.", "::.1.2.3.4",
		"::ffff:1..2.3", "1::1.2.3.4:", "1:2.3:4:5:6:7:8:9",
	} {
		addStr(s)
	}

	// Deterministic seeded fuzzing: random valid IPv4/IPv6 forms and single-byte
	// mutations checked against net/netip.
	rng := rand.New(rand.NewSource(42))
	mutBytes := []byte(":.09afAFg% \x00")
	for i := 0; i < 32; i++ {
		v4 := fmt.Sprintf("%d.%d.%d.%d", rng.Intn(256), rng.Intn(256), rng.Intn(256), rng.Intn(256))
		addStr(v4)
		var g [8]string
		for k := 0; k < 8; k++ {
			if rng.Intn(3) == 0 {
				g[k] = "0"
			} else {
				val := rng.Intn(0x10000)
				if rng.Intn(2) == 0 {
					g[k] = fmt.Sprintf("%04X", val)
				} else {
					g[k] = fmt.Sprintf("%x", val)
				}
			}
		}
		v6 := strings.Join(g[:], ":")
		addStr(v6)
		// Mutate either v4 or v6 by one byte (delete, replace, or insert).
		base := []byte(v6)
		if i%2 == 0 {
			base = []byte(v4)
		}
		pos := rng.Intn(len(base))
		b := mutBytes[rng.Intn(len(mutBytes))]
		switch i % 3 {
		case 0:
			add(append(append([]byte(nil), base[:pos]...), base[pos+1:]...))
		case 1:
			m := append([]byte(nil), base...)
			m[pos] = b
			add(m)
		default:
			m := append(append([]byte(nil), base[:pos]...), b)
			add(append(m, base[pos:]...))
		}
	}
	return cases
}

func wasmIPHostScript(t *testing.T, cases []ipDiffCase) string {
	t.Helper()
	raw, err := json.Marshal(cases)
	if err != nil {
		t.Fatal(err)
	}
	return "const CASES = " + string(raw) + ";\n" + wasmIPHostBody
}

// buildFreestandingIPProgram generates a freestanding Kern program that runs
// net.parse_ip and net.format_ip over every case (plus idempotence check of
// format_ip -> parse_ip -> format_ip) and returns both the source and the
// expected Go net/netip console transcript.
func buildFreestandingIPProgram(cases []ipDiffCase) (string, []byte) {
	var src strings.Builder
	var want bytes.Buffer
	src.WriteString(`module fs
import "std/net"

func hex_nibble(n: u8) -> u8 {
    if n < 10u8 { return 48u8 + n }
    return 87u8 + n
}

func print_hex(b: view[]u8) {
    var pair: [2]u8 = zero()
    for c in b {
        pair[0usize] = hex_nibble(c >> 4u32)
        pair[1usize] = hex_nibble(c & 15u8)
        print_str(pair)
    }
}

func bytes_eq(a: view[]u8, b: view[]u8) -> bool {
    if len(a) != len(b) { return false }
    for i in 0usize..len(a) {
        if a[i] != b[i] { return false }
    }
    return true
}

func check(text: view[]u8) {
    match net.parse_ip(text) {
        Some(ip) => {
            formatted := net.format_ip(ip)
            match ip {
                V4(b) => {
                    print_str("4 ")
                    print_hex(b)
                    print_str(" ")
                    print_str(formatted.as_view())
                    match net.parse_ip(formatted.as_view()) {
                        Some(again) => match again {
                            V4(b2) => {
                                twice := net.format_ip(again)
                                if !bytes_eq(b, b2) || !bytes_eq(formatted.as_view(), twice.as_view()) {
                                    print_str(" MISMATCH")
                                }
                            }
                            V6(b2) => print_str(" FAMILY")
                        }
                        None => print_str(" REPARSE")
                    }
                }
                V6(b) => {
                    print_str("6 ")
                    print_hex(b)
                    print_str(" ")
                    print_str(formatted.as_view())
                    match net.parse_ip(formatted.as_view()) {
                        Some(again) => match again {
                            V6(b2) => {
                                twice := net.format_ip(again)
                                if !bytes_eq(b, b2) || !bytes_eq(formatted.as_view(), twice.as_view()) {
                                    print_str(" MISMATCH")
                                }
                            }
                            V4(b2) => print_str(" FAMILY")
                        }
                        None => print_str(" REPARSE")
                    }
                }
            }
        }
        None => print_str("0")
    }
    println()
}

func main() -> i32 {
`)
	isPlainASCII := func(b []byte) bool {
		for _, c := range b {
			if c < 0x20 || c >= 0x7f || c == '"' || c == '\\' {
				return false
			}
		}
		return true
	}
	for i, tc := range cases {
		if isPlainASCII(tc.Input) {
			fmt.Fprintf(&src, "    check(%q)\n", string(tc.Input))
		} else {
			fmt.Fprintf(&src, "    b%d := [", i)
			for j, c := range tc.Input {
				if j > 0 {
					src.WriteString(", ")
				}
				fmt.Fprintf(&src, "%du8", c)
			}
			fmt.Fprintf(&src, "]\n    check(b%d)\n", i)
		}
		if tc.Kind == 0 {
			want.WriteString("0\n")
		} else {
			fmt.Fprintf(&want, "%d %s %s\n", tc.Kind, hex.EncodeToString(tc.Bytes), tc.Canon)
		}
	}
	src.WriteString("    return 0i32\n}\n")
	want.WriteString("{\"halt\":{\"code\":0}}\n")
	return src.String(), want.Bytes()
}

// TestWasmIP differentially checks std/net's freestanding IP text routines
// against Go's net/netip:
//   - wasm32 & wasm64 (debug and release): net.parse_ip executes dynamically
//     across the Wasm boundary via openLibrary, matching tests/wasm_calendar_test.go,
//     and net.v6_text formats every IPv6 case into a guarded 39-byte buffer.
//   - Wasm availability contract: net.format_ip / net.format_addr allocate a
//     Vec[u8] (kern_sysalloc) and net.parse_addr reaches kern_net_if_index, so
//     all three are rejected with WASM_UNAVAILABLE on both Wasm widths.
func TestWasmIP(t *testing.T) {
	cases := ipDiffCases(t)
	host := wasmIPHostScript(t, cases)

	testWasmStdLibrary(t, wasmIPParseLibrary, host)

	t.Run("format_unavailable", func(t *testing.T) {
		t.Parallel()
		for _, arch := range []string{"wasm32", "wasm64"} {
			for _, tc := range []struct {
				name, body, wantSub string
			}{
				{
					"format_ip",
					`extern "C" func f() -> usize { t := net.format_ip(net.v4(1u8, 2u8, 3u8, 4u8)); return t.len() }`,
					"kern_sysalloc",
				},
				{
					"format_addr",
					`extern "C" func f() -> usize { t := net.format_addr(net.loopback_v6(80u16)); return t.len() }`,
					"kern_sysalloc",
				},
				{
					"parse_addr",
					`extern "C" func f() -> u32 { match net.parse_addr("1.2.3.4:80") { Some(a) => return 1u32; None => return 0u32 } }`,
					"kern_net_if_index",
				},
			} {
				dir, write, run := selfhostJSONProject(t)
				write("kern.mod", `{"entry":"lib.kern","target":"`+arch+`"}`)
				write("lib.kern", "module lib\nimport \"std/net\"\n"+tc.body+"\n")
				for _, opt := range []string{"debug", "release"} {
					ds := run(2, new(any), "check", "--opt="+opt)
					if len(ds) == 0 {
						t.Fatalf("%s %s %s (%s): expected WASM_UNAVAILABLE", arch, tc.name, opt, dir)
					}
					matched := false
					for _, d := range ds {
						if d.Code != "WASM_UNAVAILABLE" {
							t.Fatalf("%s %s %s: unexpected diagnostic %+v", arch, tc.name, opt, d)
						}
						if strings.Contains(d.Message, tc.wantSub) {
							matched = true
						}
					}
					if !matched {
						t.Fatalf("%s %s %s: expected %q in %+v", arch, tc.name, opt, tc.wantSub, ds)
					}
				}
			}
		}
	})

}

// TestSelfhostFreestandingIP checks the allocating formatter separately from
// Wasm libraries, which have no heap. Compare both targets with net/netip.
func TestSelfhostFreestandingIP(t *testing.T) {
	cases := ipDiffCases(t)
	src, want := buildFreestandingIPProgram(cases)
	dir, write, run := selfhostJSONProject(t)
	write("kern.mod", `{"entry":"app.kern","env":"freestanding"}`)
	write("app.kern", src)
	for _, opt := range []string{"debug", "release"} {
		run(0, new(any), "check", "--env=freestanding", "--opt="+opt)
	}
	got := sourceCommand(t, dir, nil, 0, "run", "--env=freestanding")
	if !bytes.Equal(got, want) {
		t.Fatalf("freestanding interpreter mismatch:\n--- want\n%s\n--- got\n%s", want, got)
	}
	for _, triple := range fsTriples {
		t.Run(triple, func(t *testing.T) {
			bootable(t, triple)
			for _, opt := range []string{"debug", "release"} {
				img := filepath.Join(dir, triple+"-"+opt+".elf")
				sourceCommand(t, dir, nil, 0, "build", "--env=freestanding", "--target="+triple, "--opt="+opt, "-o", img)
				qemuRun(t, triple, img, want)
			}
		})
	}
}
