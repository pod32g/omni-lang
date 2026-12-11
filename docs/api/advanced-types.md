# Type Aliases, Union and Optional Types

Syntax: [`docs/spec/grammar.md`](../spec/grammar.md#types). This page
describes what the compiler does with these types today; unions and
optionals are only partly implemented.

## Type aliases

`type Name = T` gives another name to a type. An alias is fully
interchangeable with its target. Aliases may have type parameters
(`type Container<T> = array<T>`). An alias may not refer to itself, directly
or through other aliases.

## Union types

`type U = A | B` is accepted by the type checker: a value of any member type
can be assigned to `U`, and a `U` value can be printed or concatenated to a
string. There is no way to test which member a value holds (no `match`, no
type tests), and the C backend has no tagged representation for unions:

* **VM:** union-typed variables and parameters work.
* **C backend:** a union-typed local works as long as it only ever holds
  values of one member type. Assigning a value of another member type, or
  passing values to a union-typed parameter, produces C that does not
  compile.

Function-type parameters cannot be written as a union directly
(`(int | string) -> int` is a syntax error); use an alias.

## Optional types

`T?` is accepted in type positions, and a `T` value can be assigned to a
`T?` variable. `null` cannot be assigned to or returned as `T?`, a `T?` is
not comparable with `null`, and a `T?` cannot be assigned back to a `T`.
In practice `T?` is not usable for null safety yet.

## Example

Runs with the same output on `omnir` and `omnic`:

```omni
import std.io as io

type UserID = int
type Name = string
type Number = int | float
type Container<T> = array<T>

func main():int {
    let id:UserID = 42
    let n:Name = "Alice"
    io.println(n + " " + id)
    let x:Number = 3.5
    io.println("x=" + x)
    let c:Container<int> = [1, 2, 3]
    io.println(len(c))
    let maybe:int? = 5
    io.println("maybe=" + maybe)
    return 0
}
```

Output:

```
Alice 42
x=3.5
3
maybe=5
```

VM only (the C backend fails to compile the call to `describe`):

```omni
import std.io as io

type StringOrInt = string | int

func describe(v:StringOrInt):string {
    return "value: " + v
}

func main():int {
    io.println(describe("hello"))
    io.println(describe(42))
    return 0
}
```

prints `value: hello` and `value: 42`.
