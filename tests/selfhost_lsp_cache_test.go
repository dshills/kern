package tests

import (
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/dshills/kern/compiler/lsp"
)

// Compare every publication in one persistent server with a fresh compiler
// at that exact edit. Checking only the final repair hides stale success.
func TestSelfhostLSPRecheck(t *testing.T) {
	t.Setenv("KERN_FRONT", frontBinary(t))
	dir := t.TempDir()
	uri := lsp.URIOf(filepath.Join(dir, "app.kern"))
	lib := "lib/value.kern"
	write := func(name, data string) {
		t.Helper()
		path := filepath.Join(dir, name)
		if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(data), 0600); err != nil {
			t.Fatal(err)
		}
	}
	const manifest = `{"entry":"app.kern"}`
	const library = "module lib\nfunc Value() -> u64 { return 9u64 }\n"
	const program = "module app\nimport \"lib\"\nfunc score() -> u64 { return lib.Value() }\nfunc other() -> bool { return true }\n"
	write("kern.mod", manifest)
	write(lib, library)
	start := func() *nativeLSP {
		t.Helper()
		c := startNativeLSP(t, dir)
		c.write(lspFrame(`{"jsonrpc":"2.0","id":1,"method":"initialize","params":{}}`))
		c.response("1", 0, &struct{}{})
		return c
	}
	stop := func(c *nativeLSP) {
		t.Helper()
		c.write(lspFrame(`{"jsonrpc":"2.0","id":999,"method":"shutdown"}`) + lspFrame(`{"jsonrpc":"2.0","method":"exit"}`))
		c.response("999", 0, nil)
		c.wait(0)
	}
	hot := start()
	version := 0
	previous := map[string]bool{}
	compare := func(src string, valid bool) {
		t.Helper()
		version++
		open := fmt.Sprintf(`{"jsonrpc":"2.0","method":"textDocument/didOpen","params":{"textDocument":{"uri":%q,"version":%d,"languageId":"kern","text":%q}}}`, uri, version, src)
		edit := open
		if version != 1 {
			edit = fmt.Sprintf(`{"jsonrpc":"2.0","method":"textDocument/didChange","params":{"textDocument":{"uri":%q,"version":%d},"contentChanges":[{"text":%q}]}}`, uri, version, src)
		}
		got := hot.refresh(version+1, edit)
		cold := start()
		want := cold.refresh(version+1, open)
		stop(cold)
		for u := range previous {
			if _, ok := want[u]; !ok {
				stale, sent := got[u]
				if !sent || len(stale.Diagnostics) != 0 {
					t.Fatalf("v%d: did not clear %s", version, u)
				}
				delete(got, u)
			}
		}
		if !reflect.DeepEqual(got, want) {
			t.Fatalf("v%d: warm %+v, cold %+v", version, got, want)
		}
		previous = map[string]bool{}
		n := 0
		for u, p := range want {
			previous[u] = true
			n += len(p.Diagnostics)
		}
		if (n == 0) != valid {
			t.Fatalf("v%d: expected valid=%v, got %+v", version, valid, want)
		}
	}
	compare(program, true)
	compare(program, true)
	body := strings.Replace(program, "lib.Value()", "lib.Value() + 1u64", 1)
	compare(body, true)
	compare(strings.Replace(body, "true", "1u64", 1), false)
	compare(strings.Replace(body, "lib.Value()", "no_such_name()", 1), false)
	compare(body+"func broken(\n", false)
	compare(body, true)
	write(lib, strings.Replace(library, "9u64", "false", 1))
	compare(body, false)
	write(lib, "module lib\nfunc Value() -> bool { return true }\n")
	compare(body, false)
	write(lib, library)
	compare(body, true)
	write("added_test.kern", "module app\nfunc test_new() { missing() }\n")
	compare(body, false)
	write("added_test.kern", "module app\nfunc test_new() { expect(other()) }\n")
	compare(body, true)
	write("kern.mod", "{")
	compare(body, false)
	write("kern.mod", manifest)
	compare(body, true)
	// A valid manifest edit can change the program's verdict without
	// changing a single byte of Kern source.
	printing := body + "func main() { println() }\n"
	compare(printing, true)
	write("kern.mod", `{"entry":"app.kern","caps":{"app":[]}}`)
	compare(printing, false)
	compare(body, true)
	compare(printing, false)
	write("kern.mod", manifest)
	compare(printing, true)

	// A value edit in an unsaved caller can reuse the successful generic
	// check. A type change may publish a new diagnostic in the library.
	write(lib, library+"func Dup[T](x: view[T]) -> T { return copy(x) }\n")
	caller := body + "func main() { x := Box.new(1u8); y := lib.Dup(x) }\n"
	compare(caller, true)
	compare(strings.Replace(caller, "1u8", "200u8", 1), true)
	compare(strings.Replace(caller, "1u8", "256u8", 1), false)
	compare(strings.Replace(caller, "Box.new", "Mutex.new", 1), false)
	compare(caller, true)
	stop(hot)
}
