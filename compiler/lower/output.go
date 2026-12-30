package lower

import (
	"fmt"
	"maps"
	"slices"
	"sort"
	"strings"

	"github.com/dshills/kern/compiler/ast"
	"github.com/dshills/kern/compiler/ir"
	"github.com/dshills/kern/compiler/resolve"
)

// The checker intersects initialized fields for definite assignment. Cleanup
// needs the actual path instead. Record its precise point in the instruction
// stream, after evaluating the RHS and before overwriting the destination.
type outputAction int

const (
	outputWrite outputAction = iota
	outputForward
	outputFail
)

type outputPoint struct {
	index  int
	action outputAction
	place  ir.Place
	pos    ast.Pos
}

func ownedOutput(l *ir.Local) bool {
	return l != nil && l.Conv == ast.ConvOut && !resolve.IsCopy(l.Type)
}

func (fl *fnLower) outputPoint(action outputAction, p ir.Place, pos ast.Pos) {
	if fl.outputs == nil {
		if !slices.ContainsFunc(fl.f.Params, ownedOutput) {
			return
		}
		fl.outputs = make(map[*ir.Block][]outputPoint)
	}
	b := fl.cur
	fl.outputs[b] = append(fl.outputs[b], outputPoint{len(b.Instrs), action, p, pos})
}

// A partial value records field indices in initialization order. Once
// complete, it is one owner regardless of the order used to construct it.
// Slices are immutable so branch states can share them.
type outputState map[*ir.Local][]int

const wholeOutput = -1

func (fl *fnLower) dropOutputField(l *ir.Local, field int, pos ast.Pos) {
	n := l.Type.(*resolve.Named)
	name := n.Decl.Fields[field].Name
	_, t := resolve.FieldType(n, name)
	if !resolve.IsCopy(t) {
		p := ir.Place{Local: l, Path: []ir.PathElem{{Kind: ir.PathField, Field: field, Name: name}}}
		fl.emitDrop(p, t, pos)
	}
}

func (fl *fnLower) clearOutput(state outputState, l *ir.Local, pos ast.Pos) {
	fields := state[l]
	for _, field := range slices.Backward(fields) {
		if field == wholeOutput {
			fl.emitDrop(ir.Place{Local: l}, l.Type, pos)
		} else {
			fl.dropOutputField(l, field, pos)
		}
	}
	delete(state, l)
}

func (fl *fnLower) outputCleanup(state outputState, point outputPoint) {
	if point.action == outputFail {
		for _, l := range slices.Backward(fl.f.Params) {
			fl.clearOutput(state, l, point.pos)
		}
		return
	}
	l := point.place.Local
	if point.action == outputForward || len(point.place.Path) == 0 {
		fl.clearOutput(state, l, point.pos)
		return
	}
	field := point.place.Path[0].Field
	if fields := state[l]; slices.Contains(fields, wholeOutput) || slices.Contains(fields, field) {
		fl.dropOutputField(l, field, point.pos)
	}
}

// Record stores (including take/replace), moves and forwarded outputs.
// A last field write establishes whole ownership for the validator.
func (fl *fnLower) outputTransfer(state outputState, in ir.Instr) {
	switch x := in.(type) {
	case *ir.Move:
		if len(x.Src.Path) == 0 {
			delete(state, x.Src.Local)
		}
	case *ir.Drop:
		if len(x.Place.Path) == 0 {
			delete(state, x.Place.Local)
		}
	case *ir.Init:
		if ownedOutput(x.Place.Local) && len(x.Place.Path) == 0 {
			state[x.Place.Local] = []int{wholeOutput}
		}
	case *ir.Store:
		l := x.Place.Local
		if !ownedOutput(l) {
			return
		}
		fields := state[l]
		if len(x.Place.Path) == 0 {
			state[l] = []int{wholeOutput}
		} else if len(x.Place.Path) == 1 && x.Place.Path[0].Kind == ir.PathField && !slices.Contains(fields, wholeOutput) {
			i := x.Place.Path[0].Field
			fields = slices.DeleteFunc(slices.Clone(fields), func(j int) bool { return i == j })
			fields = append(fields, i)
			if len(fields) == len(l.Type.(*resolve.Named).Decl.Fields) {
				fields = []int{wholeOutput}
				fl.emit(&ir.Init{Place: ir.Place{Local: l}})
			}
			state[l] = fields
		}
	}
}

// Split a join only while its incoming cleanup obligations differ. A
// duplicated block defines fresh SSA values. Keep their identities in the
// key only while live, so loops converge and common tails are shared.
func (fl *fnLower) lowerOutputs() {
	if len(fl.outputs) == 0 {
		return
	}
	f := fl.f
	type version struct {
		src, dst *ir.Block
		state    outputState
		values   map[*ir.Value]*ir.Value
	}
	var queue []version
	seen := map[string]*ir.Block{}
	first := map[*ir.Block]bool{}
	var live map[*ir.Block]map[*ir.Value]bool
	original := *f
	blocks := slices.Clone(f.Blocks)
	enqueue := func(src *ir.Block, state outputState, values map[*ir.Value]*ir.Value) *ir.Block {
		var key strings.Builder
		fmt.Fprint(&key, src.ID)
		for _, l := range f.Params {
			if fields := state[l]; len(fields) > 0 {
				fmt.Fprintf(&key, "/%d%v", l.ID, fields)
			}
		}
		var inputs []*ir.Value
		for old := range values {
			if live[src][old] {
				inputs = append(inputs, old)
			}
		}
		sort.Slice(inputs, func(i, j int) bool { return inputs[i].ID < inputs[j].ID })
		for _, v := range inputs {
			fmt.Fprintf(&key, "@%d=%d", v.ID, values[v].ID)
		}
		if b := seen[key.String()]; b != nil {
			return b
		}
		vars := map[*ir.Value]*ir.Value{}
		for _, v := range inputs {
			vars[v] = values[v]
		}
		dst := &ir.Block{ID: src.ID, Name: src.Name}
		if first[src] {
			if live == nil {
				live = ir.LiveInputs(&original)
			}
			dst.ID = len(blocks)
			blocks = append(blocks, dst)
			for _, in := range src.Instrs {
				for _, v := range ir.Defs(in) {
					vars[v] = fl.newValue(v.Type)
				}
			}
		} else {
			first[src] = true
			blocks[src.ID] = dst
		}
		seen[key.String()] = dst
		queue = append(queue, version{src, dst, maps.Clone(state), vars})
		return dst
	}
	f.Entry = enqueue(f.Entry, outputState{}, nil)
	for next := 0; next < len(queue); next++ {
		v := queue[next]
		fl.cur = v.dst
		points := fl.outputs[v.src]
		copier := ir.Copier{Values: v.values, Blocks: map[*ir.Block]*ir.Block{}}
		for i := 0; i <= len(v.src.Instrs); i++ {
			for len(points) > 0 && points[0].index == i {
				fl.outputCleanup(v.state, points[0])
				points = points[1:]
			}
			if i == len(v.src.Instrs) {
				break
			}
			in := v.src.Instrs[i]
			if len(v.values) > 0 {
				in = copier.Instr(in)
			}
			fl.emit(in)
			fl.outputTransfer(v.state, in)
		}
		for _, succ := range v.src.Successors() {
			copier.Blocks[succ] = enqueue(succ, v.state, v.values)
		}
		fl.terminate(copier.Term(v.src.Term))
	}
	f.Blocks = blocks
}

// Unwind local scopes before failed outputs, just as on a ? exit. Save
// the original instruction sequence so local drops cannot hide a known
// Result constructor. A returned call needs a runtime tag check.
func (fl *fnLower) exitWithValue(s *ast.Return, v *ir.Value) *ir.Value {
	ins := fl.cur.Instrs
	fl.exit(fl.l.info.Drops[s], 0)
	n, ok := v.Type.(*resolve.Named)
	if !ok || n.Decl.Module != "core" || n.Decl.Name != "Result" || !slices.ContainsFunc(fl.f.Params, ownedOutput) {
		return v
	}
	if len(ins) > 0 {
		if c, ok := ins[len(ins)-1].(*ir.MakeUnion); ok && c.Dst == v {
			if c.Tag == 1 {
				fl.outputPoint(outputFail, ir.Place{}, s.Pos)
			}
			return v
		}
	}
	place := ir.Place{Local: fl.newTemp(v.Type)}
	fl.emit(&ir.Store{Place: place, Src: v})
	tag := fl.newValue(&resolve.Prim{Name: "u32"})
	fl.emit(&ir.Tag{Dst: tag, Place: place})
	failed, done := fl.newBlock("out.err"), fl.newBlock("out.return")
	fl.terminate(&ir.Switch{Tag: tag, Cases: map[int]*ir.Block{1: failed}, Default: done})
	fl.cur = failed
	fl.outputPoint(outputFail, ir.Place{}, s.Pos)
	fl.terminate(&ir.Br{Target: done})
	fl.cur = done
	result := fl.newValue(v.Type)
	fl.emit(&ir.Move{Dst: result, Src: place})
	return result
}
