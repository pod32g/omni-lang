# OmniLang Language Reference

A summary of the language as the compiler accepts it today. The normative
documents are:

* [`docs/spec/grammar.md`](../spec/grammar.md): syntax (EBNF), limits and quirks.
* [`docs/spec/semantics.md`](../spec/semantics.md): runtime behavior (integer
  widths and overflow, conversions, printing, arrays, structs, pointers,
  exceptions, panics).
* [`docs/STDLIB.md`](../STDLIB.md): standard library functions and their
  status on each backend.

Where this page and those documents disagree, they win.

## Lexical structure

* Comments: `// line` and `/* block */` (block comments nest).
* Identifiers: a letter or `_`, then letters, digits, marks or `_` (Unicode,
  NFC-normalised).
* Keywords: `let var func return struct enum import as if else for in while
  break continue true false null nil new delete try catch finally throw type
  optional async await extern`.
* Integer literals: decimal (`1_000`), hex (`0x2A`), binary (`0b101010`).
  There are no octal literals.
* Float literals: `3.14`, `1.5e-3` (`.5`, `5.` and suffixes are not floats).
* Strings: `"..."` with escapes `\n \t \r \\ \" \' \0 \xHH \uHHHH` and
  interpolation `${expr}`; multi-line `"""..."""`.
* Characters: `'A'`, `'\n'`.
* Newlines are not significant (except that a line starting with `*`, `&` or
  `(` starts a new statement). There are no compound assignments (`+=`) and
  no unary `+`.

## Types

| Type | Meaning |
|---|---|
| `int` | 32-bit signed, wraps on overflow |
| `long` | 64-bit signed |
| `byte` | 8-bit unsigned |
| `char` | Unicode code point |
| `float`, `double` | IEEE-754 binary64 (both) |
| `bool` | `true` / `false` |
| `string` | immutable UTF-8 string |
| `void` | no value |
| `array<T>` / `[]T` | length-carrying array; copies share elements |
| `map<K,V>` | hash map |
| `struct` types | values (copied on assignment and calls) |
| `enum` types | named ordinals, printed by name |
| `*T` | typed pointer (C backend only; see semantics.md §5b) |
| `(A, B) -> R` | function type |
| `A \| B`, `T?` | union and optional types (see [advanced-types.md](advanced-types.md)) |

Integer literals are `int` unless the context expects another numeric type
(`let x:long = 5000000000`). There is no implicit narrowing: write
`(int)x` to convert a float. `let` bindings are immutable, `var` bindings
mutable (the elements of a `let` array can still be assigned).

## Operators

From lowest to highest precedence: `=` (right-assoc.), `||`, `&&`, `|`, `^`,
`&`, `==` `!=`, `<` `<=` `>` `>=`, `<<` `>>`, `+` `-`, `*` `/` `%`, then
unary `!` `-` `~` `*` (dereference) `&` (address-of) and casts `(T)x`, then
postfix calls, indexing, `.`, `++`/`--`. `&&` and `||` short-circuit.

`+` concatenates strings and converts a non-string **right** operand
(`"n=" + 5`); a non-string left operand is an error (`5 + "x"`), use
`"${5}x"` instead.

## Statements and declarations

* `let`/`var` bindings, at top level (globals) or in blocks.
* `if cond { } else if cond { } else { }` (no parentheses needed).
* `for x in array { }`, `for init; cond; post { }`, `for { }` (infinite),
  `while cond { }`, `break`, `continue`.
* `return [expr]`.
* `try`/`catch`/`finally`/`throw` (see
  [exception-handling.md](exception-handling.md)).
* `func name(a:int, b:int):int { }` or `func name(x:int):int => expr`.
  A function without a return type returns `void`. There is no overloading
  and there are no methods or nested functions.
* `struct P { x:int y:int }` (fields separated by whitespace), literals
  `P{x: 1, y: 2}`.
* `enum Color { Red Green Blue }`, members `Color.Red`; only `==`, `!=` and
  `(int)e` are defined.
* `type Name = T` aliases.
* `import std`, `import std.io as io`, `import math_utils` (a local file
  `math_utils.omni`, used as `math_utils.add(...)`).
* `extern func name(...)` declares a C function (C backend).
* Lambdas `|a, b| a + b` take untyped parameters and an expression body;
  they need a function-typed context, such as a parameter of type
  `(int, int) -> int`.

`main` may return `int` (the exit status) or nothing.

## Example

Runs with the same output on `omnir` and `omnic`:

```omni
import std
import std.io as io

struct Point {
    x:float
    y:float
}

enum Color { Red Green Blue }

type UserID = int

let GREETING = "hello"
var counter = 0

func area(w:int, h:int):int {
    return w * h
}

func square(x:int):int => x * x

func apply(f:(int, int) -> int, a:int, b:int):int {
    return f(a, b)
}

func bump() {
    counter = counter + 1
}

func main():int {
    // literals
    let hex = 0x2A
    let big:long = 5000000000
    let b:byte = 200
    io.println(hex + 0b10)               // 44
    io.println(1_000_000)                 // 1000000
    io.println(big)                       // 5000000000
    io.println(b)                         // 200
    io.println('A')                       // A
    io.println(1.5e-3)                    // 0.0015

    // strings
    let name = "Ada"
    io.println("name=" + name + " len=" + len(name))   // name=Ada len=3
    io.println("${name} has ${area(2, 3)} items")       // Ada has 6 items

    // arrays and maps
    let xs:array<int> = [3, 1, 2]
    xs[0] = 10
    io.println(xs[0] + xs.len())          // 13
    let ages:map<string,int> = {"ada": 36, "alan": 41}
    ages["grace"] = 85
    io.println(ages["grace"])             // 85
    io.println(std.collections.has(ages, "bob"))   // false

    // structs, enums, aliases
    let p = Point{x: 1.5, y: 2.0}
    io.println(p.x + p.y)                 // 3.5
    let c = Color.Green
    io.println(c)                         // Green
    io.println((int)c)                    // 1
    let id:UserID = 7
    io.println(id * 6)                    // 42

    // control flow
    var sum = 0
    for i:int = 0; i < 10; i++ {
        if i == 3 { continue }
        if i == 7 { break }
        sum = sum + i
    }
    io.println(sum)                       // 18
    for x in xs {
        io.print(x)
        io.print(" ")
    }
    io.println("")                        // 10 1 2
    var n = 0
    while n < 5 {
        n = n + 2
    }
    io.println(n)                         // 6

    // functions, lambdas, globals, casts
    io.println(square(area(2, 2)))        // 16
    io.println(apply(|a, b| a - b, 9, 4)) // 5
    bump()
    bump()
    io.println(GREETING + " " + counter)  // hello 2
    io.println((int)3.99)                 // 3
    io.println((float)7 / 2)              // 3.5
    return 0
}
```

## Errors

Compile-time errors carry a source excerpt and a hint, for example
`undefined identifier "prnt"` (`hint: did you mean one of: print?`) or
`type mismatch: cannot assign string to int`.

Runtime panics (division by zero, out-of-range index, invalid
`std.string_to_int` input, uncaught exception) print `panic: <message>` to
stderr and exit with status 101 on both backends; see semantics.md §6.

## Not supported

`match`, `Result`/`Ok`/`Error`, function overloading, methods, explicit
generic type arguments on calls (`id<int>(1)`), octal literals and range
expressions (`0..n`) are not part of the language today.
