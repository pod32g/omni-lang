# json

Validates `data.json` (full RFC 8259 grammar, including string escapes,
`\uXXXX`, and numbers with fraction and exponent). It pretty-prints the file
with two-space indentation and prints it minified, then checks that the
minified text re-validates. Last, it runs the validator on 13 broken documents
and reports each error offset.

| Backend | Status |
|---|---|
| C | pass |
| VM | wrong output: `data.json is invalid: object key expected at offset 1` |

On the VM, string literals are not unescaped: `"\""` evaluates to a single
backslash and `"\n"` to backslash + `n`. So the program cannot recognise a
double quote. There is no portable workaround: chars cannot be converted to
strings or integers, and triple-quoted strings are not supported. The VM also
exits with status 0 when `main` returns 1.

The parser returns a `Step {pos, err}` from every function, and its loops are
tail recursion (MIR rebinding bug). Output is printed line by line rather than
built with `"\n"`.
