package tests

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"math/rand"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/dshills/kern/compiler/check"
	"github.com/dshills/kern/compiler/diag"
	"github.com/dshills/kern/compiler/interp"
	"github.com/dshills/kern/compiler/lower"
	"github.com/dshills/kern/compiler/opt"
	"github.com/dshills/kern/compiler/resolve"
	"github.com/dshills/kern/compiler/source"
)

// Resolve the compiler before clearing PATH. A passing run must be possible
// without Clang, a linker, a Go installation or a fallback executable.
func interpretSource(t *testing.T, bin, dir string, status int, args ...string) ([]byte, []byte) {
	t.Helper()
	root, err := filepath.Abs("..")
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, bin, append([]string{"run", "--engine=interp"}, args...)...)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), "PATH=", "KERN_ROOT="+root, "KERN_STACK_BYTES=", "KERN_BACKTRACE=0", "KERN_ALLOC_REPORT=0")
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	err = cmd.Run()
	if cmd.ProcessState == nil || cmd.ProcessState.ExitCode() != status {
		t.Fatalf("%v: %v, want exit %d; stdout %.450q, stderr %.450q", args, err, status, stdout.Bytes(), stderr.Bytes())
	}
	return stdout.Bytes(), stderr.Bytes()
}

func referenceExecution(t *testing.T, path, level string, files []*source.File, bare, hooks bool) (int, []byte, []byte) {
	t.Helper()
	prog := resolve.ResolveFor(files, level == "release")
	if ds := check.Check(prog); len(ds) > 0 {
		t.Fatal(ds)
	}
	mod, ds := lower.Lower(prog)
	if len(ds) > 0 {
		t.Fatal(ds)
	}
	if err := opt.Run(mod, opt.ExecOptionsFor(level)); err != nil {
		t.Fatal(err)
	}
	var out, errs bytes.Buffer
	oracle := interp.New(mod, path, &out, &errs)
	oracle.Freestanding = bare
	oracle.TestHooks = hooks
	status := oracle.Run()

	return status, out.Bytes(), errs.Bytes()
}

// The inventory is explicit. Rejecting a previously supported fixture must
// fail this test even if both optimization levels reject it the same way.
func TestSelfhostInterpreter(t *testing.T) {
	bin := frontBinary(t)
	for group, names := range map[string]string{
		"run": `
        arena_alloc_with arena_alloc_with_ctx arenain_poolin arith_forms
        assign_destroys_previous bitcount box_new_with box_new_with_ctx box_try_new
        box_try_new_oom capability_basic closure_basic const_array const_owners
        destruction_order eq_glue exit_code exit_runs_no_destructors expect_true
        field_slots for_binding_copy for_binding_edit for_cursor for_cursor_nested
        for_index for_nested_sequence held_values hello iface_static_call in_alloc_with
        inline_const_order inlined_params io_line_scan load_order map_in
        map_rebuild_small map_reserve map_try map_try_oom match_accessor_field
        match_binding_edit match_binding_free match_owned_payload match_replace_owned
        match_try_owned match_try_variable out_destructor out_paths out_result out_scalar
        out_struct out_whole_then_err packed pool_alloc_with pool_alloc_with_ctx
        pool_alloc_with_ctx_oom pool_alloc_with_oom pool_handles pool_slots poolin_get2
        projection_targets prove_forms prove_forms_not rand_rng raw_ptr raw_take
        regex_cost regex_groups regex_match regex_noalloc regex_syntax scope_exits
        short_circuit simd_and simd_mul simd_or simd_shuffle simd_sub simd_xor
        static_func_value std_json std_map std_map_borrow std_map_remove_borrow
        std_process_first_err std_str std_str_format std_utf8 store_order str_edges
        str_word_scan string_escapes string_try string_try_oom swap_at temp_member_drop
        temp_receiver_drop try_in_arguments two_phase_edit variant_by_expected_type
        vec_extend vec_remove_prefix vec_reserved_append vec_resize vec_try vec_try_oom
        vec_try_size vecin_budget vecin_edges vecin_exhaust vecin_guard vecin_system
        where_method word_sum wrapping `,
		"trap": `
        arena_foreign_bounds bounds bounds_const_guard bounds_const_guard_ok bounds_guard
        bounds_guard_ok bounds_ok box_new_with_trap boxin_released boxin_released_ok
        conversion conversion_ok destructor_traps disjoint disjoint_ok div_zero
        div_zero_ok div_zero_rem div_zero_signed expect_false explicit explicit_ok
        generation generation_ok identity identity_ok inlined_bounds inlined_bounds_ok
        load_order_bounds load_order_bounds_ok map_value_at_past map_value_at_vacant
        map_with_bits_over map_with_bits_zero oom oom_ok oom_vec_grow overflow
        overflow_add_signed overflow_min_div overflow_min_rem overflow_mul overflow_neg
        overflow_ok overflow_sub pool_alloc_with_stale pool_foreign_bounds
        pool_free_reused pool_get2_first_vacant pool_get2_same_vacant
        pool_get2_second_stale pool_get_freed pool_slot_retired poolin_get2_same
        poolin_get2_stale poolin_stale rand_below_zero rand_below_zero_ok
        rand_from_state_zero regex_noalloc_control release_not_on_trap shift shift_ok
        shift_signed_out shift_signed_out_ok simd_shuffle_bounds stack stack_big_frame
        stack_big_frame_ok stack_ok store_order_bounds store_order_bounds_ok
        swap_at_bounds swap_at_bounds_ok sysalloc_checked_ok sysalloc_free_twice
        sysalloc_free_unallocated sysalloc_free_wrong_align sysalloc_free_wrong_size
        sysalloc_obligation sysalloc_realloc_wrong_size time_overflow time_overflow_ok
        vacant vacant_ok vec_remove_prefix_bounds vecin_bounds vecin_bounds_ok `,
		"freestanding": `
        hello stack trap_bounds `,
	} {
		for _, name := range strings.Fields(names) {
			t.Run(group+"/"+name, func(t *testing.T) {
				path := filepath.Join(group, name+".kern")
				entry, files := loadFixture(t, path)
				h := parseHeader(t, entry)
				for _, level := range nativeLevels(h) {
					status, stdout, stderr := referenceExecution(t, path, level, files, group == "freestanding", h.testHooks)
					if h.expect == "trap" {
						if status != 134 || parseTrap(t, string(stderr)).Trap.Kind != h.code {
							t.Fatalf("expected %s trap, got %d: %s", h.code, status, string(stderr))
						}
					} else {
						want, err := os.ReadFile(expectedOutput(path, name))
						if err != nil || !bytes.Equal(stdout, want) {
							t.Fatalf("reference output %q, want %q: %v", stdout, want, err)
						}
					}
					args := []string{"--opt=" + level}
					if h.testHooks {
						args = append(args, "--test-hooks")
					}
					if group == "freestanding" {
						args = append(args, "--env=freestanding")
					}
					got, record := interpretSource(t, bin, ".", status, append(args, path)...)
					if !bytes.Equal(got, stdout) || !bytes.Equal(record, stderr) {
						t.Fatalf("%s got stdout %.250q, stderr %.350q; want %.250q and %.350q", level, got, record, stdout, stderr)
					}
				}
			})
		}
	}
}

func TestSelfhostInterpreterDriver(t *testing.T) {
	bin := frontBinary(t)
	dir, write, _ := selfhostJSONProject(t)
	write("kern.mod", `{"entry":"app.kern"}`)
	write("app.kern", `module app
import "std/io"
func main() -> i32 {
    args := io.args()
    print_u64(u64(args.len()))
    print_str(args.get(1usize).as_view())
    print_str(args.get(2usize).as_view())
    return -1i32
}
`)
	out, errs := interpretSource(t, bin, dir, 255, "--", "a b", "--help")
	if string(out) != "3a b--help" || len(errs) != 0 {
		t.Fatalf("arguments: %q %q", out, errs)
	}
	write("app.kern", `module app
import "std/time"
func clock() { print_u64(time.wall_nanos()) }
func main() { print_str("must not run"); clock() }
`)
	for _, args := range [][]string{nil, {"--engine=native"}, {"--backtrace"}, {"--env=freestanding"}} {
		out, errs = interpretSource(t, bin, dir, 2, args...)
		var response diag.Response
		want := "CLI_INVALID_FLAGS"
		if len(args) == 1 && args[0] == "--env=freestanding" {
			want = "ENV_HOSTED_ONLY"
		}
		if json.Unmarshal(out, &response) != nil || len(response.Diagnostics) != 1 || string(response.Diagnostics[0].Code) != want || len(errs) != 0 {
			t.Fatalf("expected %s before execution for %q, got %q %q", want, args, out, errs)
		}
	}
	write("app.kern", `module app
import "std/time"
func unused() { print_u64(time.wall_nanos()) }
func main() { print_str("ok") }
`)
	out, errs = interpretSource(t, bin, dir, 0)
	if string(out) != "ok" || len(errs) != 0 {
		t.Fatalf("dead code blocked execution: %q %q", out, errs)
	}
	out, errs = interpretSource(t, bin, dir, 2, "--test-hooks", "--opt=release")
	var response diag.Response
	if json.Unmarshal(out, &response) != nil || len(response.Diagnostics) != 1 || string(response.Diagnostics[0].Code) != "CLI_INVALID_FLAGS" || len(errs) != 0 {
		t.Fatalf("release accepted allocation hooks: %q %q", out, errs)
	}

	write("app.kern", `module app
func probe() -> Result[(), AllocErr] {
    b := Box[u64].try_new(7u64)?
    return Ok(())
}
func main() {
    testing.require_hooks()
    testing.fail_next_alloc()
    for i in 0usize..2usize {
        match probe() {
            Ok(v) => print_str("ok")
            Err(e) => print_str("failed")
        }
    }
}
`)
	out, errs = interpretSource(t, bin, dir, 134)
	if len(out) != 0 || parseTrap(t, string(errs)).Trap.Kind != "explicit" {
		t.Fatalf("hooks enabled without opt-in: %q %q", out, errs)
	}
	out, errs = interpretSource(t, bin, dir, 0, "--test-hooks")
	if string(out) != "failedok" || len(errs) != 0 {
		t.Fatalf("hook must fail exactly one allocation: %q %q", out, errs)
	}

	// A failed realloc must preserve the old block. Exercise overlapping
	// copies in both directions, then a successful realloc of that block.
	write("app.kern", `module app
contract { requires "the five words fit in each allocation" }
func main() {
    a := SystemAllocator.new()
    unsafe {
        match a.alloc_zeroed(64usize, 64usize) {
            Ok(p) => {
                w := ptr_cast[u64, u8](p)
                ptr_store(w, 1u64)
                ptr_store(ptr_offset(w, 1isize), 2u64)
                ptr_store(ptr_offset(w, 2isize), 3u64)
                ptr_store(ptr_offset(w, 3isize), 4u64)
                ptr_copy(ptr_offset(w, 1isize), w, 4usize)
                testing.fail_next_alloc()
                match a.realloc(p, 64usize, 128usize, 64usize) {
                    Ok(q) => { a.free(q, 128usize, 64usize); return }
                    Err(e) => {}
                }
                ptr_copy(w, ptr_offset(w, 1isize), 3usize)
                match a.realloc(p, 64usize, 128usize, 64usize) {
                    Ok(q) => {
                        expect(ptr_addr(q) % 64usize == 0usize)
                        r := ptr_cast[u64, u8](q)
                        for i in 0isize..6isize { print_u64(ptr_load(ptr_offset(r, i))) }
                        a.free(q, 128usize, 64usize)
                    }
                    Err(e) => { a.free(p, 64usize, 64usize) }
                }
            }
            Err(e) => {}
        }
    }
}
`)
	out, errs = interpretSource(t, bin, dir, 0, "--test-hooks")
	if string(out) != "123340" || len(errs) != 0 {
		t.Fatalf("overlap and realloc: %q %q", out, errs)
	}

	// Reserve 600 MiB cumulatively, with just two 1 MiB buffers live.
	// Returned storage must survive its frame, then be reclaimed on drop.
	write("app.kern", `module app
func make_values(n: u64) -> Vec[u64] {
    values := Vec[u64].new()
    values.reserve(131072usize)
    values.push(n)
    return values
}
func main() {
    total := 0u64
    for i in 0u64..300u64 {
        a := make_values(i)
        b := make_values(i + 1u64)
        total = total + a.as_view()[0usize] + b.as_view()[0usize]
    }
    print_u64(total)
}
`)
	for _, level := range []string{"debug", "release"} {
		out, errs = interpretSource(t, bin, dir, 0, "--stack-bytes=65536", "--opt="+level)
		if string(out) != "90000" || len(errs) != 0 {
			t.Fatalf("%s returned vectors: %q %q", level, out, errs)
		}
	}
}

func TestSelfhostInterpreterArithmetic(t *testing.T) {
	bin := frontBinary(t)
	dir := t.TempDir()
	const path = "arithmetic.kern"
	for seed := int64(0); seed < 48; seed++ {
		t.Run(fmt.Sprintf("seed%d", seed), func(t *testing.T) {
			src := []byte(genArith(rand.New(rand.NewSource(seed))))
			if err := os.WriteFile(filepath.Join(dir, path), src, 0600); err != nil {
				t.Fatal(err)
			}
			files := []*source.File{{Name: path, Bytes: src}}
			for _, level := range []string{"debug", "release"} {
				code, stdout, stderr := referenceExecution(t, path, level, files, false, false)
				got, record := interpretSource(t, bin, dir, code, "--opt="+level, path)
				if !bytes.Equal(got, stdout) || !bytes.Equal(record, stderr) {
					t.Fatalf("%s got %q %q, want %q %q for %s", level, got, record, stdout, stderr, src)
				}
			}
		})
	}
}
