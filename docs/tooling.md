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
| Hover | function signatures, struct and enum declarations, globals, parameters and locals with their declared type, or the type inferred from the initialiser when it is a literal, struct literal, cast or call of a top-level function |

The server processes requests sequentially. It never exits on bad input:
malformed JSON, invalid parameters, oversized messages (> 64 MiB) and
frontend panics produce error responses or diagnostics instead. After
`shutdown` + `exit` it exits with status 0 (1 for `exit` without `shutdown`).

## Not supported (yet)

* Completion, signature help, references, rename, formatting, code actions,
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
