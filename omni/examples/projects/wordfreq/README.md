# wordfreq

Reads `input.txt` from the working directory, lower-cases it, splits it into
words, and prints line, word and distinct-word counts. It then prints the
top 8 words by count, with ties broken alphabetically.

| Backend | Status |
|---|---|
| C | pass |
| VM | pass |

The natural implementation (`std.string.split` plus a `map<string,int>`) does
not work on either backend:

- `{}` cannot initialise a map.
- `split` fails on the VM and is undeclared on C.
- `m[k] = v` calls a non-existent `omni_map_set_string_int` on C and is an
  unsupported instruction on the VM.
- Arrays cannot grow.

So the program keeps everything in strings: a space-separated word list, with
counts made by substring search. Also:

- `std.os.read_file` returns a value typed `void` on C, so it prints as
  `<unknown>`. It is passed through a `string` function to fix the type.
- Newlines are detected as "not printable ASCII", because `"\n"` is two
  characters on the VM.
- `std.string.count_occurrences` is a stub returning 0 on the VM and
  undeclared on C. It is reimplemented here.
