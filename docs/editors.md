# Editor support

`kern lsp` is a language server: it speaks the Language Server Protocol
3.17 on standard input and output, so any editor with an LSP client can
use it. It takes no arguments and writes its log lines to standard
error. The contract is `specs/language-server/SPEC.md`.

## Choose a server

The Go CLI provides all the features below. For a Go-free editor setup,
use the absolute path to `bin/kern` in the [native kit](../selfhost/PACKAGE.md)
or `dist/bootstrap/kern-self` in a checkout. Pass `lsp` as its only argument.

The native server checks unsaved files and imports, offers compiler quick
fixes, formats documents and shows nested symbols. It accepts full and
ranged edits and negotiates UTF-8 or UTF-16 positions. It revisits open
programs synchronously and keeps the last successful checks of up to four
recent entries. Ordinary body edits can reuse unchanged function checks.

Go to definition and find references follow declarations across the
loaded program, including imports, fields and methods. They skip embedded
library targets. Hover over a local to see its type and, after a clean
check, where it is borrowed, consumed or dropped. While a function has an
unresolved name, hover can still show types in other functions. Member
navigation and ownership details require a clean check.

Signature help shows the parameter names and types as you type a call.
It tracks the innermost call, highlights the active argument and omits
the method receiver. For example, after `xs.push(` on a `Vec[u64]` it
shows `push(v: own u64)`. An unfinished call can be checked with temporary
closing delimiters. This leaves your buffer and diagnostics unchanged.

Type `.` after a value to complete fields and methods, after a type to
see static functions and variants, or after a module to see its exports.
For a generic parameter, the server suggests methods from its constraints.
Elsewhere it suggests names in scope and keywords, filtered by the prefix
you typed. Multiple unfinished lines such as `point.` and `lib.` can stay
in the same buffer.

Use the Go server for its per-module cache.

### Rename across programs

Both servers support **Rename Symbol**. Try renaming a function at a
call site and preview the declaration and references together. The server
checks the proposal in memory and returns edits to your editor. It refuses
a rename that adds errors or changes which declaration a name refers to.
For example, a local cannot take the name of a global used in its scope
if that would redirect an existing reference. Prelude and standard library
declarations cannot be renamed.

Without a workspace root, rename covers the open file's program. With a
root, the server also looks for manifest entries and non-test files with
a top-level `main`. It uses open buffers when available. Programs that
load the declaring file must all accept the change before you get edits.

The server uses the first local workspace folder or the editor's root URI.
It skips `.git`, `.claude`, `testdata` and the root's `std/`. Only the
first 200 candidate paths in sorted order are checked. Watch the editor
log for warnings about this limit or unreadable directories. Programs
that fail to load are skipped. Check affected projects outside that
search before applying an exported rename.

## What the Go server provides

- **Diagnostics as you type.** Each open `.kern` file is checked as
  `kern check` would check it, with your unsaved edits: the file, the
  other files of its module in its directory, and every module they
  import, found from the project's `kern.mod` as on the command line,
  with the module's test files (`*_test.kern`), whose errors appear
  even when only another file of the module is open. A
  diagnostic in an imported module is shown on that module's file. The
  message is the compiler's sentence followed by its rule number, and
  the diagnostic's code is its §16 code (`OWN_USE_AFTER_MOVE`, ...).
  Budgets are the exception: a malformed budget block is reported, but
  a function over its budget is not, since that takes lowering the
  program; run `kern check` for budgets (`docs/bounds-checks.md`).
- **Formatting.** The canonical form of `kern format`; the editor's
  indentation settings are ignored, as the format has none.
- **Quick fixes.** Where the compiler attaches a machine-applicable fix
  to a diagnostic, the editor offers it as a code action titled "Apply
  the compiler's fix for CODE".
- **Hover.** On a local, parameter or binding: its type and convention,
  and, when the program checks cleanly, what `explain-ownership`
  reports: its state, the accesses opened on it by line, where it is
  dropped, and the function's contract. On a function: its type. On
  other names: what kind of name it is.
- **Go to definition and find references.** For locals, parameters,
  bindings, functions, methods, types, interfaces, constants, globals
  and struct fields, across every file of the program, imported modules
  included. Prelude and `std/` declarations have no location to go to.
  Names in type annotations (`v: view[lib.Point]`, `-> Point`, generic
  arguments, constraints, impls) and a struct literal's field names
  (`Point { X: 1u64 }`) count as references. Interface methods are
  declarations, so a call through a constraint goes to the interface.
- **[Rename](#rename-across-programs).** Preview changes across the workspace.
- **Checks only what changed.** Each open file's program is checked
  through the same per-module cache as `kern check --cache`. An edit
  re-checks the edited module, and the modules importing it only when
  its interface changed; other programs are not re-checked.

- **Completion.** After `x.`, the fields and methods of `x`'s type
  (another module's private fields left out); for a type parameter, the
  methods of its interface constraints (where-clause bounds included),
  and for a primitive, the methods implemented on it. After a type's name, its
  static functions and variants, and after an imported module's name,
  its exported declarations. Elsewhere, the locals in scope at the
  cursor (a loop variable, `with` name or arm binding only inside its
  body), the module's and the prelude's declarations, the imported
  modules and the keywords. Typing `.` triggers it.
- **Outline.** The file's declarations as document symbols: functions,
  structs with their fields, unions with their variants, interfaces and
  `impl` blocks with their methods, constants and `thread_local`s, each
  with its type.
- **Signature help.** Inside a call's argument list, the function's
  signature with the current argument marked (a method's `self` left
  out), also while the call is still unclosed. Typing `(` or `,`
  triggers it.

It does not provide semantic highlighting or a syntax grammar. Edits to `kern.mod` and new
files that are not yet saved in an imported module are seen when saved.

## Neovim (0.11 or later)

```lua
vim.filetype.add({ extension = { kern = "kern" } })
vim.lsp.config("kern", {
  cmd = { "kern", "lsp" },
  filetypes = { "kern" },
  root_markers = { "kern.mod", ".git" },
})
vim.lsp.enable("kern")
```

Format with `:lua vim.lsp.buf.format()`, see quick fixes with
`:lua vim.lsp.buf.code_action()`, hover with `K`.

## Helix

In `~/.config/helix/languages.toml`:

```toml
[language-server.kern]
command = "kern"
args = ["lsp"]

[[language]]
name = "kern"
scope = "source.kern"
file-types = ["kern"]
roots = ["kern.mod"]
comment-token = "//"
indent = { tab-width = 4, unit = "    " }
language-servers = ["kern"]
```

## Emacs (eglot)

```elisp
(define-derived-mode kern-mode prog-mode "Kern"
  (setq-local comment-start "// "))
(add-to-list 'auto-mode-alist '("\\.kern\\'" . kern-mode))
(with-eval-after-load 'eglot
  (add-to-list 'eglot-server-programs '(kern-mode "kern" "lsp")))
```

Then `M-x eglot` in a `.kern` buffer.

## Notes

- Positions are exchanged in UTF-8 when the editor offers it and in
  UTF-16 otherwise.
- Every edit re-checks every open `.kern` file once the editor pauses
  between messages; with many large files open this repeats work.
- The server holds at most 64 unhandled messages; an editor sends a few
  kilobytes per message, so this is no practical limit.
