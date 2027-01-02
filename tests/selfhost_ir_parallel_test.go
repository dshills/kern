package tests

import (
	"strings"
	"testing"

	"github.com/dshills/kern/compiler/lexer"
	"github.com/dshills/kern/compiler/source"
)

// hermeticStd lists the library modules that only compute. A program that
// imports any other module may use files, sockets, signals, child processes
// or the clock, so it keeps running with no sibling beside it. A module
// missing from this list costs time, never isolation.
var hermeticStd = func() map[string]bool {
	pure := map[string]bool{}
	for _, name := range strings.Fields(`
	animation ascii atlas base64 bigint bits bitset bvh bytes calendar
	checksum cli collections color compress csv cull decimal deque
	dynamics fmt fracture frustum geometry glob graph hex histogram ik
	json linalg lines map math motion noise occlusion pack path png pose
	ppm projectshadow regex ring sdf search set skeleton sort spatial
	spline stats str texture toml triangulate unicode units url utf8
	uuid varint wav yaml zip
	`) {
		pure[name] = true
	}
	return pure
}()

func hermeticSource(src []byte) bool {
	tokens, errs := lexer.Lex(src)
	if len(errs) != 0 {
		return false
	}
	for i, token := range tokens {
		if token.Kind != lexer.KwImport {
			continue
		}
		if i+1 >= len(tokens) || tokens[i+1].Kind != lexer.String {
			return false
		}
		name, std := strings.CutPrefix(tokens[i+1].Text, "std/")
		if !std || !hermeticStd[name] {
			return false
		}
	}
	return true
}

func hermeticFiles(files []*source.File) bool {
	for _, f := range files {
		if !hermeticSource(f.Bytes) {
			return false
		}
	}
	return len(files) > 0
}

// irSlots bounds the parallel subtests of one test by KERN_TEST_JOBS, in
// addition to the limit of go test -parallel.
type irSlots chan struct{}

func newIRSlots(t *testing.T) irSlots {
	t.Helper()
	return make(irSlots, testJobs(t))
}

// parallel resumes the subtest once every serial sibling has finished and a
// slot is free. Cleanup returns the slot, also after a failure.
func (s irSlots) parallel(t *testing.T) {
	t.Helper()
	t.Parallel()
	s <- struct{}{}
	t.Cleanup(func() { <-s })
}

func TestIRHermeticSource(t *testing.T) {
	for _, tc := range []struct {
		src  string
		want bool
	}{
		{"import \"local\"", false},
		{"import \"std/io", false},
		{"// import \"std/io\"", true},
		{"module demo\nfunc main() {}", true},
		{"import \"std/str\"\nimport \"std/map\"", true},
		{"import \"std/str\"\nimport \"std/io\"", false},
		{"import  \"std/net\"", false},
		{"import \"std/not_yet_written\"", false},
	} {
		if got := hermeticSource([]byte(tc.src)); got != tc.want {
			t.Errorf("hermeticSource(%q) = %v, want %v", tc.src, got, tc.want)
		}
	}
	if hermeticFiles(nil) {
		t.Error("an empty inventory must stay serial")
	}
}
