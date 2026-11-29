# Cost gate — implementation plan

**Spec:** `specs/cost-gate/SPEC.md` v0.2 (§2, §3, R1 to R11, §5, §6).
**Branch:** `main`, one commit per phase after prism review. **Gates for
every phase:** `go build ./...`, `go test ./... -timeout 60m`,
`gofmt -l .` printing nothing, `golangci-lint run ./...` clean, and for
phases touching `compiler/` or `cmd/kern` also
`go test -race ./compiler/... ./cmd/...`.

**Review status.** plancritic (openai gpt-6.1-sol, profile `davin-go`),
six rounds. Coverage of the specification's requirements is complete
(35 of 35, none partial) from round five. Round five's one blocking
finding was phase 0: the plan depended on a repair that is not its own
work. The owner had it done on 2026-11-29; phase 0 below records it,
and the plan has not been through plancritic again since. The
rounds also changed the plan in substance: members are keyed by
function identity, not by name; root names come from declarations, so
a declaration with no lowered code is still found; function-value
signatures are matched with `resolve.Identical`, not by printed type;
the baseline is validated in passes by fault kind; write failures are
injected through a dependency value, not a package variable; and the
property suite runs on two separate programs, because two copies in
one program share members through rule (e). Round six's one warning
(the name a repaired method gets) is answered by phase 0's handoff
contract and was not run again.

## Phase dependencies

0 → 1 → 2 → 3 → 4 → 5 → 6. Phase 0 is a prerequisite that is not this
plan's work; it is repaired and committed (c66ed38). Phase 1 is a
pure analysis with no command.
Phase 2 exposes it as `show-reach` and moves the wire format to 0.6.
Phases 3 and 4 add `kern gate` (compare, then update). Phase 5 is the
property suite of R7 and fixes what it finds in phases 1 to 4. Phase 6
is the example, the documentation and the report. No existing command
changes behaviour in any phase except that CLI responses say
`"schema_version": "0.6"` from phase 2 on.

Known facts the plan relies on (checked while writing it, compiler at
8926aca):

- `Build(srcs, opt)` in `cmd/kern/run.go` is the show module. At
  `debug` no function is inlined or removed; at `release`
  `opt.markInlined` (`compiler/opt/inline.go`) sets `Func.Inlined` on
  every function nothing references, and the show queries skip those.
  So the plain module is `Build(srcs, "debug")`, and when the counts are
  taken at `debug` the two modules are the same one build.
- IR names: `p.f` for a function of module `p`; `Acc.add` for a method
  (no module); `p.pick[T=u64]` for an instantiation
  (`analysis.baseName` strips the suffix); `p.f$closure1` for a closure
  (`lower.go`, `Func.Closure`, `Func.Pos` the closure expression's
  span, `Func.File` its file); `T.destructor` for a destructor
  (`analysis.destructorOf`).
- `ir.Call` has `Callee` (static), `Fn` (a call through a function
  value), `Intrinsic`, and `Pos`, which is the whole call expression
  (`v.push(x)`, measured). `ir.FuncRef` and `ir.MakeClosure` create
  function values and name the function. An imported foreign function
  is an `ir.Func` with `Extern != ""` and no blocks.
- `analysis.effectSummaries(mod)` already walks static callees and
  destructors to a fixed point and labels library functions `unknown`
  (a call through a function value, `ptr_init`, `ptr_init_ctx`) or
  `assumed-unsafe`; `analysis.Allocations`, `Snapshot` and `Copies`
  give the three query results; `analysis.loc`, `dedupe`, `sortByLoc`,
  `snippet`, `clip`, `lineCol` and `funcDecls` (`budget.go`) are
  reusable. `funcDecls` names a declaration `f` or `T.f` without its
  module, so declarations are matched to IR functions by file and
  position, not by name.
- The checker counts unsafe context in `c.unsafe` and reports
  `UNSAFE_OP_OUTSIDE_UNSAFE` at four places that are operations:
  `compiler/resolve/calls.go` (a call of an imported foreign function;
  a call for which `isUnsafeOp` holds) and `compiler/resolve/exprs.go`
  (a field of a packed struct; and, since c947051, an imported foreign
  function used as a function value, which is allowed inside `unsafe`
  and is then an `unsafe_ops` entry at the name). The other places in
  `exprs.go` refuse an enumerated unsafe operation used as a function
  value whatever the context, so they are not uses. Phase 2 records
  all four, and re-reads `exprs.go` first, since it changed after this
  plan was drafted.
- `diag.Related` is `{label, start, end}` with no file (spec §16).
- `diag.WriteAt` strips `reason` and `hint` when
  `version != SchemaVersion`, and `cmd/kern/commands.go` has one
  `wire != diag.SchemaVersion` test: both mean "before 0.5" today and
  must be rewritten before the constant moves.
- `tests/harness_test.go` `TestRegistryCoverage` requires a file
  `tests/api/<code in lower case>.json` for every `api` code, which
  `cmd/kern` `TestAPIFixtures` runs expecting exactly that one
  diagnostic and exit code 2; `TestRegistryInventory` requires every
  backquoted code in the language specification and
  `docs/ownership.md` to be registered; `tests/rules_lock_test.go`
  requires `spec/rules.lock` to list every registered code;
  `spec/rules.md` is generated (`go generate ./compiler/diag`), and
  `tools/agent-api/schema.json` and `schema.md` by
  `compiler/diag/genschema`.
- `build`, `run`, `test` and `debug` are dispatched in
  `cmd/kern/main.go` before the machine-API path and parse their own
  arguments; `load` and `project.FindRoot` find the manifest.
- `show-effects` on `examples/kdb`, `ksim`, `httpd` and `ksort` labels
  4 to 25 functions `unknown`; on `kawk`, `kray` and `kvm` none.
- A name is visible to another module when it begins with a capital
  letter (`resolve.isExported`).
- A defect found on 2026-11-29 and repaired the same day (phase 0):
  two modules that each declared `struct Acc` with a method `Add`
  lowered to one IR function `Acc.Add`.

## Phase 0 — Prerequisite: methods of same-named types in two modules

**Status.** Repaired on 2026-11-29 at the owner's word, outside this
plan's work, and committed on `main` as c66ed38. Phase 1 may start.

**What it was.** The lowering named a method, a destructor and an
instantiation after a type's bare name, and so did the backends' type
and glue names, so two modules' types of one name were one. The reach
is computed on the lowered module, and on such a program that module
had one function where the source has two.

**What the repair does.** A type name that more than one module of a
program declares prints with its module (`resolve.TypeDecl.Qualified`,
`QualName`, and `Named.String()` through it): `one.Acc`, hence
`one.Acc.Add`, `Vec.push[T=one.Acc]`, `one.Tok.destructor`. A name
only one module declares prints bare, as before, and the prelude's
always do, so no name of a program without a clash changed (the whole
suite passed with no expected output edited). Fixture:
`tests/run/same_name_types`; tests: `TestQualifiedTypeNames`
(`compiler/resolve`), `TestSameNameTypesLowerApart` (`tests`).

**Exit criteria (met at c66ed38).**
- The fixture prints its expected output in the interpreter and
  natively, at `debug` and at `release`.
- `show-effects` lists two functions for the two modules' methods.
- `go test ./... -timeout 60m` passes and `golangci-lint run ./...` is
  clean.

**Handoff to phase 1.**
- A method's name in §2.1's form is the receiver's
  `TypeDecl.QualName()`, a dot and the method's name: `Acc.add` when
  one module declares `Acc`, `one.Acc.Add` when two do. The
  specification's example (`Acc.add`) stands.
- With that, two declarations of one program no longer share a name:
  functions carry their module, methods their type's printed name.
  `RootAmbiguous` (R2's "more than one declaration has the name") is
  kept as a defence and cannot be reached from source today.
- A test on the fixture with roots that call each module's `Acc.Add`
  asserts that each root's extents hold its own module's method and
  not the other's.

## Phase 1 — Reach (§2.1, §2.2, §2.3, R3)

**Goals.** Compute, for a named root, the members of its reach, their
extents and the validity of the name, as a Go API with unit tests. No
command and no wire change.

**Files.**
- `compiler/analysis/reach.go` (new):
  - `type CallStructure struct` built once from the plain module and
    the program's AST files by `NewCallStructure(prog *resolve.Program,
    plain *ir.Module) *CallStructure`. It holds: for every IR function
    its edges under rules (b), (c) and (d) (static callees, destructors
    of `Drop` types via `destructorOf`, names of `FuncRef` and
    `MakeClosure`); for every function its signature key; the list of
    functions whose value any instruction creates, by signature key;
    the signature keys of the calls through a function value in each
    function; the declaration of every user function; and the live
    set.
  - Signatures: a signature is the list of parameter conventions and
    types and the list of result types, of the called value's type
    for a call through a function value and of the created function
    for a creation; a closure's first `Func.Captures` parameters are
    left out. Two signatures match when they have the same number of
    parameters and of results, equal conventions, and types for which
    `resolve.Identical` holds pairwise. `Type.String()` is not the
    test: `Named.String()` prints a declaration's bare name, so two
    modules' `Acc` print alike. Creations are bucketed by the printed
    form only to avoid comparing every pair, and `Identical` decides
    inside a bucket.
  - Declarations: an index of every function declaration of every
    module of the program, the standard library's included (through
    `funcDecls`, over `prog.Modules`), built from the AST alone, so
    that a declaration with no lowered function is in it. Each has a
    flag saying whether its module is the standard library's
    (`Module.Std`), its file,
    its span, whether it has a body, whether its file is a test file,
    and its name in §2.1's form, computed without the IR: the file's
    module name, a dot and the function's name for a top-level
    function; the receiver type's printed name
    (`resolve.TypeDecl.QualName()`, phase 0), a dot and the function's
    name for a method. A test asserts that this name equals `baseName` of
    the IR name for every user function of every fixture of this
    phase, so the form cannot drift from what `show-effects` prints.
  - Attachment: zero or more IR functions belong to a declaration. A
    user IR function that is not a closure belongs to the declaration
    whose file is `Func.File` and whose span contains `Func.Pos.Start`;
    a closure belongs to the declaration containing its `Pos`. A
    generic nothing instantiates, and an imported foreign function,
    have a declaration and no body to traverse.
  - `func (cs *CallStructure) Reach(root string) (*Reach, RootFault)`
    where `RootFault` is one of `RootOK`, `RootNone`, `RootLibrary`,
    `RootAmbiguous`, `RootNoBody`, `RootInTest`, `RootNotLive`, tested
    in that order (R2's order) on the declaration index: no declaration
    of either kind has the name (`RootNone`); the only ones that do
    are flagged as the standard library's (`RootLibrary`); more than
    one of the program's own has it; the one that has it has no
    body; it is in a test file; none of the IR functions attached to it
    is live (which includes having none attached). `Reach` holds `Members
    map[*ir.Func]bool`, `Extents []Extent` (`File`, `Start`, `End`, `Function`:
    the declaration's name; one per user member, a closure's being its
    expression span), and `Functions []string` (sorted declaration
    names, each once).
  - Identity: edges, the visited set, the live set and membership are
    all keyed by `*ir.Func`, resolved once from `Callee`, `FuncRef.Name`
    and `MakeClosure.Name` through `mod.Func`. Names are used only to
    look a root up and to print (`Functions`, an entry's `function`).
  - The closure is a worklist: start from every IR function whose
    declaration is the root's; pop M; add its (b), (c), (d) edges; for
    each indirect-call key of M add every creation of that key (rule
    (e)). Functions without blocks are members with no edges.
  - Live set: the same closure started from `main` and from every
    function with `Extern != ""` and a body.
  - `func (r *Reach) Function(l diag.Loc) (string, bool)`: the extent
    holding `l` (file equal, `Start <= l.Span.Start < End`), innermost
    first, and its declaration name.
- `compiler/analysis/reach_test.go` (new): each program is a string in
  the test, built with the package's existing test helper for lowering
  a source text at `debug`.

**Key decisions.**
- The structure is built from the plain module only; phase 2 passes
  the show module separately for the three query classes.
- `RootInTest` cannot occur through `show-reach` or `gate` (neither
  loads test files); the API still distinguishes it so R2's message is
  right if a caller passes a program loaded with its tests.
- Rule (e) uses every creation in the plain module, library functions
  included.

**Acceptance.**
- R3's cases, each a program under
  `compiler/analysis/testdata/reach/` with its expected `Functions`
  beside it (phase 2 runs the agreement check of R4 over the same
  files), and a test asserting `Functions` and membership: a
  helper reached through another helper; a generic helper through two
  instantiations, and an instantiation the reach does not call absent
  from `Members`; a closure written in the root; a closure written in a
  function outside the reach and called through a function value in
  it, with that function's own extent absent and the closure's present;
  a destructor of a dropped type; a function passed by name to a
  library function; a function the root does not reach.
- Each `RootFault`, one test each, and their order on a name that
  fails two conditions; among them `Vec.push` (`RootLibrary`, not
  `RootNone`), an imported foreign function (`RootNoBody`), a generic
  that nothing instantiates (`RootNotLive`, not `RootNone`), and two
  declarations of one name in a hand-built index (`RootAmbiguous`).
  `RootInTest` is tested here, on a program
  loaded with a test file, and nowhere else (the commands load none).
- A root that is live only through an exported `extern "C"` function.
- Recursion (direct and mutual) terminates.
- The test phase 0 hands over (a root for each module's `Acc.Add`)
  passes.
- Signature matching, each a test on rule (e): a closure with
  captures matches a call of its uncaptured signature; and no match
  for a different convention on one parameter, a different number of
  parameters, a different result type, or a parameter of type `Acc`
  declared in another module than the call's `Acc` (phase 0's
  fixture).
- `go test ./compiler/analysis` passes with `-race`.

**Risks.**
- A closure's captured parameters in its signature: if the key keeps
  them, rule (e) matches nothing. The test "closure outside the reach
  called through a function value" fails in that case.
- Since phase 0, methods of two modules' same-named types have
  different names (`one.Acc.Add`, `two.Acc.Add`), so no source program
  is known to make `RootAmbiguous`. It is decided on the declaration
  index and tested there with an index built by hand from two
  declarations of one name.

## Phase 2 — Entries, labels and `show-reach` (§2.4, §2.5, R1, R2, R4; part of R9, R11)

**Goals.** The six classes for a root, the `show-reach` command at
schema version 0.6, and `GATE_ROOT_INVALID`.

**Files.**
- `compiler/resolve`: `Program` gains `UnsafeUses []UnsafeUse`
  (`File string`, `Pos ast.Pos`, `Foreign bool`), appended at the four
  places listed above whether or not `c.unsafe` is 0, once per file and
  span (a set guards against a generic body checked more than once).
  No diagnostic changes.
- `compiler/analysis/reach.go`: `func (cs *CallStructure) Entries(r
  *Reach, show *ir.Module, target string, srcs []*source.File)
  []ReachEntry` with `ReachEntry{Class, Loc, Function, Text, Label}`:
  - `allocations`, `bounds_checks`, `copies`: `Allocations(show)`,
    `Snapshot(show).Result` filtered to `bounds` and `runtime-checked`,
    `Copies(show, target)`; each entry kept when `r.Function(loc)`
    holds.
  - `unsafe_ops`: `prog.UnsafeUses` with `Foreign` false.
  - `foreign_calls`: `prog.UnsafeUses` with `Foreign` true, and, from
    the plain module, each `ir.Call` in a user function with a static
    callee that is a library function whose `effectSummaries` label is
    `assumed-unsafe`.
  - `indirect_calls`: from the plain module, each `ir.Call` in a user
    function with `Fn != nil`, and each with a static callee that is a
    library function whose summary label is `unknown`.
  - Every entry is kept only when its location belongs to the reach;
    deduplicated per class by file and span; `Text` is `clip(snippet)`
    of its span; sorted by class (table order), file, start, end.
  - `func RootLabel(entries []ReachEntry) diag.Label` (§2.5) and
    `func Counts(entries) [6]int`.
- `compiler/diag/schema.go`: `Request.Roots []string`
  (`json:"roots,omitempty"`); `ShowReachResult`, `ReachRoot`,
  `ReachCounts`, `ReachEntry` with R1's field names; class constants.
- `compiler/diag/diag.go`: `SchemaVersion = "0.6"`, `Accepted` gains
  `"0.5"`; `WriteAt` and `cmd/kern/commands.go` compare with explicit
  versions (`before05(version)`) so that a 0.5 request keeps `reason`
  and `hint` and 0.2 to 0.4 requests stay as they are.
- `compiler/diag/codes.go`: `"GATE_ROOT_INVALID": {"7.7", CatAPI, 0,
  ...}`; `spec/rules.md` regenerated; `spec/rules.lock` gains the line.
- `cmd/kern/main.go`, `commands.go`: `show-reach` in `phase2Commands`
  and `analysisCommands`; `--root=NAME` flags collected into
  `req.Roots` for the command-line form (refused with
  `CLI_INVALID_FLAGS` on any other command); a `show-reach` request at
  0.2 to 0.5 is `API_UNKNOWN_COMMAND`; R1's three error stages in
  order. `showReach` builds the plain module, and the show module only
  when `--opt=release`.
- `tests/api/gate_root_invalid.json`: a `show-reach` request for
  `examples/vector/vector.kern` with one root that names no function.
- `specs/initial/AI_Native_Systems_Language_SPEC.md`: §16 headed 0.6
  with the `show-reach` row and the request's `roots`; §7 gains rule
  **7.7 Cost gate** stating §2 and R1, R2 (its `gate` half is added in
  phases 3 and 4, with their codes, because `TestRegistryInventory`
  needs every code the text names to be registered).
- `tools/agent-api/schema.json`, `schema.md`: regenerated.
- Tests: `compiler/analysis/reach_test.go` (entries, labels),
  `cmd/kern/reach_test.go` (new), `compiler/diag/schema_test.go`,
  `cmd/kern/reasons_version_test.go` and `effects_version_test.go`
  extended to 0.6.

**Key decisions.**
- The last three classes come from the checker's record and the plain
  module, never from the show module, so they are the same at both
  levels (§2.4).
- A library proxy entry and a direct entry can share a location only
  in different classes; within a class the dedupe by span makes one.
- Version handling is by named predicates, not by comparison with the
  newest version, so the next bump does not repeat this change.

**Acceptance.**
- R1: result order and shape pinned by a golden for §1's program at
  both levels; `--root` and the JSON request give the same bytes;
  `show-reach` with no `roots` is `API_MALFORMED_REQUEST`; with a
  program error only the program's diagnostics; with two invalid roots
  two `GATE_ROOT_INVALID` and no result.
- §1's program: `p.hot_checked` is `proven` with allocations 1 and
  bounds_checks 1; `p.hot_raw` is `assumed-unsafe` with unsafe_ops 4
  (two `ptr_load`, two `ptr_offset`) and foreign_calls 1 and
  allocations 0; `p.hot_indirect` is `unknown` with indirect_calls 1.
  The numbers are asserted at `debug` and at `release`, where the
  three functions are inlined and absent from `show-effects`.
- R2: the message of every condition a command can meet (all but "in
  a test file", which phase 1 tests on the API), through `show-reach`.
- R4: a test helper `assertAgrees(t, files, roots)` runs the three show
  queries and `show-reach` at both levels and compares sets; it is
  called on every program under `compiler/analysis/testdata/reach/`
  (phase 1's R3 fixtures) and on every program of this phase's tests,
  and reused in phases 3 and 5.
- A library function that calls a closure (`Vec.sort_by` or the
  nearest the library has; else a `Box.new_with` initializer) gives an
  `indirect_calls` entry at the user-level call and label `unknown`.
- Wire: a 0.5 `show-bounds-checks` request is answered byte for byte
  as before this phase (golden taken before the change); a 0.4 and a
  0.3 one likewise; a 0.5 `show-reach` request is
  `API_UNKNOWN_COMMAND`; `kern.mod` with `"schema_version": "0.5"`
  still loads.
- Determinism: `show-reach` twice gives the same bytes.
- Every existing fixture's output is unchanged except
  `schema_version` in CLI-form responses; the tests that pin `"0.5"`
  as the newest (`cmd/kern/message_test.go`, `check_tests_test.go`,
  the two version tests, `compiler/diag/schema_test.go`) are updated,
  and each such edit is listed in the commit message.
- `go test ./tests` passes (registry coverage, inventory, rules lock).

**Risks.**
- The version predicates: the 0.5 golden is taken first, in a separate
  step of this phase, so a mistake shows as a diff.
- `UnsafeUses` must hold uses in imported user modules too: a test
  with a two-module program (the probe method of
  `tests/run` multi-module fixtures) asserts an `unsafe_ops` entry in
  the imported module.
- If `prog.UnsafeUses` and the IR disagree on a span (a call's `Pos`),
  the pairing of a foreign call's entry with its text still holds, but
  R7's rewrites are the check: phase 5 asserts the texts.

## Phase 3 — The baseline and `kern gate` comparing (§3, R5, R6; part of R9, R11)

**Goals.** Read and validate `kern.gate.json`, evaluate its roots,
report regressions.

**Files.**
- `compiler/analysis/gate.go` (new), no I/O:
  - `type Baseline`, `BaselineRoot`, `BaselineEntry` (§3's keys);
  - `ParseBaseline(b []byte) (*Baseline, string)`: the fault string is
    empty or names one fault, chosen as R6 says. It works in two
    steps. First a token walk of `encoding/json`'s decoder builds a
    tree that keeps every object's keys in the order written, repeats
    included (failure here is the first kind, "not one JSON object").
    Then one pass per fault kind, in R6's order (repeated key, missing
    key, key not of §3, wrong JSON type, `gate_version`, `opt`,
    `class`, roots' order and repeats, entries' order, `counts` or
    `label` against `entries`); each pass visits the objects in
    document order, an object before what it contains, looking for
    required keys in §3's order, and the first pass that finds a fault
    returns its first one. So a repeated key late in the file is
    reported before a missing key early in it;
  - `(*Baseline).Marshal() []byte`: §3's bytes (two spaces, key order,
    `counts` on one line, one entry a line, final newline). The layout
    is written by hand; every string value (`name`, `function`,
    `text`, `class`, `label`, `opt`) is encoded by `encoding/json`
    with HTML escaping off, so quotes, backslashes, control characters
    and non-ASCII text are escaped as JSON requires;
  - `FromEntries(name string, es []ReachEntry) BaselineRoot`;
  - `Compare(base BaselineRoot, cur []ReachEntry) []Regression`, one
    per class whose count rose, with `New []ReachEntry` from R5's
    pairing (current entries in R1 order, each consuming one unpaired
    baseline entry of equal class, function and text).
- `compiler/diag/codes.go`: `GATE_REGRESSION`, `GATE_BASELINE_INVALID`
  (`"7.7"`, `CatCLI`); rules regenerated; lock updated.
- `cmd/kern/gate.go` (new): `gateCommand(args, stdout, stderr)`,
  dispatched from `main.go` beside `build`. Flags `--baseline=`,
  `--human`, files; `--opt`, `--root`, `--update` handled here
  (`--update` reports "not implemented" only inside this phase's
  working tree; phase 4 lands before any release). Baseline path:
  `--baseline`, else `kern.gate.json` beside the manifest
  `project.FindRoot` finds, else `CLI_INVALID_FLAGS`. Order of work:
  load the program (its diagnostics end the command); read the
  baseline (`API_FILE_NOT_FOUND`, `GATE_BASELINE_INVALID`, both with
  `file` the resolved path and span 0-0); build the plain module and,
  for `release`, the show module; resolve every root
  (`GATE_ROOT_INVALID`, all together); compare; report
  `GATE_REGRESSION`s in root order then class order, or the success
  result. Messages by a function beside `budgetMessage` reusing
  `lineCol` and `clip`: R5's sentence, 10 entries then `and N more`,
  and the label sentence when the baseline's label was `proven` and
  the current one is not. `related` holds the other new entries of the
  first one's file.
- Language spec §7.7: R5 and R6 added.
- Tests: `compiler/analysis/gate_test.go` (new), `cmd/kern/gate_test.go`
  (new).

**Key decisions.**
- `ParseBaseline` validates `counts` and `label` against `entries`
  after the structural faults, as R6 orders them.
- The success result's roots are in the baseline's order.
- `gate` never loads test files and never evaluates budgets (R5): it
  calls `project.Load`, not `LoadTests`.

**Acceptance.**
- `ParseBaseline`: one test per fault kind of R6; a file with a
  missing key near its start and a repeated key near its end reports
  the repeated key; a file with two faults of one kind reports the one
  earlier in the document; an object missing two keys reports the one
  earlier in §3's order; `Marshal(ParseBaseline(x))`
  is `x` for §3's example, and for a baseline whose entries' texts
  hold a double quote, a backslash, a tab, a non-ASCII letter and the
  three dots of a cut text, and which holds two equal entries;
  `ParseBaseline(Marshal(b))` equals `b` for the same; and `Marshal`
  twice gives the same bytes.
- `Compare`: a rise in each class; an entry moved to another function
  and one added (two listed, count +1); equal entries interchangeable;
  no regression when counts are equal or lower.
- `kern gate` on §1's program with a baseline written by
  `FromEntries`: passes, exit 0, result as R5; `--human` prints one
  line a root in R5's form.
- A regression in each of the six classes: code, exit 2, `file` and
  `span` of the first new entry, `related`, and the message compared
  with a golden; 12 new entries give 10 and `and 2 more`; new entries
  in two files give `related` only for the first file's.
- `proven` to `assumed-unsafe` adds the label sentence; `unknown` to
  `unknown` does not.
- R6: a program error alone; a missing baseline; an invalid one; a
  root renamed in the source (`GATE_ROOT_INVALID`); no manifest and no
  `--baseline`; `--opt` and `--root` refused.
- `assertAgrees` on this phase's programs.

**Risks.**
- Go's JSON decoder accepts a repeated key silently; the token walk is
  what finds it, and the test for it is written first.
- A golden message ties tests to wording: the wording is R5's example,
  and the goldens live in one file so a wording change is one edit.

## Phase 4 — `kern gate --update` (R8; part of R11)

**Goals.** Create and rewrite the baseline.

**Files.**
- `cmd/kern/gate.go`: `--update`, `--root=NAME` (repeated names taken
  once), `--opt=LEVEL`. Roots and level as R8 says; the existing file
  is read only when one of them comes from it, and must then parse.
  The new bytes are `Marshal` of `FromEntries` for each root, roots
  sorted by name. Writing: a temporary file made with
  `os.CreateTemp` in the baseline's directory, written, closed, then
  `os.Rename`d over the path; on any error the temporary file is
  removed and `GATE_BASELINE_UNWRITABLE` reported with the path and
  `err.Error()`.
- `compiler/diag/codes.go`: `GATE_BASELINE_UNWRITABLE` (`"7.7"`,
  `CatCLI`); rules regenerated; lock updated.
- Language spec §7.7: R8 added.
- Tests in `cmd/kern/gate_test.go`.

**Key decisions.**
- An update whose bytes equal the existing file's still goes through
  the temporary file and rename; "byte-identical" is checked on
  content, and the test does not assert the modification time.
- On success the result is R5's with `baseline_counts` equal to
  `counts`.

**Acceptance.**
- Creation with two `--root` flags at `--opt=release`; the file equals
  a golden and `kern gate` then passes.
- `--update` again with no flag: bytes unchanged.
- `--update --root=` a different root replaces the roots and keeps the
  level; `--update --opt=debug` keeps the roots and changes the level.
- Refusals: no file and no `--root`; `--root` without `--update`; a
  program error or an invalid root writes nothing (the file's bytes
  and the directory listing are compared before and after).
- A damaged baseline: `--update` alone is `GATE_BASELINE_INVALID`;
  with `--root` and `--opt` both given it is replaced.
- Write failures, four tests, of which the first three never skip.
  `gateCommand` passes a `gateDeps` value down, as `runCheck` takes
  `checkDeps`: `createTemp`, `write`, `closeFile`, `rename` and
  `remove` functions, the `os` ones in production
  (`gateDefaults()`), so a test passes its own and no package variable
  is mutated. The rename forced to fail, with an existing baseline:
  `GATE_BASELINE_UNWRITABLE`, exit 2,
  `result` null, the existing file's bytes unchanged and the directory
  listing equal to the one before; the write forced to fail after the
  temporary file exists: the same, and the temporary file removed; a
  `--baseline` path whose parent is a regular file, so creation fails:
  the same code and nothing created; and a directory without write
  permission (`os.Chmod` to 0500), the one case that depends on the
  system.
- Determinism: two updates give the same bytes.

**Risks.**
- The permission test on CI's systems: it alone is skipped, with a
  logged reason, when `os.Geteuid() == 0` or when the chmod does not
  prevent the write (checked by a probe write before the assertion).
  The injected and the non-directory tests cover the failure path and
  the cleanup wherever the suite runs.

## Phase 5 — R7's property suite (R7; rest of R11)

**Goals.** Show, at both levels, that every listed change fails with
the class named and every listed neutral change passes, and fix what
the suite finds.

**Files.**
- `tests/gate_property_test.go` (new) and `tests/testdata/gate/`
  (new): two base programs, PA and PB, generated in the test from one
  template and two fixed parts. They are separate programs, not two
  copies in one: rule (e) joins every function value of one signature,
  so two copies in one program would share members.
  The template holds two roots and a function outside every reach.
  `hot`: its reach holds a helper and a helper of that helper, a
  closure passed to a user function and one passed to a library
  function, a type with a destructor that the root drops, a call
  through a function value whose value is created outside the reach,
  an indexed read whose check is proven, an indexed read whose check
  is not (`bounds_checks` 1 in the baseline, so the raw-pointer
  rewrite of that read can make the count fall), and a `Vec` it grows
  (`allocations` at least 1, so the foreign `malloc` rewrite can make
  it fall).
  `plain`: its reach holds a helper and no call through a function
  value, in the program's source or in a library function it calls
  (`indirect_calls` 0 and label `proven` in the baseline, asserted);
  the rows "a call of a library function that calls a closure, where
  the root made no call through a function value before" and "a
  helper's body moved behind a new call through a function value" are
  applied to it. No function value in `hot`'s reach has the signature
  of one those two rows add, and the test asserts that `hot`'s and
  `plain`'s `functions` are disjoint before it takes a baseline.
  `cold`: outside every reach; it calls no member, passes no argument
  to one and creates no function value.
  PA's fixed part references `hot` and `plain` from two places each,
  so both are kept at release and their plain helpers are inlined into
  them. PB's calls each once, so at release each root is inlined into
  its only caller. Every edit script is run on both programs.
  The baseline's counts for the two roots, in each program, are pinned
  in the test, so a change to the template that removes a row's
  precondition fails there. Each change of R7 is an edit script (a list of
  `old`, `new` text pairs applied to a base program in memory), named
  after its row.
- The test, for each base program and each level: writes the program
  to a temporary directory, runs
  `kern gate --update --root=... --opt=LEVEL`, then for each change
  writes the changed program and runs `kern gate`, asserting for a
  failing row: exit 2, exactly the `GATE_REGRESSION`s of the classes
  the row names, and the new entry's text; for a passing row: exit 0
  and, through `show-reach`, the counts the row states (unchanged, or
  lower for the removal rows). Every changed program also runs
  `assertAgrees` and must check cleanly, and the ones that keep the
  program's behaviour are run in the interpreter and compared with
  the base program's output, so that an edit script that breaks the
  program fails the
  test rather than passing for the wrong reason.
- `specs/initial/AI_Native_Systems_Language_SPEC.md` §7.7: R7's
  statement (acceptance below).

**Key decisions.**
- The rows "with the helper inlined into the root at release, and with
  the root inlined into its only caller" are the release runs of every
  row above on PA and on PB, each with a guard asserted on the changed
  program, not on the base, through `show-effects --opt=release`. On
  PA: the row's root is present, and when the script edits a plain
  helper (one whose value is never taken) that helper is absent,
  having been inlined into the root. On PB: the row's root is absent
  (inlined into its caller) and the caller is present, for every row,
  the unsafe, foreign, indirect, closure and destructor ones and the
  two applied to `plain` included. A script that defeats the inlining
  its row needs fails its guard, and then the template or the script
  is made smaller; the guard is never relaxed.
- The two rewrites of §1 (`ptr_load`, foreign `malloc`) assert both
  halves: the class that rises and the class that falls.
- A failure here that is a defect of phases 1 to 4 is fixed in this
  phase's commit with a unit test in the phase's package; one that
  shows the spec to be wrong stops the phase and goes to the owner.

**Acceptance.**
- Every row of R7's two lists has a named subtest at `debug` and at
  `release`, and all pass.
- Every release subtest asserts its inlining guard: on PB that the
  row's root is inlined into its caller, on PA that an edited plain
  helper is inlined into the root.
- Language spec §7.7 gains R7's statement: what a root's counts depend
  on, and what the gate cannot see. With phases 2 to 4 the rule then
  states §2 to R8, as R9 requires.
- `go test ./tests -run TestGateProperty -count=1` takes under 120 s
  on this host (each row is one `gate` run per program and level; the
  interpreter runs are of a program that prints a few lines).

**Risks.**
- The foreign `malloc` rewrite links against the C library natively
  but the interpreter cannot call it (it crashes today on an imported
  foreign call, a separate defect): that row is checked and gated, not
  run.
- `cold` must stay outside every reach: the test asserts it is absent
  from `functions` for both roots in both programs.
- Rows that take a function's value (closures, the function-value
  rows) keep that function at release whatever the inliner does; their
  guard is on the root only, as stated above.

## Phase 6 — Example, reference and report (R9, R10, §5, §6)

**Goals.** The example the repository gates itself with, the
documentation, and the measured report.

**Files.**
- `examples/gate/`: `gate.kern` (at most 200 lines, with the demo
  convention of the other examples: no arguments runs a demonstration
  and prints `gate.out`), `kern.mod`, `kern.gate.json` at `release`
  with two roots (one `proven`, one `assumed-unsafe` through a foreign
  call), `README.md` walking through the two rewrites with the output
  of `kern gate --human` for each.
- `tests/gate_examples_test.go` (new): `TestGateExamples` runs
  `kern gate` in every directory under `examples/` that holds a
  `kern.gate.json` and fails when one fails; then applies the README's
  two rewrites (edit scripts kept beside the test, their `new` texts
  compared with the README's code blocks so the two cannot drift) to a
  temporary copy and requires the diagnostics the README shows.
- `docs/cost-gate.md` (new): the command, the file, the six classes,
  the labels, R7's limits in its words, and the difference from a
  budget. `README.md`: the command table and the examples row.
  `CHANGELOG.md`: Unreleased entries. No other document is edited.
- `docs/reports/cost-gate.md` (new): §6's measurements.
- `specs/cost-gate/SPEC.md`: its status line only (implemented, with
  the report's name). A phase that finds a requirement wrong or
  impossible stops and goes to the owner; the specification's
  requirements are not edited as part of this plan.

**Key decisions.**
- The example's foreign call is to a C library function every CI
  system has (`getpid` or `strlen`), so no C file is linked and the
  program builds with the harness as it is.
- `gate.kern` is run by the fixture harness like the other examples
  only if it needs nothing the interpreter lacks; because the
  interpreter cannot make a foreign call, the foreign root is reached
  from `main` on a path the demonstration does not take, or the
  example is native-only in the harness (whichever the harness
  supports without change; decided in the phase, stated in the
  report).
- §6's `kawk` root is the function `show-effects` lists for the
  interpreter's main loop; the report names it.

**Acceptance.**
- `TestGateExamples` passes on macOS and, through
  `scripts/linux-check.sh --run "./tests -run 'TestGateExamples|TestGateProperty' -timeout 30m" TestGateExamples TestGateProperty`,
  in the Linux container, with the one committed `kern.gate.json`.
- `go test ./tests -run TestCitations` passes; the hosted-only
  inventory is regenerated
  (`go test ./compiler/analysis -run TestHostedOnlyInventory -update-hosted-inventory`)
  and committed if the example changes it.
- The report holds: `show-reach` counts and labels for §1's three
  functions at both levels; R7's table as run; the wall time of
  `kern gate` and of `kern check` on `examples/kawk` (the median of
  five runs each, stated as one measurement on a host that may be
  busy, not a benchmark); and the size of the `kawk` root's reach with
  and without rule (e).
- §5 of the spec: `kern check`, `build`, `run`, `test` and the old show
  queries give the outputs they gave before phase 1 on every fixture
  (the suite passing is the evidence), and CI's three systems pass
  after the push the owner asks for.

**Risks.**
- One baseline for three systems (spec §3): if a count differs between
  macOS and Linux the example's test fails on one of them. The Linux
  container run in this phase finds it before CI does; the remedy
  would be a spec change (a target in the file), which goes to the
  owner.

## Review and commit (each phase)

1. The phase's gates.
2. `prism review staged` with its default settings; findings read and
   answered (fixed, or refuted with a test or a measurement) before the
   commit; the commit is never chained after the review.
3. `realitycheck check . --spec specs/cost-gate/SPEC.md --plan
   specs/cost-gate/PLAN.md --max-tokens 65536`.
4. No clarion step: the repository has no `docs/clarion-meta.json`.
5. `verifier analyze -mode offline`.
6. Commit on `main` with a conventional message; no push unless the
   owner asks.
