package tests

import (
	"bytes"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// Tests that std/toml and std/yaml share.

var configSelfhostModes = []struct {
	name string
	args []string
}{
	{"native-debug", []string{"--opt=debug"}},
	{"native-release", []string{"--opt=release"}},
	{"interp", []string{"--engine=interp"}},
}

// runConfigSelfhost runs a program with the self-hosted compiler bin and
// this checkout's standard library.
func runConfigSelfhost(t *testing.T, bin string, args []string, path string) []byte {
	t.Helper()
	args = append([]string{"run", "--root", ".."}, args...)
	cmd := exec.Command(bin, append(args, path)...)
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	if err := cmd.Run(); err != nil {
		t.Fatalf("%v: %v\n%s", args, err, stderr.String())
	}
	return stdout.Bytes()
}

// TestConfigSelfhostFixtures runs the TOML and YAML fixtures with the
// self-hosted compiler: KERN_FRONT, or one built from this checkout.
func TestConfigSelfhostFixtures(t *testing.T) {
	bin := frontBinary(t)
	for _, module := range []string{"toml", "yaml"} {
		paths, err := filepath.Glob(filepath.Join("run", module+"*.kern"))
		if err != nil || len(paths) == 0 {
			t.Fatalf("no %s fixtures: %v", module, err)
		}
		for _, path := range paths {
			want, err := os.ReadFile(strings.TrimSuffix(path, ".kern") + ".out")
			if err != nil {
				t.Fatal(err)
			}
			for _, m := range configSelfhostModes {
				t.Run(filepath.Base(path)+"/"+m.name, func(t *testing.T) {
					if got := runConfigSelfhost(t, bin, m.args, path); !bytes.Equal(got, want) {
						t.Fatalf("want:\n%s\ngot:\n%s", want, got)
					}
				})
			}
		}
	}
}

type docBlock struct {
	lang, code string
	line       int
}

// docBlocks returns the fenced code blocks of a guide.
func docBlocks(t *testing.T, path string) []docBlock {
	t.Helper()
	doc, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var blocks []docBlock
	open := false
	for i, line := range strings.Split(string(doc), "\n") {
		lang, fence := strings.CutPrefix(line, "```")
		switch {
		case fence && open:
			open = false
		case fence:
			open = true
			blocks = append(blocks, docBlock{lang: lang, line: i + 1})
		case open:
			blocks[len(blocks)-1].code += line + "\n"
		}
	}
	if open {
		t.Fatalf("%s: unclosed code fence", path)
	}
	return blocks
}

// TestConfigDocsExamples runs the guides' programs. Each is followed by the
// text it prints.
func TestConfigDocsExamples(t *testing.T) {
	for _, module := range []string{"toml", "yaml"} {
		path := filepath.Join("..", "docs", module+".md")
		blocks := docBlocks(t, path)
		examples := 0
		for i, b := range blocks {
			if b.lang != "kern" {
				continue
			}
			examples++
			if i+1 == len(blocks) || blocks[i+1].lang != module {
				t.Errorf("%s:%d: no %s block with the program's output", path, b.line, module)
				continue
			}
			got := string(interpretProgram(t, "example.kern", b.code))
			if want := blocks[i+1].code; got != want {
				t.Errorf("%s:%d: prints\n%s\nthe guide says\n%s", path, b.line, got, want)
			}
		}
		if examples == 0 {
			t.Errorf("%s has no Kern examples", path)
		}
	}
}
