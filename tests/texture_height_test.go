package tests

import (
	"bytes"
	"encoding/json"
	"fmt"
	"hash/fnv"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/dshills/kern/compiler/backend/native"
	"github.com/dshills/kern/compiler/check"
	"github.com/dshills/kern/compiler/interp"
	"github.com/dshills/kern/compiler/lower"
	"github.com/dshills/kern/compiler/opt"
	"github.com/dshills/kern/compiler/resolve"
	"github.com/dshills/kern/compiler/source"
)

// heightCorpus has two parts that every engine runs. height_digest hashes a
// normal map and its mip chain for the exact oracle in Go. The check functions
// state the documented behavior with values worked out by hand.
//
// It is inline, not a fixture under run/, so that the hosted-only inventory
// does not count it.
const heightCorpus = `
import "std/color"
import "std/texture"

func fill_heights(w: usize, h: usize, kind: u32, dst: edit[]u8) {
    var state: u64 = u64(w) * 7919u64 + u64(h) * 104729u64 + u64(kind) * 1299709u64
    for i in 0usize..w * h * 4usize {
        state = (state * 1103515245u64 + 12345u64) & 2147483647u64
        b := truncate[u8]((state >> 16u32) & 255u64)
        dst[i] = b
        if i % 4usize == 0usize {
            if kind == 1u32 { dst[i] = (b & 1u8) * 255u8 }
            if kind == 2u32 { dst[i] = 100u8 + b % 4u8 }
            if kind == 3u32 { dst[i] = truncate[u8](i / 4usize % w * 7usize + i / 4usize / w * 5usize) }
        }
    }
}

// height_digest is the FNV-1a hash of the chain and the 8 spare bytes after
// it, or 0 if a call fails.
func height_digest(w: usize, h: usize, kind: u32, strength: f64, tile: bool) -> u32 {
    var src: [1200]u8 = zero()
    var chain: [1600]u8 = zero()
    size := w * h * 4usize
    if size > 1200usize { return 0u32 }
    fill_heights(w, h, kind, src[0usize:size])
    var total: usize = 0usize
    match texture.chain_byte_len(w, h) {
        Ok(n) => total = n
        Err(e) => return 0u32
    }
    if total + 8usize > 1600usize { return 0u32 }
    for i in 0usize..total + 8usize { chain[i] = 165u8 }
    var edge: texture.Edge = texture.Edge.Clamp
    if tile { edge = texture.Edge.Repeat }
    match texture.height_to_normal(w, h, src[0usize:size], strength, edge, chain) {
        Ok(n) => { if n != size { return 0u32 } }
        Err(e) => return 0u32
    }
    for i in size..total + 8usize { if chain[i] != 165u8 { return 0u32 } }
    match texture.generate_chain_in_place(w, h, texture.Mode.NormalMap, chain) {
        Ok(n) => { if n != total { return 0u32 } }
        Err(e) => return 0u32
    }
    var hash: u32 = 2166136261u32
    for i in 0usize..total + 8usize {
        hash = wrapping_mul(hash ^ u32(chain[i]), 16777619u32)
    }
    return hash
}

// normals_are converts a height list with alpha 77 and compares every normal
// with the same number of expected RGB triples.
func normals_are(
    w: usize, h: usize, heights: view[]u8, strength: f64, edge: texture.Edge, want: view[]u8
) -> bool {
    var src: [64]u8 = zero()
    var dst: [64]u8 = zero()
    count := w * h
    if count > 16usize || len(heights) != count || len(want) != count * 3usize { return false }
    for i in 0usize..count {
        // Green and blue must not matter.
        src[i * 4usize] = heights[i]
        src[i * 4usize + 1usize] = truncate[u8](i * 91usize & 255usize)
        src[i * 4usize + 2usize] = truncate[u8](i * 53usize & 255usize)
        src[i * 4usize + 3usize] = 77u8
    }
    match texture.height_to_normal(w, h, src[0usize:count * 4usize], strength, edge, dst) {
        Ok(n) => { if n != count * 4usize { return false } }
        Err(e) => return false
    }
    for i in 0usize..count {
        for c in 0usize..3usize {
            if dst[i * 4usize + c] != want[i * 3usize + c] { return false }
        }
        if dst[i * 4usize + 3usize] != 77u8 { return false }
    }
    return true
}

// enormous is 2^512. It is a finite strength, but its square is not finite.
func enormous() -> f64 {
    var x: f64 = 2.0f64
    for i in 0usize..9usize { x = x * x }
    return x
}

func check_flat() -> u32 {
    flat := [128u8, 128u8, 255u8, 128u8, 128u8, 255u8, 128u8, 128u8, 255u8, 128u8, 128u8, 255u8]
    level := [200u8, 200u8, 200u8, 200u8]
    bumpy := [0u8, 255u8, 90u8, 3u8]
    clamp := texture.Edge.Clamp
    tile := texture.Edge.Repeat
    if !normals_are(2usize, 2usize, level, 5.0f64, clamp, flat) { return 1u32 }
    if !normals_are(2usize, 2usize, level, enormous(), tile, flat) { return 2u32 }
    // No strength is flat, with either sign of zero.
    if !normals_are(2usize, 2usize, bumpy, 0.0f64, clamp, flat) { return 3u32 }
    if !normals_are(2usize, 2usize, bumpy, -0.0f64, clamp, flat) { return 4u32 }
    return 0u32
}

// A rise of 51 per texel at strength 5 is one texel per texel: 45 degrees.
func check_ramp() -> u32 {
    ramp := [0u8, 51u8, 102u8, 153u8]
    clamp := texture.Edge.Clamp
    // Rising to the right leans left, the same at both borders.
    left := [37u8, 128u8, 218u8, 37u8, 128u8, 218u8, 37u8, 128u8, 218u8, 37u8, 128u8, 218u8]
    if !normals_are(4usize, 1usize, ramp, 5.0f64, clamp, left) { return 11u32 }
    // Rising down the image leans up it, which is +Y.
    up := [128u8, 218u8, 218u8, 128u8, 218u8, 218u8, 128u8, 218u8, 218u8, 128u8, 218u8, 218u8]
    if !normals_are(1usize, 4usize, ramp, 5.0f64, clamp, up) { return 12u32 }
    // A negative strength turns hills into hollows.
    right := [218u8, 128u8, 218u8, 218u8, 128u8, 218u8, 218u8, 128u8, 218u8, 218u8, 128u8, 218u8]
    if !normals_are(4usize, 1usize, ramp, -5.0f64, clamp, right) { return 13u32 }
    // A slope with no end lies in the surface: z is 0, which is code 128.
    steep := [0u8, 128u8, 128u8, 0u8, 128u8, 128u8, 0u8, 128u8, 128u8, 0u8, 128u8, 128u8]
    if !normals_are(4usize, 1usize, ramp, enormous(), clamp, steep) { return 14u32 }
    return 0u32
}

func check_seam() -> u32 {
    // A ramp that wraps falls 153 back to 0 across the seam, over 2 texels:
    // 51 - 153 = -102, or 45 degrees the other way.
    ramp := [0u8, 51u8, 102u8, 153u8]
    tile := texture.Edge.Repeat
    row := [218u8, 128u8, 218u8, 37u8, 128u8, 218u8, 37u8, 128u8, 218u8, 218u8, 128u8, 218u8]
    if !normals_are(4usize, 1usize, ramp, 5.0f64, tile, row) { return 21u32 }
    column := [
        128u8, 37u8, 218u8, 128u8, 218u8, 218u8, 128u8, 218u8, 218u8, 128u8, 37u8, 218u8
    ]
    if !normals_are(1usize, 4usize, ramp, 5.0f64, tile, column) { return 22u32 }

    // Rolling a tile rolls its normals: no texel can tell where the seam is.
    var tiles: [160]u8 = zero()
    var rolled: [160]u8 = zero()
    var a: [160]u8 = zero()
    var b: [160]u8 = zero()
    fill_heights(8usize, 5usize, 0u32, tiles)
    for i in 0usize..160usize {
        rolled[roll(i)] = tiles[i]
    }
    match texture.height_to_normal(8usize, 5usize, tiles, 3.0f64, tile, a) {
        Ok(n) => expect(n == 160usize)
        Err(e) => return 23u32
    }
    match texture.height_to_normal(8usize, 5usize, rolled, 3.0f64, tile, b) {
        Ok(n) => expect(n == 160usize)
        Err(e) => return 24u32
    }
    for i in 0usize..160usize { if b[roll(i)] != a[i] { return 25u32 } }
    return 0u32
}

// roll moves a byte of an 8x5 image 3 texels right and 2 down.
func roll(i: usize) -> usize {
    x := (i / 4usize % 8usize + 3usize) % 8usize
    y := (i / 32usize + 2usize) % 5usize
    return (y * 8usize + x) * 4usize + i % 4usize
}

func check_degenerate() -> u32 {
    clamp := texture.Edge.Clamp
    tile := texture.Edge.Repeat
    // One texel has no neighbors.
    one := [255u8]
    flat := [128u8, 128u8, 255u8]
    if !normals_are(1usize, 1usize, one, 9.0f64, clamp, flat) { return 31u32 }
    if !normals_are(1usize, 1usize, one, 9.0f64, tile, flat) { return 32u32 }
    // Two texels: clamped they are one step apart, tiled each one's two
    // neighbors are the same texel.
    two := [0u8, 51u8]
    lean := [37u8, 128u8, 218u8, 37u8, 128u8, 218u8]
    level := [128u8, 128u8, 255u8, 128u8, 128u8, 255u8]
    if !normals_are(2usize, 1usize, two, 5.0f64, clamp, lean) { return 33u32 }
    if !normals_are(2usize, 1usize, two, 5.0f64, tile, level) { return 34u32 }
    return 0u32
}

// error_code runs a conversion that must fail and leave dst alone.
func error_code(w: usize, h: usize, src_len: usize, strength: f64, dst_len: usize) -> u32 {
    var src: [64]u8 = zero()
    var dst: [64]u8 = zero()
    for i in 0usize..64usize { dst[i] = 171u8 }
    if src_len > 64usize || dst_len > 64usize { return 99u32 }
    var code: u32 = 0u32
    match texture.height_to_normal(
        w, h, src[0usize:src_len], strength, texture.Edge.Repeat, dst[0usize:dst_len]
    ) {
        Ok(n) => code = 98u32
        Err(e) => match e {
            InvalidStrength => code = 5u32
            Texture(reason) => match reason {
                InvalidDimensions => code = 1u32
                Overflow => code = 2u32
                InvalidSrcLen => code = 3u32
                InvalidLevel => code = 4u32
                ShortBuffer(need) => code = 1000u32 + truncate[u32](need)
            }
        }
    }
    for i in 0usize..64usize { if dst[i] != 171u8 { return 97u32 } }
    return code
}

func check_invalid() -> u32 {
    huge := wrapping_sub(0usize, 1usize)
    zero_f := 0.0f64
    nan := zero_f / zero_f
    inf := 1.0f64 / zero_f
    // Each call also breaks every later rule, so this is the documented order.
    if error_code(0usize, huge, 1usize, nan, 0usize) != 1u32 { return 41u32 }
    if error_code(huge, 0usize, 1usize, nan, 0usize) != 1u32 { return 42u32 }
    if error_code(huge, 2usize, 1usize, nan, 0usize) != 2u32 { return 43u32 }
    if error_code(huge, 1usize, 1usize, nan, 0usize) != 2u32 { return 44u32 }
    if error_code(3usize, 2usize, 23usize, nan, 0usize) != 3u32 { return 45u32 }
    if error_code(3usize, 2usize, 32usize, nan, 0usize) != 3u32 { return 46u32 }
    if error_code(3usize, 2usize, 24usize, nan, 0usize) != 5u32 { return 47u32 }
    if error_code(3usize, 2usize, 24usize, inf, 0usize) != 5u32 { return 48u32 }
    if error_code(3usize, 2usize, 24usize, -inf, 64usize) != 5u32 { return 49u32 }
    if error_code(3usize, 2usize, 24usize, 1.0f64, 23usize) != 1024u32 { return 50u32 }
    return 0u32
}

// An even slope keeps its normal at every level, borders included.
func check_chain() -> u32 {
    var src: [140]u8 = zero()
    var chain: [172]u8 = zero()
    for i in 0usize..35usize {
        src[i * 4usize] = truncate[u8](i % 7usize * 20usize + i / 7usize * 10usize)
        src[i * 4usize + 3usize] = 200u8
    }
    for i in 0usize..172usize { chain[i] = 171u8 }
    match texture.height_to_normal(7usize, 5usize, src, 6.0f64, texture.Edge.Clamp, chain) {
        Ok(n) => { if n != 140usize { return 61u32 } }
        Err(e) => return 62u32
    }
    match texture.generate_chain_in_place(7usize, 5usize, texture.Mode.NormalMap, chain) {
        Ok(n) => { if n != 168usize { return 63u32 } }
        Err(e) => return 64u32
    }
    for i in 0usize..168usize { if chain[i] != chain[i % 4usize] { return 65u32 } }
    for i in 168usize..172usize { if chain[i] != 171u8 { return 66u32 } }
    if chain[0] >= 128u8 || chain[1] <= 128u8 { return 67u32 }
    return 0u32
}

// height_checks is 0, or the number of the first check that fails.
func height_checks() -> u32 {
    flat := check_flat()
    if flat != 0u32 { return flat }
    ramp := check_ramp()
    if ramp != 0u32 { return ramp }
    seam := check_seam()
    if seam != 0u32 { return seam }
    degenerate := check_degenerate()
    if degenerate != 0u32 { return degenerate }
    invalid := check_invalid()
    if invalid != 0u32 { return invalid }
    return check_chain()
}
`

// heightStrength is Num / Den, or its sign times infinity when Den is 0. Text
// is the Kern and JavaScript literal.
type heightStrength struct {
	Text     string
	num, den int64
}

var heightStrengths = []heightStrength{
	{"2.0", 2, 1}, {"-0.75", -3, 4}, {"7.0", 7, 1}, {"100.0", 100, 1}, {"0.0625", 1, 16},
	{"1" + strings.Repeat("0", 200) + ".0", 1, 0}, {"-10000000000000.0", -1, 0},
}

const heightKinds = 4

type heightCase struct {
	W, H, Kind int
	Strength   string
	Tile       bool
	Want       uint32
}

func heightImage(w, h, kind int) []byte {
	state := uint64(w)*7919 + uint64(h)*104729 + uint64(kind)*1299709
	out := make([]byte, w*h*4)
	for i := range out {
		state = (state*1103515245 + 12345) & 0x7fffffff
		b := byte(state >> 16)
		out[i] = b
		if i%4 != 0 {
			continue
		}
		switch kind {
		case 1:
			out[i] = b & 1 * 255
		case 2:
			out[i] = 100 + b%4
		case 3:
			out[i] = byte(i/4%w*7 + i/4/w*5)
		}
	}
	return out
}

// exactSlope is the slope at texel i times 510, going forward along an axis.
func exactSlope(at func(int) byte, i, n int, tile bool) int64 {
	if tile {
		return int64(at((i+1)%n)) - int64(at((i+n-1)%n))
	}
	lo, hi := max(i-1, 0), min(i+1, n-1)
	if lo == hi {
		return 0
	}
	return (int64(at(hi)) - int64(at(lo))) * 2 / int64(hi-lo)
}

func exactHeightNormals(w, h int, src []byte, s heightStrength, tile bool) []byte {
	dst := make([]byte, 0, len(src))
	for y := range h {
		for x := range w {
			dx := exactSlope(func(i int) byte { return src[(y*w+i)*4] }, x, w, tile)
			dy := exactSlope(func(i int) byte { return src[(i*w+x)*4] }, y, h, tile)
			// +Y is up the image, against the rows.
			nx, ny, nz := -s.num*dx, s.num*dy, 510*s.den
			if nx == 0 && ny == 0 {
				nz = 1
			}
			n := nx*nx + ny*ny + nz*nz
			dst = append(dst, exactNormalCode(nx, n), exactNormalCode(ny, n), exactNormalCode(nz, n), src[(y*w+x)*4+3])
		}
	}
	return dst
}

func heightCases() []heightCase {
	sizes := [][2]int{{16, 16}, {17, 13}, {1, 63}, {63, 1}}
	for h := 1; h <= 5; h++ {
		for w := 1; w <= 5; w++ {
			sizes = append(sizes, [2]int{w, h})
		}
	}
	var cases []heightCase
	for _, size := range sizes {
		for kind := range heightKinds {
			for _, s := range heightStrengths {
				for _, tile := range []bool{false, true} {
					w, h := size[0], size[1]
					level := exactHeightNormals(w, h, heightImage(w, h, kind), s, tile)
					hash := fnv.New32a()
					hash.Write(level)
					for w > 1 || h > 1 {
						w, h, level = exactNormalLevel(w, h, level, new(normalPaths))
						hash.Write(level)
					}
					hash.Write(bytes.Repeat([]byte{165}, 8))
					cases = append(cases, heightCase{size[0], size[1], kind, s.Text, tile, hash.Sum32()})
				}
			}
		}
	}
	return cases
}

func heightDriver(cases []heightCase) []byte {
	var src bytes.Buffer
	src.WriteString("module driver\n" + heightCorpus + "\nfunc main() {\n    print_u64(u64(height_checks()))\n    println()\n")
	for _, c := range cases {
		fmt.Fprintf(&src, "    print_u64(u64(height_digest(%dusize, %dusize, %du32, %sf64, %t)))\n    println()\n",
			c.W, c.H, c.Kind, c.Strength, c.Tile)
	}
	src.WriteString("}\n")
	return src.Bytes()
}

func checkHeightOutput(t *testing.T, cases []heightCase, out []byte) {
	t.Helper()
	got := bytes.Fields(out)
	if len(got) != len(cases)+1 {
		t.Fatalf("%d lines, want %d", len(got), len(cases)+1)
	}
	if string(got[0]) != "0" {
		t.Errorf("height_checks: check %s failed", got[0])
	}
	for i, c := range cases {
		if string(got[i+1]) != fmt.Sprint(c.Want) {
			t.Errorf("%dx%d kind %d strength %s tile %t: digest %s, want %d", c.W, c.H, c.Kind, c.Strength, c.Tile, got[i+1], c.Want)
		}
	}
}

// TestTextureHeightInterp runs the checks and the small sizes, which is enough
// for the interpreter: it shares the lowering with the native builds.
func TestTextureHeightInterp(t *testing.T) {
	var cases []heightCase
	for _, c := range heightCases() {
		if c.W <= 3 && c.H <= 3 {
			cases = append(cases, c)
		}
	}
	prog := resolve.Resolve([]*source.File{{Name: "driver.kern", Bytes: heightDriver(cases)}})
	if len(prog.Diags) > 0 {
		t.Fatalf("resolve: %s", render(prog.Diags))
	}
	if ds := check.Check(prog); len(ds) > 0 {
		t.Fatalf("check: %s", render(ds))
	}
	mod, ds := lower.Lower(prog)
	if len(ds) > 0 {
		t.Fatalf("lower: %s", render(ds))
	}
	if err := opt.Run(mod, opt.Options{}); err != nil {
		t.Fatal(err)
	}
	var out, errb bytes.Buffer
	if status := interp.New(mod, "driver.kern", &out, &errb).Run(); status != 0 {
		t.Fatalf("status %d: %s", status, errb.String())
	}
	checkHeightOutput(t, cases, out.Bytes())
}

// TestTextureHeightOracle compares native normal maps and their mip chains
// with the exact oracle, in builds from both compilers.
func TestTextureHeightOracle(t *testing.T) {
	if !native.Available() {
		t.Skip("native toolchain unavailable")
	}
	cases := heightCases()
	src := heightDriver(cases)
	run := func(t *testing.T, bin string) {
		t.Helper()
		out, err := exec.Command(bin).CombinedOutput()
		if err != nil {
			t.Fatalf("%v\n%s", err, out)
		}
		checkHeightOutput(t, cases, out)
	}
	for _, level := range []string{"debug", "release"} {
		t.Run("go/"+level, func(t *testing.T) {
			t.Parallel()
			bin := filepath.Join(t.TempDir(), "heights")
			files := []*source.File{{Name: "driver.kern", Bytes: src}}
			if ds, err := native.Build(files, bin, native.Options{Opt: level}); err != nil || len(ds) > 0 {
				t.Fatalf("native build: %v\n%s", err, render(ds))
			}
			run(t, bin)
		})
		t.Run("selfhost/"+level, func(t *testing.T) {
			t.Parallel()
			dir, write, _ := selfhostJSONProject(t)
			write("driver.kern", string(src))
			write("kern.mod", `{"entry":"driver.kern"}`)
			bin := filepath.Join(dir, "heights")
			sourceCommand(t, dir, nil, 0, "build", "--opt="+level, "-o", bin)
			run(t, bin)
		})
	}
}

// The corpus needs no host, so it must also check without one.
func TestTextureHeightFreestanding(t *testing.T) {
	_, write, run := selfhostJSONProject(t)
	write("lib.kern", "module lib\n"+heightCorpus)
	write("kern.mod", `{"entry":"lib.kern","env":"freestanding"}`)
	for _, level := range []string{"debug", "release"} {
		run(0, new(any), "check", "--env=freestanding", "--opt="+level)
	}
}

const wasmHeightLibrary = "module lib\n" + heightCorpus + `
extern "C" func checks() -> u32 {
    return height_checks()
}

extern "C" func digest(w: usize, h: usize, kind: u32, strength: f64, tile: u32) -> u32 {
    return height_digest(w, h, kind, strength, tile != 0u32)
}
`

const wasmHeightHost = `
import assert from "node:assert/strict";
import {readFileSync} from "node:fs";
import {openLibrary} from "../examples/wasm64/host.mjs";

const [path, arch] = process.argv.slice(1);
const word = arch === "wasm64" ? BigInt : Number;
const lib = openLibrary(
  new WebAssembly.Module(readFileSync(path)),
  {checks: [], digest: ["usize", "usize", "u32", "f64", "u32"]},
  arch,
  {checks: "u32", digest: "u32"},
);
assert.equal(lib.call("checks"), 0, "height_checks");
for (const {W, H, Kind, Strength, Tile, Want} of %s) {
  const got = lib.call("digest", word(W), word(H), Kind, Number(Strength), Tile ? 1 : 0);
  assert.equal(got >>> 0, Want, [W, H, Kind, Strength, Tile].join(" "));
}
`

// TestWasmTextureHeights holds wasm32 and wasm64, debug and release, to the
// checks and digests that the native builds are held to.
func TestWasmTextureHeights(t *testing.T) {
	cases, err := json.Marshal(heightCases())
	if err != nil {
		t.Fatal(err)
	}
	testWasmStdLibrary(t, wasmHeightLibrary, fmt.Sprintf(wasmHeightHost, cases))
}
