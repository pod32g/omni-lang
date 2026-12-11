# bank

Ledger simulation: three accounts (structs) process ten transactions
(deposit, withdraw, transfer, interest) from an array of structs. Invalid
transactions are rejected with a reason: overdraft, unknown account,
non-positive amount, or a transfer to the same account. It prints statements
and checks that money is conserved.

| Backend | Status |
|---|---|
| C | pass |
| VM | fails: `index: unsupported array type []interface {}` (arrays of structs cannot be indexed) |

Workarounds:

- `enum TxKind { ... }` is accepted but `TxKind.DEPOSIT` is an "undefined
  identifier", and `match` does not parse. Kinds are int constants returned
  by functions, because top-level `let` also fails (known).
- Counters updated in `if r.ok { ... } else { ... }` are updated
  arithmetically, because of the MIR rebinding bug.
- `int + " text"` is rejected ("string concatenation requires a string on the
  left-hand side"), although the language tour says it works.
- Lengths are passed explicitly (`len()` of a parameter is `-1` on C).
