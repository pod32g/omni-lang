# calc

Integer expression evaluator: `+ - * / %`, unary minus and parentheses, by
recursive descent over the input string. It reports errors with their
offset: unbalanced parentheses, division by zero, unexpected characters,
trailing input. It ends with self-checks.

| Backend | Status |
|---|---|
| C | pass |
| VM | pass |

The program is written in a functional style, which is how it got past
these problems:

- A `Parser` struct mutated through `p.pos = ...` fails on the VM
  (`unsupported instruction "member.assign"`), so each parse step returns a new `Step`.
- `char` is unusable: `c == '('` is always false on C and crashes the VM, and
  char→int casts are rejected. Single-character substrings are used instead.
- Loops that assign variables inside `if` branches, or that use `break`,
  read stale values after the loop (MIR rebinding bug), so loops are tail recursion.
- The C backend's default regex "optimizer" rewrites `/ 2`, `* 4` etc.
  inside string literals (`"100 / 2"` prints as `100 >> 1`), so the test inputs avoid those spellings.
