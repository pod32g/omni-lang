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
* An enum of an imported module `m` is `m.Color`, its members `m.Color.Red`.

## 1b. Modules and names

* `import std` gives the names that start with `std.`, such as
  `std.io.println` and the type `std.time.Duration`. It gives no short names:
  `io.println` needs `import std.io`, `sh.println` needs
  `import std.io as sh`.
* An import gives a name to a module in the importing file only. What a module
  imports is not visible to the files that import it.
* `import a.b` and `import a.b as c` look for `a/b.omni` next to the program
  first, then in the current directory.
* One name stands for one module in the whole program: if two files use `m` for
  different modules, the second import is a compile error. A module known by two
  names has two sets of types: with `import std.time as t`, `t.Duration` and
  `std.time.Duration` do not mix. Both rules are limits of how modules are
  merged today, not design goals (docs/BACKLOG.md).
* A name in a module means the module's own declaration, never one of the
  program that imports it. Imported modules are type-checked like the program.
* Imported modules cannot declare variables (`let`/`var` outside functions).
* A program may use any name that is not an OmniLang keyword, also those that
  mean something to C (`register`, `malloc`) or to `std` (a module `math`).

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
  with no expected type is `int`. Hex and binary literals denote bit
  patterns, so `(int)0xFFFFFFFF == -1`.
* **No implicit narrowing.** A `float`/`double` value is never implicitly
  converted to an integer; write `(int)x`. Until December 2026 the checker
  accepted `let n:int = std.math.pow(2, 3)` and the backends disagreed (the VM
  stored a float in an `int` variable).
* `int` → `float`/`double` widening happens wherever a value is stored:
  declarations (also in a `for` clause), assignments, arguments, returned
  values, fields, array elements and map values. The checker inserts the cast,
  so every backend sees the conversion.
* Nothing else is implicit. `int` → `long`, `byte` → `int` and `float` →
  `double` need a cast, and so does a float literal where a `double` is
  expected (`let d:double = (double)1.5`). The operands of an operator must have
  the same type: with `i:int` and `f:float`, `i + f` and `i < f` are errors;
  write `(float)i + f`.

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

Values of other types (structs, arrays, maps, functions, pointers) have no
conversion to string; using one where a string is needed is a compile error.

String literals support the escapes `\n \t \r \\ \" \' \0 \xHH \uHHHH`.
`\xHH` takes exactly two digits. A string cannot contain the character NUL
(strings are NUL-terminated for C): `\0`, `\x00` and `\u0000` are compile
errors in a string literal, and `(char)0` converts to the empty string. A
`char` and an `array<byte>` can hold a zero.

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
  declaration order). Structs of std modules are values too, except those of
  `std.network` and `std.web`, which are handles of the C runtime and shared.
* A struct literal gives every field a value, once. A missing field is a
  compile error, not a zero.
* A struct cannot contain itself by value, directly or through other structs;
  it can hold arrays, maps and pointers of its own type.
* A generic struct `Box<T>` has one layout per instance: `Box<int>` and
  `Box<string>` are different types. The type arguments replace the parameters
  all at once.
* `for x in xs` iterates over the elements of an array, and over nothing else.
* An empty literal `[]` or `{}` takes its type from the context
  (`let a:array<int> = []`). Without one it is a compile error.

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

## 5c. Maps

* `map<K, V>` holds values of any type `V`. `K` is `string`, `int`, `long`,
  `byte`, `char`, `bool` or an enum: the types whose equality works for a
  lookup (a NaN key could never be found again). Any other key type is a
  compile error, also when type arguments complete the map type.
* A map is a reference: after `var b = a`, both name the same map.
* `m[k] = v` adds or replaces an entry. In a literal, the last value of a
  repeated key wins. `len(m)` is the number of entries.
* Reading a key that is not there gives the **zero value** of `V` and does not
  add the key: 0, `false`, `""`, an empty array or map, a struct of zero
  values. A function type, and a struct that contains one, have no zero value,
  so there the read is a runtime panic. Use `std.collections.has` to tell a
  missing key from a zero.
* `m[k].f = v` on a map of structs stores into the entry; if the key is not
  there, the entry starts as the zero value. `m[k][j] = v` stores into the array
  or map that `m[k]` gives; if the key is not there, that is a new empty one that
  nothing keeps.
* There is no iteration over a map; iterate over `std.collections.keys(m)`. The
  order of its result is not specified.

The alternative to the zero value is a panic for every missing key. It finds
more mistakes, but makes the usual counting loop `m[w] = m[w] + 1` longer.

## 5d. Functions as values

* A function and a lambda are values of a type `(A, B) -> R`. They can be
  stored in variables, fields, arrays and maps, passed and returned.
* The parameters of a lambda take their types from the context: the type of the
  variable, parameter or field that it is stored in, or the call of the variable
  that it is bound to. Those that the context does not determine are `int`.
* A lambda bound by `let` may read variables around it. It sees the values that
  they have **when it is called**.
* A lambda that captures variables is not a value yet: it can be called through
  its name, but not stored, passed or returned, and it cannot assign to what it
  captures. Both are compile errors, because the captured values would be lost.
  Lambdas that capture nothing have no limits.

## 5e. Equality and order

* `==` and `!=` are defined between two numbers of the same type (an `int`
  literal takes the type of the other side), two `char`, `bool` or `string`
  values (strings compare by content), two values of the same enum, and two
  pointers of the same type. On structs, arrays, maps and functions they are a
  compile error; compare the parts that matter. The functions of std that
  compare elements, such as `std.array.contains`, have the same limit.
* `<`, `<=`, `>` and `>=` are defined on numbers, chars and strings (byte by
  byte).

## 5f. What only the VM can run

`omnic` reports these with their position; `omnir` runs them:

* calls of generic functions written in OmniLang: those of the program, and
  those of std that [STDLIB.md](../STDLIB.md) lists as `omnilang` for the VM and
  `unimplemented` for C (`std.array` and `std.assert` work on both),
* values of type `any` and of union types (`int | string`), except an immutable
  variable, which is simply its initial value.

`T?` is accepted on both backends and is represented as `T`. It cannot hold
`null` yet: that is a compile error everywhere.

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
  * `panic: the map has no such key, and its value type has no zero value`
    (section 5c).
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

`go test ./tests/differential` (in `omni/`) runs `testdata/*.omni` and the
programs of several modules in `testdata/*/` (with `.stdout`/`.stderr` goldens
taken from this document) and a curated list of existing programs on the VM (MIR
-O0 and -O2) and on the C backend (-O0 and -O2). It also runs

* every type of value in every position that can hold one (`TestTypeMatrix`): each
  combination must print the right result on all backends or be rejected with a
  diagnostic at a source position,
* seeded random programs whose expected output is computed from this document.

Environment variables:

* `OMNI_DIFF_N` (number of random programs, default 50)
* `OMNI_DIFF_SEED` (first seed)
* `OMNI_DIFF_FAILDIR` (where failing programs are written)
* `OMNI_DIFF_SANITIZE=1` (compile C with `-fsanitize=address,undefined`)

`OMNI_CFLAGS` appends flags to every C compiler invocation made by `omnic`.
