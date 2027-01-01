package tests

import (
	"bytes"
	"encoding/json"
	"fmt"
	"hash/fnv"
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"github.com/dshills/kern/compiler/backend/native"
	"github.com/dshills/kern/compiler/source"
)

// normalCorpus builds the images of normalCase in Kern, filters each into a
// chain in both ways, and hashes the whole buffer. Native and Wasm builds share
// it, so one exact oracle in Go checks every target.
const normalCorpus = `
import "std/color"
import "std/texture"

func fill_normals(w: usize, h: usize, kind: u32, dst: edit[]u8) {
    var state: u64 = u64(w) * 7919u64 + u64(h) * 104729u64 + u64(kind) * 1299709u64
    var lead: [3]u8 = zero()
    for i in 0usize..w * h {
        for c in 0usize..4usize {
            state = (state * 1103515245u64 + 12345u64) & 2147483647u64
            b := truncate[u8]((state >> 16u32) & 255u64)
            var v: u8 = b
            if c < 3usize {
                if i == 0usize { lead[c] = b }
                if kind == 1u32 {
                    v = 128u8
                    if b % 3u8 == 0u8 { v = 0u8 }
                    if b % 3u8 == 1u8 { v = 255u8 }
                }
                if kind == 2u32 { v = 126u8 + b % 4u8 }
                if kind == 3u32 { v = lead[c] }
                if kind == 4u32 { v = [164u8, 181u8, 238u8][c] }
            }
            dst[i * 4usize + c] = v
        }
    }
}

// chain_digest is the FNV-1a hash of the chain and the 8 spare bytes after it,
// or 0 if a call fails or the two ways of filling a chain disagree.
func chain_digest(w: usize, h: usize, kind: u32) -> u32 {
    var base: [1200]u8 = zero()
    var chain: [1600]u8 = zero()
    var place: [1600]u8 = zero()
    size := w * h * 4usize
    if size > 1200usize { return 0u32 }
    fill_normals(w, h, kind, base[0usize:size])
    fill_normals(w, h, kind, place[0usize:size])
    var total: usize = 0usize
    match texture.chain_byte_len(w, h) {
        Ok(n) => total = n
        Err(e) => return 0u32
    }
    if total + 8usize > 1600usize { return 0u32 }
    for i in total..total + 8usize {
        chain[i] = 165u8
        place[i] = 165u8
    }
    match texture.generate_chain(w, h, base[0usize:size], texture.Mode.NormalMap, chain) {
        Ok(n) => { if n != total { return 0u32 } }
        Err(e) => return 0u32
    }
    match texture.generate_chain_in_place(w, h, texture.Mode.NormalMap, place) {
        Ok(n) => { if n != total { return 0u32 } }
        Err(e) => return 0u32
    }
    var hash: u32 = 2166136261u32
    for i in 0usize..total + 8usize {
        if chain[i] != place[i] { return 0u32 }
        hash = wrapping_mul(hash ^ u32(chain[i]), 16777619u32)
    }
    return hash
}
`

type normalCase struct {
	W, H, Kind int
	Want       uint32
}

const normalKinds = 5

func normalImage(w, h, kind int) []byte {
	state := uint64(w)*7919 + uint64(h)*104729 + uint64(kind)*1299709
	out := make([]byte, w*h*4)
	for i := range out {
		state = (state*1103515245 + 12345) & 0x7fffffff
		b := byte(state >> 16)
		out[i] = b
		if i%4 == 3 {
			continue
		}
		switch kind {
		case 1:
			out[i] = [3]byte{0, 255, 128}[b%3]
		case 2:
			out[i] = 126 + b%4
		case 3:
			out[i] = out[i%4]
		case 4:
			out[i] = [3]byte{164, 181, 238}[i%4]
		}
	}
	return out
}

// exactNormalCode is round_half_up(127.5 + 127.5*s/sqrt(n)) in integers: the
// largest v in 0..=255 with (2v-256)*sqrt(n) <= 255*s.
func exactNormalCode(s, n int64) byte {
	for v := int64(255); v > 0; v-- {
		a, b := 2*v-256, 255*s
		var below bool
		switch {
		case a <= 0 && b >= 0:
			below = true
		case a > 0 && b < 0:
			below = false
		case a > 0:
			below = a*a*n <= b*b
		default:
			below = a*a*n >= b*b
		}
		if below {
			return byte(v)
		}
	}
	return 0
}

// normalPaths counts the texels decided by each rule, so that a corpus which
// stops reaching one of them fails.
type normalPaths struct{ flat, kept, drift, scaled int }

func exactNormalLevel(w, h int, src []byte, paths *normalPaths) (int, int, []byte) {
	dw, dh := oracleNextDim(w), oracleNextDim(h)
	dst := make([]byte, 0, dw*dh*4)
	for dy := range dh {
		ys, _ := oracleAxisTaps(h, dh, dy)
		for dx := range dw {
			xs, _ := oracleAxisTaps(w, dw, dx)
			var sum [4]int64
			var total int64
			same := true
			first := src[(ys[0].idx*w+xs[0].idx)*4:][:4]
			for _, y := range ys {
				for _, x := range xs {
					px := src[(y.idx*w+x.idx)*4:][:4]
					weight := int64(x.w) * int64(y.w)
					total += weight
					same = same && bytes.Equal(px[:3], first[:3])
					for c := range 3 {
						sum[c] += weight * (2*int64(px[c]) - 255)
					}
					sum[3] += weight * int64(px[3])
				}
			}
			alpha := byte((2*sum[3] + total) / (2 * total))
			n := sum[0]*sum[0] + sum[1]*sum[1] + sum[2]*sum[2]
			unit := [3]byte{exactNormalCode(sum[0], n), exactNormalCode(sum[1], n), exactNormalCode(sum[2], n)}
			one := n / (total * total)
			switch {
			case n <= 3*total*total:
				paths.flat++
				unit = [3]byte{128, 128, 255}
			// (255 - sqrt(3))^2 = 64144.7 and (255 + sqrt(3))^2 = 65911.3.
			case same && one >= 64145 && one <= 65911:
				paths.kept++
				if !bytes.Equal(unit[:], first[:3]) {
					paths.drift++
				}
				copy(unit[:], first)
			default:
				paths.scaled++
			}
			dst = append(dst, unit[0], unit[1], unit[2], alpha)
		}
	}
	return dw, dh, dst
}

func normalCases(t *testing.T) []normalCase {
	t.Helper()
	sizes := [][2]int{{16, 16}, {17, 13}, {13, 17}, {1, 63}, {63, 1}, {33, 9}}
	for h := 1; h <= 9; h++ {
		for w := 1; w <= 9; w++ {
			sizes = append(sizes, [2]int{w, h})
		}
	}
	var cases []normalCase
	var paths normalPaths
	for _, size := range sizes {
		for kind := range normalKinds {
			w, h := size[0], size[1]
			level := normalImage(w, h, kind)
			hash := fnv.New32a()
			hash.Write(level)
			for w > 1 || h > 1 {
				w, h, level = exactNormalLevel(w, h, level, &paths)
				hash.Write(level)
			}
			hash.Write(bytes.Repeat([]byte{165}, 8))
			cases = append(cases, normalCase{size[0], size[1], kind, hash.Sum32()})
		}
	}
	if paths.flat < 100 || paths.kept < 100 || paths.drift < 100 || paths.scaled < 100 {
		t.Fatalf("the corpus misses a rule: %+v", paths)
	}
	return cases
}

// TestTextureNormalOracle compares native chains with the exact oracle, in
// builds from both compilers.
func TestTextureNormalOracle(t *testing.T) {
	if !native.Available() {
		t.Skip("native toolchain unavailable")
	}
	cases := normalCases(t)
	var src, want bytes.Buffer
	src.WriteString("module driver\n" + normalCorpus + "\nfunc main() {\n")
	for _, c := range cases {
		fmt.Fprintf(&src, "    print_u64(u64(chain_digest(%dusize, %dusize, %du32)))\n    println()\n", c.W, c.H, c.Kind)
		fmt.Fprintln(&want, c.Want)
	}
	src.WriteString("}\n")
	check := func(t *testing.T, bin string) {
		t.Helper()
		out, err := exec.Command(bin).CombinedOutput()
		if err != nil {
			t.Fatalf("%v\n%s", err, out)
		}
		got, exp := bytes.Split(out, []byte("\n")), bytes.Split(want.Bytes(), []byte("\n"))
		if len(got) != len(exp) {
			t.Fatalf("%d lines, want %d", len(got), len(exp))
		}
		for i, c := range cases {
			if !bytes.Equal(got[i], exp[i]) {
				t.Errorf("%dx%d kind %d: digest %s, want %s", c.W, c.H, c.Kind, got[i], exp[i])
			}
		}
	}
	for _, level := range []string{"debug", "release"} {
		t.Run("go/"+level, func(t *testing.T) {
			t.Parallel()
			bin := filepath.Join(t.TempDir(), "normals")
			files := []*source.File{{Name: "driver.kern", Bytes: src.Bytes()}}
			if ds, err := native.Build(files, bin, native.Options{Opt: level}); err != nil || len(ds) > 0 {
				t.Fatalf("native build: %v\n%s", err, render(ds))
			}
			check(t, bin)
		})
		t.Run("selfhost/"+level, func(t *testing.T) {
			t.Parallel()
			dir, write, _ := selfhostJSONProject(t)
			write("driver.kern", src.String())
			write("kern.mod", `{"entry":"driver.kern"}`)
			bin := filepath.Join(dir, "normals")
			sourceCommand(t, dir, nil, 0, "build", "--opt="+level, "-o", bin)
			check(t, bin)
		})
	}
}

// TestTextureNormalFixture runs the fixture through the self-hosted compiler.
// The general harness covers the interpreter and the Go compiler.
func TestTextureNormalFixture(t *testing.T) {
	if !native.Available() {
		t.Skip("clang not available")
	}
	src, err := os.ReadFile("run/texture_normals.kern")
	if err != nil {
		t.Fatal(err)
	}
	want, err := os.ReadFile("run/texture_normals.out")
	if err != nil {
		t.Fatal(err)
	}
	for _, level := range []string{"debug", "release"} {
		t.Run(level, func(t *testing.T) {
			t.Parallel()
			dir, write, _ := selfhostJSONProject(t)
			write("main.kern", string(src))
			write("kern.mod", `{"entry":"main.kern"}`)
			bin := filepath.Join(dir, "normals")
			sourceCommand(t, dir, nil, 0, "build", "--opt="+level, "-o", bin)
			got, err := exec.Command(bin).CombinedOutput()
			if err != nil || !bytes.Equal(got, want) {
				t.Fatalf("%v\ngot:\n%s\nwant:\n%s", err, got, want)
			}
		})
	}
}

// The corpus needs no host, so it must also check without one.
func TestTextureNormalFreestanding(t *testing.T) {
	if !native.Available() {
		t.Skip("clang not available")
	}
	_, write, run := selfhostJSONProject(t)
	write("lib.kern", "module lib\n"+normalCorpus)
	write("kern.mod", `{"entry":"lib.kern","env":"freestanding"}`)
	for _, level := range []string{"debug", "release"} {
		run(0, new(any), "check", "--env=freestanding", "--opt="+level)
	}
}

const wasmNormalLibrary = "module lib\n" + normalCorpus + `
extern "C" func digest(w: usize, h: usize, kind: u32) -> u32 {
    return chain_digest(w, h, kind)
}

// status is the error code of a w x h downsample from src_len bytes into
// dst_len, plus 100 if a byte of the destination changed.
extern "C" func status(w: usize, h: usize, src_len: usize, dst_len: usize) -> u32 {
    var src: [64]u8 = zero()
    var dst: [16]u8 = zero()
    if src_len > 64usize || dst_len > 16usize { return 99u32 }
    var code: u32 = 0u32
    match texture.downsample(w, h, src[0usize:src_len], texture.Mode.NormalMap, dst[0usize:dst_len]) {
        Ok(n) => code = 0u32
        Err(e) => match e {
            InvalidDimensions => code = 1u32
            Overflow => code = 2u32
            InvalidSrcLen => code = 3u32
            InvalidLevel => code = 4u32
            ShortBuffer(need) => code = 1000u32 + truncate[u32](need)
        }
    }
    for i in 0usize..16usize { if dst[i] != 0u8 { return code + 100u32 } }
    return code
}
`

const wasmNormalHost = `
import assert from "node:assert/strict";
import {readFileSync} from "node:fs";
import {openLibrary} from "../examples/wasm64/host.mjs";

const [path, arch] = process.argv.slice(1);
const word = arch === "wasm64" ? BigInt : Number;
const lib = openLibrary(
  new WebAssembly.Module(readFileSync(path)),
  {digest: ["usize", "usize", "u32"], status: ["usize", "usize", "usize", "usize"]},
  arch,
  {digest: "u32", status: "u32"},
);
const cases = %s;
for (const {W, H, Kind, Want} of cases) {
  assert.equal(lib.call("digest", word(W), word(H), Kind) >>> 0, Want, W + "x" + H + " kind " + Kind);
}
// The smallest width whose width * 4 bytes overflow.
const wide = word(arch === "wasm64" ? 2n ** 62n : 2 ** 30);
const status = (w, h, src, dst) => lib.call("status", w, h, word(src), word(dst));
assert.equal(status(word(0), word(2), 0, 4), 1, "no width");
assert.equal(status(wide, word(1), 24, 4), 2, "overflow");
assert.equal(status(wide - word(1), word(1), 24, 4), 3, "largest size");
assert.equal(status(word(3), word(2), 32, 4), 3, "padded rows");
assert.equal(status(word(3), word(2), 24, 3), 1004, "short destination");
assert.equal(status(word(3), word(2), 24, 16), 100, "written");
`

// TestWasmTextureNormals holds wasm32 and wasm64, debug and release, to the
// digests that the native builds are held to.
func TestWasmTextureNormals(t *testing.T) {
	cases, err := json.Marshal(normalCases(t))
	if err != nil {
		t.Fatal(err)
	}
	testWasmStdLibrary(t, wasmNormalLibrary, fmt.Sprintf(wasmNormalHost, cases))
}
