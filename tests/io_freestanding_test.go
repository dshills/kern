package tests

import "testing"

// A Reader over memory needs no host, so the count checks of the std/io
// wrappers must not reach a hosted entry (io_err_code) either. The large
// buffer takes BufReader's direct read; read_line goes through fill.
func TestIOFreestandingReader(t *testing.T) {
	_, write, run := selfhostJSONProject(t)
	write("kern.mod", `{"entry":"app.kern","env":"freestanding"}`)
	write("app.kern", `module app
import "std/io"
struct Mem nocopy { left: usize }
impl io.Reader for Mem {
    func read(edit self, buf: edit[]u8) -> Result[usize, io.IoErr] {
        var n: usize = self.left
        if n > len(buf) { n = len(buf) }
        for i in 0usize..n { buf[i] = 10u8 }
        self.left = self.left - n
        return Ok(n)
    }
}
func all(r: edit[Mem], into: edit[Vec[u8]]) -> Result[usize, io.IoErr] { return io.read_to_end(r, into) }
func direct(r: edit[io.BufReader[Mem]], buf: edit[]u8) -> Result[usize, io.IoErr] { return r.read(buf) }
func buffered(r: edit[io.BufReader[Mem]], line: edit[Vec[u8]]) -> Result[bool, io.IoErr] { return r.read_line(line) }
func split(b: edit[io.LineBuf], r: edit[Mem], line: edit[Vec[u8]]) -> Result[bool, io.IoErr] { return b.read_line(r, line) }
func main() {
    var mem: Mem = Mem { left: 3usize }
    var text: Vec[u8] = Vec[u8].new()
    a := all(mem, text)
    var r: io.BufReader[Mem] = io.BufReader[Mem].with_capacity(Mem { left: 3usize }, 2usize)
    var buf: [4]u8 = zero()
    b := direct(r, buf)
    c := buffered(r, text)
    var lines: io.LineBuf = io.LineBuf.new()
    d := split(lines, mem, text)
}
`)
	for _, level := range []string{"debug", "release"} {
		run(0, new(any), "check", "--opt="+level)
	}
}
