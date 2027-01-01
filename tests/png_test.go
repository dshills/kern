package tests

import (
	"bytes"
	"compress/zlib"
	"encoding/binary"
	"fmt"
	"hash/adler32"
	"hash/crc32"
	"image"
	"image/png"
	"math/rand"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/dshills/kern/compiler/backend/native"
	"github.com/dshills/kern/compiler/source"
)

// pngDriverSource decodes or encodes one case after another from stdin, so
// that thousands of files take one process and a trap in any of them fails
// the run.
//
// A case of decode is max_width, max_height (u32), max_bytes, length (u64),
// all little-endian, and the file. Its answer is a line: "ok" with the
// width, height, channels and CRC-32 of the pixels, or the error.
//
// A case of encode is width, height (u32), channels, limit, length (u64) and
// the pixels. Its answer is a length (u64) and the file, or the error.
const pngDriverSource = `module driver
import "std/checksum"
import "std/io"
import "std/png"
import "std/str"

func put(s: edit[str.String], e: png.Error) {
    match e {
        NotPng => s.push_str("NotPng")
        Truncated => s.push_str("Truncated")
        TrailingData => s.push_str("TrailingData")
        InvalidChunk => s.push_str("InvalidChunk")
        ChecksumMismatch => s.push_str("ChecksumMismatch")
        InvalidDimensions => s.push_str("InvalidDimensions")
        InvalidHeader => s.push_str("InvalidHeader")
        UnsupportedColorType(n) => { s.push_str("UnsupportedColorType "); s.push_u64(u64(n)) }
        UnsupportedBitDepth(n) => { s.push_str("UnsupportedBitDepth "); s.push_u64(u64(n)) }
        UnsupportedInterlace => s.push_str("UnsupportedInterlace")
        UnsupportedTransparency => s.push_str("UnsupportedTransparency")
        UnsupportedChunk(name) => { s.push_str("UnsupportedChunk "); s.push_str(name) }
        LimitExceeded => s.push_str("LimitExceeded")
        CorruptData => s.push_str("CorruptData")
        AdlerMismatch => s.push_str("AdlerMismatch")
        SizeMismatch => s.push_str("SizeMismatch")
        InvalidFilter(n) => { s.push_str("InvalidFilter "); s.push_u64(u64(n)) }
        InvalidPixels => s.push_str("InvalidPixels")
    }
}

func decode_one(s: edit[str.String], file: view[]u8, limits: png.Limits) {
    match png.decode(file, limits) {
        Ok(image) => {
            s.push_str("ok ")
            s.push_u64(u64(image.width()))
            s.push(32u8)
            s.push_u64(u64(image.height()))
            s.push(32u8)
            s.push_u64(u64(image.format().channels()))
            s.push(32u8)
            s.push_u64(u64(checksum.crc32(image.pixels())))
        }
        Err(e) => put(s, e)
    }
    s.push(10u8)
}

func make(width: u32, height: u32, channels: u64, limit: usize, pixels: view[]u8) -> Result[Vec[u8], png.Error] {
    format := png.Format.Rgb
    if channels == 4u64 { format = png.Format.Rgba }
    owned := Vec[u8].new()
    owned.extend(pixels)
    image := png.Image.from_pixels(width, height, format, owned)?
    return png.encode(image, limit)
}

func encode_one(s: edit[str.String], width: u32, height: u32, channels: u64, limit: usize, pixels: view[]u8) {
    text := str.String.new()
    match make(width, height, channels, limit, pixels) {
        Ok(file) => text.push_str(file.as_view())
        Err(e) => put(text, e)
    }
    var n: [8]u8 = zero()
    store_le[u64](n, 0usize, u64(text.len()))
    s.push_str(n)
    s.push_str(text.as_view())
}

func main() -> i32 {
    args := io.args()
    decoding := false
    with mode := args.get(1usize).as_view() { decoding = str.equal(mode, "decode") }
    answers := str.String.new()
    match io.read_stdin() {
        Ok(input) => {
            with data := input.as_view() {
                at := 0usize
                while at < len(data) {
                    first := load_le[u32](data, at)
                    second := load_le[u32](data, at + 4usize)
                    third := load_le[u64](data, at + 8usize)
                    at = at + 16usize
                    limit := 0usize
                    if !decoding {
                        limit = usize(load_le[u64](data, at))
                        at = at + 8usize
                    }
                    n := usize(load_le[u64](data, at))
                    at = at + 8usize
                    if decoding {
                        limits := png.Limits { max_width: first, max_height: second, max_bytes: usize(third) }
                        decode_one(answers, data[at:at + n], limits)
                    } else {
                        encode_one(answers, first, second, third, limit, data[at:at + n])
                    }
                    at = at + n
                }
            }
        }
        Err(e) => return 3i32
    }
    match io.write_stdout(answers.as_view()) {
        Ok(u) => return 0i32
        Err(e) => return 4i32
    }
}
`

type pngDriver struct{ bin string }

// eachPNGDriver runs f against a debug and a release build of the driver, at
// the same time.
func eachPNGDriver(t *testing.T, f func(t *testing.T, d pngDriver)) {
	for _, level := range []string{"debug", "release"} {
		t.Run(level, func(t *testing.T) {
			t.Parallel()
			if !native.Available() {
				t.Skip("native toolchain unavailable")
			}
			bin := filepath.Join(t.TempDir(), "png-driver")
			files := []*source.File{{Name: "driver.kern", Bytes: []byte(pngDriverSource)}}
			ds, err := native.Build(files, bin, native.Options{Opt: level})
			if err != nil || len(ds) > 0 {
				t.Fatalf("native build: %v\n%s", err, render(ds))
			}
			f(t, pngDriver{bin})
		})
	}
}

func (d pngDriver) run(t *testing.T, mode string, input []byte) []byte {
	t.Helper()
	cmd := exec.Command(d.bin, mode)
	cmd.Stdin = bytes.NewReader(input)
	var out, errb bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &errb
	if err := cmd.Run(); err != nil {
		t.Fatalf("driver %s: %v\n%s", mode, err, errb.String())
	}
	return out.Bytes()
}

type pngLimits struct {
	width, height uint32
	bytes         uint64
}

var pngAmple = pngLimits{1 << 20, 1 << 20, 1 << 26}

type pngFile struct {
	name   string
	data   []byte
	limits pngLimits
	want   string // the driver's answer
}

func (d pngDriver) decode(t *testing.T, files []pngFile) []string {
	t.Helper()
	var in []byte
	for _, f := range files {
		in = binary.LittleEndian.AppendUint32(in, f.limits.width)
		in = binary.LittleEndian.AppendUint32(in, f.limits.height)
		in = binary.LittleEndian.AppendUint64(in, f.limits.bytes)
		in = binary.LittleEndian.AppendUint64(in, uint64(len(f.data)))
		in = append(in, f.data...)
	}
	got := strings.Split(strings.TrimSuffix(string(d.run(t, "decode", in)), "\n"), "\n")
	if len(got) != len(files) {
		t.Fatalf("%d answers to %d files", len(got), len(files))
	}
	return got
}

func (d pngDriver) expect(t *testing.T, files []pngFile) {
	t.Helper()
	for i, got := range d.decode(t, files) {
		if got != files[i].want {
			t.Errorf("%s: got %q, want %q", files[i].name, got, files[i].want)
		}
	}
}

type pngPixels struct {
	name                    string
	width, height, channels int
	pix                     []byte
}

func (p pngPixels) answer() string {
	return fmt.Sprintf("ok %d %d %d %d", p.width, p.height, p.channels, crc32.ChecksumIEEE(p.pix))
}

// goImage is p as the image type image/png encodes in p's format. An opaque
// image is written as RGB, so RGBA cases have at least one pixel that is not.
func (p pngPixels) goImage() image.Image {
	r := image.Rect(0, 0, p.width, p.height)
	if p.channels == 4 {
		return &image.NRGBA{Pix: p.pix, Stride: 4 * p.width, Rect: r}
	}
	m := image.NewRGBA(r)
	for i := range p.width * p.height {
		copy(m.Pix[4*i:], p.pix[3*i:3*i+3])
		m.Pix[4*i+3] = 255
	}
	return m
}

// goPNGDecode reads data with image/png. Any format but RGB and RGBA with 8
// bits is an error.
func goPNGDecode(data []byte) (pngPixels, error) {
	m, err := png.Decode(bytes.NewReader(data))
	if err != nil {
		return pngPixels{}, err
	}
	p := pngPixels{width: m.Bounds().Dx(), height: m.Bounds().Dy()}
	switch m := m.(type) {
	case *image.NRGBA:
		p.channels, p.pix = 4, m.Pix
	case *image.RGBA:
		p.channels = 3
		for i := 0; i < len(m.Pix); i += 4 {
			p.pix = append(p.pix, m.Pix[i:i+3]...)
		}
	default:
		return p, fmt.Errorf("decoded as %T", m)
	}
	return p, nil
}

func pngCorpus() []pngPixels {
	r := rand.New(rand.NewSource(5))
	kinds := []struct {
		name string
		at   func(x, y, c int) int
	}{
		{"flat", func(x, y, c int) int { return 40 * (c + 1) }},
		{"across", func(x, y, c int) int { return x*3 + c }},
		{"down", func(x, y, c int) int { return y*5 + c }},
		{"diagonal", func(x, y, c int) int { return (x*x+y*y)/7 + x*c }},
		{"bars", func(x, y, c int) int { return (x / 3 % 2) * 255 }},
		{"noise", func(x, y, c int) int { return r.Intn(256) }},
		{"smooth noise", func(x, y, c int) int { return x*2 + y*3 + r.Intn(6) }},
	}
	var all []pngPixels
	for _, size := range [][2]int{{1, 1}, {1, 9}, {9, 1}, {2, 2}, {5, 3}, {33, 17}, {100, 64}} {
		for _, channels := range []int{3, 4} {
			for _, k := range kinds {
				p := pngPixels{name: fmt.Sprintf("%s %dx%dx%d", k.name, size[0], size[1], channels), width: size[0], height: size[1], channels: channels}
				for y := range size[1] {
					for x := range size[0] {
						for c := range channels {
							p.pix = append(p.pix, byte(k.at(x, y, c)))
						}
					}
				}
				if channels == 4 {
					p.pix[3] = 7
				}
				all = append(all, p)
			}
		}
	}
	return all
}

const pngSignature = "\x89PNG\r\n\x1a\n"

func pngChunk(name string, body []byte) []byte {
	b := binary.BigEndian.AppendUint32(nil, uint32(len(body)))
	b = append(append(b, name...), body...)
	return binary.BigEndian.AppendUint32(b, crc32.ChecksumIEEE(b[4:]))
}

func pngHeader(width, height uint32, rest ...byte) []byte {
	b := binary.BigEndian.AppendUint32(nil, width)
	return pngChunk("IHDR", append(binary.BigEndian.AppendUint32(b, height), rest...))
}

func (p pngPixels) header() []byte {
	kind := byte(2)
	if p.channels == 4 {
		kind = 6
	}
	return pngHeader(uint32(p.width), uint32(p.height), 8, kind, 0, 0, 0)
}

func pngJoin(chunks ...[]byte) []byte {
	return append([]byte(pngSignature), bytes.Join(chunks, nil)...)
}

// filtered applies the filter that kind picks for each row, written from the
// definitions in the PNG specification.
func (p pngPixels) filtered(kind func(y int) int) []byte {
	row := p.width * p.channels
	at := func(x, y int) int {
		if x < 0 || y < 0 {
			return 0
		}
		return int(p.pix[y*row+x])
	}
	abs := func(v int) int { return max(v, -v) }
	var out []byte
	for y := range p.height {
		k := kind(y)
		out = append(out, byte(k))
		for x := range row {
			a, b, c := at(x-p.channels, y), at(x, y-1), at(x-p.channels, y-1)
			guess := 0
			switch k {
			case 1:
				guess = a
			case 2:
				guess = b
			case 3:
				guess = (a + b) / 2
			case 4:
				e := a + b - c
				switch pa, pb, pc := abs(e-a), abs(e-b), abs(e-c); {
				case pa <= pb && pa <= pc:
					guess = a
				case pb <= pc:
					guess = b
				default:
					guess = c
				}
			}
			out = append(out, byte(at(x, y)-guess))
		}
	}
	return out
}

func pngZlib(data []byte, level int) []byte {
	var b bytes.Buffer
	w, err := zlib.NewWriterLevel(&b, level)
	if err != nil {
		panic(err)
	}
	if _, err := w.Write(data); err != nil {
		panic(err)
	}
	if err := w.Close(); err != nil {
		panic(err)
	}
	return b.Bytes()
}

// TestPNGDecodeInterop decodes files that image/png wrote, and files written
// here that use every filter type on every row or a mix, split the data into
// IDAT chunks anywhere, and have other chunks. image/png has to agree about
// the files written here.
func TestPNGDecodeInterop(t *testing.T) {
	r := rand.New(rand.NewSource(6))
	var files []pngFile
	for _, p := range pngCorpus() {
		for _, level := range []png.CompressionLevel{png.DefaultCompression, png.NoCompression, png.BestSpeed, png.BestCompression} {
			var b bytes.Buffer
			if err := (&png.Encoder{CompressionLevel: level}).Encode(&b, p.goImage()); err != nil {
				t.Fatal(err)
			}
			exact := pngLimits{uint32(p.width), uint32(p.height), uint64(len(p.pix))}
			files = append(files, pngFile{fmt.Sprintf("Go level %d %s", level, p.name), b.Bytes(), exact, p.answer()})
		}
		for kind := range 6 {
			pick := func(y int) int { return kind }
			if kind == 5 {
				pick = func(y int) int { return r.Intn(5) }
			}
			stream := pngZlib(p.filtered(pick), zlib.DefaultCompression)
			chunks := [][]byte{p.header(), pngChunk("gAMA", []byte{0, 0, 177, 143}), pngChunk("PLTE", []byte{1, 2, 3}), pngChunk("IDAT", nil)}
			for len(stream) > 0 {
				n := 1 + r.Intn(len(stream))
				chunks = append(chunks, pngChunk("IDAT", stream[:n]))
				stream = stream[n:]
			}
			chunks = append(chunks, pngChunk("IDAT", nil), pngChunk("tEXt", []byte("Comment\x00after")), pngChunk("IEND", nil))
			data := pngJoin(chunks...)
			if q, err := goPNGDecode(data); err != nil || q.answer() != p.answer() {
				t.Fatalf("filter %d %s: image/png disagrees with the test: %v", kind, p.name, err)
			}
			files = append(files, pngFile{fmt.Sprintf("filter %d %s", kind, p.name), data, pngAmple, p.answer()})
		}
	}
	t.Logf("%d files", len(files))
	eachPNGDriver(t, func(t *testing.T, d pngDriver) { d.expect(t, files) })
}

type pngEncodeCase struct {
	p     pngPixels
	limit uint64
}

func (d pngDriver) encode(t *testing.T, cases []pngEncodeCase) [][]byte {
	t.Helper()
	var in []byte
	for _, c := range cases {
		in = binary.LittleEndian.AppendUint32(in, uint32(c.p.width))
		in = binary.LittleEndian.AppendUint32(in, uint32(c.p.height))
		in = binary.LittleEndian.AppendUint64(in, uint64(c.p.channels))
		in = binary.LittleEndian.AppendUint64(in, c.limit)
		in = binary.LittleEndian.AppendUint64(in, uint64(len(c.p.pix)))
		in = append(in, c.p.pix...)
	}
	out := d.run(t, "encode", in)
	var answers [][]byte
	for len(out) > 0 {
		n := binary.LittleEndian.Uint64(out)
		answers = append(answers, out[8:8+n])
		out = out[8+n:]
	}
	if len(answers) != len(cases) {
		t.Fatalf("%d answers to %d images", len(answers), len(cases))
	}
	return answers
}

// TestPNGEncodeInterop reads what encode writes with image/png and looks at
// the chunks and filters it is made of.
func TestPNGEncodeInterop(t *testing.T) {
	corpus := pngCorpus()
	big := pngPixels{name: "two IDAT chunks", width: 400, height: 300, channels: 4, pix: make([]byte, 400*300*4)}
	rand.New(rand.NewSource(7)).Read(big.pix)
	corpus = append(corpus, big)
	eachPNGDriver(t, func(t *testing.T, d pngDriver) {
		var cases []pngEncodeCase
		for _, p := range corpus {
			cases = append(cases, pngEncodeCase{p, 1 << 30})
		}
		files := d.encode(t, cases)
		filters := map[byte]int{}
		for i, p := range corpus {
			q, err := goPNGDecode(files[i])
			if err != nil {
				t.Errorf("%s: image/png: %v", p.name, err)
				continue
			}
			if q.width != p.width || q.height != p.height || q.channels != p.channels || !bytes.Equal(q.pix, p.pix) {
				t.Errorf("%s: image/png reads another image", p.name)
			}
			idats, stream := 0, []byte(nil)
			for at := 8; at < len(files[i]); {
				n := int(binary.BigEndian.Uint32(files[i][at:]))
				if string(files[i][at+4:at+8]) == "IDAT" {
					idats++
					stream = append(stream, files[i][at+8:at+8+n]...)
				}
				at += 12 + n
			}
			if want := (len(stream)-1)/262144 + 1; idats != want {
				t.Errorf("%s: %d IDAT chunks for %d bytes, want %d", p.name, idats, len(stream), want)
			}
			if p.name == big.name && idats < 2 {
				t.Errorf("%s: only %d", p.name, idats)
			}
			z, err := zlib.NewReader(bytes.NewReader(stream))
			if err != nil {
				t.Fatal(err)
			}
			var raw bytes.Buffer
			if _, err := raw.ReadFrom(z); err != nil {
				t.Fatal(err)
			}
			for y := range p.height {
				filters[raw.Bytes()[y*(p.width*p.channels+1)]]++
			}
		}
		t.Logf("rows by filter: %v", filters)
		if len(filters) != 5 {
			t.Errorf("the corpus makes encode use %d filters, want all 5", len(filters))
		}

		// the limit is exact, and encode gives the same file again
		cases = cases[:0]
		for i, p := range corpus {
			cases = append(cases, pngEncodeCase{p, uint64(len(files[i]))}, pngEncodeCase{p, uint64(len(files[i]) - 1)})
		}
		for i, got := range d.encode(t, cases) {
			if i%2 == 0 && !bytes.Equal(got, files[i/2]) {
				t.Errorf("%s: another file at the exact limit", cases[i].p.name)
			}
			if i%2 == 1 && string(got) != "LimitExceeded" {
				t.Errorf("%s: a byte over the limit is accepted", cases[i].p.name)
			}
		}

		refused := []struct {
			p    pngPixels
			want string
		}{
			{pngPixels{width: 0, height: 1, channels: 3}, "InvalidDimensions"},
			{pngPixels{width: 1, height: 0, channels: 3}, "InvalidDimensions"},
			{pngPixels{width: 1 << 31, height: 1, channels: 3}, "InvalidDimensions"},
			{pngPixels{width: 1, height: 1 << 31, channels: 3}, "InvalidDimensions"},
			{pngPixels{width: 1<<31 - 1, height: 1<<31 - 1, channels: 4}, "InvalidPixels"},
			{pngPixels{width: 1, height: 1, channels: 3, pix: make([]byte, 2)}, "InvalidPixels"},
			{pngPixels{width: 1, height: 1, channels: 3, pix: make([]byte, 4)}, "InvalidPixels"},
		}
		cases = cases[:0]
		for _, c := range refused {
			cases = append(cases, pngEncodeCase{c.p, 1 << 30})
		}
		for i, got := range d.encode(t, cases) {
			if string(got) != refused[i].want {
				t.Errorf("%dx%d with %d bytes: %q, want %s", refused[i].p.width, refused[i].p.height, len(refused[i].p.pix), got, refused[i].want)
			}
		}
	})
}

// TestPNGDecodeErrors gives each way a file can be wrong, or too much for
// this decoder or its caller, and the error it has to be.
func TestPNGDecodeErrors(t *testing.T) {
	rgb := pngPixels{width: 2, height: 2, channels: 3, pix: []byte("abcdefghijkl")}
	rgba := pngPixels{width: 1, height: 2, channels: 4, pix: []byte("abcdefgh")}
	raw := rgb.filtered(func(int) int { return 0 })
	z := pngZlib(raw, zlib.BestCompression)
	head, end := rgb.header(), pngChunk("IEND", nil)
	idat := func(b []byte) []byte { return pngChunk("IDAT", b) }
	edit := func(b []byte, at int, v byte) []byte {
		b = bytes.Clone(b)
		b[(at+len(b))%len(b)] = v
		return b
	}
	flip := func(b []byte, at int) []byte { return edit(b, at, b[(at+len(b))%len(b)]^1) }
	good := pngJoin(head, idat(z), end)
	// header gives the other header fields to a file that is otherwise good
	header := func(width, height uint32, rest ...byte) []byte {
		return pngJoin(pngHeader(width, height, rest...), idat(z), end)
	}
	stream := func(b []byte) []byte { return pngJoin(head, idat(b), end) }
	sum := func(b []byte) []byte { return binary.BigEndian.AppendUint32(nil, adler32.Checksum(b)) }
	bomb := pngZlib(make([]byte, 64<<20), zlib.BestCompression)

	files := []pngFile{
		{"good", good, pngLimits{2, 2, 12}, rgb.answer()},
		{"empty", nil, pngAmple, "Truncated"},
		{"half a signature", good[:4], pngAmple, "Truncated"},
		{"only a signature", good[:8], pngAmple, "Truncated"},
		{"GIF", []byte("GIF89a"), pngAmple, "NotPng"},
		{"text-mode newline", []byte(strings.Replace(string(good), "\r\n", "\n", 1)), pngAmple, "NotPng"},
		{"no IEND", pngJoin(head, idat(z)), pngAmple, "Truncated"},
		{"a byte after IEND", append(bytes.Clone(good), 0), pngAmple, "TrailingData"},

		{"IHDR not first", pngJoin(pngChunk("tEXt", nil), head, idat(z), end), pngAmple, "InvalidChunk"},
		{"no IHDR", pngJoin(idat(z), end), pngAmple, "InvalidChunk"},
		{"two IHDR", pngJoin(head, head, idat(z), end), pngAmple, "InvalidChunk"},
		{"short IHDR", pngJoin(pngChunk("IHDR", make([]byte, 12)), idat(z), end), pngAmple, "InvalidChunk"},
		{"long IHDR", pngJoin(pngChunk("IHDR", make([]byte, 14)), idat(z), end), pngAmple, "InvalidChunk"},
		{"IHDR CRC", edit(good, 30, good[30]^1), pngAmple, "ChecksumMismatch"},
		{"IDAT CRC", flip(good, -13), pngAmple, "ChecksumMismatch"},
		{"IEND CRC", flip(good, -1), pngAmple, "ChecksumMismatch"},
		{"ancillary CRC", pngJoin(head, flip(pngChunk("tEXt", []byte("x")), -1), idat(z), end), pngAmple, "ChecksumMismatch"},
		{"chunk name", pngJoin(head, pngChunk("tE0t", nil), idat(z), end), pngAmple, "InvalidChunk"},
		{"chunk length of 2^31", pngJoin(head, []byte("\x80\x00\x00\x00IDAT\x00\x00\x00\x00")), pngAmple, "InvalidChunk"},
		{"chunk longer than the file", pngJoin(head, []byte("\x7f\xff\xff\xffIDAT\x00\x00\x00\x00")), pngAmple, "Truncated"},
		{"unknown ancillary chunk", pngJoin(head, pngChunk("abCd", []byte("x")), idat(z), end), pngAmple, rgb.answer()},
		{"unknown critical chunk", pngJoin(head, pngChunk("ABCD", []byte("x")), idat(z), end), pngAmple, "UnsupportedChunk ABCD"},
		{"no IDAT", pngJoin(head, end), pngAmple, "InvalidChunk"},
		{"IDAT split by another chunk", pngJoin(head, idat(z[:5]), pngChunk("tEXt", nil), idat(z[5:]), end), pngAmple, "InvalidChunk"},
		{"empty IDAT split from the rest", pngJoin(head, idat(nil), pngChunk("tEXt", nil), idat(z), end), pngAmple, "InvalidChunk"},
		{"IEND with data", pngJoin(head, idat(z), pngChunk("IEND", []byte("x"))), pngAmple, "InvalidChunk"},
		{"PLTE of 256", pngJoin(head, pngChunk("PLTE", make([]byte, 768)), idat(z), end), pngAmple, rgb.answer()},
		{"PLTE of 257", pngJoin(head, pngChunk("PLTE", make([]byte, 771)), idat(z), end), pngAmple, "InvalidChunk"},
		{"PLTE of no colors", pngJoin(head, pngChunk("PLTE", nil), idat(z), end), pngAmple, "InvalidChunk"},
		{"PLTE of 4 bytes", pngJoin(head, pngChunk("PLTE", make([]byte, 4)), idat(z), end), pngAmple, "InvalidChunk"},
		{"two PLTE", pngJoin(head, pngChunk("PLTE", make([]byte, 3)), pngChunk("PLTE", make([]byte, 3)), idat(z), end), pngAmple, "InvalidChunk"},
		{"PLTE after IDAT", pngJoin(head, idat(z), pngChunk("PLTE", make([]byte, 3)), end), pngAmple, "InvalidChunk"},
		{"tRNS in RGB", pngJoin(head, pngChunk("tRNS", make([]byte, 6)), idat(z), end), pngAmple, "UnsupportedTransparency"},
		{"tRNS in RGBA", pngJoin(rgba.header(), pngChunk("tRNS", make([]byte, 6))), pngAmple, "InvalidChunk"},

		{"no width", header(0, 2, 8, 2, 0, 0, 0), pngAmple, "InvalidDimensions"},
		{"no height", header(2, 0, 8, 2, 0, 0, 0), pngAmple, "InvalidDimensions"},
		{"width of 2^31", header(1<<31, 2, 8, 2, 0, 0, 0), pngAmple, "InvalidDimensions"},
		{"height of 2^31", header(2, 1<<31, 8, 2, 0, 0, 0), pngAmple, "InvalidDimensions"},
		{"gray", header(2, 2, 8, 0, 0, 0, 0), pngAmple, "UnsupportedColorType 0"},
		{"1-bit gray", header(2, 2, 1, 0, 0, 0, 0), pngAmple, "UnsupportedColorType 0"},
		{"16-bit gray", header(2, 2, 16, 0, 0, 0, 0), pngAmple, "UnsupportedColorType 0"},
		{"palette", header(2, 2, 8, 3, 0, 0, 0), pngAmple, "UnsupportedColorType 3"},
		{"4-bit palette", header(2, 2, 4, 3, 0, 0, 0), pngAmple, "UnsupportedColorType 3"},
		{"gray with alpha", header(2, 2, 8, 4, 0, 0, 0), pngAmple, "UnsupportedColorType 4"},
		{"16-bit RGB", header(2, 2, 16, 2, 0, 0, 0), pngAmple, "UnsupportedBitDepth 16"},
		{"16-bit RGBA", header(2, 2, 16, 6, 0, 0, 0), pngAmple, "UnsupportedBitDepth 16"},
		{"Adam7", header(2, 2, 8, 2, 0, 0, 1), pngAmple, "UnsupportedInterlace"},
		{"interlace method 2", header(2, 2, 8, 2, 0, 0, 2), pngAmple, "InvalidHeader"},
		{"compression method 1", header(2, 2, 8, 2, 1, 0, 0), pngAmple, "InvalidHeader"},
		{"filter method 1", header(2, 2, 8, 2, 0, 1, 0), pngAmple, "InvalidHeader"},
		{"color type 1", header(2, 2, 8, 1, 0, 0, 0), pngAmple, "InvalidHeader"},
		{"color type 7", header(2, 2, 8, 7, 0, 0, 0), pngAmple, "InvalidHeader"},
		{"4-bit RGB", header(2, 2, 4, 2, 0, 0, 0), pngAmple, "InvalidHeader"},
		{"16-bit palette", header(2, 2, 16, 3, 0, 0, 0), pngAmple, "InvalidHeader"},
		{"2-bit gray with alpha", header(2, 2, 2, 4, 0, 0, 0), pngAmple, "InvalidHeader"},
		{"3-bit gray", header(2, 2, 3, 0, 0, 0, 0), pngAmple, "InvalidHeader"},
		{"bit depth 0", header(2, 2, 0, 6, 0, 0, 0), pngAmple, "InvalidHeader"},

		{"width limit", good, pngLimits{1, 2, 12}, "LimitExceeded"},
		{"height limit", good, pngLimits{2, 1, 12}, "LimitExceeded"},
		{"byte limit", good, pngLimits{2, 2, 11}, "LimitExceeded"},
		{"limits of zero", good, pngLimits{}, "LimitExceeded"},
		{"largest header, ample limits", header(1<<31-1, 1<<31-1, 8, 6, 0, 0, 0), pngAmple, "LimitExceeded"},
		{"largest header, no limits", header(1<<31-1, 1<<31-1, 8, 6, 0, 0, 0), pngLimits{1<<32 - 1, 1<<32 - 1, 1<<64 - 1}, "SizeMismatch"},
		{"limits before later chunks", pngJoin(head, []byte("garbage")), pngLimits{1, 1, 1}, "LimitExceeded"},

		{"empty stream", stream(nil), pngAmple, "CorruptData"},
		{"zlib header only", stream(z[:2]), pngAmple, "CorruptData"},
		{"zlib method", stream(edit(edit(z, 0, 0x77), 1, 0x85)), pngAmple, "CorruptData"},
		{"zlib window", stream(edit(edit(z, 0, 0x88), 1, 0x1c)), pngAmple, "CorruptData"},
		{"zlib header check", stream(flip(z, 1)), pngAmple, "CorruptData"},
		{"zlib dictionary", stream(edit(edit(z, 0, 0x78), 1, 0x20)), pngAmple, "CorruptData"},
		{"DEFLATE block type", stream(edit(z, 2, 7)), pngAmple, "CorruptData"},
		{"stream cut short", stream(z[:len(z)-5]), pngAmple, "CorruptData"},
		{"stream with more after it", stream(append(bytes.Clone(z), 0)), pngAmple, "CorruptData"},
		{"Adler-32", stream(flip(z, -1)), pngAmple, "AdlerMismatch"},
		{"Adler-32 of no data", stream(append(bytes.Clone(z[:len(z)-4]), sum(nil)...)), pngAmple, "AdlerMismatch"},
		{"a byte short", stream(pngZlib(raw[:len(raw)-1], 9)), pngAmple, "SizeMismatch"},
		{"a byte long", stream(pngZlib(append(bytes.Clone(raw), 0), 9)), pngAmple, "SizeMismatch"},
		{"64 MiB for 12 bytes", stream(bomb), pngAmple, "SizeMismatch"},
		{"filter 5", stream(pngZlib(edit(raw, 0, 5), 9)), pngAmple, "InvalidFilter 5"},
		{"filter 255 in the last row", stream(pngZlib(edit(raw, 7, 255), 9)), pngAmple, "InvalidFilter 255"},
	}
	eachPNGDriver(t, func(t *testing.T, d pngDriver) { d.expect(t, files) })
}

// TestPNGDecodeMutations cuts a file at every byte, flips every bit of it,
// and changes bytes with the CRCs, and often the Adler-32, made right again
// so that the changes reach the parts behind them. Nothing may trap, and
// what decode accepts image/png has to read as the same image.
func TestPNGDecodeMutations(t *testing.T) {
	r := rand.New(rand.NewSource(8))
	p := pngPixels{width: 7, height: 6, channels: 4}
	for i := range 7 * 6 * 4 {
		p.pix = append(p.pix, byte(i*i/50))
	}
	raw := p.filtered(func(y int) int { return y % 5 })
	z := pngZlib(raw, zlib.BestCompression)
	good := pngJoin(p.header(), pngChunk("IDAT", z), pngChunk("IEND", nil))
	var files []pngFile
	for n := range len(good) {
		files = append(files, pngFile{fmt.Sprintf("cut at %d", n), good[:n], pngAmple, "Truncated"})
	}
	flips := len(files)
	for bit := range len(good) * 8 {
		b := bytes.Clone(good)
		b[bit/8] ^= 1 << (bit % 8)
		files = append(files, pngFile{fmt.Sprintf("bit %d flipped", bit), b, pngAmple, ""})
	}
	deeper := len(files)
	small := pngLimits{64, 64, 1 << 14}
	for i := range 6000 {
		header := bytes.Clone(p.header()[8:21])
		stream := z
		switch i % 3 {
		case 0: // a changed compressed stream
			stream = bytes.Clone(z)
			for range 1 + r.Intn(3) {
				stream[r.Intn(len(stream))] = byte(r.Intn(256))
			}
		case 1: // changed rows in a good stream
			rows := bytes.Clone(raw)
			rows[r.Intn(7)%6*29] = byte(r.Intn(7))
			rows[r.Intn(len(rows))] = byte(r.Intn(256))
			stream = pngZlib(rows[:len(rows)-r.Intn(8)/7], r.Intn(10))
		case 2: // a changed header
			header[r.Intn(13)] = byte(r.Intn(9))
		}
		files = append(files, pngFile{fmt.Sprintf("mutation %d", i),
			pngJoin(pngChunk("IHDR", header), pngChunk("IDAT", stream), pngChunk("IEND", nil)), small, ""})
	}
	eachPNGDriver(t, func(t *testing.T, d pngDriver) {
		accepted, kinds := 0, map[string]int{}
		for i, got := range d.decode(t, files) {
			f := files[i]
			ok := strings.HasPrefix(got, "ok ")
			switch {
			case i < flips && got != f.want:
				t.Errorf("%s: got %q, want %q", f.name, got, f.want)
			case i >= flips && i < deeper && ok:
				t.Errorf("%s: accepted", f.name)
			case i >= deeper:
				kinds[strings.Fields(got)[0]]++
				if got == "LimitExceeded" {
					continue // image/png has no limits and would allocate the image
				}
				q, err := goPNGDecode(f.data)
				if ok {
					accepted++
					if err != nil || got != q.answer() {
						t.Errorf("%s: kern says %q, image/png %q %v", f.name, got, q.answer(), err)
					}
				} else if err == nil {
					t.Errorf("%s: kern says %q, image/png reads %q", f.name, got, q.answer())
				}
			}
		}
		t.Logf("%d files, %d changed ones accepted: %v", len(files), accepted, kinds)
		if accepted < 500 {
			t.Errorf("only %d changed files were accepted", accepted)
		}
	})
}
