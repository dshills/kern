package tests

import (
	"context"
	"fmt"
	"math/rand"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"
	"unicode"

	"github.com/dshills/kern/compiler/testrun"
)

// Compare membership, including successful empty selections. A filter that
// silently runs no tests is more misleading than one that fails to compile.
func TestSelfhostNameFilter(t *testing.T) {
	_, write, run := selfhostJSONProject(t)
	write("app.kern", "module app\n")
	names := strings.Fields("test_a test_A test_k test_K test_s test_ſ test_π test_Π test_ππ test_Σ test_ς test_京 test_東京 test_a17 test_東京９ test_𐐀 test_𐐨 test_𐌀")
	var src strings.Builder
	src.WriteString("module app\n")
	for _, n := range names {
		fmt.Fprintf(&src, "func %s() {}\n", n)
	}
	write("app_test.kern", src.String())
	// This script name is valid in the shipped table even on older Go hosts.
	var script testrun.Result
	run(0, &script, "test", "--engine=interp", `--run=\p{Old_Italic}$`, "app.kern")
	if len(script.Tests) != 1 || script.Tests[0].Name != "app.test_𐌀" {
		t.Fatalf("Old Italic selected %v", script.Tests)
	}
	patterns := []string{
		"test_a(?i)?$", "p(?i)?(?s)", "a*(?i){2}", strings.Repeat("(", 1000) + "a" + strings.Repeat(")", 1000),
		`(?i)TEST_K$`, `(?i)test_π$`, `(?i)test_σ$`, `(?i)𐐀$`, `(?i)[a-z]$`,
		`\bapp\b\.\btest_\B`, `\Bπ\b`, `\b京$`, `\B$`, `\b\W\b`, `\b_\b`,
		`(?i:APP)\.test_(?-i:A)$`, `(?i)a(?-i)pp\.test_a$`, `(?miUs:APP)\.test_.+?$`,
		`^(?P<mod>app)\.(?<name>test_[π-ω]+)$`, `\Qapp.test_π\E+$`, `\Qapp.test_`,
		`[\W_]+$`, `[^\D]$`, `[[:^alpha:]]$`, `[[:word:]]$`, `(?i)\W$`,
		`test_[^π京]$`, `\pL+$`, `\p{Greek}+$`, `\p{Han}\p{Nd}$`, `\P{^Lu}$`,
		`(?i)[^\p{Lu}]$`, `[\p{Han}\p{Greek}]{1,2}$`, `\p{Deseret}$`,
		`\x{6771}京`, `\x{03c0}+$`, `\141$`, `\x41$`, `\_$`,
		`test_(π?|東|京){2}$`, `^(?:|app\.)+test_a$`, `a{01}`, `a{1000}`,
		`(a*)*b`, `(?i:Π|(?-i:京))+$`, `test_([A-Z]|[[:digit:]]){1,3}?$`,
		`(?i-:a)`, `(?=a)`, `(?P<>.)`, `\p{UnknownClass}`, `[\b]`, `\x{110000}`,
		`a{1001}`, `a{10000}`, `(a{50}){21}`, `\1`, `(?i)*`, `[\W-`, `a++`,
	}
	for _, pattern := range patterns {
		re, err := regexp.Compile(pattern)
		if err != nil {
			if ds := run(2, nil, "test", "--engine=interp", "--run="+pattern, "app.kern"); len(ds) != 1 || ds[0].Code != "CLI_INVALID_FLAGS" {
				t.Fatal(ds)
			}
			continue
		}
		var want, got []string
		for _, name := range names {
			if re.MatchString("app." + name) {
				want = append(want, "app."+name)
			}
		}
		var result testrun.Result
		run(0, &result, "test", "--engine=interp", "--opt=debug", "--run="+pattern, "app.kern")
		for _, item := range result.Tests {
			got = append(got, item.Name)
		}
		if !slices.Equal(got, want) {
			t.Errorf("pattern %q got %q, want %q", pattern, got, want)
		}
	}
}

// Exercise the same sources as the driver in a single process. Starting
// a new compiler for each expression would dwarf the cost of matching.
func TestSelfhostFilterDifferential(t *testing.T) {
	dir, write, _ := selfhostJSONProject(t)
	names := strings.Fields("app.test_a app.test_b app.test_A app.test_K app.test_s app.test_ſ app.test_π app.test_Π app.test_Σ app.test_ς app.test_京 app.test_東京 app.test_東京９ app.test_𐐀 app.test_𐐨 app.test_9 app.test_ß π.test_foo23 a.test_foo aa.b")
	var body strings.Builder
	for _, name := range names {
		fmt.Fprintf(&body, "if re.accepts(%q, sc) { buf.push(49u8) } else { buf.push(48u8) }\n", name)
	}
	write("main.kern", fmt.Sprintf(`module resolve
import "std/io"
func main() -> i32 {
    match io.read_stdin() {
        Err(e) => return 2i32
        Ok(data) => {
            buf := Vec[u8].new()
            re := TestFilter { pattern: None }
            sc := filter_scratch()
            lo := 0usize
            for i in 0usize..data.len() {
                if data.as_view()[i] != 10u8 { continue }
                if re.compile(data.as_view()[lo:i]) {
                    %s
                } else { buf.push(45u8) }
                buf.push(10u8)
                lo = i + 1usize
            }
            match io.write_stdout(buf.as_view()) { Ok(u) => return 0i32; Err(e) => return 3i32 }
        }
    }
}
`, body.String()))
	root, err := filepath.Abs("..")
	if err != nil {
		t.Fatal(err)
	}
	exe := filepath.Join(dir, "match")
	args := []string{"build", "--opt=release", "-o", exe, "main.kern"}
	for _, name := range []string{"filter.kern", "filter_class.kern", "filter_parse.kern", "filter_unicode.kern"} {
		data, err := os.ReadFile(filepath.Join(root, "selfhost", "resolve", name))
		if err != nil {
			t.Fatal(err)
		}
		write(name, string(data))
		args = append(args, name)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()
	build := exec.CommandContext(ctx, frontBinary(t), args...)
	build.Dir = dir
	build.Env = append(os.Environ(), "KERN_ROOT="+root)
	if output, err := build.CombinedOutput(); err != nil {
		t.Fatalf("%v: %.600s", err, output)
	}
	patterns := filterPatterns()
	cmd := exec.CommandContext(ctx, exe)
	cmd.Stdin = strings.NewReader(strings.Join(patterns, "\n") + "\n")
	output, err := cmd.Output()
	if err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(strings.TrimSuffix(string(output), "\n"), "\n")
	if len(lines) != len(patterns) {
		t.Fatalf("got %d rows for %d patterns", len(lines), len(patterns))
	}
	for i, p := range patterns {
		re, err := regexp.Compile(p)
		want := "-"
		if err == nil {
			row := make([]byte, len(names))
			for j, s := range names {
				row[j] = '0'
				if re.MatchString(s) {
					row[j] = '1'
				}
			}
			want = string(row)
		}
		if lines[i] != want {
			t.Fatalf("pattern %q got %q, want %q for %q", p, lines[i], want, names)
		}
	}
	t.Logf("compared %d patterns against %d names", len(patterns), len(names))
}

func filterPatterns() []string {
	var cases []string
	// The checked-in table uses Unicode 17. Go 1.25 carries Unicode 15
	// and rejects multiword scripts such as Old_Italic. Compare its
	// shared syntax below, without making its data the Unicode 17 oracle.
	if unicode.Version == "17.0.0" {
		for _, classes := range []map[string]*unicode.RangeTable{unicode.Categories, unicode.Scripts} {
			for name := range classes {
				for _, opt := range []string{"", "(?i)"} {
					cases = append(cases, opt+"\\p{"+name+"}$", opt+"\\P{"+name+"}$")
				}
			}
		}
		for name := range unicode.CategoryAliases {
			cases = append(cases, "\\p{"+name+"}$")
		}
		slices.Sort(cases)
	}
	r := rand.New(rand.NewSource(331))
	choose := func(s []string) string { return s[r.Intn(len(s))] }
	// Mix valid and invalid fragments to exercise rejection and parser state.
	atoms := strings.Fields(`a p . ? * + *? a? a{0} {1,2} {01} (?i) (?-i) (?i: (?: ( ) | ^ $ \b \B \s \w \D \pL \P{Han} [[:word:]] [^a] [\W\d] \Q \E π ς 京 Ａ [a-z] [a-π] [^π] (?s) [ [^ ] [[: - [: : ] \1 \x00 \x{123} _ \`)
	for range 50000 {
		s := ""
		for range 1 + r.Intn(10) {
			s += choose(atoms)
		}
		cases = append(cases, s)
	}
	// Also generate nested expressions that are always well formed.
	terms := strings.Fields(`a π s 𐐨 [ab] [^_a] [π-ω] [a-z] \w \W . \b \P{Latin} \pL \d [[:^lower:]] [[:^word:]] [[:space:]] (?:|a) (?:p|.)`)
	groups := strings.Fields(`( (?i: (?-i: (?:`)
	branches := strings.Fields(`|a |a* |π |\W | |. |[a-z] |\b`)
	counts := strings.Fields(`* + ? +? {0} {0,1} {0,3} {1,} {2,} {1,3} {2}`)
	starts := strings.Fields(`^ (?i) \b test_ _`)
	for range 18000 {
		s := choose(terms)
		for range 2 {
			s = choose(groups) + s + choose(branches) + ")" + choose(counts)
		}
		cases = append(cases, choose(starts)+s+"$")
	}
	for _, n := range []int{1000, 1001} {
		cases = append(cases, strings.Repeat("(", n)+"a"+strings.Repeat(")", n))
	}
	return cases
}
