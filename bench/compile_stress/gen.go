package main

import (
	"fmt"
	"strings"
)

// Deterministic constants shared across all 5 generated languages so every
// language performs the exact same computations and produces the exact same
// 64-bit checksum.
const (
	mixC1 uint64 = 0x9e3779b97f4a7c15
	mixC2 uint64 = 0xbf58476d1ce4e5b9
	mixC3 uint64 = 0x94d049bb133111eb
)

func recFieldCount(i int) int { return (i % 4) + 2 }

func nodeFieldCount(v int) int { return (v % 4) + 1 }

func recSalt(i int) uint64 { return uint64(i+1)*0x517cc1b727220a95 ^ 0x123456789abcdef0 }

func dagDeps(i int) (int, int, int) {
	if i == 0 {
		return -1, -1, -1
	}
	d1 := i - 1
	d2 := (i * 7) % i
	d3 := (i * 13) % i
	return d1, d2, d3
}

// ============================================================================
// KERN GENERATOR
// ============================================================================

func genKern(s cfgSpec) string {
	var b strings.Builder
	b.WriteString("module main\nimport \"std/io\"\n\n")
	fmt.Fprintf(&b, `func mix64(a: u64, b: u64) -> u64 {
    x := wrapping_add(a ^ b, %du64)
    x = wrapping_mul(x ^ (x >> 30u32), %du64)
    x = wrapping_mul(x ^ (x >> 27u32), %du64)
    return x ^ (x >> 31u32)
}

interface Metric {
    func score(view self) -> u64
    func step(edit self, salt: u64)
}

struct Ring[T: Metric + Copy] {
    buf: [8]T
    head: usize
}

impl [T: Metric + Copy] Ring[T] {
    func new(init: T) -> Ring[T] {
        return Ring[T] { buf: [init, init, init, init, init, init, init, init], head: 0usize }
    }
    func push(edit self, v: T) {
        idx := self.head & 7usize
        self.buf[idx] = v
        self.head = wrapping_add(self.head, 1usize)
    }
    func fold_mix(edit self, salt: u64) -> u64 {
        acc := salt
        for i in 0usize..8usize {
            self.buf[i].step(wrapping_add(salt, u64(i)))
            acc = mix64(acc, self.buf[i].score())
        }
        return acc
    }
}

func chain_pair[A: Metric + Copy, B: Metric + Copy](a0: A, b0: B, salt: u64) -> u64 {
    ra := Ring[A].new(a0)
    rb := Ring[B].new(b0)
    a := a0
    b := b0
    for i in 0u64..4u64 {
        a.step(wrapping_add(salt, i))
        b.step(wrapping_add(salt ^ a.score(), i))
        ra.push(a)
        rb.push(b)
    }
    s1 := ra.fold_mix(salt)
    s2 := rb.fold_mix(s1)
    return mix64(s1, s2)
}
`, mixC1, mixC2, mixC3)

	// 1. Concrete Metric record types (Rec0 .. Rec_{nRec-1}).
	for i := 0; i < s.nRec; i++ {
		nf := recFieldCount(i)
		fmt.Fprintf(&b, "\nstruct Rec%d {", i)
		for f := 0; f < nf; f++ {
			fmt.Fprintf(&b, " f%d: u64;", f)
		}
		b.WriteString(" }\n")
		fmt.Fprintf(&b, "func make_rec_%d(seed: u64) -> Rec%d {\n", i, i)
		fmt.Fprintf(&b, "    return Rec%d {", i)
		for f := 0; f < nf; f++ {
			if f > 0 {
				b.WriteString(",")
			}
			fmt.Fprintf(&b, " f%d: mix64(seed, %du64)", f, recSalt(i)+uint64(f)*17)
		}
		b.WriteString(" }\n}\n")
		fmt.Fprintf(&b, "impl Metric for Rec%d {\n", i)
		b.WriteString("    func score(view self) -> u64 {\n")
		b.WriteString("        acc := self.f0\n")
		for f := 1; f < nf; f++ {
			fmt.Fprintf(&b, "        acc = mix64(acc, self.f%d)\n", f)
		}
		b.WriteString("        return acc\n    }\n")
		b.WriteString("    func step(edit self, salt: u64) {\n")
		for f := 0; f < nf; f++ {
			prev := (f + nf - 1) % nf
			fmt.Fprintf(&b, "        self.f%d = mix64(self.f%d, wrapping_add(salt, self.f%d ^ %du64))\n", f, f, prev, uint64(i*31+f+1))
		}
		b.WriteString("    }\n}\n")
	}

	// Instantiate all nRec x nRec pairs in helper groups to stress monomorphization.
	for i := 0; i < s.nRec; i++ {
		fmt.Fprintf(&b, "\nfunc run_generic_row_%d(seed: u64) -> u64 {\n    acc := seed\n    a := make_rec_%d(seed)\n", i, i)
		for j := 0; j < s.nRec; j++ {
			fmt.Fprintf(&b, "    acc = mix64(acc, chain_pair[Rec%d, Rec%d](a, make_rec_%d(acc), %du64))\n", i, j, j, uint64(i*100+j+1))
		}
		b.WriteString("    return acc\n}\n")
	}
	b.WriteString("\nfunc run_generics(seed: u64) -> u64 {\n    acc := seed\n")
	for i := 0; i < s.nRec; i++ {
		fmt.Fprintf(&b, "    acc = mix64(acc, run_generic_row_%d(acc))\n", i)
	}
	b.WriteString("    return acc\n}\n")

	// 2. 24-variant tagged union + nEv evaluators.
	b.WriteString("\nunion Node {\n")
	for v := 0; v < 24; v++ {
		nf := nodeFieldCount(v)
		fmt.Fprintf(&b, "    N%d(", v)
		for f := 0; f < nf; f++ {
			if f > 0 {
				b.WriteString(", ")
			}
			fmt.Fprintf(&b, "a%d: u64", f)
		}
		b.WriteString(")\n")
	}
	b.WriteString("}\n\nfunc make_node(k: u64) -> Node {\n    tag := k % 24u64\n")
	for v := 0; v < 24; v++ {
		nf := nodeFieldCount(v)
		if v == 23 {
			fmt.Fprintf(&b, "    return Node.N%d(", v)
		} else {
			fmt.Fprintf(&b, "    if tag == %du64 { return Node.N%d(", v, v)
		}
		for f := 0; f < nf; f++ {
			if f > 0 {
				b.WriteString(", ")
			}
			fmt.Fprintf(&b, "mix64(k, %du64)", uint64(v*7+f+1))
		}
		if v == 23 {
			b.WriteString(")\n")
		} else {
			b.WriteString(") }\n")
		}
	}
	b.WriteString("}\n")

	for e := 0; e < s.nEv; e++ {
		fmt.Fprintf(&b, "\nfunc eval_node_%d(n: view[Node], salt: u64) -> u64 {\n    match n {\n", e)
		for v := 0; v < 24; v++ {
			nf := nodeFieldCount(v)
			fmt.Fprintf(&b, "        N%d(", v)
			for f := 0; f < nf; f++ {
				if f > 0 {
					b.WriteString(", ")
				}
				fmt.Fprintf(&b, "x%d", f)
			}
			fmt.Fprintf(&b, ") => {\n            acc := mix64(salt, wrapping_add(x0, %du64))\n", uint64(e*29+v+1))
			for f := 1; f < nf; f++ {
				fmt.Fprintf(&b, "            acc = mix64(acc, x%d ^ %du64)\n", f, uint64(e*13+f*7+v))
			}
			if e > 0 && v%5 == 0 {
				fmt.Fprintf(&b, "            next := make_node(acc)\n            acc = mix64(acc, eval_node_%d(next, acc ^ %du64))\n", e-1, uint64(v+1))
			}
			b.WriteString("            return acc\n        }\n")
		}
		b.WriteString("    }\n}\n")
	}

	b.WriteString("\nfunc run_nodes(seed: u64) -> u64 {\n    acc := seed\n")
	for e := 0; e < s.nEv; e++ {
		fmt.Fprintf(&b, "    n%d := make_node(wrapping_add(acc, %du64))\n    acc = mix64(acc, eval_node_%d(n%d, acc))\n", e, uint64(e+1), e, e)
	}
	b.WriteString("    return acc\n}\n")

	// 3. 32-variant Op + nVM 16-register 32-branch CFG blocks.
	b.WriteString("\nunion Op {")
	for o := 0; o < 32; o++ {
		fmt.Fprintf(&b, " O%d;", o)
	}
	b.WriteString(" }\n\nfunc decode_op(k: u64) -> Op {\n    v := k & 31u64\n")
	for o := 0; o < 32; o++ {
		if o == 31 {
			fmt.Fprintf(&b, "    return Op.O31\n")
		} else {
			fmt.Fprintf(&b, "    if v == %du64 { return Op.O%d }\n", o, o)
		}
	}
	b.WriteString("}\n")

	for m := 0; m < s.nVM; m++ {
		fmt.Fprintf(&b, "\nfunc vm_block_%d(seed: u64) -> u64 {\n", m)
		b.WriteString("    var mem: [16]u64 = zero()\n")
		for r := 0; r < 16; r++ {
			fmt.Fprintf(&b, "    r%d := mix64(seed, %du64)\n    mem[%dusize] = r%d\n", r, uint64(m*37+r+1), r, r)
		}
		b.WriteString("    for step in 0u64..8u64 {\n")
		fmt.Fprintf(&b, "        op := decode_op(wrapping_add(r0 ^ step, %du64))\n", uint64(m*3+1))
		b.WriteString("        match op {\n")
		for o := 0; o < 32; o++ {
			ra := (o + m) & 15
			rb := (o*3 + m + 1) & 15
			rc := (o*5 + m + 7) & 15
			slot := (o + m*2) & 15
			fmt.Fprintf(&b, "            O%d => {\n", o)
			fmt.Fprintf(&b, "                tmp := mix64(r%d, wrapping_add(r%d, %du64))\n", ra, rb, uint64(m*53+o+1))
			fmt.Fprintf(&b, "                if (tmp & 3u64) == 0u64 {\n")
			fmt.Fprintf(&b, "                    r%d = wrapping_add(tmp, mem[%dusize])\n", ra, slot)
			fmt.Fprintf(&b, "                } else {\n")
			fmt.Fprintf(&b, "                    r%d = tmp ^ r%d\n", rb, rc)
			fmt.Fprintf(&b, "                }\n")
			fmt.Fprintf(&b, "                mem[%dusize] = mix64(r%d, r%d)\n", slot, ra, rc)
			b.WriteString("            }\n")
		}
		b.WriteString("        }\n")
		b.WriteString("    }\n")
		b.WriteString("    acc := seed\n")
		for r := 0; r < 16; r++ {
			fmt.Fprintf(&b, "    acc = mix64(acc, wrapping_add(r%d, mem[%dusize]))\n", r, r)
		}
		if m > 0 && m%4 == 0 {
			fmt.Fprintf(&b, "    acc = mix64(acc, vm_block_%d(acc ^ %du64))\n", m-1, uint64(m))
		}
		b.WriteString("    return acc\n}\n")
	}

	b.WriteString("\nfunc run_vm(seed: u64) -> u64 {\n    acc := seed\n")
	for m := 0; m < s.nVM; m++ {
		fmt.Fprintf(&b, "    acc = mix64(acc, vm_block_%d(acc))\n", m)
	}
	b.WriteString("    return acc\n}\n")

	// 4. Dense call-DAG functions (dag_fn_0 .. dag_fn_{nDag-1}).
	for i := 0; i < s.nDag; i++ {
		d1, d2, d3 := dagDeps(i)
		fmt.Fprintf(&b, "\nfunc dag_fn_%d(x: u64, y: u64, depth: u32) -> u64 {\n", i)
		fmt.Fprintf(&b, "    var buf: [4]u64 = [mix64(x, %du64), mix64(y, %du64), x ^ y, wrapping_add(x, y)]\n", uint64(i*11+1), uint64(i*17+3))
		b.WriteString("    acc := mix64(buf[0usize], buf[1usize])\n")
		b.WriteString("    if (acc & 1u64) == 0u64 {\n        buf[2usize] = mix64(buf[2usize], acc)\n    } else {\n        buf[3usize] = mix64(buf[3usize], acc)\n    }\n")
		if d1 >= 0 {
			b.WriteString("    if depth > 0u32 {\n        nd := depth - 1u32\n")
			fmt.Fprintf(&b, "        acc = mix64(acc, dag_fn_%d(buf[2usize], buf[3usize], nd))\n", d1)
			if d2 >= 0 && d2 != d1 && i%3 == 0 {
				fmt.Fprintf(&b, "        acc = mix64(acc, dag_fn_%d(acc, buf[0usize], nd))\n", d2)
			}
			if d3 >= 0 && d3 != d1 && d3 != d2 && i%5 == 0 {
				fmt.Fprintf(&b, "        acc = mix64(acc, dag_fn_%d(buf[1usize], acc, nd))\n", d3)
			}
			b.WriteString("    }\n")
		}
		b.WriteString("    return mix64(acc, wrapping_add(buf[2usize], buf[3usize]))\n}\n")
	}

	b.WriteString("\nfunc run_dag(seed: u64, depth: u32) -> u64 {\n    acc := seed\n")
	for i := 0; i < s.nDag; i++ {
		fmt.Fprintf(&b, "    acc = mix64(acc, dag_fn_%d(acc, %du64, depth))\n", i, uint64(i+1))
	}
	b.WriteString("    return acc\n}\n")

	b.WriteString(`
func main() -> i32 {
    args := io.args()
    seed := u64(args.len())
    depth := truncate[u32](seed) + 1u32
    a := run_generics(seed)
    b := run_nodes(a)
    c := run_vm(b)
    d := run_dag(c, depth)
    checksum := mix64(mix64(a, b), mix64(c, d))
    print_str("checksum=")
    print_u64(checksum)
    println()
    return 0i32
}
`)
	return b.String()
}

// ============================================================================
// RUST GENERATOR
// ============================================================================

func genRust(s cfgSpec) string {
	var b strings.Builder
	fmt.Fprintf(&b, `#[inline(always)]
fn mix64(a: u64, b: u64) -> u64 {
    let mut x = (a ^ b).wrapping_add(%du64);
    x = (x ^ (x >> 30)).wrapping_mul(%du64);
    x = (x ^ (x >> 27)).wrapping_mul(%du64);
    x ^ (x >> 31)
}

trait Metric: Copy {
    fn score(&self) -> u64;
    fn step(&mut self, salt: u64);
}

struct Ring<T: Metric> {
    buf: [T; 8],
    head: usize,
}

impl<T: Metric> Ring<T> {
    fn new(init: T) -> Self {
        Self { buf: [init; 8], head: 0 }
    }
    fn push(&mut self, v: T) {
        let idx = self.head & 7;
        self.buf[idx] = v;
        self.head = self.head.wrapping_add(1);
    }
    fn fold_mix(&mut self, salt: u64) -> u64 {
        let mut acc = salt;
        for i in 0..8usize {
            self.buf[i].step(salt.wrapping_add(i as u64));
            acc = mix64(acc, self.buf[i].score());
        }
        acc
    }
}

fn chain_pair<A: Metric, B: Metric>(a0: A, b0: B, salt: u64) -> u64 {
    let mut ra = Ring::<A>::new(a0);
    let mut rb = Ring::<B>::new(b0);
    let mut a = a0;
    let mut b = b0;
    for i in 0..4u64 {
        a.step(salt.wrapping_add(i));
        b.step((salt ^ a.score()).wrapping_add(i));
        ra.push(a);
        rb.push(b);
    }
    let s1 = ra.fold_mix(salt);
    let s2 = rb.fold_mix(s1);
    mix64(s1, s2)
}
`, mixC1, mixC2, mixC3)

	for i := 0; i < s.nRec; i++ {
		nf := recFieldCount(i)
		fmt.Fprintf(&b, "\n#[derive(Copy, Clone)]\nstruct Rec%d {", i)
		for f := 0; f < nf; f++ {
			fmt.Fprintf(&b, " f%d: u64,", f)
		}
		b.WriteString(" }\n")
		fmt.Fprintf(&b, "fn make_rec_%d(seed: u64) -> Rec%d {\n    Rec%d {", i, i, i)
		for f := 0; f < nf; f++ {
			fmt.Fprintf(&b, " f%d: mix64(seed, %du64),", f, recSalt(i)+uint64(f)*17)
		}
		b.WriteString(" }\n}\n")
		fmt.Fprintf(&b, "impl Metric for Rec%d {\n", i)
		b.WriteString("    fn score(&self) -> u64 {\n        let mut acc = self.f0;\n")
		for f := 1; f < nf; f++ {
			fmt.Fprintf(&b, "        acc = mix64(acc, self.f%d);\n", f)
		}
		b.WriteString("        acc\n    }\n")
		b.WriteString("    fn step(&mut self, salt: u64) {\n")
		for f := 0; f < nf; f++ {
			prev := (f + nf - 1) % nf
			fmt.Fprintf(&b, "        self.f%d = mix64(self.f%d, salt.wrapping_add(self.f%d ^ %du64));\n", f, f, prev, uint64(i*31+f+1))
		}
		b.WriteString("    }\n}\n")
	}

	for i := 0; i < s.nRec; i++ {
		fmt.Fprintf(&b, "\nfn run_generic_row_%d(seed: u64) -> u64 {\n    let mut acc = seed;\n    let a = make_rec_%d(seed);\n", i, i)
		for j := 0; j < s.nRec; j++ {
			fmt.Fprintf(&b, "    acc = mix64(acc, chain_pair::<Rec%d, Rec%d>(a, make_rec_%d(acc), %du64));\n", i, j, j, uint64(i*100+j+1))
		}
		b.WriteString("    acc\n}\n")
	}
	b.WriteString("\nfn run_generics(seed: u64) -> u64 {\n    let mut acc = seed;\n")
	for i := 0; i < s.nRec; i++ {
		fmt.Fprintf(&b, "    acc = mix64(acc, run_generic_row_%d(acc));\n", i)
	}
	b.WriteString("    acc\n}\n")

	b.WriteString("\nenum Node {\n")
	for v := 0; v < 24; v++ {
		nf := nodeFieldCount(v)
		fmt.Fprintf(&b, "    N%d(", v)
		for f := 0; f < nf; f++ {
			if f > 0 {
				b.WriteString(", ")
			}
			b.WriteString("u64")
		}
		b.WriteString("),\n")
	}
	b.WriteString("}\n\nfn make_node(k: u64) -> Node {\n    match k % 24 {\n")
	for v := 0; v < 24; v++ {
		nf := nodeFieldCount(v)
		if v == 23 {
			fmt.Fprintf(&b, "        _ => Node::N%d(", v)
		} else {
			fmt.Fprintf(&b, "        %d => Node::N%d(", v, v)
		}
		for f := 0; f < nf; f++ {
			if f > 0 {
				b.WriteString(", ")
			}
			fmt.Fprintf(&b, "mix64(k, %du64)", uint64(v*7+f+1))
		}
		b.WriteString("),\n")
	}
	b.WriteString("    }\n}\n")

	for e := 0; e < s.nEv; e++ {
		fmt.Fprintf(&b, "\nfn eval_node_%d(n: &Node, salt: u64) -> u64 {\n    match *n {\n", e)
		for v := 0; v < 24; v++ {
			nf := nodeFieldCount(v)
			fmt.Fprintf(&b, "        Node::N%d(", v)
			for f := 0; f < nf; f++ {
				if f > 0 {
					b.WriteString(", ")
				}
				fmt.Fprintf(&b, "x%d", f)
			}
			fmt.Fprintf(&b, ") => {\n            let mut acc = mix64(salt, x0.wrapping_add(%du64));\n", uint64(e*29+v+1))
			for f := 1; f < nf; f++ {
				fmt.Fprintf(&b, "            acc = mix64(acc, x%d ^ %du64);\n", f, uint64(e*13+f*7+v))
			}
			if e > 0 && v%5 == 0 {
				fmt.Fprintf(&b, "            let next = make_node(acc);\n            acc = mix64(acc, eval_node_%d(&next, acc ^ %du64));\n", e-1, uint64(v+1))
			}
			b.WriteString("            acc\n        }\n")
		}
		b.WriteString("    }\n}\n")
	}

	b.WriteString("\nfn run_nodes(seed: u64) -> u64 {\n    let mut acc = seed;\n")
	for e := 0; e < s.nEv; e++ {
		fmt.Fprintf(&b, "    let n%d = make_node(acc.wrapping_add(%du64));\n    acc = mix64(acc, eval_node_%d(&n%d, acc));\n", e, uint64(e+1), e, e)
	}
	b.WriteString("    acc\n}\n")

	b.WriteString("\nenum Op {")
	for o := 0; o < 32; o++ {
		fmt.Fprintf(&b, " O%d,", o)
	}
	b.WriteString(" }\n\nfn decode_op(k: u64) -> Op {\n    match k & 31 {\n")
	for o := 0; o < 32; o++ {
		if o == 31 {
			fmt.Fprintf(&b, "        _ => Op::O31,\n")
		} else {
			fmt.Fprintf(&b, "        %d => Op::O%d,\n", o, o)
		}
	}
	b.WriteString("    }\n}\n")

	for m := 0; m < s.nVM; m++ {
		fmt.Fprintf(&b, "\nfn vm_block_%d(seed: u64) -> u64 {\n", m)
		b.WriteString("    let mut mem = [0u64; 16];\n")
		for r := 0; r < 16; r++ {
			fmt.Fprintf(&b, "    let mut r%d = mix64(seed, %du64);\n    mem[%d] = r%d;\n", r, uint64(m*37+r+1), r, r)
		}
		b.WriteString("    for step in 0..8u64 {\n")
		fmt.Fprintf(&b, "        match decode_op((r0 ^ step).wrapping_add(%du64)) {\n", uint64(m*3+1))
		for o := 0; o < 32; o++ {
			ra := (o + m) & 15
			rb := (o*3 + m + 1) & 15
			rc := (o*5 + m + 7) & 15
			slot := (o + m*2) & 15
			fmt.Fprintf(&b, "            Op::O%d => {\n", o)
			fmt.Fprintf(&b, "                let tmp = mix64(r%d, r%d.wrapping_add(%du64));\n", ra, rb, uint64(m*53+o+1))
			fmt.Fprintf(&b, "                if (tmp & 3) == 0 {\n")
			fmt.Fprintf(&b, "                    r%d = tmp.wrapping_add(mem[%d]);\n", ra, slot)
			fmt.Fprintf(&b, "                } else {\n")
			fmt.Fprintf(&b, "                    r%d = tmp ^ r%d;\n", rb, rc)
			fmt.Fprintf(&b, "                }\n")
			fmt.Fprintf(&b, "                mem[%d] = mix64(r%d, r%d);\n", slot, ra, rc)
			b.WriteString("            }\n")
		}
		b.WriteString("        }\n")
		b.WriteString("    }\n")
		b.WriteString("    let mut acc = seed;\n")
		for r := 0; r < 16; r++ {
			fmt.Fprintf(&b, "    acc = mix64(acc, r%d.wrapping_add(mem[%d]));\n", r, r)
		}
		if m > 0 && m%4 == 0 {
			fmt.Fprintf(&b, "    acc = mix64(acc, vm_block_%d(acc ^ %du64));\n", m-1, uint64(m))
		}
		b.WriteString("    acc\n}\n")
	}

	b.WriteString("\nfn run_vm(seed: u64) -> u64 {\n    let mut acc = seed;\n")
	for m := 0; m < s.nVM; m++ {
		fmt.Fprintf(&b, "    acc = mix64(acc, vm_block_%d(acc));\n", m)
	}
	b.WriteString("    acc\n}\n")

	for i := 0; i < s.nDag; i++ {
		d1, d2, d3 := dagDeps(i)
		fmt.Fprintf(&b, "\nfn dag_fn_%d(x: u64, y: u64, depth: u32) -> u64 {\n", i)
		fmt.Fprintf(&b, "    let mut buf = [mix64(x, %du64), mix64(y, %du64), x ^ y, x.wrapping_add(y)];\n", uint64(i*11+1), uint64(i*17+3))
		b.WriteString("    let mut acc = mix64(buf[0], buf[1]);\n")
		b.WriteString("    if (acc & 1) == 0 {\n        buf[2] = mix64(buf[2], acc);\n    } else {\n        buf[3] = mix64(buf[3], acc);\n    }\n")
		b.WriteString("    if depth > 0 {\n        let nd = depth - 1;\n")
		if d1 >= 0 {
			fmt.Fprintf(&b, "        acc = mix64(acc, dag_fn_%d(buf[2], buf[3], nd));\n", d1)
		}
		if d2 >= 0 && d2 != d1 && i%3 == 0 {
			fmt.Fprintf(&b, "        acc = mix64(acc, dag_fn_%d(acc, buf[0], nd));\n", d2)
		}
		if d3 >= 0 && d3 != d1 && d3 != d2 && i%5 == 0 {
			fmt.Fprintf(&b, "        acc = mix64(acc, dag_fn_%d(buf[1], acc, nd));\n", d3)
		}
		b.WriteString("    }\n")
		b.WriteString("    mix64(acc, buf[2].wrapping_add(buf[3]))\n}\n")
	}

	b.WriteString("\nfn run_dag(seed: u64, depth: u32) -> u64 {\n    let mut acc = seed;\n")
	for i := 0; i < s.nDag; i++ {
		fmt.Fprintf(&b, "    acc = mix64(acc, dag_fn_%d(acc, %du64, depth));\n", i, uint64(i+1))
	}
	b.WriteString("    acc\n}\n")

	b.WriteString(`
fn main() {
    let seed = std::env::args().count() as u64;
    let depth = (seed as u32) + 1;
    let a = run_generics(seed);
    let b = run_nodes(a);
    let c = run_vm(b);
    let d = run_dag(c, depth);
    let checksum = mix64(mix64(a, b), mix64(c, d));
    println!("checksum={}", checksum);
}
`)
	return b.String()
}

// ============================================================================
// C++20 GENERATOR
// ============================================================================

func genCPP(s cfgSpec) string {
	var b strings.Builder
	fmt.Fprintf(&b, `#include <array>
#include <concepts>
#include <cstdint>
#include <cstdio>
#include <variant>

static inline uint64_t mix64(uint64_t a, uint64_t b) {
    uint64_t x = (a ^ b) + %dULL;
    x = (x ^ (x >> 30)) * %dULL;
    x = (x ^ (x >> 27)) * %dULL;
    return x ^ (x >> 31);
}

template <typename T>
concept Metric = requires(T& m, const T& cm, uint64_t salt) {
    { cm.score() } -> std::same_as<uint64_t>;
    { m.step(salt) } -> std::same_as<void>;
};

template <Metric T>
struct Ring {
    std::array<T, 8> buf;
    size_t head;
    static Ring make(T init) {
        Ring r{{init, init, init, init, init, init, init, init}, 0};
        return r;
    }
    void push(T v) {
        buf[head & 7] = v;
        head += 1;
    }
    uint64_t fold_mix(uint64_t salt) {
        uint64_t acc = salt;
        for (size_t i = 0; i < 8; i++) {
            buf[i].step(salt + static_cast<uint64_t>(i));
            acc = mix64(acc, buf[i].score());
        }
        return acc;
    }
};

template <Metric A, Metric B>
static uint64_t chain_pair(A a0, B b0, uint64_t salt) {
    auto ra = Ring<A>::make(a0);
    auto rb = Ring<B>::make(b0);
    A a = a0;
    B b = b0;
    for (uint64_t i = 0; i < 4; i++) {
        a.step(salt + i);
        b.step((salt ^ a.score()) + i);
        ra.push(a);
        rb.push(b);
    }
    uint64_t s1 = ra.fold_mix(salt);
    uint64_t s2 = rb.fold_mix(s1);
    return mix64(s1, s2);
}
`, mixC1, mixC2, mixC3)

	for i := 0; i < s.nRec; i++ {
		nf := recFieldCount(i)
		fmt.Fprintf(&b, "\nstruct Rec%d {\n", i)
		for f := 0; f < nf; f++ {
			fmt.Fprintf(&b, "    uint64_t f%d;\n", f)
		}
		b.WriteString("    uint64_t score() const {\n        uint64_t acc = f0;\n")
		for f := 1; f < nf; f++ {
			fmt.Fprintf(&b, "        acc = mix64(acc, f%d);\n", f)
		}
		b.WriteString("        return acc;\n    }\n    void step(uint64_t salt) {\n")
		for f := 0; f < nf; f++ {
			prev := (f + nf - 1) % nf
			fmt.Fprintf(&b, "        f%d = mix64(f%d, salt + (f%d ^ %dULL));\n", f, f, prev, uint64(i*31+f+1))
		}
		b.WriteString("    }\n};\n")
		fmt.Fprintf(&b, "static Rec%d make_rec_%d(uint64_t seed) {\n    return Rec%d{", i, i, i)
		for f := 0; f < nf; f++ {
			if f > 0 {
				b.WriteString(", ")
			}
			fmt.Fprintf(&b, "mix64(seed, %dULL)", recSalt(i)+uint64(f)*17)
		}
		b.WriteString("};\n}\n")
	}

	for i := 0; i < s.nRec; i++ {
		fmt.Fprintf(&b, "\nstatic uint64_t run_generic_row_%d(uint64_t seed) {\n    uint64_t acc = seed;\n    Rec%d a = make_rec_%d(seed);\n", i, i, i)
		for j := 0; j < s.nRec; j++ {
			fmt.Fprintf(&b, "    acc = mix64(acc, chain_pair<Rec%d, Rec%d>(a, make_rec_%d(acc), %dULL));\n", i, j, j, uint64(i*100+j+1))
		}
		b.WriteString("    return acc;\n}\n")
	}
	b.WriteString("\nstatic uint64_t run_generics(uint64_t seed) {\n    uint64_t acc = seed;\n")
	for i := 0; i < s.nRec; i++ {
		fmt.Fprintf(&b, "    acc = mix64(acc, run_generic_row_%d(acc));\n", i)
	}
	b.WriteString("    return acc;\n}\n")

	for v := 0; v < 24; v++ {
		nf := nodeFieldCount(v)
		fmt.Fprintf(&b, "\nstruct NodeV%d {", v)
		for f := 0; f < nf; f++ {
			fmt.Fprintf(&b, " uint64_t a%d;", f)
		}
		b.WriteString(" };")
	}
	b.WriteString("\nusing Node = std::variant<")
	for v := 0; v < 24; v++ {
		if v > 0 {
			b.WriteString(", ")
		}
		fmt.Fprintf(&b, "NodeV%d", v)
	}
	b.WriteString(">;\n\nstatic Node make_node(uint64_t k) {\n    switch (k % 24) {\n")
	for v := 0; v < 24; v++ {
		nf := nodeFieldCount(v)
		if v == 23 {
			fmt.Fprintf(&b, "        default: return NodeV%d{", v)
		} else {
			fmt.Fprintf(&b, "        case %d: return NodeV%d{", v, v)
		}
		for f := 0; f < nf; f++ {
			if f > 0 {
				b.WriteString(", ")
			}
			fmt.Fprintf(&b, "mix64(k, %dULL)", uint64(v*7+f+1))
		}
		b.WriteString("};\n")
	}
	b.WriteString("    }\n}\n")

	for e := 0; e < s.nEv; e++ {
		fmt.Fprintf(&b, "\nstatic uint64_t eval_node_%d(const Node& n, uint64_t salt) {\n    switch (n.index()) {\n", e)
		for v := 0; v < 24; v++ {
			nf := nodeFieldCount(v)
			fmt.Fprintf(&b, "        case %d: {\n            const auto& x = std::get<%d>(n);\n", v, v)
			fmt.Fprintf(&b, "            uint64_t acc = mix64(salt, x.a0 + %dULL);\n", uint64(e*29+v+1))
			for f := 1; f < nf; f++ {
				fmt.Fprintf(&b, "            acc = mix64(acc, x.a%d ^ %dULL);\n", f, uint64(e*13+f*7+v))
			}
			if e > 0 && v%5 == 0 {
				fmt.Fprintf(&b, "            Node next = make_node(acc);\n            acc = mix64(acc, eval_node_%d(next, acc ^ %dULL));\n", e-1, uint64(v+1))
			}
			b.WriteString("            return acc;\n        }\n")
		}
		b.WriteString("        default: return 0;\n    }\n}\n")
	}

	b.WriteString("\nstatic uint64_t run_nodes(uint64_t seed) {\n    uint64_t acc = seed;\n")
	for e := 0; e < s.nEv; e++ {
		fmt.Fprintf(&b, "    Node n%d = make_node(acc + %dULL);\n    acc = mix64(acc, eval_node_%d(n%d, acc));\n", e, uint64(e+1), e, e)
	}
	b.WriteString("    return acc;\n}\n")

	b.WriteString("\nenum class Op : uint8_t {")
	for o := 0; o < 32; o++ {
		fmt.Fprintf(&b, " O%d,", o)
	}
	b.WriteString(" };\n\nstatic Op decode_op(uint64_t k) { return static_cast<Op>(k & 31); }\n")

	for m := 0; m < s.nVM; m++ {
		fmt.Fprintf(&b, "\nstatic uint64_t vm_block_%d(uint64_t seed) {\n", m)
		b.WriteString("    std::array<uint64_t, 16> mem{};\n")
		for r := 0; r < 16; r++ {
			fmt.Fprintf(&b, "    uint64_t r%d = mix64(seed, %dULL);\n    mem[%d] = r%d;\n", r, uint64(m*37+r+1), r, r)
		}
		b.WriteString("    for (uint64_t step = 0; step < 8; step++) {\n")
		fmt.Fprintf(&b, "        switch (decode_op((r0 ^ step) + %dULL)) {\n", uint64(m*3+1))
		for o := 0; o < 32; o++ {
			ra := (o + m) & 15
			rb := (o*3 + m + 1) & 15
			rc := (o*5 + m + 7) & 15
			slot := (o + m*2) & 15
			fmt.Fprintf(&b, "            case Op::O%d: {\n", o)
			fmt.Fprintf(&b, "                uint64_t tmp = mix64(r%d, r%d + %dULL);\n", ra, rb, uint64(m*53+o+1))
			fmt.Fprintf(&b, "                if ((tmp & 3) == 0) { r%d = tmp + mem[%d]; } else { r%d = tmp ^ r%d; }\n", ra, slot, rb, rc)
			fmt.Fprintf(&b, "                mem[%d] = mix64(r%d, r%d);\n                break;\n            }\n", slot, ra, rc)
		}
		b.WriteString("        }\n    }\n    uint64_t acc = seed;\n")
		for r := 0; r < 16; r++ {
			fmt.Fprintf(&b, "    acc = mix64(acc, r%d + mem[%d]);\n", r, r)
		}
		if m > 0 && m%4 == 0 {
			fmt.Fprintf(&b, "    acc = mix64(acc, vm_block_%d(acc ^ %dULL));\n", m-1, uint64(m))
		}
		b.WriteString("    return acc;\n}\n")
	}

	b.WriteString("\nstatic uint64_t run_vm(uint64_t seed) {\n    uint64_t acc = seed;\n")
	for m := 0; m < s.nVM; m++ {
		fmt.Fprintf(&b, "    acc = mix64(acc, vm_block_%d(acc));\n", m)
	}
	b.WriteString("    return acc;\n}\n")

	for i := 0; i < s.nDag; i++ {
		d1, d2, d3 := dagDeps(i)
		fmt.Fprintf(&b, "\nstatic uint64_t dag_fn_%d(uint64_t x, uint64_t y, uint32_t depth) {\n", i)
		fmt.Fprintf(&b, "    std::array<uint64_t, 4> buf = {mix64(x, %dULL), mix64(y, %dULL), x ^ y, x + y};\n", uint64(i*11+1), uint64(i*17+3))
		b.WriteString("    uint64_t acc = mix64(buf[0], buf[1]);\n")
		b.WriteString("    if ((acc & 1) == 0) { buf[2] = mix64(buf[2], acc); } else { buf[3] = mix64(buf[3], acc); }\n")
		b.WriteString("    if (depth > 0) {\n        uint32_t nd = depth - 1;\n")
		if d1 >= 0 {
			fmt.Fprintf(&b, "        acc = mix64(acc, dag_fn_%d(buf[2], buf[3], nd));\n", d1)
		}
		if d2 >= 0 && d2 != d1 && i%3 == 0 {
			fmt.Fprintf(&b, "        acc = mix64(acc, dag_fn_%d(acc, buf[0], nd));\n", d2)
		}
		if d3 >= 0 && d3 != d1 && d3 != d2 && i%5 == 0 {
			fmt.Fprintf(&b, "        acc = mix64(acc, dag_fn_%d(buf[1], acc, nd));\n", d3)
		}
		b.WriteString("    }\n")
		b.WriteString("    return mix64(acc, buf[2] + buf[3]);\n}\n")
	}

	b.WriteString("\nstatic uint64_t run_dag(uint64_t seed, uint32_t depth) {\n    uint64_t acc = seed;\n")
	for i := 0; i < s.nDag; i++ {
		fmt.Fprintf(&b, "    acc = mix64(acc, dag_fn_%d(acc, %dULL, depth));\n", i, uint64(i+1))
	}
	b.WriteString("    return acc;\n}\n")

	b.WriteString(`
int main(int argc, char** argv) {
    (void)argv;
    uint64_t seed = static_cast<uint64_t>(argc);
    uint32_t depth = static_cast<uint32_t>(seed) + 1;
    uint64_t a = run_generics(seed);
    uint64_t b = run_nodes(a);
    uint64_t c = run_vm(b);
    uint64_t d = run_dag(c, depth);
    uint64_t checksum = mix64(mix64(a, b), mix64(c, d));
    std::printf("checksum=%llu\n", static_cast<unsigned long long>(checksum));
    return 0;
}
`)
	return b.String()
}

// ============================================================================
// C11 GENERATOR
// ============================================================================

func genC(s cfgSpec) string {
	var b strings.Builder
	fmt.Fprintf(&b, `#include <stdint.h>
#include <stddef.h>
#include <stdio.h>

static inline uint64_t mix64(uint64_t a, uint64_t b) {
    uint64_t x = (a ^ b) + %dULL;
    x = (x ^ (x >> 30)) * %dULL;
    x = (x ^ (x >> 27)) * %dULL;
    return x ^ (x >> 31);
}

#define DEFINE_RING(T) \
typedef struct { T buf[8]; size_t head; } Ring_##T; \
static Ring_##T ring_##T##_new(T init) { \
    Ring_##T r = {{init, init, init, init, init, init, init, init}, 0}; \
    return r; \
} \
static void ring_##T##_push(Ring_##T* r, T v) { \
    r->buf[r->head & 7] = v; \
    r->head += 1; \
} \
static uint64_t ring_##T##_fold_mix(Ring_##T* r, uint64_t salt) { \
    uint64_t acc = salt; \
    for (size_t i = 0; i < 8; i++) { \
        T##_step(&r->buf[i], salt + (uint64_t)i); \
        acc = mix64(acc, T##_score(&r->buf[i])); \
    } \
    return acc; \
}

#define DEFINE_PAIR(A, B) \
static uint64_t chain_pair_##A##_##B(A a0, B b0, uint64_t salt) { \
    Ring_##A ra = ring_##A##_new(a0); \
    Ring_##B rb = ring_##B##_new(b0); \
    A a = a0; \
    B b = b0; \
    for (uint64_t i = 0; i < 4; i++) { \
        A##_step(&a, salt + i); \
        B##_step(&b, (salt ^ A##_score(&a)) + i); \
        ring_##A##_push(&ra, a); \
        ring_##B##_push(&rb, b); \
    } \
    uint64_t s1 = ring_##A##_fold_mix(&ra, salt); \
    uint64_t s2 = ring_##B##_fold_mix(&rb, s1); \
    return mix64(s1, s2); \
}
`, mixC1, mixC2, mixC3)

	for i := 0; i < s.nRec; i++ {
		nf := recFieldCount(i)
		fmt.Fprintf(&b, "\ntypedef struct {")
		for f := 0; f < nf; f++ {
			fmt.Fprintf(&b, " uint64_t f%d;", f)
		}
		fmt.Fprintf(&b, " } Rec%d;\n", i)
		fmt.Fprintf(&b, "static Rec%d make_rec_%d(uint64_t seed) {\n    Rec%d r = {", i, i, i)
		for f := 0; f < nf; f++ {
			if f > 0 {
				b.WriteString(", ")
			}
			fmt.Fprintf(&b, "mix64(seed, %dULL)", recSalt(i)+uint64(f)*17)
		}
		b.WriteString("};\n    return r;\n}\n")
		fmt.Fprintf(&b, "static uint64_t Rec%d_score(const Rec%d* s) {\n    uint64_t acc = s->f0;\n", i, i)
		for f := 1; f < nf; f++ {
			fmt.Fprintf(&b, "    acc = mix64(acc, s->f%d);\n", f)
		}
		b.WriteString("    return acc;\n}\n")
		fmt.Fprintf(&b, "static void Rec%d_step(Rec%d* s, uint64_t salt) {\n", i, i)
		for f := 0; f < nf; f++ {
			prev := (f + nf - 1) % nf
			fmt.Fprintf(&b, "    s->f%d = mix64(s->f%d, salt + (s->f%d ^ %dULL));\n", f, f, prev, uint64(i*31+f+1))
		}
		fmt.Fprintf(&b, "}\nDEFINE_RING(Rec%d)\n", i)
	}

	for i := 0; i < s.nRec; i++ {
		for j := 0; j < s.nRec; j++ {
			fmt.Fprintf(&b, "DEFINE_PAIR(Rec%d, Rec%d)\n", i, j)
		}
	}

	for i := 0; i < s.nRec; i++ {
		fmt.Fprintf(&b, "\nstatic uint64_t run_generic_row_%d(uint64_t seed) {\n    uint64_t acc = seed;\n    Rec%d a = make_rec_%d(seed);\n", i, i, i)
		for j := 0; j < s.nRec; j++ {
			fmt.Fprintf(&b, "    acc = mix64(acc, chain_pair_Rec%d_Rec%d(a, make_rec_%d(acc), %dULL));\n", i, j, j, uint64(i*100+j+1))
		}
		b.WriteString("    return acc;\n}\n")
	}
	b.WriteString("\nstatic uint64_t run_generics(uint64_t seed) {\n    uint64_t acc = seed;\n")
	for i := 0; i < s.nRec; i++ {
		fmt.Fprintf(&b, "    acc = mix64(acc, run_generic_row_%d(acc));\n", i)
	}
	b.WriteString("    return acc;\n}\n")

	b.WriteString("\ntypedef struct {\n    uint8_t tag;\n    union {\n")
	for v := 0; v < 24; v++ {
		nf := nodeFieldCount(v)
		fmt.Fprintf(&b, "        struct {")
		for f := 0; f < nf; f++ {
			fmt.Fprintf(&b, " uint64_t a%d;", f)
		}
		fmt.Fprintf(&b, " } n%d;\n", v)
	}
	b.WriteString("    } u;\n} Node;\n\nstatic Node make_node(uint64_t k) {\n    Node n;\n    switch (k % 24) {\n")
	for v := 0; v < 24; v++ {
		nf := nodeFieldCount(v)
		if v == 23 {
			fmt.Fprintf(&b, "        default: n.tag = %d;", v)
		} else {
			fmt.Fprintf(&b, "        case %d: n.tag = %d;", v, v)
		}
		for f := 0; f < nf; f++ {
			fmt.Fprintf(&b, " n.u.n%d.a%d = mix64(k, %dULL);", v, f, uint64(v*7+f+1))
		}
		b.WriteString(" break;\n")
	}
	b.WriteString("    }\n    return n;\n}\n")

	for e := 0; e < s.nEv; e++ {
		fmt.Fprintf(&b, "\nstatic uint64_t eval_node_%d(const Node* n, uint64_t salt) {\n    switch (n->tag) {\n", e)
		for v := 0; v < 24; v++ {
			nf := nodeFieldCount(v)
			fmt.Fprintf(&b, "        case %d: {\n", v)
			fmt.Fprintf(&b, "            uint64_t acc = mix64(salt, n->u.n%d.a0 + %dULL);\n", v, uint64(e*29+v+1))
			for f := 1; f < nf; f++ {
				fmt.Fprintf(&b, "            acc = mix64(acc, n->u.n%d.a%d ^ %dULL);\n", v, f, uint64(e*13+f*7+v))
			}
			if e > 0 && v%5 == 0 {
				fmt.Fprintf(&b, "            Node next = make_node(acc);\n            acc = mix64(acc, eval_node_%d(&next, acc ^ %dULL));\n", e-1, uint64(v+1))
			}
			b.WriteString("            return acc;\n        }\n")
		}
		b.WriteString("        default: return 0;\n    }\n}\n")
	}

	b.WriteString("\nstatic uint64_t run_nodes(uint64_t seed) {\n    uint64_t acc = seed;\n")
	for e := 0; e < s.nEv; e++ {
		fmt.Fprintf(&b, "    Node n%d = make_node(acc + %dULL);\n    acc = mix64(acc, eval_node_%d(&n%d, acc));\n", e, uint64(e+1), e, e)
	}
	b.WriteString("    return acc;\n}\n")

	for m := 0; m < s.nVM; m++ {
		fmt.Fprintf(&b, "\nstatic uint64_t vm_block_%d(uint64_t seed) {\n", m)
		b.WriteString("    uint64_t mem[16] = {0};\n")
		for r := 0; r < 16; r++ {
			fmt.Fprintf(&b, "    uint64_t r%d = mix64(seed, %dULL);\n    mem[%d] = r%d;\n", r, uint64(m*37+r+1), r, r)
		}
		b.WriteString("    for (uint64_t step = 0; step < 8; step++) {\n")
		fmt.Fprintf(&b, "        switch (((r0 ^ step) + %dULL) & 31) {\n", uint64(m*3+1))
		for o := 0; o < 32; o++ {
			ra := (o + m) & 15
			rb := (o*3 + m + 1) & 15
			rc := (o*5 + m + 7) & 15
			slot := (o + m*2) & 15
			fmt.Fprintf(&b, "            case %d: {\n", o)
			fmt.Fprintf(&b, "                uint64_t tmp = mix64(r%d, r%d + %dULL);\n", ra, rb, uint64(m*53+o+1))
			fmt.Fprintf(&b, "                if ((tmp & 3) == 0) { r%d = tmp + mem[%d]; } else { r%d = tmp ^ r%d; }\n", ra, slot, rb, rc)
			fmt.Fprintf(&b, "                mem[%d] = mix64(r%d, r%d);\n                break;\n            }\n", slot, ra, rc)
		}
		b.WriteString("        }\n    }\n    uint64_t acc = seed;\n")
		for r := 0; r < 16; r++ {
			fmt.Fprintf(&b, "    acc = mix64(acc, r%d + mem[%d]);\n", r, r)
		}
		if m > 0 && m%4 == 0 {
			fmt.Fprintf(&b, "    acc = mix64(acc, vm_block_%d(acc ^ %dULL));\n", m-1, uint64(m))
		}
		b.WriteString("    return acc;\n}\n")
	}

	b.WriteString("\nstatic uint64_t run_vm(uint64_t seed) {\n    uint64_t acc = seed;\n")
	for m := 0; m < s.nVM; m++ {
		fmt.Fprintf(&b, "    acc = mix64(acc, vm_block_%d(acc));\n", m)
	}
	b.WriteString("    return acc;\n}\n")

	for i := 0; i < s.nDag; i++ {
		d1, d2, d3 := dagDeps(i)
		fmt.Fprintf(&b, "\nstatic uint64_t dag_fn_%d(uint64_t x, uint64_t y, uint32_t depth) {\n", i)
		fmt.Fprintf(&b, "    uint64_t buf[4] = {mix64(x, %dULL), mix64(y, %dULL), x ^ y, x + y};\n", uint64(i*11+1), uint64(i*17+3))
		b.WriteString("    uint64_t acc = mix64(buf[0], buf[1]);\n")
		b.WriteString("    if ((acc & 1) == 0) { buf[2] = mix64(buf[2], acc); } else { buf[3] = mix64(buf[3], acc); }\n")
		b.WriteString("    if (depth > 0) {\n        uint32_t nd = depth - 1;\n")
		if d1 >= 0 {
			fmt.Fprintf(&b, "        acc = mix64(acc, dag_fn_%d(buf[2], buf[3], nd));\n", d1)
		}
		if d2 >= 0 && d2 != d1 && i%3 == 0 {
			fmt.Fprintf(&b, "        acc = mix64(acc, dag_fn_%d(acc, buf[0], nd));\n", d2)
		}
		if d3 >= 0 && d3 != d1 && d3 != d2 && i%5 == 0 {
			fmt.Fprintf(&b, "        acc = mix64(acc, dag_fn_%d(buf[1], acc, nd));\n", d3)
		}
		b.WriteString("    }\n")
		b.WriteString("    return mix64(acc, buf[2] + buf[3]);\n}\n")
	}

	b.WriteString("\nstatic uint64_t run_dag(uint64_t seed, uint32_t depth) {\n    uint64_t acc = seed;\n")
	for i := 0; i < s.nDag; i++ {
		fmt.Fprintf(&b, "    acc = mix64(acc, dag_fn_%d(acc, %dULL, depth));\n", i, uint64(i+1))
	}
	b.WriteString("    return acc;\n}\n")

	b.WriteString(`
int main(int argc, char** argv) {
    (void)argv;
    uint64_t seed = (uint64_t)argc;
    uint32_t depth = (uint32_t)seed + 1;
    uint64_t a = run_generics(seed);
    uint64_t b = run_nodes(a);
    uint64_t c = run_vm(b);
    uint64_t d = run_dag(c, depth);
    uint64_t checksum = mix64(mix64(a, b), mix64(c, d));
    printf("checksum=%llu\n", (unsigned long long)checksum);
    return 0;
}
`)
	return b.String()
}

// ============================================================================
// GO GENERATOR
// ============================================================================

func genGo(s cfgSpec) string {
	var b strings.Builder
	fmt.Fprintf(&b, `package main

import (
	"fmt"
	"os"
)

func mix64(a, b uint64) uint64 {
	x := (a ^ b) + %d
	x = (x ^ (x >> 30)) * %d
	x = (x ^ (x >> 27)) * %d
	return x ^ (x >> 31)
}

type Metric[T any] interface {
	*T
	score() uint64
	step(salt uint64)
}

type Ring[T any, PT Metric[T]] struct {
	buf  [8]T
	head int
}

func newRing[T any, PT Metric[T]](init T) Ring[T, PT] {
	return Ring[T, PT]{buf: [8]T{init, init, init, init, init, init, init, init}}
}

func (r *Ring[T, PT]) push(v T) {
	r.buf[r.head&7] = v
	r.head++
}

func (r *Ring[T, PT]) foldMix(salt uint64) uint64 {
	acc := salt
	for i := 0; i < 8; i++ {
		p := PT(&r.buf[i])
		p.step(salt + uint64(i))
		acc = mix64(acc, p.score())
	}
	return acc
}

func chainPair[A any, PA Metric[A], B any, PB Metric[B]](a0 A, b0 B, salt uint64) uint64 {
	ra := newRing[A, PA](a0)
	rb := newRing[B, PB](b0)
	a := a0
	b := b0
	for i := uint64(0); i < 4; i++ {
		pa := PA(&a)
		pb := PB(&b)
		pa.step(salt + i)
		pb.step((salt ^ pa.score()) + i)
		ra.push(a)
		rb.push(b)
	}
	s1 := ra.foldMix(salt)
	s2 := rb.foldMix(s1)
	return mix64(s1, s2)
}
`, mixC1, mixC2, mixC3)

	for i := 0; i < s.nRec; i++ {
		nf := recFieldCount(i)
		fmt.Fprintf(&b, "\ntype Rec%d struct {", i)
		for f := 0; f < nf; f++ {
			fmt.Fprintf(&b, " f%d uint64;", f)
		}
		b.WriteString(" }\n")
		fmt.Fprintf(&b, "func makeRec%d(seed uint64) Rec%d {\n\treturn Rec%d{", i, i, i)
		for f := 0; f < nf; f++ {
			if f > 0 {
				b.WriteString(", ")
			}
			fmt.Fprintf(&b, "f%d: mix64(seed, %d)", f, recSalt(i)+uint64(f)*17)
		}
		b.WriteString("}\n}\n")
		fmt.Fprintf(&b, "func (s *Rec%d) score() uint64 {\n\tacc := s.f0\n", i)
		for f := 1; f < nf; f++ {
			fmt.Fprintf(&b, "\tacc = mix64(acc, s.f%d)\n", f)
		}
		b.WriteString("\treturn acc\n}\n")
		fmt.Fprintf(&b, "func (s *Rec%d) step(salt uint64) {\n", i)
		for f := 0; f < nf; f++ {
			prev := (f + nf - 1) % nf
			fmt.Fprintf(&b, "\ts.f%d = mix64(s.f%d, salt+(s.f%d^%d))\n", f, f, prev, uint64(i*31+f+1))
		}
		b.WriteString("}\n")
	}

	for i := 0; i < s.nRec; i++ {
		fmt.Fprintf(&b, "\nfunc runGenericRow%d(seed uint64) uint64 {\n\tacc := seed\n\ta := makeRec%d(seed)\n", i, i)
		for j := 0; j < s.nRec; j++ {
			fmt.Fprintf(&b, "\tacc = mix64(acc, chainPair[Rec%d, *Rec%d, Rec%d, *Rec%d](a, makeRec%d(acc), %d))\n", i, i, j, j, j, uint64(i*100+j+1))
		}
		b.WriteString("\treturn acc\n}\n")
	}
	b.WriteString("\nfunc runGenerics(seed uint64) uint64 {\n\tacc := seed\n")
	for i := 0; i < s.nRec; i++ {
		fmt.Fprintf(&b, "\tacc = mix64(acc, runGenericRow%d(acc))\n", i)
	}
	b.WriteString("\treturn acc\n}\n")

	b.WriteString("\ntype Node struct {\n\ttag uint8\n\ta0, a1, a2, a3 uint64\n}\n\nfunc makeNode(k uint64) Node {\n\tswitch k % 24 {\n")
	for v := 0; v < 24; v++ {
		nf := nodeFieldCount(v)
		if v == 23 {
			fmt.Fprintf(&b, "\tdefault:\n\t\treturn Node{tag: %d", v)
		} else {
			fmt.Fprintf(&b, "\tcase %d:\n\t\treturn Node{tag: %d", v, v)
		}
		for f := 0; f < nf; f++ {
			fmt.Fprintf(&b, ", a%d: mix64(k, %d)", f, uint64(v*7+f+1))
		}
		b.WriteString("}\n")
	}
	b.WriteString("\t}\n}\n")

	for e := 0; e < s.nEv; e++ {
		fmt.Fprintf(&b, "\nfunc evalNode%d(n *Node, salt uint64) uint64 {\n\tswitch n.tag {\n", e)
		for v := 0; v < 24; v++ {
			nf := nodeFieldCount(v)
			fmt.Fprintf(&b, "\tcase %d:\n\t\tacc := mix64(salt, n.a0+%d)\n", v, uint64(e*29+v+1))
			for f := 1; f < nf; f++ {
				fmt.Fprintf(&b, "\t\tacc = mix64(acc, n.a%d^%d)\n", f, uint64(e*13+f*7+v))
			}
			if e > 0 && v%5 == 0 {
				fmt.Fprintf(&b, "\t\tnext := makeNode(acc)\n\t\tacc = mix64(acc, evalNode%d(&next, acc^%d))\n", e-1, uint64(v+1))
			}
			b.WriteString("\t\treturn acc\n")
		}
		b.WriteString("\tdefault:\n\t\treturn 0\n\t}\n}\n")
	}

	b.WriteString("\nfunc runNodes(seed uint64) uint64 {\n\tacc := seed\n")
	for e := 0; e < s.nEv; e++ {
		fmt.Fprintf(&b, "\tn%d := makeNode(acc + %d)\n\tacc = mix64(acc, evalNode%d(&n%d, acc))\n", e, uint64(e+1), e, e)
	}
	b.WriteString("\treturn acc\n}\n")

	for m := 0; m < s.nVM; m++ {
		fmt.Fprintf(&b, "\nfunc vmBlock%d(seed uint64) uint64 {\n\tvar mem [16]uint64\n", m)
		for r := 0; r < 16; r++ {
			fmt.Fprintf(&b, "\tr%d := mix64(seed, %d)\n\tmem[%d] = r%d\n", r, uint64(m*37+r+1), r, r)
		}
		b.WriteString("\tfor step := uint64(0); step < 8; step++ {\n")
		fmt.Fprintf(&b, "\t\tswitch ((r0 ^ step) + %d) & 31 {\n", uint64(m*3+1))
		for o := 0; o < 32; o++ {
			ra := (o + m) & 15
			rb := (o*3 + m + 1) & 15
			rc := (o*5 + m + 7) & 15
			slot := (o + m*2) & 15
			fmt.Fprintf(&b, "\t\tcase %d:\n", o)
			fmt.Fprintf(&b, "\t\t\ttmp := mix64(r%d, r%d+%d)\n", ra, rb, uint64(m*53+o+1))
			fmt.Fprintf(&b, "\t\t\tif (tmp & 3) == 0 { r%d = tmp + mem[%d] } else { r%d = tmp ^ r%d }\n", ra, slot, rb, rc)
			fmt.Fprintf(&b, "\t\t\tmem[%d] = mix64(r%d, r%d)\n", slot, ra, rc)
		}
		b.WriteString("\t\t}\n\t}\n\tacc := seed\n")
		for r := 0; r < 16; r++ {
			fmt.Fprintf(&b, "\tacc = mix64(acc, r%d+mem[%d])\n", r, r)
		}
		if m > 0 && m%4 == 0 {
			fmt.Fprintf(&b, "\tacc = mix64(acc, vmBlock%d(acc^%d))\n", m-1, uint64(m))
		}
		b.WriteString("\treturn acc\n}\n")
	}

	b.WriteString("\nfunc runVM(seed uint64) uint64 {\n\tacc := seed\n")
	for m := 0; m < s.nVM; m++ {
		fmt.Fprintf(&b, "\tacc = mix64(acc, vmBlock%d(acc))\n", m)
	}
	b.WriteString("\treturn acc\n}\n")

	for i := 0; i < s.nDag; i++ {
		d1, d2, d3 := dagDeps(i)
		fmt.Fprintf(&b, "\nfunc dagFn%d(x, y uint64, depth uint32) uint64 {\n", i)
		fmt.Fprintf(&b, "\tbuf := [4]uint64{mix64(x, %d), mix64(y, %d), x ^ y, x + y}\n", uint64(i*11+1), uint64(i*17+3))
		b.WriteString("\tacc := mix64(buf[0], buf[1])\n")
		b.WriteString("\tif (acc & 1) == 0 { buf[2] = mix64(buf[2], acc) } else { buf[3] = mix64(buf[3], acc) }\n")
		if d1 >= 0 {
			b.WriteString("\tif depth > 0 {\n\t\tnd := depth - 1\n")
			fmt.Fprintf(&b, "\t\tacc = mix64(acc, dagFn%d(buf[2], buf[3], nd))\n", d1)
			if d2 >= 0 && d2 != d1 && i%3 == 0 {
				fmt.Fprintf(&b, "\t\tacc = mix64(acc, dagFn%d(acc, buf[0], nd))\n", d2)
			}
			if d3 >= 0 && d3 != d1 && d3 != d2 && i%5 == 0 {
				fmt.Fprintf(&b, "\t\tacc = mix64(acc, dagFn%d(buf[1], acc, nd))\n", d3)
			}
			b.WriteString("\t}\n")
		}
		b.WriteString("\treturn mix64(acc, buf[2]+buf[3])\n}\n")
	}

	b.WriteString("\nfunc runDag(seed uint64, depth uint32) uint64 {\n\tacc := seed\n")
	for i := 0; i < s.nDag; i++ {
		fmt.Fprintf(&b, "\tacc = mix64(acc, dagFn%d(acc, %d, depth))\n", i, uint64(i+1))
	}
	b.WriteString("\treturn acc\n}\n")

	b.WriteString(`
func main() {
	seed := uint64(len(os.Args))
	depth := uint32(seed) + 1
	a := runGenerics(seed)
	b := runNodes(a)
	c := runVM(b)
	d := runDag(c, depth)
	checksum := mix64(mix64(a, b), mix64(c, d))
	fmt.Printf("checksum=%d\n", checksum)
}
`)
	return b.String()
}

// ============================================================================
// BLOOD GENERATOR
// ============================================================================

func genBlood(s cfgSpec) string {
	var b strings.Builder
	b.WriteString("namespace stress\n\n")
	fmt.Fprintf(&b, `@overflow(wrap)
fn mix64(a: u64, b: u64) -> u64 {
    let x: u64 = (a ^ b) + %du64
    x = (x ^ (x >> 30u64)) * %du64
    x = (x ^ (x >> 27u64)) * %du64
    x ^ (x >> 31u64)
}

trait Metric {
    fn score(s: Self) -> u64
    fn step(mut s: Self, salt: u64)
}

struct Ring<T: Metric + std.Copy> {
    buf: [T; 8],
    head: u64,
}

fn Ring.new<T: Metric + std.Copy>(move init: T) -> Ring<T> {
    Ring { buf: [init, init, init, init, init, init, init, init], head: 0u64 }
}

@overflow(wrap)
fn Ring.push<T: Metric + std.Copy>(mut r: Ring<T>, move v: T) {
    let idx: u64 = r.head & 7u64
    r.buf[idx] = v
    r.head = r.head + 1u64
}

@overflow(wrap)
fn Ring.fold_mix<T: Metric + std.Copy>(mut r: Ring<T>, salt: u64) -> u64 {
    let acc: u64 = salt
    for i in 0u64..8u64 {
        r.buf[i].step(salt + i)
        acc = mix64(acc, r.buf[i].score())
    }
    acc
}

@overflow(wrap)
fn chain_pair<A: Metric + std.Copy, B: Metric + std.Copy>(move a0: A, move b0: B, salt: u64) -> u64 {
    let ra = Ring.new<A>(move a0)
    let rb = Ring.new<B>(move b0)
    let a = a0
    let b = b0
    for i in 0u64..4u64 {
        a.step(salt + i)
        b.step((salt ^ a.score()) + i)
        ra.push(move a)
        rb.push(move b)
    }
    let s1: u64 = ra.fold_mix(salt)
    let s2: u64 = rb.fold_mix(s1)
    mix64(s1, s2)
}
`, mixC1, mixC2, mixC3)

	for i := 0; i < s.nRec; i++ {
		nf := recFieldCount(i)
		fmt.Fprintf(&b, "\n@derive(Copy)\nstruct Rec%d {", i)
		for f := 0; f < nf; f++ {
			if f > 0 {
				b.WriteString(",")
			}
			fmt.Fprintf(&b, " f%d: u64", f)
		}
		b.WriteString(" }\n")
		fmt.Fprintf(&b, "fn make_rec_%d(seed: u64) -> Rec%d {\n    Rec%d {", i, i, i)
		for f := 0; f < nf; f++ {
			if f > 0 {
				b.WriteString(",")
			}
			fmt.Fprintf(&b, " f%d: mix64(seed, %du64)", f, recSalt(i)+uint64(f)*17)
		}
		b.WriteString(" }\n}\n")
		fmt.Fprintf(&b, "impl Metric for Rec%d {\n", i)
		fmt.Fprintf(&b, "    fn score(s: Rec%d) -> u64 {\n        let acc: u64 = s.f0\n", i)
		for f := 1; f < nf; f++ {
			fmt.Fprintf(&b, "        acc = mix64(acc, s.f%d)\n", f)
		}
		b.WriteString("        acc\n    }\n")
		fmt.Fprintf(&b, "    @overflow(wrap)\n    fn step(mut s: Rec%d, salt: u64) {\n", i)
		for f := 0; f < nf; f++ {
			prev := (f + nf - 1) % nf
			fmt.Fprintf(&b, "        s.f%d = mix64(s.f%d, salt + (s.f%d ^ %du64))\n", f, f, prev, uint64(i*31+f+1))
		}
		b.WriteString("    }\n}\n")
	}

	for i := 0; i < s.nRec; i++ {
		fmt.Fprintf(&b, "\nfn run_generic_row_%d(seed: u64) -> u64 {\n    let acc: u64 = seed\n    let a = make_rec_%d(seed)\n", i, i)
		for j := 0; j < s.nRec; j++ {
			fmt.Fprintf(&b, "    acc = mix64(acc, chain_pair<Rec%d, Rec%d>(move a, move make_rec_%d(acc), %du64))\n", i, j, j, uint64(i*100+j+1))
		}
		b.WriteString("    acc\n}\n")
	}
	b.WriteString("\nfn run_generics(seed: u64) -> u64 {\n    let acc: u64 = seed\n")
	for i := 0; i < s.nRec; i++ {
		fmt.Fprintf(&b, "    acc = mix64(acc, run_generic_row_%d(acc))\n", i)
	}
	b.WriteString("    acc\n}\n")

	b.WriteString("\n@derive(Copy)\nenum Node {\n")
	for v := 0; v < 24; v++ {
		nf := nodeFieldCount(v)
		if nf == 1 {
			fmt.Fprintf(&b, "    N%d(u64),\n", v)
		} else {
			fmt.Fprintf(&b, "    N%d {", v)
			for f := 0; f < nf; f++ {
				if f > 0 {
					b.WriteString(",")
				}
				fmt.Fprintf(&b, " a%d: u64", f)
			}
			b.WriteString(" },\n")
		}
	}
	b.WriteString("}\n\nfn make_node(k: u64) -> Node {\n    match k % 24u64 {\n")
	for v := 0; v < 24; v++ {
		nf := nodeFieldCount(v)
		pat := fmt.Sprintf("%du64", v)
		if v == 23 {
			pat = "_"
		}
		if nf == 1 {
			fmt.Fprintf(&b, "        %s => Node.N%d(mix64(k, %du64)),\n", pat, v, uint64(v*7+1))
		} else {
			fmt.Fprintf(&b, "        %s => Node.N%d {", pat, v)
			for f := 0; f < nf; f++ {
				if f > 0 {
					b.WriteString(",")
				}
				fmt.Fprintf(&b, " a%d: mix64(k, %du64)", f, uint64(v*7+f+1))
			}
			b.WriteString(" },\n")
		}
	}
	b.WriteString("    }\n}\n")

	for e := 0; e < s.nEv; e++ {
		fmt.Fprintf(&b, "\n@overflow(wrap)\nfn eval_node_%d(n: Node, salt: u64) -> u64 {\n    match n {\n", e)
		for v := 0; v < 24; v++ {
			nf := nodeFieldCount(v)
			if nf == 1 {
				fmt.Fprintf(&b, "        Node.N%d(a0) => {\n", v)
			} else {
				fmt.Fprintf(&b, "        Node.N%d {", v)
				for f := 0; f < nf; f++ {
					if f > 0 {
						b.WriteString(",")
					}
					fmt.Fprintf(&b, " a%d", f)
				}
				b.WriteString(" } => {\n")
			}
			fmt.Fprintf(&b, "            let acc: u64 = mix64(salt, a0 + %du64)\n", uint64(e*29+v+1))
			for f := 1; f < nf; f++ {
				fmt.Fprintf(&b, "            acc = mix64(acc, a%d ^ %du64)\n", f, uint64(e*13+f*7+v))
			}
			if e > 0 && v%5 == 0 {
				fmt.Fprintf(&b, "            let next = make_node(acc)\n            acc = mix64(acc, eval_node_%d(next, acc ^ %du64))\n", e-1, uint64(v+1))
			}
			b.WriteString("            acc\n        },\n")
		}
		b.WriteString("    }\n}\n")
	}

	b.WriteString("\n@overflow(wrap)\nfn run_nodes(seed: u64) -> u64 {\n    let acc: u64 = seed\n")
	for e := 0; e < s.nEv; e++ {
		fmt.Fprintf(&b, "    let n%d = make_node(acc + %du64)\n    acc = mix64(acc, eval_node_%d(n%d, acc))\n", e, uint64(e+1), e, e)
	}
	b.WriteString("    acc\n}\n")

	b.WriteString("\n@derive(Copy)\nenum Op {")
	for o := 0; o < 32; o++ {
		if o > 0 {
			b.WriteString(",")
		}
		fmt.Fprintf(&b, " O%d", o)
	}
	b.WriteString(" }\n\nfn decode_op(k: u64) -> Op {\n    match k & 31u64 {\n")
	for o := 0; o < 32; o++ {
		if o == 31 {
			b.WriteString("        _ => Op.O31,\n")
		} else {
			fmt.Fprintf(&b, "        %du64 => Op.O%d,\n", o, o)
		}
	}
	b.WriteString("    }\n}\n")

	for m := 0; m < s.nVM; m++ {
		fmt.Fprintf(&b, "\n@overflow(wrap)\nfn vm_block_%d(seed: u64) -> u64 {\n", m)
		b.WriteString("    let mem: [u64; 16] = [0u64, 0u64, 0u64, 0u64, 0u64, 0u64, 0u64, 0u64, 0u64, 0u64, 0u64, 0u64, 0u64, 0u64, 0u64, 0u64]\n")
		for r := 0; r < 16; r++ {
			fmt.Fprintf(&b, "    let r%d: u64 = mix64(seed, %du64)\n    mem[%du64] = r%d\n", r, uint64(m*37+r+1), r, r)
		}
		b.WriteString("    for step in 0u64..8u64 {\n")
		fmt.Fprintf(&b, "        match decode_op((r0 ^ step) + %du64) {\n", uint64(m*3+1))
		for o := 0; o < 32; o++ {
			ra := (o + m) & 15
			rb := (o*3 + m + 1) & 15
			rc := (o*5 + m + 7) & 15
			slot := (o + m*2) & 15
			fmt.Fprintf(&b, "            Op.O%d => {\n", o)
			fmt.Fprintf(&b, "                let tmp: u64 = mix64(r%d, r%d + %du64)\n", ra, rb, uint64(m*53+o+1))
			fmt.Fprintf(&b, "                if (tmp & 3u64) == 0u64 {\n")
			fmt.Fprintf(&b, "                    r%d = tmp + mem[%du64]\n", ra, slot)
			fmt.Fprintf(&b, "                } else {\n")
			fmt.Fprintf(&b, "                    r%d = tmp ^ r%d\n", rb, rc)
			fmt.Fprintf(&b, "                }\n")
			fmt.Fprintf(&b, "                mem[%du64] = mix64(r%d, r%d)\n", slot, ra, rc)
			b.WriteString("            },\n")
		}
		b.WriteString("        }\n")
		b.WriteString("    }\n")
		b.WriteString("    let acc: u64 = seed\n")
		for r := 0; r < 16; r++ {
			fmt.Fprintf(&b, "    acc = mix64(acc, r%d + mem[%du64])\n", r, r)
		}
		if m > 0 && m%4 == 0 {
			fmt.Fprintf(&b, "    acc = mix64(acc, vm_block_%d(acc ^ %du64))\n", m-1, uint64(m))
		}
		b.WriteString("    acc\n}\n")
	}

	b.WriteString("\nfn run_vm(seed: u64) -> u64 {\n    let acc: u64 = seed\n")
	for m := 0; m < s.nVM; m++ {
		fmt.Fprintf(&b, "    acc = mix64(acc, vm_block_%d(acc))\n", m)
	}
	b.WriteString("    acc\n}\n")

	for i := 0; i < s.nDag; i++ {
		d1, d2, d3 := dagDeps(i)
		fmt.Fprintf(&b, "\n@overflow(wrap)\nfn dag_fn_%d(x: u64, y: u64, depth: u32) -> u64 {\n", i)
		fmt.Fprintf(&b, "    let buf: [u64; 4] = [mix64(x, %du64), mix64(y, %du64), x ^ y, x + y]\n", uint64(i*11+1), uint64(i*17+3))
		b.WriteString("    let acc: u64 = mix64(buf[0u64], buf[1u64])\n")
		b.WriteString("    if (acc & 1u64) == 0u64 {\n        buf[2u64] = mix64(buf[2u64], acc)\n    } else {\n        buf[3u64] = mix64(buf[3u64], acc)\n    }\n")
		if d1 >= 0 {
			b.WriteString("    if depth > 0u32 {\n        let nd: u32 = depth - 1u32\n")
			fmt.Fprintf(&b, "        acc = mix64(acc, dag_fn_%d(buf[2u64], buf[3u64], nd))\n", d1)
			if d2 >= 0 && d2 != d1 && i%3 == 0 {
				fmt.Fprintf(&b, "        acc = mix64(acc, dag_fn_%d(acc, buf[0u64], nd))\n", d2)
			}
			if d3 >= 0 && d3 != d1 && d3 != d2 && i%5 == 0 {
				fmt.Fprintf(&b, "        acc = mix64(acc, dag_fn_%d(buf[1u64], acc, nd))\n", d3)
			}
			b.WriteString("    }\n")
		}
		b.WriteString("    mix64(acc, buf[2u64] + buf[3u64])\n}\n")
	}

	b.WriteString("\nfn run_dag(seed: u64, depth: u32) -> u64 {\n    let acc: u64 = seed\n")
	for i := 0; i < s.nDag; i++ {
		fmt.Fprintf(&b, "    acc = mix64(acc, dag_fn_%d(acc, %du64, depth))\n", i, uint64(i+1))
	}
	b.WriteString("    acc\n}\n")

	b.WriteString(`
pub fn main() needs { std.sys.Stdio, std.sys.Env } fails { std.sys.IoError } {
    // std.os.args() excludes argv[0]; add 1 so seed matches C/Rust/Go/Kern argc.
    let seed: u64 = std.os.args().len() + 1u64
    let depth: u32 = seed.to_u32() + 1u32
    let a: u64 = run_generics(seed)
    let b: u64 = run_nodes(a)
    let c: u64 = run_vm(b)
    let d: u64 = run_dag(c, depth)
    let checksum: u64 = mix64(mix64(a, b), mix64(c, d))
    std.sys.Stdio.write_out("checksum=$checksum\n")?
}
`)
	return b.String()
}

// ============================================================================
// RATTLE GENERATOR (#![dialect(Rust)], x86_64 Linux upstream compiler)
// ============================================================================

func genRattle(s cfgSpec) string {
	// Rattle's Rust dialect accepts Rust syntax with wrapping arithmetic for
	// proof-free modular ops and compiles via `rattle build --unproved`.
	body := strings.TrimPrefix(genRust(s), "#[inline(always)]\n")
	return "#![dialect(Rust)]\n\n" + body
}
