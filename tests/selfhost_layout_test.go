package tests

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/dshills/kern/compiler/analysis"
	"github.com/dshills/kern/compiler/diag"
	"github.com/dshills/kern/compiler/project"
	"github.com/dshills/kern/compiler/resolve"
)

func TestSelfhostLayout(t *testing.T) {
	dir, write, _ := selfhostJSONProject(t)
	if err := os.Mkdir(filepath.Join(dir, "lib"), 0700); err != nil {
		t.Fatal(err)
	}
	write("kern.mod", `{"entry":"main.kern","target":"from-manifest"}`)
	write("main_test.kern", "module app\nfunc test_invalid() { missing() }\n")
	write("lib/lib.kern", `module lib
struct Record { count: u32; flag: bool }
struct Empty {}
`)
	write("main.kern", `module app
import "lib"
import "std/str"
struct Record packed { flag: u8; count: u32; tail: u16 }
struct Generic[T] { value: T }
struct Node { next: RawPtr[Node]; label: str.String; payload: Generic[lib.Record] }
struct Handles { a: ArenaId[u64]; b: PoolId[u64]; c: [2]Record }
union Data { Empty; Byte(x: u8); Wide(x: u8, y: u64); Unnamed(u16, u32) }
budget { allocations 0 }
func example() { b := Box.new(1u32) }
`)
	const cmd = "show-layout"
	pr := project.Load(dir, []string{"main.kern"})
	if len(pr.Diags) != 0 {
		t.Fatal(pr.Diags)
	}
	for _, mode := range []string{"debug", "release"} {
		t.Run(mode, func(t *testing.T) {
			prog := resolve.ResolveFor(pr.Files, mode == "release")
			want := analysis.Layout(prog, "from-manifest")
			compareSiteReport(t, dir, nil, diag.SchemaVersion, want, cmd, "--opt="+mode)
			want.Target = "x86_64-unknown-linux-gnu"
			for _, ver := range diag.Accepted {
				req, err := json.Marshal(diag.Request{SchemaVersion: ver, Command: cmd, Target: want.Target, Files: []string{"main.kern"}})
				if err != nil {
					t.Fatal(err)
				}
				compareSiteReport(t, dir, req, ver, want, cmd, "--opt="+mode)
			}
		})
	}
}

func TestSelfhostLayoutWideTag(t *testing.T) {
	dir, write, _ := selfhostJSONProject(t)
	var code strings.Builder
	code.WriteString("module app\nunion Many {\n")
	for i := range 256 {
		fmt.Fprintf(&code, "V%d\n", i)
	}
	code.WriteString("Last(x: u64)\n}\n")
	write("wide.kern", code.String())
	data := sourceCommand(t, dir, nil, 0, "show-layout", "wide.kern")
	var reply struct {
		Result diag.ShowLayoutResult
	}
	if err := json.Unmarshal(data, &reply); err != nil {
		t.Fatal(err)
	}
	want := diag.TypeLayout{Name: "Many", Size: 16, Align: 8, Fields: []diag.FieldLayout{
		{Name: "tag", Offset: 0, Size: 2},
		{Name: "Last.x", Offset: 8, Size: 8},
	}}
	if len(reply.Result.Types) == 0 || !reflect.DeepEqual(reply.Result.Types[0], want) {
		t.Fatalf("unexpected tag or payload placement: %s", data)
	}
}

// The first payload word includes padding. The last byte is in the
// fourth word. Both must survive construction, forwarding and matching.
func TestSelfhostVariantWords(t *testing.T) {
	dir, write, _ := selfhostJSONProject(t)
	write("main.kern", `module demo
struct Padded { small: u8; big: u64 }
union Packet { Empty; Data(Padded, u64, u8); Short(u8) }
func packet(i: u64) -> Packet {
    if i == 0u64 { return Empty }
    if i == 1u64 { return Short(9u8) }
    return Data(Padded { small: 7u8, big: i }, 30u64, 5u8)
}
func show(p: view[Packet]) {
    match p {
        Empty => print_str("empty")
        Short(n) => print_u64(u64(n))
        Data(a, b, c) => print_u64(u64(a.small) + a.big + b + u64(c))
    }
    println()
}
func main() {
    for i in 0u64..3u64 {
        p := packet(i)
        show(p)
    }
}
`)
	for _, opt := range []string{"--opt=debug", "--opt=release"} {
		if got := string(sourceCommand(t, dir, nil, 0, "run", opt, "main.kern")); got != "empty\n9\n44\n" {
			t.Fatalf("%s: %q", opt, got)
		}
	}
	for target, want := range map[string]bool{"aarch64-apple-macosx": true, "x86_64-unknown-linux-gnu": false} {
		llvm := string(sourceCommand(t, dir, nil, 0, "emit-llvm", "--release", "--target="+target, "main.kern"))
		if got := strings.Contains(llvm, "freeze i64 %raw3"); got != want {
			t.Errorf("%s: scalar freeze of final padded word = %v, want %v", target, got, want)
		}
	}
}

// The last case of a fieldless union crosses the i8/i16 tag boundary.
func TestSelfhostEmptyVariant(t *testing.T) {
	dir, write, _ := selfhostJSONProject(t)
	for _, last := range []int{255, 256} {
		var code strings.Builder
		code.WriteString("module main\nunion Choice { First\n")
		for i := 1; i <= last; i++ {
			fmt.Fprintf(&code, "Empty%d\n", i)
		}
		fmt.Fprintf(&code, `}
func choose(empty: bool) -> Choice {
    if empty { return Empty%d }
    return First
}
func main() {
    for empty in [true, false] {
        match choose(empty) {
            Empty%d => println()
            First => print_u64(42u64)
            _ => trap()
        }
    }
}
`, last, last)
		write("main.kern", code.String())
		tag := "i8"
		if last == 256 {
			tag = "i16"
		}
		for _, opt := range []string{"--opt=debug", "--opt=release"} {
			if got := string(sourceCommand(t, dir, nil, 0, "run", opt, "main.kern")); got != "\n42" {
				t.Fatalf("%d %s: got %q", last, opt, got)
			}
		}
		llvm := string(sourceCommand(t, dir, nil, 0, "emit-llvm", "--release", "main.kern"))
		want := fmt.Sprintf(" zeroinitializer, %s %d, 0", tag, last)
		before, _, found := strings.Cut(llvm, want)
		_, ty, instruction := strings.Cut(before[strings.LastIndex(before, "\n")+1:], "insertvalue %t")
		if !found || !instruction || strings.Contains(llvm, fmt.Sprintf("@make.%s.%d()", ty, last)) {
			t.Fatalf("expected inline tag %d with type %s", last, tag)
		}
	}
}
