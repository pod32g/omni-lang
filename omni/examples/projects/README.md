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
| [sorting](sorting/) | Insertion/quick/merge sort, binary search, stack, queue, hash table | pass | pass |
| [bank](bank/) | Account ledger with structs and arrays of structs | pass | pass |
| [json](json/) | JSON validator, pretty printer and minifier | pass | pass |

"pass" means the output matches `expected.txt`. Most workarounds are now
removed (see each project's README). The ones left are wordfreq's
string-based counting (V25, V35) and bank's `"" + int` (V31).

Run them all (from `omni/`, after building `bin/omnic`, `bin/omnir` and the runtime):

```bash
examples/projects/run_all.sh
```

Each project's `backends` file lists the backends it must pass on.
