package tests

import (
	"bytes"
	"context"
	"encoding/json"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/dshills/kern/compiler/diag"
	"github.com/dshills/kern/compiler/edit"
	"github.com/dshills/kern/compiler/format"
	"github.com/dshills/kern/compiler/project"
	"github.com/dshills/kern/compiler/source"
)

func TestSelfhostFormat(t *testing.T) {
	dir, write, run := selfhostJSONProject(t)
	checked, rejected := 0, 0
	check := func(path string, data []byte) {
		t.Helper()
		const name = "sample.kern"
		write(name, string(data))
		want, ds := format.Format(&source.File{Name: name, Bytes: data})
		if len(ds) != 0 {
			got := run(2, nil, "format", name)
			if got[0].Code != ds[0].Code || got[0].Span != ds[0].Span {
				t.Errorf("%s: got %v want %v", path, got[0], ds[0])
			}
			rejected++
			return
		}
		for pass := 1; pass <= 2; pass++ {
			var r diag.FormatResult
			run(0, &r, "format", name)
			if len(r.Files) != 1 || r.Files[0].File != name {
				t.Fatal(path, "wrong file inventory")
			}
			out := r.Files[0].Formatted
			if out != string(want) {
				i := 0
				for i < len(out) && i < len(want) && out[i] == want[i] {
					i++
				}
				at := max(0, i-24)
				t.Errorf("%s pass %d byte %d: got %.85q want %.85q", path, pass, i, out[at:], want[at:])
				return
			}
			if pass == 1 {
				unchanged, err := os.ReadFile(filepath.Join(dir, name))
				if err != nil || !bytes.Equal(unchanged, data) {
					t.Fatal("format changed its input", path, err)
				}
				write(name, out)
			}
		}
		checked++
	}
	check("nested array comments", []byte(`module app
const table: [2][2]u8 = [
    [1u8, // first
     2u8], // row
    [3u8, 4u8]
]
`))
	for _, root := range selfhostDirs {
		err := filepath.WalkDir(filepath.Join("..", root), func(path string, d fs.DirEntry, err error) error {
			if err != nil {
				return err
			}
			if d.IsDir() || !strings.HasSuffix(path, ".kern") {
				return nil
			}
			data, err := os.ReadFile(path)
			if err != nil {
				return err
			}
			check(path, data)
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
	}
	t.Logf("format corpus: %d byte-identical and idempotent, %d rejected", checked, rejected)
	before := rejected
	check("comments", []byte("// header\nmodule app // module\n\n// before\nfunc f(){// inside\n// end\n}\n// after"))
	check("contract order", []byte(`module app
contract { ensures "first"; requires "a\x00b"; ensures "last" }
func f() {}
`))
	check("closure", []byte("module app\nfunc f(){ each(2u64, |x| { // first\n print_u64(x) // last\n }) }\n"))
	if rejected != before {
		t.Error("synthetic formatting samples must parse")
	}
}

func sourceCommand(t *testing.T, dir string, request []byte, status int, args ...string) []byte {
	t.Helper()
	root, err := filepath.Abs("..")
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, frontBinary(t), args...)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), "KERN_ROOT="+root, "KERN_ALLOC_REPORT=0")
	cmd.Stdin = bytes.NewReader(request)
	data, err := cmd.CombinedOutput()
	if cmd.ProcessState == nil || cmd.ProcessState.ExitCode() != status {
		t.Fatalf("%v exit %v want %d for %.260s: %.480s", args, err, status, request, data)
	}
	return data
}

// A rejected operation and a successful edit with diagnostics are distinct.
func editExchange(t *testing.T, dir string, request []byte, status int) (diag.Response, *diag.ApplyEditResult) {
	t.Helper()
	data := sourceCommand(t, dir, request, status, "apply-structured-edit")
	result := new(diag.ApplyEditResult)
	resp := diag.Response{Result: result}
	if json.Unmarshal(data, &resp) != nil || resp.OK != (status == 0) || resp.Diagnostics == nil {
		t.Fatalf("bad response to %.260s: %.480s", request, data)
	}
	if (resp.Result == nil) != (status != 0) {
		t.Fatalf("result: %.260s", data)
	}
	return resp, result
}

func TestSelfhostFormatRequest(t *testing.T) {
	dir, write, _ := selfhostJSONProject(t)
	const file = "source.kern"
	const input = "module app\nimport \"missing\"\nfunc f( ) {  }\n"
	write(file, input)
	want, ds := format.Format(&source.File{Name: file, Bytes: []byte(input)})
	if len(ds) != 0 {
		t.Fatal(ds)
	}
	got := sourceCommand(t, dir, nil, 0, "format", "--human", file)
	if !bytes.Equal(got, want) {
		t.Fatalf("human output %q want %q", got, want)
	}
	request := []byte(`{"command":"format","schema_version":"0.2","files":["source.kern"]}`)
	data := sourceCommand(t, dir, request, 0, "format")
	var result diag.FormatResult
	r := diag.Response{Result: &result}
	if json.Unmarshal(data, &r) != nil || !r.OK || r.SchemaVersion != "0.2" || len(r.Diagnostics) != 0 ||
		len(result.Files) != 1 || result.Files[0].File != file || result.Files[0].Formatted != string(want) {
		t.Fatalf("bad format response: %.480s", data)
	}
	after, err := os.ReadFile(filepath.Join(dir, file))
	if err != nil || string(after) != input {
		t.Fatalf("format modified the input: %v", err)
	}
}

func TestSelfhostFormatWrite(t *testing.T) {
	dir, write, run := selfhostJSONProject(t)
	const input = "module app\nimport \"missing\"\nfunc main( ) {  }\n"
	const bad = "module app\nfunc (\n"
	want, ds := format.Format(&source.File{Name: "main.kern", Bytes: []byte(input)})
	if len(ds) != 0 || string(want) == input {
		t.Fatal("expected formattable input", ds)
	}
	checkFile := func(name, expected string) {
		t.Helper()
		got, err := os.ReadFile(filepath.Join(dir, name))
		if err != nil || string(got) != expected {
			t.Fatalf("%s: got %q, want %q, err %v", name, got, expected, err)
		}
	}
	write("main.kern", input)
	write("bad.kern", bad)
	for _, tc := range []struct{ file, code string }{{"bad.kern", "SYNTAX"}, {"missing.kern", "API_FILE_NOT_FOUND"}} {
		if d := run(2, nil, "format", "--write", "main.kern", tc.file); string(d[0].Code) != tc.code || d[0].File != tc.file {
			t.Fatal(d)
		}
		checkFile("main.kern", input)
		checkFile("bad.kern", bad)
	}
	for _, cmd := range []string{"check", "apply-structured-edit"} {
		if d := run(2, nil, cmd, "-w", "main.kern"); d[0].Code != "CLI_INVALID_FLAGS" {
			t.Fatal(d)
		}
	}
	path := filepath.Join(dir, "main.kern")
	if err := os.Chmod(path, 0640); err != nil {
		t.Fatal(err)
	}
	write("kern.mod", `{"entry":"main.kern"}`)
	if got := sourceCommand(t, dir, nil, 0, "format", "--human", "-w"); len(got) != 0 {
		t.Fatalf("expected quiet write, got %q", got)
	}
	checkFile("main.kern", string(want))
	checkFile("bad.kern", bad)
	// A second pass should report both entries but only touch the changed one.
	old := time.Unix(1000000000, 0)
	if err := os.Chtimes(path, old, old); err != nil {
		t.Fatal(err)
	}
	write("other.kern", input)
	req := []byte(`{"command":"format","schema_version":"0.2","files":["main.kern","other.kern"]}`)
	data := sourceCommand(t, dir, req, 0, "format", "--write")
	var result diag.FormatResult
	r := diag.Response{Result: &result}
	if json.Unmarshal(data, &r) != nil || !r.OK || r.SchemaVersion != "0.2" || len(result.Files) != 2 {
		t.Fatalf("bad response: %.480s", data)
	}
	for i, name := range []string{"main.kern", "other.kern"} {
		if f := result.Files[i]; f.File != name || f.Formatted != string(want) {
			t.Fatal(f)
		}
		checkFile(name, string(want))
	}
	if st, err := os.Stat(path); err != nil || !st.ModTime().Equal(old) || st.Mode().Perm() != 0640 {
		t.Fatalf("expected unchanged time and preserved permissions, got %v, %v", st, err)
	}
}

func TestSelfhostFormatWriteError(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root can write read-only files")
	}
	dir, write, run := selfhostJSONProject(t)
	const src = "module app\nfunc main( ) {  }\n"
	write("locked.kern", src)
	write("next.kern", src)
	if err := os.Chmod(filepath.Join(dir, "locked.kern"), 0400); err != nil {
		t.Fatal(err)
	}
	d := run(2, nil, "format", "-w", "locked.kern", "next.kern")
	if len(d) != 1 || d[0].Code != "API_FILE_NOT_FOUND" || d[0].File != "locked.kern" {
		t.Fatal(d)
	}
	for _, name := range []string{"locked.kern", "next.kern"} {
		if got, err := os.ReadFile(filepath.Join(dir, name)); err != nil || string(got) != src {
			t.Fatalf("%s changed after failed write: %q, %v", name, got, err)
		}
	}
}

func TestSelfhostStructuredEdit(t *testing.T) {
	const file = "main.kern"
	const src = "module app\n// 東京\nstruct Cell { v: u64 }\nfunc twice(c: Cell) -> u64 { return c.v + c.v }\nfunc main() -> i32 {\n    total := 1u64\n    total = twice(Cell { v: total })\n    return i32(total)\n}\n"
	span := func(src, name string) *diag.Span {
		i := strings.Index(src, name)
		if i < 0 {
			t.Fatal(name)
		}
		return &diag.Span{Start: i, End: i + len(name)}
	}
	rename := func(file, src, old, name string) diag.StructuredEditOp {
		return diag.StructuredEditOp{Op: diag.OpRenameSymbol, File: file, Span: span(src, old), NewName: name}
	}
	run := func(t *testing.T, files map[string]string, ops ...diag.StructuredEditOp) {
		t.Helper()
		dir := t.TempDir()
		for name, body := range files {
			path := filepath.Join(dir, name)
			if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(path, []byte(body), 0600); err != nil {
				t.Fatal(err)
			}
		}
		req := diag.Request{Command: "apply-structured-edit", Files: []string{file}, Edit: &diag.StructuredEdit{Ops: ops}}
		pr := project.Load(dir, req.Files)
		if len(pr.Diags) > 0 {
			t.Fatal(pr.Diags)
		}
		changed, fail := edit.Apply(pr.Files, ops)
		status := 0
		if fail != nil {
			status = 2
		}
		for _, version := range []string{"0.2", "0.6"} {
			req.SchemaVersion = version
			data, err := json.Marshal(req)
			if err != nil {
				t.Fatal(err)
			}
			r, result := editExchange(t, dir, data, status)
			if r.SchemaVersion != version {
				t.Fatal(r.SchemaVersion)
			}
			for name, body := range files {
				now, err := os.ReadFile(filepath.Join(dir, name))
				if err != nil || string(now) != body {
					t.Fatalf("command modified %s: %v", name, err)
				}
			}
			for _, d := range r.Diagnostics {
				if (d.Message == "") != (version == "0.2") || d.Related == nil {
					t.Fatalf("bad diagnostic: %+v", d)
				}
			}
			if fail != nil {
				ds := r.Diagnostics
				if len(ds) != 1 || ds[0].OpIndex == nil || *ds[0].OpIndex != fail.Index || ds[0].Code != fail.Code || ds[0].File != file {
					t.Fatalf("expected %+v got %+v", fail, ds)
				}
				continue
			}
			expect := diag.ApplyEditResult{Applied: len(ops), Files: []diag.EditedFile{}}
			var updated []*source.File
			for _, f := range pr.Files {
				if data, ok := changed[f.Name]; ok {
					f = &source.File{Name: f.Name, Bytes: data}
					formatted, ds := format.Format(f)
					expect.Files = append(expect.Files, diag.EditedFile{File: f.Name, Source: string(data), Formatted: len(ds) == 0 && bytes.Equal(data, formatted)})
				}
				updated = append(updated, f)
			}
			if !reflect.DeepEqual(expect, *result) {
				t.Fatalf("got %+v want %+v", *result, expect)
			}
			ds := checkFiles(updated)
			diag.Sort(ds)
			if len(ds) != len(r.Diagnostics) {
				t.Fatalf("got %+v want %+v", r.Diagnostics, ds)
			}
			for i, d := range ds {
				got := r.Diagnostics[i]
				if got.Code != d.Code || got.File != d.File || got.Span != d.Span || got.OpIndex != nil || !reflect.DeepEqual(got.Fix, d.Fix) {
					t.Fatalf("got %+v want %+v", got, d)
				}
			}
		}
	}
	k := strings.Index(src, "1u64")
	middle := strings.Index(src, "東") + 1
	insert := func(i int, s string) diag.StructuredEditOp { return diag.InsertAt(file, i, s) }
	replace := func(i, j int, s string) diag.StructuredEditOp {
		return diag.Replace(file, diag.Span{Start: i, End: j}, s)
	}
	ren := rename(file, src, "total", "sum")
	for _, tc := range []struct {
		name string
		ops  []diag.StructuredEditOp
	}{
		{"empty", nil},
		{"rename", []diag.StructuredEditOp{ren, rename(file, src, "twice", "double"), rename(file, src, "Cell", "Pair")}},
		{"same point", []diag.StructuredEditOp{replace(k, k+4, "2u64"), insert(k, "3"), insert(k, "4"), insert(k+4, " + 1u64"), insert(len(src), "// last\n")}},
		{"delete", []diag.StructuredEditOp{{Op: diag.OpDeleteSpan, File: file, Span: span(src, " + c.v"), Text: "ignored"}}},
		{"unformatted", []diag.StructuredEditOp{insert(0, "  ")}},
		{"type error", []diag.StructuredEditOp{replace(k, k+4, "true")}},
		{"parse error", []diag.StructuredEditOp{insert(len(src), "func broken() {\n")}},
		{"out of bounds", []diag.StructuredEditOp{insert(-1, "a")}},
		{"bad end", []diag.StructuredEditOp{replace(0, len(src)+1, "x")}},
		{"bad utf8", []diag.StructuredEditOp{insert(middle, "a")}},
		{"mid rune", []diag.StructuredEditOp{replace(0, middle, "bad")}},
		{"empty range", []diag.StructuredEditOp{replace(k, k, "empty")}},
		{"unknown file", []diag.StructuredEditOp{diag.InsertAt("other.kern", 0, "ignored")}},
		{"rename use", []diag.StructuredEditOp{rename(file, src, "c.v", "other")}},
		{"overlap priority", []diag.StructuredEditOp{replace(k, k+4, "2"), insert(len(src)+5, "x"), insert(k+1, "y")}},
		{"rename overlap", []diag.StructuredEditOp{ren, replace(strings.LastIndex(src, "total"), strings.LastIndex(src, "total")+5, "value")}},
		{"unresolved priority", []diag.StructuredEditOp{insert(0, "x"), rename(file, src, "main()", "run"), replace(0, 5, "a"), replace(2, 3, "b")}},
	} {
		t.Run(tc.name, func(t *testing.T) { run(t, map[string]string{file: src}, tc.ops...) })
	}
	t.Run("import", func(t *testing.T) {
		const lib = "module lib\nstruct Node[T] { val: T }\nfunc Helper(x: u64) -> u64 { return x }\n"
		const app = "module app\nimport \"lib\"\nstruct MyNode { x: u64 }\nfunc f(n: view[lib.Node[MyNode]]) -> u64 { return lib.Helper(n.val.x) }\n"
		run(t, map[string]string{file: app, "lib/lib.kern": lib}, rename("lib/lib.kern", lib, "Node", "Item"), rename("lib/lib.kern", lib, "Helper", "Double"))
	})
	t.Run("repair", func(t *testing.T) {
		run(t, map[string]string{file: src[:len(src)-2]}, insert(len(src)-2, "}\n"))
	})
	t.Run("local scopes", func(t *testing.T) {
		const app = "module app\nfunc f(値: u64) -> u64 { if true { 値 := 4u64; print_u64(値) }; return 値 }\n"
		run(t, map[string]string{file: app}, rename(file, app, "値", "value"))
	})
	t.Run("second cursor binding", func(t *testing.T) {
		const app = "module app\nimport \"std/map\"\nfunc f(m: own map.Map[u64,u64]) { for k, item in m { print_u64(k + item) } }\n"
		run(t, map[string]string{file: app}, rename(file, app, "item", "entry"))
	})
}

// Feed the compiler's own suggestions back through its public command.
// The Go implementation supplies the independently computed expected bytes.
func verifyNativeEdits(t *testing.T, dir string, files []string, ops []diag.StructuredEditOp, changed map[string][]byte) {
	t.Helper()
	before := make(map[string][]byte)
	for _, file := range files {
		data, err := os.ReadFile(filepath.Join(dir, file))
		if err != nil {
			t.Fatal(err)
		}
		before[file] = data
	}
	request, err := json.Marshal(diag.Request{SchemaVersion: diag.SchemaVersion, Command: "apply-structured-edit", Files: files, Edit: &diag.StructuredEdit{Ops: ops}})
	if err != nil {
		t.Fatal(err)
	}
	resp, result := editExchange(t, dir, request, 0)
	if len(resp.Diagnostics) != 0 || result.Applied != len(ops) || len(result.Files) != len(changed) {
		t.Fatalf("unexpected edits %+v diagnostics %+v", result, resp.Diagnostics)
	}
	got := map[string]string{}
	for _, f := range result.Files {
		got[f.File] = f.Source
	}
	for file, data := range changed {
		if value, ok := got[file]; !ok || value != string(data) {
			t.Fatalf("%s: got %q want %q", file, value, data)
		}
	}
	for file, data := range before {
		now, err := os.ReadFile(filepath.Join(dir, file))
		if err != nil || !bytes.Equal(now, data) {
			t.Fatalf("modified %s: %v", file, err)
		}
	}
}

func TestSelfhostEditRequest(t *testing.T) {
	dir, write, run := selfhostJSONProject(t)
	const src = "module app\nfunc f() {}\n"
	write("a.kern", src)
	write("b.kern", "module app\nfunc g() {}\n")
	const malformed = "API_MALFORMED_REQUEST"
	for _, tc := range []struct{ body, code string }{
		{"{", malformed},
		{`{} {}`, malformed},
		{`{"schema_version":6}`, malformed},
		{`{"schema_version":"0.7"}`, "API_UNSUPPORTED_SCHEMA"},
		{`{"schema_version":"0.6","command":"format"}`, "API_UNKNOWN_COMMAND"},
		{`{"schema_version":"0.6","files":[1]}`, malformed},
		{`{"schema_version":"0.6","edit":{"ops":[{"at":1.5}]}}`, malformed},
		{`{"schema_version":"0.6","edit":{"ops":[{"span":{"end":"2"}}]}}`, malformed},
		{`{"schema_version":"0.6","edit":{}}`, "API_NO_FILES"},
		{`{"schema_version":"0.6","files":["a.kern"]}`, malformed},
		{`{"schema_version":"0.6","files":["missing.kern"],"edit":{}}`, "API_FILE_NOT_FOUND"},
	} {
		r, _ := editExchange(t, dir, []byte(tc.body), 2)
		if len(r.Diagnostics) != 1 || r.Diagnostics[0].Code != diag.Code(tc.code) || r.Diagnostics[0].OpIndex != nil {
			t.Errorf("%s: want %s got %+v", tc.body, tc.code, r.Diagnostics)
		}
	}
	var formatted diag.FormatResult
	run(0, &formatted, "format", "b.kern", "a.kern")
	if len(formatted.Files) != 2 || formatted.Files[0].File != "b.kern" || formatted.Files[1].File != "a.kern" {
		t.Fatal(formatted)
	}
	run(2, nil, "format", "a.kern", "missing.kern")
	write("kern.mod", `{"entry":"a.kern"}`)
	for _, v := range []string{"0.2", "0.3", "0.4", "0.5", "0.6"} {
		r, res := editExchange(t, dir, []byte(`{"schema_version":"`+v+`","edit":{"ops":[{"op":"insert","file":"a.kern","at":0,"text":"// ok\n"}]}}`), 0)
		if r.SchemaVersion != v || len(r.Diagnostics) != 0 || res.Applied != 1 || len(res.Files) != 1 || res.Files[0].Source != "// ok\n"+src {
			t.Fatal(v, r, res)
		}
	}
}
