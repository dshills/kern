package tests

import (
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/netip"
	"os"
	"path/filepath"
	"testing"
)

// Thin extern "C" wrapper passes prefix texts, address bytes and output
// buffers dynamically across linear memory so release builds cannot fold
// std/cidr away and Node checks both Wasm widths against Go's net/netip.
const wasmCIDRLibrary = `module lib
import "std/cidr"
import "std/fmt"
import "std/net"

func load_ip(fam: u32, src: view[]u8) -> net.IpAddr {
    if fam == 4u32 {
        var b: [4]u8 = zero(); for i in 0usize..4usize { b[i] = src[i] }
        return net.IpAddr.V4(b)
    }
    var b: [16]u8 = zero(); for i in 0usize..16usize { b[i] = src[i] }
    return net.IpAddr.V6(b)
}

func store_ip(ip: net.IpAddr, dst: edit[]u8) -> usize {
    match ip {
        V4(b) => { for i in 0usize..4usize { dst[i] = b[i] }; return 4usize }
        V6(b) => { for i in 0usize..16usize { dst[i] = b[i] }; return 16usize }
    }
}

extern "C" func max_text() -> usize { return cidr.max_text }

contract { requires "src, dst, masked (16 bytes) and meta (4 aligned usizes) address valid disjoint ranges" }
func do_parse_write(src: RawPtr[u8], src_len: usize, dst: RawPtr[u8], dst_cap: usize, start: usize, masked: RawPtr[u8], meta: RawPtr[usize]) -> u32 {
    var parsed: Option[cidr.Prefix] = None
    unsafe { with s := ptr_view_seq(src, src_len) { parsed = cidr.parse(s) } }
    status := 0u32; fam := 0usize; bits := 0usize; written := start; need := 0usize
    match parsed {
        Some(p) => {
            bits = usize(p.bits); w := fmt.Writer.new()
            unsafe {
                with mb := ptr_edit_seq(masked, 16usize) { fam = store_ip(p.ip, mb) }
                with d := ptr_edit_seq(dst, dst_cap) {
                    for i in 0usize..start { match w.text(d, ">") { Ok(done) => {}; Err(e) => {} } }
                    match cidr.write(w, d, p) {
                        Ok(done) => { status = 1u32; written = w.written() }
                        Err(e) => { status = 2u32; written = w.written(); need = e.need }
                    }
                }
            }
        }
        None => {}
    }
    unsafe { with m := ptr_edit_seq(meta, 4usize) { m[0usize] = fam; m[1usize] = bits; m[2usize] = written; m[3usize] = need } }
    return status
}

contract { requires "p_ptr and ip_ptr address p_len and ip_len readable bytes" }
func do_contains_text(p_ptr: RawPtr[u8], p_len: usize, ip_ptr: RawPtr[u8], ip_len: usize) -> u32 {
    var parsed: Option[cidr.Prefix] = None
    var addr: Option[net.IpAddr] = None
    unsafe {
        with ps := ptr_view_seq(p_ptr, p_len) { parsed = cidr.parse(ps) }
        with is := ptr_view_seq(ip_ptr, ip_len) { addr = net.parse_ip(is) }
    }
    match parsed {
        Some(p) => match addr {
            Some(ip) => { if cidr.contains(p, ip) { return 1u32 }; return 0u32 }
            None => return 3u32
        }
        None => return 2u32
    }
}

contract { requires "p_ptr addresses p_len readable bytes; ip_ptr addresses 4 (fam 4) or 16 readable bytes" }
func do_contains_bytes(p_ptr: RawPtr[u8], p_len: usize, fam: u32, ip_ptr: RawPtr[u8]) -> u32 {
    var parsed: Option[cidr.Prefix] = None
    n := 16usize; if fam == 4u32 { n = 4usize }
    unsafe {
        with ps := ptr_view_seq(p_ptr, p_len) { parsed = cidr.parse(ps) }
        match parsed {
            Some(p) => { with ib := ptr_view_seq(ip_ptr, n) { if cidr.contains(p, load_ip(fam, ib)) { return 1u32 }; return 0u32 } }
            None => return 2u32
        }
    }
}

contract { requires "ip_ptr, probe_ptr, dst and meta (3 aligned usizes) address valid disjoint ranges" }
func do_hand_built(fam: u32, ip_ptr: RawPtr[u8], bits: u32, pfam: u32, probe_ptr: RawPtr[u8], dst: RawPtr[u8], dst_cap: usize, meta: RawPtr[usize]) -> u32 {
    n := 16usize; if fam == 4u32 { n = 4usize }
    pn := 16usize; if pfam == 4u32 { pn = 4usize }
    status := 0u32; has := 0usize; written := 0usize; need := 0usize
    unsafe {
        var ip: net.IpAddr = net.v4(0u8, 0u8, 0u8, 0u8)
        var probe: net.IpAddr = net.v4(0u8, 0u8, 0u8, 0u8)
        with ib := ptr_view_seq(ip_ptr, n) { ip = load_ip(fam, ib) }
        with pb := ptr_view_seq(probe_ptr, pn) { probe = load_ip(pfam, pb) }
        p := cidr.Prefix { ip: ip, bits: truncate[u8](bits) }
        if cidr.contains(p, probe) { has = 1usize }
        w := fmt.Writer.new()
        with d := ptr_edit_seq(dst, dst_cap) {
            match cidr.write(w, d, p) {
                Ok(done) => { status = 1u32; written = w.written() }
                Err(e) => { status = 2u32; written = w.written(); need = e.need }
            }
        }
        with m := ptr_edit_seq(meta, 3usize) { m[0usize] = has; m[1usize] = written; m[2usize] = need }
    }
    return status
}

extern "C" func parse_write(src: RawPtr[u8], src_len: usize, dst: RawPtr[u8], dst_cap: usize, start: usize, masked: RawPtr[u8], meta: RawPtr[usize]) -> u32 {
    return do_parse_write(src, src_len, dst, dst_cap, start, masked, meta)
}
extern "C" func contains_text(p_ptr: RawPtr[u8], p_len: usize, ip_ptr: RawPtr[u8], ip_len: usize) -> u32 {
    return do_contains_text(p_ptr, p_len, ip_ptr, ip_len)
}
extern "C" func contains_bytes(p_ptr: RawPtr[u8], p_len: usize, fam: u32, ip_ptr: RawPtr[u8]) -> u32 {
    return do_contains_bytes(p_ptr, p_len, fam, ip_ptr)
}
extern "C" func hand_built(fam: u32, ip_ptr: RawPtr[u8], bits: u32, pfam: u32, probe_ptr: RawPtr[u8], dst: RawPtr[u8], dst_cap: usize, meta: RawPtr[usize]) -> u32 {
    return do_hand_built(fam, ip_ptr, bits, pfam, probe_ptr, dst, dst_cap, meta)
}
`

func buildWasmCIDRHost(t *testing.T) string {
	t.Helper()
	type probe struct {
		Family   int
		Address  string
		Contains bool
	}
	type sweepStep struct {
		Bits      int
		Canonical string
		Masked    string
		Probes    []probe
	}
	type sweep struct {
		Family int
		Base   string
		Steps  []sweepStep
	}
	type textProbe struct {
		I string `json:"i"`
		H bool   `json:"h"`
	}
	type textCase struct {
		In string      `json:"in"`
		W  string      `json:"w"`
		F  int         `json:"f"`
		B  int         `json:"b"`
		M  string      `json:"m"`
		P  []textProbe `json:"p"`
	}
	type handCase struct {
		F  int    `json:"f"`
		IP string `json:"ip"`
		B  int    `json:"b"`
		PF int    `json:"pf"`
		PH string `json:"ph"`
		W  string `json:"w"`
		H  bool   `json:"h"`
	}

	addrFrom := func(b []byte) netip.Addr {
		a, ok := netip.AddrFromSlice(b)
		if !ok {
			t.Fatalf("invalid address bytes %x", b)
		}
		return a
	}
	famOf := func(a netip.Addr) int {
		if a.Is6() {
			return 6
		}
		return 4
	}
	flipBit := func(a netip.Addr, bit int) netip.Addr {
		b := append([]byte(nil), a.AsSlice()...)
		b[bit/8] ^= 0x80 >> (bit % 8)
		return addrFrom(b)
	}
	lastAddr := func(p netip.Prefix) netip.Addr {
		b := append([]byte(nil), p.Masked().Addr().AsSlice()...)
		for bit := p.Bits(); bit < len(b)*8; bit++ {
			b[bit/8] |= 0x80 >> (bit % 8)
		}
		return addrFrom(b)
	}
	boundaryFlip := func(a netip.Addr, bits int, withPrefixBit bool) netip.Addr {
		b := append([]byte(nil), a.AsSlice()...)
		if bits < len(b)*8 {
			b[bits/8] ^= byte((1 << (8 - bits%8)) - 1)
		}
		if withPrefixBit && bits > 0 {
			b[(bits-1)/8] ^= 0x80 >> ((bits - 1) % 8)
		}
		return addrFrom(b)
	}
	makeSweep := func(baseText, crossText string, lengths []int) sweep {
		base, cross := netip.MustParseAddr(baseText), netip.MustParseAddr(crossText)
		fam, width := famOf(base), base.BitLen()
		zeroSame := addrFrom(make([]byte, width/8))
		onesBytes := make([]byte, width/8)
		for i := range onesBytes {
			onesBytes[i] = 0xff
		}
		onesSame := addrFrom(onesBytes)
		zeroOther := netip.MustParseAddr("::")
		if fam == 6 {
			zeroOther = netip.MustParseAddr("0.0.0.0")
		}
		steps := make([]sweepStep, 0, len(lengths))
		for _, bits := range lengths {
			p, err := netip.ParsePrefix(fmt.Sprintf("%s/%d", baseText, bits))
			if err != nil {
				t.Fatalf("netip.ParsePrefix(%s/%d): %v", baseText, bits, err)
			}
			m := p.Masked()
			step := sweepStep{Bits: bits, Canonical: m.String(), Masked: hex.EncodeToString(m.Addr().AsSlice())}
			addProbe := func(ip netip.Addr) {
				step.Probes = append(step.Probes, probe{famOf(ip), hex.EncodeToString(ip.AsSlice()), p.Contains(ip)})
			}
			for bit := 0; bit < width; bit++ {
				addProbe(flipBit(base, bit))
			}
			extras := []netip.Addr{
				base, m.Addr(), lastAddr(p), zeroSame, onesSame, zeroOther, cross,
				boundaryFlip(base, bits, false), boundaryFlip(base, bits, true),
			}
			for _, ip := range extras {
				addProbe(ip)
			}
			steps = append(steps, step)
		}
		return sweep{Family: fam, Base: baseText, Steps: steps}
	}

	rangeIncl := func(n int) []int {
		out := make([]int, n+1)
		for i := range out {
			out[i] = i
		}
		return out
	}
	sweeps := []sweep{
		makeSweep("203.173.90.165", "::ffff:203.173.90.165", rangeIncl(32)),
		makeSweep("2001:db8:8421:dead:beef:cafe:a55a:ff81", "203.173.90.165", rangeIncl(128)),
		makeSweep("::ffff:203.173.90.165", "203.173.90.165", []int{0, 1, 7, 8, 79, 80, 81, 95, 96, 97, 103, 104, 105, 111, 112, 119, 120, 121, 127, 128}),
	}

	rawTexts := []struct {
		prefix string
		probes []string
	}{
		{"0.0.0.0/0", []string{"0.0.0.0", "255.255.255.255", "::", "::ffff:0.0.0.0"}},
		{"255.255.255.255/0", []string{"0.0.0.0", "255.255.255.255", "::"}},
		{"255.255.255.255/1", []string{"128.0.0.0", "127.255.255.255", "255.255.255.255"}},
		{"10.1.2.3/7", []string{"10.0.0.0", "11.255.255.255", "9.255.255.255", "12.0.0.0"}},
		{"10.1.2.3/8", []string{"10.0.0.0", "10.255.255.255", "11.0.0.0", "::ffff:10.0.0.1"}},
		{"10.1.2.3/9", []string{"10.0.0.0", "10.127.255.255", "10.128.0.0"}},
		{"192.0.2.255/25", []string{"192.0.2.128", "192.0.2.255", "192.0.2.127", "::ffff:192.0.2.128"}},
		{"192.0.2.255/31", []string{"192.0.2.254", "192.0.2.255", "192.0.2.253"}},
		{"192.0.2.255/32", []string{"192.0.2.255", "192.0.2.254", "::ffff:192.0.2.255"}},
		{"::/0", []string{"::", "ffff::", "0.0.0.0", "10.0.0.1", "::ffff:10.0.0.1"}},
		{"ffff:ffff:ffff:ffff:ffff:ffff:ffff:ffff/0", []string{"::", "ffff:ffff:ffff:ffff:ffff:ffff:ffff:ffff", "0.0.0.0"}},
		{"FFFF:ffff:ffff:ffff:ffff:ffff:ffff:ffff/128", []string{"ffff:ffff:ffff:ffff:ffff:ffff:ffff:ffff", "ffff:ffff:ffff:ffff:ffff:ffff:ffff:fffe"}},
		{"2001:DB8:0:0:1:0:0:1/128", []string{"2001:db8::1:0:0:1", "2001:db8::1:0:0:2"}},
		{"2001:0db8:0000:0000:0001:0000:0000:0001/64", []string{"2001:db8::", "2001:db8::ffff:ffff:ffff:ffff", "2001:db8:0:1::"}},
		{"2001:db8:0:1:1:1:1:1/128", []string{"2001:db8:0:1:1:1:1:1", "2001:db8:0:1:1:1:1:0"}},
		{"1:0:0:2:0:0:3:4/128", []string{"1::2:0:0:3:4", "1::2:0:0:3:5"}},
		{"0:0:1:0:0:0:2:3/128", []string{"0:0:1::2:3", "0:0:1::2:2"}},
		{"fe80::1/10", []string{"fe80::", "febf:ffff:ffff:ffff:ffff:ffff:ffff:ffff", "fec0::", "fe7f::"}},
		{"2001:db8:8421::a5a5:1/35", []string{"2001:db8:8000::", "2001:db8:9fff:ffff:ffff:ffff:ffff:ffff", "2001:db8:a000::", "2001:db8:7fff::"}},
		{"2001:db8::1/63", []string{"2001:db8:0:0::", "2001:db8:0:1:ffff:ffff:ffff:ffff", "2001:db8:0:2::"}},
		{"2001:db8::1/65", []string{"2001:db8::", "2001:db8::7fff:ffff:ffff:ffff", "2001:db8::8000:0:0:0"}},
		{"::1/127", []string{"::", "::1", "::2"}},
		{"::1/128", []string{"::1", "::", "0.0.0.1"}},
		{"::ffff:0:0/96", []string{"::ffff:0.0.0.0", "::ffff:255.255.255.255", "0.0.0.0"}},
		{"::ffff:10.0.0.0/104", []string{"10.0.0.1", "::ffff:10.0.0.1", "::FFFF:10.255.255.255", "::ffff:11.0.0.0"}},
		{"::ffff:192.0.2.1/95", []string{"::fffe:0:0", "::ffff:255.255.255.255", "::fffd:ffff:ffff", "192.0.2.1"}},
		{"::ffff:192.0.2.1/96", []string{"::ffff:0.0.0.0", "::ffff:255.255.255.255", "::fffe:ffff:ffff", "192.0.2.1"}},
		{"::ffff:192.0.2.1/120", []string{"::ffff:192.0.2.0", "::ffff:192.0.2.255", "::ffff:192.0.3.0", "192.0.2.1"}},
		{"2001:db8::192.0.2.1/120", []string{"2001:db8::c000:200", "2001:db8::c000:2ff", "2001:db8::c000:300"}},
	}
	texts := make([]textCase, 0, len(rawTexts))
	for _, tc := range rawTexts {
		p, err := netip.ParsePrefix(tc.prefix)
		if err != nil {
			t.Fatalf("netip.ParsePrefix(%q): %v", tc.prefix, err)
		}
		m := p.Masked()
		probes := make([]textProbe, 0, len(tc.probes))
		for _, ipText := range tc.probes {
			addr := netip.MustParseAddr(ipText)
			probes = append(probes, textProbe{I: ipText, H: m.Contains(addr)})
		}
		texts = append(texts, textCase{
			In: tc.prefix, W: m.String(), F: famOf(m.Addr()), B: m.Bits(),
			M: hex.EncodeToString(m.Addr().AsSlice()), P: probes,
		})
	}

	bad := []string{
		"", "/", "/8", "10.0.0.0", "::", "10.0.0.0/",
		"10.0.0.0/33", "10.0.0.0/128", "::/129", "::/256", "::/999", "::/1000",
		"10.0.0.0/08", "10.0.0.0/00", "10.0.0.0/+8", "10.0.0.0/-1",
		"10.0.0.0/ 8", "10.0.0.0/8 ", " 10.0.0.0/8", "10.0.0.0/8/8",
		"10.0.0.0//8", "10.0.0.0/a", "10.0.0.0/255.0.0.0", "10.0.0/8",
		"256.0.0.0/8", "010.0.0.0/8", "[::]/0", "fe80::1%1/64", "1::2::3/64",
	}
	for _, s := range bad {
		if p, err := netip.ParsePrefix(s); err == nil {
			t.Fatalf("expected netip.ParsePrefix(%q) to fail, got %v", s, p)
		}
	}

	makeHand := func(ipText string, bits int, probeText string) handCase {
		ip, probe := netip.MustParseAddr(ipText), netip.MustParseAddr(probeText)
		m := netip.PrefixFrom(ip, min(bits, ip.BitLen())).Masked()
		return handCase{
			F: famOf(ip), IP: hex.EncodeToString(ip.AsSlice()), B: bits,
			PF: famOf(probe), PH: hex.EncodeToString(probe.AsSlice()), W: m.String(), H: m.Contains(probe),
		}
	}
	hand := []handCase{
		makeHand("10.1.2.3", 8, "10.9.9.9"),
		makeHand("10.1.2.3", 8, "11.1.2.3"),
		makeHand("10.1.2.3", 255, "10.1.2.3"),
		makeHand("10.1.2.3", 255, "10.1.2.2"),
		makeHand("10.1.2.3", 0, "::"),
		makeHand("2001:db8:8421::1234", 35, "2001:db8:9fff::1"),
		makeHand("2001:db8:8421::1234", 35, "2001:db8:a000::1"),
		makeHand("2001:db8::1", 255, "2001:db8::1"),
		makeHand("2001:db8::1", 255, "2001:db8::2"),
		makeHand("::", 0, "10.1.2.3"),
	}

	raw, err := json.Marshal(struct {
		Sweeps []sweep    `json:"sweeps"`
		Texts  []textCase `json:"texts"`
		Bad    []string   `json:"bad"`
		Hand   []handCase `json:"hand"`
	}{sweeps, texts, bad, hand})
	if err != nil {
		t.Fatal(err)
	}
	vectorsPath := filepath.Join(t.TempDir(), "vectors.json")
	if err := os.WriteFile(vectorsPath, raw, 0600); err != nil {
		t.Fatal(err)
	}
	return fmt.Sprintf(wasmCIDRHostTemplate, vectorsPath)
}

const wasmCIDRHostTemplate = `
import assert from "node:assert/strict";
import {readFileSync} from "node:fs";
import {openLibrary} from "../examples/wasm64/host.mjs";

const data = JSON.parse(readFileSync(%q, "utf8"));
const [path, arch] = process.argv.slice(1);
const wide = arch === "wasm64", word = wide ? BigInt : Number;
const lib = openLibrary(new WebAssembly.Module(readFileSync(path)), {
  max_text: [],
  parse_write: ["usize", "usize", "usize", "usize", "usize", "usize", "usize"],
  contains_text: ["usize", "usize", "usize", "usize"],
  contains_bytes: ["usize", "usize", "u32", "usize"],
  hand_built: ["u32", "usize", "u32", "u32", "usize", "usize", "usize", "usize"],
}, arch, {
  max_text: "usize", parse_write: "u32", contains_text: "u32", contains_bytes: "u32", hand_built: "u32",
});

const base = lib.reserve(512);
const metaPtr = base, maskedPtr = base + word(64);
const srcPtr = base + word(97), probePtr = base + word(195), dstPtr = base + word(291); // unaligned
const SENTINEL = 0x5a, enc = new TextEncoder(), dec = new TextDecoder();
const fromHex = s => Uint8Array.from(Buffer.from(s, "hex"));
const toHex = b => Buffer.from(b).toString("hex");
const putBytes = (ptr, b) => { lib.view(ptr, b.length).set(b); return b.length; };
const putStr = (ptr, s) => putBytes(ptr, enc.encode(s));
const readMeta = n => {
  const b = lib.view(metaPtr, n * (wide ? 8 : 4), wide ? 8 : 4);
  const dv = new DataView(b.buffer, b.byteOffset, b.byteLength);
  return Array.from({length: n}, (_, i) => Number(wide ? dv.getBigUint64(i * 8, true) : dv.getUint32(i * 4, true)));
};
const parseWrite = (text, cap = 64, start = 0) => {
  const n = putStr(srcPtr, text);
  lib.view(maskedPtr, 16).fill(0); lib.view(dstPtr, 64).fill(SENTINEL);
  const st = lib.call("parse_write", srcPtr, word(n), dstPtr, word(cap), word(start), maskedPtr, metaPtr);
  const [famLen, bits, written, need] = readMeta(4);
  const dst = new Uint8Array(lib.view(dstPtr, 64));
  return {st, fam: famLen === 4 ? 4 : famLen === 16 ? 6 : 0, bits, written, need,
    masked: famLen ? toHex(lib.view(maskedPtr, famLen)) : "",
    text: st === 1 ? dec.decode(dst.subarray(start, written)) : "", dst};
};
const containsBytes = (prefix, fam, bytes) => {
  const n = putStr(srcPtr, prefix); putBytes(probePtr, bytes);
  return lib.call("contains_bytes", srcPtr, word(n), fam, probePtr);
};
const containsText = (prefix, ip) => {
  const pn = putStr(srcPtr, prefix), inLen = putStr(probePtr, ip);
  return lib.call("contains_text", srcPtr, word(pn), probePtr, word(inLen));
};
assert.equal(lib.call("max_text"), word(43), "cidr.max_text");

for (const sw of data.sweeps) {
  for (const step of sw.Steps) {
    const input = sw.Base + "/" + step.Bits, got = parseWrite(input);
    assert.deepEqual([got.st, got.fam, got.bits, got.masked, got.text],
                     [1, sw.Family, step.Bits, step.Masked, step.Canonical], input);
    const rt = parseWrite(got.text);
    assert.deepEqual([rt.st, rt.masked, rt.text], [1, step.Masked, step.Canonical], "roundtrip " + got.text);
    for (const probe of step.Probes) {
      assert.equal(containsBytes(input, probe.Family, fromHex(probe.Address)),
                   probe.Contains ? 1 : 0, input + " contains " + probe.Address);
    }
  }
}

for (const tc of data.texts) {
  const got = parseWrite(tc.in);
  assert.deepEqual([got.st, got.fam, got.bits, got.masked, got.text], [1, tc.f, tc.b, tc.m, tc.w], tc.in);
  const rt = parseWrite(got.text);
  assert.deepEqual([rt.st, rt.text], [1, tc.w], "roundtrip " + tc.w);
  for (const p of tc.p) {
    assert.equal(containsText(tc.in, p.i), p.h ? 1 : 0, tc.in + " contains " + p.i);
    assert.equal(containsText(tc.w, p.i), p.h ? 1 : 0, tc.w + " contains " + p.i);
  }
}

const zeroV4 = new Uint8Array(4);
for (const bad of data.bad) {
  assert.equal(parseWrite(bad).st, 0, "bad parse " + JSON.stringify(bad));
  assert.equal(containsBytes(bad, 4, zeroV4), 2, "bad contains " + JSON.stringify(bad));
}

for (const [input, want] of [
  ["10.1.2.3/8", "10.0.0.0/8"], ["::/0", "::/0"],
  ["FFFF:ffff:ffff:ffff:ffff:ffff:ffff:ffff/128", "ffff:ffff:ffff:ffff:ffff:ffff:ffff:ffff/128"],
]) {
  const start = 2, need = want.length, zero = parseWrite(input, 0, 0);
  assert.deepEqual([zero.st, zero.written, zero.need], [2, 0, need], "zero cap " + input);
  assert.ok(zero.dst.every(b => b === SENTINEL), "zero cap untouched " + input);
  const full = parseWrite(input, start + need - 1, start);
  assert.deepEqual([full.st, full.written, full.need], [2, start, need], "full " + input);
  assert.equal(dec.decode(full.dst.subarray(0, start)), ">>");
  assert.ok(full.dst.subarray(start).every(b => b === SENTINEL), "full untouched " + input);
  const ok = parseWrite(input, start + need, start);
  assert.deepEqual([ok.st, ok.written, ok.text], [1, start + need, want], "exact " + input);
  assert.equal(dec.decode(ok.dst.subarray(0, start)), ">>");
  assert.ok(ok.dst.subarray(start + need).every(b => b === SENTINEL), "suffix untouched " + input);
}

for (const hc of data.hand) {
  putBytes(srcPtr, fromHex(hc.ip)); putBytes(probePtr, fromHex(hc.ph)); lib.view(dstPtr, 64).fill(SENTINEL);
  assert.equal(lib.call("hand_built", hc.f, srcPtr, hc.b, hc.pf, probePtr, dstPtr, word(64), metaPtr), 1, hc.w);
  const [has, written] = readMeta(3);
  assert.deepEqual([has, dec.decode(lib.view(dstPtr, written))], [hc.h ? 1 : 0, hc.w], "hand " + hc.w);
}
`

// std/cidr parse, write and contains must match Go net/netip Masked prefixes
// and Contains across all IPv4/IPv6 prefix lengths, mixed families and
// partial-byte boundaries on both Wasm widths in debug and release builds.
func TestWasmCIDR(t *testing.T) {
	testWasmStdLibrary(t, wasmCIDRLibrary, buildWasmCIDRHost(t))
}
