# OmniLang Examples

Small complete programs. Each one was run on the VM (`omnir file.omni`) and
the C backend (`omnic file.omni -o prog && ./prog`) with the output shown.
For feature details see [api/language-reference.md](api/language-reference.md);
larger programs live in `omni/examples/projects/` and
`omni/tests/differential/testdata/`.

## Hello World

```omni
import std.io as io

func main():int {
    io.println("Hello, OmniLang!")
    return 0
}
```

Output:

```
Hello, OmniLang!
```

## Variables and Types

```omni
import std.io as io

func main():int {
    let name:string = "Alice"
    let age:int = 30
    let height:float = 5.6
    let is_student:bool = true
    let big:long = 9000000000
    var counter = 0
    counter = counter + 1

    io.println("Name: " + name)
    io.println("Age: " + age)
    io.println("Height: " + height)
    io.println("Is student: " + is_student)
    io.println("Big: " + big)
    io.println("Counter: " + counter)
    return 0
}
```

Output:

```
Name: Alice
Age: 30
Height: 5.6
Is student: true
Big: 9000000000
Counter: 1
```

## Functions and Control Flow

```omni
import std.io as io

func add(a:int, b:int):int {
    return a + b
}

func greet(name:string):string => "Hello, " + name + "!"

func fib(n:int):int {
    if n < 2 {
        return n
    }
    return fib(n - 1) + fib(n - 2)
}

func main():int {
    io.println("Sum: " + add(10, 20))
    io.println(greet("Alice"))
    for i:int = 0; i < 10; i++ {
        io.print(fib(i))
        io.print(" ")
    }
    io.println("")
    var count = 0
    while count < 3 {
        io.println("While loop: " + count)
        count = count + 1
    }
    return 0
}
```

Output:

```
Sum: 30
Hello, Alice!
0 1 1 2 3 5 8 13 21 34 
While loop: 0
While loop: 1
While loop: 2
```

## Strings

```omni
import std.io as io
import std.string as str

func main():int {
    let name = "Alice"
    let age = 30
    io.println("Hello " + name + ", you are " + age + " years old")
    io.println("${age} years old, living in ${"New York"}")
    io.println("Sum: ${age + 10}, Product: ${age * 2}")

    let text = "  Hello, World!  "
    io.println("Trimmed: '" + str.trim(text) + "'")
    io.println("Upper: '" + str.to_upper(text) + "'")
    io.println("Contains 'Hello': " + str.contains(text, "Hello"))
    io.println("Index of 'World': " + str.index_of(text, "World"))
    io.println("Substring: '" + str.substring(text, 2, 7) + "'")
    let words = str.split("a b c", " ")
    io.println(str.join(words, "-"))
    return 0
}
```

Output:

```
Hello Alice, you are 30 years old
30 years old, living in New York
Sum: 40, Product: 60
Trimmed: 'Hello, World!'
Upper: '  HELLO, WORLD!  '
Contains 'Hello': true
Index of 'World': 9
Substring: 'Hello'
a-b-c
```

## Exceptions

```omni
import std.io as io

func safe_divide(a:int, b:int):int {
    if b == 0 {
        throw "Division by zero not allowed"
    }
    return a / b
}

func safe_multiply(a:int, b:int):int {
    if a > 1000 || b > 1000 {
        throw "Values too large for multiplication"
    }
    return a * b
}

func main():int {
    try {
        io.println("Division result: " + safe_divide(20, 4))
    } catch (e) {
        io.println("Division error: " + e)
    }
    try {
        io.println("Multiplication result: " + safe_multiply(2000, 4))
    } catch (e) {
        io.println("Multiplication error: " + e)
    }
    try {
        io.println("Division result: " + safe_divide(20, 0))
    } catch (e) {
        io.println("Division error: " + e)
    } finally {
        io.println("Calculator done")
    }
    return 0
}
```

Output:

```
Division result: 5
Multiplication error: Values too large for multiplication
Division error: Division by zero not allowed
Calculator done
```

## Structs, Arrays and Maps

```omni
import std
import std.io as io

struct Person {
    name:string
    age:int
}

func older(p:Person):Person {
    var q = p
    q.age = q.age + 1
    return q
}

func main():int {
    let people:array<Person> = [Person{name: "Ada", age: 36}, Person{name: "Alan", age: 41}]
    for p in people {
        io.println(p.name + " is " + p.age)
    }
    let a = older(people[0])
    io.println(a.name + " next year: " + a.age + ", now: " + people[0].age)

    let ages:map<string,int> = {"ada": 36}
    ages["alan"] = 41
    let keys = std.collections.keys(ages)
    for k in keys {
        io.println(k + "=" + ages[k])
    }
    return 0
}
```

Output:

```
Ada is 36
Alan is 41
Ada next year: 37, now: 36
ada=36
alan=41
```

## Running Examples

```bash
cd omni
./bin/omnir example.omni                      # VM
./bin/omnic example.omni -o example && ./example   # native executable
```

Features from earlier versions of this page that do not work today
(`null` in optional types, mixed-type union parameters on the C backend,
`int + string`) are described in
[api/advanced-types.md](api/advanced-types.md) and
[api/language-reference.md](api/language-reference.md).
