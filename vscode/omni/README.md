# OmniLang VS Code Extension

<div align="center">
  <img src="icon.png" alt="OmniLang Logo" width="128"/>
  
  **VS Code support for the Omni programming language**
</div>

## Features

- **Syntax highlighting**, bracket matching and snippets for `.omni` files.
- **Language server.** The extension starts the Go language server
  [`omnils`](../../docs/tooling.md) when it can find it. `omnils` runs the
  compiler's own frontend, so it reports exactly the errors `omnic` reports,
  and provides:
  - diagnostics (parser, imports, type checker, MIR builder) on open, change
    and save
  - document symbols, go to definition (top-level declarations, parameters
    and locals), hover
  - document formatting with `omnifmt` (Shift+Alt+F / Shift+Option+F)
- **Fallback server.** If `omnils` is not found, the bundled TypeScript
  server (`src/server`) is used. It offers completion (including `std.*`),
  signature help, references, workspace symbols and a simple
  indentation-based formatter, but its parser is separate from the compiler
  and can disagree with it. Its diagnostics come from running `omnic` found
  on `PATH`.

## Requirements

- VS Code 1.85.0 or newer
- `omnils` for the full experience: build it with `cd omni && make build`
  (or `go build -o bin/omnils ./cmd/omnils`) and put `omni/bin` on `PATH`,
  or set `omni.languageServer.path`. `omnils` finds the standard library
  through `$OMNI_STD_PATH` or relative to its executable, so keep it in
  `omni/bin` or set `OMNI_STD_PATH=/path/to/omni`.

## Installation

### From VSIX
1. Download the latest `.vsix` file from the [releases](https://github.com/omni-lang/omni/releases)
2. Open VS Code
3. Go to Extensions view (Cmd/Ctrl+Shift+X)
4. Click the "..." menu → "Install from VSIX..."
5. Select the downloaded `.vsix` file

### From Source
```bash
# Clone the repository
git clone https://github.com/omni-lang/omni.git
cd omni/vscode/omni

# Install dependencies
npm install

# Compile the extension
npm run compile

# Package the extension
npx vsce package

# Install the generated .vsix file in VS Code
```

## Configuration

| Setting | Default | Meaning |
|---|---|---|
| `omni.languageServer.path` | `"omnils"` | command name looked up on `PATH`, or a path (relative paths are resolved against the first workspace folder). Set to `""` to always use the bundled TypeScript server. |
| `omniLang.omnicPath` | `"omnic"` | declared, but currently not read: the bundled server always runs `omnic` from `PATH`. |

The server is chosen when the extension activates; reload the window after
changing `omni.languageServer.path`.

## Usage

### Opening OmniLang Files
Open any `.omni` file; the extension activates and starts the language
server.

### Standard Library Autocomplete
Completion is only provided by the bundled TypeScript server (not yet by
`omnils`), which parses the standard library:

```omni
import std

func main():int {
    // Type "std.io." to see all I/O functions
    std.io.println("Hello, World!")
    
    // Type "std.math." to see all math functions
    let result = std.math.max(10, 20)
    
    return 0
}
```

### Compiling Files
The command **"OmniLang: Compile Current File"** currently only shows a
message; it does not run the compiler. Use the terminal:
```bash
omnic yourfile.omni -o yourprogram   # native executable
omnir yourfile.omni                  # run on the VM
```

## Troubleshooting

1. Open the Output panel (View → Output) and select "OmniLang Language
   Server".
2. If you expect `omnils` but see the bundled server's messages, check that
   `omnils` is on the `PATH` VS Code was started with, or set an absolute
   `omni.languageServer.path`.
3. If `import std...` is reported as unresolved by `omnils`, keep `omnils`
   in `omni/bin` or set `OMNI_STD_PATH`.

See [`docs/tooling.md`](../../docs/tooling.md) for what `omnils` supports.

## Development

### Building from Source

```bash
# Install dependencies
npm install

# Compile TypeScript
npm run compile

# Watch mode for development
npm run watch

# Package extension
npx vsce package
```

### Project Structure

```
vscode/omni/
├── src/
│   ├── extension.ts      # Main extension entry point
│   ├── client.ts         # LSP client; picks omnils or the bundled server
│   └── server/           # bundled TypeScript LSP server (fallback)
│       ├── index.ts      # Server entry point
│       ├── completion.ts # Autocomplete handler
│       ├── hover.ts      # Hover information
│       ├── stdlib.ts     # Standard library parser
│       └── ...
├── dist/                 # Compiled JavaScript (generated)
├── syntaxes/             # TextMate grammar
├── snippets/             # Code snippets
└── package.json          # Extension manifest
```

## Contributing

Contributions are welcome! Please see the main [OmniLang repository](https://github.com/omni-lang/omni) for contribution guidelines.

## License

This extension is licensed under the MIT License - see the [LICENSE](LICENSE) file for details.

## Links

- **Repository**: [https://github.com/omni-lang/omni](https://github.com/omni-lang/omni)
- **Documentation**: [https://omni-lang.github.io/omni/](https://omni-lang.github.io/omni/)
- **Issues**: [GitHub Issues](https://github.com/omni-lang/omni/issues)

## Acknowledgments

Built with:
- [VS Code Language Server Protocol](https://microsoft.github.io/language-server-protocol/)
- [TypeScript](https://www.typescriptlang.org/)
- [vscode-languageclient](https://github.com/Microsoft/vscode-languageserver-node)

---

**OmniLang** - *One language to rule them all*

