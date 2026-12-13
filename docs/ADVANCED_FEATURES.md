# OmniLang Advanced Features

This page used to describe the "v0.5.1" features in detail. Those
descriptions are now maintained in the API pages, which were checked
against the current compiler:

| Feature | Page | Status |
|---|---|---|
| String interpolation `"${expr}"` | [api/string-interpolation.md](api/string-interpolation.md) | both backends |
| Exceptions (`try`/`catch`/`finally`/`throw`) | [api/exception-handling.md](api/exception-handling.md) | both backends; only strings are thrown, one `catch` clause |
| Type aliases | [api/advanced-types.md](api/advanced-types.md) | both backends |
| Union types `A \| B` | [api/advanced-types.md](api/advanced-types.md) | VM; the C backend refuses values of mixed types |
| Optional types `T?` | [api/advanced-types.md](api/advanced-types.md) | syntax only; `null` cannot be assigned |
| Maps, nested collections | [spec/semantics.md §5c](spec/semantics.md#5c-maps) | both backends |
| Function values and lambdas | [spec/semantics.md §5d](spec/semantics.md#5d-functions-as-values) | both backends; a lambda that captures variables can only be called, not stored or passed |
| Generic structs | [spec/semantics.md §5a](spec/semantics.md#5a-arrays-and-structs-adr-004) | both backends |
| Generic functions | [spec/semantics.md §5f](spec/semantics.md#5f-what-only-the-vm-can-run) | VM only, except `std.array` and `std.assert` |
| Modules | [spec/semantics.md §1b](spec/semantics.md#1b-modules-and-names) | both backends |
| Enums | [spec/semantics.md §1a](spec/semantics.md#1a-enums) | both backends |
| Value structs, length-carrying arrays | [spec/semantics.md §5a](spec/semantics.md#5a-arrays-and-structs-adr-004) | both backends |
| Typed pointers, `sizeof`, `new`/`delete` | [spec/semantics.md §5b](spec/semantics.md#5b-typed-pointers) | C backend and freestanding only |
| `extern` C functions | [spec/grammar.md](spec/grammar.md#modules-and-declarations) | C backend only |
| Freestanding (bare-metal) targets | [freestanding.md](freestanding.md) | `x86_64`/`aarch64-unknown-none` |
| Cross-compilation | [platforms.md](platforms.md) | Linux gnu/musl, x86_64 macOS |

Not implemented: `match`, `Result`/`Ok`/`Error`, function overloading,
methods, default arguments, a web server (`docs/STDLIB.md` has the state of
every std function). A program that uses something its backend cannot do does
not compile: [semantics.md §5f](spec/semantics.md#5f-what-only-the-vm-can-run).
`async`/`await` is accepted but runs synchronously (`docs/AUDIT.md`).

## Example

Same output on `omnir` and `omnic`:

```omni
import std.io as io

enum Status { Draft Active }

struct Product {
    id:int
    name:string
    price:float
    status:Status
}

func activate(p:Product, price:float):Product {
    if price < 0.0 {
        throw "negative price for ${p.name}"
    }
    var q = p
    q.price = price
    q.status = Status.Active
    return q
}

func main():int {
    let draft = Product{id: 1, name: "Laptop", price: 0.0, status: Status.Draft}
    let laptop = activate(draft, 999.5)
    io.println("${laptop.name} (#${laptop.id}): ${laptop.price}, ${laptop.status}")
    io.println("draft is still ${draft.status}")
    try {
        activate(draft, -1.0)
    } catch (e) {
        io.println("error: " + e)
    } finally {
        io.println("done")
    }
    return 0
}
```

Output:

```
Laptop (#1): 999.5, Active
draft is still Draft
error: negative price for Laptop
done
```
