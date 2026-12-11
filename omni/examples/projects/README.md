# Validation projects

Small but real programs written in OmniLang to find what is missing or broken
in the language, standard library and backends. Every workaround in the
sources keeps the intended code in a comment. Findings, with minimal
reproductions, are in [`docs/VALIDATION_FINDINGS.md`](../../../docs/VALIDATION_FINDINGS.md).

| Project | What it does | C backend | VM (`omnir`) |
|---|---|---|---|
| [calc](calc/) | Recursive-descent integer expression evaluator with error reporting | pass | pass |
| [codec](codec/) | Run-length encoding and Base64 with round-trip checks | pass | pass |
| [wordfreq](wordfreq/) | Word-frequency report for a text file | pass | pass |
| [sorting](sorting/) | Insertion/quick/merge sort, binary search, stack, queue, hash table | pass | fails: `len` of struct-field arrays, no `member.assign` |
| [bank](bank/) | Account ledger with structs and arrays of structs | pass | fails: `len` of arrays of structs, no `member.assign` |
| [json](json/) | JSON validator, pretty printer and minifier | pass | wrong output: string escapes not processed |

"pass" means the output matches `expected.txt` after the workarounds; none of
the projects work as originally written on either backend.

Run them all (from `omni/`, after building `bin/omnic`, `bin/omnir` and the runtime):

```bash
examples/projects/run_all.sh
```

Each project's `backends` file lists the backends it must pass on.
