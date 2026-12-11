# Exception Handling

OmniLang has `try`/`catch`/`finally` and `throw`. The normative rules are in
[`docs/spec/semantics.md` §6a](../spec/semantics.md#6a-exceptions); this page
summarizes them with examples. Everything here behaves the same on the VM
(`omnir`) and the C backend (`omnic`). Freestanding targets reject `throw` and
`try` at compile time.

## Rules

* **Only strings are thrown.** `throw e` requires `e` to be a `string`, the
  exception's message. There are no exception types or hierarchies.
  `throw 42` is a compile-time error (`throw requires a string, got int`).
* **One catch clause.** `catch (e)` binds the message to an immutable
  `string`. `catch (e:string)` is the same; any other type is an error.
  `catch { ... }` catches and discards the message. A second `catch` clause
  is a compile-time error (it could never run).
* **finally** runs exactly once whenever control leaves the `try` statement:
  normally, after the `catch` block, while an exception propagates, and on
  `return`/`break`/`continue`. For `return v`, `v` is evaluated before
  `finally` runs. `return` inside `finally`, and `break`/`continue` that would
  leave it, are compile-time errors.
* **Propagation.** An uncaught exception propagates to the caller, running
  the `finally` blocks it leaves. A `throw` inside a `catch` block is not
  caught by the same `try` statement.
* **Uncaught exceptions** that leave `main` print
  `panic: uncaught exception: <message>` to stderr and exit with status 101.
* **Runtime panics are not exceptions.** Division by zero, out-of-range
  indexing and failed `std.string_to_int` conversions cannot be caught, and
  `finally` blocks do not run for them.

## Syntax

```ebnf
try_stmt     = "try" block [ catch_clause ] [ "finally" block ] ;  (* at least one of them *)
catch_clause = "catch" [ "(" [ IDENT [ ":" "string" ] ] ")" ] block ;
throw_stmt   = "throw" expression ;   (* expression of type string *)
```

## Example

```omni
import std.io as io

func validate(value:int):int {
    if value < 0 {
        throw "negative value: " + value
    }
    if value > 100 {
        throw "value too large: " + value
    }
    return value * 2
}

func checked(value:int):int {
    try {
        return validate(value)
    } catch (e) {
        io.println("caught: " + e)
        return -1
    } finally {
        io.println("finally for " + value)
    }
}

func cleanup_only() {
    try {
        validate(500)
    } finally {
        io.println("cleanup runs while the exception propagates")
    }
}

func main():int {
    io.println(checked(10))
    io.println(checked(-5))
    try {
        cleanup_only()
    } catch (e:string) {
        io.println("outer caught: " + e)
    }
    try {
        try {
            throw "inner"
        } catch (e) {
            throw "rethrown from catch: " + e
        }
    } catch (e) {
        io.println(e)
    }
    try {
        throw "ignored"
    } catch {
        io.println("caught without binding")
    }
    return 0
}
```

Output:

```
finally for 10
20
caught: negative value: -5
finally for -5
-1
cleanup runs while the exception propagates
outer caught: value too large: 500
rethrown from catch: inner
caught without binding
```

## Uncaught exceptions and panics

```omni
import std.io as io

func main():int {
    io.println("before")
    throw "something went wrong"
    return 0
}
```

prints `before` on stdout, `panic: uncaught exception: something went wrong`
on stderr, and exits with status 101.

A runtime panic is not seen by `catch`, and `finally` does not run:

```omni
import std.io as io

func main():int {
    let zero = 0
    try {
        io.println(10 / zero)
    } catch (e) {
        io.println("never reached")
    } finally {
        io.println("never printed")
    }
    return 0
}
```

prints `panic: integer division by zero` on stderr and exits with status 101.

## Implementation

The MIR builder lowers `try`/`throw` to explicit handler instructions
(`docs/spec/mir.md`). The VM implements them directly; the C backend uses
`setjmp`/`longjmp` in the runtime. Unwinding skips frees
(`docs/MEMORY.md`, ADR-004).
