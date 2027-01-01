package tests

import (
	"bytes"
	"context"
	"encoding/binary"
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
	"github.com/dshills/kern/compiler/check"
	"github.com/dshills/kern/compiler/resolve"
	"github.com/dshills/kern/compiler/source"
)

// TestTextureDocsExamples checks every fenced Kern example in docs/texture.md
// using the Go compiler front end (no external toolchain required).
func TestTextureDocsExamples(t *testing.T) {
	doc, err := os.ReadFile("../docs/texture.md")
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
			t.Fatalf("docs/texture.md:%d: unclosed code fence", start)
		}
		if strings.TrimSpace(fence[len(ticks):]) != "kern" {
			continue
		}
		examples++
		code := strings.Join(lines[start:i], "\n") + "\n"
		t.Run(fmt.Sprintf("line_%d", start+1), func(t *testing.T) {
			file := &source.File{Name: "texture_doc_example.kern", Bytes: []byte(code)}
			if ds := checkFiles([]*source.File{file}); len(ds) != 0 {
				t.Fatalf("docs/texture.md:%d:\n%s", start+1, render(ds))
			}
		})
	}
	if examples == 0 {
		t.Fatal("docs/texture.md has no fenced Kern examples")
	}
}

// TestTextureSelfhostFixtures compiles and executes the deterministic texture
// fixtures through the self-hosted compiler in both debug and release modes,
// asserting exact output parity with the checked-in .out files.
func TestTextureSelfhostFixtures(t *testing.T) {
	if !native.Available() {
		t.Skip("clang not available")
	}
	bin := frontBinary(t)
	root, err := filepath.Abs("..")
	if err != nil {
		t.Fatal(err)
	}
	type fixtureCase struct {
		name      string
		optMode   string
		testHooks bool
	}
	cases := []fixtureCase{
		{name: "texture_mipmaps", optMode: "debug", testHooks: false},
		{name: "texture_mipmaps", optMode: "release", testHooks: false},
		{name: "texture_errors", optMode: "debug", testHooks: true},
	}
	for _, fc := range cases {
		srcPath, err := filepath.Abs(filepath.Join("run", fc.name+".kern"))
		if err != nil {
			t.Fatal(err)
		}
		wantBytes, err := os.ReadFile(filepath.Join("run", fc.name+".out"))
		if err != nil {
			t.Fatal(err)
		}
		want := string(wantBytes)

		t.Run(fc.name+"/"+fc.optMode, func(t *testing.T) {
			t.Parallel()
			outExe := filepath.Join(t.TempDir(), fc.name+"_"+fc.optMode)
			ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
			defer cancel()
			args := []string{"build", "--human", "--opt=" + fc.optMode}
			if fc.testHooks {
				args = append(args, "--test-hooks")
			}
			args = append(args, "-o", outExe, srcPath)
			buildCmd := exec.CommandContext(ctx, bin, args...)
			buildCmd.Env = append(os.Environ(), "KERN_ROOT="+root)
			if buildOut, err := buildCmd.CombinedOutput(); err != nil {
				t.Fatalf("selfhost build %s (%s): %v\n%s", fc.name, fc.optMode, err, buildOut)
			}
			runCmd := exec.CommandContext(ctx, outExe)
			var stdout, stderr bytes.Buffer
			runCmd.Stdout = &stdout
			runCmd.Stderr = &stderr
			if err := runCmd.Run(); err != nil {
				t.Fatalf("selfhost run %s (%s): %v\nstderr=%q", fc.name, fc.optMode, err, stderr.String())
			}
			if stderr.Len() != 0 {
				t.Fatalf("unexpected stderr: %q", stderr.String())
			}
			if stdout.String() != want {
				t.Fatalf("stdout mismatch:\ngot:\n%s\nwant:\n%s", stdout.String(), want)
			}
		})
	}
}

// TestTextureFreestandingCheck verifies that std/texture has no hosted runtime
// or allocator dependencies under both the Go compiler and the selfhost
// compiler in freestanding mode.
func TestTextureFreestandingCheck(t *testing.T) {
	const src = `module free_texture
import "std/color"
import "std/texture"

func build_small(r: u8, g: u8, b: u8, a: u8) -> u32 {
    var base: [16]u8 = zero()
    var chain: [20]u8 = zero()
    c := color.rgba(r, g, b, a)
    if !texture.set_pixel(base, 2usize, 2usize, 0usize, 0usize, c) { return 0u32 }
    if !texture.set_pixel(base, 2usize, 2usize, 1usize, 1usize, c) { return 0u32 }
    match texture.generate_chain(2usize, 2usize, base, texture.Mode.SrgbStraight, chain) {
        Ok(n) => {
            if n != 20usize { return 0u32 }
            match texture.level_desc(2usize, 2usize, 1usize) {
                Ok(lv) => match texture.level_pixel(chain, lv, 0usize, 0usize) {
                    Some(px) => return color.pack_rgba(px)
                    None => return 0u32
                }
                Err(e) => return 0u32
            }
        }
        Err(e) => return 0u32
    }
}
`
	prog := resolve.Resolve([]*source.File{{Name: "free_texture.kern", Bytes: []byte(src)}})
	if len(prog.Diags) != 0 {
		t.Fatalf("go resolve: %s", render(prog.Diags))
	}
	if ds := check.Check(prog); len(ds) != 0 {
		t.Fatalf("go check: %s", render(ds))
	}

	if !native.Available() {
		return
	}
	_, write, run := selfhostJSONProject(t)
	write("free_texture.kern", src)
	write("kern.mod", `{"entry":"free_texture.kern","env":"freestanding"}`)
	for _, level := range []string{"debug", "release"} {
		run(0, new(any), "check", "--env=freestanding", "--opt="+level)
	}
}

// ---- Independent Go numeric oracle ----

const (
	texModeSrgbStraight      uint32 = 0
	texModeSrgbPremultiplied uint32 = 1
	texModeLinearStraight    uint32 = 2
	texModeLinearData        uint32 = 3
)

func oracleSrgbToLinear(u uint8) float64 {
	if u == 0 {
		return 0.0
	}
	if u == 255 {
		return 1.0
	}
	s := float64(u) / 255.0
	if s <= 0.04045 {
		return s / 12.92
	}
	return math.Pow((s+0.055)/1.055, 2.4)
}

func oracleLinearToSrgbU8(l float64) uint8 {
	if math.IsNaN(l) || l <= 0.0 {
		return 0
	}
	if l >= 1.0 {
		return 255
	}
	var s float64
	if l <= 0.0031308 {
		s = 12.92 * l
	} else {
		s = 1.055*math.Pow(l, 1.0/2.4) - 0.055
	}
	return oracleRoundU8(s * 255.0)
}

func oracleRoundU8(x float64) uint8 {
	if math.IsNaN(x) || x <= 0.0 {
		return 0
	}
	if x >= 255.0 {
		return 255
	}
	return uint8(math.Round(x))
}

func oracleNextDim(d int) int {
	if d <= 1 {
		return d
	}
	return d / 2
}

type oracleTap struct {
	idx int
	w   float64
}

func oracleAxisTaps(srcDim, dstDim, dstCoord int) ([]oracleTap, float64) {
	if srcDim == 1 {
		return []oracleTap{{0, 1.0}}, 1.0
	}
	if srcDim%2 == 0 {
		base := dstCoord * 2
		return []oracleTap{{base, 1.0}, {base + 1, 1.0}}, 2.0
	}
	base := dstCoord * 2
	return []oracleTap{
		{base, float64(dstDim - dstCoord)},
		{base + 1, float64(dstDim)},
		{base + 2, float64(dstCoord + 1)},
	}, float64(srcDim)
}

func oracleDownsample(srcW, srcH int, src []byte, mode uint32) (int, int, []byte) {
	dstW := oracleNextDim(srcW)
	dstH := oracleNextDim(srcH)
	dst := make([]byte, dstW*dstH*4)

	for dy := 0; dy < dstH; dy++ {
		yt, ysum := oracleAxisTaps(srcH, dstH, dy)
		for dx := 0; dx < dstW; dx++ {
			xt, xsum := oracleAxisTaps(srcW, dstW, dx)
			var sr, sg, sb, sa float64
			for _, ty := range yt {
				for _, tx := range xt {
					off := (ty.idx*srcW + tx.idx) * 4
					r, g, b, a := src[off], src[off+1], src[off+2], src[off+3]
					w := tx.w * ty.w
					switch mode {
					case texModeSrgbStraight:
						wa := w * float64(a)
						sr += wa * oracleSrgbToLinear(r)
						sg += wa * oracleSrgbToLinear(g)
						sb += wa * oracleSrgbToLinear(b)
						sa += wa
					case texModeSrgbPremultiplied:
						sr += w * oracleSrgbToLinear(r)
						sg += w * oracleSrgbToLinear(g)
						sb += w * oracleSrgbToLinear(b)
						sa += w * float64(a)
					case texModeLinearStraight:
						wa := w * float64(a)
						sr += wa * float64(r)
						sg += wa * float64(g)
						sb += wa * float64(b)
						sa += wa
					case texModeLinearData:
						sr += w * float64(r)
						sg += w * float64(g)
						sb += w * float64(b)
						sa += w * float64(a)
					}
				}
			}
			tw := xsum * ysum
			outOff := (dy*dstW + dx) * 4
			switch mode {
			case texModeSrgbStraight:
				if sa == 0.0 {
					dst[outOff], dst[outOff+1], dst[outOff+2], dst[outOff+3] = 0, 0, 0, 0
				} else {
					dst[outOff] = oracleLinearToSrgbU8(sr / sa)
					dst[outOff+1] = oracleLinearToSrgbU8(sg / sa)
					dst[outOff+2] = oracleLinearToSrgbU8(sb / sa)
					dst[outOff+3] = oracleRoundU8(sa / tw)
				}
			case texModeSrgbPremultiplied:
				dst[outOff] = oracleLinearToSrgbU8(sr / tw)
				dst[outOff+1] = oracleLinearToSrgbU8(sg / tw)
				dst[outOff+2] = oracleLinearToSrgbU8(sb / tw)
				dst[outOff+3] = oracleRoundU8(sa / tw)
			case texModeLinearStraight:
				if sa == 0.0 {
					dst[outOff], dst[outOff+1], dst[outOff+2], dst[outOff+3] = 0, 0, 0, 0
				} else {
					dst[outOff] = oracleRoundU8(sr / sa)
					dst[outOff+1] = oracleRoundU8(sg / sa)
					dst[outOff+2] = oracleRoundU8(sb / sa)
					dst[outOff+3] = oracleRoundU8(sa / tw)
				}
			case texModeLinearData:
				dst[outOff] = oracleRoundU8(sr / tw)
				dst[outOff+1] = oracleRoundU8(sg / tw)
				dst[outOff+2] = oracleRoundU8(sb / tw)
				dst[outOff+3] = oracleRoundU8(sa / tw)
			}
		}
	}
	return dstW, dstH, dst
}

type oracleLevel struct {
	w, h, off, byteLen int
}

func oracleGenerateChain(w, h int, base []byte, mode uint32) ([]byte, []oracleLevel) {
	var chain []byte
	var levels []oracleLevel
	curW, curH := w, h
	cur := append([]byte(nil), base...)
	for {
		levels = append(levels, oracleLevel{w: curW, h: curH, off: len(chain), byteLen: len(cur)})
		chain = append(chain, cur...)
		if curW == 1 && curH == 1 {
			break
		}
		curW, curH, cur = oracleDownsample(curW, curH, cur, mode)
	}
	return chain, levels
}

// Streaming native driver:
//   - "lut": prints 256 lines of srgb_u8_to_linear(0..255), then reads
//     newline-delimited f64 samples (plus "nan", "+inf", "-inf") from stdin
//     and prints one decimal line per sample from linear_to_srgb_u8.
//   - "chain": reads repeated records [w:u32, h:u32, mode:u32, inplace:u32,
//     base_bytes...] from stdin and writes [total_len:u32, level_count:u32,
//     (w:u32, h:u32, off:u32, byte_len:u32)*level_count, chain_bytes...].
const textureOracleDriverSource = `module driver
import "std/io"
import "std/str"
import "std/texture"

func decode_mode(code: u32) -> texture.Mode {
    if code == 0u32 { return texture.Mode.SrgbStraight }
    if code == 1u32 { return texture.Mode.SrgbPremultiplied }
    if code == 2u32 { return texture.Mode.LinearStraight }
    return texture.Mode.LinearData
}

func push_u32_le(res: edit[Vec[u8]], v: u32) {
    var b: [4]u8 = zero()
    store_le[u32](b, 0usize, v)
    res.extend(b)
}

func run_lut(data: view[]u8) -> Vec[u8] {
    s := str.String.new()
    for i in 0usize..256usize {
        s.push_f64(texture.srgb_u8_to_linear(truncate[u8](i)))
        s.push(10u8)
    }
    var start: usize = 0usize
    for i in 0usize..len(data) {
        if data[i] == 10u8 {
            with line := data[start:i] {
                if len(line) > 0usize {
                    var v: f64 = 0.0f64
                    if str.equal(line, "nan") {
                        v = 0.0f64 / 0.0f64
                    } else if str.equal(line, "+inf") {
                        v = 1.0f64 / 0.0f64
                    } else if str.equal(line, "-inf") {
                        v = -1.0f64 / 0.0f64
                    } else {
                        match str.parse_f64(line) {
                            Some(x) => v = x
                            None => v = 0.0f64 / 0.0f64
                        }
                    }
                    s.push_u64(u64(texture.linear_to_srgb_u8(v)))
                    s.push(10u8)
                }
            }
            start = i + 1usize
        }
    }
    res := Vec[u8].new()
    res.extend(s.as_view())
    return res
}

func run_chains(data: view[]u8) -> Vec[u8] {
    res := Vec[u8].new()
    var at: usize = 0usize
    var levels: [64]texture.Level = zero()
    while at + 16usize <= len(data) {
        w := usize(load_le[u32](data, at))
        h := usize(load_le[u32](data, at + 4usize))
        mode := decode_mode(load_le[u32](data, at + 8usize))
        inplace := load_le[u32](data, at + 12usize)
        at = at + 16usize
        base_len := w * h * 4usize
        base_start := at
        at = at + base_len

        var total: usize = 0usize
        match texture.chain_byte_len(w, h) {
            Ok(n) => total = n
            Err(e) => {
                push_u32_le(res, 0u32)
                push_u32_le(res, 0u32)
                continue
            }
        }
        var count: usize = 0usize
        match texture.chain_levels(w, h, levels) {
            Ok(n) => count = n
            Err(e) => {
                push_u32_le(res, 0u32)
                push_u32_le(res, 0u32)
                continue
            }
        }
        buf := Vec[u8].with_capacity(total)
        for i in 0usize..total { buf.push(0u8) }
        var wrote: usize = 0usize
        with base := data[base_start:base_start + base_len] {
            if inplace != 0u32 {
                with dst := buf.as_edit() {
                    for i in 0usize..base_len { dst[i] = base[i] }
                    match texture.generate_chain_in_place(w, h, mode, dst) {
                        Ok(n) => wrote = n
                        Err(e) => wrote = 0usize
                    }
                }
            } else {
                with dst := buf.as_edit() {
                    match texture.generate_chain(w, h, base, mode, dst) {
                        Ok(n) => wrote = n
                        Err(e) => wrote = 0usize
                    }
                }
            }
        }
        push_u32_le(res, truncate[u32](wrote))
        push_u32_le(res, truncate[u32](count))
        for i in 0usize..count {
            push_u32_le(res, truncate[u32](levels[i].width))
            push_u32_le(res, truncate[u32](levels[i].height))
            push_u32_le(res, truncate[u32](levels[i].offset))
            push_u32_le(res, truncate[u32](levels[i].byte_len))
        }
        with view_buf := buf.as_view() {
            res.extend(view_buf[0usize:wrote])
        }
    }
    return res
}

func main() -> i32 {
    args := io.args()
    is_lut := false
    with m := args.get(1usize).as_view() { is_lut = str.equal(m, "lut") }
    match io.read_stdin() {
        Ok(input) => {
            var res: Vec[u8] = Vec[u8].new()
            with data := input.as_view() {
                if is_lut {
                    res = run_lut(data)
                } else {
                    res = run_chains(data)
                }
            }
            match io.write_stdout(res.as_view()) {
                Ok(u) => return 0i32
                Err(e) => return 4i32
            }
        }
        Err(e) => return 3i32
    }
}
`

func TestTextureNumericOracle(t *testing.T) {
	if !native.Available() {
		t.Skip("native toolchain unavailable")
	}
	for _, level := range []string{"debug", "release"} {
		t.Run(level, func(t *testing.T) {
			t.Parallel()
			bin := filepath.Join(t.TempDir(), "texture-driver")
			files := []*source.File{{Name: "driver.kern", Bytes: []byte(textureOracleDriverSource)}}
			ds, err := native.Build(files, bin, native.Options{Opt: level})
			if err != nil || len(ds) > 0 {
				t.Fatalf("native build: %v\n%s", err, render(ds))
			}

			runDriver := func(mode string, stdin []byte) []byte {
				cmd := exec.Command(bin, mode)
				cmd.Stdin = bytes.NewReader(stdin)
				var out, errb bytes.Buffer
				cmd.Stdout, cmd.Stderr = &out, &errb
				if err := cmd.Run(); err != nil {
					t.Fatalf("driver %s: %v\n%s", mode, err, errb.String())
				}
				return out.Bytes()
			}

			// 1. Verify all 256 sRGB->linear entries and thousands of linear->sRGB samples
			// including both sides of all 255 half-step decision thresholds.
			var samples []float64
			for k := 0; k < 255; k++ {
				s := (float64(k) + 0.5) / 255.0
				var th float64
				if s <= 0.04045 {
					th = s / 12.92
				} else {
					th = math.Pow((s+0.055)/1.055, 2.4)
				}
				samples = append(samples, th*(1.0-1e-11), th*(1.0+1e-11))
			}
			for i := 0; i <= 4096; i++ {
				samples = append(samples, float64(i)/4096.0)
			}
			samples = append(samples, -1.0, math.Copysign(0, -1), 0.0, 1.0, 2.0, math.Inf(1), math.Inf(-1), math.NaN())

			var lutIn bytes.Buffer
			for _, v := range samples {
				switch {
				case math.IsNaN(v):
					lutIn.WriteString("nan\n")
				case math.IsInf(v, 1):
					lutIn.WriteString("+inf\n")
				case math.IsInf(v, -1):
					lutIn.WriteString("-inf\n")
				default:
					lutIn.WriteString(strconv.FormatFloat(v, 'f', 17, 64))
					lutIn.WriteByte('\n')
				}
			}
			lutOut := runDriver("lut", lutIn.Bytes())
			lutLines := strings.Split(strings.TrimSuffix(string(lutOut), "\n"), "\n")
			wantLutLines := 256 + len(samples)
			if len(lutLines) != wantLutLines {
				t.Fatalf("lut output lines %d, want %d", len(lutLines), wantLutLines)
			}
			for i := 0; i < 256; i++ {
				got, err := strconv.ParseFloat(lutLines[i], 64)
				if err != nil {
					t.Fatalf("parse srgb_u8_to_linear(%d) = %q: %v", i, lutLines[i], err)
				}
				want := oracleSrgbToLinear(uint8(i))
				if diff := math.Abs(got - want); diff > 1e-12 {
					t.Errorf("srgb_u8_to_linear(%d): got %.17g want %.17g (diff %.3e)", i, got, want, diff)
				}
			}
			for i, v := range samples {
				gotU64, err := strconv.ParseUint(lutLines[256+i], 10, 8)
				if err != nil {
					t.Fatalf("parse linear_to_srgb_u8 sample %d = %q: %v", i, lutLines[256+i], err)
				}
				got := uint8(gotU64)
				want := oracleLinearToSrgbU8(v)
				if got != want {
					t.Errorf("linear_to_srgb_u8(%.17g) [sample %d]: got %d want %d", v, i, got, want)
				}
			}

			// 2. Differential mipmap chain tests against the independent Go oracle.
			type texCase struct {
				name    string
				w, h    int
				mode    uint32
				inplace uint32
				base    []byte
			}
			rng := rand.New(rand.NewSource(20261231))
			randRGBA := func(w, h int, kind string) []byte {
				buf := make([]byte, w*h*4)
				for i := 0; i < w*h; i++ {
					off := i * 4
					switch kind {
					case "random":
						buf[off] = uint8(rng.Intn(256))
						buf[off+1] = uint8(rng.Intn(256))
						buf[off+2] = uint8(rng.Intn(256))
						buf[off+3] = uint8(rng.Intn(256))
					case "cutout":
						if rng.Intn(2) == 0 {
							// Transparent pixel with adversarial bright RGB garbage.
							buf[off] = uint8(rng.Intn(256))
							buf[off+1] = uint8(rng.Intn(256))
							buf[off+2] = uint8(rng.Intn(256))
							buf[off+3] = 0
						} else {
							buf[off] = 220
							buf[off+1] = 40
							buf[off+2] = 20
							buf[off+3] = 255
						}
					case "transparent_data":
						buf[off] = uint8(rng.Intn(256))
						buf[off+1] = uint8(rng.Intn(256))
						buf[off+2] = uint8(rng.Intn(256))
						buf[off+3] = 0
					case "tiny_alpha":
						buf[off] = uint8(rng.Intn(256))
						buf[off+1] = uint8(rng.Intn(256))
						buf[off+2] = uint8(rng.Intn(256))
						if rng.Intn(4) == 0 {
							buf[off+3] = 1
						} else {
							buf[off+3] = 0
						}
					case "checker":
						x, y := i%w, i/w
						if (x+y)%2 == 0 {
							buf[off], buf[off+1], buf[off+2], buf[off+3] = 0, 0, 0, 255
						} else {
							buf[off], buf[off+1], buf[off+2], buf[off+3] = 255, 255, 255, 255
						}
					}
				}
				return buf
			}

			var cases []texCase
			// Exhaustive small grid 1..7 x 1..7 across all 4 modes.
			for h := 1; h <= 7; h++ {
				for w := 1; w <= 7; w++ {
					img := randRGBA(w, h, "random")
					for mode := uint32(0); mode < 4; mode++ {
						cases = append(cases, texCase{
							name:    fmt.Sprintf("small_%dx%d_m%d", w, h, mode),
							w:       w,
							h:       h,
							mode:    mode,
							inplace: uint32((w + h + int(mode)) % 2),
							base:    img,
						})
					}
				}
			}
			// Larger NPOT, strips, and adversarial alpha/data distributions.
			largerDims := [][2]int{
				{8, 8}, {9, 9}, {13, 17}, {16, 16}, {17, 13},
				{31, 19}, {33, 17}, {64, 32}, {65, 33}, {1, 63}, {63, 1},
			}
			kinds := []string{"random", "cutout", "transparent_data", "tiny_alpha", "checker"}
			for _, d := range largerDims {
				for _, kind := range kinds {
					img := randRGBA(d[0], d[1], kind)
					for mode := uint32(0); mode < 4; mode++ {
						for inplace := uint32(0); inplace <= 1; inplace++ {
							cases = append(cases, texCase{
								name:    fmt.Sprintf("%s_%dx%d_m%d_ip%d", kind, d[0], d[1], mode, inplace),
								w:       d[0],
								h:       d[1],
								mode:    mode,
								inplace: inplace,
								base:    img,
							})
						}
					}
				}
			}

			var chainIn []byte
			for _, c := range cases {
				chainIn = binary.LittleEndian.AppendUint32(chainIn, uint32(c.w))
				chainIn = binary.LittleEndian.AppendUint32(chainIn, uint32(c.h))
				chainIn = binary.LittleEndian.AppendUint32(chainIn, c.mode)
				chainIn = binary.LittleEndian.AppendUint32(chainIn, c.inplace)
				chainIn = append(chainIn, c.base...)
			}
			chainOut := runDriver("chain", chainIn)

			pos := 0
			for _, c := range cases {
				wantChain, wantLevels := oracleGenerateChain(c.w, c.h, c.base, c.mode)
				if pos+8 > len(chainOut) {
					t.Fatalf("%s: truncated driver output at %d", c.name, pos)
				}
				gotTotal := int(binary.LittleEndian.Uint32(chainOut[pos : pos+4]))
				gotCount := int(binary.LittleEndian.Uint32(chainOut[pos+4 : pos+8]))
				pos += 8
				if gotTotal != len(wantChain) || gotCount != len(wantLevels) {
					t.Fatalf("%s: header got (total=%d, count=%d), want (%d, %d)",
						c.name, gotTotal, gotCount, len(wantChain), len(wantLevels))
				}
				for li, wl := range wantLevels {
					gw := int(binary.LittleEndian.Uint32(chainOut[pos : pos+4]))
					gh := int(binary.LittleEndian.Uint32(chainOut[pos+4 : pos+8]))
					goff := int(binary.LittleEndian.Uint32(chainOut[pos+8 : pos+12]))
					glen := int(binary.LittleEndian.Uint32(chainOut[pos+12 : pos+16]))
					pos += 16
					if gw != wl.w || gh != wl.h || goff != wl.off || glen != wl.byteLen {
						t.Fatalf("%s level %d: got (%d,%d,%d,%d), want (%d,%d,%d,%d)",
							c.name, li, gw, gh, goff, glen, wl.w, wl.h, wl.off, wl.byteLen)
					}
				}
				gotBytes := chainOut[pos : pos+gotTotal]
				pos += gotTotal
				if !bytes.Equal(gotBytes, wantChain) {
					for i := range wantChain {
						if gotBytes[i] != wantChain[i] {
							t.Fatalf("%s: mismatch at byte %d: got %d want %d", c.name, i, gotBytes[i], wantChain[i])
						}
					}
				}
				// Verify anti-halo invariant directly on cutout cases in SrgbStraight mode:
				// every non-zero-alpha mip pixel must remain pure (220, 40, 20).
				if strings.HasPrefix(c.name, "cutout_") && c.mode == texModeSrgbStraight {
					for li := 1; li < len(wantLevels); li++ {
						lv := wantLevels[li]
						for p := 0; p < lv.w*lv.h; p++ {
							o := lv.off + p*4
							if gotBytes[o+3] > 0 {
								if gotBytes[o] != 220 || gotBytes[o+1] != 40 || gotBytes[o+2] != 20 {
									t.Fatalf("%s level %d pixel %d: alpha halo detected: got (%d,%d,%d,%d), want (220,40,20,a)",
										c.name, li, p, gotBytes[o], gotBytes[o+1], gotBytes[o+2], gotBytes[o+3])
								}
							}
						}
					}
				}
			}
			if pos != len(chainOut) {
				t.Fatalf("trailing driver bytes: %d", len(chainOut)-pos)
			}
		})
	}
}

// ---- WebAssembly tests (wasm32 + wasm64, debug + release) ----

const wasmTextureLibrary = `module lib
import "std/texture"

func decode_mode(code: u32) -> texture.Mode {
    if code == 0u32 { return texture.Mode.SrgbStraight }
    if code == 1u32 { return texture.Mode.SrgbPremultiplied }
    if code == 2u32 { return texture.Mode.LinearStraight }
    return texture.Mode.LinearData
}

contract { requires "slot addresses a writable aligned usize" }
func store_result(r: Result[usize, texture.Error], slot: RawPtr[usize]) -> u32 {
    match r {
        Ok(n) => {
            unsafe { ptr_store(slot, n) }
            return 0u32
        }
        Err(e) => {
            match e {
                InvalidDimensions => return 1u32
                Overflow => return 2u32
                InvalidSrcLen => return 3u32
                InvalidLevel => return 4u32
                ShortBuffer(need) => {
                    unsafe { ptr_store(slot, need) }
                    return 5u32
                }
            }
        }
    }
}

extern "C" func rgba_byte_len(w: usize, h: usize, slot: RawPtr[usize]) -> u32 {
    return store_result(texture.rgba_byte_len(w, h), slot)
}

extern "C" func level_count(w: usize, h: usize, slot: RawPtr[usize]) -> u32 {
    return store_result(texture.level_count(w, h), slot)
}

extern "C" func chain_byte_len(w: usize, h: usize, slot: RawPtr[usize]) -> u32 {
    return store_result(texture.chain_byte_len(w, h), slot)
}

extern "C" func srgb_u8_to_linear(v: u32) -> f64 {
    return texture.srgb_u8_to_linear(truncate[u8](v))
}

extern "C" func linear_to_srgb_u8(v: f64) -> u32 {
    return u32(texture.linear_to_srgb_u8(v))
}

extern "C" func srgb_roundtrip_all() -> u32 {
    var ok: u32 = 1u32
    for i in 0usize..256usize {
        v := truncate[u8](i)
        if texture.linear_to_srgb_u8(texture.srgb_u8_to_linear(v)) != v { ok = 0u32 }
    }
    return ok
}

contract { requires "src addresses src_len readable bytes (src_len <= 256), dst addresses dst_len writable bytes, slot addresses a writable aligned usize, all disjoint" }
func call_downsample(w: usize, h: usize, mode_code: u32, src: RawPtr[u8], src_len: usize, dst: RawPtr[u8], dst_len: usize, slot: RawPtr[usize]) -> u32 {
    var local_src: [256]u8 = zero()
    unsafe {
        with s := ptr_view_seq(src, src_len) {
            for i in 0usize..src_len { local_src[i] = s[i] }
        }
    }
    var r: Result[usize, texture.Error] = Err(texture.Error.InvalidDimensions)
    unsafe {
        with d := ptr_edit_seq(dst, dst_len) {
            r = texture.downsample(w, h, local_src[0usize:src_len], decode_mode(mode_code), d)
        }
    }
    return store_result(r, slot)
}

contract { requires "src addresses src_len readable bytes (src_len <= 256), dst addresses dst_len writable bytes, slot addresses a writable aligned usize, all disjoint" }
func call_generate_chain(w: usize, h: usize, mode_code: u32, src: RawPtr[u8], src_len: usize, dst: RawPtr[u8], dst_len: usize, slot: RawPtr[usize]) -> u32 {
    var local_src: [256]u8 = zero()
    unsafe {
        with s := ptr_view_seq(src, src_len) {
            for i in 0usize..src_len { local_src[i] = s[i] }
        }
    }
    var r: Result[usize, texture.Error] = Err(texture.Error.InvalidDimensions)
    unsafe {
        with d := ptr_edit_seq(dst, dst_len) {
            r = texture.generate_chain(w, h, local_src[0usize:src_len], decode_mode(mode_code), d)
        }
    }
    return store_result(r, slot)
}

contract { requires "dst addresses dst_len writable bytes, slot addresses a disjoint aligned usize" }
func call_generate_in_place(w: usize, h: usize, mode_code: u32, dst: RawPtr[u8], dst_len: usize, slot: RawPtr[usize]) -> u32 {
    var r: Result[usize, texture.Error] = Err(texture.Error.InvalidDimensions)
    unsafe {
        with d := ptr_edit_seq(dst, dst_len) {
            r = texture.generate_chain_in_place(w, h, decode_mode(mode_code), d)
        }
    }
    return store_result(r, slot)
}

extern "C" func downsample(w: usize, h: usize, mode_code: u32, src: RawPtr[u8], src_len: usize, dst: RawPtr[u8], dst_len: usize, slot: RawPtr[usize]) -> u32 {
    return call_downsample(w, h, mode_code, src, src_len, dst, dst_len, slot)
}

extern "C" func generate_chain(w: usize, h: usize, mode_code: u32, src: RawPtr[u8], src_len: usize, dst: RawPtr[u8], dst_len: usize, slot: RawPtr[usize]) -> u32 {
    return call_generate_chain(w, h, mode_code, src, src_len, dst, dst_len, slot)
}

extern "C" func generate_chain_in_place(w: usize, h: usize, mode_code: u32, dst: RawPtr[u8], dst_len: usize, slot: RawPtr[usize]) -> u32 {
    return call_generate_in_place(w, h, mode_code, dst, dst_len, slot)
}
`

const wasmTextureHost = `
import assert from "node:assert/strict";
import {readFileSync} from "node:fs";
import {openLibrary} from "../examples/wasm64/host.mjs";

const [path, arch] = process.argv.slice(1);
const wide = arch === "wasm64";
const word = wide ? BigInt : Number;
const mod = new WebAssembly.Module(readFileSync(path));
const lib = openLibrary(
  mod,
  {
    rgba_byte_len: ["usize", "usize", "usize"],
    level_count: ["usize", "usize", "usize"],
    chain_byte_len: ["usize", "usize", "usize"],
    srgb_u8_to_linear: ["u32"],
    linear_to_srgb_u8: ["f64"],
    srgb_roundtrip_all: [],
    downsample: ["usize", "usize", "u32", "usize", "usize", "usize", "usize", "usize"],
    generate_chain: ["usize", "usize", "u32", "usize", "usize", "usize", "usize", "usize"],
    generate_chain_in_place: ["usize", "usize", "u32", "usize", "usize", "usize"],
  },
  arch,
  {
    rgba_byte_len: "u32",
    level_count: "u32",
    chain_byte_len: "u32",
    srgb_u8_to_linear: "f64",
    linear_to_srgb_u8: "u32",
    srgb_roundtrip_all: "u32",
    downsample: "u32",
    generate_chain: "u32",
    generate_chain_in_place: "u32",
  },
);

const OK = 0, INVALID_DIMS = 1, OVERFLOW = 2, INVALID_SRC = 3, INVALID_LEVEL = 4, SHORT = 5;
const MODE_SRGB_STRAIGHT = 0, MODE_SRGB_PREMUL = 1, MODE_LINEAR_STRAIGHT = 2, MODE_LINEAR_DATA = 3;
const SENTINEL = 0xa5;
const DST_CAP = 320;
const base = lib.reserve(768);
const outPtr = base;
const srcPtr = base + word(16);
const dstPtr = base + word(320);

function resetOut() { lib.view(outPtr, 8, 8).fill(0x5a); }
function readOut() {
  const bytes = lib.view(outPtr, 8, 8);
  const view = new DataView(bytes.buffer, bytes.byteOffset, 8);
  return wide ? view.getBigUint64(0, true) : view.getUint32(0, true);
}
function resetDst(fill = SENTINEL) { lib.view(dstPtr, DST_CAP).fill(fill); }
function assertDstUnchanged(fill = SENTINEL, label = "") {
  assert.deepEqual([...lib.view(dstPtr, DST_CAP)], Array(DST_CAP).fill(fill), label);
}
function assertOk(fn, args, want, label) {
  resetOut();
  assert.equal(lib.call(fn, ...args, outPtr), OK, label + " status");
  assert.equal(readOut(), word(want), label + " value");
}
function assertErr(fn, args, code, label, wantNeed = null) {
  resetOut();
  assert.equal(lib.call(fn, ...args, outPtr), code, label + " status");
  if (wantNeed !== null) assert.equal(readOut(), word(wantNeed), label + " need");
}

// Independent JS numeric oracle using Math.pow.
function eotf(u) {
  if (u === 0) return 0;
  if (u === 255) return 1;
  const s = u / 255;
  return s <= 0.04045 ? s / 12.92 : Math.pow((s + 0.055) / 1.055, 2.4);
}
function roundU8(x) {
  if (!(x > 0)) return 0;
  if (x >= 255) return 255;
  return Math.floor(x + 0.5);
}
function oetfU8(l) {
  if (!(l > 0)) return 0;
  if (l >= 1) return 255;
  const s = l <= 0.0031308 ? 12.92 * l : 1.055 * Math.pow(l, 1 / 2.4) - 0.055;
  return roundU8(s * 255);
}
function axisTaps(srcD, dstD, c) {
  if (srcD === 1) return {taps: [[0, 1]], sum: 1};
  if (srcD % 2 === 0) return {taps: [[2*c, 1], [2*c + 1, 1]], sum: 2};
  return {taps: [[2*c, dstD - c], [2*c + 1, dstD], [2*c + 2, c + 1]], sum: srcD};
}
function jsDownsample(w, h, src, mode) {
  const dw = w <= 1 ? w : Math.floor(w / 2);
  const dh = h <= 1 ? h : Math.floor(h / 2);
  const out = new Uint8Array(dw * dh * 4);
  for (let dy = 0; dy < dh; ++dy) {
    const yt = axisTaps(h, dh, dy);
    for (let dx = 0; dx < dw; ++dx) {
      const xt = axisTaps(w, dw, dx);
      let sr = 0, sg = 0, sb = 0, sa = 0;
      for (const [sy, wy] of yt.taps) {
        for (const [sx, wx] of xt.taps) {
          const o = (sy * w + sx) * 4;
          const r = src[o], g = src[o + 1], b = src[o + 2], a = src[o + 3];
          const wt = wx * wy;
          if (mode === MODE_SRGB_STRAIGHT) {
            const wa = wt * a;
            sr += wa * eotf(r); sg += wa * eotf(g); sb += wa * eotf(b); sa += wa;
          } else if (mode === MODE_SRGB_PREMUL) {
            sr += wt * eotf(r); sg += wt * eotf(g); sb += wt * eotf(b); sa += wt * a;
          } else if (mode === MODE_LINEAR_STRAIGHT) {
            const wa = wt * a;
            sr += wa * r; sg += wa * g; sb += wa * b; sa += wa;
          } else {
            sr += wt * r; sg += wt * g; sb += wt * b; sa += wt * a;
          }
        }
      }
      const tw = xt.sum * yt.sum;
      const d = (dy * dw + dx) * 4;
      if (mode === MODE_SRGB_STRAIGHT) {
        if (sa === 0) { out[d] = out[d+1] = out[d+2] = out[d+3] = 0; }
        else { out[d] = oetfU8(sr/sa); out[d+1] = oetfU8(sg/sa); out[d+2] = oetfU8(sb/sa); out[d+3] = roundU8(sa/tw); }
      } else if (mode === MODE_SRGB_PREMUL) {
        out[d] = oetfU8(sr/tw); out[d+1] = oetfU8(sg/tw); out[d+2] = oetfU8(sb/tw); out[d+3] = roundU8(sa/tw);
      } else if (mode === MODE_LINEAR_STRAIGHT) {
        if (sa === 0) { out[d] = out[d+1] = out[d+2] = out[d+3] = 0; }
        else { out[d] = roundU8(sr/sa); out[d+1] = roundU8(sg/sa); out[d+2] = roundU8(sb/sa); out[d+3] = roundU8(sa/tw); }
      } else {
        out[d] = roundU8(sr/tw); out[d+1] = roundU8(sg/tw); out[d+2] = roundU8(sb/tw); out[d+3] = roundU8(sa/tw);
      }
    }
  }
  return {w: dw, h: dh, bytes: out};
}
function jsChain(w, h, baseBytes, mode) {
  const parts = [];
  let cw = w, ch = h, cur = baseBytes;
  while (true) {
    parts.push(cur);
    if (cw === 1 && ch === 1) break;
    const nxt = jsDownsample(cw, ch, cur, mode);
    cw = nxt.w; ch = nxt.h; cur = nxt.bytes;
  }
  const total = parts.reduce((n, p) => n + p.length, 0);
  const out = new Uint8Array(total);
  let off = 0;
  for (const p of parts) { out.set(p, off); off += p.length; }
  return out;
}

assert.equal(lib.call("srgb_roundtrip_all"), 1, "srgb roundtrip all 256");
for (let i = 0; i < 256; ++i) {
  const got = lib.call("srgb_u8_to_linear", i);
  const want = eotf(i);
  assert.ok(Math.abs(got - want) <= 2e-16, "srgb_u8_to_linear(" + i + "): " + got + " vs " + want);
  assert.equal(lib.call("linear_to_srgb_u8", got), i, "roundtrip " + i);
}
for (let k = 0; k < 255; ++k) {
  const s = (k + 0.5) / 255;
  const th = s <= 0.04045 ? s / 12.92 : Math.pow((s + 0.055) / 1.055, 2.4);
  assert.equal(lib.call("linear_to_srgb_u8", th * (1 - 1e-11)), k, "below threshold " + k);
  assert.equal(lib.call("linear_to_srgb_u8", th * (1 + 1e-11)), k + 1, "above threshold " + k);
}
assert.equal(lib.call("linear_to_srgb_u8", NaN), 0);
assert.equal(lib.call("linear_to_srgb_u8", -Infinity), 0);
assert.equal(lib.call("linear_to_srgb_u8", Infinity), 255);

// Test chains across even, odd, thin, and 1x1 dimensions in all 4 modes.
const shapes = [
  [1, 1], [2, 2], [3, 1], [1, 5], [3, 3], [5, 3], [7, 5],
];
for (const [w, h] of shapes) {
  const baseBytes = Uint8Array.from({length: w * h * 4}, (_, i) => {
    const px = i >> 2, ch = i & 3;
    if (ch === 3) return (px % 3 === 0) ? 0 : ((px * 73 + 51) & 0xff);
    return (px * 47 + ch * 89 + 13) & 0xff;
  });
  lib.view(srcPtr, baseBytes.length).set(baseBytes);
  for (const mode of [MODE_SRGB_STRAIGHT, MODE_SRGB_PREMUL, MODE_LINEAR_STRAIGHT, MODE_LINEAR_DATA]) {
    const want = jsChain(w, h, baseBytes, mode);
    const label = w + "x" + h + " m=" + mode;
    assertOk("chain_byte_len", [word(w), word(h)], want.length, label + " chain_byte_len");

    resetDst();
    assertOk("generate_chain", [word(w), word(h), mode, srcPtr, word(baseBytes.length), dstPtr, word(DST_CAP)], want.length, label + " chain");
    const got = lib.view(dstPtr, DST_CAP);
    assert.deepEqual([...got.subarray(0, want.length)], [...want], label + " chain bytes");
    assert.deepEqual([...got.subarray(want.length)], Array(DST_CAP - want.length).fill(SENTINEL), label + " chain tail");

    // In-place generation matches byte-for-byte.
    resetDst();
    lib.view(dstPtr, baseBytes.length).set(baseBytes);
    assertOk("generate_chain_in_place", [word(w), word(h), mode, dstPtr, word(DST_CAP)], want.length, label + " inplace");
    assert.deepEqual([...lib.view(dstPtr, want.length)], [...want], label + " inplace bytes");
    assert.deepEqual([...lib.view(dstPtr, DST_CAP).subarray(want.length)], Array(DST_CAP - want.length).fill(SENTINEL), label + " inplace tail");

    // Short buffer leaves dst untouched.
    resetDst();
    assertErr("generate_chain", [word(w), word(h), mode, srcPtr, word(baseBytes.length), dstPtr, word(want.length - 1)], SHORT, label + " short", want.length);
    assertDstUnchanged(SENTINEL, label + " short untouched");
  }
}

// Dynamic usize overflow boundaries on both wasm32 and wasm64.
const umax = wide ? 0xffffffffffffffffn : 0xffffffffn;
for (const bits of wide ? [32n, 64n] : [32n]) {
  const limit = (1n << bits) - 1n;
  const quarter = limit / 4n;
  for (const [w, h] of [[quarter + 1n, 1n], [quarter, 1n], [1n << (bits / 2n), 1n << (bits / 2n)]]) {
    const label = "bits=" + bits + " " + w + "x" + h;
    const baseLen = w * h * 4n;
    // Compute exact chain byte length in BigInt.
    let cw = w, ch = h, chainLen = 0n;
    while (true) {
      chainLen += cw * ch * 4n;
      if (cw === 1n && ch === 1n) break;
      cw = cw <= 1n ? cw : cw >> 1n;
      ch = ch <= 1n ? ch : ch >> 1n;
    }
    if (baseLen > umax) {
      assertErr("rgba_byte_len", [word(w), word(h)], OVERFLOW, label + " rgba_byte_len");
    } else {
      assertOk("rgba_byte_len", [word(w), word(h)], baseLen, label + " rgba_byte_len");
    }
    if (chainLen > umax) {
      assertErr("chain_byte_len", [word(w), word(h)], OVERFLOW, label + " chain_byte_len");
      resetDst();
      assertErr("generate_chain", [word(w), word(h), MODE_LINEAR_DATA, srcPtr, word(0), dstPtr, word(DST_CAP)], OVERFLOW, label + " chain overflow");
      assertDstUnchanged(SENTINEL, label + " overflow untouched");
    } else {
      assertOk("chain_byte_len", [word(w), word(h)], chainLen, label + " chain_byte_len");
      resetDst();
      assertErr("generate_chain", [word(w), word(h), MODE_LINEAR_DATA, srcPtr, word(0), dstPtr, word(DST_CAP)], INVALID_SRC, label + " bad src");
      assertDstUnchanged(SENTINEL, label + " bad src untouched");
    }
  }
}
`

// std/texture has no host dependency and allocates nothing, so its mipmap
// filtering, odd-dimension kernels, sRGB tables, dynamic-width usize overflow
// boundaries, and no-partial-output guarantees must hold on both wasm32 and
// wasm64 in debug and release builds.
func TestWasmTexture(t *testing.T) {
	testWasmStdLibrary(t, wasmTextureLibrary, wasmTextureHost)
}
