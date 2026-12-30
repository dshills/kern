package tests

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"testing"

	"github.com/dshills/kern/compiler/diag"
)

// Use the reference writer to check the complete version-specific shape,
// including fields that must be absent rather than null or empty.
func TestSelfhostMachineRequest(t *testing.T) {
	dir, write, _ := selfhostJSONProject(t)
	write("kern.mod", `{"entry":"default.kern","target":"from-manifest"}`)
	write("default.kern", "module app\nfunc other() {}\n")
	write("π.kern", "module app\nfunc stop() { trap_kind(vacant) }\n")
	write("more.kern", "module app\nfunc idle() {}\n")
	const broken = "module app\nfunc f() -> i32 { return false }\n"
	write("bad.kern", broken)
	const multiple = `module app
func empty() { var x: u64; drop(x) }
func change(o: edit[Option[u64]]) {
    match o { Some(π) => { π = 1u64; o = None }; None => {} }
}
`
	write("multiple.kern", multiple)
	for _, version := range diag.Accepted {
		t.Run(version, func(t *testing.T) {
			verify := func(command string, files []string, result any, ds ...diag.Diagnostic) {
				t.Helper()
				body, err := json.Marshal(diag.Request{SchemaVersion: version, Command: command, Files: files, Target: "x86_64-unknown-linux-gnu"})
				if err != nil {
					t.Fatal(err)
				}
				status := 0
				if len(ds) > 0 {
					status = 2
				}
				got := sourceCommand(t, dir, body, status, command)
				var expected bytes.Buffer
				if err := diag.WriteAt(&expected, version, diag.Response{OK: status == 0, Result: result, Diagnostics: ds}); err != nil {
					t.Fatal(err)
				}
				var a, b map[string]any
				if json.Unmarshal(got, &a) != nil || json.Unmarshal(expected.Bytes(), &b) != nil {
					t.Fatalf("invalid JSON: %s / %s", got, expected.Bytes())
				}
				// Kern and Go have different human wording. Require a message
				// on every version where the reference actually emits one.
				for i := range ds {
					if version != "0.2" {
						diagnostics, ok := a["diagnostics"].([]any)
						if !ok || len(diagnostics) != len(ds) {
							t.Fatalf("wrong diagnostic count: %s", got)
						}
						d, _ := diagnostics[i].(map[string]any)
						if msg, ok := d["message"].(string); !ok || msg == "" {
							t.Fatalf("missing message: %s", got)
						}
						d["message"] = ds[i].Message
					}
				}
				if !reflect.DeepEqual(a, b) {
					t.Fatalf("%s: got %s, want %s", body, got, expected.Bytes())
				}
			}
			files := []string{"π.kern", "more.kern"}
			verify("check", files, diag.CheckResult{Files: files})
			verify("show-effects", files, diag.ShowEffectsResult{
				Target: "x86_64-unknown-linux-gnu",
				Functions: []diag.FunctionEffects{
					{Name: "app.idle", Label: diag.LabelProven, TrapKinds: []string{}},
					{Name: "app.stop", Traps: true, Label: diag.LabelProven, TrapKinds: []string{"vacant"}},
				},
			})
			start := bytes.Index([]byte(broken), []byte("false"))
			d := diag.New("TYPE_MISMATCH", "bad.kern", diag.Span{Start: start, End: start + 5}, "mismatch")
			verify("check", []string{"bad.kern"}, diag.CheckResult{Files: []string{"bad.kern"}}, d)
			verify("show-effects", []string{"bad.kern"}, nil, d)
			// The second finding carries a related span. All offsets count
			// bytes, including the non-ASCII name in both occurrences.
			span := func(token string) diag.Span {
				i := bytes.Index([]byte(multiple), []byte(token))
				return diag.Span{Start: i, End: i + len(token)}
			}
			first := diag.New("INIT_UNINITIALIZED_READ", "multiple.kern", span("drop(x)"), "empty")
			at := span("o = None").Start
			second := diag.New("ACC_CONFLICT", "multiple.kern", diag.Span{Start: at, End: at + 1}, "conflict")
			editAt := span("π =").Start
			second.Related = []diag.Related{{Label: "the arm writes π here, which makes π an edit of the matched place", Start: editAt, End: editAt + len("π")}}
			verify("check", []string{"multiple.kern"}, diag.CheckResult{Files: []string{"multiple.kern"}}, first, second)
			verify("check", []string{"missing.kern"}, nil, diag.New("API_FILE_NOT_FOUND", "missing.kern", diag.Span{}, "missing"))
		})
	}
}

func TestSelfhostMachineRequestErrors(t *testing.T) {
	dir, write, _ := selfhostJSONProject(t)
	write("app.kern", "module app\n")
	for _, cmd := range []string{"check", "show-effects", "format", "apply-structured-edit"} {
		t.Run(cmd, func(t *testing.T) {
			const malformed = "API_MALFORMED_REQUEST"
			for _, tc := range []struct{ body, version, code string }{
				{"{", "0.6", malformed},
				{`{"schema_version":"0.2"} {}`, "0.6", malformed},
				{`{"schema_version":"0.2","files":[1]}`, "0.6", malformed},
				{`{"schema_version":"0.2","target":true}`, "0.6", malformed},
				{`{"schema_version":"0.2","roots":[3]}`, "0.6", malformed},
				{`{"schema_version":"0.2","span":{"file":"a","start":"1"}}`, "0.6", malformed},
				{`{"schema_version":"0.2","edit":{"ops":[{"at":1.5}]}}`, "0.6", malformed},
				{`{"schema_version":"0.2","command":"other"}`, "0.2", "API_UNKNOWN_COMMAND"},
				{`{"schema_version":"0.9","command":"other"}`, "0.6", "API_UNKNOWN_COMMAND"},
				{`{"schema_version":"0.9"}`, "0.6", "API_UNSUPPORTED_SCHEMA"},
				{`{}`, "0.6", "API_UNSUPPORTED_SCHEMA"},
				{`{"schema_version":"0.2","files":[]}`, "0.2", "API_NO_FILES"},
			} {
				data := sourceCommand(t, dir, []byte(tc.body), 2, cmd)
				var resp diag.Response
				if json.Unmarshal(data, &resp) != nil || resp.OK || resp.Result != nil || resp.SchemaVersion != tc.version ||
					len(resp.Diagnostics) != 1 || resp.Diagnostics[0].Code != diag.Code(tc.code) ||
					bytes.Contains(data, []byte(`"message":`)) != (tc.version != "0.2") {
					t.Errorf("request %s: want %s at %s, got %.300s", tc.body, tc.code, tc.version, data)
				}
			}
		})
	}
}

func TestSelfhostMachineRequestSelection(t *testing.T) {
	dir, write, _ := selfhostJSONProject(t)
	write("kern.mod", `{"entry":"default.kern"}`)
	write("default.kern", "module app\nfunc other() {}\n")
	write("app.kern", "module app\nfunc main() {}\n")
	for _, tc := range []struct{ body, file, version string }{
		{" \r\n\t", "default.kern", "0.6"},
		{`{"schema_version":"0.4","files":null}`, "default.kern", "0.4"},
		{`{"schema_version":"0.3","files":["app.kern"],"extra":1}`, "app.kern", "0.3"},
		{fmt.Sprintf(`{"schema_version":"0.5","files":[%q]}`, filepath.Join(dir, "app.kern")), filepath.Join(dir, "app.kern"), "0.5"},
	} {
		data := sourceCommand(t, dir, []byte(tc.body), 0, "check", "--json")
		var result diag.CheckResult
		r := diag.Response{Result: &result}
		if json.Unmarshal(data, &r) != nil || !r.OK || r.SchemaVersion != tc.version || !reflect.DeepEqual(result.Files, []string{tc.file}) {
			t.Fatalf("%s: %.400s", tc.body, data)
		}
	}
	for _, cmd := range []string{"check", "show-effects"} {
		data := sourceCommand(t, dir, []byte("ignored"), 0, cmd, "app.kern")
		if !bytes.Contains(data, []byte(`"ok":true`)) || bytes.Contains(data, []byte("default.kern")) {
			t.Fatal(string(data))
		}
		body := []byte(`{"schema_version":"0.2","target":"other","files":["missing.kern"]}`)
		data = sourceCommand(t, dir, body, 2, cmd, "--target=host")
		if !bytes.Contains(data, []byte(`"schema_version":"0.2"`)) || !bytes.Contains(data, []byte("API_TARGET_CONFLICT")) {
			t.Fatal(string(data))
		}
	}
	// Only check loads tests from the requested module.
	if err := os.Mkdir(filepath.Join(dir, "sub"), 0700); err != nil {
		t.Fatal(err)
	}
	write("sub/mod.kern", "module sub\nfunc ping() {}\n")
	write("sub/mod_test.kern", "module sub\nfunc test_broken() { missing() }\n")
	body := []byte(`{"schema_version":"0.6","files":["sub/mod.kern"]}`)
	if data := sourceCommand(t, dir, body, 2, "check"); !bytes.Contains(data, []byte("sub/mod_test.kern")) || !bytes.Contains(data, []byte("NAME_UNRESOLVED")) {
		t.Fatal(string(data))
	}
	if data := sourceCommand(t, dir, body, 0, "show-effects"); !bytes.Contains(data, []byte("sub.ping")) {
		t.Fatal(string(data))
	}
}

func TestSelfhostRequestManifest(t *testing.T) {
	dir, write, run := selfhostJSONProject(t)
	write("app.kern", "module app\nfunc main() {}\n")
	for _, manifest := range []string{"", " \r\n\t", `{"schema_version":"0.2"}`, `{"entry":12,"entry":"app.kern","opt":false,"opt":"debug"}`} {
		write("kern.mod", manifest)
		run(0, &diag.CheckResult{}, "check", "app.kern")
		run(0, &diag.FormatResult{}, "format", "app.kern")
		data := sourceCommand(t, dir, []byte(`{"schema_version":"0.5","files":["app.kern"]}`), 0, "show-effects")
		if !bytes.Contains(data, []byte(`"schema_version":"0.5"`)) {
			t.Fatal(string(data))
		}
	}
	write("kern.mod", `{"schema_version":"0.2","entry":null,"entry":"app.kern"}`)
	if data := sourceCommand(t, dir, []byte(`{"schema_version":"0.4"}`), 0, "check"); !bytes.Contains(data, []byte(`"schema_version":"0.4"`)) {
		t.Fatal(string(data))
	}
	for _, bad := range []string{`{"entry":"app.kern","schema_version":"0.7"}`, `{"entry":"app.kern","entry":0}`, " \n"} {
		write("kern.mod", bad)
		data := sourceCommand(t, dir, []byte(`{"schema_version":"0.2"}`), 2, "check")
		if !bytes.Contains(data, []byte(`"schema_version":"0.2"`)) || !bytes.Contains(data, []byte("PROJECT_INVALID")) || bytes.Contains(data, []byte(`"message":`)) {
			t.Fatal(string(data))
		}
	}
}

func TestSelfhostVersion(t *testing.T) {
	dir := t.TempDir()
	data := sourceCommand(t, dir, []byte("ignored"), 0, "version")
	var resp struct {
		Schema      string `json:"schema_version"`
		OK          bool
		Result      map[string]json.RawMessage
		Diagnostics []diag.Diagnostic
	}
	if json.Unmarshal(data, &resp) != nil || !resp.OK || resp.Schema != diag.SchemaVersion || resp.Diagnostics == nil || len(resp.Diagnostics) != 0 || len(resp.Result) != 6 {
		t.Fatal(string(data))
	}
	for field, want := range map[string]any{"version": "devel", "go": "", "commit": "", "os": runtime.GOOS, "arch": runtime.GOARCH, "schema_versions": diag.Accepted} {
		b, err := json.Marshal(want)
		if err != nil || !bytes.Equal(resp.Result[field], b) {
			t.Fatalf("%s: want %s, got %s", field, b, data)
		}
	}
	for _, args := range [][]string{{"version", "--human"}, {"version", "--human", "--human"}, {"--version"}} {
		data := sourceCommand(t, dir, nil, 0, args...)
		if string(data) != "kern devel (self-hosted, "+runtime.GOOS+"/"+runtime.GOARCH+")\n" {
			t.Fatal(string(data))
		}
	}
	for _, args := range [][]string{{"version", "--json"}, {"version", "file"}, {"--version", "--human"}} {
		data := sourceCommand(t, dir, nil, 2, args...)
		if !bytes.Contains(data, []byte("CLI_INVALID_FLAGS")) {
			t.Fatal(string(data))
		}
	}
}

// An editor should be able to pass a check's file list and fix straight
// back, even when the manifest points to a different program.
func TestSelfhostMachineRepair(t *testing.T) {
	dir, write, _ := selfhostJSONProject(t)
	write("kern.mod", `{"entry":"default.kern"}`)
	write("default.kern", "module app\nfunc other() {}\n")
	const name = "π app.kern"
	const src = "module app\nfunc size(v: view[Vec[u8]]) -> usize { return v.lenn() }\n"
	for _, version := range diag.Accepted {
		write(name, src)
		body, err := json.Marshal(diag.Request{SchemaVersion: version, Command: "check", Files: []string{name}})
		if err != nil {
			t.Fatal(err)
		}
		data := sourceCommand(t, dir, body, 2, "check")
		var checked diag.CheckResult
		r := diag.Response{Result: &checked}
		if json.Unmarshal(data, &r) != nil || r.SchemaVersion != version || len(r.Diagnostics) != 1 || r.Diagnostics[0].Fix == nil {
			t.Fatalf("%s: missing fix: %.500s", version, data)
		}
		edit, err := json.Marshal(diag.Request{SchemaVersion: r.SchemaVersion, Command: "apply-structured-edit", Files: checked.Files, Edit: r.Diagnostics[0].Fix})
		if err != nil {
			t.Fatal(err)
		}
		resp, result := editExchange(t, dir, edit, 0)
		if resp.SchemaVersion != version || len(resp.Diagnostics) != 0 || result.Applied != 1 || len(result.Files) != 1 || result.Files[0].File != name {
			t.Fatalf("%s: %+v, %+v", version, resp, result)
		}
		if disk, err := os.ReadFile(filepath.Join(dir, name)); err != nil || string(disk) != src {
			t.Fatalf("preview changed source: %v", err)
		}
		write(name, result.Files[0].Source)
		sourceCommand(t, dir, body, 0, "check")
	}
}
