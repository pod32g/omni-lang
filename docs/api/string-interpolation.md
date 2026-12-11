# String Interpolation

A string literal may embed expressions with `${expression}`:

```omni
let greeting = "Hello, ${name}!"
```

* Any expression is allowed: arithmetic, calls, indexing, other string
  literals (interpolations nest up to 16 levels).
* Values are converted to text by the same rules as `std.io.println` and
  string `+` ([`docs/spec/semantics.md` §5](../spec/semantics.md#5-conversion-to-string)):
  integers in decimal, floats in shortest round-trip form, `bool` as
  `true`/`false`, `char` as the character, enum values by member name.
* Every character outside `${…}` is kept verbatim. A `$` not followed by
  `{` is an ordinary character (`"$${price}"` gives `$999.99`). There is no
  escape for a literal `${`; write `"$" + "{"`.
* In multi-line strings (`"""..."""`) each interpolation must fit on one line.
* The compiler lowers interpolation to string concatenation.

## Example

Same output on `omnir` and `omnic`:

```omni
import std.io as io

enum Level { Low High }

func user_name():string {
    return "Alice"
}

func main():int {
    let name = "Alice"
    let age = 30
    let height = 5.6
    let student = true
    let items = ["apple", "banana", "cherry"]
    io.println("Hello, ${name}!")
    io.println("Name: ${name}, Age: ${age}, Height: ${height}")
    io.println("Age + 10: ${age + 10}, Height * 2: ${height * 2}")
    io.println("Average: ${(age + 10) / 2}, student: ${student}")
    io.println("Price: $${999.99}")
    io.println("User: ${user_name()}, first item: ${items[0]}, count: ${len(items)}")
    io.println("nested: ${"Item " + age}")
    io.println("level: ${Level.High}, char: ${'x'}")
    io.println("""
Report
  ID: ${age}
  Name: ${name}""")
    return 0
}
```

Output:

```
Hello, Alice!
Name: Alice, Age: 30, Height: 5.6
Age + 10: 40, Height * 2: 11.2
Average: 20, student: true
Price: $999.99
User: Alice, first item: apple, count: 3
nested: Item 30
level: High, char: x
Report
  ID: 30
  Name: Alice
```

Interpolation is also the way to put a number first:
`5 + " items"` is a type error, `"${5} items"` is fine.

OmniLang has no conditional (`?:`) expression; use `if` statements to choose
between strings.
