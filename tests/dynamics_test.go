package tests

import (
	"bytes"
	"fmt"
	"math"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/dshills/kern/compiler/analysis"
	"github.com/dshills/kern/compiler/backend/llvm"
	"github.com/dshills/kern/compiler/backend/native"
	"github.com/dshills/kern/compiler/backend/wasm"
	"github.com/dshills/kern/compiler/frontend"
	"github.com/dshills/kern/compiler/lower"
	"github.com/dshills/kern/compiler/opt"
	"github.com/dshills/kern/compiler/resolve"
	"github.com/dshills/kern/compiler/source"
	"github.com/dshills/kern/compiler/target"
)

// TestDynamicsTargetsCheck verifies that std/dynamics and a zero-allocation
// velocity Verlet consumer check cleanly in hosted, freestanding, and wasm
// environments at both debug and release optimization levels.
func TestDynamicsTargetsCheck(t *testing.T) {
	hostedFile := []*source.File{{Name: "dynamics_fs.kern", Bytes: []byte(dynamicsFreestandingSrc)}}
	for _, env := range []string{"hosted", "freestanding"} {
		for _, mode := range []string{"debug", "release"} {
			t.Run(env+"/"+mode, func(t *testing.T) {
				if ds := checkFilesAt(hostedFile, env, mode); len(ds) != 0 {
					t.Fatalf("%s/%s diagnostics:\n%s", env, mode, render(ds))
				}
			})
		}
	}
	wasmFile := []*source.File{{Name: "dynamics_lib.kern", Bytes: []byte(dynamicsWasmLibrary)}}
	for _, mode := range []string{"debug", "release"} {
		t.Run("wasm/"+mode, func(t *testing.T) {
			if ds := checkFilesAt(wasmFile, "wasm", mode); len(ds) != 0 {
				t.Fatalf("wasm/%s diagnostics:\n%s", mode, render(ds))
			}
		})
	}
}

const dynamicsFreestandingSrc = `module fs
import "std/dynamics"
import "std/geometry"

budget { allocations 0 }
func verlet_step(p: geometry.Vec3, v: geometry.Vec3, a: geometry.Vec3, h: f64) -> geometry.Vec3 {
    vh := dynamics.kick(v, a, 0.5f64 * h)
    return dynamics.drift(p, vh, h)
}

budget { allocations 0 }
func main() -> i32 {
    p := verlet_step(geometry.vec3(0.0f64, 0.0f64, 0.0f64), geometry.vec3(1.0f64, 2.0f64, 3.0f64), geometry.vec3(0.0f64, -9.81f64, 0.0f64), 0.125f64)
    if p.x > 0.0f64 { return 0i32 }
    return 1i32
}
`

// TestDynamicsAnalyticOracle compares native debug and release runs of
// std/dynamics against an independent Go analytic oracle (math.Sin/Cos/Sqrt)
// across free flight, constant acceleration, a fixed-end 3D oscillator, and
// a two-free-masses 3D oscillator.
func TestDynamicsAnalyticOracle(t *testing.T) {
	if !native.Available() {
		t.Skip("clang not available")
	}
	file := []*source.File{{Name: "dynamics_oracle.kern", Bytes: []byte(dynamicsOracleDriver)}}
	var outputs [2]string
	for i, mode := range []string{"debug", "release"} {
		bin := filepath.Join(t.TempDir(), "dynamics-"+mode)
		ds, err := native.Build(file, bin, native.Options{Opt: mode})
		if err != nil || len(ds) > 0 {
			t.Fatalf("native build (%s): %v\n%s", mode, err, render(ds))
		}
		var stdout, stderr bytes.Buffer
		cmd := exec.Command(bin)
		cmd.Stdout, cmd.Stderr = &stdout, &stderr
		if err := cmd.Run(); err != nil {
			t.Fatalf("native run (%s): %v\n%s", mode, err, stderr.String())
		}
		outputs[i] = stdout.String()
	}
	if outputs[0] != outputs[1] {
		t.Fatalf("debug/release output mismatch:\ndebug:\n%s\nrelease:\n%s", outputs[0], outputs[1])
	}

	type vec3 struct{ x, y, z float64 }
	sub := func(a, b vec3) vec3 { return vec3{a.x - b.x, a.y - b.y, a.z - b.z} }
	add := func(a, b vec3) vec3 { return vec3{a.x + b.x, a.y + b.y, a.z + b.z} }
	scale := func(a vec3, k float64) vec3 { return vec3{a.x * k, a.y * k, a.z * k} }
	dot := func(a, b vec3) float64 { return a.x*b.x + a.y*b.y + a.z*b.z }
	norm := func(a vec3) float64 { return math.Sqrt(dot(a, a)) }

	parseVec := func(fs []string) vec3 {
		t.Helper()
		x, err1 := strconv.ParseFloat(fs[0], 64)
		y, err2 := strconv.ParseFloat(fs[1], 64)
		z, err3 := strconv.ParseFloat(fs[2], 64)
		if err1 != nil || err2 != nil || err3 != nil {
			t.Fatalf("bad vec %v: %v %v %v", fs, err1, err2, err3)
		}
		return vec3{x, y, z}
	}

	lines := strings.Split(strings.TrimSpace(outputs[1]), "\n")
	fixedPosErr := map[int]float64{}
	fixedVelErr := map[int]float64{}
	fixedEnergyErr := map[int]float64{}
	twoPos1Err := map[int]float64{}
	twoPos2Err := map[int]float64{}
	twoVel1Err := map[int]float64{}
	twoVel2Err := map[int]float64{}
	twoEnergyErr := map[int]float64{}
	twoMaxMom := 0.0
	twoMaxCM := 0.0
	seen := map[string]int{}

	for _, line := range lines {
		fields := strings.Fields(line)
		if len(fields) == 0 {
			continue
		}
		tag := fields[0]
		seen[tag]++
		switch tag {
		case "free":
			p := parseVec(fields[1:4])
			v := parseVec(fields[4:7])
			p0 := vec3{0.3, -1.7, 2.9}
			v0 := vec3{-2.1, 3.7, -0.9}
			T := 2.5
			wantP := add(p0, scale(v0, T))
			if d := norm(sub(p, wantP)); d >= 1e-12 {
				t.Errorf("free flight position error %g >= 1e-12", d)
			}
			if v != v0 {
				t.Errorf("free flight velocity changed: got %+v want %+v", v, v0)
			}
		case "accel":
			p := parseVec(fields[1:4])
			v := parseVec(fields[4:7])
			p0 := vec3{1.2, 3.4, -0.7}
			v0 := vec3{5.3, 12.7, -2.1}
			g := vec3{0, -9.81, 0}
			T := 4.0
			wantP := add(add(p0, scale(v0, T)), scale(g, 0.5*T*T))
			wantV := add(v0, scale(g, T))
			if d := norm(sub(p, wantP)); d >= 1e-11 {
				t.Errorf("constant accel position error %g >= 1e-11", d)
			}
			if d := norm(sub(v, wantV)); d >= 1e-11 {
				t.Errorf("constant accel velocity error %g >= 1e-11", d)
			}
		case "fixed":
			steps, err := strconv.Atoi(fields[1])
			if err != nil {
				t.Fatal(err)
			}
			step, err := strconv.Atoi(fields[2])
			if err != nil {
				t.Fatal(err)
			}
			p := parseVec(fields[3:6])
			v := parseVec(fields[6:9])

			m, k, restLen := 2.5, 100.0, 1.5
			omega := math.Sqrt(k / m)
			u := vec3{3.0 / 13.0, -4.0 / 13.0, 12.0 / 13.0}
			anchor := vec3{0.5, -1.0, 0.25}
			u0, v0s := 0.35, -1.2
			e0 := 0.5*m*v0s*v0s + 0.5*k*u0*u0

			tNow := 2.5 * float64(step) / float64(steps)
			c, s := math.Cos(omega*tNow), math.Sin(omega*tNow)
			wantExt := u0*c + (v0s/omega)*s
			wantVs := -u0*omega*s + v0s*c
			wantP := add(anchor, scale(u, restLen+wantExt))
			wantV := scale(u, wantVs)

			pe := norm(sub(p, wantP))
			ve := norm(sub(v, wantV))
			ext := norm(sub(p, anchor)) - restLen
			de := math.Abs(0.5*m*dot(v, v) + 0.5*k*ext*ext - e0)
			if pe > fixedPosErr[steps] {
				fixedPosErr[steps] = pe
			}
			if ve > fixedVelErr[steps] {
				fixedVelErr[steps] = ve
			}
			if de > fixedEnergyErr[steps] {
				fixedEnergyErr[steps] = de
			}
		case "two":
			steps, err := strconv.Atoi(fields[1])
			if err != nil {
				t.Fatal(err)
			}
			step, err := strconv.Atoi(fields[2])
			if err != nil {
				t.Fatal(err)
			}
			p1 := parseVec(fields[3:6])
			v1 := parseVec(fields[6:9])
			p2 := parseVec(fields[9:12])
			v2 := parseVec(fields[12:15])

			m1, m2, k, restLen := 1.5, 3.5, 42.0, 2.0
			totalM := m1 + m2
			omega := math.Sqrt(k * (1.0/m1 + 1.0/m2))
			u := vec3{2.0 / 3.0, 1.0 / 3.0, -2.0 / 3.0}
			cm0 := vec3{-0.4, 1.2, 0.8}
			vCM := vec3{0.7, -1.1, 0.4}
			e0Ext, vRel0 := 0.25, 0.9

			v1Init := sub(vCM, scale(u, (m2/totalM)*vRel0))
			v2Init := add(vCM, scale(u, (m1/totalM)*vRel0))
			mom0 := add(scale(v1Init, m1), scale(v2Init, m2))
			energy0 := 0.5*m1*dot(v1Init, v1Init) + 0.5*m2*dot(v2Init, v2Init) + 0.5*k*e0Ext*e0Ext

			tNow := 2.5 * float64(step) / float64(steps)
			c, s := math.Cos(omega*tNow), math.Sin(omega*tNow)
			wantExt := e0Ext*c + (vRel0/omega)*s
			wantVrel := -e0Ext*omega*s + vRel0*c
			wantCM := add(cm0, scale(vCM, tNow))
			wantP1 := sub(wantCM, scale(u, (m2/totalM)*(restLen+wantExt)))
			wantP2 := add(wantCM, scale(u, (m1/totalM)*(restLen+wantExt)))
			wantV1 := sub(vCM, scale(u, (m2/totalM)*wantVrel))
			wantV2 := add(vCM, scale(u, (m1/totalM)*wantVrel))

			pe1 := norm(sub(p1, wantP1))
			pe2 := norm(sub(p2, wantP2))
			ve1 := norm(sub(v1, wantV1))
			ve2 := norm(sub(v2, wantV2))
			ext := norm(sub(p2, p1)) - restLen
			de := math.Abs(0.5*m1*dot(v1, v1) + 0.5*m2*dot(v2, v2) + 0.5*k*ext*ext - energy0)
			mom := add(scale(v1, m1), scale(v2, m2))
			if me := norm(sub(mom, mom0)); me > twoMaxMom {
				twoMaxMom = me
			}
			cm := scale(add(scale(p1, m1), scale(p2, m2)), 1.0/totalM)
			if cme := norm(sub(cm, wantCM)); cme > twoMaxCM {
				twoMaxCM = cme
			}
			if pe1 > twoPos1Err[steps] {
				twoPos1Err[steps] = pe1
			}
			if pe2 > twoPos2Err[steps] {
				twoPos2Err[steps] = pe2
			}
			if ve1 > twoVel1Err[steps] {
				twoVel1Err[steps] = ve1
			}
			if ve2 > twoVel2Err[steps] {
				twoVel2Err[steps] = ve2
			}
			if de > twoEnergyErr[steps] {
				twoEnergyErr[steps] = de
			}
		default:
			t.Fatalf("unexpected output tag %q", tag)
		}
	}

	if seen["free"] != 1 || seen["accel"] != 1 || seen["fixed"] != 64+128+256+512 || seen["two"] != 64+128+256+512 {
		t.Fatalf("unexpected sample counts: %v", seen)
	}

	checkHalving := func(name string, errs map[int]float64) {
		t.Helper()
		for _, pair := range [][2]int{{64, 128}, {128, 256}, {256, 512}} {
			coarse, fine := errs[pair[0]], errs[pair[1]]
			if fine <= 0 || coarse/fine < 3.8 {
				t.Errorf("%s %d->%d ratio = %.4f (coarse=%g, fine=%g), want >= 3.8", name, pair[0], pair[1], coarse/fine, coarse, fine)
			}
		}
	}
	checkHalving("fixed.pos", fixedPosErr)
	checkHalving("fixed.vel", fixedVelErr)
	checkHalving("fixed.energy", fixedEnergyErr)
	checkHalving("two.pos1", twoPos1Err)
	checkHalving("two.pos2", twoPos2Err)
	checkHalving("two.vel1", twoVel1Err)
	checkHalving("two.vel2", twoVel2Err)
	checkHalving("two.energy", twoEnergyErr)

	if twoMaxMom >= 1e-12 {
		t.Errorf("two-mass momentum drift %g >= 1e-12", twoMaxMom)
	}
	if twoMaxCM >= 1e-12 {
		t.Errorf("two-mass center-of-mass drift %g >= 1e-12", twoMaxCM)
	}
}

const dynamicsOracleDriver = `module oracle
import "std/dynamics"
import "std/geometry"
import "std/str"

func v3(x: f64, y: f64, z: f64) -> geometry.Vec3 { return geometry.vec3(x, y, z) }

func emit_f64(x: f64) {
    s := str.String.new()
    s.push_f64(x)
    print_str(" ")
    print_str(s.as_view())
}

func emit_vec(v: geometry.Vec3) {
    emit_f64(v.x)
    emit_f64(v.y)
    emit_f64(v.z)
}

func emit_free() {
    p := v3(0.3f64, -1.7f64, 2.9f64)
    v := v3(-2.1f64, 3.7f64, -0.9f64)
    z := v3(0.0f64, 0.0f64, 0.0f64)
    h := 0.01f64
    for i in 0usize..250usize {
        vh := dynamics.kick(v, z, 0.5f64 * h)
        p = dynamics.drift(p, vh, h)
        v = dynamics.kick(vh, z, 0.5f64 * h)
    }
    print_str("free")
    emit_vec(p)
    emit_vec(v)
    println()
}

func emit_accel() {
    p := v3(1.2f64, 3.4f64, -0.7f64)
    v := v3(5.3f64, 12.7f64, -2.1f64)
    g := v3(0.0f64, -9.81f64, 0.0f64)
    h := 0.01f64
    for i in 0usize..400usize {
        vh := dynamics.kick(v, g, 0.5f64 * h)
        p = dynamics.drift(p, vh, h)
        v = dynamics.kick(vh, g, 0.5f64 * h)
    }
    print_str("accel")
    emit_vec(p)
    emit_vec(v)
    println()
}

func emit_fixed(steps: usize) {
    m := 2.5f64
    k := 100.0f64
    rest_len := 1.5f64
    u := v3(3.0f64 / 13.0f64, -4.0f64 / 13.0f64, 12.0f64 / 13.0f64)
    anchor := v3(0.5f64, -1.0f64, 0.25f64)
    p := anchor.add(u.scale(rest_len + 0.35f64))
    v := u.scale(-1.2f64)
    d0 := p.subtract(anchor)
    a := d0.scale(-k * (d0.length() - rest_len) / (d0.length() * m))
    h := 2.5f64 / f64(steps)
    for step in 1usize..(steps + 1usize) {
        vh := dynamics.kick(v, a, 0.5f64 * h)
        p = dynamics.drift(p, vh, h)
        d := p.subtract(anchor)
        a = d.scale(-k * (d.length() - rest_len) / (d.length() * m))
        v = dynamics.kick(vh, a, 0.5f64 * h)
        print_str("fixed ")
        print_u64(u64(steps))
        print_str(" ")
        print_u64(u64(step))
        emit_vec(p)
        emit_vec(v)
        println()
    }
}

func emit_two(steps: usize) {
    m1 := 1.5f64
    m2 := 3.5f64
    total_m := m1 + m2
    k := 42.0f64
    rest_len := 2.0f64
    u := v3(2.0f64 / 3.0f64, 1.0f64 / 3.0f64, -2.0f64 / 3.0f64)
    cm0 := v3(-0.4f64, 1.2f64, 0.8f64)
    v_cm := v3(0.7f64, -1.1f64, 0.4f64)
    p1 := cm0.subtract(u.scale((m2 / total_m) * (rest_len + 0.25f64)))
    p2 := cm0.add(u.scale((m1 / total_m) * (rest_len + 0.25f64)))
    v1 := v_cm.subtract(u.scale((m2 / total_m) * 0.9f64))
    v2 := v_cm.add(u.scale((m1 / total_m) * 0.9f64))
    d0 := p2.subtract(p1)
    f1 := d0.scale(k * (d0.length() - rest_len) / d0.length())
    a1 := f1.over(m1)
    a2 := f1.scale(-1.0f64).over(m2)
    h := 2.5f64 / f64(steps)
    for step in 1usize..(steps + 1usize) {
        v1h := dynamics.kick(v1, a1, 0.5f64 * h)
        v2h := dynamics.kick(v2, a2, 0.5f64 * h)
        p1 = dynamics.drift(p1, v1h, h)
        p2 = dynamics.drift(p2, v2h, h)
        d := p2.subtract(p1)
        f1 = d.scale(k * (d.length() - rest_len) / d.length())
        a1 = f1.over(m1)
        a2 = f1.scale(-1.0f64).over(m2)
        v1 = dynamics.kick(v1h, a1, 0.5f64 * h)
        v2 = dynamics.kick(v2h, a2, 0.5f64 * h)
        print_str("two ")
        print_u64(u64(steps))
        print_str(" ")
        print_u64(u64(step))
        emit_vec(p1)
        emit_vec(v1)
        emit_vec(p2)
        emit_vec(v2)
        println()
    }
}

func main() -> i32 {
    emit_free()
    emit_accel()
    for steps in [64usize, 128usize, 256usize, 512usize] {
        emit_fixed(steps)
        emit_two(steps)
    }
    return 0i32
}
`

// buildGoWasmLibrary builds a Wasm library directly through the Go compiler
// packages (no self-hosted bootstrap required).
func buildGoWasmLibrary(t *testing.T, arch, level, src, out string) {
	t.Helper()
	triple := target.Wasm32
	if arch == "wasm64" {
		triple = target.Wasm64
	}
	files := []*source.File{{Name: "lib.kern", Bytes: []byte(src)}}
	prog := resolve.ResolveForTarget(files, level == "release", triple)
	if len(prog.Diags) > 0 {
		t.Fatalf("%s/%s resolve:\n%s", arch, level, render(prog.Diags))
	}
	if err := analysis.SelectWasmEntry(prog); err != nil {
		t.Fatalf("%s/%s select entry: %v", arch, level, err)
	}
	plain, ds := frontend.Lower(prog, nil, lower.Options{})
	if len(ds) > 0 {
		t.Fatalf("%s/%s lower:\n%s", arch, level, render(ds))
	}
	if err := opt.Run(plain, opt.Options{SkipProve: true}); err != nil {
		t.Fatalf("%s/%s opt pre: %v", arch, level, err)
	}
	mod, exports, ds, err := analysis.WasmLibrary(prog, plain)
	if err != nil || len(ds) > 0 {
		t.Fatalf("%s/%s wasm library: %v\n%s", arch, level, err, render(ds))
	}
	if err := opt.Run(mod, opt.ExecOptionsFor(level)); err != nil {
		t.Fatalf("%s/%s opt exec: %v", arch, level, err)
	}
	const stackBytes uint64 = 65536
	irText, errs := llvm.EmitWith(mod, llvm.Options{Wasm: true, Triple: triple, StackBytes: stackBytes, Release: level == "release"})
	if len(errs) > 0 {
		t.Fatalf("%s/%s llvm emit: %v", arch, level, errs)
	}
	ds, err = wasm.Build(irText, exports, wasm.Options{
		Triple:     triple,
		Opt:        level,
		StackBytes: stackBytes,
		Out:        out,
	})
	if err != nil || len(ds) > 0 {
		t.Fatalf("%s/%s wasm build: %v\n%s", arch, level, err, render(ds))
	}
}

// TestDynamicsWasm compiles std/dynamics kernels for wasm32 and wasm64 (debug
// and release) and verifies bit-exact IEEE-754 scalar kick/drift and analytic
// oscillator convergence in Node when available.
func TestDynamicsWasm(t *testing.T) {
	for _, arch := range []string{"wasm32", "wasm64"} {
		t.Run(arch, func(t *testing.T) {
			t.Parallel()
			node, engine := wasmTestTools(t, arch, wasmMemoryAPI)
			dir := t.TempDir()
			for _, level := range []string{"debug", "release"} {
				modPath := filepath.Join(dir, fmt.Sprintf("dynamics-%s-%s.wasm", arch, level))
				buildGoWasmLibrary(t, arch, level, dynamicsWasmLibrary, modPath)
				if !engine {
					continue
				}
				cmd := exec.CommandContext(t.Context(), node, "--input-type=module", "-", modPath, arch)
				cmd.Stdin = strings.NewReader("process.argv.splice(1, 1);\n" + dynamicsWasmHost)
				if out, err := cmd.CombinedOutput(); err != nil {
					t.Fatalf("%s/%s: %v\n%s", arch, level, err, out)
				}
			}
			if !engine {
				t.Skipf("%s debug and release built but not run without a compatible Node.js engine", arch)
			}
		})
	}
}

const dynamicsWasmLibrary = `module lib
import "std/dynamics"
import "std/geometry"
import "std/linalg"

contract { requires "dst addresses 3 aligned writable f64 slots" }
budget { allocations 0 }
func write_vec(dst: RawPtr[f64], v: geometry.Vec3) {
    unsafe {
        with buf := ptr_edit_seq(dst, 3usize) {
            buf[0usize] = v.x
            buf[1usize] = v.y
            buf[2usize] = v.z
        }
    }
}

extern "C" func dyn_kick(vx: f64, vy: f64, vz: f64, ax: f64, ay: f64, az: f64, s: f64, dst: RawPtr[f64]) {
    write_vec(dst, dynamics.kick(geometry.vec3(vx, vy, vz), geometry.vec3(ax, ay, az), s))
}

extern "C" func dyn_drift(px: f64, py: f64, pz: f64, vx: f64, vy: f64, vz: f64, s: f64, dst: RawPtr[f64]) {
    write_vec(dst, dynamics.drift(geometry.vec3(px, py, pz), geometry.vec3(vx, vy, vz), s))
}

// Returns peak position error over [0, 2.5] for the fixed-end 3D oscillator.
extern "C" func fixed_osc_peak_err(steps: u32) -> f64 {
    m := 2.5f64
    k := 100.0f64
    omega := sqrt(k / m)
    rest_len := 1.5f64
    u := geometry.vec3(3.0f64 / 13.0f64, -4.0f64 / 13.0f64, 12.0f64 / 13.0f64)
    anchor := geometry.vec3(0.5f64, -1.0f64, 0.25f64)
    u0 := 0.35f64
    v0s := -1.2f64
    p := anchor.add(u.scale(rest_len + u0))
    v := u.scale(v0s)
    d0 := p.subtract(anchor)
    a := d0.scale(-k * (d0.length() - rest_len) / (d0.length() * m))
    n := usize(steps)
    h := 2.5f64 / f64(n)
    var peak: f64 = 0.0f64
    for step in 1usize..(n + 1usize) {
        vh := dynamics.kick(v, a, 0.5f64 * h)
        p = dynamics.drift(p, vh, h)
        d := p.subtract(anchor)
        a = d.scale(-k * (d.length() - rest_len) / (d.length() * m))
        v = dynamics.kick(vh, a, 0.5f64 * h)
        t := f64(step) * h
        sc := linalg.sin_cos(omega * t)
        want_p := anchor.add(u.scale(rest_len + u0 * sc.cos + (v0s / omega) * sc.sin))
        err := p.subtract(want_p).length()
        if err > peak { peak = err }
    }
    return peak
}

// Writes [peak_pos1, peak_pos2, peak_momentum_drift] into dst[0..3].
contract { requires "dst addresses 3 aligned writable f64 slots" }
budget { allocations 0 }
func two_mass_raw(steps: u32, dst: RawPtr[f64]) {
    m1 := 1.5f64
    m2 := 3.5f64
    total_m := m1 + m2
    k := 42.0f64
    omega := sqrt(k * (1.0f64 / m1 + 1.0f64 / m2))
    rest_len := 2.0f64
    u := geometry.vec3(2.0f64 / 3.0f64, 1.0f64 / 3.0f64, -2.0f64 / 3.0f64)
    cm0 := geometry.vec3(-0.4f64, 1.2f64, 0.8f64)
    v_cm := geometry.vec3(0.7f64, -1.1f64, 0.4f64)
    e0 := 0.25f64
    vr0 := 0.9f64
    p1 := cm0.subtract(u.scale((m2 / total_m) * (rest_len + e0)))
    p2 := cm0.add(u.scale((m1 / total_m) * (rest_len + e0)))
    v1 := v_cm.subtract(u.scale((m2 / total_m) * vr0))
    v2 := v_cm.add(u.scale((m1 / total_m) * vr0))
    mom0 := v1.scale(m1).add(v2.scale(m2))
    d0 := p2.subtract(p1)
    f1 := d0.scale(k * (d0.length() - rest_len) / d0.length())
    a1 := f1.over(m1)
    a2 := f1.scale(-1.0f64).over(m2)
    n := usize(steps)
    h := 2.5f64 / f64(n)
    var pe1_max: f64 = 0.0f64
    var pe2_max: f64 = 0.0f64
    var mom_max: f64 = 0.0f64
    for step in 1usize..(n + 1usize) {
        v1h := dynamics.kick(v1, a1, 0.5f64 * h)
        v2h := dynamics.kick(v2, a2, 0.5f64 * h)
        p1 = dynamics.drift(p1, v1h, h)
        p2 = dynamics.drift(p2, v2h, h)
        d := p2.subtract(p1)
        f1 = d.scale(k * (d.length() - rest_len) / d.length())
        a1 = f1.over(m1)
        a2 = f1.scale(-1.0f64).over(m2)
        v1 = dynamics.kick(v1h, a1, 0.5f64 * h)
        v2 = dynamics.kick(v2h, a2, 0.5f64 * h)
        t := f64(step) * h
        sc := linalg.sin_cos(omega * t)
        want_ext := e0 * sc.cos + (vr0 / omega) * sc.sin
        want_cm := cm0.add(v_cm.scale(t))
        want_p1 := want_cm.subtract(u.scale((m2 / total_m) * (rest_len + want_ext)))
        want_p2 := want_cm.add(u.scale((m1 / total_m) * (rest_len + want_ext)))
        pe1 := p1.subtract(want_p1).length()
        pe2 := p2.subtract(want_p2).length()
        me := v1.scale(m1).add(v2.scale(m2)).subtract(mom0).length()
        if pe1 > pe1_max { pe1_max = pe1 }
        if pe2 > pe2_max { pe2_max = pe2 }
        if me > mom_max { mom_max = me }
    }
    write_vec(dst, geometry.vec3(pe1_max, pe2_max, mom_max))
}

extern "C" func two_mass_osc(steps: u32, dst: RawPtr[f64]) {
    two_mass_raw(steps, dst)
}
`

const dynamicsWasmHost = `
import assert from "node:assert/strict";
import {readFileSync} from "node:fs";
import {openLibrary} from "../examples/wasm64/host.mjs";

const [path, arch] = process.argv.slice(1);
const lib = openLibrary(readFileSync(path), {
  dyn_kick: ["f64", "f64", "f64", "f64", "f64", "f64", "f64", "usize"],
  dyn_drift: ["f64", "f64", "f64", "f64", "f64", "f64", "f64", "usize"],
  fixed_osc_peak_err: ["u32"],
  two_mass_osc: ["u32", "usize"],
}, arch, {
  dyn_kick: null,
  dyn_drift: null,
  fixed_osc_peak_err: "f64",
  two_mass_osc: null,
});

const outPtr = lib.reserve(64);
const readOut = () => {
  const bytes = lib.view(outPtr, 24, 8);
  return Array.from(new Float64Array(bytes.buffer, bytes.byteOffset, 3));
};
const f64Bits = x => {
  const buf = new ArrayBuffer(8);
  const dv = new DataView(buf);
  dv.setFloat64(0, x, true);
  return dv.getBigUint64(0, true);
};

// Exact IEEE-754 scalar kick & drift across finite, signed zero, NaN, Inf, overflow, underflow.
const cases = [
  [[-1.5, 2.25, 0.75], [0.5, -2.0, 4.5], 0.25],
  [[1/3, -7/11, 19/13], [-5/7, 2/9, -11/17], 1/60],
  [[-0.0, -0.0, 0.0], [-0.0, 0.0, -0.0], 1.0],
  [[1.0, Number.NaN, -2.0], [2.0, 3.0, 4.0], 0.5],
  [[1.0, 2.0, 3.0], [4.0, 5.0, 6.0], Number.NaN],
  [[1.0, Number.POSITIVE_INFINITY, 2.0], [Number.POSITIVE_INFINITY, Number.NEGATIVE_INFINITY, 0.0], 1.0],
  [[1.0, 2.0, 3.0], [Number.POSITIVE_INFINITY, Number.NEGATIVE_INFINITY, 0.0], 0.0],
  [[0.0, 0.0, 1.0], [1e308, -1e308, 0.0], 4.0],
  [[1.5, -2.5, 0.0], [1e-300, -1e-300, 1e-300], 1e-300],
];

for (const [base, rate, s] of cases) {
  for (const fn of ["dyn_kick", "dyn_drift"]) {
    lib.call(fn, base[0], base[1], base[2], rate[0], rate[1], rate[2], s, outPtr);
    const got = readOut();
    for (let i = 0; i < 3; i++) {
      const want = base[i] + rate[i] * s;
      if (Number.isNaN(want)) {
        assert.ok(Number.isNaN(got[i]), fn + " component " + i + " expected NaN, got " + got[i]);
      } else {
        assert.equal(f64Bits(got[i]), f64Bits(want), fn + " component " + i + " bit mismatch");
      }
    }
  }
}

// Fixed-end 3D oscillator step-halving convergence >= 3.8x.
const fixedErrs = [64, 128, 256, 512].map(n => lib.call("fixed_osc_peak_err", n));
for (let i = 0; i + 1 < fixedErrs.length; i++) {
  assert.ok(fixedErrs[i] / fixedErrs[i + 1] >= 3.8, "fixed oscillator ratio " + (fixedErrs[i] / fixedErrs[i + 1]));
}

// Two-free-masses 3D oscillator step-halving convergence >= 3.8x and momentum conservation.
const twoErrs = [64, 128, 256, 512].map(n => {
  lib.call("two_mass_osc", n, outPtr);
  return readOut();
});
for (let i = 0; i + 1 < twoErrs.length; i++) {
  assert.ok(twoErrs[i][0] / twoErrs[i + 1][0] >= 3.8, "two mass p1 ratio");
  assert.ok(twoErrs[i][1] / twoErrs[i + 1][1] >= 3.8, "two mass p2 ratio");
}
assert.ok(twoErrs[3][2] < 1e-12, "two mass momentum drift " + twoErrs[3][2]);
`
