# Packaging

`omnipkg` (`omni/cmd/omnipkg`, built by `make build`) creates a
distribution archive of an OmniLang build. It only creates archives; there
is no package manager, registry or dependency management.

## Usage

Run it from the `omni/` directory after building the tools:

```bash
cd omni
make build
./bin/omnipkg -version 1.0.0                      # omni-lang-1.0.0-<os>-<arch>.tar.gz
./bin/omnipkg -version 1.0.0 -type zip            # zip instead of tar.gz
./bin/omnipkg -version 1.0.0 -o dist/omni.tar.gz -checksum -manifest dist/manifest.json
./bin/omnipkg -dry-run                            # list what would be packaged
```

| Flag | Meaning |
|---|---|
| `-version`, `-v` | version in the archive and directory name (default `dev`) |
| `-type`, `-t` | `tar.gz` (default) or `zip` |
| `-o` | output path (default `omni-lang-<version>-<platform>-<arch>.<type>`) |
| `-platform`, `-p`, `-arch`, `-a` | only change the archive name; the archive always contains the binaries in `bin/` |
| `-debug`, `-g` | also add the `debug/` directory, if present |
| `-src`, `-s` | also add `internal/`, `cmd/`, `go.mod` and `Makefile` under `src/` |
| `-checksum`, `-checksum-path` | write a SHA-256 file (default `<output>.sha256`) |
| `-manifest`, `-m` | write a JSON list of the packaged files and sizes |
| `-dry-run` | show what would be included without writing the archive |
| `-list-types`, `-T` | list archive types |

## Contents

```
omni-lang-<version>/
├── bin/omnic          # compiler
├── bin/omnir          # VM runner (if built)
├── runtime/omni_rt.c  # C runtime, compiled by omnic for each target
├── runtime/omni_rt.h
├── std/               # standard library sources
├── examples/
└── README.md          # plus LICENSE, docs/README.md, docs/quick-reference.md if present in omni/
```

The extracted tree works in place: `omnic` finds `runtime/` and `std/`
relative to its own location, so `omni-lang-1.0.0/bin/omnic hello.omni`
builds an executable (a C compiler must be installed). `omnils` and
`omnifmt` are not included.

`omnipkg` packages whatever is in `bin/`; it does not build tools for other
platforms. Programs compiled by `omnic` can target other platforms with
`-target` ([`docs/platforms.md`](../platforms.md)).
