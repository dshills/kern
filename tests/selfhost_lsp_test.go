package tests

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/textproto"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/dshills/kern/compiler/lsp"
)

type nativeLSP struct {
	t   *testing.T
	cmd *exec.Cmd
	in  io.WriteCloser
	out *bufio.Reader
	log bytes.Buffer
}

type lspMessage struct {
	JSONRPC        string
	ID             json.RawMessage
	Method         string
	Params, Result json.RawMessage
	Error          *struct{ Code int }
}

// Exchange live frames without closing stdin. A server that waits for EOF
// before responding cannot be used by an editor.
func startNativeLSP(t *testing.T, dir string) *nativeLSP {
	t.Helper()
	root, err := filepath.Abs("..")
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
	t.Cleanup(cancel)
	c := &nativeLSP{t: t, cmd: exec.CommandContext(ctx, frontBinary(t), "lsp")}
	c.cmd.Dir = dir
	c.cmd.Env = append(os.Environ(), "KERN_ROOT="+root, "KERN_ALLOC_REPORT=0")
	c.cmd.Stderr = &c.log
	c.in, err = c.cmd.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	out, err := c.cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	c.out = bufio.NewReader(out)
	if err := c.cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if c.cmd.ProcessState == nil {
			cancel()
			_ = c.cmd.Wait()
		}
		if t.Failed() && c.log.Len() != 0 {
			t.Logf("kern lsp stderr: %.1000s", c.log.Bytes())
		}
	})
	return c
}

func (c *nativeLSP) wait(code int) {
	c.t.Helper()
	err := c.cmd.Wait()
	if c.cmd.ProcessState == nil || c.cmd.ProcessState.ExitCode() != code {
		c.t.Fatalf("kern lsp: expected exit %d, got %v", code, err)
	}
}

func lspFrame(body string) string {
	return fmt.Sprintf("Content-Length: %d\r\n\r\n%s", len(body), body)
}

func (c *nativeLSP) write(parts ...string) {
	c.t.Helper()
	for _, part := range parts {
		if _, err := io.WriteString(c.in, part); err != nil {
			c.t.Fatal(err)
		}
	}
}

func (c *nativeLSP) read() lspMessage {
	c.t.Helper()
	h, err := textproto.NewReader(c.out).ReadMIMEHeader()
	if err != nil {
		c.t.Fatalf("read LSP headers: %v", err)
	}
	n, err := strconv.Atoi(h.Get("Content-Length"))
	if err != nil || n < 1 || n > 1<<20 {
		c.t.Fatalf("invalid LSP response headers %v", h)
	}
	b := make([]byte, n)
	if _, err := io.ReadFull(c.out, b); err != nil {
		c.t.Fatal(err)
	}
	var m lspMessage
	if err := json.Unmarshal(b, &m); err != nil || m.JSONRPC != "2.0" {
		c.t.Fatalf("bad JSON-RPC frame %.400s: %v", b, err)
	}
	return m
}

func (c *nativeLSP) response(id string, code int, result any) {
	c.t.Helper()
	m := c.read()
	if string(m.ID) != id || m.Method != "" {
		c.t.Fatalf("expected response to %s, got %+v", id, m)
	}
	if code != 0 {
		if m.Error == nil || m.Error.Code != code || m.Result != nil {
			c.t.Fatalf("want error %d, got %+v", code, m)
		}
		return
	}
	if m.Error != nil || m.Result == nil {
		c.t.Fatalf("failed request %s: %+v", id, m)
	}
	if result == nil {
		if string(m.Result) != "null" {
			c.t.Fatalf("expected null, got %s", m.Result)
		}
	} else if err := json.Unmarshal(m.Result, result); err != nil {
		c.t.Fatal(err)
	}
}

func (c *nativeLSP) publication(uri string, version int) []lsp.Diagnostic {
	c.t.Helper()
	m := c.read()
	var p lsp.PublishDiagnosticsParams
	if m.Method != "textDocument/publishDiagnostics" || m.ID != nil || json.Unmarshal(m.Params, &p) != nil ||
		p.URI != uri || p.Diagnostics == nil || version > 0 && (p.Version == nil || *p.Version != version) {
		c.t.Fatalf("want publication for %s version %d, got %s %.400s", uri, version, m.Method, m.Params)
	}
	return p.Diagnostics
}

func TestSelfhostLSP(t *testing.T) {
	t.Setenv("KERN_FRONT", frontBinary(t))
	t.Run("protocol", func(t *testing.T) {
		c := startNativeLSP(t, t.TempDir())
		// Split a header, then send several complete frames together.
		c.write("Content-Type: application/vscode-jsonrpc; charset=utf-8\r\ncOntent-Le", "ngth: 1\r\n\r\n{"+
			lspFrame(`{"jsonrpc":"2.0","id":1,"method":"shutdown"}`)+
			lspFrame(`{"jsonrpc":"2.0","id":"α","method":"initialize","params":{}}`))
		c.response("null", -32700, nil)
		c.response("1", -32002, nil)
		c.response(`"α"`, 0, &struct{}{})
		c.write(lspFrame(`{"jsonrpc":"2.0","id":2,"method":"initialize"}`) +
			lspFrame(`{"jsonrpc":"2.0","id":3,"method":"notAMethod"}`) +
			lspFrame(`{"jsonrpc":"2.0","id":4,"method":"shutdown"}`) +
			lspFrame(`{"jsonrpc":"2.0","id":5,"method":"shutdown"}`))
		c.response("2", -32600, nil)
		c.response("3", -32601, nil)
		c.response("4", 0, nil)
		c.response("5", -32600, nil)
		c.write(lspFrame(`{"jsonrpc":"2.0","method":"exit"}`))
		c.wait(0)
	})
	for _, tc := range []struct{ name, input string }{
		{"earlyExit", lspFrame(`{"jsonrpc":"2.0","method":"exit"}`)},
		{"missingLength", "Content-Type: text/plain\r\n\r\n"},
		{"oversize", "Content-Length: 67108865\r\n\r\n"},
		{"truncated", "Content-Length: 5\r\n\r\n{}"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c := startNativeLSP(t, t.TempDir())
			c.write(tc.input)
			if err := c.in.Close(); err != nil {
				t.Fatal(err)
			}
			c.wait(1)
		})
	}
	for _, enc := range []lsp.Encoding{lsp.UTF16, lsp.UTF8} {
		t.Run(enc.String(), func(t *testing.T) { nativeLSPEdit(t, enc) })
	}
}

func nativeLSPEdit(t *testing.T, enc lsp.Encoding) {
	dir := t.TempDir()
	path := filepath.Join(dir, "my app.kern")
	const disk = "module app\nfunc on_disk() {}\n"
	if err := os.WriteFile(path, []byte(disk), 0600); err != nil {
		t.Fatal(err)
	}
	uri := lsp.URIOf(path)
	c := startNativeLSP(t, dir)
	caps := "{}"
	if enc == lsp.UTF8 {
		caps = `{"general":{"positionEncodings":["utf-16","utf-8"]}}`
	}
	c.write(lspFrame(`{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"capabilities":` + caps + `}}`))
	var init struct {
		Capabilities struct {
			PositionEncoding string
			TextDocumentSync struct {
				OpenClose bool
				Change    int
			}
			DocumentFormattingProvider, DocumentSymbolProvider bool
		}
	}
	c.response("1", 0, &init)
	p := init.Capabilities
	if p.PositionEncoding != enc.String() || !p.TextDocumentSync.OpenClose || (p.TextDocumentSync.Change != 1 && p.TextDocumentSync.Change != 2) ||
		!p.DocumentFormattingProvider || !p.DocumentSymbolProvider {
		t.Fatalf("bad capabilities %+v", p)
	}
	const bad = "module app\r\nfunc foo()->i32{print_str(\"🔥\");return missing}\r\n"
	start := strings.Index(bad, "missing")
	want := lsp.Range{Start: lsp.ToPosition([]byte(bad), start, enc), End: lsp.ToPosition([]byte(bad), start+len("missing"), enc)}
	checkBad := func(version int) {
		t.Helper()
		ds := c.publication(uri, version)
		if len(ds) != 1 || ds[0].Code != "NAME_UNRESOLVED" || ds[0].Severity != 1 || ds[0].Source != "kern" || ds[0].Message == "" || ds[0].Range != want {
			t.Fatalf("want unresolved name at %+v, got %+v", want, ds)
		}
	}
	c.write(lspFrame(`{"jsonrpc":"2.0","method":"initialized","params":{}}`))
	open := lspFrame(fmt.Sprintf(`{"jsonrpc":"2.0","method":"textDocument/didOpen","params":{"textDocument":{"uri":%q,"version":1,"languageId":"kern","text":%q}}}`, uri, bad))
	split := strings.Index(open, "🔥") + 1
	c.write(open[:split], open[split:])
	checkBad(1)

	span, err := json.Marshal(want)
	if err != nil {
		t.Fatal(err)
	}
	c.write(lspFrame(fmt.Sprintf(`{"jsonrpc":"2.0","method":"textDocument/didChange","params":{"textDocument":{"uri":%q,"version":2},"contentChanges":[{"range":%s,"text":"0i32"}]}}`, uri, span)))
	if ds := c.publication(uri, 2); len(ds) != 0 {
		t.Fatalf("corrected edit still has diagnostics: %+v", ds)
	}
	fixed := []byte(strings.Replace(bad, "missing", "0i32", 1))
	c.write(lspFrame(fmt.Sprintf(`{"jsonrpc":"2.0","id":2,"method":"textDocument/formatting","params":{"textDocument":{"uri":%q},"options":{"tabSize":4,"insertSpaces":true}}}`, uri)))
	var edits []lsp.TextEdit
	c.response("2", 0, &edits)
	if len(edits) != 1 {
		t.Fatalf("expected one formatting edit, got %+v", edits)
	}
	e := edits[0]
	a, b := lsp.ToOffset(fixed, e.Range.Start, enc), lsp.ToOffset(fixed, e.Range.End, enc)
	if got := string(fixed[:a]) + e.NewText + string(fixed[b:]); got != "module app\nfunc foo() -> i32 { print_str(\"🔥\"); return 0i32 }\n" {
		t.Fatalf("formatting returned %q", got)
	}
	c.write(lspFrame(fmt.Sprintf(`{"jsonrpc":"2.0","id":3,"method":"textDocument/documentSymbol","params":{"textDocument":{"uri":%q}}}`, uri)))
	var symbols []lsp.DocumentSymbol
	c.response("3", 0, &symbols)
	if len(symbols) != 1 || symbols[0].Name != "foo" || symbols[0].Kind != 12 || symbols[0].SelectionRange != (lsp.Range{Start: lsp.Position{Line: 1, Character: 5}, End: lsp.Position{Line: 1, Character: 8}}) {
		t.Fatalf("wrong outline %+v", symbols)
	}

	c.write(lspFrame(fmt.Sprintf(`{"jsonrpc":"2.0","method":"textDocument/didChange","params":{"textDocument":{"uri":%q,"version":3},"contentChanges":[{"text":%q}]}}`, uri, bad)))
	checkBad(3)
	c.write(lspFrame(fmt.Sprintf(`{"jsonrpc":"2.0","method":"textDocument/didClose","params":{"textDocument":{"uri":%q}}}`, uri)))
	if ds := c.publication(uri, 0); len(ds) != 0 {
		t.Fatalf("close did not clear diagnostics: %+v", ds)
	}
	c.write(lspFrame(`{"jsonrpc":"2.0","id":4,"method":"shutdown"}`))
	c.response("4", 0, nil)
	c.write(lspFrame(`{"jsonrpc":"2.0","method":"exit"}`))
	c.wait(0)
	if b, err := os.ReadFile(path); err != nil || string(b) != disk {
		t.Fatalf("editor modified disk: %q %v", b, err)
	}
}

// A single editor notification can refresh several roots. The native server
// completes that refresh before the next request. Drain to a distinct reply
// so a duplicate publication cannot be mistaken for one from the next edit.
func (c *nativeLSP) refresh(id int, notification string) map[string]lsp.PublishDiagnosticsParams {
	c.t.Helper()
	barrier := fmt.Sprintf(`{"jsonrpc":"2.0","id":%d,"method":"textDocument/documentSymbol","params":{"textDocument":{"uri":"untitled:barrier"}}}`, id)
	c.write(lspFrame(notification) + lspFrame(barrier))
	got := map[string]lsp.PublishDiagnosticsParams{}
	for {
		m := c.read()
		if string(m.ID) == strconv.Itoa(id) && m.Error == nil && string(m.Result) == "[]" {
			return got
		}
		var p lsp.PublishDiagnosticsParams
		if m.Method != "textDocument/publishDiagnostics" || m.ID != nil || json.Unmarshal(m.Params, &p) != nil || p.Diagnostics == nil || p.URI == "" {
			c.t.Fatalf("unexpected frame before reply %d: %+v %.300s", id, m, m.Params)
		}
		if _, dup := got[p.URI]; dup {
			c.t.Fatalf("duplicate publication for %s before reply %d", p.URI, id)
		}
		got[p.URI] = p
	}
}

func TestSelfhostLSPOverlay(t *testing.T) {
	dir := t.TempDir()
	const disk = "module lib\nfunc Value() -> i32 { return missing }\n"
	for name, text := range map[string]string{
		"kern.mod":         `{"entry":"app.kern"}`,
		"lib/value.kern":   disk,
		"helper.kern":      "module app\nfunc helper() -> i32 { return 1i32 }\n",
		"helper_test.kern": "module app\nfunc test_helper() { expect(helper() == 1i32) }\n",
		"other.kern":       "module other\nfunc wrong() { no_such_call() }\n",
	} {
		path := filepath.Join(dir, name)
		if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(text), 0600); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Mkdir(filepath.Join(dir, "tools"), 0700); err != nil {
		t.Fatal(err)
	}
	uri := func(name string) string { return lsp.URIOf(filepath.Join(dir, name)) }
	app, tool, lib := uri("app.kern"), uri("tools/util.kern"), uri("lib/value.kern")
	helper, test := uri("helper.kern"), uri("helper_test.kern")
	open := func(u, text string) string {
		return fmt.Sprintf(`{"jsonrpc":"2.0","method":"textDocument/didOpen","params":{"textDocument":{"uri":%q,"version":1,"languageId":"kern","text":%q}}}`, u, text)
	}
	closeDoc := func(u string) string {
		return fmt.Sprintf(`{"jsonrpc":"2.0","method":"textDocument/didClose","params":{"textDocument":{"uri":%q}}}`, u)
	}
	change := func(v int, text string) string {
		return fmt.Sprintf(`{"jsonrpc":"2.0","method":"textDocument/didChange","params":{"textDocument":{"uri":%q,"version":%d},"contentChanges":[{"text":%q}]}}`, lib, v, text)
	}
	c := startNativeLSP(t, dir)
	c.write(lspFrame(`{"jsonrpc":"2.0","id":1,"method":"initialize","params":{}}`))
	c.response("1", 0, &struct{}{})
	// Version zero denotes a disk file or an empty publication after close.
	versions := map[string]int{app: 1, helper: 0, test: 0, lib: 0}
	check := func(id int, notification string, badLib bool) {
		t.Helper()
		got := c.refresh(id, notification)
		if len(got) != len(versions) {
			t.Fatalf("refresh %d: got %+v, want URIs %v", id, got, versions)
		}
		for u, v := range versions {
			p, ok := got[u]
			if !ok || v == 0 && p.Version != nil || v != 0 && (p.Version == nil || *p.Version != v) {
				t.Fatalf("refresh %d: expected %s version %d, got %+v", id, u, v, p)
			}
			if u == lib && badLib {
				if len(p.Diagnostics) != 1 || p.Diagnostics[0].Code != "NAME_UNRESOLVED" {
					t.Fatalf("refresh %d: lost library diagnostic %+v", id, p)
				}
			} else if len(p.Diagnostics) != 0 {
				t.Fatalf("refresh %d: unexpected diagnostics %+v", id, p)
			}
		}
	}
	// Neither root exists on disk. Both import the same library file.
	check(2, open(app, "module app\nimport \"lib\"\nfunc main() -> i32 { return lib.Value() + helper() }\n"), true)
	versions[tool] = 1
	check(3, open(tool, "module tools\nimport \"lib\"\nfunc get() -> i32 { return lib.Value() }\n"), true)
	versions[lib] = 1
	const good = "module lib\nfunc Value() -> i32 { return 42i32 }\n"
	check(4, open(lib, good), false)
	versions[lib] = 2
	check(5, change(2, strings.Replace(disk, "missing", "another_bad_name", 1)), true)
	versions[lib] = 3
	check(6, change(3, good), false)

	// A reversed second range must discard the entire notification, even
	// its first valid replacement. Closing one root forces a fresh check
	// of the surviving document text and version.
	c.write(lspFrame(fmt.Sprintf(`{"jsonrpc":"2.0","method":"textDocument/didChange","params":{"textDocument":{"uri":%q,"version":4},"contentChanges":[{"text":%q},{"text":"ignored","range":{"start":{"line":1,"character":8},"end":{"line":1,"character":5}}}]}}`, lib, disk)))
	m := c.read()
	var warning struct {
		Type    int
		Message string
	}
	if m.Method != "window/logMessage" || json.Unmarshal(m.Params, &warning) != nil || warning.Type != 2 || warning.Message == "" {
		t.Fatalf("missing reversed change warning: %s %s", m.Method, m.Params)
	}
	versions[app] = 0
	check(7, closeDoc(app), false)
	delete(versions, app)
	delete(versions, helper)
	delete(versions, test)
	versions[lib] = 0
	check(8, closeDoc(lib), true)
	versions[tool] = 0
	check(9, closeDoc(tool), false)
	c.write(lspFrame(`{"jsonrpc":"2.0","id":10,"method":"shutdown"}`))
	c.response("10", 0, nil)
	c.write(lspFrame(`{"jsonrpc":"2.0","method":"exit"}`))
	c.wait(0)
	if b, err := os.ReadFile(filepath.Join(dir, "lib/value.kern")); err != nil || string(b) != disk {
		t.Fatalf("changed library on disk: %q %v", b, err)
	}
}

func TestSelfhostLSPQuickFix(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "unsaved.kern")
	uri := lsp.URIOf(path)
	c := startNativeLSP(t, dir)
	c.write(lspFrame(`{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"capabilities":{"textDocument":{"codeAction":{"codeActionLiteralSupport":{"codeActionKind":{"valueSet":["quickfix"]}}}}}}}`))
	c.response("1", 0, &struct{}{})
	const text = "module app\nfunc f(v: Vec[u64]) { }\n"
	c.write(lspFrame(fmt.Sprintf(`{"jsonrpc":"2.0","method":"textDocument/didOpen","params":{"textDocument":{"uri":%q,"version":1,"languageId":"kern","text":%q}}}`, uri, text)))
	ds := c.publication(uri, 1)
	if len(ds) != 1 || ds[0].Code != "PARAM_OWN_REQUIRED" {
		t.Fatalf("diagnostics %+v", ds)
	}
	actions := func(id, line int, only string) []lsp.CodeAction {
		t.Helper()
		c.write(lspFrame(fmt.Sprintf(`{"jsonrpc":"2.0","id":%d,"method":"textDocument/codeAction","params":{"textDocument":{"uri":%q},"range":{"start":{"line":0,"character":0},"end":{"line":%d,"character":0}},"context":{"only":[%q],"diagnostics":[]}}}`, id, uri, line, only)))
		var a []lsp.CodeAction
		c.response(strconv.Itoa(id), 0, &a)
		return a
	}
	if len(actions(2, 0, "quickfix")) != 0 || len(actions(3, 10, "refactor")) != 0 {
		t.Fatal("unrelated fixes")
	}
	a := actions(4, 10, "quickfix")
	if len(a) != 1 || len(a[0].Diagnostics) != 1 || a[0].Diagnostics[0].Code != ds[0].Code || a[0].Kind != "quickfix" || len(a[0].Edit.Changes[uri]) != 1 {
		t.Fatalf("actions %+v", a)
	}
	edit := a[0].Edit.Changes[uri][0]
	first := lsp.ToOffset([]byte(text), edit.Range.Start, lsp.UTF16)
	last := lsp.ToOffset([]byte(text), edit.Range.End, lsp.UTF16)
	if text[:first]+edit.NewText+text[last:] != "module app\nfunc f(v: own Vec[u64]) { }\n" {
		t.Fatalf("wrong fix %+v", edit)
	}
	data, err := json.Marshal(edit.Range)
	if err != nil {
		t.Fatal(err)
	}
	c.write(lspFrame(fmt.Sprintf(`{"jsonrpc":"2.0","method":"textDocument/didChange","params":{"textDocument":{"uri":%q,"version":2},"contentChanges":[{"range":%s,"text":%q}]}}`, uri, data, edit.NewText)))
	if len(c.publication(uri, 2)) != 0 || len(actions(5, 10, "quickfix")) != 0 {
		t.Fatal("stale fixes")
	}
	c.write(lspFrame(`{"jsonrpc":"2.0","id":6,"method":"shutdown"}`) + lspFrame(`{"jsonrpc":"2.0","method":"exit"}`))
	c.response("6", 0, nil)
	c.wait(0)
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatalf("unexpected on-disk file: %v", err)
	}
}
