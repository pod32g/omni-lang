# C Backend

The C backend (`omnic -backend c`, the default) translates MIR to C, compiles
it with the system C compiler together with the OmniLang runtime
(`omni/runtime/omni_rt.c`), and links an executable. Its observable behavior
is defined by [`docs/spec/semantics.md`](../spec/semantics.md); the
differential tests (`omni/tests/differential`) check it against the VM.

## Usage

```bash
omnic program.omni -o program          # executable (default: -backend c -emit exe)
omnic -O O2 program.omni -o program    # optimization level O0 (default), O1, O2, O3 or Os
omnic -g program.omni -o program       # debug symbols (-g passed to the C compiler)
omnic -emit c program.omni -o program.c    # write the generated C only
omnic -emit asm program.omni -o program.s  # assembly of the generated C (also keeps program.c)
omnic -target x86_64-linux-musl program.omni -o program   # cross-compile (needs zig)
```

`-O` sets both the MIR optimization level and the C compiler's `-O` flag.
`OMNI_CFLAGS` appends flags to every C compiler invocation. With `-g`, a
`.map` file is also written next to the executable, but it contains no
mappings yet.

Targets, toolchains and static linking are described in
[`docs/platforms.md`](../platforms.md); freestanding (`*-unknown-none`)
targets in [`docs/freestanding.md`](../freestanding.md).

## Runtime object cache

The runtime is compiled once per (runtime source, C compiler and version,
target, flags) and cached as an object file in `os.UserCacheDir()/omni/runtime`
(`~/Library/Caches/omni/runtime` on macOS, `~/.cache/omni/runtime` on Linux).
Later builds only compile the generated C, so a hello world builds in about
0.1 s. Set `OMNI_NO_RUNTIME_CACHE=1` to compile the runtime every time.

The executables link the runtime statically; on the host they depend only on
the C library (and libm). A hello world is about 180 KB at `-O O0` and about
130 KB at `-O O2` on arm64 macOS.

## Generated code

* **Names.** User functions become `omni_fn_<name>`; `main` becomes
  `omni_main`, called from a generated C `main` that also records the
  command-line arguments. Structs become
  `omni_s_<Name>`. Runtime functions use the `omni_` prefix.
* **Types.**

  | OmniLang | C |
  |---|---|
  | `int` | `int32_t` |
  | `long` | `int64_t` |
  | `byte` | `uint8_t` |
  | `char` | `int32_t` (code point) |
  | `float`, `double` | `double` |
  | `bool` | `int32_t` |
  | `string` | `const char*` (NUL-terminated) |
  | `array<T>`, `[]T` | `omni_slice_t` (`{data, len, cap}`, passed by value) |
  | `map<K,V>` | `omni_map_t*` |
  | program struct `S` | `omni_s_S` (C struct, by value) |
  | `*T` | `T*` |

* **Structs** declared by the program are C structs with fields in
  declaration order, passed and returned by value. Structs declared by std
  modules keep reference semantics for now.
* **Arrays** are fat slices: copying an array copies the header and shares
  the elements. Indexing is bounds-checked (`panic: index out of range`).
* **Integer arithmetic** goes through helpers in `omni_rt.h`
  (`omni_add_i32`, `omni_div_i64`, ...) that wrap on overflow and panic on
  division by zero, with no C undefined behavior.
* **Exceptions** use `setjmp`/`longjmp` (`omni_try_push`, `omni_throw`).

For example,

```omni
import std.io as io

struct Point {
    x:int
    y:int
}

func scale(p:Point, k:int):Point {
    return Point{x: p.x * k, y: p.y * k}
}

func sum(xs:array<int>):int {
    var total = 0
    for x in xs {
        total = total + x
    }
    return total
}

func main():int {
    let p = scale(Point{x: 1, y: 2}, 3)
    io.println("p = " + p.x + "," + p.y)
    io.println("sum = " + sum([1, 2, 3, 4]))
    return 0
}
```

prints `p = 3,6` and `sum = 10` (on both backends). `omnic -emit c` produces,
among other things:

```c
struct omni_s_Point {
  int32_t x;
  int32_t y;
};
omni_s_Point omni_fn_scale(omni_s_Point p, int32_t k);
int32_t omni_fn_sum(omni_slice_t xs);
int32_t omni_main();
```

## Limitations

* Some std functions are only available on one backend; see
  [`docs/STDLIB.md`](../STDLIB.md). The runtime is built without libcurl, so
  the `std.network` HTTP client is not available in compiled programs.
* Until reference counting lands, the runtime deliberately does not free
  most strings, array buffers and maps ([`docs/MEMORY.md`](../MEMORY.md),
  ADR-004).
* Windows is not supported (the runtime needs POSIX headers).
* String literals: `\0` ends the string early, and `"\x41B"` is misread by
  C's greedy `\x` parsing (semantics.md §5).
