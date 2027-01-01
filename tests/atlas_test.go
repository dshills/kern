package tests

import (
	"bytes"
	"context"
	"fmt"
	"math"
	"math/rand"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/dshills/kern/compiler/backend/native"
	"github.com/dshills/kern/compiler/source"
)

// TestAtlasDocsExamples checks every fenced Kern example in docs/atlas.md.
func TestAtlasDocsExamples(t *testing.T) {
	doc, err := os.ReadFile("../docs/atlas.md")
	if err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(string(doc), "\n")
	examples := 0
	for i := 0; i < len(lines); i++ {
		fence := strings.TrimSpace(lines[i])
		if !strings.HasPrefix(fence, "```") {
			continue
		}
		start := i + 1
		ticks := fence[:len(fence)-len(strings.TrimLeft(fence, "`"))]
		for i++; i < len(lines); i++ {
			line := strings.TrimSpace(lines[i])
			if strings.HasPrefix(line, ticks) && strings.Trim(line, "`") == "" {
				break
			}
		}
		if i == len(lines) {
			t.Fatalf("docs/atlas.md:%d: unclosed code fence", start)
		}
		if strings.TrimSpace(fence[len(ticks):]) != "kern" {
			continue
		}
		examples++
		code := strings.Join(lines[start:i], "\n") + "\n"
		t.Run(fmt.Sprintf("line_%d", start+1), func(t *testing.T) {
			file := &source.File{Name: "atlas_doc_example.kern", Bytes: []byte(code)}
			if ds := checkFiles([]*source.File{file}); len(ds) != 0 {
				t.Fatalf("docs/atlas.md:%d:\n%s", start+1, render(ds))
			}
		})
	}
	if examples == 0 {
		t.Fatal("docs/atlas.md has no fenced Kern examples")
	}
}

// TestAtlasSelfhostFixtures compiles and executes the deterministic atlas
// fixtures through the self-hosted compiler in debug and release modes.
func TestAtlasSelfhostFixtures(t *testing.T) {
	if !native.Available() {
		t.Skip("clang not available")
	}
	bin := frontBinary(t)
	root, err := filepath.Abs("..")
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"atlas_pack", "atlas_uv_errors"} {
		want, err := os.ReadFile(filepath.Join("run", name+".out"))
		if err != nil {
			t.Fatal(err)
		}
		for _, opt := range []string{"debug", "release"} {
			t.Run(name+"/"+opt, func(t *testing.T) {
				t.Parallel()
				ctx, cancel := context.WithTimeout(t.Context(), 90*time.Second)
				defer cancel()
				exe := filepath.Join(t.TempDir(), name+"_"+opt)
				build := exec.CommandContext(ctx, bin, "build", "--human", "--opt="+opt, "-o", exe, filepath.Join(root, "tests", "run", name+".kern"))
				build.Env = append(os.Environ(), "KERN_ROOT="+root)
				if out, err := build.CombinedOutput(); err != nil {
					t.Fatalf("build: %v\n%s", err, out)
				}
				out, err := exec.CommandContext(ctx, exe).CombinedOutput()
				if err != nil {
					t.Fatalf("run: %v\n%s", err, out)
				}
				if !bytes.Equal(out, want) {
					t.Fatalf("got:\n%s\nwant:\n%s", out, want)
				}
			})
		}
	}
}

const atlasWasmLibrary = `module lib
import "std/atlas"

func near(a: f64, b: f64) -> bool {
    d := a - b
    return d <= 0.000000000001f64 && -d <= 0.000000000001f64
}

// atlas_check runs packing, gutter, multi-page, rotation, incremental Packer,
// pixel-center UV, and checked-overflow tests inside Wasm (wasm32 and wasm64).
// Returns 0 on full pass, or a nonzero diagnostic code on failure.
extern "C" func atlas_check(atlas_w: u32, atlas_h: u32, gutter: u32) -> u32 {
    sprites := [
        atlas.size(30u32, 14u32),
        atlas.size(16u32, 24u32),
        atlas.size(14u32, 14u32),
        atlas.size(16u32, 24u32),
        atlas.size(10u32, 8u32),
        atlas.size(20u32, 10u32)
    ]
    cfg := atlas.config(atlas_w, atlas_h, gutter)
    cfg.allow_rotation = true
    cfg.origin = atlas.Origin.BottomLeft

    var p1: [6]atlas.Placement = zero()
    var p2: [6]atlas.Placement = zero()
    var slots: [6]atlas.Slot = zero()
    var free: [7]atlas.Rect = zero()

    var pages1: u32 = 0u32
    match atlas.pack_pages(cfg, 8u32, sprites, p1, slots, free) {
        Ok(rep) => {
            if rep.placed != 6usize || rep.pages == 0u32 { return 1u32 }
            pages1 = rep.pages
        }
        Err(e) => return 2u32
    }

    // Re-pack with dirty scratch; results must match bit-for-bit.
    for i in 0usize..6usize {
        slots[i] = atlas.Slot { index: 99u32, width: 99u32, height: 99u32, x: 99u32, y: 99u32, page: 99u32, placed: true, rotated: true }
    }
    for i in 0usize..7usize { free[i] = atlas.rect(77u32, 77u32, 77u32, 77u32) }
    match atlas.pack_pages(cfg, 8u32, sprites, p2, slots, free) {
        Ok(rep) => {
            if rep.pages != pages1 { return 3u32 }
            for i in 0usize..6usize { if p1[i] != p2[i] { return 4u32 } }
        }
        Err(e) => return 5u32
    }

    // Verify bounds, non-overlap of padded footprints, and pixel-center UVs.
    bounds := atlas.rect(0u32, 0u32, atlas_w, atlas_h)
    for i in 0usize..6usize {
        if p1[i].index != u32(i) { return 6u32 }
        if !bounds.contains(p1[i].padded) { return 7u32 }
        match atlas.uv_pixel_center(p1[i].rect, atlas_w, atlas_h, cfg.origin) {
            Ok(uv) => {
                if uv != p1[i].uv { return 8u32 }
                if !(0.0f64 < uv.u0 && uv.u0 <= uv.u1 && uv.u1 < 1.0f64) { return 9u32 }
                if !(0.0f64 < uv.v0 && uv.v0 <= uv.v1 && uv.v1 < 1.0f64) { return 10u32 }
            }
            Err(e) => return 11u32
        }
        for j in 0usize..i {
            if p1[j].page == p1[i].page && p1[j].padded.overlaps(p1[i].padded) { return 12u32 }
        }
    }

    // Checked arithmetic overflow checks (2*gutter overflow and u32::MAX + 2).
    match atlas.padded_size(atlas.size(10u32, 10u32), 2147483648u32) {
        Ok(s) => return 13u32
        Err(e) => {
            match e {
                Overflow => {}
                _ => return 14u32
            }
        }
    }
    match atlas.padded_size(atlas.size(4294967295u32, 1u32), 1u32) {
        Ok(s) => return 15u32
        Err(e) => {
            match e {
                Overflow => {}
                _ => return 16u32
            }
        }
    }

    // Incremental Packer parity with Order.Input on a 128x128 page.
    icfg := atlas.config(128u32, 128u32, gutter)
    icfg.order = atlas.Order.Input
    var pb: [6]atlas.Placement = zero()
    match atlas.pack(icfg, sprites, pb, slots, free) {
        Ok(rep) => { if rep.pages != 1u32 { return 17u32 } }
        Err(e) => return 18u32
    }
    match atlas.Packer.init(icfg, free) {
        Ok(pk) => {
            var p: atlas.Packer = pk
            for i in 0usize..6usize {
                match p.insert(sprites[i], free) {
                    Ok(pl) => { if pl != pb[i] { return 19u32 } }
                    Err(e) => return 20u32
                }
            }
            if !near(p.occupancy(), f64(p.used_area) / 16384.0f64) { return 21u32 }
        }
        Err(e) => return 22u32
    }
    return 0u32
}

// atlas_uv_u0 exposes a pixel-center u0 value directly across the Wasm ABI.
extern "C" func atlas_uv_u0(x: u32, w: u32, atlas_w: u32) -> f64 {
    match atlas.uv_pixel_center(atlas.rect(x, 0u32, w, 1u32), atlas_w, 1u32, atlas.Origin.TopLeft) {
        Ok(uv) => return uv.u0
        Err(e) => return -1.0f64
    }
}
`

const atlasWasmHost = `
import assert from "node:assert/strict";
import {readFileSync} from "node:fs";
import {openLibrary} from "../examples/wasm64/host.mjs";

const [path, arch] = process.argv.slice(1);
const lib = openLibrary(
  new WebAssembly.Module(readFileSync(path)),
  {atlas_check: ["u32", "u32", "u32"], atlas_uv_u0: ["u32", "u32", "u32"]},
  arch,
  {atlas_check: "u32", atlas_uv_u0: "f64"},
);
for (const [w, h, g] of [[64, 64, 0], [64, 64, 1], [64, 64, 2], [40, 40, 2], [128, 32, 1]]) {
  assert.equal(lib.call("atlas_check", w, h, g), 0, "atlas_check failed for " + [w, h, g]);
}
assert.equal(lib.call("atlas_uv_u0", 0, 1, 1), 0.5);
assert.equal(lib.call("atlas_uv_u0", 3, 4, 16), 3.5 / 16);
assert.equal(lib.call("atlas_uv_u0", 16, 1, 16), -1.0);
`

func TestAtlasWasm(t *testing.T) { testWasmStdLibrary(t, atlasWasmLibrary, atlasWasmHost) }

// TestAtlasFreestandingCheck fails if std/atlas gains any hosted dependency.
func TestAtlasFreestandingCheck(t *testing.T) {
	file := &source.File{Name: "lib.kern", Bytes: []byte(atlasWasmLibrary)}
	if ds := checkFilesIn([]*source.File{file}, "freestanding"); len(ds) != 0 {
		t.Fatalf("go freestanding check:\n%s", render(ds))
	}
	if !native.Available() {
		return
	}
	_, write, run := selfhostJSONProject(t)
	write("lib.kern", atlasWasmLibrary)
	write("kern.mod", `{"entry":"lib.kern","env":"freestanding"}`)
	for _, level := range []string{"debug", "release"} {
		run(0, new(any), "check", "--env=freestanding", "--opt="+level)
	}
}

// atlasOracleDriver reads randomized packing test cases from stdin, runs each
// case twice (with different dirty scratch buffers to test determinism), also
// checks Order.Input incremental Packer parity when single-page, and writes
// exact placement coordinates, UVs, and corner UVs to stdout for independent
// Go verification.
const atlasOracleDriver = `module driver
import "std/atlas"
import "std/io"
import "std/str"

func next_u32(buf: view[]u8, pos: edit[usize]) -> u32 {
    while pos < len(buf) && buf[pos] <= 32u8 { pos = pos + 1usize }
    start := pos
    while pos < len(buf) && buf[pos] > 32u8 { pos = pos + 1usize }
    match str.parse_u64(buf[start:pos]) {
        Some(v) => return u32(v)
        None => trap()
    }
}

func put_u64(s: edit[str.String], x: u64) { s.push_u64(x); s.push_str(" ") }

func put_f64(s: edit[str.String], x: f64) { s.push_f64(x); s.push_str(" ") }

func err_code(e: atlas.Error) -> u64 {
    match e {
        InvalidAtlas => return 1u64
        InvalidGutter => return 2u64
        InvalidSprite => return 3u64
        InvalidRect => return 4u64
        OutOfBounds => return 5u64
        Overflow => return 6u64
        TooLarge => return 7u64
        NoSpace => return 8u64
        LengthMismatch => return 9u64
        Capacity => return 10u64
        CorruptState => return 11u64
    }
}

func run_case(buf: view[]u8, pos: edit[usize], dst: edit[str.String]) {
    width := next_u32(buf, pos)
    height := next_u32(buf, pos)
    gutter := next_u32(buf, pos)
    allow_rot := next_u32(buf, pos) != 0u32
    order_id := next_u32(buf, pos)
    origin_id := next_u32(buf, pos)
    max_pages := next_u32(buf, pos)
    n := usize(next_u32(buf, pos))

    var sprites: [256]atlas.Size = zero()
    var p1: [256]atlas.Placement = zero()
    var p2: [256]atlas.Placement = zero()
    var slots: [256]atlas.Slot = zero()
    var free: [257]atlas.Rect = zero()

    for i in 0usize..n {
        sw := next_u32(buf, pos)
        sh := next_u32(buf, pos)
        sprites[i] = atlas.size(sw, sh)
    }

    cfg := atlas.config(width, height, gutter)
    cfg.allow_rotation = allow_rot
    if order_id == 1u32 {
        cfg.order = atlas.Order.Area
    } else if order_id == 2u32 {
        cfg.order = atlas.Order.Input
    }
    if origin_id == 1u32 {
        cfg.origin = atlas.Origin.BottomLeft
    }

    // Seed placements with a sentinel so we can verify untouched-on-error.
    sentinel := atlas.Placement {
        index: 424242u32,
        page: 77u32,
        rect: atlas.rect(1u32, 2u32, 3u32, 4u32),
        padded: atlas.rect(0u32, 0u32, 5u32, 6u32),
        uv: atlas.Uv { u0: 0.1f64, v0: 0.2f64, u1: 0.3f64, v1: 0.4f64 },
        rotated: true,
    }
    for i in 0usize..n {
        p1[i] = sentinel
        p2[i] = sentinel
    }

    // Run 1 with clean scratch.
    r1 := atlas.pack_pages(cfg, max_pages, sprites[0usize:n], p1[0usize:n], slots[0usize:n], free[0usize:n + 1usize])

    // Pollute scratch differently and run 2 to verify bit-for-bit determinism.
    for i in 0usize..n {
        slots[i] = atlas.Slot { index: u32(n - i), width: 999u32, height: 888u32, x: 777u32, y: 666u32, page: 55u32, placed: true, rotated: true }
    }
    for i in 0usize..n + 1usize {
        free[i] = atlas.rect(u32(i) * 3u32, u32(i) * 5u32, 123u32, 456u32)
    }
    r2 := atlas.pack_pages(cfg, max_pages, sprites[0usize:n], p2[0usize:n], slots[0usize:n], free[0usize:n + 1usize])

    match r1 {
        Err(e1) => {
            var det_ok: u64 = 1u64
            match r2 {
                Ok(rep2) => det_ok = 0u64
                Err(e2) => { if e1 != e2 { det_ok = 0u64 } }
            }
            for i in 0usize..n {
                if p1[i] != sentinel || p2[i] != sentinel { det_ok = 0u64 }
            }
            dst.push_str("ERR ")
            put_u64(dst, err_code(e1))
            put_u64(dst, det_ok)
            return
        }
        Ok(rep1) => {
            var det_ok: u64 = 1u64
            match r2 {
                Err(e2) => det_ok = 0u64
                Ok(rep2) => {
                    if rep1 != rep2 { det_ok = 0u64 }
                    for i in 0usize..n { if p1[i] != p2[i] { det_ok = 0u64 } }
                }
            }

            // When single-page Order.Input succeeds, also verify incremental Packer parity.
            var inc_ok: u64 = 1u64
            if order_id == 2u32 && rep1.pages <= 1u32 && n > 0usize {
                match atlas.Packer.init(cfg, free[0usize:n + 1usize]) {
                    Err(e) => inc_ok = 0u64
                    Ok(pk) => {
                        var p: atlas.Packer = pk
                        for i in 0usize..n {
                            match p.insert(sprites[i], free[0usize:n + 1usize]) {
                                Ok(pl) => { if pl != p1[i] { inc_ok = 0u64 } }
                                Err(e) => inc_ok = 0u64
                            }
                        }
                        if p.used_area != rep1.used_area || p.padded_area != rep1.padded_area || u64(p.placed) != u64(rep1.placed) {
                            inc_ok = 0u64
                        }
                    }
                }
            }

            dst.push_str("OK ")
            put_u64(dst, det_ok)
            put_u64(dst, inc_ok)
            put_u64(dst, u64(rep1.placed))
            put_u64(dst, u64(rep1.pages))
            put_u64(dst, rep1.used_area)
            put_u64(dst, rep1.padded_area)
            put_u64(dst, rep1.atlas_area)
            put_f64(dst, rep1.occupancy)
            put_f64(dst, rep1.padded_occupancy)
            for i in 0usize..n {
                pl := p1[i]
                put_u64(dst, u64(pl.index))
                put_u64(dst, u64(pl.page))
                put_u64(dst, u64(pl.rect.x))
                put_u64(dst, u64(pl.rect.y))
                put_u64(dst, u64(pl.rect.width))
                put_u64(dst, u64(pl.rect.height))
                put_u64(dst, u64(pl.padded.x))
                put_u64(dst, u64(pl.padded.y))
                put_u64(dst, u64(pl.padded.width))
                put_u64(dst, u64(pl.padded.height))
                if pl.rotated { put_u64(dst, 1u64) } else { put_u64(dst, 0u64) }
                put_f64(dst, pl.uv.u0)
                put_f64(dst, pl.uv.v0)
                put_f64(dst, pl.uv.u1)
                put_f64(dst, pl.uv.v1)
                c := pl.corners(cfg.origin)
                put_f64(dst, c.top_left.u)
                put_f64(dst, c.top_left.v)
                put_f64(dst, c.top_right.u)
                put_f64(dst, c.top_right.v)
                put_f64(dst, c.bottom_right.u)
                put_f64(dst, c.bottom_right.v)
                put_f64(dst, c.bottom_left.u)
                put_f64(dst, c.bottom_left.v)
            }
        }
    }
}

func main() -> i32 {
    var input: Vec[u8] = Vec[u8].new()
    match io.read_stdin() {
        Ok(b) => input = b
        Err(e) => return 2i32
    }
    var pos: usize = 0usize
    cases := usize(next_u32(input.as_view(), pos))
    for c in 0usize..cases {
        line := str.String.new()
        run_case(input.as_view(), pos, line)
        print_str(line.as_view())
        println()
    }
    return 0i32
}
`

type atlasSprite struct {
	w, h uint32
}

type atlasCase struct {
	name     string
	width    uint32
	height   uint32
	gutter   uint32
	allowRot bool
	order    uint32 // 0=LargestSide, 1=Area, 2=Input
	origin   uint32 // 0=TopLeft, 1=BottomLeft
	maxPages uint32
	sprites  []atlasSprite
}

type atlasRect struct {
	x, y, w, h uint32
}

func (a atlasRect) overlaps(b atlasRect) bool {
	if a.w == 0 || a.h == 0 || b.w == 0 || b.h == 0 {
		return false
	}
	ax0, ay0 := uint64(a.x), uint64(a.y)
	ax1, ay1 := ax0+uint64(a.w), ay0+uint64(a.h)
	bx0, by0 := uint64(b.x), uint64(b.y)
	bx1, by1 := bx0+uint64(b.w), by0+uint64(b.h)
	return ax0 < bx1 && bx0 < ax1 && ay0 < by1 && by0 < ay1
}

// independentUV computes pixel-center UVs directly from the mathematical
// definition in float64 for independent oracle verification.
func independentUV(r atlasRect, atlasW, atlasH uint32, origin uint32) (u0, v0, u1, v1 float64) {
	u0 = (float64(r.x) + 0.5) / float64(atlasW)
	u1 = (float64(r.x+r.w-1) + 0.5) / float64(atlasW)
	if origin == 0 {
		v0 = (float64(r.y) + 0.5) / float64(atlasH)
		v1 = (float64(r.y+r.h-1) + 0.5) / float64(atlasH)
	} else {
		v0 = (float64(atlasH-(r.y+r.h)) + 0.5) / float64(atlasH)
		v1 = (float64(atlasH-1-r.y) + 0.5) / float64(atlasH)
	}
	return u0, v0, u1, v1
}

func independentCorners(r atlasRect, atlasW, atlasH uint32, origin uint32, rotated bool) [8]float64 {
	// Map each sprite-local corner texel (sx, sy) to its atlas pixel (ax, ay)
	// and compute its texel center directly.
	var sw, sh uint32
	if rotated {
		sw, sh = r.h, r.w
	} else {
		sw, sh = r.w, r.h
	}
	spriteCorners := [4][2]uint32{
		{0, 0},           // top-left
		{sw - 1, 0},      // top-right
		{sw - 1, sh - 1}, // bottom-right
		{0, sh - 1},      // bottom-left
	}
	var out [8]float64
	for k, sc := range spriteCorners {
		sx, sy := sc[0], sc[1]
		var ax, ay uint32
		if !rotated {
			ax = r.x + sx
			ay = r.y + sy
		} else {
			// 90 degrees clockwise: (sx, sy) -> (sh - 1 - sy, sx)
			ax = r.x + (sh - 1 - sy)
			ay = r.y + sx
		}
		u := (float64(ax) + 0.5) / float64(atlasW)
		var v float64
		if origin == 0 {
			v = (float64(ay) + 0.5) / float64(atlasH)
		} else {
			v = (float64(atlasH-1-ay) + 0.5) / float64(atlasH)
		}
		out[2*k] = u
		out[2*k+1] = v
	}
	return out
}

func buildAtlasOracleCases() []atlasCase {
	rng := rand.New(rand.NewSource(20261231))
	var cases []atlasCase

	// Hand-crafted edge cases.
	cases = append(cases,
		atlasCase{
			name: "1x1_exact_no_gutter", width: 1, height: 1, gutter: 0, maxPages: 1,
			sprites: []atlasSprite{{1, 1}},
		},
		atlasCase{
			name: "3x3_gutter1_exact_1x1", width: 3, height: 3, gutter: 1, maxPages: 1,
			sprites: []atlasSprite{{1, 1}},
		},
		atlasCase{
			name: "skinny_strips_rot_bl", width: 32, height: 32, gutter: 1, allowRot: true, order: 0, origin: 1, maxPages: 4,
			sprites: []atlasSprite{{30, 1}, {1, 30}, {30, 1}, {1, 30}, {28, 2}, {2, 28}, {1, 1}, {1, 1}},
		},
		atlasCase{
			name: "forced_no_space_page1", width: 32, height: 32, gutter: 1, allowRot: false, order: 0, origin: 0, maxPages: 1,
			sprites: []atlasSprite{{20, 20}, {20, 20}},
		},
		atlasCase{
			name: "empty_sprites", width: 64, height: 64, gutter: 4, allowRot: true, order: 1, origin: 1, maxPages: 1,
			sprites: nil,
		},
		atlasCase{
			name: "large_4096x2048_mixed", width: 4096, height: 2048, gutter: 4, allowRot: true, order: 0, origin: 1, maxPages: 2,
			sprites: []atlasSprite{{1000, 500}, {2000, 1000}, {512, 512}, {1, 1}, {4088, 100}, {100, 2040}},
		},
	)

	// 250 randomized cases covering varied aspect ratios, gutters, orders,
	// origins, rotation, single-page, multi-page, duplicates, and NoSpace.
	dims := [][2]uint32{
		{16, 16}, {32, 32}, {37, 53}, {64, 32}, {48, 96},
		{128, 128}, {256, 128}, {100, 100}, {73, 41}, {192, 160},
	}
	for i := range 250 {
		d := dims[rng.Intn(len(dims))]
		w, h := d[0], d[1]
		maxG := min(w, h) / 6
		if maxG > 6 {
			maxG = 6
		}
		gutter := uint32(0)
		if maxG > 0 {
			gutter = uint32(rng.Intn(int(maxG) + 1))
		}
		allowRot := rng.Intn(2) == 1
		order := uint32(rng.Intn(3))
		origin := uint32(rng.Intn(2))

		usableW := w - 2*gutter
		usableH := h - 2*gutter
		maxSpriteW := usableW
		maxSpriteH := usableH
		if allowRot {
			side := max(usableW, usableH)
			maxSpriteW, maxSpriteH = side, side
		}

		n := 1 + rng.Intn(60)
		mode := i % 5
		sprites := make([]atlasSprite, 0, n)
		for range n {
			var sw, sh uint32
			switch mode {
			case 0: // uniform tiles + occasional 1x1
				if rng.Intn(8) == 0 {
					sw, sh = 1, 1
				} else {
					sw = max(1, min(usableW, uint32(4+rng.Intn(4)*4)))
					sh = max(1, min(usableH, uint32(4+rng.Intn(4)*4)))
				}
			case 1: // skinny strips and small sprites
				if rng.Intn(2) == 0 {
					sw = uint32(1 + rng.Intn(int(max(1, usableW))))
					sh = uint32(1 + rng.Intn(int(min(4, usableH))))
				} else {
					sw = uint32(1 + rng.Intn(int(min(4, usableW))))
					sh = uint32(1 + rng.Intn(int(max(1, usableH))))
				}
			case 2: // duplicates to stress deterministic tie-breaking
				base := []atlasSprite{{1, 1}, {3, 7}, {7, 3}, {8, 8}, {5, 11}, {11, 5}}
				pick := base[rng.Intn(len(base))]
				sw = min(pick.w, usableW)
				sh = min(pick.h, usableH)
			case 3: // mixed power-of-two and prime sizes
				sw = uint32(1 + rng.Intn(int(max(1, usableW/2+1))))
				sh = uint32(1 + rng.Intn(int(max(1, usableH/2+1))))
			default: // full-range sprites (some needing rotation when allowed)
				sw = uint32(1 + rng.Intn(int(max(1, maxSpriteW))))
				sh = uint32(1 + rng.Intn(int(max(1, maxSpriteH))))
				// Ensure the sprite fits the page (upright or rotated).
				fitsUpright := sw <= usableW && sh <= usableH
				fitsRot := allowRot && sh <= usableW && sw <= usableH
				if !fitsUpright && !fitsRot {
					sw = min(sw, usableW)
					sh = min(sh, usableH)
				}
			}
			sprites = append(sprites, atlasSprite{w: sw, h: sh})
		}

		maxPages := uint32(n)
		if i%9 == 0 {
			// Deliberately cap pages at 1 so some random cases hit NoSpace.
			maxPages = 1
		}
		cases = append(cases, atlasCase{
			name:     fmt.Sprintf("rand_%03d", i),
			width:    w,
			height:   h,
			gutter:   gutter,
			allowRot: allowRot,
			order:    order,
			origin:   origin,
			maxPages: maxPages,
			sprites:  sprites,
		})
	}
	return cases
}

// TestAtlasRandomizedOracle runs hundreds of randomized and edge-case atlas
// packing scenarios through the native Kern compiler and checks every
// placement, gutter footprint, bitmap texel occupancy, pixel-center UV,
// corner UV, determinism, and incremental parity against an independent Go
// verifier.
func TestAtlasRandomizedOracle(t *testing.T) {
	if !native.Available() {
		t.Skip("clang not available")
	}
	cases := buildAtlasOracleCases()
	var input strings.Builder
	fmt.Fprintln(&input, len(cases))
	for _, tc := range cases {
		rot := 0
		if tc.allowRot {
			rot = 1
		}
		fmt.Fprintf(&input, "%d %d %d %d %d %d %d %d\n",
			tc.width, tc.height, tc.gutter, rot, tc.order, tc.origin, tc.maxPages, len(tc.sprites))
		for _, s := range tc.sprites {
			fmt.Fprintf(&input, "%d %d\n", s.w, s.h)
		}
	}

	bin := filepath.Join(t.TempDir(), "atlas-oracle")
	ds, err := native.Build([]*source.File{{Name: "driver.kern", Bytes: []byte(atlasOracleDriver)}}, bin, native.Options{Opt: "release"})
	if err != nil || len(ds) != 0 {
		t.Fatalf("build: %v\n%s", err, render(ds))
	}
	cmd := exec.CommandContext(t.Context(), bin)
	cmd.Stdin = strings.NewReader(input.String())
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if err != nil {
		t.Fatalf("driver: %v\n%s", err, stderr.String())
	}
	lines := strings.Split(strings.TrimSpace(string(out)), "\n")
	if len(lines) != len(cases) {
		t.Fatalf("got %d output lines for %d cases", len(lines), len(cases))
	}

	var stats struct {
		okCases     int
		noSpace     int
		multiPage   int
		rotated     int
		oneTexel    int
		withGutter  int
		bottomLeft  int
		inputParity int
		bitmapPages int
	}

	for ci, tc := range cases {
		fields := strings.Fields(lines[ci])
		if len(fields) == 0 {
			t.Fatalf("case %d (%s): empty output line", ci, tc.name)
		}
		idx := 0
		nextU64 := func() uint64 {
			t.Helper()
			if idx >= len(fields) {
				t.Fatalf("case %d (%s): truncated output", ci, tc.name)
			}
			v, err := strconv.ParseUint(fields[idx], 10, 64)
			if err != nil {
				t.Fatalf("case %d (%s): bad uint %q: %v", ci, tc.name, fields[idx], err)
			}
			idx++
			return v
		}
		nextF64 := func() float64 {
			t.Helper()
			if idx >= len(fields) {
				t.Fatalf("case %d (%s): truncated output", ci, tc.name)
			}
			v := parseOracleFloat(t, fields[idx], tc.name)
			idx++
			return v
		}

		kind := fields[0]
		idx = 1
		if kind == "ERR" {
			code := nextU64()
			detOK := nextU64()
			if detOK != 1 {
				t.Fatalf("case %d (%s): error determinism or atomicity failed (code=%d)", ci, tc.name, code)
			}
			// In our generated cases, only NoSpace (code 8) should occur when maxPages == 1.
			if code != 8 || tc.maxPages != 1 {
				t.Fatalf("case %d (%s): unexpected error code %d (maxPages=%d)", ci, tc.name, code, tc.maxPages)
			}
			stats.noSpace++
			if idx != len(fields) {
				t.Fatalf("case %d (%s): trailing fields on ERR", ci, tc.name)
			}
			continue
		}
		if kind != "OK" {
			t.Fatalf("case %d (%s): unexpected status %q", ci, tc.name, kind)
		}

		stats.okCases++
		if tc.gutter > 0 {
			stats.withGutter++
		}
		if tc.origin == 1 {
			stats.bottomLeft++
		}

		detOK := nextU64()
		incOK := nextU64()
		if detOK != 1 {
			t.Fatalf("case %d (%s): non-deterministic result across dirty scratch runs", ci, tc.name)
		}
		if incOK != 1 {
			t.Fatalf("case %d (%s): Order.Input batch result differed from incremental Packer", ci, tc.name)
		}

		placed := nextU64()
		pages := nextU64()
		usedArea := nextU64()
		paddedArea := nextU64()
		atlasArea := nextU64()
		occ := nextF64()
		paddedOcc := nextF64()

		if placed != uint64(len(tc.sprites)) {
			t.Fatalf("case %d (%s): placed=%d want %d", ci, tc.name, placed, len(tc.sprites))
		}
		if len(tc.sprites) == 0 {
			if pages != 0 || usedArea != 0 || paddedArea != 0 || atlasArea != 0 || occ != 0 || paddedOcc != 0 {
				t.Fatalf("case %d (%s): non-zero empty report", ci, tc.name)
			}
			continue
		}
		if pages == 0 || pages > uint64(tc.maxPages) {
			t.Fatalf("case %d (%s): pages=%d out of [1,%d]", ci, tc.name, pages, tc.maxPages)
		}
		if pages > 1 {
			stats.multiPage++
		}
		if tc.order == 2 && pages == 1 {
			stats.inputParity++
		}

		var wantUsed, wantPadded uint64
		for _, s := range tc.sprites {
			wantUsed += uint64(s.w) * uint64(s.h)
			wantPadded += uint64(s.w+2*tc.gutter) * uint64(s.h+2*tc.gutter)
		}
		wantAtlas := pages * uint64(tc.width) * uint64(tc.height)
		if usedArea != wantUsed || paddedArea != wantPadded || atlasArea != wantAtlas {
			t.Fatalf("case %d (%s): areas got (%d,%d,%d) want (%d,%d,%d)",
				ci, tc.name, usedArea, paddedArea, atlasArea, wantUsed, wantPadded, wantAtlas)
		}
		if math.Abs(occ-float64(wantUsed)/float64(wantAtlas)) > 1e-12 {
			t.Fatalf("case %d (%s): occupancy %v != %v", ci, tc.name, occ, float64(wantUsed)/float64(wantAtlas))
		}
		if math.Abs(paddedOcc-float64(wantPadded)/float64(wantAtlas)) > 1e-12 {
			t.Fatalf("case %d (%s): padded_occupancy %v != %v", ci, tc.name, paddedOcc, float64(wantPadded)/float64(wantAtlas))
		}

		type placedItem struct {
			page   uint32
			rect   atlasRect
			padded atlasRect
		}
		byPage := make(map[uint32][]placedItem)
		for i, sp := range tc.sprites {
			pIdx := nextU64()
			pPage := uint32(nextU64())
			rx, ry, rw, rh := uint32(nextU64()), uint32(nextU64()), uint32(nextU64()), uint32(nextU64())
			px, py, pw, ph := uint32(nextU64()), uint32(nextU64()), uint32(nextU64()), uint32(nextU64())
			rot := nextU64() == 1
			u0, v0, u1, v1 := nextF64(), nextF64(), nextF64(), nextF64()
			var gotCorners [8]float64
			for k := range 8 {
				gotCorners[k] = nextF64()
			}

			if pIdx != uint64(i) {
				t.Fatalf("case %d (%s) sprite %d: index=%d want %d", ci, tc.name, i, pIdx, i)
			}
			if uint64(pPage) >= pages {
				t.Fatalf("case %d (%s) sprite %d: page=%d >= %d", ci, tc.name, i, pPage, pages)
			}
			if rot {
				if !tc.allowRot {
					t.Fatalf("case %d (%s) sprite %d: rotated when allow_rotation=false", ci, tc.name, i)
				}
				if sp.w == sp.h {
					t.Fatalf("case %d (%s) sprite %d: square sprite unexpectedly rotated", ci, tc.name, i)
				}
				if rw != sp.h || rh != sp.w {
					t.Fatalf("case %d (%s) sprite %d: rotated dims (%d,%d) want (%d,%d)", ci, tc.name, i, rw, rh, sp.h, sp.w)
				}
				stats.rotated++
			} else {
				if rw != sp.w || rh != sp.h {
					t.Fatalf("case %d (%s) sprite %d: upright dims (%d,%d) want (%d,%d)", ci, tc.name, i, rw, rh, sp.w, sp.h)
				}
			}
			if rw == 1 || rh == 1 {
				stats.oneTexel++
			}

			// Verify exact padded relationship and atlas bounds.
			if uint64(px)+uint64(tc.gutter) != uint64(rx) ||
				uint64(py)+uint64(tc.gutter) != uint64(ry) ||
				uint64(pw) != uint64(rw)+2*uint64(tc.gutter) ||
				uint64(ph) != uint64(rh)+2*uint64(tc.gutter) {
				t.Fatalf("case %d (%s) sprite %d: padded (%d,%d,%d,%d) inconsistent with rect (%d,%d,%d,%d) gutter %d",
					ci, tc.name, i, px, py, pw, ph, rx, ry, rw, rh, tc.gutter)
			}
			if uint64(px)+uint64(pw) > uint64(tc.width) || uint64(py)+uint64(ph) > uint64(tc.height) {
				t.Fatalf("case %d (%s) sprite %d: padded (%d,%d,%d,%d) out of atlas (%d,%d)",
					ci, tc.name, i, px, py, pw, ph, tc.width, tc.height)
			}

			// Independent pixel-center UV and corner UV verification.
			r := atlasRect{rx, ry, rw, rh}
			wu0, wv0, wu1, wv1 := independentUV(r, tc.width, tc.height, tc.origin)
			if !(0.0 < u0 && u0 <= u1 && u1 < 1.0 && 0.0 < v0 && v0 <= v1 && v1 < 1.0) {
				t.Fatalf("case %d (%s) sprite %d: UV out of (0,1): (%v,%v)-(%v,%v)", ci, tc.name, i, u0, v0, u1, v1)
			}
			if (rw == 1) != (u0 == u1) || (rh == 1) != (v0 == v1) {
				t.Fatalf("case %d (%s) sprite %d: 1-texel UV equality mismatch", ci, tc.name, i)
			}
			if math.Abs(u0-wu0) > 1e-14 || math.Abs(v0-wv0) > 1e-14 || math.Abs(u1-wu1) > 1e-14 || math.Abs(v1-wv1) > 1e-14 {
				t.Fatalf("case %d (%s) sprite %d: UV got (%v,%v,%v,%v) want (%v,%v,%v,%v)",
					ci, tc.name, i, u0, v0, u1, v1, wu0, wv0, wu1, wv1)
			}
			wantCorners := independentCorners(r, tc.width, tc.height, tc.origin, rot)
			for k := range 8 {
				if math.Abs(gotCorners[k]-wantCorners[k]) > 1e-14 {
					t.Fatalf("case %d (%s) sprite %d: corner[%d] got %v want %v",
						ci, tc.name, i, k, gotCorners[k], wantCorners[k])
				}
			}

			byPage[pPage] = append(byPage[pPage], placedItem{
				page:   pPage,
				rect:   r,
				padded: atlasRect{px, py, pw, ph},
			})
		}
		if idx != len(fields) {
			t.Fatalf("case %d (%s): %d trailing fields", ci, tc.name, len(fields)-idx)
		}

		// Every page 0..pages-1 must be non-empty, pairwise disjoint in padded
		// footprints, and pass an independent texel-grid bitmap check when small.
		for p := uint32(0); uint64(p) < pages; p++ {
			items := byPage[p]
			if len(items) == 0 {
				t.Fatalf("case %d (%s): page %d is empty", ci, tc.name, p)
			}
			for a := range items {
				for b := a + 1; b < len(items); b++ {
					if items[a].padded.overlaps(items[b].padded) {
						t.Fatalf("case %d (%s) page %d: padded overlap between %+v and %+v",
							ci, tc.name, p, items[a].padded, items[b].padded)
					}
					if items[a].rect.overlaps(items[b].rect) {
						t.Fatalf("case %d (%s) page %d: content overlap between %+v and %+v",
							ci, tc.name, p, items[a].rect, items[b].rect)
					}
				}
			}
			if uint64(tc.width)*uint64(tc.height) <= 65536 {
				stats.bitmapPages++
				grid := make([]uint8, int(tc.width)*int(tc.height))
				var painted uint64
				for _, it := range items {
					pr := it.padded
					for y := pr.y; y < pr.y+pr.h; y++ {
						row := int(y) * int(tc.width)
						for x := pr.x; x < pr.x+pr.w; x++ {
							cell := row + int(x)
							if grid[cell] != 0 {
								t.Fatalf("case %d (%s) page %d: texel (%d,%d) covered twice", ci, tc.name, p, x, y)
							}
							grid[cell] = 1
							painted++
						}
					}
				}
				var pagePadded uint64
				for _, it := range items {
					pagePadded += uint64(it.padded.w) * uint64(it.padded.h)
				}
				if painted != pagePadded {
					t.Fatalf("case %d (%s) page %d: painted %d texels, want %d", ci, tc.name, p, painted, pagePadded)
				}
			}
		}
	}

	t.Logf("oracle stats: %+v", stats)
	if stats.okCases == 0 || stats.noSpace == 0 || stats.multiPage == 0 ||
		stats.rotated == 0 || stats.oneTexel == 0 || stats.withGutter == 0 ||
		stats.bottomLeft == 0 || stats.inputParity == 0 || stats.bitmapPages == 0 {
		t.Fatalf("randomized oracle missed a coverage category: %+v", stats)
	}
}
