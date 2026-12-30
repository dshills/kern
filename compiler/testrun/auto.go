package testrun

import (
	"strconv"

	"github.com/dshills/kern/compiler/ast"
	"github.com/dshills/kern/compiler/resolve"
)

// Argument is a concrete property input. Decimal strings preserve full-width
// integers even in JSON consumers that use floating-point numbers.
type Argument struct {
	Name  string `json:"name"`
	Type  string `json:"type"`
	Value string `json:"value"`
}

type scalar struct {
	name, typ  string
	mask, sign uint64
	bounds     *interval
}

func propertyInputs(fd *ast.FuncDecl) ([]scalar, string) {
	var inputs []scalar
	for _, p := range fd.Params {
		prim, ok := p.Type.(*ast.PrimType)
		if !ok || p.Conv != ast.ConvValue || (prim.Name != "bool" && !resolve.IsInteger(&resolve.Prim{Name: prim.Name})) {
			return nil, "property parameter " + p.Name + " must be a by-value integer or bool"
		}
		width := 64
		switch prim.Name {
		case "bool":
			width = 1
		case "u8", "i8":
			width = 8
		case "u16", "i16":
			width = 16
		case "u32", "i32":
			width = 32
		}
		a := scalar{name: p.Name, typ: prim.Name, mask: uint64(1)<<width - 1}
		if prim.Name[0] == 'i' {
			a.sign = uint64(1) << (width - 1)
		}
		inputs = append(inputs, a)
	}
	return inputs, ""
}

// Typed properties use one tape word per parameter, in declaration order.
// A word is the two's complement bit pattern, zero past the end of a tape.
func (t Test) arguments(tape []uint64) []uint64 {
	if len(t.inputs) == 0 {
		return nil
	}
	args := make([]uint64, len(t.inputs))
	for i, a := range t.inputs {
		if i < len(tape) {
			args[i] = tape[i] & a.mask
		}
	}
	return args
}

func (t Test) describe(tape []uint64) []Argument {
	var out []Argument
	for i, v := range t.arguments(tape) {
		a := t.inputs[i]
		value := strconv.FormatUint(v, 10)
		if a.typ == "bool" {
			value = strconv.FormatBool(v != 0)
		} else if v&a.sign != 0 {
			value = strconv.FormatInt(int64(v|^a.mask), 10)
		}
		out = append(out, Argument{Name: a.name, Type: a.typ, Value: value})
	}
	return out
}

func (t Test) trial(seed, k uint64) []uint64 {
	if len(t.inputs) == 0 {
		return generateTape(seed, k)
	}
	state := seed ^ (k+1)*0x9e3779b97f4a7c15
	tape := make([]uint64, len(t.inputs))
	for i, a := range t.inputs {
		max := a.mask ^ a.sign
		var v uint64
		switch k {
		case 0:
			v = 0
		case 1:
			v = max
		case 2:
			v = a.sign
		case 3:
			v = 1
		case 4:
			v = a.mask
		case 5, 6:
			if (uint64(i)+k)%2 == 0 {
				v = max
			}
		default:
			r := splitmix64(&state)
			switch r % 10 {
			case 0:
				v = 0
			case 1:
				v = 1
			case 2:
				v = a.sign
			case 3:
				v = max
			case 4:
				v = a.mask
			case 5:
				v = splitmix64(&state) & 31
			case 6:
				v = 0 - (splitmix64(&state) & 31)
			default:
				v = splitmix64(&state)
			}
		}
		tape[i] = a.bounded(v, k < 7)
	}
	return tape
}

// Shrink typed arguments in place by magnitude. Deleting an interior word
// would slide subsequent inputs into the wrong parameters. Keep the sign
// while reducing a negative value, including the minimum signed integer.
func (t Test) shrink(initial []uint64, fails func([]uint64) bool, budget int) ([]uint64, int) {
	if len(t.inputs) == 0 {
		return shrinkTape(initial, fails, budget)
	}
	best := t.arguments(initial)
	steps := 0
	for budget > 0 {
		before := steps
		for i, a := range t.inputs {
			if best[i] == 0 || budget == 0 {
				continue
			}
			negative := best[i]&a.sign != 0
			hi := best[i]
			if negative {
				hi = (-hi) & a.mask
			}
			try := func(n uint64) bool {
				if budget == 0 {
					return false
				}
				budget--
				if negative {
					n = (-n) & a.mask
				}
				old := best[i]
				best[i] = n
				if fails(best) {
					steps++
					return true
				}
				best[i] = old
				return false
			}
			lo := a.bounded(0, true)
			if negative {
				lo = (-lo) & a.mask
			}
			if lo == hi || try(lo) {
				continue
			}
			// A failing maximum is common. Probe smaller magnitudes before
			// paying for a 64-step binary search, especially in native mode.
			for _, n := range []uint64{1, 16, 256, 65536} {
				if n <= lo {
					continue
				}
				if n >= hi || budget == 0 {
					break
				}
				if try(n) {
					hi = n
					break
				}
				lo = n
			}
			for lo+1 < hi && budget > 0 {
				mid := lo + (hi-lo)/2
				if try(mid) {
					hi = mid
				} else {
					lo = mid
				}
			}
		}
		if steps == before {
			break
		}
	}
	for len(best) > 0 && best[len(best)-1] == 0 {
		best = best[:len(best)-1]
	}
	return best, steps
}

func sameFailure(a, b Run) bool {
	if a.Outcome != b.Outcome || a.Status != b.Status {
		return false
	}
	if a.Trap == nil || b.Trap == nil {
		return a.Trap == b.Trap
	}
	return *a.Trap == *b.Trap
}

// A dev session remembers at most one failing input per typed property.
// An edit that changes parameter names, types or order invalidates it.
type regression struct {
	args []Argument
	tape []uint64
}

func (r regression) matches(t Test) bool {
	if len(r.args) == 0 || len(r.args) != len(t.inputs) || t.outsideRange(r.tape) != "" {
		return false
	}
	for i, a := range t.inputs {
		if r.args[i].Name != a.name || r.args[i].Type != a.typ {
			return false
		}
	}
	return true
}
