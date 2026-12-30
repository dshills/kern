package wasm

import (
	"strings"
	"testing"
)

// One trap import, memory and a function export referencing the second
// function type and the first defined function (function index one).
const (
	abiSection = "\x00\x0a\x08kern.abi\x01"
	header     = "\x00asm\x01\x00\x00\x00"
	types      = "\x01\x0d\x02\x60\x04\x7f\x7e\x7e\x7e\x00\x60\x01\x7f\x01\x7f"
	imports    = "\x02\x11\x01\x03env\x09kern_trap\x00\x00"
	funcs      = "\x03\x02\x01\x01"
	mem        = "\x05\x03\x01\x04\x02"
	exports    = "\x07\x12\x02\x06memory\x02\x00\x05twice\x00\x01"
	code       = "\x0a\x06\x01\x04\x00\x20\x00\x0b"
	valid      = header + types + imports + funcs + mem + exports + code + abiSection
)

func TestInspect(t *testing.T) {
	a, _ := abiFor("wasm64")
	check := func(module string) error { return a.inspect([]byte(module), twiceExports(), 65552) }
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
	a32, _ := abiFor("wasm32")
	a64, _ := abiFor("wasm64")
	f.Fuzz(func(t *testing.T, b []byte) {
		_ = a32.inspect(b, twiceExports(), 65552)
		_ = a64.inspect(b, twiceExports(), 65552)
	})
}

func TestInspectWasm32(t *testing.T) {
	const types32 = "\x01\x0d\x02\x60\x04\x7f\x7e\x7e\x7f\x00\x60\x01\x7f\x01\x7f"
	const mem32 = "\x05\x03\x01\x00\x02"
	const marker32 = "\x00\x0a\x08kern.abi\x02"
	const valid32 = header + types32 + imports + funcs + mem32 + exports + code + marker32
	a, err := abiFor("wasm32")
	if err != nil {
		t.Fatal(err)
	}
	check := func(module string) error { return a.inspect([]byte(module), twiceExports(), 65552) }
	for _, m := range []string{
		valid32,
		// Limit of exactly 4 GiB can be represented in 65536 pages.
		strings.Replace(valid32, mem32, "\x05\x06\x01\x01\x02\x80\x80\x04", 1),
	} {
		if err := check(m); err != nil {
			t.Fatal(err)
		}
	}
	for name, mutation := range map[string][2]string{
		"stale wasm64 binary": {valid32, valid},
		"wrong version":       {marker32, abiSection},
		"both versions":       {marker32, marker32 + abiSection},
		"wrong file pointer":  {types32, types},
		"narrowed span":       {types32, strings.Replace(types32, "\x7e\x7e", "\x7f\x7f", 1)},
		"memory64":            {mem32, mem},
		"shared":              {mem32, "\x05\x04\x01\x03\x02\x04"},
		"overflowing minimum": {mem32, "\x05\x05\x01\x00\x81\x80\x04"},
		"overflowing maximum": {mem32, "\x05\x06\x01\x01\x02\x81\x80\x04"},
		"overlong 32-bit LEB": {mem32, "\x05\x08\x01\x00\x82\x80\x80\x80\x80\x00"},
		"max below min":       {mem32, "\x05\x04\x01\x01\x02\x01"},
		"missing marker":      {marker32, ""},
	} {
		if check(strings.Replace(valid32, mutation[0], mutation[1], 1)) == nil {
			t.Errorf("accepted %s", name)
		}
	}
}
