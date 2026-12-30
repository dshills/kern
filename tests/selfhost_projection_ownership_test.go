package tests

import (
	"reflect"
	"strings"
	"testing"

	"github.com/dshills/kern/compiler/diag"
)

func TestSelfhostProjectionOwnership(t *testing.T) {
	const lib = `module lib
func Window(k: usize, v: view[Vec[u64]]) -> view[]u64 { return v.as_view()[k:] }
`
	const prefix = `module app
import "lib"
struct Row { item: Box[u64]; n: u64 }
impl Row { func finish(own self) {} }
struct Pair { left: Vec[u64]; right: Vec[u64] }
thread_local data: [4]u64 = zero()
const Head: edit[]u64 = data[(0usize):(2usize)]
func tweak(x: edit[u64]) -> usize { x = 3u64; return 0usize }
func consume(v: own Vec[u64]) -> usize { return 0usize }
func bump(v: edit[Vec[u64]]) -> usize { v.push(2u64); return 0usize }
func read(v: view[Vec[u64]]) -> usize { return 0usize }
func scan(xs: view[]u64) {}
func sink(x: own Box[u64]) {}
func main() {
    v := Vec[u64].new()
    v.push(1u64)
    boxes := Vec[Box[u64]].new()
    boxes.push(Box.new(1u64))
    rows := Vec[Row].new()
    rows.push(Row { item: Box.new(2u64), n: 3u64 })
    p := Pair { left: Vec[u64].new(), right: Vec[u64].new() }
    p.left.push(1u64)
    `
	for _, tc := range []struct {
		name, body string
		code       diag.Code
	}{
		{"grow during read", "x := v.as_view()[bump(|v|)]", "ACC_CONFLICT"},
		{"move during read", "x := v.as_view()[consume(|v|)]", "OWN_USE_AFTER_MOVE"},
		{"read during edit", "x := v.as_edit()[read(|v|)]", "ACC_CONFLICT"},
		{"edit during store", "(v.as_edit())[bump(|v|)] = 7u64", "ACC_CONFLICT"},
		{"move during store", "v.as_edit()[consume(|v|)] = 7u64", "OWN_USE_AFTER_MOVE"},
		{"lower bound", "scan(v.as_view()[bump(|v|):])", "ACC_CONFLICT"},
		{"upper bound", "scan(v.as_view()[:consume(|v|)])", "OWN_USE_AFTER_MOVE"},
		{"subslice", "x := v.as_view()[0usize:1usize][bump(|v|)]", "ACC_CONFLICT"},
		{"field", "x := p.left.as_view()[bump(|p.left|)]", "ACC_CONFLICT"},
		{"constant alias", "x := Head[tweak(|data[1usize]|)]", "ACC_CONFLICT"},
		{"imported source", "x := lib.Window(0usize, v)[consume(|v|)]", "OWN_USE_AFTER_MOVE"},
		{"read through copy", "x := copy(v.as_view()[bump(|v|)])", "ACC_CONFLICT"},
		{"exchange", "x := replace(v.as_edit()[bump(|v|)], 2u64)", "ACC_CONFLICT"},
		{"owned argument", "sink(|boxes.get(0usize)|)", "TYPE_MISMATCH"},
		{"typed local", "var x: Box[u64] = |boxes.at(0usize)|", "TYPE_MISMATCH"},
		{"assignment", "boxes.at(0usize) = |boxes.get(0usize)|", "TYPE_MISMATCH"},
		{"owned receiver", "|rows.at(0usize)|.finish()", "TYPE_MISMATCH"},
		{"inferred array", "x := [|boxes.get(0usize)|]", "OWN_PARTIAL_MOVE"},
		{"array element", "x := |boxes.as_view()[0usize]|", "OWN_PARTIAL_MOVE"},
		{"owned projected argument", "sink(|boxes.as_edit()[0usize]|)", "OWN_PARTIAL_MOVE"},
		{"owned projected receiver", "|rows.as_edit()[0usize]|.finish()", "OWN_PARTIAL_MOVE"},
		{"nested field", "x := (|rows.get(0usize).item|)", "OWN_PARTIAL_MOVE"},
		{"indexed field", "sink(|rows.as_view()[0usize].item|)", "OWN_PARTIAL_MOVE"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			src := prefix + tc.body + "\n}\n"
			span := diag.Span{Start: strings.IndexByte(src, '|'), End: strings.LastIndexByte(src, '|') - 1}
			checkPlaceRejection(t, lib, strings.ReplaceAll(src, "|", ""), tc.code, span)
		})
	}
}

func TestSelfhostTemporaryMembers(t *testing.T) {
	const lib = `module lib
struct Row { Item: Box[u64]; N: u64 }
func New() -> Row { return Row { Item: Box.new(3u64), N: 4u64 } }
`
	const prefix = `module app
import "lib"
struct Token nocopy { id: u64 }
impl Token { func finish(own self) {} }
func pair() -> [2]Token { return [Token { id: 1u64 }, Token { id: 2u64 }] }
func sink(t: own Token) {}
func index(x: view[[2]Token]) -> usize { return 0usize }
func main() {
    a := lib.New()
    b := pair()
    `
	for _, tc := range []struct {
		name, body string
		code       diag.Code
	}{
		{"imported result", "x := |lib.New().Item|", "OWN_PARTIAL_MOVE"},
		{"literal", "x := |[Box.new(1u64)][0usize]|", "OWN_PARTIAL_MOVE"},
		{"nested", "x := (|[lib.New()][0usize].Item|)", "OWN_PARTIAL_MOVE"},
		{"subslice", "sink(|pair()[0usize:2usize][0usize]|)", "OWN_PARTIAL_MOVE"},
		{"owned receiver", "|pair()[1usize]|.finish()", "OWN_PARTIAL_MOVE"},
		{"array initializer", "x := [|pair()[0usize]|]", "OWN_PARTIAL_MOVE"},
		{"explicit move", "x := |(move a).Item|", "OWN_PARTIAL_MOVE"},
		{"copy owner", "x := |copy(a).Item|", "OWN_PARTIAL_MOVE"},
		{"replace owner", "x := |replace(a, lib.New()).Item|", "OWN_PARTIAL_MOVE"},
		{"read after move", "x := (move a).N; print_u64(|a.N|)", "OWN_USE_AFTER_MOVE"},
		{"moved before index", "x := (move b)[index(|b|)].id", "OWN_USE_AFTER_MOVE"},
		{"discard", "(move a).Item; |drop(a)|", "OWN_USE_AFTER_MOVE"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			src := prefix + tc.body + "\n}\n"
			span := diag.Span{Start: strings.IndexByte(src, '|'), End: strings.LastIndexByte(src, '|') - 1}
			checkPlaceRejection(t, lib, strings.ReplaceAll(src, "|", ""), tc.code, span)
		})
	}
}

func TestSelfhostProjectionReborrow(t *testing.T) {
	const src = `module app
struct Pair { left: Vec[u64]; right: Vec[u64] }
struct Point { x: u64; y: u64 }
thread_local data: [4]u64 = zero()
const Head: edit[]u64 = data[(0usize):(2usize)]
func tweak(x: edit[u64]) -> usize { x = 3u64; return 0usize }
func bump(v: edit[Vec[u64]]) -> usize { v.push(2u64); return 0usize }
func read(v: view[Vec[u64]]) -> usize { return 0usize }
func set(a: edit[u64], b: edit[u64]) { a = 3u64; b = 4u64 }
func ranges(a: edit[]u64, b: edit[]u64) { a[0usize] = b[0usize] }
func main() {
    p := Pair { left: Vec[u64].new(), right: Vec[u64].new() }
    p.left.push(5u64)
    print_u64(p.left.as_view()[bump(p.right)])
    p.left.push(p.left.as_view()[read(p.left)])
    p.left.as_edit()[0usize] = p.left.as_view()[1usize]
    print_u64(p.left.get(0usize))
    print_u64(Head[tweak(data[3usize])])
    print_u64(data[3usize])
    a := [0u64, 0u64]
    set(a[((0usize))], a[(1usize)])
    print_u64(a[0usize])
    ranges(a[(0usize):(1usize)], a[(1usize):(2usize)])
    print_u64(a[0usize])
    points := [Point { x: 0u64, y: 0u64 }]
    set(points[(0usize)].x, points[0usize].y)
    print_u64(points[0usize].x)
    print_u64(points[0usize].y)
    boxes := Vec[Box[u64]].new()
    boxes.push(Box.new(6u64))
    snapshot := copy(boxes.as_view()[0usize])
    old := replace(boxes.at(0usize), Box.new(7u64))
    print_u64(snapshot.get())
    print_u64(old.get())
    print_u64(boxes.get(0usize).get())
}
`
	checkOutputTrace(t, src, []byte("55033434667"))
}

func TestSelfhostDevProjectionOwnership(t *testing.T) {
	const prefix = `module app
func read(v: view[Vec[u64]]) -> usize { return 0usize }
func bump(v: edit[Vec[u64]]) -> usize { v.push(2u64); return 0usize }
func main() {
    v := Vec[u64].new()
    v.push(1u64)
    x := `
	dir, write, clean := selfhostJSONProject(t)
	dev := nativeDev(t, dir, "--stdio", "main.kern")
	for i, expr := range []string{"v.as_view()[read(v)]", "v.as_view()[bump(v)]", "v.as_edit()[read(v)]", "v.as_edit()[0usize]", "v.as_view()[read(v)]"} {
		write("main.kern", prefix+expr+"\n}\n")
		status := 0
		if i == 1 || i == 2 {
			status = 2
		}
		r := dev("check")
		ds := clean(status, &diag.CheckResult{}, "check", "main.kern")
		if r.OK != (status == 0) || r.Result == nil || (i == 1 && r.Result.Function != "app.main") || !reflect.DeepEqual(ds, r.Diagnostics) {
			t.Fatalf("step %d: %+v, diagnostics %+v, clean %+v", i, r.Result, r.Diagnostics, ds)
		}
	}
}
