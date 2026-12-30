package testrun

import (
	"testing"
	"time"
)

func TestRunProgramTimeout(t *testing.T) {
	mod, _ := lowerTests(t, map[string]string{"a.kern": `module t
func main() -> i32 {
    var i: u64 = 0u64
    while true { i = wrapping_add(i, 1u64) }
    return 0i32
}
`}, "debug")
	result, err := RunProgram(mod, "a.kern", ProgramOptions{Opt: "debug", Timeout: 50 * time.Millisecond})
	if err != nil || result.Outcome != "timeout" || result.Status != -1 {
		t.Fatal(result, err)
	}
}
