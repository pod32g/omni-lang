# wordfreq

Reads `input.txt` from the working directory, lower-cases it, splits it into
words, and prints line, word and distinct-word counts. It then prints the
top 8 words by count, with ties broken alphabetically.

| Backend | Status |
|---|---|
| C | pass |
| VM | pass |

The intended implementation (`std.string.split` plus a `map<string,int>`)
is still blocked by two open findings:

- `{}` cannot initialise a map (V25).
- `for w in words` over an array returned by a std call runs once on the VM
  and produces invalid C (V35).

So the words are still kept in one space-separated string, and counts are
made by substring search. The other workarounds are gone (newline
detection, the `+ ""` copies, recursion instead of loops, and the
`read_file` typing helper).
