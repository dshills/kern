package testrun

import "testing"

const recordGenerator = `import "std/prop"
import "std/str"

struct Record { id: u64; name: str.String }

func record(g: edit[prop.Gen]) -> Record {
    id := g.u64_range(1u64, 99u64)
    return Record { id: id, name: g.utf8(1usize, 4usize) }
}
`

func TestPropertyGeneratorsNested(t *testing.T) {
	const body = recordGenerator + `
func row(g: edit[prop.Gen]) -> Vec[Record] {
    return g.vec(1usize, 3usize, record)
}

//! prop: cases=12 seed=9
func test_table() {
    g := prop.Gen.new()
    rows := g.vec(0usize, 3usize, row)
    expect(rows.len() <= 3usize)
    for items in rows.as_view() {
        expect(items.len() >= 1usize && items.len() <= 3usize)
        for r in items.as_view() {
            expect(r.id >= 1u64 && r.id <= 99u64)
            match str.utf8_count(r.name.as_view()) {
                Some(n) => expect(n >= 1usize && n <= 4usize)
                None => trap()
            }
        }
    }
    match g.optional(record) {
        Some(r) => expect(r.name.len() >= 1usize)
        None => { }
    }
}
`
	got := runAuto(t, body, "")[0]
	if got.Status != "pass" || got.Prop.Passed != 12 {
		t.Fatal(got)
	}
}

func TestPropertyGeneratorsExactReplay(t *testing.T) {
	// Fixed sizes consume no length choice. Draw each UTF-8 boundary,
	// including both neighbors of the hole reserved for surrogates.
	const tape = "0,7f,80,7ff,800,d7ff,d800,f7ff,f800,10f7ff,10f800,0,1,2,0,41,2a"
	const body = recordGenerator + `
//! prop:
func test_tape() {
    g := prop.Gen.new()
    text := g.utf8(11usize, 11usize)
    expected := [0u32, 127u32, 128u32, 2047u32, 2048u32, 55295u32, 57344u32, 65535u32, 65536u32, 1114111u32, 0u32]
    offset := 0usize
    for code in expected {
        match str.utf8_decode(text.as_view(), offset) {
            Some(r) => {
                expect(r.code == code)
                offset = offset + r.len
            }
            None => trap()
        }
    }
    expect(offset == text.len())
    empty := g.vec(0usize, 0usize, record)
    expect(empty.len() == 0usize)
    match g.optional(record) {
        None => { }
        Some(r) => trap()
    }
    match g.optional(record) {
        Some(r) => expect(r.id == 3u64 && r.name.equals("A"))
        None => trap()
    }
    expect(g.byte() == 42u8)
}

//! expect: trap explicit
//! prop:
func test_reversed_text_range() {
    g := prop.Gen.new()
    text := g.utf8(2usize, 1usize)
}

//! expect: trap explicit
//! prop:
func test_reversed_vector_range() {
    g := prop.Gen.new()
    items := g.vec(2usize, 1usize, record)
}
`
	tests := runAuto(t, body, tape)
	if len(tests) != 3 {
		t.Fatal(tests)
	}
	for _, got := range tests {
		if got.Status != "pass" || got.Prop.Passed != 1 {
			t.Fatal(got)
		}
	}
}

func TestPropertyGeneratorsShrink(t *testing.T) {
	const body = recordGenerator + `
//! prop: cases=30 seed=9
func test_name() {
    g := prop.Gen.new()
    items := g.vec(1usize, 4usize, record)
    expect(items.get(0usize).name.len() == 1usize)
}
`
	// First two zeros select one record with ID 1. The final one selects
	// two scalar values, both zero on the implicit tail of the tape.
	got := runAuto(t, body, "")[0]
	if got.Status != "fail" || got.Prop.Replay != "0,0,1" {
		t.Fatalf("%s %+v", got.Status, got.Prop)
	}
	again := runAuto(t, body, got.Prop.Replay)[0]
	if again.Status != "fail" || !sameFailure(got.Runs[0], again.Runs[0]) {
		t.Fatal(again)
	}
}
