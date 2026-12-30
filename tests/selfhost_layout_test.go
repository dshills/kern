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
