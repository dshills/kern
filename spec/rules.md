# kern diagnostic codes

Generated from `compiler/diag/codes.go` by `go generate ./compiler/diag`; do not edit.
Rule identifiers are `section.bullet` into the specification (`T.n` = spec/types.md §n, `P.0` = PLAN.md §0).

| Code | Rule | Category | Phase | Summary |
|---|---|---|---|---|
| `ACC_AMBIGUOUS_SOURCE` | 5.3.4 | lang | 0 | returned access with more than one candidate source parameter |
| `ACC_CONFLICT` | 5.4.4 | lang | 0 | conflicting simultaneously live accesses |
| `ACC_ESCAPE_RETURN` | 5.2.2 | lang | 0 | second-class access returned outside the elision rule |
| `ACC_ESCAPE_STORE` | 5.2.2 | lang | 0 | second-class access stored in a struct, union, array or container |
| `ACC_LIVE_ACROSS_SPAWN` | 5.5.3 | lang | 0 | access live across a thread spawn |
| `ACC_MULTI_ACCESS_SAFE` | 5.3.4 | lang | 0 | tuple of accesses returned from a function without unsafe |
| `ACC_PERMISSION_ESCALATION` | 5.3.4 | lang | 0 | access stronger than its source |
| `ACC_RELEASE_ESCAPE` | 5.3.4 | lang | 0 | access carrying a pending release function returned |
| `ACC_UNBOUND_PROJECTION` | 5.3.2 | lang | 0 | projection bound with := instead of with/match/for |
| `API_FILE_NOT_FOUND` | 7.4 | api | 0 | a request file cannot be read |
| `API_INVALID_SPAN` | 7.4 | api | 1 | span does not name a request file or violates the span rules |
| `API_MALFORMED_REQUEST` | 7.4 | api | 0 | request is not valid JSON |
| `API_MISSING_SPAN` | 7.4 | api | 1 | explain-ownership requires a span |
| `API_NO_FILES` | 7.4 | api | 0 | request names no files |
| `API_TARGET_CONFLICT` | 7.4 | api | 2 | CLI --target differs from the request target |
| `API_UNKNOWN_COMMAND` | 7.4 | api | 0 | command is not one of the §7 commands |
| `API_UNSUPPORTED_SCHEMA` | 7.4 | api | 0 | schema_version is not supported |
| `ASSIGN_IMMUTABLE` | T.5 | lang | 0 | assignment through a view or to a non-place |
| `ATOMIC_INVALID_ORDERING` | 5.5.5 | lang | 0 | memory ordering not permitted for this atomic operation |
| `BUDGET_EXCEEDED` | 7.6 | lang | 0 | a function has more runtime-checked bounds checks, copies or allocation sites than its budget |
| `BUDGET_INVALID` | 7.6 | lang | 0 | a budget item names an unknown kind, repeats one, or has a suffixed or out-of-range value |
| `CALL_ARITY` | T.5 | lang | 0 | wrong number of arguments |
| `CAP_DENIED` | 6.9 | cli | 5 | module uses a capability not permitted by kern.mod |
| `CAP_MISSING` | 6.10 | lang | 5 | call requires a capability not provided in scope |
| `CLI_INVALID_FLAGS` | P.0 | cli | 0 | invalid or incompatible command-line flags |
| `CONDVAR_NOT_GUARD` | 5.5.4 | lang | 0 | Condvar.wait argument is not the edit bound by a Mutex lock |
| `CONSTRAINT_REQUIRED` | T.4 | lang | 0 | method call on a type parameter without the interface constraint |
| `CONSTRAINT_UNSATISFIED` | T.4 | lang | 0 | type argument does not satisfy a constraint |
| `EDIT_INVALID_SPAN` | 16.2 | edit | 4 | structured-edit span or offset is invalid |
| `EDIT_OVERLAP` | 16.2 | edit | 4 | structured-edit ops overlap |
| `EDIT_UNRESOLVED_SYMBOL` | 16.2 | edit | 4 | rename_symbol span is not a resolvable declaration |
| `ENV_HOSTED_ONLY` | 6.8 | lang | 3 | a freestanding program calls a function that needs the hosted runtime |
| `FFI_UNSUPPORTED_TYPE` | 7.2 | lang | 0 | type not permitted in an extern "C" signature |
| `GATE_BASELINE_INVALID` | 7.7 | cli | 0 | the cost gate's baseline file is not a baseline |
| `GATE_BASELINE_UNWRITABLE` | 7.7 | cli | 0 | the cost gate's baseline file cannot be written |
| `GATE_REGRESSION` | 7.7 | cli | 0 | a root of the cost gate has more entries of a class than its baseline |
| `GATE_ROOT_INVALID` | 7.7 | api | 0 | a name given as a root of the cost gate is not a live function of the program with a body |
| `IMPL_INCOMPLETE` | T.4 | lang | 0 | impl lacks an interface method |
| `IMPL_SIGNATURE_MISMATCH` | T.4 | lang | 0 | impl method signature differs from the interface |
| `INIT_CONDITIONAL` | 5.2.3 | lang | 0 | variable initialized on one path but not another |
| `INIT_FIELD_OF_UNINITIALIZED` | 5.1.8 | lang | 0 | field assigned on an uninitialized local |
| `INIT_OUT_NOT_SET` | 5.2.1 | lang | 0 | out parameter not initialized on a normal-return path |
| `INIT_OUT_RESULT_UNHANDLED` | 5.2.3 | lang | 0 | result of a fallible out call not consumed by ? or match |
| `INIT_UNINITIALIZED_READ` | 5.1.7 | lang | 0 | read before initialization |
| `INTERNAL` | 7.failure | internal | 0 | internal compiler error |
| `MATCH_NOT_EXHAUSTIVE` | T.5 | lang | 0 | match does not cover every variant |
| `MODULE_MISMATCH` | T.1 | lang | 0 | files of one directory declare different module names |
| `MODULE_NOT_FOUND` | T.1 | lang | 0 | an import names no module directory with .kern files under the project root |
| `NAME_DUPLICATE` | T.1 | lang | 0 | name declared twice in one scope |
| `NAME_PRIVATE` | T.1 | lang | 1 | module-private name used from another module |
| `NAME_SHADOWS_PARAM` | T.1 | lang | 0 | local shadows a parameter |
| `NAME_UNRESOLVED` | T.1 | lang | 0 | name not found |
| `OWN_CONDITIONAL_MOVE` | 5.1.5 | lang | 0 | variable moved on one path but not another |
| `OWN_DESTRUCTURE_DESTRUCTOR` | 5.3.1 | lang | 0 | owned match subject has a destructor |
| `OWN_PARTIAL_MOVE` | 5.1.6 | lang | 0 | move out of a field, element or access binding |
| `OWN_USE_AFTER_MOVE` | 5.1.4 | lang | 0 | value used after it was moved |
| `PARAM_OWN_REQUIRED` | 5.2.1 | lang | 0 | move-only parameter must be declared own |
| `PLACE_REQUIRED` | T.5 | lang | 0 | a place expression is required here |
| `PROJECT_INVALID` | P.2 | cli | 0 | kern.mod cannot be read as a manifest, or lacks the entry the command needs |
| `PROJECT_NOT_FOUND` | P.1 | cli | 0 | no file named and no kern.mod in the working directory or its ancestors |
| `SEND_NOT_SEND` | 5.5.2 | lang | 0 | value moved to another thread is not Send |
| `SHARE_NOT_SHARE` | 5.5.3 | lang | 0 | value viewed from another thread is not Share |
| `SYNTAX` | 4.0 | lang | 0 | syntax error |
| `TEST_DIRECTIVE` | P.4 | cli | 0 | an expect directive is malformed, repeated, or not on a test function |
| `TEST_REGRESSION` | P.5 | cli | 0 | a saved property case cannot be read, matched or written |
| `TEST_SIGNATURE` | P.3 | cli | 0 | a test or hook has unsupported parameters, type parameters, required capabilities, results, no body or an extern ABI |
| `TLS_INVALID_DECL` | 6.5 | lang | 2 | thread_local requires a Copy type and a literal or zero() initializer |
| `TYPE_ARITY` | T.4 | lang | 0 | wrong number of type arguments |
| `TYPE_INFER_FAILED` | T.4 | lang | 0 | type arguments could not be inferred |
| `TYPE_MISMATCH` | T.5 | lang | 0 | expression type does not match the required type |
| `TYPE_PACKED_ATOMIC` | 4.1.5 | lang | 3 | packed struct holds an Atomic, whose cell must keep its natural alignment |
| `TYPE_QUESTION_MISMATCH` | T.5 | lang | 0 | ? used with a mismatched Result error type |
| `TYPE_TOO_MANY_VARIANTS` | 4.1.5 | lang | 0 | union has more than 65,536 variants |
| `UNSAFE_MISSING_CONTRACT` | 6.4 | lang | 0 | function containing unsafe has no contract block |
| `UNSAFE_OP_OUTSIDE_UNSAFE` | 6.4 | lang | 0 | unsafe operation outside an unsafe block |
| `WASM_ABI` | 6.11 | lang | 5 | a signature or layout exceeds the selected Wasm ABI |
| `WASM_ENTRY` | 6.11 | lang | 5 | a Wasm library declares main or lacks a C export |
| `WASM_OUTPUT` | P.6 | cli | 0 | a Wasm output destination is invalid or cannot be written |
| `WASM_SYMBOL` | 6.11 | lang | 5 | a live C symbol is invalid, reserved or duplicated in a Wasm library |
| `WASM_TOOLCHAIN` | P.6 | cli | 0 | a required Wasm tool is missing, incompatible or failed |
| `WASM_UNAVAILABLE` | 6.11 | lang | 5 | an export reaches an operation unavailable on the selected Wasm target |
