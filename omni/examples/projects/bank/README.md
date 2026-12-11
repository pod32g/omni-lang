# bank

Ledger simulation: three accounts (structs) process ten transactions
(deposit, withdraw, transfer, interest) from an array of structs. Invalid
transactions are rejected with a reason: overdraft, unknown account,
non-positive amount, or a transfer to the same account. It prints statements
and checks that money is conserved.

| Backend | Status |
|---|---|
| C | pass |
| VM | pass |

One workaround is left: `"" + tx.amount + ...`, because `int + string` is
rejected (V31). Transaction kinds are a real `enum`, and accounts are updated
with `accts[i].balance = ...`.
