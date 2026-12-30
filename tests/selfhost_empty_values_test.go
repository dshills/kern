package tests

import (
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

func TestSelfhostEmptyValues(t *testing.T) {
	// A zero-byte value can still own a destructor. Assignment drops
	// the old token immediately, replace transfers it to the caller.
	// Keep the map case to exercise the library's raw storage operations.
	const src = `module demo
import "std/map"
struct Token nocopy {}
impl Token { destructor(edit self) { print_str("D") } }
func make() -> Token { print_str("M"); return Token {} }
func fail(dst: out Token) -> Result[(), ()] { dst = make(); return Err(()) }
func main() {
    units := Vec[()].new()
    units.push(())
    pair := [(), ()]
    units.extend(pair[:])
    print_u64(u64(units.len()))
    items := Vec[Token].new()
    items.push(make())
    items.push(make())
    items.push(make())
    with slot := items.at(0usize) {
        slot = make()
        old := replace(slot, make())
        print_str("R")
        drop(old)
    }
    items.remove_prefix(1usize)
    match items.pop() {
        Some(t) => { print_str("P"); drop(t) }
        None => { trap() }
    }
    print_u64(u64(items.len()))
    m := map.Map[u64, ()].new()
    m.insert(1u64, ())
    m.insert(1u64, ())
    print_u64(u64(m.len()))
    wrap := Box[Token].new
    boxed := wrap(make())
    t := boxed.into()
    print_str("B")
    drop(t)
    r := Box[Token].try_new(make())
    drop(r)
    match Box[Token].new_with[()](fail) {
        Ok(v) => { trap() }
        Err(e) => { print_str("E") }
    }
}
`
	const want = "3MMM" + // unit vector length and three owned pushes
		"MDMRD" + // overwrite, then exchange and drop the returned token
		"DPD11" + // remove, pop, drop, remaining vector and map lengths
		"MBDMD" + // unbox, drop, then drop the fallible constructor result
		"MDED" // failed output cleanup, error handler, final vector drop
	dir, write, _ := selfhostJSONProject(t)
	if out, stderr, err := ranEngine(t, src, true); err != nil || out != want {
		t.Fatalf("interpreter: %v, got %q, want %q, stderr %s", err, out, want, stderr)
	}
	write("main.kern", src)
	std, err := filepath.Abs("../std")
	if err != nil {
		t.Fatal(err)
	}
	// Before LLVM optimization, zero-width loads and stores can trigger
	// sanitizer instrumentation even though they transfer no bytes.
	empty := regexp.MustCompile(`(?m)^(%t[0-9]+) = type \{ *\}`)
	for _, mode := range []string{"debug", "release"} {
		args := []string{"emit-llvm", "--std", std}
		if mode == "release" {
			args = append(args, "--release")
		}
		llvm := string(sourceCommand(t, dir, nil, 0, append(args, "main.kern")...))
		types := empty.FindAllStringSubmatch(llvm, -1)
		if len(types) == 0 {
			t.Fatalf("%s: no empty types in fixture", mode)
		}
		for _, typ := range types {
			if strings.Contains(llvm, "load "+typ[1]+",") || strings.Contains(llvm, "store "+typ[1]+" ") {
				t.Errorf("%s: unexpected zero-width transfer for %s", mode, typ[1])
			}
		}
	}
	checkOutputTrace(t, src, []byte(want))
}
