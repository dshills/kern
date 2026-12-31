"""Deterministic matched Go and Kern compile-stress source generator.

Ports the scale-parameterized workload from bench/compile_stress/gen.go so
the benchmark suite can generate identical Go and Kern programs directly in
Python 3.9+ without compiling the Go stress harness first.

At scale=1 both generated programs must print:
    checksum=12749891652333117353
"""

from typing import Dict, List, Tuple

MIX_C1 = 0x9E3779B97F4A7C15
MIX_C2 = 0xBF58476D1CE4E5B9
MIX_C3 = 0x94D049BB133111EB
MASK64 = (1 << 64) - 1

SCALE_1_CHECKSUM = "checksum=12749891652333117353"


def spec_for_scale(scale: int) -> Dict[str, int]:
    """Return generator dimensions matching bench/compile_stress."""
    if scale < 1:
        scale = 1
    n_rec = 16
    if scale >= 2:
        n_rec = 20
    if scale >= 3:
        n_rec = 24
    return {
        "n_rec": n_rec,
        "n_vm": 40 * scale,
        "n_ev": 24 * scale,
        "n_dag": 120 * scale,
    }


def _rec_field_count(i: int) -> int:
    return (i % 4) + 2


def _node_field_count(v: int) -> int:
    return (v % 4) + 1


def _rec_salt(i: int) -> int:
    return (((i + 1) * 0x517CC1B727220A95) & MASK64) ^ 0x123456789ABCDEF0


def _dag_deps(i: int) -> Tuple[int, int, int]:
    if i == 0:
        return (-1, -1, -1)
    return (i - 1, (i * 7) % i, (i * 13) % i)


def gen_kern(spec: Dict[str, int]) -> str:
    """Generate the Kern compile-stress source for the given spec."""
    n_rec = spec["n_rec"]
    n_vm = spec["n_vm"]
    n_ev = spec["n_ev"]
    n_dag = spec["n_dag"]

    out: List[str] = []
    append = out.append

    append('module main\nimport "std/io"\n\n')
    append(
        "func mix64(a: u64, b: u64) -> u64 {\n"
        "    x := wrapping_add(a ^ b, %du64)\n"
        "    x = wrapping_mul(x ^ (x >> 30u32), %du64)\n"
        "    x = wrapping_mul(x ^ (x >> 27u32), %du64)\n"
        "    return x ^ (x >> 31u32)\n"
        "}\n\n"
        "interface Metric {\n"
        "    func score(view self) -> u64\n"
        "    func step(edit self, salt: u64)\n"
        "}\n\n"
        "struct Ring[T: Metric + Copy] {\n"
        "    buf: [8]T\n"
        "    head: usize\n"
        "}\n\n"
        "impl [T: Metric + Copy] Ring[T] {\n"
        "    func new(init: T) -> Ring[T] {\n"
        "        return Ring[T] { buf: [init, init, init, init, init, init, init, init], head: 0usize }\n"
        "    }\n"
        "    func push(edit self, v: T) {\n"
        "        idx := self.head & 7usize\n"
        "        self.buf[idx] = v\n"
        "        self.head = wrapping_add(self.head, 1usize)\n"
        "    }\n"
        "    func fold_mix(edit self, salt: u64) -> u64 {\n"
        "        acc := salt\n"
        "        for i in 0usize..8usize {\n"
        "            self.buf[i].step(wrapping_add(salt, u64(i)))\n"
        "            acc = mix64(acc, self.buf[i].score())\n"
        "        }\n"
        "        return acc\n"
        "    }\n"
        "}\n\n"
        "func chain_pair[A: Metric + Copy, B: Metric + Copy](a0: A, b0: B, salt: u64) -> u64 {\n"
        "    ra := Ring[A].new(a0)\n"
        "    rb := Ring[B].new(b0)\n"
        "    a := a0\n"
        "    b := b0\n"
        "    for i in 0u64..4u64 {\n"
        "        a.step(wrapping_add(salt, i))\n"
        "        b.step(wrapping_add(salt ^ a.score(), i))\n"
        "        ra.push(a)\n"
        "        rb.push(b)\n"
        "    }\n"
        "    s1 := ra.fold_mix(salt)\n"
        "    s2 := rb.fold_mix(s1)\n"
        "    return mix64(s1, s2)\n"
        "}\n" % (MIX_C1, MIX_C2, MIX_C3)
    )

    # 1. Concrete Metric record types (Rec0 .. Rec_{n_rec-1}).
    for i in range(n_rec):
        nf = _rec_field_count(i)
        fields = "".join(" f%d: u64;" % f for f in range(nf))
        append("\nstruct Rec%d {%s }\n" % (i, fields))
        salt_base = _rec_salt(i)
        init_fields = ", ".join(
            "f%d: mix64(seed, %du64)" % (f, (salt_base + f * 17) & MASK64)
            for f in range(nf)
        )
        append("func make_rec_%d(seed: u64) -> Rec%d {\n" % (i, i))
        append("    return Rec%d { %s }\n}\n" % (i, init_fields))
        append("impl Metric for Rec%d {\n" % i)
        append("    func score(view self) -> u64 {\n        acc := self.f0\n")
        for f in range(1, nf):
            append("        acc = mix64(acc, self.f%d)\n" % f)
        append("        return acc\n    }\n")
        append("    func step(edit self, salt: u64) {\n")
        for f in range(nf):
            prev = (f + nf - 1) % nf
            append(
                "        self.f%d = mix64(self.f%d, wrapping_add(salt, self.f%d ^ %du64))\n"
                % (f, f, prev, i * 31 + f + 1)
            )
        append("    }\n}\n")

    for i in range(n_rec):
        append(
            "\nfunc run_generic_row_%d(seed: u64) -> u64 {\n"
            "    acc := seed\n"
            "    a := make_rec_%d(seed)\n" % (i, i)
        )
        for j in range(n_rec):
            append(
                "    acc = mix64(acc, chain_pair[Rec%d, Rec%d](a, make_rec_%d(acc), %du64))\n"
                % (i, j, j, i * 100 + j + 1)
            )
        append("    return acc\n}\n")

    append("\nfunc run_generics(seed: u64) -> u64 {\n    acc := seed\n")
    for i in range(n_rec):
        append("    acc = mix64(acc, run_generic_row_%d(acc))\n" % i)
    append("    return acc\n}\n")

    # 2. 24-variant tagged union + n_ev evaluators.
    append("\nunion Node {\n")
    for v in range(24):
        nf = _node_field_count(v)
        params = ", ".join("a%d: u64" % f for f in range(nf))
        append("    N%d(%s)\n" % (v, params))
    append("}\n\nfunc make_node(k: u64) -> Node {\n    tag := k % 24u64\n")
    for v in range(24):
        nf = _node_field_count(v)
        args = ", ".join("mix64(k, %du64)" % (v * 7 + f + 1) for f in range(nf))
        if v == 23:
            append("    return Node.N%d(%s)\n" % (v, args))
        else:
            append("    if tag == %du64 { return Node.N%d(%s) }\n" % (v, v, args))
    append("}\n")

    for e in range(n_ev):
        append("\nfunc eval_node_%d(n: view[Node], salt: u64) -> u64 {\n    match n {\n" % e)
        for v in range(24):
            nf = _node_field_count(v)
            binds = ", ".join("x%d" % f for f in range(nf))
            append("        N%d(%s) => {\n" % (v, binds))
            append("            acc := mix64(salt, wrapping_add(x0, %du64))\n" % (e * 29 + v + 1))
            for f in range(1, nf):
                append("            acc = mix64(acc, x%d ^ %du64)\n" % (f, e * 13 + f * 7 + v))
            if e > 0 and v % 5 == 0:
                append("            next := make_node(acc)\n")
                append(
                    "            acc = mix64(acc, eval_node_%d(next, acc ^ %du64))\n"
                    % (e - 1, v + 1)
                )
            append("            return acc\n        }\n")
        append("    }\n}\n")

    append("\nfunc run_nodes(seed: u64) -> u64 {\n    acc := seed\n")
    for e in range(n_ev):
        append(
            "    n%d := make_node(wrapping_add(acc, %du64))\n"
            "    acc = mix64(acc, eval_node_%d(n%d, acc))\n" % (e, e + 1, e, e)
        )
    append("    return acc\n}\n")

    # 3. 32-variant Op + n_vm 16-register 32-branch CFG blocks.
    ops = "".join(" O%d;" % o for o in range(32))
    append("\nunion Op {%s }\n\nfunc decode_op(k: u64) -> Op {\n    v := k & 31u64\n" % ops)
    for o in range(32):
        if o == 31:
            append("    return Op.O31\n")
        else:
            append("    if v == %du64 { return Op.O%d }\n" % (o, o))
    append("}\n")

    for m in range(n_vm):
        append("\nfunc vm_block_%d(seed: u64) -> u64 {\n    var mem: [16]u64 = zero()\n" % m)
        for r in range(16):
            append("    r%d := mix64(seed, %du64)\n    mem[%dusize] = r%d\n" % (r, m * 37 + r + 1, r, r))
        append("    for step in 0u64..8u64 {\n")
        append("        op := decode_op(wrapping_add(r0 ^ step, %du64))\n" % (m * 3 + 1))
        append("        match op {\n")
        for o in range(32):
            ra = (o + m) & 15
            rb = (o * 3 + m + 1) & 15
            rc = (o * 5 + m + 7) & 15
            slot = (o + m * 2) & 15
            append(
                "            O%d => {\n"
                "                tmp := mix64(r%d, wrapping_add(r%d, %du64))\n"
                "                if (tmp & 3u64) == 0u64 {\n"
                "                    r%d = wrapping_add(tmp, mem[%dusize])\n"
                "                } else {\n"
                "                    r%d = tmp ^ r%d\n"
                "                }\n"
                "                mem[%dusize] = mix64(r%d, r%d)\n"
                "            }\n"
                % (o, ra, rb, m * 53 + o + 1, ra, slot, rb, rc, slot, ra, rc)
            )
        append("        }\n    }\n    acc := seed\n")
        for r in range(16):
            append("    acc = mix64(acc, wrapping_add(r%d, mem[%dusize]))\n" % (r, r))
        if m > 0 and m % 4 == 0:
            append("    acc = mix64(acc, vm_block_%d(acc ^ %du64))\n" % (m - 1, m))
        append("    return acc\n}\n")

    append("\nfunc run_vm(seed: u64) -> u64 {\n    acc := seed\n")
    for m in range(n_vm):
        append("    acc = mix64(acc, vm_block_%d(acc))\n" % m)
    append("    return acc\n}\n")

    # 4. Dense call-DAG functions (dag_fn_0 .. dag_fn_{n_dag-1}).
    for i in range(n_dag):
        d1, d2, d3 = _dag_deps(i)
        append("\nfunc dag_fn_%d(x: u64, y: u64, depth: u32) -> u64 {\n" % i)
        append(
            "    var buf: [4]u64 = [mix64(x, %du64), mix64(y, %du64), x ^ y, wrapping_add(x, y)]\n"
            % (i * 11 + 1, i * 17 + 3)
        )
        append(
            "    acc := mix64(buf[0usize], buf[1usize])\n"
            "    if (acc & 1u64) == 0u64 {\n"
            "        buf[2usize] = mix64(buf[2usize], acc)\n"
            "    } else {\n"
            "        buf[3usize] = mix64(buf[3usize], acc)\n"
            "    }\n"
        )
        if d1 >= 0:
            append("    if depth > 0u32 {\n        nd := depth - 1u32\n")
            append("        acc = mix64(acc, dag_fn_%d(buf[2usize], buf[3usize], nd))\n" % d1)
            if d2 >= 0 and d2 != d1 and i % 3 == 0:
                append("        acc = mix64(acc, dag_fn_%d(acc, buf[0usize], nd))\n" % d2)
            if d3 >= 0 and d3 != d1 and d3 != d2 and i % 5 == 0:
                append("        acc = mix64(acc, dag_fn_%d(buf[1usize], acc, nd))\n" % d3)
            append("    }\n")
        append("    return mix64(acc, wrapping_add(buf[2usize], buf[3usize]))\n}\n")

    append("\nfunc run_dag(seed: u64, depth: u32) -> u64 {\n    acc := seed\n")
    for i in range(n_dag):
        append("    acc = mix64(acc, dag_fn_%d(acc, %du64, depth))\n" % (i, i + 1))
    append("    return acc\n}\n")

    append(
        '\nfunc main() -> i32 {\n'
        '    args := io.args()\n'
        '    seed := u64(args.len())\n'
        '    depth := truncate[u32](seed) + 1u32\n'
        '    a := run_generics(seed)\n'
        '    b := run_nodes(a)\n'
        '    c := run_vm(b)\n'
        '    d := run_dag(c, depth)\n'
        '    checksum := mix64(mix64(a, b), mix64(c, d))\n'
        '    print_str("checksum=")\n'
        '    print_u64(checksum)\n'
        '    println()\n'
        '    return 0i32\n'
        '}\n'
    )
    return "".join(out)


def gen_go(spec: Dict[str, int]) -> str:
    """Generate the matched Go compile-stress source for the given spec."""
    n_rec = spec["n_rec"]
    n_vm = spec["n_vm"]
    n_ev = spec["n_ev"]
    n_dag = spec["n_dag"]

    out: List[str] = []
    append = out.append

    append(
        'package main\n\n'
        'import (\n'
        '\t"fmt"\n'
        '\t"os"\n'
        ')\n\n'
        'func mix64(a, b uint64) uint64 {\n'
        '\tx := (a ^ b) + %d\n'
        '\tx = (x ^ (x >> 30)) * %d\n'
        '\tx = (x ^ (x >> 27)) * %d\n'
        '\treturn x ^ (x >> 31)\n'
        '}\n\n'
        'type Metric[T any] interface {\n'
        '\t*T\n'
        '\tscore() uint64\n'
        '\tstep(salt uint64)\n'
        '}\n\n'
        'type Ring[T any, PT Metric[T]] struct {\n'
        '\tbuf  [8]T\n'
        '\thead int\n'
        '}\n\n'
        'func newRing[T any, PT Metric[T]](init T) Ring[T, PT] {\n'
        '\treturn Ring[T, PT]{buf: [8]T{init, init, init, init, init, init, init, init}}\n'
        '}\n\n'
        'func (r *Ring[T, PT]) push(v T) {\n'
        '\tr.buf[r.head&7] = v\n'
        '\tr.head++\n'
        '}\n\n'
        'func (r *Ring[T, PT]) foldMix(salt uint64) uint64 {\n'
        '\tacc := salt\n'
        '\tfor i := 0; i < 8; i++ {\n'
        '\t\tp := PT(&r.buf[i])\n'
        '\t\tp.step(salt + uint64(i))\n'
        '\t\tacc = mix64(acc, p.score())\n'
        '\t}\n'
        '\treturn acc\n'
        '}\n\n'
        'func chainPair[A any, PA Metric[A], B any, PB Metric[B]](a0 A, b0 B, salt uint64) uint64 {\n'
        '\tra := newRing[A, PA](a0)\n'
        '\trb := newRing[B, PB](b0)\n'
        '\ta := a0\n'
        '\tb := b0\n'
        '\tfor i := uint64(0); i < 4; i++ {\n'
        '\t\tpa := PA(&a)\n'
        '\t\tpb := PB(&b)\n'
        '\t\tpa.step(salt + i)\n'
        '\t\tpb.step((salt ^ pa.score()) + i)\n'
        '\t\tra.push(a)\n'
        '\t\trb.push(b)\n'
        '\t}\n'
        '\ts1 := ra.foldMix(salt)\n'
        '\ts2 := rb.foldMix(s1)\n'
        '\treturn mix64(s1, s2)\n'
        '}\n' % (MIX_C1, MIX_C2, MIX_C3)
    )

    for i in range(n_rec):
        nf = _rec_field_count(i)
        fields = "".join(" f%d uint64;" % f for f in range(nf))
        append("\ntype Rec%d struct {%s }\n" % (i, fields))
        salt_base = _rec_salt(i)
        init_fields = ", ".join(
            "f%d: mix64(seed, %d)" % (f, (salt_base + f * 17) & MASK64)
            for f in range(nf)
        )
        append("func makeRec%d(seed uint64) Rec%d {\n\treturn Rec%d{%s}\n}\n" % (i, i, i, init_fields))
        append("func (s *Rec%d) score() uint64 {\n\tacc := s.f0\n" % i)
        for f in range(1, nf):
            append("\tacc = mix64(acc, s.f%d)\n" % f)
        append("\treturn acc\n}\n")
        append("func (s *Rec%d) step(salt uint64) {\n" % i)
        for f in range(nf):
            prev = (f + nf - 1) % nf
            append(
                "\ts.f%d = mix64(s.f%d, salt+(s.f%d^%d))\n"
                % (f, f, prev, i * 31 + f + 1)
            )
        append("}\n")

    for i in range(n_rec):
        append(
            "\nfunc runGenericRow%d(seed uint64) uint64 {\n"
            "\tacc := seed\n"
            "\ta := makeRec%d(seed)\n" % (i, i)
        )
        for j in range(n_rec):
            append(
                "\tacc = mix64(acc, chainPair[Rec%d, *Rec%d, Rec%d, *Rec%d](a, makeRec%d(acc), %d))\n"
                % (i, i, j, j, j, i * 100 + j + 1)
            )
        append("\treturn acc\n}\n")

    append("\nfunc runGenerics(seed uint64) uint64 {\n\tacc := seed\n")
    for i in range(n_rec):
        append("\tacc = mix64(acc, runGenericRow%d(acc))\n" % i)
    append("\treturn acc\n}\n")

    append("\ntype Node struct {\n\ttag uint8\n\ta0, a1, a2, a3 uint64\n}\n\n")
    append("func makeNode(k uint64) Node {\n\tswitch k % 24 {\n")
    for v in range(24):
        nf = _node_field_count(v)
        fields = "".join(", a%d: mix64(k, %d)" % (f, v * 7 + f + 1) for f in range(nf))
        if v == 23:
            append("\tdefault:\n\t\treturn Node{tag: %d%s}\n" % (v, fields))
        else:
            append("\tcase %d:\n\t\treturn Node{tag: %d%s}\n" % (v, v, fields))
    append("\t}\n}\n")

    for e in range(n_ev):
        append("\nfunc evalNode%d(n *Node, salt uint64) uint64 {\n\tswitch n.tag {\n" % e)
        for v in range(24):
            nf = _node_field_count(v)
            append("\tcase %d:\n\t\tacc := mix64(salt, n.a0+%d)\n" % (v, e * 29 + v + 1))
            for f in range(1, nf):
                append("\t\tacc = mix64(acc, n.a%d^%d)\n" % (f, e * 13 + f * 7 + v))
            if e > 0 and v % 5 == 0:
                append("\t\tnext := makeNode(acc)\n")
                append("\t\tacc = mix64(acc, evalNode%d(&next, acc^%d))\n" % (e - 1, v + 1))
            append("\t\treturn acc\n")
        append("\tdefault:\n\t\treturn 0\n\t}\n}\n")

    append("\nfunc runNodes(seed uint64) uint64 {\n\tacc := seed\n")
    for e in range(n_ev):
        append(
            "\tn%d := makeNode(acc + %d)\n"
            "\tacc = mix64(acc, evalNode%d(&n%d, acc))\n" % (e, e + 1, e, e)
        )
    append("\treturn acc\n}\n")

    for m in range(n_vm):
        append("\nfunc vmBlock%d(seed uint64) uint64 {\n\tvar mem [16]uint64\n" % m)
        for r in range(16):
            append("\tr%d := mix64(seed, %d)\n\tmem[%d] = r%d\n" % (r, m * 37 + r + 1, r, r))
        append("\tfor step := uint64(0); step < 8; step++ {\n")
        append("\t\tswitch ((r0 ^ step) + %d) & 31 {\n" % (m * 3 + 1))
        for o in range(32):
            ra = (o + m) & 15
            rb = (o * 3 + m + 1) & 15
            rc = (o * 5 + m + 7) & 15
            slot = (o + m * 2) & 15
            append(
                "\t\tcase %d:\n"
                "\t\t\ttmp := mix64(r%d, r%d+%d)\n"
                "\t\t\tif (tmp & 3) == 0 { r%d = tmp + mem[%d] } else { r%d = tmp ^ r%d }\n"
                "\t\t\tmem[%d] = mix64(r%d, r%d)\n"
                % (o, ra, rb, m * 53 + o + 1, ra, slot, rb, rc, slot, ra, rc)
            )
        append("\t\t}\n\t}\n\tacc := seed\n")
        for r in range(16):
            append("\tacc = mix64(acc, r%d+mem[%d])\n" % (r, r))
        if m > 0 and m % 4 == 0:
            append("\tacc = mix64(acc, vmBlock%d(acc^%d))\n" % (m - 1, m))
        append("\treturn acc\n}\n")

    append("\nfunc runVM(seed uint64) uint64 {\n\tacc := seed\n")
    for m in range(n_vm):
        append("\tacc = mix64(acc, vmBlock%d(acc))\n" % m)
    append("\treturn acc\n}\n")

    for i in range(n_dag):
        d1, d2, d3 = _dag_deps(i)
        append("\nfunc dagFn%d(x, y uint64, depth uint32) uint64 {\n" % i)
        append(
            "\tbuf := [4]uint64{mix64(x, %d), mix64(y, %d), x ^ y, x + y}\n"
            % (i * 11 + 1, i * 17 + 3)
        )
        append(
            "\tacc := mix64(buf[0], buf[1])\n"
            "\tif (acc & 1) == 0 { buf[2] = mix64(buf[2], acc) } else { buf[3] = mix64(buf[3], acc) }\n"
        )
        if d1 >= 0:
            append("\tif depth > 0 {\n\t\tnd := depth - 1\n")
            append("\t\tacc = mix64(acc, dagFn%d(buf[2], buf[3], nd))\n" % d1)
            if d2 >= 0 and d2 != d1 and i % 3 == 0:
                append("\t\tacc = mix64(acc, dagFn%d(acc, buf[0], nd))\n" % d2)
            if d3 >= 0 and d3 != d1 and d3 != d2 and i % 5 == 0:
                append("\t\tacc = mix64(acc, dagFn%d(buf[1], acc, nd))\n" % d3)
            append("\t}\n")
        append("\treturn mix64(acc, buf[2]+buf[3])\n}\n")

    append("\nfunc runDag(seed uint64, depth uint32) uint64 {\n\tacc := seed\n")
    for i in range(n_dag):
        append("\tacc = mix64(acc, dagFn%d(acc, %d, depth))\n" % (i, i + 1))
    append("\treturn acc\n}\n")

    append(
        '\nfunc main() {\n'
        '\tseed := uint64(len(os.Args))\n'
        '\tdepth := uint32(seed) + 1\n'
        '\ta := runGenerics(seed)\n'
        '\tb := runNodes(a)\n'
        '\tc := runVM(b)\n'
        '\td := runDag(c, depth)\n'
        '\tchecksum := mix64(mix64(a, b), mix64(c, d))\n'
        '\tfmt.Printf("checksum=%d\\n", checksum)\n'
        '}\n'
    )
    return "".join(out)
