package tests

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/dshills/kern/compiler/backend/native"
	"github.com/dshills/kern/compiler/project"
)

// kawkCase is one case of examples/kawk/corpus: an AWK program, what it is
// run with, and what the system awk printed and returned for it
// (examples/kawk/corpus/README.md).
type kawkCase struct {
	name   string
	prog   string // cases/NAME.awk
	status int    // the exit status awk gave
	host   bool   // its record holds the output of macOS's own commands
}

// kawkCaseLimit is how long one case may take: the limit record.py gives
// the system awk.
const kawkCaseLimit = 20 * time.Second

// kawkCases reads status.txt, which names every case, and checks that the
// case files and the list agree.
func kawkCases(t *testing.T, corpus string) []kawkCase {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(corpus, "status.txt"))
	if err != nil {
		t.Fatal(err)
	}
	if len(bytes.TrimSpace(b)) == 0 {
		t.Fatal("status.txt is empty: run record.py")
	}
	var cases []kawkCase
	listed := map[string]bool{}
	for i, line := range strings.Split(strings.TrimRight(string(b), "\n"), "\n") {
		f := strings.Fields(line)
		if len(f) != 3 || (f[2] != "host" && f[2] != "-") {
			t.Fatalf("status.txt line %d: want `name status host|-`, have %q", i+1, line)
		}
		status, err := strconv.Atoi(f[1])
		if err != nil {
			t.Fatalf("status.txt line %d: %v", i+1, err)
		}
		c := kawkCase{name: f[0], prog: filepath.Join(corpus, "cases", f[0]+".awk"), status: status, host: f[2] == "host"}
		for _, need := range []string{c.prog, strings.TrimSuffix(c.prog, ".awk") + ".out"} {
			if _, err := os.Stat(need); err != nil {
				t.Fatalf("status.txt names %s: %v", f[0], err)
			}
		}
		listed[f[0]] = true
		cases = append(cases, c)
	}
	progs, _ := filepath.Glob(filepath.Join(corpus, "cases", "*.awk"))
	for _, p := range progs {
		if name := strings.TrimSuffix(filepath.Base(p), ".awk"); !listed[name] {
			t.Fatalf("case %s is not in status.txt: run record.py", name)
		}
	}
	return cases
}

// kawkCommand is the arguments and the standard input of a case run in
// workdir, as record.py's command builds them: the options before a line
// "--" of NAME.args go before -f, the operands after it; @IN in an operand
// is the case's input, copied into the working directory as in.txt;
// @PROG2 is prog2.awk.
func kawkCommand(corpus string, c kawkCase, workdir string) (args []string, stdin string, err error) {
	base := strings.TrimSuffix(c.prog, ".awk")
	stdin = base + ".in"
	if _, e := os.Stat(stdin); e != nil {
		stdin = filepath.Join(corpus, "input.txt")
	}
	var opts, opers []string
	if b, e := os.ReadFile(base + ".args"); e == nil {
		lines := strings.Split(string(b), "\n")
		if n := len(lines); n > 0 && lines[n-1] == "" {
			lines = lines[:n-1]
		}
		opers = lines
		for i, l := range lines {
			if l == "--" {
				opts, opers = lines[:i], lines[i+1:]
				break
			}
		}
	}
	copied := false
	for i, o := range opers {
		if strings.Contains(o, "@IN") {
			if !copied {
				in, e := os.ReadFile(stdin)
				if e != nil {
					return nil, "", e
				}
				if e := os.WriteFile(filepath.Join(workdir, "in.txt"), in, 0o644); e != nil {
					return nil, "", e
				}
				copied = true
			}
			opers[i] = strings.ReplaceAll(o, "@IN", "in.txt")
		}
	}
	for i, o := range opts {
		opts[i] = strings.ReplaceAll(o, "@PROG2", filepath.Join(corpus, "prog2.awk"))
	}
	args = append(append(append(args, opts...), "-f", c.prog), opers...)
	return args, stdin, nil
}

// runKawkCase runs one case and returns what is wrong with it, "" when its
// output and status are the record's.
func runKawkCase(corpus, kawk, scratch string, c kawkCase) string {
	// the directory is named as record.py names it: one case asks for it
	parent, err := os.MkdirTemp(scratch, "case-")
	if err != nil {
		return err.Error()
	}
	defer func() { _ = os.RemoveAll(parent) }()
	workdir := filepath.Join(parent, "kawkcase")
	if err := os.Mkdir(workdir, 0o755); err != nil {
		return err.Error()
	}
	args, stdinPath, err := kawkCommand(corpus, c, workdir)
	if err != nil {
		return err.Error()
	}
	want, err := os.ReadFile(strings.TrimSuffix(c.prog, ".awk") + ".out")
	if err != nil {
		return err.Error()
	}
	stdin, err := os.Open(stdinPath)
	if err != nil {
		return err.Error()
	}
	defer func() { _ = stdin.Close() }()

	ctx, cancel := context.WithTimeout(context.Background(), kawkCaseLimit)
	defer cancel()
	cmd := exec.CommandContext(ctx, kawk, args...)
	cmd.Dir = workdir
	cmd.Stdin = stdin
	var out, errOut bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &errOut
	cmd.Env = kawkEnv()
	// the case and whatever it starts are one process group, killed
	// together at the limit so that no command outlives its case
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.Cancel = func() error { return syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL) }
	cmd.WaitDelay = 2 * time.Second
	runErr := cmd.Run()
	if ctx.Err() != nil {
		return fmt.Sprintf("timed out after %s", kawkCaseLimit)
	}
	status := 0
	var ee *exec.ExitError
	switch {
	case errors.As(runErr, &ee):
		status = ee.ExitCode()
	case runErr != nil:
		return runErr.Error()
	}
	if status == c.status && bytes.Equal(out.Bytes(), want) {
		return ""
	}
	var msg strings.Builder
	fmt.Fprintf(&msg, "status %d, want %d", status, c.status)
	if !bytes.Equal(out.Bytes(), want) {
		a, b := bytes.Split(want, []byte("\n")), bytes.Split(out.Bytes(), []byte("\n"))
		for k := 0; k < len(a) || k < len(b); k++ {
			x, y := []byte("<none>"), []byte("<none>")
			if k < len(a) {
				x = a[k]
			}
			if k < len(b) {
				y = b[k]
			}
			if !bytes.Equal(x, y) {
				fmt.Fprintf(&msg, "; line %d: awk %.150q, kawk %.150q", k+1, x, y)
				break
			}
		}
	}
	if errOut.Len() > 0 {
		fmt.Fprintf(&msg, "; stderr %.200q", errOut.Bytes())
	}
	return msg.String()
}

// kawkEnv is the environment the records were made under.
func kawkEnv() []string {
	var env []string
	for _, kv := range os.Environ() {
		switch name, _, _ := strings.Cut(kv, "="); name {
		case "LC_ALL", "KAWK_TEST", "TZ", "POSIXLY_CORRECT":
		default:
			env = append(env, kv)
		}
	}
	return append(env, "LC_ALL=C", "KAWK_TEST=yes", "TZ=UTC")
}

// TestKawkCorpus runs examples/kawk, built natively at release, on every
// case of its corpus and compares the standard output and the exit status,
// byte for byte, with what the system awk gave when the case was recorded
// (specs/std-regex/SPEC.md R22). It needs no awk. The cases marked host
// start commands or read the environment, so their records hold what
// macOS's own commands print: they run on macOS and are skipped, and
// counted, everywhere else.
func TestKawkCorpus(t *testing.T) {
	if _, err := exec.LookPath("clang"); err != nil {
		t.Skip("no clang")
	}
	corpus, err := filepath.Abs(filepath.Join("..", "examples", "kawk", "corpus"))
	if err != nil {
		t.Fatal(err)
	}
	cases := kawkCases(t, corpus)

	_, files := loadFixture(t, filepath.Join("..", "examples", "kawk"))
	kawk := filepath.Join(t.TempDir(), "kawk")
	// the manifest's stack size is part of the program: an AWK function
	// calls itself 5,000 deep in some cases
	manifestPath := filepath.Join("..", "examples", "kawk", project.ManifestName)
	mb, err := os.ReadFile(manifestPath)
	if err != nil {
		t.Fatal(err)
	}
	manifest, mds := project.ParseManifest(manifestPath, mb)
	if len(mds) > 0 || manifest.StackBytes == nil {
		t.Fatalf("%s: %v (and it must give stack_bytes)", manifestPath, mds)
	}
	if ds, err := native.Build(files, kawk, native.Options{Opt: "release", StackBytes: uint64(*manifest.StackBytes)}); err != nil || len(ds) > 0 {
		t.Fatalf("building kawk: %v %v", err, ds)
	}

	runKawkCorpus(t, corpus, kawk, cases)
	runKawkBufferedRecords(t, kawk)
	runKawkReadErrors(t, kawk)
	runKawkWriteErrors(t, kawk)
	runKawkClosedPipe(t, kawk)
}

// Exercise a record spanning input fills, an empty record, and a final
// unterminated record. END must still see the last record after EOF.
func runKawkBufferedRecords(t *testing.T, kawk string) {
	t.Run("buffered_records", func(t *testing.T) {
		ctx, cancel := context.WithTimeout(context.Background(), kawkCaseLimit)
		defer cancel()
		cmd := exec.CommandContext(ctx, kawk, `{ print NR, FNR, NF, length($0), $1; $1 = "changed" }
END { print NR, NF, $0 }`)
		cmd.Stdin = strings.NewReader("first\nx " + strings.Repeat("a", 131072) + "\n\nlast line")
		want := "1 1 1 5 first\n2 2 2 131074 x\n3 3 0 0 \n4 4 2 9 last\n4 2 changed line\n"
		if got, err := cmd.CombinedOutput(); err != nil || string(got) != want {
			t.Fatalf("buffered records: got %q (%v), want %q", got, err, want)
		}
	})
}

// runKawkReadErrors runs kawk where reading fails: on a directory, opened
// as the standard input (which a corpus case cannot have) or by getline.
// The output and the status are the system awk's, and so is the input the
// message names.
func runKawkReadErrors(t *testing.T, kawk string) {
	t.Helper()
	for _, c := range []struct {
		name, prog  string
		operands    []string
		out, failed string
	}{
		{"main input", `{ print } END { print "end", NR }`, nil, "end 0\n", "/dev/stdin"},
		{"main input then a file", `{ print } END { print "end", NR }`, []string{"-", "a"}, "x\nend 1\n", "/dev/stdin"},
		{"plain getline and exit", `BEGIN { print (getline); exit 3 }`, nil, "0\n", "/dev/stdin"},
		{"getline from -", `BEGIN { print (getline v < "-"); print "after" }`, nil, "0\nafter\n", "/dev/stdin"},
		{"close -", `BEGIN { print (getline v < "-"); close("-"); print "not reached" }`, nil, "0\n", "-"},
		{"close /dev/stdin", `END { close("/dev/stdin"); print "not reached" }`, nil, "", "/dev/stdin"},
		{"getline from a directory", `BEGIN { print (getline v < "."); print "after" }`, nil, "0\nafter\n", "."},
		{"both", `BEGIN { getline v < "."; print (getline) }`, nil, "0\n", "/dev/stdin"},
	} {
		t.Run(c.name, func(t *testing.T) {
			dir := t.TempDir()
			if err := os.WriteFile(filepath.Join(dir, "a"), []byte("x\n"), 0o644); err != nil {
				t.Fatal(err)
			}
			stdin, err := os.Open(dir)
			if err != nil {
				t.Fatal(err)
			}
			defer func() { _ = stdin.Close() }()
			ctx, cancel := context.WithTimeout(context.Background(), kawkCaseLimit)
			defer cancel()
			cmd := exec.CommandContext(ctx, kawk, append([]string{c.prog}, c.operands...)...)
			cmd.Dir, cmd.Stdin, cmd.Env = dir, stdin, kawkEnv()
			var out, errOut bytes.Buffer
			cmd.Stdout, cmd.Stderr = &out, &errOut
			var ee *exec.ExitError
			if err := cmd.Run(); !errors.As(err, &ee) || ee.ExitCode() != 2 {
				t.Errorf("ended with %v, want status 2", err)
			}
			if out.String() != c.out {
				t.Errorf("printed %q, want %q", out.String(), c.out)
			}
			if want := "kawk: i/o error occurred on " + c.failed + "\n"; errOut.String() != want {
				t.Errorf("reported %q, want %q", errOut.String(), want)
			}
		})
	}
}

// runKawkWriteErrors runs kawk where writing fails, each time in a way that
// needs no full disk and does not depend on timing: a standard output that
// is open only for reading, a file that reaches the process's size limit,
// and a command that has closed its input before it is written to. What a
// case prints to /dev/stderr shows when the failure was met: writes are
// held back, so a short one fails only when it is flushed.
func runKawkWriteErrors(t *testing.T, kawk string) {
	t.Helper()
	const (
		// more than the size limit, less than kawk holds back
		long = `BEGIN { s = sprintf("%03000d", 1); `
		// c is open and its reader gone once the program goes on
		gone = `BEGIN { c = "exec 0<&-; : > gone"; printf "" | c; system("while ! test -e gone; do sleep 0.01; done"); `
		on   = ` print "on" > "/dev/stderr"`

		stdoutError = "kawk: write error on /dev/stdout\n"
		fileError   = "kawk: write error on f\n"
		pipeError   = "kawk: write error on exec 0<&-; : > gone\n"
	)
	for _, c := range []struct {
		name, prog string
		readOnly   bool   // the standard output is open only for reading
		out        string // the standard output, when it can be written
		errOut     string
		status     int
	}{
		{"stdout at the end", `BEGIN { print "x";` + on + ` }`, true, "", "on\n" + stdoutError, 2},
		{"stdout, nothing printed", `BEGIN { printf ""; exit 3 }`, true, "", "", 3},
		{"stdout over exit", `BEGIN { print "x"; exit 3 } END {` + on + ` }`, true, "", "on\n" + stdoutError, 2},
		{"stdout, no action", `NR < 3`, true, "", stdoutError, 2},
		{"stdout when the buffer fills", `BEGIN { while (i++ < 100000) print "xxxxxxxxxxxxxxx";` + on + ` } END {` + on + ` }`, true, "", stdoutError, 2},
		{"printf when the buffer fills", `BEGIN { while (i++ < 100000) printf "xxxxxxxxxxxxxxx";` + on + ` }`, true, "", stdoutError, 2},
		{"stdout by name", `BEGIN { print "x" > "/dev/stdout";` + on + ` }`, true, "", "on\n" + stdoutError, 2},
		{"stdout held over getline", `BEGIN { print "x"; while ((getline v < "in") > 0) n++; getline; print "y"; print n > "/dev/stderr" }`, true, "", "2\n" + stdoutError, 2},
		{"fflush", `BEGIN { print "x"; print fflush() > "/dev/stderr" }`, true, "", "0\n" + stdoutError, 2},
		{"fflush of the name, twice", `BEGIN { print "x"; print fflush("/dev/stdout"), fflush("/dev/stdout") > "/dev/stderr" }`, true, "", "-1 -1\n" + stdoutError, 2},
		{"print after fflush", `BEGIN { print "x"; fflush();` + on + `; print "y";` + on + ` }`, true, "", "on\n" + stdoutError, 2},
		{"print after system", `BEGIN { print "x"; print system("exit 4") > "/dev/stderr"; printf "y";` + on + ` }`, true, "", "4\n" + stdoutError, 2},
		{"command read", `BEGIN { print "x"; "echo hi" | getline v; print v > "/dev/stderr" }`, true, "", "hi\n" + stdoutError, 2},
		{"close of stdout", `BEGIN { print "x"; close("/dev/stdout");` + on + ` }`, true, "", stdoutError, 2},
		{"another error first", `BEGIN { print "x"; print 1 / 0 } END {` + on + ` }`, true, "", "kawk: division by zero\n", 2},
		{"another error after a failure", `BEGIN { print "x"; fflush(); print 1 / 0 } END {` + on + ` }`, true, "", "kawk: division by zero\n", 2},
		{"stdout and a file", long + `print "x"; print s > "f" }`, true, "", stdoutError, 2},
		{"close of a good stdout", `BEGIN { print "x"; print close("/dev/stdout"); print "y" }`, false, "x\n0\ny\n", "", 0},
		{"fflush of names", `BEGIN { print fflush("f"), fflush("/dev/stdout"), fflush(""); print 1 > "f"; print fflush("f"); getline v < "f"; print v }`, false, "-1 0 0\n0\n1\n", "", 0},
		{"fflush of the record", `{ print > "f"; print fflush($0); getline v < "f"; print v; exit }`, false, "0\na\n", "", 0},
		{"file at the end", long + `print "x"; print s > "f"; print "y" } END { print "z" }`, false, "x\ny\nz\n", fileError, 2},
		{"file by printf", long + `printf "%s", s > "f"; print "y" }`, false, "y\n", fileError, 2},
		{"file when the buffer fills", long + `print "x"; while (i++ < 100) print s > "f"; print "no" } END { print "no" }`, false, "x\n", fileError, 2},
		{"file at close", long + `print s > "f"; print "x"; close("f"); print "no" }`, false, "x\n", fileError, 2},
		{"file appended to", long + `print "x" > "f"; close("f"); print s >> "f"; print "y"; close("f"); print "no" }`, false, "y\n", fileError, 2},
		{"file at fflush", long + `print s > "f"; print fflush("f"); print "x"; print "y" > "f"; print "no" }`, false, "-1\nx\n", fileError, 2},
		{"file at system", long + `print s > "f"; print system("exit 4"); print "y" > "f"; print "no" }`, false, "4\n", fileError, 2},
		{"file over exit", long + `print s > "f"; exit 3 }`, false, "", fileError, 2},
		{"two files", long + `print s > "f"; print s > "g" }`, false, "", fileError, 2},
		{"command at the end", gone + `print "x" | c; print "y" } END { print "z" }`, false, "y\nz\n", pipeError, 2},
		{"command by printf", gone + `printf "x" | c; print "y" }`, false, "y\n", pipeError, 2},
		{"command when the buffer fills", gone + `while (i++ < 10000) print "xxxxxxxxxxxxxxx" | c; print "no" }`, false, "", pipeError, 2},
		{"command at close", gone + `print "x" | c; print "y"; close(c); print "no" }`, false, "y\n", pipeError, 2},
		{"command not written to", gone + `print close(c) }`, false, "0\n", "", 0},
	} {
		t.Run("write/"+c.name, func(t *testing.T) {
			dir := t.TempDir()
			if err := os.WriteFile(filepath.Join(dir, "in"), []byte("a\nb\n"), 0o444); err != nil {
				t.Fatal(err)
			}
			in, err := os.Open(filepath.Join(dir, "in"))
			if err != nil {
				t.Fatal(err)
			}
			defer func() { _ = in.Close() }()
			ctx, cancel := context.WithTimeout(context.Background(), kawkCaseLimit)
			defer cancel()
			// the limit is one block, 512 or 1024 bytes as the shell has it;
			// with the signal ignored, a write past it is an error. SIGPIPE
			// is left as it is: a command's pipe never raises it
			cmd := exec.CommandContext(ctx, "/bin/sh", "-c", `trap '' XFSZ; ulimit -f 1; exec "$0" "$1"`, kawk, c.prog)
			cmd.Dir, cmd.Stdin, cmd.Env = dir, in, kawkEnv()
			cmd.WaitDelay = 2 * time.Second
			var out, errOut bytes.Buffer
			cmd.Stdout, cmd.Stderr = &out, &errOut
			if c.readOnly {
				ro, err := os.Open(filepath.Join(dir, "in"))
				if err != nil {
					t.Fatal(err)
				}
				defer func() { _ = ro.Close() }()
				cmd.Stdout = ro
			}
			err = cmd.Run()
			var ee *exec.ExitError
			if err != nil && !errors.As(err, &ee) {
				t.Fatal(err)
			}
			if got := cmd.ProcessState.ExitCode(); got != c.status {
				t.Errorf("ended with status %d, want %d", got, c.status)
			}
			if out.String() != c.out {
				t.Errorf("printed %q, want %q", out.String(), c.out)
			}
			if errOut.String() != c.errOut {
				t.Errorf("reported %q, want %q", errOut.String(), c.errOut)
			}
		})
	}
}

// runKawkClosedPipe runs kawk with a standard output whose reader is gone.
// With SIGPIPE ignored the write is an error, reported as any other; with
// the default action the signal ends the program and nothing is reported.
func runKawkClosedPipe(t *testing.T, kawk string) {
	t.Helper()
	for _, c := range []struct {
		name, trap string
		signaled   bool
		errOut     string
	}{
		{"SIGPIPE ignored", `trap '' PIPE; `, false, "kawk: write error on /dev/stdout\n"},
		{"SIGPIPE default", ``, true, ""},
	} {
		t.Run("closed pipe/"+c.name, func(t *testing.T) {
			r, w, err := os.Pipe()
			if err != nil {
				t.Fatal(err)
			}
			_ = r.Close()
			defer func() { _ = w.Close() }()
			ctx, cancel := context.WithTimeout(context.Background(), kawkCaseLimit)
			defer cancel()
			cmd := exec.CommandContext(ctx, "/bin/sh", "-c", c.trap+`exec "$0" "$1"`, kawk, `BEGIN { print "x" }`)
			cmd.Env = kawkEnv()
			var errOut bytes.Buffer
			cmd.Stdout, cmd.Stderr = w, &errOut
			err = cmd.Run()
			var ee *exec.ExitError
			if !errors.As(err, &ee) {
				t.Fatalf("ended with %v, want a failure", err)
			}
			ws, ok := ee.Sys().(syscall.WaitStatus)
			if !ok {
				t.Fatalf("no wait status in %T", ee.Sys())
			}
			if c.signaled {
				if !ws.Signaled() || ws.Signal() != syscall.SIGPIPE {
					t.Errorf("ended with %v, want SIGPIPE", err)
				}
			} else if ws.ExitStatus() != 2 {
				t.Errorf("ended with %v, want status 2", err)
			}
			if errOut.String() != c.errOut {
				t.Errorf("reported %q, want %q", errOut.String(), c.errOut)
			}
		})
	}
}

// Both compiler implementations must satisfy the same independent records.
func runKawkCorpus(t *testing.T, corpus, kawk string, cases []kawkCase) {
	t.Helper()
	scratch := t.TempDir()
	type result struct {
		name, what string
	}
	var (
		mu      sync.Mutex
		failed  []result
		ran     int
		skipped int
	)
	queue := make(chan kawkCase)
	var wg sync.WaitGroup
	for range testJobs(t) {
		wg.Go(func() {
			for c := range queue {
				what := runKawkCase(corpus, kawk, scratch, c)
				mu.Lock()
				ran++
				if what != "" {
					failed = append(failed, result{c.name, what})
				}
				mu.Unlock()
			}
		})
	}
	for _, c := range cases {
		if c.host && runtime.GOOS != "darwin" {
			skipped++
			continue
		}
		queue <- c
	}
	close(queue)
	wg.Wait()

	sort.Slice(failed, func(i, j int) bool { return failed[i].name < failed[j].name })
	for _, f := range failed {
		t.Errorf("%s: %s", f.name, f.what)
	}
	t.Logf("%d cases run, %d differ, %d skipped (their records are macOS's own commands' output)", ran, len(failed), skipped)
}
