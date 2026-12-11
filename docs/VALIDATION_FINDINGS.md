# Validation findings (December 2026)

These findings come from writing six small programs in OmniLang
(`omni/examples/projects/`: calc, codec, wordfreq, sorting, bank, json) and
running each one on the C backend (`omnic`, default `-O0`) and on the VM
(`omnir`). Every row was first reproduced with the minimal program shown on
commit `ae07342` (macOS arm64). The Status column records the re-check on `7bb5a11`.

How to read the repro column:

- Each repro is a complete file that starts with `import std`.
- `⏎` marks a line break. Top-level declarations need one, because `;` is
  not accepted between them.

## Re-verification on main @ 7bb5a11 (December 2026)

Every repro below (V01–V36 and the known-issues table) was re-run on both
backends at `7bb5a11`, with binaries and runtime rebuilt from that commit.
Each status comes from running the repro, not from commit messages.

| Status | Count | IDs |
|---|---|---|
| fixed (both backends) | 27 | V01–V23, V27, V29, V30, V33 |
| fixed after re-verification | 3 | V25, V35, V36 |
| partially fixed | 1 | V26 |
| still open | 5 | V24, V28, V31, V32, V34 |

All six projects now pass on both backends (`omni/examples/projects/run_all.sh`
exits 0). Most workarounds were removed and the intended code restored, with
unchanged output. What remains is wordfreq's string-based counting (blocked
by V25 and V35) and bank's `"" + int` (V31).

Project status at the first validation run (`ae07342`), after workarounds:

| Project | C | VM |
|---|---|---|
| calc | pass | pass |
| codec | pass | pass |
| wordfreq | pass | pass |
| sorting | pass | fails (V02) |
| bank | pass | fails (V03) |
| json | pass | wrong output (V20) |

At that point none of the projects ran as first written. Each one needed
rewrites in a functional style: tail recursion instead of loops, strings
instead of maps and arrays, single-character strings instead of `char`.

Line numbers refer to files under `omni/`.

## Findings

| ID | Severity | Backend(s) | Status (main @ 7bb5a11) | Minimal repro | Observed vs expected | Suspected cause |
|---|---|---|---|---|---|---|
| V01 | crash | both | fixed (both backends) | `func f(n:int):int { if n < 0 { return 1 } else if n == 0 { return 2 } else { return 3 } }` ⏎ `func main():int { std.io.println(f(5)); return 0 }` | Go panic `nil pointer dereference` in `lowerIfStmt` (omnic and omnir). Expected: prints `3`. Any `if / else if / else` chain where every branch returns triggers it. | The nested `if` in the else branch sets `fb.block = nil` (all paths return; `internal/mir/builder/builder.go:449`). The outer `lowerIfStmt` then calls `fb.block.HasTerminator()` on nil at `builder.go:432`. |
| V02 | crash | VM | fixed (both backends); `a[i] = v` works on the VM | `func main():int { let a:array<int> = [5, 2, 9]; a[1] = 7; std.io.println(a[1]); return 0 }` | `unsupported instruction "index.assign"`. Expected: `7` (C is correct). No array or map element can be written on the VM, so no in-place algorithm runs there. | The builder emits `index.assign` (`builder.go:325`), but the VM dispatch table (`internal/vm/vm.go:476` area) has no handler. |
| V03 | crash | VM | fixed (both backends) | `struct P { v:int }` ⏎ `func main():int { let a:array<P> = [P{v: 1}, P{v: 2}]; std.io.println(a[1].v); return 0 }` | `index: unsupported array type []interface {}`. Expected: `2` (C is correct). `for p in a` fails the same way. | `execIndex` handles only `[]int`, `[]string`, `[]float64` and `[]bool` (`vm.go:938-960`). |
| V04 | crash | VM (C: miscompile, V12) | fixed (both backends) | `func main():int { let c:char = '7'; std.io.println(c == '7'); return 0 }` | `vm: expected int value, got string`. Expected: `true`. With `std.string.char_at` the error is `got int32`. | Char literals are kept as the quoted lexeme string (`vm.go:2723-2724`), `char_at` returns `int32`, and comparison expects Go `int` (`vm.go:2785`). |
| V05 | crash | VM | fixed (both backends) | `func main():int { std.io.println(std.string_to_int("42") + 1); return 0 }` | `vm: expected int value, got int32`. Expected: `43` (C is correct). | `std.string_to_int` returns `int32(i)` (`vm.go:1711`), but the VM uses Go `int` everywhere else. |
| V06 | crash | both | fixed (both backends) | `struct S { items:array<int> }` ⏎ `func main():int { let s:S = S{items: [1, 2, 3]}; std.io.println(s.items[1]); return 0 }` | C: the generated C fails to compile (`v6 = omni_struct_get_int_field(v0, "items")`, int to `int32_t*`). VM: `index: target type int does not support indexing`. Expected: `2`. | Array-typed struct fields are read with the int field accessor (C) or typed `int` (VM). |
| V07 | crash | VM (C: miscompile, V13) | fixed (both backends) | `func f():int { throw "boom"; return 1 }` ⏎ `func main():int { try { std.io.println(f()); std.io.println("after") } catch (e) { std.io.println("caught " + e) }; return 0 }` | VM: `unsupported instruction "throw"`. Expected: `caught boom`. | No `throw` handler in the VM. |
| V08 | crash (invalid C) | C (VM: V02) | fixed (both backends); map element assignment works | `func main():int { let m:map<string,int> = {"a": 1}; m["k"] = 3; std.io.println(m["k"]); return 0 }` | clang: `call to undeclared function 'omni_map_set_string_int'`. Expected: `3`. Maps are read-only on both backends. | `getMapSetFunction` emits `omni_map_set_*` (`internal/backend/c/c_generator.go:6317-6345`), but the runtime only defines `omni_map_put_*` (`runtime/omni_rt.h:136-143`). |
| V09 | crash (invalid C) | C | fixed (both backends) | `func main():int { std.io.println(std.string.repeat("ab", 2)); return 0 }` | clang: `undeclared function 'std_string_repeat'`. VM prints `abab`. The same happens for every std function implemented in OmniLang: `split`, `join`, `replace_all`, `count_occurrences`, `pad_left`, and so on. | The C backend compiles std bodies only for `std`, `std.web`, `std.testing`, `std.math` and `std.collections` (`internal/compiler/compiler.go:293-297`). It assumes everything else is an intrinsic. |
| V10 | crash (invalid C) | C | fixed (both backends) | `import std.collections as col` ⏎ `func main():int { std.io.println("hi"); return 0 }` | `failed to generate C code: unknown type: set<int>` (repeated). Expected: `hi` (the VM is correct). Importing the module breaks the build even when nothing from it is used. | `std/collections/collections.omni` declares `set<int>`, `queue<int>` and `stack<int>` signatures that `mapType` cannot lower. |
| V11 | crash (invalid C) | C | fixed (both backends) | `func bsearch(x:int):int { return x }` ⏎ `func main():int { std.io.println(bsearch(1)); return 0 }` | clang: `conflicting types for 'bsearch'`. Expected: `1` (the VM is correct). See V14 for the silent variant. | User functions are emitted with their source names, with no prefix or mangling. |
| V12 | miscompile | C | fixed (both backends) | `func main():int { std.io.println("a / 2 b * 4 c"); return 0 }` | Prints `a >> 1 b << 2 c`. Expected: the literal unchanged (the VM is correct). This happens at the default `-O0`. | A regex "optimizer" rewrites the generated C text, string literals included (`internal/backend/c/optimizer.go:218-245`). `NewCGenerator` defaults `optLevel` to `"2"` (`c_generator.go:56`), so it runs even though the CLI says O0. |
| V13 | miscompile | both | fixed (both backends) for the repro (parameters, function results, literals). Arrays returned by std calls still iterate once: see V35 | `func total(a:array<int>):int { var t:int = 0; for x in a { t = t + x }; return t }` ⏎ `func main():int { std.io.println(total([4, 5, 6])); return 0 }` | Prints `4` on both backends. Expected: `15`. `for x in arr` visits only the first element unless `arr` is an array literal built in the same basic block. | `lowerRangeFor` takes the trip count from the operand count of an `array.init` it finds in the current block, falling back to `"1"` (`builder.go:507-530`). |
| V14 | miscompile | C | fixed (both backends) | `func abs(x:int):int { return x }` ⏎ `func main():int { std.io.println(abs(-3)); return 0 }` | C prints `3`; the VM prints `-3` (correct). The user function is silently replaced by libc `abs`. | Same as V11: no name mangling. The declaration matches libc's, so the libc version (or a builtin) wins. |
| V15 | miscompile | C | fixed (both backends) | `func size(a:array<int>):int { return len(a) }` ⏎ `func main():int { std.io.println(size([4, 5, 6])); return 0 }` | C prints `-1`; the VM prints `3` (correct). | Arrays are bare pointers in C, and `omni_len` is called with length `-1` for parameters (`c_generator.go:1263-1268`, marked TODO). |
| V16 | miscompile | C (VM: V04) | fixed (both backends); `c == '7'` is true and `"c=" + c` gives `c=7` | `func main():int { let c:char = std.string.char_at("a7", 1); std.io.println(c == '7'); std.io.println("c=" + c); return 0 }` | Prints `false` and `c=<struct>`. Expected: `true` and `c=7`. `char` cannot be used for anything on C. | Char constants are not emitted (`// TODO: Handle const type char`, `c_generator.go:999`), so the comparison uses uninitialised `omni_struct_t*` values. String conversion falls into the "struct" branch (`c_generator.go:4171-4178`). |
| V17 | miscompile | C | fixed (both backends); prints `caught boom` | Same as V07 | Prints `Exception: boom`, `1`, `after`. Expected: `caught boom`. Execution continues after `throw` with the function's fall-through value, and the `catch` block never runs. | `case "throw"` only emits a `printf` (`c_generator.go:1135-1142`). |
| V18 | miscompile | C | fixed (both backends) (also with `import std.os as os`) | `func main():int { let s:string = std.os.read_file("in.txt"); std.io.println(s); return 0 }` | Prints `<unknown>`. Expected: the file contents (the VM is correct). `write_file`'s bool also prints `<unknown>`. With `import std.os as os`, compilation fails instead (`cannot assign void to string`). | On C, std calls get return types from name heuristics (`internal/types/checker/checker.go:1043-1052`, `1212-1256`), and `os.*` defaults to `void`. `emitPrint` turns void or unknown types into the literal `"<unknown>"` (`c_generator.go:4205-4213`). The workaround is to pass the value through a `func(s:string):string`. |
| V19 | miscompile | VM | fixed (both backends); `encode_base64` gives `Zm9v`, `count_occurrences` gives 2, and `std.collections` set/get/has/size work | `func main():int { std.io.println(std.string.encode_base64("foo")); return 0 }` | VM prints an empty line. Expected: `Zm9v` (C is correct). `std.string.count_occurrences("a a", "a")` returns `0` the same way, and `std.collections.set/get` are no-ops returning 0. | The VM executes the placeholder bodies in `std/*.omni` (`return ""`, `return 0`) for functions it has no intrinsic for, with no warning. |
| V20 | miscompile | VM | fixed (both backends) | `func main():int { std.io.println("a\nb"); std.io.println("say \"hi\""); return 0 }` | VM prints `a\nb` and `say \"hi\`. Expected (as on C): `a`, `b` on two lines, then `say "hi"`. A double quote cannot be written at all on the VM. | `literalResult` does `strings.Trim(op.Literal, "\"")` on the raw lexeme (`vm.go:2724`). There is no unescaping, and the escaped closing quote is trimmed as well. |
| V21 | miscompile (known bug, new trigger) | C (VM by luck) | fixed (both backends) | `func main():int { var n:int = 0; var i:int = 0; while i < 5 { if i == 3 { break }; n = n + i; i = i + 1 }; std.io.println(n); return 0 }` | C prints a garbage value (for example `1809377872`). Expected: `3`. If the `break` fires on the first iteration, the VM prints `<nil>`. No assignment inside an `if` is involved. | MIR rebinding bug: the loop exit reads the SSA id of `n = ...` (`%15`), which the C generator never assigns. |
| V22 | miscompile (known bug, new trigger) | VM | fixed (both backends) | `func count(n:int):int { var t:int = 0; var i:int = 0; while i < n { t = t + i; i = i + 1 }; return t }` ⏎ `func main():int { std.io.println(count(0)); return 0 }` | VM prints `<nil>`, and string variables crash with `interface conversion: interface {} is nil`. Expected: `0` (C is correct). Any loop that runs zero times leaves its variables nil. | Same rebinding bug: after the loop, `t` is read through the `assign` result id, which is only set if the body ran. |
| V23 | missing feature | both | fixed (both backends); `K.B`, `k == K.A` and enum-typed fields work | `enum K {` ⏎ `A` ⏎ `B` ⏎ `}` ⏎ `func main():int { let k:K = K.B; return 0 }` | `undefined identifier "K"`. Expected: compiles. Enums can be declared but none of their members can be referenced. | The checker registers enum types (`checker.go:337`) but not the enum name as a value or namespace. |
| V24 | missing feature | both | still open (same error on both backends) | `func w(x:int):string { match x {` ⏎ `0 => "zero"` ⏎ `_ => "other"` ⏎ `} }` ⏎ `func main():int { std.io.println(w(0)); return 0 }` | `[syntax] unexpected token FAT_ARROW`. The language tour documents `match`. | Not implemented in the parser. |
| V25 | missing feature | both | fixed (both backends) after re-verification: `{}` takes the declared map type in `let`/`var`, assignment, `return` and `=>` bodies (corpus `empty_map_literal`) | `func main():int { var m:map<string,int> = {}; return 0 }` | `cannot assign <empty_map> to map<string, int>`. The tour shows `let empty_map:map<int,string> = {}`. | No contextual typing of the `<empty_map>` literal. |
| V26 | missing feature | both | partially fixed (both backends): `a = std.array.append(a, x)` grows arrays, including from a literal. Still open: `a + [x]` is rejected; there is no runtime-size allocation; `arr.append` through an import alias fails (V28); growing from `[]` now works (V36 fixed) | `func main():int { var a:array<int> = [1, 2]; a = a + [3]; return 0 }` | `operator + requires numeric or string operands`. There is no way to grow an array or allocate one of runtime size: no `append`/`push`, and `std.array.append` and friends are stubs (`std/array/array.omni` header). The std's own `split` uses `result + [x]`. | Arrays are fixed-size literals. |
| V27 | missing feature | both | fixed (both backends); `(int)c`, `(char)n`, `println(c)` and `"x" + c` work | `func main():int { let c:char = 'a'; let n:int = (int)c; return 0 }` | `cannot cast char to int`. There is no char↔int or char→string conversion, and `println(c)` is rejected. Character-level code has to use `substring(s, i, i+1)` and `index_of` lookup tables. | `canCastBetweenTypes` allows numeric↔numeric only, and `char` is not numeric (`checker.go:2515`). |
| V28 | missing feature | both | still open (same error on both backends). It now also blocks `import std.array as arr` ⏎ `a = arr.append(a, 3)` ("expects array<T>, got array<int>"); the fully qualified `std.array.append` works | `func first<T>(a:array<T>):T { return a[0] }` ⏎ `func main():int { std.io.println(first([7, 8])); return 0 }` | `argument 1 expects array<T>, got []<int>`. Generic parameters of the form `array<T>` never unify, which also makes `std.array.*` unusable. | Generic inference does not look inside `array<…>`, and literals are typed `[]<int>`. |
| V29 | missing feature | both | fixed (both backends); multi-line `"""` strings work | `func main():int { let s:string = """a` ⏎ `b"""; std.io.println(s); return 0 }` | `unterminated string literal`. The tour documents multi-line `"""` strings. | Not supported by the lexer. |
| V30 | diagnostic | C vs VM | fixed (both backends); both backends accept the repro and agree on errors | `import std.string as str` ⏎ `func main():int { let c:char = str.char_at("ab", 0); return 0 }` | C: `cannot assign string to char`. VM: accepted. The two backends type-check the same program differently. Also, `arr.append(...)` gives `module arr has no function "append"` on C but a generic-mismatch error on the VM. | On C, aliased std calls are typed by name heuristics (`checker.go:1233-1256`: every `string.*` function except a few is assumed to return `string`). The VM loads the real std signatures (`compiler.go:230`). |
| V31 | diagnostic | both | docs fixed (tour now uses interpolation; `int + string` stays a type error by design); was: still rejected on both backends, and the tour (`docs/spec/language-tour.md:599`) still documents it | `func main():int { let n:int = 3; std.io.println(n + " items"); return 0 }` | `string concatenation requires a string on the left-hand side`. The tour says `count + " items found"` works. The workaround is `"" + n + ...`. | Doc/implementation mismatch. |
| V32 | diagnostic | both | docs fixed (tour and quick reference use `len(xs)` / `xs.len()`); was: still rejected on both backends, and the tour (`language-tour.md:493`) still uses `.length` | `func main():int { let a:array<int> = [1, 2]; std.io.println(a.length); return 0 }` | `array type array<int> has no method "length"` (hint: `len`). The tour uses `numbers.length` throughout. | Doc/implementation mismatch. |
| V33 | ergonomics | VM | fixed (both backends); omnir exits 3 and no longer prints the value (C no longer prints `OmniLang program result`) | `func main():int { return 3 }` | `omnir` exits with status 0 (C exits 3). Scripts cannot detect a failing program; json's `return 1` path exits 0. | `runner.Run` prints the result but never uses it as the exit code. |
| V34 | ergonomics | VM tooling | still open: an `omnir` infinite loop survives `perl -e 'alarm 3; exec ...'` and had to be killed with SIGTERM | any infinite loop under `perl -e 'alarm N; exec ...'` | `omnir` is not killed by SIGALRM (the Go runtime catches it), so the usual alarm-based timeouts do not work. `run_all.sh` uses fork + `kill -9`. | Go signal handling. |
| V35 | miscompile (new) | both | fixed (both backends) after re-verification: std calls take the checker's concrete result type (`array<string>` for `split`), so ranges iterate every element with the right element type, directly over the call or through a variable (corpus `range_std_call`) | `func main():int { let words:array<string> = std.string.split("b a b", " "); for w in words { std.io.println(w) }; return 0 }` | C: the generated C fails to compile (`assigning to 'int32_t' from 'const char *'`; the loop variable is declared `int`). VM: prints only `b`. Expected: `b`, `a`, `b`. An index loop over the same array is correct on both, as are `for` loops over parameters, user-function results and literals. | The MIR for the loop has a constant trip count of 1 and `index.int`, i.e. the `default:` (non-array) branch of `lowerRangeFor` (`internal/mir/builder/builder.go:696-700`). The iterable's type for a std-call result is apparently not seen as `array<…>` there (`builder.go:678`), even though the call itself is typed `call.array<string>`. |
| V36 | miscompile (new) | C | fixed (both backends) after re-verification: `[]` takes the declared array type in `let`/`var`, assignment and `return`; a range over a reassigned `var` no longer uses the length of its initial literal (was 0 iterations) (corpus `empty_array_literal`) | `func main():int { var a:array<string> = []; a = std.array.append(a, "y"); std.io.println(a[0]); return 0 }` | C prints `<unknown>`; the VM prints `y` (correct). Elements of an array that started as `[]` print as `<unknown>`, in concatenation as well. Starting from `["x"]` works. | The empty literal is lowered as `array.init.array<<infer>>`, ignoring the declared `array<string>`, so `index` results are typed `<infer>` and the C print path emits the `"<unknown>"` placeholder (`c_generator.go`, `emitPrint` fallback). |

## Known issues hit (were being fixed elsewhere at the time)

| Known issue | Where it was hit | Effect without workaround | Status (main @ 7bb5a11) |
|---|---|---|---|
| MIR rebinding: variable assigned in `if`/`else` and read later | calc, codec, wordfreq, sorting (`partition`), bank (counters) | sorting's partition read an uninitialised temporary on C (`v13`), and `swap` died with SIGBUS. On the VM the value is `<nil>`. New triggers: V21 (`break`) and V22 (zero-iteration loop). | fixed (both backends): the if/else repro prints `1 2 6 5` on both; V21 and V22 also fixed |
| `var b = a` aliasing | codec (`run_length`), sorting (`merge`), wordfreq | codec looped forever on the VM (the loop moved `i` together with `j`). merge's copy-back never ran on C. Workaround: `var j:int = i + 0`. | fixed (both backends): `var b = a; b = b + 10` leaves `a` at 1 |
| `&&`/`\|\|` not short-circuit | sorting (`j >= 0 && a[j] > key`) | Reads `a[-1]` (C has no bounds check). Fixed with a guard helper. | fixed (both backends): the right operand is not evaluated |
| Struct field assignment unsupported in VM | calc (Parser struct), sorting (Stack/Queue), bank | `unsupported instruction "member.assign"`. | fixed: `member.assign` works on the VM |
| Structs have reference semantics in C | sorting, bank | The projects depend on it: `s.top = s.top + 1` inside a function updates the caller's struct. | no longer applicable: structs are values on both backends (ADR-004). `var b = a; b.v = 2` leaves `a.v == 1`, and a struct passed to a function is copied. Array elements are shared, so `a[i].f = x` updates the array |
| Top-level `let` fails in MIR builder | bank (transaction-kind constants) | `mir builder: undefined identifier "LIMIT"`. Constants became functions. | fixed (both backends): `let LIMIT:int = 3` at top level works |

## Suggested priorities (remaining open items, main @ 7bb5a11)

1. ~~V35~~, ~~V36~~, ~~V25~~: fixed after re-verification (see the table).
   wordfreq's string-based counting workaround is no longer required (not yet removed).
2. The rest of **V26** (`a + [x]`, runtime-size allocation).
3. **V28** (generic `array<T>` parameters, which also breaks `std.array.*`
   through an import alias).
4. **V24** (`match`).
5. **V31/V32**. Either implement `int + string` and `.length`, or correct the
   language tour.
6. **V34** (omnir ignores SIGALRM). Tooling only.
