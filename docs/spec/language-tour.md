# OmniLang language tour

A short tour of the language as it is. Every program here compiles and runs
with `omnir file.omni` (interpreter) and `omnic file.omni -o prog` (native);
a test compiles them all (`TestDocPrograms`). The exact rules are in
[semantics.md](semantics.md), the syntax in [grammar.md](grammar.md), and the
standard library in [docs/STDLIB.md](../STDLIB.md).

## First program

```omni
import std.io as io

func main():int {
    io.println("Hello, OmniLang!")
    return 0
}
```

`main` returns the exit status. Statements need no semicolons. Comments are
`// to the end of the line` and `/* between marks */`.

## Values and variables

```omni
import std

let MAX_USERS:int = 100     // a constant of the module
var visits = 0              // a variable of the module

func main():int {
    let count = 42          // int, 32 bits
    let big:long = 5000000000
    let small:byte = 255
    let pi = 3.14159        // float, 64 bits
    let on = true
    let letter = 'A'        // char, a Unicode code point
    let name = "Ana"        // string, immutable
    let mask = 0xF0 | 0b1

    var total = count       // var can change, let cannot
    total = total + 1
    total++
    visits = visits + 1

    // Only int -> float is implicit. Everything else is a cast.
    let ratio:float = count
    let rounded = (int)(pi * 10.0)
    let sum = (long)count + big

    std.io.println("${total} ${ratio} ${rounded} ${sum} ${mask}")
    std.io.println("${name} ${letter} ${(int)letter} ${small} ${on}")
    std.io.println(MAX_USERS + visits)
    return 0
}
```

`"${expression}"` puts a value in a string; `"text" + value` does too when the
left side is a string. Text between `"""` marks can span lines.

## Control flow

```omni
import std

func grade(points:int):string {
    if points >= 90 {
        return "A"
    } else if points >= 80 {
        return "B"
    }
    return "C"
}

func main():int {
    for i:int = 0; i < 5; i++ {
        if i == 1 {
            continue
        }
        if i == 4 {
            break
        }
        std.io.println(i)
    }
    for p in [95, 85, 10] {
        std.io.println(grade(p))
    }
    var n = 27
    var steps = 0
    while n != 1 {
        if n % 2 == 0 {
            n = n / 2
        } else {
            n = 3 * n + 1
        }
        steps++
    }
    std.io.println("${steps} steps")
    return 0
}
```

`&&` and `||` evaluate their right side only when they need it. Integers wrap
on overflow; dividing one by zero and an index out of range stop the program
with a panic.

## Functions

```omni
import std

func add(a:int, b:int):int {
    return a + b
}

func square(x:int):int => x * x

func apply(f:(int) -> int, times:int, x:int):int {
    var result = x
    for i:int = 0; i < times; i++ {
        result = f(result)
    }
    return result
}

func main():int {
    let combine:(int, int) -> int = add
    std.io.println(combine(2, 3))
    std.io.println(apply(square, 2, 3))
    std.io.println(apply(|x| x + 10, 3, 1))

    // A lambda that uses variables around it can be called, not passed on.
    let bonus = 5
    let with_bonus = |x| x + bonus
    std.io.println(with_bonus(1))
    return 0
}
```

There is no overloading and there are no default arguments. Generic functions
(`func first<T>(xs:array<T>):T`) run on the VM only.

## Arrays and maps

```omni
import std

func main():int {
    let numbers = [3, 1, 2]
    numbers[0] = 30
    let longer = std.array.append(numbers, 4)
    std.io.println("${len(numbers)} ${len(longer)} ${longer[3]}")

    let grid:array<array<int>> = [[1, 2], [3, 4]]
    std.io.println(grid[1][0])

    let ages:map<string,int> = {"ana": 30, "luis": 25}
    ages["eva"] = 41
    ages["ana"] = ages["ana"] + 1
    std.io.println("${len(ages)} ${ages["ana"]}")

    // A key that is not there reads as the zero value.
    std.io.println("${ages["nobody"]} ${std.collections.has(ages, "nobody")}")

    let teams:map<string,array<string>> = {"red": ["ana", "eva"]}
    for member in teams["red"] {
        std.io.println(member)
    }
    return 0
}
```

Assigning an array or a map shares its elements. `let` fixes the variable, not
the elements.

## Structs and enums

```omni
import std

enum Status { Draft Active }

struct Address {
    city:string
}

struct User {
    name:string
    address:Address
    status:Status
}

struct Pair<A, B> {
    first:A
    second:B
}

func moved(u:User, city:string):User {
    var copy = u            // structs are values: u does not change
    copy.address.city = city
    copy.status = Status.Active
    return copy
}

func main():int {
    let ana = User{name: "Ana", address: Address{city: "Lima"}, status: Status.Draft}
    let there = moved(ana, "Quito")
    std.io.println("${ana.address.city} ${ana.status}")
    std.io.println("${there.address.city} ${there.status}")
    if there.status == Status.Active {
        std.io.println("active")
    }
    let p = Pair<string, int>{first: "one", second: 1}
    std.io.println(p.first + p.second)
    return 0
}
```

A struct literal gives every field a value. Structs have no methods; write
functions. Enum members have no values of their own, and there is no `match`:
compare with `==`.

## Exceptions

```omni
import std

func parse_age(text:string):int {
    if text == "" {
        throw "no age given"
    }
    return std.string_to_int(text)
}

func main():int {
    try {
        std.io.println(parse_age("42"))
        std.io.println(parse_age(""))
    } catch (e) {
        std.io.println("error: " + e)
    } finally {
        std.io.println("done")
    }
    return 0
}
```

A `throw` takes a string, and a `try` has one `catch`. Panics, such as a
division by zero, cannot be caught.

## Type aliases

```omni
import std

type UserID = int
type Scores = map<string, array<int>>

func best(scores:Scores, name:string):int {
    var top = 0
    for s in scores[name] {
        top = std.math.max(top, s)
    }
    return top
}

func main():int {
    let id:UserID = 7
    let scores:Scores = {"ana": [3, 9, 4]}
    std.io.println("${id} ${best(scores, "ana")}")
    return 0
}
```

An alias is another name for the same type. Union types (`int | string`) and
`any` run on the VM only. `T?` is accepted but cannot hold `null` yet
([semantics.md §5f](semantics.md#5f-what-only-the-vm-can-run)).

## Modules

`import` makes a file's functions and types available under the name of the
file, or under the one given with `as`. `import a.b` is the file `a/b.omni`.

```omni
// shapes.omni
struct Box {
    width:int
    height:int
}

func area(b:Box):int {
    return b.width * b.height
}

// main.omni
import std
import shapes as s

func main():int {
    let box:s.Box = s.Box{width: 3, height: 4}
    std.io.println(s.area(box))
    return 0
}
```

`import std` gives every function its full name, `std.io.println`.
`import std.io` gives `io.println` (and the full name), `import std.io as out`
gives `out.println`.

## Systems programming

Typed pointers (`*T`, `&global`), `sizeof`, `new`/`delete` and `extern`
functions exist for C interoperability and for programs without an operating
system: see [semantics.md §5b](semantics.md#5b-typed-pointers) and
[docs/freestanding.md](../freestanding.md).

## Longer examples

`omni/examples` holds complete programs; `omni/examples/projects` a JSON
parser, a calculator, sorting algorithms and more.
