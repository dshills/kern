package wasm

import (
	"strings"
	"testing"
)

// One trap import, memory and a function export referencing the second
// function type and the first defined function (function index one).
const (
	header  = "\x00asm\x01\x00\x00\x00"
	types   = "\x01\x0d\x02\x60\x04\x7f\x7e\x7e\x7e\x00\x60\x01\x7f\x01\x7f"
	imports = "\x02\x11\x01\x03env\x09kern_trap\x00\x00"
	funcs   = "\x03\x02\x01\x01"
	mem     = "\x05\x03\x01\x04\x02"
	exports = "\x07\x12\x02\x06memory\x02\x00\x05twice\x00\x01"
	code    = "\x0a\x06\x01\x04\x00\x20\x00\x0b"
	valid   = header + types + imports + funcs + mem + exports + code + abiSection
)

func TestInspect(t *testing.T) {
	check := func(module string) error { return inspect([]byte(module), twiceExports(), 65552) }
	if err := check(valid); err != nil {
		t.Fatal(err)
	}
	if err := check(valid + "\x00\x03\x02ok"); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < len(valid); i++ {
		if check(valid[:i]) == nil {
			t.Errorf("accepted truncation at %d", i)
		}
	}
	for name, mutation := range map[string][2]string{
		"magic":                   {header, "\x00asm\x02\x00\x00\x00"},
		"bad type":                {types, types[:len(types)-1] + "\x7e"},
		"trap signature":          {imports, imports[:len(imports)-1] + "\x01"},
		"trap name":               {"kern_trap", "kern_heap"},
		"trap module":             {"env", "wsi"},
		"wrong import kind":       {imports, imports[:len(imports)-2] + "\x02\x00"},
		"bad type index":          {funcs, "\x03\x02\x01\x04"},
		"wrong memory":            {mem, "\x05\x03\x01\x00\x02"},
		"shared memory":           {mem, "\x05\x04\x01\x07\x02\x04"},
		"small memory":            {mem, "\x05\x03\x01\x04\x01"},
		"max below min":           {mem, "\x05\x04\x01\x05\x02\x01"},
		"repeated section":        {mem, mem + mem},
		"unknown section":         {mem, mem + "\x7e\x00"},
		"out of order":            {funcs + mem, mem + funcs},
		"start":                   {exports, exports + "\x08\x01\x00"},
		"missing code":            {code, ""},
		"invalid body length":     {code, "\x0a\x06\x01\x09\x00\x20\x00\x0b"},
		"invalid export index":    {exports, exports[:len(exports)-1] + "\x02"},
		"import reexport":         {exports, exports[:len(exports)-1] + "\x00"},
		"unexpected export":       {"twice", "thric"},
		"unexpected memory name":  {"memory", "mem123"},
		"unexpected memory index": {"memory\x02\x00", "memory\x02\x01"},
		"version":                 {abiSection, abiSection[:len(abiSection)-1] + "\x02"},
		"duplicate marker":        {abiSection, abiSection + abiSection},
		"overflowing size":        {abiSection, abiSection + "\x00\x80\x80\x80\x80\x10"},
		"unterminated count":      {funcs, "\x03\x01\x80"},
	} {
		m := strings.Replace(valid, mutation[0], mutation[1], 1)
		if check(m) == nil {
			t.Errorf("accepted %s", name)
		}
	}
}

func FuzzInspect(f *testing.F) {
	f.Add([]byte(valid))
	f.Add([]byte(header + "\x01\x05\xff\xff\xff\xff\x0f"))
	f.Fuzz(func(t *testing.T, b []byte) { _ = inspect(b, twiceExports(), 65552) })
}
