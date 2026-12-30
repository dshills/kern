// Package target resolves the artifact requested by the host driver.
package target

import (
	"fmt"
	"strings"

	"github.com/dshills/kern/compiler/diag"
	"github.com/dshills/kern/compiler/project"
)

// Canonical core WebAssembly library triples.
const (
	Wasm32 = "wasm32-unknown-unknown"
	Wasm64 = "wasm64-unknown-unknown"
)

// Export describes an entry point, with binary Wasm value type codes.
type Export struct {
	Name            string
	Params, Results []byte
	File            string
	Span            diag.Span
	Function        string
}

// WasmStackDefault is the usable stack size for a library, excluding its guard.
const WasmStackDefault = 1 << 20

// Config is the effective selection. An empty Triple retains the ordinary
// host or bare-metal default until the relevant driver resolves it.
type Config struct {
	Triple     string
	Env        string
	StackBytes uint64
}

func (c Config) Library() bool { return IsWasm(c.Triple) }

// IsWasm recognizes exactly the two supported core library targets.
func IsWasm(name string) bool {
	switch Canonical(name) {
	case Wasm32, Wasm64:
		return true
	}
	return false
}

// Canonical must run before comparing a CLI target with an API request.
func Canonical(name string) string {
	switch name {
	case "wasm32":
		return Wasm32
	case "wasm64":
		return Wasm64
	}
	return name
}

// Resolve merges explicit settings with the project. An empty env means
// the caller has not selected one; in particular it is not explicitly hosted.
func Resolve(name, env string, stack int, m *project.Manifest) (Config, error) {
	if m != nil {
		if name == "" && m.Target != nil {
			name = *m.Target
		}
		if env == "" && m.Env != nil {
			env = *m.Env
		}
		if stack == 0 && m.StackBytes != nil {
			stack = *m.StackBytes
		}
	}
	c := Config{Triple: Canonical(name), Env: env}
	if !c.Library() {
		arch, _, _ := strings.Cut(name, "-")
		if arch == "wasm32" || arch == "wasm64" || env == "wasm" {
			return Config{}, fmt.Errorf("unsupported target %q with environment %q; use --target=%s or --target=%s for a WebAssembly library", name, env, Wasm32, Wasm64)
		}
		if env == "" {
			c.Env = "hosted"
		}
		return c, nil
	}
	if env != "" && env != "wasm" {
		return Config{}, fmt.Errorf("%s cannot use environment %q; use --env=wasm", c.Triple, env)
	}
	if m != nil && (m.Board != nil || m.LinkerScript != nil || m.Startup != nil || m.HeapBytes != nil) {
		return Config{}, fmt.Errorf("board, linker_script, startup and heap_bytes are invalid for %s", c.Triple)
	}
	if stack == 0 {
		stack = WasmStackDefault
	}
	if stack < project.StackBytesMin || stack > project.StackBytesMax {
		return Config{}, fmt.Errorf("%s stack size must be between %d and %d", c.Triple, project.StackBytesMin, project.StackBytesMax)
	}
	c.Env, c.StackBytes = "wasm", uint64(stack+15)&^15
	return c, nil
}
