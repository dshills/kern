package tests

import (
	"bytes"
	"compress/gzip"
	"context"
	"encoding/json"
	"fmt"
	"io"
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
	return interpretWithPath(t, bin, dir, "", status, args...)
}

// Only fixtures that launch other programs receive a search path.
// None of these programs can build a Kern executable.
func guestUtilities(t *testing.T, name string) string {
	t.Helper()
	switch name {
	case "signal_basics", "signal_children", "std_process_output", "std_process_output_faults", "std_process_threads", "std_timeouts_output",
		"process_child_id", "io_pipe_streams", "std_process_env", "std_process_pipes", "std_process_run", "std_timeouts_pipe", "std_timeouts_wait":
	default:
		return ""
	}
	dir := t.TempDir()
	for _, tool := range []string{"sh", "cat", "printf", "sleep", "true", "head", "ls"} {
		target, err := exec.LookPath(tool)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(target, filepath.Join(dir, tool)); err != nil {
			t.Fatal(err)
		}
	}
	return dir
}

func interpretWithPath(t *testing.T, bin, dir, path string, status int, args ...string) ([]byte, []byte) {
	t.Helper()
	return interpretEnv(t, bin, dir, path, "0", status, args...)
}

func interpretEnv(t *testing.T, bin, dir, path, trace string, status int, args ...string) ([]byte, []byte) {
	t.Helper()
	root, err := filepath.Abs("..")
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, bin, append([]string{"run", "--engine=interp"}, args...)...)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), "PATH="+path, "KERN_ROOT="+root, "KERN_STACK_BYTES=", "KERN_BACKTRACE="+trace, "KERN_ALLOC_REPORT=0")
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
        assign_destroys_previous atomic_in_vec atomic_widths bitcount box_new_with
        box_new_with_ctx box_try_new box_try_new_oom capability_basic capability_stdlib
        closure_basic const_array const_globals const_owners consts containers
        destruction_order eq_glue exit_code exit_runs_no_destructors expect_true
        field_slots float_text float_text_long for_binding_copy for_binding_edit
        for_cursor for_cursor_nested for_index for_nested_sequence generic_func_value
        held_values hello iface_static_call in_alloc_with inline_const_order
        inlined_params io_buffered io_file io_line_scan io_linebuf io_lock_opens io_paths
        io_pipe_streams io_reader_count io_tree io_writer_count json_float large_aggregates load_order map_in map_in_diff
        map_order_kept map_rebuild_small map_reserve map_swar_edges map_try map_try_oom
        match_accessor_field match_binding_edit match_binding_free match_owned_payload
        match_replace_owned match_try_owned match_try_variable mem_map_file
        mem_map_shared mem_pages net_addrs net_descriptors net_options net_poller
        net_poller_many net_scopes net_timeouts net_udp out_destructor out_paths
        out_result out_scalar out_struct out_whole_then_err packed pool_alloc_with
        pool_alloc_with_ctx pool_alloc_with_ctx_oom pool_alloc_with_oom pool_handles
        pool_slots poolin_get2 process_child_id projection_targets prove_forms
        prove_forms_not rand_os rand_os_fails rand_rng raw_ptr raw_take regex_cost
        regex_groups regex_match regex_noalloc regex_syntax release_accessor
        runtime_try_new runtime_try_new_oom scope_exits scope_spawn_alloc_fails
        scoped_edit scoped_nested scoped_sum short_circuit simd_add simd_and simd_mul
        simd_or simd_reduce_add simd_shuffle simd_sub simd_xor spawn_alloc_fails
        spawn_fail_drop sqrt static_func_value std_dirs std_io std_io_streams std_json
        std_map std_map_borrow std_map_remove_borrow std_process_env
        std_process_first_err std_process_output std_process_output_faults
        std_process_pipes std_process_raw std_process_run std_process_threads std_str
        std_str_format std_time std_timeouts_output std_timeouts_pipe std_timeouts_wait
        std_utf8 store_order str_edges str_word_scan string_escapes string_sso string_try
        string_try_oom swap_at sync_basics sync_bounds_ok temp_member_drop
        temp_receiver_drop thread_queries tls try_in_arguments two_phase_edit
        variant_by_expected_type vec_extend vec_remove_prefix vec_reserved_append
        vec_resize vec_try vec_try_oom vec_try_size vecin_budget vecin_edges
        vecin_exhaust vecin_guard vecin_system where_method word_sum wrapping `,
		"trap": `
        arena_foreign_bounds bounds bounds_const_guard bounds_const_guard_ok bounds_guard
        bounds_guard_ok bounds_ok box_new_with_trap boxin_released boxin_released_ok
        condvar_mismatch condvar_mismatch_ok condvar_wait_ns_mismatch
        condvar_wait_ns_mismatch_ok conversion conversion_ok destructor_traps disjoint
        disjoint_ok div_zero div_zero_ok div_zero_rem div_zero_signed expect_false
        explicit explicit_ok generation generation_ok handler_nested handler_nested_ok
        handler_overflow handler_overflow_ok handler_previous identity identity_ok
        inlined_bounds inlined_bounds_ok load_order_bounds load_order_bounds_ok
        map_value_at_past map_value_at_vacant map_with_bits_over map_with_bits_zero
        mem_map_readonly_mut mem_map_readonly_ok mutex_recursive mutex_recursive_ok oom
        oom_condvar_new oom_mutex_new oom_ok oom_scope oom_shared_new oom_vec_grow
        overflow overflow_add_signed overflow_min_div overflow_min_rem overflow_mul
        overflow_neg overflow_ok overflow_sub pool_alloc_with_stale pool_foreign_bounds
        pool_free_reused pool_get2_first_vacant pool_get2_same_vacant
        pool_get2_second_stale pool_get_freed pool_slot_retired poolin_get2_same
        poolin_get2_stale poolin_stale rand_below_zero rand_below_zero_ok
        rand_from_state_zero rand_u64_source_fails rand_u64_source_ok
        regex_noalloc_control release_not_on_trap shared_overflow shift shift_ok
        shift_signed_out shift_signed_out_ok simd_shuffle_bounds stack stack_big_frame
        stack_big_frame_ok stack_ok store_order_bounds store_order_bounds_ok
        swap_at_bounds swap_at_bounds_ok sync_channel_zero_capacity
        sync_waitgroup_add_overflow sync_waitgroup_done_below_zero sysalloc_checked_ok
        sysalloc_free_twice sysalloc_free_unallocated sysalloc_free_wrong_align
        sysalloc_free_wrong_size sysalloc_obligation sysalloc_realloc_wrong_size
        time_overflow time_overflow_ok vacant vacant_ok vec_remove_prefix_bounds
        vecin_bounds vecin_bounds_ok `,
		"freestanding": `
        atomic clock containers double_free float float_text hello hosted_only_ok
        map_in mmio rand_rng realloc_freed regex stack trap_bounds try_alloc vecin `,
	} {
		for _, name := range strings.Fields(names) {
			t.Run(group+"/"+name, func(t *testing.T) {
				path := filepath.Join(group, name+".kern")
				entry, files := loadFixture(t, path)
				h := parseHeader(t, entry)
				tools := guestUtilities(t, name)
				for _, level := range nativeLevels(h) {
					status, stdout, stderr := referenceExecution(t, path, level, files, group == "freestanding", h.testHooks)
					if h.expect == "trap" && h.noRecord {
						if status != 134 || len(stderr) != 0 {
							t.Fatalf("custom handler: status %d, stderr %q", status, stderr)
						}
					} else if h.expect == "trap" {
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
					got, record := interpretWithPath(t, bin, ".", tools, status, append(args, path)...)
					if !bytes.Equal(got, stdout) || !bytes.Equal(record, stderr) {
						t.Fatalf("%s got stdout %.250q, stderr %.350q; want %.250q and %.350q", level, got, record, stdout, stderr)
					}
				}
			})
		}
	}
}

// Signals are process-wide. Run each fixture in a separate process to
// keep its dispositions independent of the Go test runner.
func TestSelfhostInterpreterSignals(t *testing.T) {
	bin := frontBinary(t)
	for _, name := range []string{
		"run/signal_basics", "run/signal_children",
		"trap/signal_ignore_held", "trap/signal_ignore_held_ok",
		"trap/signal_second_catch", "trap/signal_second_catch_ok",
	} {
		t.Run(name, func(t *testing.T) {
			path := name + ".kern"
			entry, _ := loadFixture(t, path)
			h := parseHeader(t, entry)
			tools := guestUtilities(t, filepath.Base(name))
			for _, level := range []string{"debug", "release"} {
				args := []string{"--opt=" + level, path}
				if h.expect == "trap" {
					out, errs := interpretWithPath(t, bin, ".", tools, 134, args...)
					if len(out) != 0 || parseTrap(t, string(errs)).Trap.Kind != h.code {
						t.Fatalf("%s: got %q %q, want %s", level, out, errs, h.code)
					}
					continue
				}
				want, err := os.ReadFile(expectedOutput(path, filepath.Base(name)))
				if err != nil {
					t.Fatal(err)
				}
				out, errs := interpretWithPath(t, bin, ".", tools, 0, args...)
				if !bytes.Equal(out, want) || len(errs) != 0 {
					t.Fatalf("%s: got %q %q, want %q", level, out, errs, want)
				}
			}
		})
	}

	// Only the sleeping worker can wake this wait. Its User2 bit (32)
	// must survive the I/O bridge without descriptor translation.
	dir, write, _ := selfhostJSONProject(t)
	write("wait.kern", `module app
import "std/io"
import "std/signal"
import "std/time"
func send() -> u64 {
    time.sleep(time.millis(10u64))
    signal.raise(signal.Signal.User2)
    return 42u64
}
func main() {
    expect(signal.signal_fd() < 0i32)
    sigs := signal.catch(signal.Signal.User2)
    key := signal.signal_fd()
    expect(key >= 0i32 && io.io_close(key) < 0i32 && signal.signal_fd() == key)
    match thread.spawn(send) {
        Ok(w) => {
            match sigs.wait() {
                User2 => print_u64(w.join())
                _ => trap()
            }
        }
        Err(e) => trap()
    }
}
`)
	for _, level := range []string{"debug", "release"} {
		out, errs := interpretSource(t, bin, dir, 0, "--opt="+level, "wait.kern")
		if string(out) != "42" || len(errs) != 0 {
			t.Fatalf("%s: got %q %q", level, out, errs)
		}
	}
}

// Compare concurrency fixtures against the checked-in answers. Guest worker
// schedules need not match the Go interpreter or the native runtime.
func TestSelfhostInterpreterWorkers(t *testing.T) {
	bin := frontBinary(t)
	const fixtures = `
        atomic_counter atomic_snapshot condvar_handoff io_lock io_lock_range
        litmus/message_passing litmus/store_buffering mutex_counter mutex_parked
        net_poller_threads net_sockets_move net_tcp_echo net_unix net_unix_dgram
        net_write_timeout owners_across_threads regex_shared scoped_handles scoped_handles_moved
        shared_handoff signal_interrupts signal_poller signal_poller_wakes
        sync_channel_pool sync_timeouts sync_types thread_detach_stress
        thread_detached_result yield_spin`
	for _, name := range strings.Fields(fixtures) {
		t.Run(name, func(t *testing.T) {
			path := filepath.Join("concurrency", name+".kern")
			want, err := os.ReadFile(expectedOutput(path, filepath.Base(name)))
			if err != nil {
				t.Fatal(err)
			}
			for _, level := range []string{"debug", "release"} {
				out, errs := interpretSource(t, bin, ".", 0, "--opt="+level, path)
				if !bytes.Equal(out, want) || len(errs) != 0 {
					t.Fatalf("%s: got %.300q, stderr %.200q, want %.300q", level, out, errs, want)
				}
			}
		})
	}

	dir, write, _ := selfhostJSONProject(t)
	write("kern.mod", `{"entry":"app.kern"}`)
	// The waiter spins without yielding. Its parent must still get to set
	// the flag. A nested worker starts from the thread-local initializer.
	write("app.kern", `module app
thread_local data: u64 = 10u64
func leaf() -> u64 { data = data + 1u64; return data }
func waiter(flag: view[Atomic[u32]]) -> u64 {
    data = 20u64
    while flag.load(acquire) == 0u32 {}
    match thread.spawn(leaf) {
        Ok(h) => { child := h.join(); return data + child }
        Err(e) => trap()
    }
    return 0u64
}
func run(flag: view[Atomic[u32]]) -> Result[u64, SpawnErr] {
    with scope := thread.scope() {
        w := scope.spawn(waiter, flag)?
        flag.store(1u32, release)
        return Ok(w.get())
    }
}
func main() {
    data = 40u64
    flag := Atomic[u32].new(0u32)
    match run(flag) {
        Ok(n) => print_u64(n + data)
        Err(e) => trap()
    }
}
`)
	for _, level := range []string{"debug", "release"} {
		out, errs := interpretSource(t, bin, dir, 0, "--opt="+level)
		if string(out) != "71" || len(errs) != 0 {
			t.Fatalf("%s nested workers: %q %q", level, out, errs)
		}
	}

	// The first joined worker leaves a reusable slot. Its successor still
	// has a fresh ID and a trap in that worker must end the entire program.
	write("app.kern", `module app
func work(fail: bool) -> u64 {
    if fail { trap() }
    return thread.current_id()
}
func run() -> Result[u64, SpawnErr] {
    first := thread.spawn(work, false)?
    print_u64(first.join())
    second := thread.spawn(work, true)?
    return Ok(second.join())
}
func main() { r := run(); print_str("unreachable") }
`)
	for _, level := range []string{"debug", "release"} {
		out, errs := interpretSource(t, bin, dir, 134, "--opt="+level)
		tr := parseTrap(t, string(errs)).Trap
		if string(out) != "1" || tr.Kind != "explicit" || tr.Line != 3 || tr.Thread != 2 {
			t.Fatalf("%s worker trap: %q %q", level, out, errs)
		}
	}
}

func TestSelfhostInterpreterSynchronization(t *testing.T) {
	bin := frontBinary(t)
	dir, write, _ := selfhostJSONProject(t)
	write("kern.mod", `{"entry":"app.kern"}`)
	// A guard in scope is insufficient if another alias already unlocked it.
	for _, wait := range []string{"cv.wait(g)", "woken := cv.wait_ns(g, 0u64)"} {
		write("app.kern", `module app
func main() {
    a := Shared[Mutex[u64]].new(Mutex[u64].new(1u64))
    b := a.clone()
    cv := Condvar.new()
    with g := a.get().lock() {
        b.get().unlock()
        `+wait+`
    }
}
`)
		for _, level := range []string{"debug", "release"} {
			out, errs := interpretSource(t, bin, dir, 134, "--opt="+level)
			if len(out) != 0 || parseTrap(t, string(errs)).Trap.Kind != "explicit" {
				t.Fatalf("%s %s after unlock: %q %q", level, wait, out, errs)
			}
		}
	}
	// Both calls allocate their mutex at the same guest address. A condition
	// variable binds to the object, not the storage recycled after its drop.
	write("app.kern", `module app
func once(cv: view[Condvar]) {
    m := Mutex[u64].new(0u64)
    with g := m.lock() {
        if !cv.wait_ns(g, 0u64) { print_str("timeout") }
    }
}
func main() {
    cv := Condvar.new()
    once(cv)
    once(cv)
}
`)
	for _, level := range []string{"debug", "release"} {
		out, errs := interpretSource(t, bin, dir, 134, "--opt="+level)
		if string(out) != "timeout" || parseTrap(t, string(errs)).Trap.Kind != "explicit" {
			t.Fatalf("%s recycled mutex: %q %q", level, out, errs)
		}
	}
	write("app.kern", `module app
struct Ticket nocopy { id: u64 }
impl Ticket {
    destructor(edit self) { print_u64(self.id) }
}
func main() {
    with owner := Shared[Mutex[Ticket]].new(Mutex[Ticket].new(Ticket { id: 3u64 })) {
        with other := owner.clone() {
            with g := other.get().lock() { g.id = g.id + 1u64 }
        }
        print_str("last")
    }
    print_str("done")
}
`)
	for _, level := range []string{"debug", "release"} {
		out, errs := interpretSource(t, bin, dir, 0, "--opt="+level)
		if string(out) != "last4done" || len(errs) != 0 {
			t.Fatalf("%s nested handle destruction: %q %q", level, out, errs)
		}
	}
}

func TestSelfhostInterpreterAssembly(t *testing.T) {
	bin := frontBinary(t)
	dir, write, _ := selfhostJSONProject(t)
	// Native execution prints a line. Interpreters must trap at the
	// template instead, with the usual span and handler behavior.
	path := filepath.Join("run", "asm_nop.kern")
	_, files := loadFixture(t, path)
	write("branch.kern", `module app
contract { requires "the target accepts nop" }
func maybe(run: bool) {
    if run { unsafe { asm("nop") } }
    print_str("skipped ")
}
func main() { maybe(false); maybe(true); print_str("unreachable") }
`)
	write("handler.kern", `module app
func report(info: view[TrapInfo]) {
    match info.kind {
        explicit => print_str("explicit")
        _ => print_str("wrong kind")
    }
}
contract { requires "the target accepts nop" }
func main() {
    previous := trap.set_handler(report)
    unsafe { asm("nop") }
}
`)
	for _, level := range []string{"debug", "release"} {
		opt := "--opt=" + level
		status, stdout, want := referenceExecution(t, path, level, files, false, false)
		out, errs := interpretSource(t, bin, ".", 134, opt, path)
		if status != 134 || len(stdout) != 0 || len(out) != 0 || !bytes.Equal(errs, want) || parseTrap(t, string(errs)).Trap.Kind != "explicit" {
			t.Fatalf("%s assembly: got %q %q, reference %d %q %q", level, out, errs, status, stdout, want)
		}
		out, errs = interpretSource(t, bin, dir, 134, opt, "branch.kern")
		tr := parseTrap(t, string(errs)).Trap
		if string(out) != "skipped " || tr.Kind != "explicit" || tr.Line != 4 {
			t.Fatalf("%s conditional assembly: got %q %q", level, out, errs)
		}
		out, errs = interpretEnv(t, bin, dir, "", "1", 134, opt, "handler.kern")
		if string(out) != "explicit" || len(errs) != 0 {
			t.Fatalf("%s assembly handler: got %q %q", level, out, errs)
		}
	}
}

func TestSelfhostInterpreterImportedCalls(t *testing.T) {
	bin := frontBinary(t)
	dir, write, _ := selfhostJSONProject(t)
	const decl = `module app
extern "C" func getpid() -> i32
func invoke(f: func() -> i32) -> i32 { return f() }
contract { ensures "process id" }
`
	for _, tc := range []struct{ name, body string }{
		{"direct", "return getpid()"},
		{"indirect", "return invoke(getpid)"},
		{"worker", "match thread.spawn(getpid) { Ok(t) => { return t.join() }; Err(e) => { return 1i32 } }"},
		{"scoped", "with s := thread.scope() { match s.spawn(getpid) { Ok(j) => { return j.get() }; Err(e) => { return 1i32 } } }"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			src := decl + "func main() -> i32 { print_str(\"before\"); unsafe { " + tc.body + " } }\n"
			write("app.kern", src)
			files := []*source.File{{Name: "app.kern", Bytes: []byte(src)}}
			for _, level := range []string{"debug", "release"} {
				status, stdout, want := referenceExecution(t, "app.kern", level, files, false, false)
				out, errs := interpretSource(t, bin, dir, 134, "--opt="+level, "app.kern")
				if status != 134 || string(stdout) != "before" || !bytes.Equal(out, stdout) ||
					!bytes.Equal(errs, want) || parseTrap(t, string(errs)).Trap.Kind != "explicit" {
					t.Fatalf("%s: got %q %q, reference %d %q %q", level, out, errs, status, stdout, want)
				}
			}
		})
	}
}

func TestSelfhostInterpreterExamples(t *testing.T) {
	bin := frontBinary(t)
	// gate skips a branch containing an imported call. klisp needs its
	// own recursion limit to fire before the default guest stack runs out.
	for _, name := range []string{"gate", "klisp"} {
		dir := filepath.Join("..", "examples", name)
		want, err := os.ReadFile(filepath.Join(dir, name+".out"))
		if err != nil {
			t.Fatal(err)
		}
		for _, level := range []string{"debug", "release"} {
			t.Run(name+"/"+level, func(t *testing.T) {
				out, errs := interpretSource(t, bin, dir, 0, "--opt="+level)
				if !bytes.Equal(out, want) || len(errs) != 0 {
					t.Fatalf("got %.300q %.300q, want %.300q", out, errs, want)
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
extern "C" func c_increment(x: i8) -> i8
contract { requires "the companion accepts any i8" }
func clock() { print_u64(time.wall_nanos()); unsafe { n := c_increment(1i8) } }
func main() { print_str("before "); clock() }
`)
	for _, args := range [][]string{nil, {"--backtrace"}} {
		out, errs = interpretEnv(t, bin, dir, "", "", 134, args...)
		tr := parseTrap(t, string(errs)).Trap
		if !bytes.HasPrefix(out, []byte("before ")) || tr.Kind != "explicit" || tr.Line != 5 {
			t.Fatalf("expected trap at foreign call for %q, got %q %q", args, out, errs)
		}
		if len(args) != 0 {
			rec, _ := parseBacktrace(t, string(errs))
			if !strings.HasSuffix(functions(rec), "app.main") {
				t.Fatalf("missing caller: %q", errs)
			}
		}
	}
	for _, args := range [][]string{{"--engine=native"}, {"--env=freestanding"}} {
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
contract { requires "the target accepts nop" }
func unused() { unsafe { asm("nop") } }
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

func TestSelfhostInterpreterStreams(t *testing.T) {
	bin := frontBinary(t)
	dir, write, _ := selfhostJSONProject(t)
	write("kern.mod", `{"entry":"app.kern"}`)
	write("app.kern", `module app
import "std/io"
import "std/process"
func main() -> i32 {
    bad := 0i32 - process.proc_errno(2u8)
    expect(io.io_close(1i32) == bad)
    expect(io.io_close(3i32) == bad)
    expect(process.proc_pid(1i64) == 0u32)
    print_str("start")
    match io.read_stdin() {
        Ok(data) => {
            expect(io.io_write(1i32, data.as_view()) == i64(data.len()))
            expect(io.io_write(2i32, "done") == 4i64)
        }
        Err(e) => return 1i32
    }
    return 0i32
}
`)
	root, err := filepath.Abs("..")
	if err != nil {
		t.Fatal(err)
	}
	// File 3 is open in the compiler, but the guest has opened no files.
	extra, err := os.Open(filepath.Join(dir, "app.kern"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := extra.Close(); err != nil {
			t.Error(err)
		}
	})
	run := func(opt string, input []byte, wantErr string, args ...string) []byte {
		t.Helper()
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		defer cancel()
		cmd := exec.CommandContext(ctx, bin, append([]string{"run", "--engine=interp", "--opt=" + opt}, args...)...)
		cmd.Dir = dir
		cmd.Env = append(os.Environ(), "PATH=", "KERN_ROOT="+root, "KERN_ALLOC_REPORT=0", "KERN_STACK_BYTES=")
		cmd.ExtraFiles = []*os.File{extra}
		cmd.Stdin = bytes.NewReader(input)
		var out, errs bytes.Buffer
		cmd.Stdout, cmd.Stderr = &out, &errs
		if err := cmd.Run(); err != nil || errs.String() != wantErr {
			t.Fatalf("%s streams: %v, stdout %.250q, stderr %.250q", opt, err, out.Bytes(), errs.Bytes())
		}
		return out.Bytes()
	}
	data := bytes.Repeat([]byte("kern\x00\xff\n"), 4096)
	var reference bytes.Buffer
	w := gzip.NewWriter(&reference)
	if _, err := w.Write(data); err != nil {
		t.Fatal(err)
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	kzip := filepath.Join(root, "examples", "kzip", "kzip.kern")
	for _, opt := range []string{"debug", "release"} {
		if got := run(opt, data, "done"); !bytes.Equal(got, append([]byte("start"), data...)) {
			t.Fatalf("%s: binary stream changed (%d bytes)", opt, len(got))
		}
		// Cross-read with an independent codec in both directions.
		if got := run(opt, reference.Bytes(), "", kzip, "--", "-d"); !bytes.Equal(got, data) {
			t.Fatalf("%s: kzip decoded %d unexpected bytes", opt, len(got))
		}
		compressed := run(opt, data, "", kzip, "--", "-c")
		r, err := gzip.NewReader(bytes.NewReader(compressed))
		if err != nil {
			t.Fatal(err)
		}
		got, err := io.ReadAll(r)
		if closeErr := r.Close(); closeErr != nil {
			t.Fatal(closeErr)
		}
		if err != nil || !bytes.Equal(got, data) {
			t.Fatalf("%s: reading kzip output: %v, got %d bytes", opt, err, len(got))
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

func TestSelfhostInterpreterFloating(t *testing.T) {
	bin := frontBinary(t)
	dir, write, _ := selfhostJSONProject(t)
	write("kern.mod", `{"entry":"app.kern"}`)
	// The two large integers lie just beyond f32 midpoints. An intermediate
	// f64 loses the deciding bit. Pin the exact results independently.
	write("app.kern", `module app
const W: [2]f32 = [-0.0f32, 1.5f32]
func check(x: u64, y: i64) {
    expect(u64(f32(x)) == 9223373136366403584u64)
    expect(i64(f32(y)) == -4611686568183201792i64)
    expect(i8(-128.75f32) == -128i8 && u8(-0.75f64) == 0u8)
    expect(u64(18446744073709549568.0f64) == 18446744073709549568u64)
    expect(i64(-9223372036854775808.0f64) == -9223372036854775808i64)
    expect(f64(f32(0.1f64)) == 0.10000000149011612f64)
    expect(-5.5f32 % 2.0f32 == -1.5f32 && 5.5f64 % -2.0f64 == 1.5f64)
    nan := sqrt(-1.0f64)
    expect(nan != nan && !(nan < nan || nan <= nan || nan > nan || nan >= nan))
    expect([nan] != [nan] && W == [0.0f32, 1.5f32])
    expect(1.0f32 / W[0usize] < 0.0f32)
    expect(simd_reduce_add([16777216.0f32, 1.0f32, -16777216.0f32, 1.0f32]) == 1.0f32)
    expect(1.0f64 / simd_reduce_add([-0.0f64, -0.0f64]) < 0.0f64)
    v := simd_sub(simd_mul(W, W), W)
    expect(simd_shuffle(v, W, [1u32, 3u32]) == [0.75f32, 1.5f32])
}
func main() { check(9223372586610589697u64, -4611686293305294849i64); print_str("ok") }
`)
	for _, level := range []string{"debug", "release"} {
		out, errs := interpretSource(t, bin, dir, 0, "--opt="+level)
		if string(out) != "ok" || len(errs) != 0 {
			t.Fatalf("%s floating point: %q %q", level, out, errs)
		}
	}
	for _, expr := range []string{
		"u64(sqrt(-1.0f32))", "i64(1.0f64 / 0.0f64)", "u8(-1.0f64)",
		"i16(-32769.0f32)", "i8(128.0f32)", "u64(18446744073709551616.0f64)",
		"i64(9223372036854775808.0f64)",
	} {
		write("app.kern", "module app\nfunc main() {\n    n := "+expr+"\n    print_bool(n == n)\n}\n")
		for _, level := range []string{"debug", "release"} {
			out, errs := interpretSource(t, bin, dir, 134, "--opt="+level)
			tr := parseTrap(t, string(errs)).Trap
			if len(out) != 0 || tr.Kind != "conversion" || tr.Line != 3 {
				t.Fatalf("%s %s: %q %q", level, expr, out, errs)
			}
		}
	}
}

func TestSelfhostInterpreterArrayClone(t *testing.T) {
	bin := frontBinary(t)
	dir, write, _ := selfhostJSONProject(t)
	write("kern.mod", `{"entry":"app.kern"}`)
	write("app.kern", `module app
func main() {
    a := [[Box.new(1u64), Box.new(2u64)], [Box.new(3u64), Box.new(4u64)]]
    for i in 0usize..3usize {
        b := copy(a)
        with n := b[1usize][i % 2usize].at() { n = 99u64 }
        expect(a[1usize][0usize].get() == 3u64 && a[1usize][1usize].get() == 4u64)
        expect(b[0usize][0usize].get() == 1u64 && b[0usize][1usize].get() == 2u64)
        expect(b[1usize][i % 2usize].get() == 99u64)
    }
    print_str("ok")
}
`)
	for _, level := range []string{"debug", "release"} {
		out, errs := interpretSource(t, bin, dir, 0, "--opt="+level)
		if string(out) != "ok" || len(errs) != 0 {
			t.Fatalf("%s nested copy: %q %q", level, out, errs)
		}
	}
}

func TestSelfhostInterpreterMappings(t *testing.T) {
	bin := frontBinary(t)
	dir, write, _ := selfhostJSONProject(t)
	write("kern.mod", `{"entry":"app.kern"}`)
	// The peer writes to the last byte while the first mapping is the
	// destination of a short socket read. The kernel should see both.
	write("app.kern", `module app
import "std/io"
import "std/mem"
import "std/net"
import "std/str"
func peer(sock: own net.UnixStream) -> Result[(), io.IoErr] {
    o := io.options()
    o.read = true
    o.write = true
    f := io.open("data", o)?
    other := mem.map_file(f, true)?
    with b := other.bytes_mut() { b[7usize] = 90u8 }
    sock.write_all("Q")?
    return Ok(())
}
func run() -> Result[(), io.IoErr] {
    o := io.options()
    o.read = true
    o.write = true
    f := io.open("data", o)?
    m := mem.map_file(f, true)?
    read_only := mem.map_file(f, false)?
    f.close()?
    with b := m.bytes_mut() { expect(str.str_f64_digits(1.0f64, b) == 5usize) }
    with b := read_only.bytes() { expect(str.equal(b[:5usize], "1e+00")) }
    with b := m.bytes_mut() {
        expect(io.io_arg(1usize, b[6usize:]) == 1usize)
        store_be(b, 2usize, 16909060u32)
    }
    with b := read_only.bytes() { expect(load_le[u32](b, 2usize) == 67305985u32) }
    src := io.open_read("input")?
    with b := m.bytes_mut() { expect(src.read(b[1usize:])? == 1usize) }
    match net.UnixStream.pair()? {
        Ends(rx, tx) => {
            match thread.spawn(peer, tx) {
                Ok(w) => {
                    with b := m.bytes_mut() { expect(rx.read(b)? == 1usize) }
                    w.join()?
                }
                Err(e) => trap()
            }
        }
    }
    with b := read_only.bytes() { io.write_stdout(b)? }
    m.sync()?
    return Ok(())
}
func main() { match run() { Ok(u) => {}; Err(e) => trap() } }
`)
	const want = "QX\x01\x02\x03\x04YZ"
	for _, level := range []string{"debug", "release"} {
		write("data", "abcdefgh")
		write("input", "X")
		out, errs := interpretSource(t, bin, dir, 0, "--opt="+level, "--", "Y")
		got, err := os.ReadFile(filepath.Join(dir, "data"))
		if err != nil || string(out) != want || string(got) != want || len(errs) != 0 {
			t.Fatalf("%s shared memory: stdout %q, file %q (%v), stderr %q", level, out, got, err, errs)
		}
	}
}

func TestSelfhostInterpreterHandlers(t *testing.T) {
	bin := frontBinary(t)
	dir, write, _ := selfhostJSONProject(t)
	dir, err := filepath.EvalSymlinks(dir)
	if err != nil {
		t.Fatal(err)
	}
	const worker = `module app
thread_local marker: u64 = 0u64
struct Token nocopy { n: u64 }
impl Token {
    destructor(edit self) { print_str("unexpected cleanup") }
}
contract { requires "the runtime supplies a NUL-terminated filename" }
func report(info: view[TrapInfo]) {
    match info.kind {
        explicit => print_str("explicit ")
        _ => print_str("wrong ")
    }
    unsafe {
        ptr := info.file
        while ptr_load(ptr) != 0u8 {
            print_str(ptr_view_seq(ptr, 1usize))
            ptr = ptr_offset(ptr, 1isize)
        }
    }
    print_str(" "); print_u64(u64(info.start)); print_str(" "); print_u64(u64(info.end))
    print_str(" "); print_u64(info.thread_id); print_str(" "); print_u64(marker)
}
func work() -> u64 {
    token := Token { n: 1u64 }
    marker = 42u64
    trap()
    return token.n
}
func main() {
    old := trap.set_handler(report)
    match thread.spawn(work) {
        Ok(w) => print_u64(w.join())
        Err(e) => trap()
    }
}
`
	const stack = `module app
func report(info: view[TrapInfo]) {
    match info.kind {
        stack => print_str("stack")
        _ => print_str("other")
    }
}
func down(n: u64) -> u64 { return down(n + 1u64) + 1u64 }
func main() {
    old := trap.set_handler(report)
    print_u64(down(0u64))
}
`
	const restore = `module app
func report(info: view[TrapInfo]) { print_str("unexpected handler") }
func main() {
    old := trap.set_handler(report)
    replaced := trap.set_handler(old)
    trap()
}
`
	write("worker.kern", worker)
	write("stack.kern", stack)
	write("restore.kern", restore)
	start := strings.Index(worker, "trap()")
	want := fmt.Sprintf("explicit worker.kern %d %d 1 42", start, start+len("trap()"))
	for _, level := range []string{"debug", "release"} {
		out, errs := interpretEnv(t, bin, dir, "", "1", 134, "--opt="+level, "--trim-paths", filepath.Join(dir, "worker.kern"))
		if string(out) != want || len(errs) != 0 {
			t.Fatalf("%s worker: got %q %q, want %q", level, out, errs, want)
		}
		out, errs = interpretEnv(t, bin, dir, "", "", 134, "--opt="+level, "--stack-bytes=65536", "--backtrace", "stack.kern")
		if string(out) != "stack" || len(errs) != 0 {
			t.Fatalf("%s stack: %q %q", level, out, errs)
		}
		out, errs = interpretSource(t, bin, dir, 134, "--opt="+level, "restore.kern")
		tr := parseTrap(t, string(errs)).Trap
		if len(out) != 0 || tr.Kind != "explicit" || tr.Line != 6 || tr.File != "restore.kern" {
			t.Fatalf("%s default: %q %q", level, out, errs)
		}
	}
}

func TestSelfhostInterpreterBacktrace(t *testing.T) {
	bin := frontBinary(t)
	dir, write, _ := selfhostJSONProject(t)
	dir, err := filepath.EvalSymlinks(dir)
	if err != nil {
		t.Fatal(err)
	}
	write("chain.kern", chainProgram)
	write("deep.kern", deepChainProgram)
	for _, level := range []string{"debug", "release"} {
		flags := []string{"--opt=" + level, "--backtrace", "--trim-paths", filepath.Join(dir, "chain.kern")}
		out, errs := interpretEnv(t, bin, dir, "", "", 134, flags...)
		rec, _ := parseBacktrace(t, string(errs))
		if len(out) != 0 || rec.Backtrace.Thread != 0 || rec.Backtrace.Truncated || !strings.HasSuffix(functions(rec), "t.main") {
			t.Fatalf("%s trace: %q %q", level, out, errs)
		}
		if level == "debug" {
			want := interpTrap(t, []*source.File{{Name: "chain.kern", Bytes: []byte(chainProgram)}}, level, true)
			if string(errs) != want {
				t.Fatalf("debug trace: got %q, want %q", errs, want)
			}
		}
		_, errs = interpretEnv(t, bin, dir, "", "0", 134, flags...)
		if strings.Count(string(errs), "\n") != 1 || parseTrap(t, string(errs)).Trap.Kind != "bounds" {
			t.Fatalf("KERN_BACKTRACE=0: %q", errs)
		}
		_, errs = interpretEnv(t, bin, dir, "", "1", 134, "--opt="+level, "deep.kern")
		rec, _ = parseBacktrace(t, string(errs))
		if !rec.Backtrace.Truncated || len(rec.Backtrace.Frames) != 64 || rec.Backtrace.Thread != 1 {
			t.Fatalf("%s deep worker trace: %q", level, errs)
		}
		for _, frame := range rec.Backtrace.Frames {
			if frame.Function != "t.down" || frame.File != "deep.kern" || frame.Line != 2 {
				t.Fatalf("%s unexpected frame: %+v", level, frame)
			}
		}
	}
}

// Only a freestanding volatile store can write the PL011 data register.
// Keep ordinary guest memory checks for every other operation.
func TestSelfhostInterpreterConsole(t *testing.T) {
	bin := frontBinary(t)
	for _, tc := range []struct{ name, env, body string }{
		{"word", "freestanding", "ptr_store_volatile(ptr_from_addr[u32](150994944usize), 321u32)"},
		{"hosted", "hosted", "ptr_store_volatile(ptr_from_addr[u8](150994944usize), 65u8)"},
		{"ordinary", "freestanding", "ptr_store(ptr_from_addr[u8](150994944usize), 65u8)"},
		{"adjacent", "freestanding", "ptr_store_volatile(ptr_from_addr[u8](150994945usize), 65u8)"},
		{"load", "freestanding", "x := ptr_load_volatile(ptr_from_addr[u8](150994944usize))"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir, write, _ := selfhostJSONProject(t)
			write("main.kern", `module demo
contract { requires "the interpreter is emulating the console" }
func main() { unsafe { `+tc.body+` } }
`)
			status := 134
			if tc.name == "word" {
				status = 0
			}
			for _, mode := range []string{"debug", "release"} {
				out, errs := interpretWithPath(t, bin, dir, "", status, "--env="+tc.env, "--opt="+mode, "main.kern")
				if status == 0 {
					if string(out) != "A{\"halt\":{\"code\":0}}\n" || len(errs) > 0 {
						t.Fatalf("word output %q, stderr %q", out, errs)
					}
					continue
				}
				if tc.env == "hosted" {
					if len(out) != 0 || parseTrap(t, string(errs)).Trap.Kind != "explicit" {
						t.Fatalf("hosted output %q, stderr %q", out, errs)
					}
				} else if len(errs) != 0 || parseTrap(t, string(out)).Trap.Kind != "explicit" || !strings.HasSuffix(string(out), "{\"halt\":{\"code\":134}}\n") {
					t.Fatalf("bare output %q, stderr %q", out, errs)
				}
			}
		})
	}
}
