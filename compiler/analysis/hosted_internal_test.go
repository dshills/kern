package analysis

import "testing"

func TestSourceName(t *testing.T) {
	for _, tc := range []struct {
		in, want string
	}{
		{"Vec.push[T=u8]", "Vec.push"},
		{"core.Vec.push[T=Option[u8]]", "Vec.push"},
		{"core.now_ns", "now_ns"},
		{"time.wall_nanos", "time.wall_nanos"},
		{"BufWriter.flush[W=io.File]", "BufWriter.flush"},
		{"File.destructor", "File.destructor"},
		{"Vec[u8].destructor", "Vec.destructor"},
		{"core.Vec[u8].destructor", "Vec.destructor"},
		{"Vec[Option[io.File]].destructor", "Vec.destructor"},
		{"io.BufWriter[io.File].destructor", "io.BufWriter.destructor"},
		{"ArenaIn[u64,mem.PageAllocator].destructor", "ArenaIn.destructor"},
		{"MapIn[String,Vec[u8],PageAllocator].destructor", "MapIn.destructor"},
	} {
		if got := sourceName(tc.in); got != tc.want {
			t.Errorf("sourceName(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}
}
