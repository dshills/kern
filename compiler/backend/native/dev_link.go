package native

import (
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
)

type linkPlan struct {
	linker        string
	before, after []string
}

// Let Clang choose startup objects, library paths, SDK and target flags
// while the runtime and code units compile. Ask anew on every build.
// Clang checks that its inputs exist even for -###. The app objects and
// runtime are one contiguous group of ordinary .o inputs, so a single
// private placeholder stands in for the group until codegen finishes.
func planDevLink(clang, linker, dir, out string, linkArgs func([]string) []string) *linkPlan {
	if runtime.GOOS != "linux" && runtime.GOOS != "darwin" {
		return nil
	}
	input := filepath.Join(dir, "inputs.o")
	if os.WriteFile(input, nil, 0o600) != nil {
		return nil
	}
	args := append([]string{"-###"}, linkArgs([]string{input})...)
	if linker != "" {
		args = append(args, "--ld-path="+linker)
	}
	cmd := exec.Command(clang, args...)
	var job strings.Builder
	cmd.Stderr = &job
	if cmd.Run() != nil {
		return nil
	}
	return parseLink(job.String(), linker, input, out)
}

// Clang's dry run is diagnostic text. Accept only one fully quoted job,
// with an unambiguous output and input slot. Never interpret escapes or
// run a shell. Anything unfamiliar goes through the regular Clang driver.
func parseLink(job, linker, input, out string) *linkPlan {
	var command []string
	for line := range strings.SplitSeq(job, "\n") {
		if line == "" || strings.HasPrefix(line, "Target: ") || strings.HasPrefix(line, "Thread model: ") ||
			strings.HasPrefix(line, "InstalledDir: ") || strings.HasPrefix(line, "Configuration file: ") ||
			(!strings.HasPrefix(line, " ") && strings.Contains(line, "clang version ")) {
			continue
		}
		if command != nil || !strings.HasPrefix(line, ` "`) || !strings.HasSuffix(line, `"`) || len(line) < 4 {
			return nil
		}
		command = strings.Split(line[2:len(line)-1], `" "`)
	}
	if len(command) < 4 || !filepath.IsAbs(command[0]) {
		return nil
	}
	if linker != "" {
		if command[0] != linker {
			return nil
		}
	} else if command[0] != "/usr/bin/ld" {
		return nil
	}
	slot, output := 0, false
	for i, arg := range command {
		if strings.ContainsAny(arg, "\\\"\r\x00") || strings.HasPrefix(arg, "@") {
			return nil
		}
		switch arg {
		case input:
			if slot != 0 {
				return nil
			}
			slot = i
		case "-o":
			if output || i+1 >= len(command) || command[i+1] != out {
				return nil
			}
			output = true
		}
	}
	if !output || slot == 0 || out == input {
		return nil
	}
	return &linkPlan{linker: command[0], before: command[1:slot], after: command[slot+1:]}
}

func (p *linkPlan) run(inputs []string) bool {
	args := slices.Concat(p.before, inputs, p.after)
	return exec.Command(p.linker, args...).Run() == nil
}
