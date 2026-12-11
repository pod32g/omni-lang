# calc

Integer expression evaluator: `+ - * / %`, unary minus and parentheses, by
recursive descent over the input string. It reports errors with their
offset: unbalanced parentheses, division by zero, unexpected characters,
trailing input. It ends with self-checks.

| Backend | Status |
|---|---|
| C | pass |
| VM | pass |

No workarounds are left. The earlier version used one-character strings
instead of `char`, tail recursion instead of loops, and avoided `/ 2` in
string literals (findings V12, V16, V21, V27 in `docs/VALIDATION_FINDINGS.md`).
All of those are fixed. Parse functions return a `Step` value instead of
mutating a shared `Parser` struct, because structs are values (ADR-004).
