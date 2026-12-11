# Editor tooling: the `omnils` language server

`omnils` is a Language Server Protocol (LSP) server for OmniLang. It runs the
compiler's own frontend (`omni/internal/compiler.Analyze`: parser, import
merging, type checker and MIR builder), so the errors an editor shows are
exactly the errors `omnic` reports. It replaces the VS Code extension's
bundled TypeScript server (`vscode/omni/src/server`), whose separate parser
can disagree with the compiler.

## Building and running

```sh
cd omni
make build                      # builds bin/omnic, bin/omnir, bin/omnils, ...
go build -o bin/omnils ./cmd/omnils   # or just the server
```

`omnils` speaks LSP over stdin/stdout (JSON-RPC 2.0 with `Content-Length`
framing); it takes no arguments (`-stdio` is accepted and ignored,
`-version` prints the version). Logs and internal errors go to stderr.

`import std...` is resolved the same way as for `omnic`: from
`$OMNI_STD_PATH`, or relative to the executable (keep `omnils` in `omni/bin`
or set `OMNI_STD_PATH=/path/to/omni`). Local imports resolve relative to the
document's directory. Files that `import core.*` are analysed as freestanding
programs.

### VS Code

The extension (`vscode/omni`) starts `omnils` when it can find it, and falls
back to the bundled TypeScript server otherwise. The setting
`omni.languageServer.path` (default `"omnils"`) is a command name looked up on
`PATH`, or an absolute path (relative paths are resolved against the first
workspace folder). Set it to `""` to force the bundled server.

### Other editors

Any LSP client works; configure the command `omnils` for `*.omni` files.
For example, Neovim (`vim.lsp.start{ name = "omnils", cmd = {"omnils"} }`) or
Helix (`language-server = { command = "omnils" }`).

## Supported

| Feature | Notes |
|---|---|
| Text synchronisation | full documents (`didOpen`, `didChange`, `didSave`, `didClose`); the in-memory text is analysed, not the file on disk |
| Diagnostics | parser, import resolution, type checker and MIR builder errors, warnings and infos, with hints; published on open, change and save; ranges are exact in UTF-16 (non-ASCII text and tabs are handled) |
| Document symbols | functions (with signatures), structs (with fields), enums (with members), globals (`let`/`var`), type aliases |
| Go to definition | top-level functions, structs, enums, type aliases and globals; parameters and local variables, respecting block scopes and shadowing; struct types in annotations and struct literals |
| Formatting | `textDocument/formatting` formats the whole document with `omnifmt` (one edit; none if it is already formatted or does not lex); the client's tab/space options are ignored |
| Hover | function signatures, struct and enum declarations, globals, parameters and locals with their declared type, or the type inferred from the initialiser when it is a literal, struct literal, cast or call of a top-level function |

The server processes requests sequentially. It never exits on bad input:
malformed JSON, invalid parameters, oversized messages (> 64 MiB) and
frontend panics produce error responses or diagnostics instead. After
`shutdown` + `exit` it exits with status 0 (1 for `exit` without `shutdown`).

## Not supported (yet)

* Completion, signature help, references, rename, range formatting, code actions,
  workspace symbols, semantic tokens (the bundled TypeScript server still
  offers some of these when `omnils` is not used).
* Definition/hover across files: identifiers from imported modules
  (`math_utils.add`, `std.io.println`) and struct fields (`p.x`) are not
  resolved.
* Types inferred by the type checker for arbitrary expressions (hover only
  uses declared types and simple syntactic inference).
* Incremental text synchronisation and debouncing: every change re-runs the
  frontend on the whole document (fast for typical files).
* Diagnostics inside imported modules are reported on the importing
  document; a module that fails to load is reported on its `import` line.

# Formatter: `omnifmt`

`omnifmt` formats OmniLang source in one canonical style, like `gofmt`.

```sh
cd omni
go build -o bin/omnifmt ./cmd/omnifmt   # also built by `make build`
bin/omnifmt file.omni           # print the formatted file
bin/omnifmt -w src/             # rewrite files in place (directories are walked)
bin/omnifmt -l .                # list files whose formatting differs
bin/omnifmt -check .            # exit 1 if any file would change (for CI)
bin/omnifmt < in.omni           # format standard input
```

Exit status: 0 when nothing is wrong, 1 when `-l`/`-check` found unformatted
files, 2 on errors. A file that does not lex (e.g. an unterminated string)
is reported and never modified. The editor integration is `omnils`'s
`textDocument/formatting` (see above).

## Style

The formatter only changes whitespace between tokens:

* **Line breaks are kept** as written; nothing is joined or split.
* **Indentation**: 4 spaces per open `{`, `(` or `[` (several opened on one
  line count as one level), and one extra level for a line that continues an
  expression ending in a binary operator, `=` or a lambda's closing `|`.
  Lines starting with a closer are dedented.
* **Spacing**: one space around unambiguous binary operators (`=`, `+`,
  `/`, `%`, `==`, `!=`, `<=`, `>=`, `&&`, `||`, `&`, `^`, `<<`, `=>`, binary
  `-`) and after `,`, `;` and keywords; none inside `()` and `[]`, around `.`,
  before `,` `;` `:` and postfix `++`/`--`, after unary `-`, `!`, `~`, or
  between a callee and `(`. Type annotation colons are tight (`x:int`,
  `func f():int`), map and struct literal colons get a space
  (`{"a": 1}`, `P{x: 1}`). Tokens whose role depends on context keep the
  author's choice of space or no space: `<`, `>`, `>>` (generics or
  comparison/shift), `*` (pointer or multiplication), `|` (lambda or bitwise
  or), `->`, `?`, `{`, `}`, and `-` after `)` (`(long) -5` is a cast).
* **Blank lines**: at most one in a row; none at the start or end of a file.
* **Trailing whitespace** is removed (also inside comments) and the file
  ends with exactly one newline.
* **Comments** are kept where they are; a trailing `//` comment is separated
  from code by one space.
* **Multi-line strings** (`"""..."""`) are copied byte for byte.

## Guarantees

`omni/internal/format` works on the lexer's token stream (with comments),
so it cannot change the program. Its tests check, on every `.omni` file in
`examples/`, `tests/` and `std/` and in the `FuzzFormat` fuzz target, that

1. formatting is idempotent: `fmt(fmt(x)) == fmt(x)`;
2. the token sequence, comments included, is unchanged (ignoring trailing
   whitespace inside comments);
3. the parsed AST is identical (`ast.Print` and a field-by-field comparison
   that ignores source positions).

If normalized spacing would make two tokens lex differently (e.g. `-` and
`-1` would become `--1`), that line keeps the author's spacing (each run of
whitespace reduced to one space).
