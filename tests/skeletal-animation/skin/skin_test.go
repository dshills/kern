// Package skin tests std/skin with both compilers, natively and as wasm32,
// against a reference that shares no code with it.
//
// The Go compiler is built from this checkout. The Kern-built one is
// KERN_FRONT or dist/bootstrap/kern-self, and its subtests are skipped
// without either.
package skin

import (
	"bytes"
	"encoding/json"
	"fmt"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

const (
	joints   = 6
	vertices = 96
	frames   = 5
	updates  = 10000
)

// matrix is row-major and affine: the opposite order to geometry.Transform.
type matrix [3][4]float64
type vec [3]float64

type frame struct {
	globals, inverse, palette []matrix
	bind, posed               [][2]vec // position, normal
	joints                    [][4]int
	weights                   [][4]float64
	tangents, turned          [][4]float64
}

// reader takes numbers in the order of the fixture's fields.
type reader []float64

func (r *reader) next() float64 { x := (*r)[0]; *r = (*r)[1:]; return x }
func (r *reader) vec() vec      { return vec{r.next(), r.next(), r.next()} }
func (r *reader) matrices() (out []matrix) {
	for range joints {
		var m matrix
		for col := range 4 {
			for row := range 3 {
				m[row][col] = r.next()
			}
		}
		out = append(out, m)
	}
	return out
}
func (r *reader) vertices() (out [][2]vec) {
	for range vertices {
		out = append(out, [2]vec{r.vec(), r.vec()})
	}
	return out
}
func (r *reader) tangents() (out [][4]float64) {
	for range vertices {
		out = append(out, [4]float64{r.next(), r.next(), r.next(), r.next()})
	}
	return out
}

const frameNumbers = 3*12*joints + (2*6+8+2*4)*vertices

func parse(t *testing.T, numbers []float64) (out []frame) {
	t.Helper()
	if len(numbers) != frames*frameNumbers {
		t.Fatalf("got %d numbers, want %d", len(numbers), frames*frameNumbers)
	}
	r := reader(numbers)
	for range frames {
		f := frame{globals: r.matrices(), inverse: r.matrices(), palette: r.matrices(), bind: r.vertices(), posed: r.vertices()}
		for range vertices {
			var j [4]int
			var w [4]float64
			for k := range j {
				j[k] = int(r.next())
			}
			for k := range w {
				w[k] = r.next()
			}
			f.joints, f.weights = append(f.joints, j), append(f.weights, w)
		}
		f.tangents, f.turned = r.tangents(), r.tangents()
		out = append(out, f)
	}
	return out
}

func (m matrix) mul(b matrix) (out matrix) {
	for r := range 3 {
		for c := range 4 {
			for k := range 3 {
				out[r][c] += m[r][k] * b[k][c]
			}
		}
		out[r][3] += m[r][3]
	}
	return out
}

func (m matrix) apply(p vec, w float64) (out vec) {
	for r := range 3 {
		out[r] = m[r][0]*p[0] + m[r][1]*p[1] + m[r][2]*p[2] + m[r][3]*w
	}
	return out
}

func dot(a, b vec) float64 { return a[0]*b[0] + a[1]*b[1] + a[2]*b[2] }
func unit(a vec) vec {
	n := math.Sqrt(dot(a, a))
	return vec{a[0] / n, a[1] / n, a[2] / n}
}

func within(what string, got, want, tolerance float64) error {
	if !(math.Abs(got-want) <= tolerance) {
		return fmt.Errorf("%s: got %v, want %v", what, got, want)
	}
	return nil
}

// verify works out a frame from its inputs. entry makes one palette entry,
// so that a negative control can make it wrongly.
func verify(f frame, entry func(global, inverse matrix) matrix) error {
	var palette []matrix
	for j := range f.globals {
		p := entry(f.globals[j], f.inverse[j])
		palette = append(palette, p)
		for r := range 3 {
			for c := range 4 {
				if err := within(fmt.Sprintf("palette %d [%d][%d]", j, r, c), f.palette[j][r][c], p[r][c], 1e-9); err != nil {
					return err
				}
			}
		}
	}
	return verifyMesh(f, palette)
}

func verifyMesh(f frame, palette []matrix) error {
	for i := range f.bind {
		sum := f.weights[i][0] + f.weights[i][1] + f.weights[i][2] + f.weights[i][3]
		// Blend transformed points and directions, not matrices.
		blend := func(d vec, w float64) (out vec) {
			for k, j := range f.joints[i] {
				moved := palette[j].apply(d, w)
				for a := range out {
					out[a] += f.weights[i][k] / sum * moved[a]
				}
			}
			return out
		}
		normal := blend(f.bind[i][1], 0)
		raw := f.tangents[i]
		tangent := blend(vec{raw[0], raw[1], raw[2]}, 0)
		if dot(normal, normal) < 1e-4 || dot(tangent, tangent) < 1e-4 {
			return fmt.Errorf("vertex %d is close to a fallback, which the Kern tests cover", i)
		}
		normal = unit(normal)
		along := dot(tangent, normal)
		for a := range tangent {
			tangent[a] -= along * normal[a]
		}
		tangent = unit(tangent)
		position := blend(f.bind[i][0], 1)
		got := f.turned[i]
		for a := range 3 {
			for _, c := range []struct {
				what      string
				got, want float64
			}{{"position", f.posed[i][0][a], position[a]}, {"normal", f.posed[i][1][a], normal[a]}, {"tangent", got[a], tangent[a]}} {
				if err := within(fmt.Sprintf("vertex %d %s %d", i, c.what, a), c.got, c.want, 1e-5); err != nil {
					return err
				}
			}
		}
		n, d := f.posed[i][1], vec{got[0], got[1], got[2]}
		if math.Abs(math.Sqrt(dot(n, n))-1) > 1e-4 || math.Abs(math.Sqrt(dot(d, d))-1) > 1e-4 || math.Abs(dot(n, d)) > 1e-4 {
			return fmt.Errorf("vertex %d: normal %v and tangent %v are not perpendicular unit vectors", i, n, d)
		}
		if got[3] != raw[3] {
			return fmt.Errorf("vertex %d: handedness %v became %v", i, raw[3], got[3])
		}
	}
	return nil
}

func compose(g, inverse matrix) matrix { return g.mul(inverse) }

func check(t *testing.T, fs []frame) {
	t.Helper()
	for i, f := range fs {
		if err := verify(f, compose); err != nil {
			t.Fatalf("frame %d: %v", i, err)
		}
	}
	for i, v := range fs[0].posed {
		for a := range 3 {
			if err := within(fmt.Sprintf("rest vertex %d", i), v[0][a], fs[0].bind[i][0][a], 1e-5); err != nil {
				t.Fatal(err)
			}
		}
	}
	// A reference that cannot fail proves nothing. Apply each mistake to the
	// palette, then to the mesh alone.
	identity := matrix{{1, 0, 0, 0}, {0, 1, 0, 0}, {0, 0, 1, 0}}
	for name, wrong := range map[string]func(g, inverse matrix) matrix{
		"reversed order":  func(g, inverse matrix) matrix { return inverse.mul(g) },
		"no inverse bind": func(g, _ matrix) matrix { return g.mul(identity) },
		"transposed": func(g, inverse matrix) matrix {
			p := g.mul(inverse)
			for r := range 3 {
				for c := range r {
					p[r][c], p[c][r] = p[c][r], p[r][c]
				}
			}
			return p
		},
		"translation lost": func(g, inverse matrix) matrix {
			p := g.mul(inverse)
			for r := range 3 {
				p[r][3] = 0
			}
			return p
		},
	} {
		var palette []matrix
		for j := range fs[1].globals {
			palette = append(palette, wrong(fs[1].globals[j], fs[1].inverse[j]))
		}
		if verify(fs[1], wrong) == nil || verifyMesh(fs[1], palette) == nil {
			t.Errorf("negative control %q was not detected", name)
		}
	}
}

// host runs the library in Node.js and prints the numbers of every frame.
// Then it repeats updates in the same memory, which must not grow.
const host = `
import assert from "node:assert/strict";
import {readFileSync} from "node:fs";
import {pathToFileURL} from "node:url";
const [glue, path, joints, vertices, frames, updates] = process.argv.slice(2);
const {openLibrary} = await import(pathToFileURL(glue));
const lib = openLibrary(readFileSync(path),
  {fixture_bytes: [], fixture_make: ["usize"], fixture_pose: ["usize", "u32"]}, "wasm32",
  {fixture_bytes: "u32", fixture_make: null, fixture_pose: "u32"});
const size = lib.call("fixture_bytes");
const T = 96 * joints, V = 24 * vertices, G = 16 * vertices;
assert.equal(size, 3 * T + 3 * V + 2 * G);
const at = lib.reserve(size), memory = lib.view(at, size, 16).buffer, data = new DataView(memory);
const out = [];
const f64s = (p, n) => { for (let i = 0; i < n; i++) out.push(data.getFloat64(at + p + 8 * i, true)); };
const f32s = (p, n) => { for (let i = 0; i < n; i++) out.push(data.getFloat32(at + p + 4 * i, true)); };
lib.call("fixture_make", at);
const snapshot = () => Buffer.from(lib.view(at, size)).toString("hex");
let last;
for (let frame = 0; frame < frames; frame++) {
  assert.equal(lib.call("fixture_pose", at, frame), 1);
  f64s(0, 36 * joints);
  f32s(3 * T, 12 * vertices);
  for (let i = 0; i < vertices; i++) {
    const p = 3 * T + 2 * V + 24 * i;
    for (let k = 0; k < 4; k++) out.push(data.getUint16(at + p + 2 * k, true));
    f32s(p + 8, 4);
  }
  f32s(3 * T + 3 * V, 8 * vertices);
  last = snapshot();
}
for (let i = 0; i < updates; i++) assert.equal(lib.call("fixture_pose", at, i % 97), 1);
assert.equal(lib.call("fixture_pose", at, frames - 1), 1);
assert.equal(snapshot(), last, "a pose depends on the ones before it");
assert.ok(lib.view(at, size).buffer === memory, "memory grew");
console.log(JSON.stringify(out));
`

func command(t *testing.T, env []string, name string, args ...string) []byte {
	t.Helper()
	cmd := exec.CommandContext(t.Context(), name, args...)
	cmd.Env = append(os.Environ(), env...)
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	if err := cmd.Run(); err != nil {
		t.Fatalf("%s %v: %v\n%.4000s%.4000s", name, args, err, stdout.Bytes(), stderr.Bytes())
	}
	return stdout.Bytes()
}

func need(t *testing.T, tools ...string) {
	t.Helper()
	for _, tool := range tools {
		if _, err := exec.LookPath(tool); err != nil {
			t.Skipf("requires %s", tool)
		}
	}
}

func TestSkin(t *testing.T) {
	root, err := filepath.Abs("../../..")
	if err != nil {
		t.Fatal(err)
	}
	compilers := map[string]func(t *testing.T) string{
		"go": func(t *testing.T) string {
			bin := filepath.Join(t.TempDir(), "kern")
			command(t, nil, "go", "build", "-C", root, "-o", bin, "./cmd/kern")
			return bin
		},
		"self": func(t *testing.T) string {
			bin := os.Getenv("KERN_FRONT")
			if bin == "" {
				bin = filepath.Join(root, "dist/bootstrap/kern-self")
			}
			if _, err := os.Stat(bin); err != nil {
				t.Skip("no Kern-built compiler. Set KERN_FRONT or run scripts/bootstrap.sh")
			}
			return bin
		},
	}
	for name, find := range compilers {
		t.Run(name, func(t *testing.T) {
			kern := find(t)
			// The Kern-built compiler reads this checkout's std, not its own.
			env := []string{"KERN_ROOT=" + root}
			t.Run("hand", func(t *testing.T) {
				need(t, "clang")
				command(t, env, kern, "test", "skin_test.kern")
			})
			t.Run("guide", func(t *testing.T) {
				need(t, "clang")
				guide, err := os.ReadFile(filepath.Join(root, "docs/skin.md"))
				if err != nil {
					t.Fatal(err)
				}
				_, rest, _ := strings.Cut(string(guide), "```kern\n")
				example, _, ok := strings.Cut(rest, "```")
				if !ok {
					t.Fatal("docs/skin.md has no example")
				}
				path := filepath.Join(t.TempDir(), "demo.kern")
				if err := os.WriteFile(path, []byte(example), 0o600); err != nil {
					t.Fatal(err)
				}
				command(t, env, kern, "run", path)
			})
			t.Run("freestanding", func(t *testing.T) {
				command(t, env, kern, "check", "--env=freestanding", "fixture.kern")
			})
			for _, opt := range []string{"debug", "release"} {
				t.Run("native/"+opt, func(t *testing.T) {
					need(t, "clang")
					bin := filepath.Join(t.TempDir(), "fixture")
					command(t, env, kern, "build", "--opt="+opt, "-o", bin, "fixture.kern", "native.kern")
					var numbers []float64
					for _, line := range strings.Fields(string(command(t, nil, bin))) {
						x, err := strconv.ParseFloat(line, 64)
						if err != nil {
							t.Fatal(err)
						}
						numbers = append(numbers, x)
					}
					check(t, parse(t, numbers))
				})
				t.Run("wasm32/"+opt, func(t *testing.T) {
					need(t, "clang", "wasm-ld", "node")
					dir := t.TempDir()
					lib, script := filepath.Join(dir, "fixture.wasm"), filepath.Join(dir, "host.mjs")
					command(t, env, kern, "build", "--target=wasm32", "--opt="+opt, "-o", lib, "fixture.kern", "wasm.kern")
					if err := os.WriteFile(script, []byte(host), 0o600); err != nil {
						t.Fatal(err)
					}
					out := command(t, nil, "node", script, filepath.Join(root, "examples/wasm64/host.mjs"), lib,
						strconv.Itoa(joints), strconv.Itoa(vertices), strconv.Itoa(frames), strconv.Itoa(updates))
					var numbers []float64
					if err := json.Unmarshal(out, &numbers); err != nil {
						t.Fatal(err)
					}
					check(t, parse(t, numbers))
				})
			}
		})
	}
}
