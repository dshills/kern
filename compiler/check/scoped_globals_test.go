package check_test

import (
	"strings"
	"testing"
)

const scopedGlobals = `module t
struct Row { a: u8; b: [4]u8 }
thread_local data: [8]u8 = zero()
thread_local row: Row = zero()
const Head: edit[]u8 = data[0usize:4usize]
const Tail: edit[]u8 = data[4usize:8usize]
const Same: edit[]u8 = Head
func seen(x: view[]u8) -> view[]u8 { return x }
const Seen: view[]u8 = seen(Head)
func look(x: view[]u8) {}
func fill(x: edit[]u8) { x[0usize] = 1u8 }
func peek(x: view[Row]) {}
func bump(x: edit[Row]) { x.a = 1u8 }
func set(x: edit[u8]) { x = 1u8 }
func both(x: edit[]u8, y: edit[]u8) {}
func run(f: closure()) { f() }
`

// A thread_local outlives every scope its thread opens (Rules 5.5.3 and 6.5).
// Neither its first mention in the function nor one in another function,
// whose symbols are numbered separately, says where its storage is declared.
func TestScopedWorkerBorrowsGlobal(t *testing.T) {
	const mention = "row.a = 0u8; data[0usize] = 0u8; "
	const numbered = "func earlier() { a := 0u8; b := 0u8; c := 0u8; d := 0u8; " + mention + "}\n"
	for _, tc := range []struct{ body, code string }{
		{"j := s.spawn(peek, row)", ""},
		{"j := s.spawn(bump, row)", ""},
		{"j := s.spawn(set, row.a)", ""},
		{"j := s.spawn(look, data)", ""},
		{"j := s.spawn(fill, data)", ""},
		{"j := s.spawn(look, data[0usize:4usize])", ""},
		{"j := s.spawn(look, Seen)", ""},
		{"with w := Head { j := s.spawn(fill, w) }", ""},
		{"with w := Same { j := s.spawn(fill, w) }", ""},
		{"with w := Seen { j := s.spawn(look, w) }", ""},
		{"with w := data[0usize:4usize] { j := s.spawn(look, w) }", ""},
		{"run(|| { j := s.spawn(peek, row) })", ""},
		// disjoint ranges, and a second scope after the join
		{"with w := Head { j := s.spawn(fill, w) }; with w := Tail { k := s.spawn(fill, w) }", ""},
		{"with q := thread.scope() { j := q.spawn(bump, row) }; row.a = 2u8", ""},
		// the worker's loan is still live until the scope joins
		{"j := s.spawn(bump, row); row.a = 2u8", "ACC_CONFLICT"},
		{"j := s.spawn(peek, row); row.a = 2u8", "ACC_CONFLICT"},
		{"j := s.spawn(bump, row); k := s.spawn(peek, row)", "ACC_CONFLICT"},
		{"with w := Head { j := s.spawn(fill, w) }; data[1usize] = 2u8", "ACC_CONFLICT"},
		{"with w := Head { j := s.spawn(fill, w) }; with w := Same { k := s.spawn(fill, w) }", "ACC_CONFLICT"},
		{"run(|| { j := s.spawn(peek, row) }); row.a = 2u8", "ACC_CONFLICT"},
		// the callee may call the closure again while its worker runs
		{"run(|| { j := s.spawn(bump, row) })", "ACC_CONFLICT"},
		{"while true { j := s.spawn(bump, row) }", "ACC_CONFLICT"},
		// a copy of the variable is storage of the scope's block
		{"c := row; j := s.spawn(peek, c)", "ACC_LIVE_ACROSS_SPAWN"},
		{"with q := thread.scope() { c := row; j := q.spawn(peek, c) }", "ACC_LIVE_ACROSS_SPAWN"},
		{"for v in data { j := s.spawn(set, v) }", "ACC_LIVE_ACROSS_SPAWN"},
	} {
		t.Run(tc.body, func(t *testing.T) {
			inside := "func main() { with s := thread.scope() { " + tc.body + " } }\n"
			before := "func main() { " + mention + "with s := thread.scope() { " + tc.body + " } }\n"
			for name, src := range map[string]string{
				"first used inside":        scopedGlobals + inside,
				"first used before":        scopedGlobals + before,
				"used by earlier function": scopedGlobals + numbered + inside,
				"both":                     scopedGlobals + numbered + before,
				"used by later function":   scopedGlobals + inside + numbered,
				// no constant numbers the variables before the bodies
				"declared last": "module t\n" + inside + strings.TrimPrefix(scopedGlobals, "module t\n"),
			} {
				ds := checkProgram(t, src)
				if tc.code == "" && len(ds) != 0 {
					t.Errorf("%s: %s", name, diagSummary(ds))
				}
				if tc.code != "" && (len(ds) != 1 || string(ds[0].Code) != tc.code) {
					t.Errorf("%s: want one %s, got %s", name, tc.code, diagSummary(ds))
				}
			}
		})
	}
}

// Without constants, nothing resolves the variable before the function does.
func TestScopedWorkerFirstMention(t *testing.T) {
	const decls = "module t\nthread_local n: u8 = 0u8\nfunc set(x: edit[u8]) { x = 1u8 }\n"
	for _, body := range []string{
		"with s := thread.scope() { j := s.spawn(set, n) }",
		"n = 2u8; with s := thread.scope() { j := s.spawn(set, n) }",
		"with s := thread.scope() { n = 2u8; j := s.spawn(set, n) }",
	} {
		if ds := checkProgram(t, decls+"func main() { "+body+" }\n"); len(ds) != 0 {
			t.Errorf("%s: %s", body, diagSummary(ds))
		}
	}
}
