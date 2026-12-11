# OmniLang Runtime Semantics

This is the normative reference for the observable behavior of OmniLang
programs. Every backend (the C backend `omnic -backend c` and the MIR
interpreter `omnir`) must implement it identically; where a backend
disagrees, the backend is wrong. `omni/tests/differential` checks the
backends against each other and against values computed from this document.

## 1. Primitive types

| Type     | Representation                                   |
|----------|--------------------------------------------------|
| `int`    | 32-bit two's complement                          |
| `long`   | 64-bit two's complement                          |
| `byte`   | 8-bit unsigned (0..255)                          |
| `char`   | a Unicode code point, stored as a 32-bit integer |
| `float`  | IEEE-754 binary64 (same as `double` today)       |
| `double` | IEEE-754 binary64                                |
| `bool`   | `true` / `false`                                 |

Integer literals have type `int` unless the context expects `long`, `byte`,
`float` or `double` (a typed declaration, assignment, argument, field,
return value or the other operand of a binary operator), in which case they
take that type: `var x:long = 0`, `x + 1`. An explicit cast such as
`(long)5000000000` also types the literal. A literal that does not fit the
type it takes is a compile error, never wrapped. An `int` value used where
`float`/`double` is expected is converted (the checker inserts the cast).

## 1a. Enums

`enum Color { Red Green Blue }` declares a nominal type whose values are its
members, referenced as `Color.Red`. A value is represented as the member's
ordinal, an `int` (32-bit) counted from 0 in declaration order; the MIR and
both backends see plain `int`.

* Values of an enum type are distinct from `int` and from other enums:
  `let c:Color = 1` and `Color.Red == 0` are compile errors.
* Only `==` and `!=` (between values of the same enum) are defined.
* `(int)e` gives the ordinal. There is no conversion from `int` to an enum.
* Printing an enum value (`std.io.print`/`println`, `"..." + e`, `"${e}"`)
  produces the member's **name** (`Blue`), not the ordinal. The checker
  rewrites these uses into a call of a generated function
  `__enum_name_<Enum>(v:<Enum>):string`.
* A local variable with the same name as an enum shadows it.

## 2. Integer arithmetic (`int`, `long`, `byte`)

* `+`, `-`, `*` and unary `-` wrap on overflow (modulo 2^width).
  `2147483647 + 1 == -2147483648`.
* `/` and `%` truncate toward zero: `7 / -2 == -3`, `7 % -2 == 1`,
  `-7 % 2 == -1`. In other words, `a == (a / b) * b + a % b`.
* `MIN / -1 == MIN` and `MIN % -1 == 0` for `int` and `long`. These don't trap.
* Division or modulo by zero is a runtime panic (section 6).
* Bitwise `&`, `|`, `^`, `~` work on the two's-complement bits.
* Shifts `<<` and `>>` mask the shift count to `width - 1` (`& 31` for `int`,
  `& 63` for `long`, `& 7` for `byte`). For signed types `>>` is arithmetic
  (sign-extending). For `byte` it is logical.
* Comparisons are exact.

The C backend computes these through the helpers in `runtime/omni_rt.h`
(`omni_add_i32`, `omni_div_i64`, ...). The helpers work in unsigned types
and are free of C undefined behavior. The VM wraps each result to the type's
width explicitly (`vm.WrapInt`).

## 3. Conversions

* Integer to integer (`(int)aLong`, `(byte)300`): two's-complement truncation
  or sign-/zero-extension. `(byte)300 == 44`.
* Float to integer: truncate toward zero. NaN becomes 0. Values outside the
  target range saturate to its minimum or maximum.
* Integer to float: nearest binary64 value.

Implicit conversions:

* **Integer literals** take the type the context expects (`var x:long = 0`,
  `let b:byte = 200`, `f(0)` for a `long` parameter, `x + 1` with `x:long`).
  They must fit that type (`integer literal 256 overflows byte`). A literal
  with no expected type is `int`. Hex, binary and octal literals denote bit
  patterns, so `(int)0xFFFFFFFF == -1`.
* **No implicit narrowing.** A `float`/`double` value is never implicitly
  converted to an integer; write `(int)x`. Until December 2026 the checker
  accepted `let n:int = std.math.pow(2, 3)` and the backends disagreed (the VM
  stored a float in an `int` variable).
* `int` → `float` widening of non-literal values is accepted by the checker.
  Making it an explicit conversion in MIR is in progress, because the C backend
  currently loses the conversion in some positions.

## 4. Floating point (`float`, `double`)

* IEEE-754 binary64 arithmetic, round-to-nearest-even.
* `x / 0.0` gives ±Inf or NaN. It does not panic.
* `%` on floats is C `fmod` (Go `math.Mod`): the truncated remainder,
  with the sign of the dividend.

## 5. Conversion to string

This applies to `std.io.print`/`println`, string concatenation (`"x=" + v`)
and string interpolation.

* `int`, `long`, `byte`: decimal.
* `char`: the character itself, i.e. the UTF-8 encoding of its code point
  (`"c=" + 'A'` is `"c=A"`, `println('é')` prints `é`). Invalid code points
  print as U+FFFD. This is a spec decision. Earlier builds printed the
  decimal code point, and the e2e expectation changed with the decision.
  `std.string.char_at(s, i)` returns the byte at index `i` as a code point
  (0..255), or `'\0'` when `i` is out of range. Chars compare by code point.
  Converting between char and integers uses casts: `(int)c` is the code
  point, `(char)n` the char with code point `n` (also with `long`/`byte`).
* `bool`: `true` / `false`.
* `float`/`double`: the shortest of `%.15g`, `%.16g`, `%.17g` (C `printf`
  semantics) that parses back to the same value. So `0.1` prints as `0.1`,
  `0.1 + 0.2` as `0.30000000000000004`, `1e21` as `1e+21`, `100000.0` as
  `100000`, `-0.0` as `-0`. The special values print as `NaN`, `Inf` and
  `-Inf`. The C runtime implements this in `omni_float_to_string`, and the VM
  uses the same algorithm in `vm.FormatFloat` (Go's `strconv.FormatFloat(f,
  'g', p, 64)` uses the same exponent rule as C `%g`).

String literals support the escapes `\n \t \r \\ \" \' \0 \xHH \uHHHH`,
and both backends decode them. Known C-backend limitations: `\0` ends the
string early, and C's greedy `\x` parsing misreads `"\x41B"`.

## 5a. Arrays and structs (ADR-004)

* `array<T>` is a value holding `{data, len, cap}`; `len(a)` is always
  correct, including for parameters, struct fields and returned arrays.
  Copying an array (assignment, argument, return, struct field) copies the
  header and **shares the elements**, like Go slices: `b = a; b[0] = 9`
  changes `a[0]`, and a callee can update its argument's elements.
* Indexing is bounds-checked. `a[i]` with `i < 0` or `i >= len(a)` is a
  runtime panic: `panic: index out of range [i] with length n`.
* Structs declared by the program are values: assignment, parameter passing
  and returns copy them (fields are copied the same way, so an array field
  still shares its elements). `var q = p; q.x = 5` leaves `p` unchanged, and
  a callee's changes to a struct parameter are not visible to the caller.
  The hosted C backend lays them out as C structs (`omni_s_<Name>`, fields in
  declaration order). Structs declared by std modules (several are runtime
  handles, e.g. `Server`, `Context`) keep reference semantics for now.

## 5b. Typed pointers

`*T` is the address of a `T` in memory. Pointers exist for systems
programming (freestanding kernels, C interop); ordinary programs use values,
arrays and structs. Pointee types: `int`, `long`, `byte`, `bool`, `char`
(hosted only), `float`/`double` (hosted only), structs declared by the
program (C layout, as in §5a) and pointers (`**T`).

* **Sources of pointers.** `(*T)n` converts an `int` or `long` address;
  `(*T)0` is the null pointer. `&g` is the address of a mutable global
  `var g` (static storage). `&p[i]`, `&p.f`, `&(*p)` and fields of those
  (`&p.a.b`) are addresses inside memory reached through a pointer. `new T`
  allocates `sizeof(T)` uninitialised bytes from the C heap (hosted only;
  `delete p` frees them). Pointers passed in from C (`extern`, or C calling
  an OmniLang function) are ordinary pointers.
* **No address of locals.** Locals and parameters live in registers and
  have no address: `&x` for a local or parameter is a compile-time error
  (`cannot take the address of local variable "x"`), as is `&k` for a `let`
  global and `&` of any other expression.
* **Access.** `*p` loads a `T`; `*p = v` stores one. `p[i]` is `*(p + i)`
  (load and store). For a pointer to a struct, `p.f` reads and `p.f = v`
  writes the field in memory (automatic dereference, as in Go), also through
  chains: `p.next.value = 1`, `p.inner.x = 2`, `p[i].f = 3`. `*p` of a struct
  type copies the whole struct (`let s:Node = *p`, `*p = s`). `p.f++`,
  `p[i]++` and `(*p)++` load, add one and store.
* **Arithmetic.** `p + n` and `p - n` with `n:int` or `n:long` move by
  `n * sizeof(T)` bytes; `p++`/`p--` on a pointer variable move by one
  element. The pointer must be on the left (`n + p` is an error). There is
  no pointer difference: write `((long)p - (long)q) / sizeof(T)`.
* **Comparisons.** Only `==` and `!=`, between pointers of the same type.
  Convert with `(long)p` to order addresses.
* **Conversions.** `(long)p` gives the address; `(int)p` is an error (it
  would truncate). Any pointer converts to any other pointer type with a
  cast; no conversion is implicit.
* **`sizeof(T)`** is a `long`: the size in bytes of `T` with C layout
  (`int` 4, `long` 8, `byte` 1, pointers 8 on the 64-bit targets, structs
  with C padding; `bool` is 1 byte on freestanding targets and 4 on the
  hosted C backend, `char` 4 bytes). `T` is a type name or `*T`; a user function named
  `sizeof` takes precedence.
* **Memory model.** Accesses through pointers are plain C loads and stores:
  the compiler may combine, reorder or remove them as C allows (`-O2`). They
  are not volatile and not atomic. Device memory (MMIO) must use the
  `core.mem` intrinsics, which are volatile (docs/freestanding.md).
  Dereferencing null, a dangling pointer or misaligned memory, and
  out-of-bounds pointer arithmetic, are undefined behavior with no runtime
  check, exactly as in C. Reading memory through a pointer of a different
  type than it was written with is defined on freestanding targets (compiled
  with `-fno-strict-aliasing`) and on little-endian hosted targets in
  practice; prefer `*byte` for byte views.
* **Backends.** The hosted C backend and freestanding targets support
  pointers. The VM has no addressable memory: a program that uses pointer
  operations, `sizeof`, `new`, or pointer-typed globals is rejected before
  it starts with `vm: pointers are not supported by the VM backend (...)`.
* **Globals of pointer type** take a constant address initialiser:
  `var head:*Node = (*Node)0`, `var uart:*int = (*int)0x09000000`.

## 6. Program termination

* A program's stdout contains only what the program itself prints.
  Neither backend prints anything on its behalf.
* If `main` returns `int`, that value is the process exit status. The OS
  keeps only the low 8 bits, so returning 256 gives status 0 and returning
  -1 gives 255. A `main` returning anything else, or `void`, exits with 0.
* `std.os.exit(n)` exits immediately with status `n`.
* A runtime panic writes `panic: <message>` and a newline to stderr and
  exits with status 101. Stdout written before the panic is flushed. Current
  panics:
  * `panic: integer division by zero`. Raised by `/` and `%` on integer types.
  * `panic: index out of range [i] with length n`. Raised by array indexing.
  * `panic: slice bounds out of range [lo:hi] with length n`. Raised by
    `std.array.slice`.
  * `panic: std.string_to_int: invalid integer "s"` and
    `panic: std.string_to_float: invalid float "s"`. Raised when the input is
    not a complete decimal integer in `int` range or a float literal. Leading
    and trailing spaces are not allowed.
  * `panic: uncaught exception: <message>`. An exception (section 6a) that
    no `catch` handles.

## 6a. Exceptions

* **What is thrown.** `throw e` requires `e` to be a `string`; the string is
  the exception's message. There are no exception types or hierarchies.
* **Catching.** `try { ... } catch (e) { ... }` binds the message to `e`, an
  immutable `string`. `catch (e:string)` is the same; any other annotated type
  is a compile-time error. `catch { ... }` (no binding) catches and discards
  it. A try statement has at most one `catch` clause (a second one could
  never run, so it is a compile-time error). A `throw` inside the `catch`
  block is not caught by the same try statement.
* **finally.** `finally { ... }` runs exactly once whenever control leaves
  the try statement: after the `try` block completes, after the `catch` block
  completes, when an exception propagates out of the `try` block (no catch)
  or out of the `catch` block, and when `return`, `break` or `continue`
  leaves the `try` or `catch` block. For `return v` the value `v` is
  evaluated before `finally` runs (assignments in `finally` do not change
  it). An exception thrown by the `finally` block replaces the one being
  propagated. `return` inside `finally`, and `break`/`continue` that would
  leave it, are compile-time errors (they would silently drop an exception).
* **Propagation.** An exception not caught in a function propagates to its
  caller, as if the call had thrown it, running the `finally` blocks of every
  try statement it leaves, innermost first. Values of variables are those of
  the latest assignments before the throw.
* **Uncaught.** An exception that leaves `main` is a runtime panic: stdout is
  flushed, `panic: uncaught exception: <message>` goes to stderr, and the
  process exits with status 101.
* **Runtime panics are not exceptions.** Division by zero and out-of-range
  indexing (section 6) cannot be caught: `catch` does not see them and
  `finally` blocks do not run, like Go's panics versus errors. They indicate
  bugs, not recoverable conditions, and making them catchable would require
  checks in every backend at every potential panic site.
* **Freestanding targets** reject `throw` and `try` at compile time.

## 7. Evaluation order

`&&` and `||` must short-circuit: the right operand is evaluated only when
the left operand does not determine the result.

## 8. Conformance testing

`go test ./tests/differential` (in `omni/`) runs `testdata/*.omni` (with
`.stdout`/`.stderr` goldens taken from this document) and a curated list of
existing programs on the VM (MIR -O0 and -O2) and on the C backend (-O0 and
-O2). It also runs
seeded random programs whose expected output is computed from this document.
Environment variables:

* `OMNI_DIFF_N` (number of random programs, default 50)
* `OMNI_DIFF_SEED` (first seed)
* `OMNI_DIFF_FAILDIR` (where failing programs are written)
* `OMNI_DIFF_SANITIZE=1` (compile C with `-fsanitize=address,undefined`)

`OMNI_CFLAGS` appends flags to every C compiler invocation made by `omnic`.
