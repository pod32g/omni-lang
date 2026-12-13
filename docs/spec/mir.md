# OmniLang MIR

This document describes the mid-level IR (MIR) **as it is actually produced**
by `omni/internal/mir/builder` and consumed by the VM (`internal/vm`) and the C
backend (`internal/backend/c`). It is derived from the code, not from intent;
places where the behaviour is questionable or under-specified are marked
**Ambiguity** or **Limitation**.

Source files: data structures `internal/mir/mir.go`, textual form
`internal/mir/printer`, verifier `internal/passes/verify.go`, optimisation
passes `internal/passes/{constfold,cfgopt,passes}.go`.

## 1. Data model

```
Module      { Structs []Struct; Globals []Global; Functions []*Function }
Struct      { Name string; TypeParams []string; Fields []StructField{Name, Type} }
Global      { Name, Type string; Mutable bool; Init string }
Function    { Name, ReturnType string; Params []Param; Blocks []*BasicBlock; Extern bool }
Param       { Name, Type string; ID ValueID }
BasicBlock  { Name string; Instructions []Instruction; Terminator Terminator }
Instruction { ID ValueID; Op, Type string; Operands []Operand }
Terminator  { Op string; Operands []Operand }
Operand     { Kind (Value|Literal); Value ValueID; Literal, Type string }
```

* Types and ops are plain strings. A type has one **canonical** spelling
  (`types.Canonical`): `int`, `array<int>`, `map<string,int>`, `Pair<int,string>`
  with no space after the commas, `(int, int) -> int`, `*int`,
  `Promise<int>`, `void`. Two types are the same if their spellings are. Type
  aliases are replaced by what they stand for, an enum by `int`, `T?` by `T`,
  and structs of imported modules have their qualified name
  (`std.time.Duration`). Only `internal/types/typestring.go` takes type strings
  apart. `<infer>` stands for a type that the builder could not determine; the
  hosted C backend rejects it, and any other type that it has no C type for.
* `ValueID`s are per-function integers. Parameters get `0..n-1`; instructions
  get IDs from a per-function counter in allocation order, which is **not**
  necessarily textual order (a call's ID is allocated before its arguments are
  lowered, so `%4 = call ...` can follow `%6 = strcat ...`). IDs are names only.
* The entry block is `Blocks[0]` and is named `entry`. Other block names are
  `<kind>_<n>` with a per-function counter (`then_0`, `merge_1`,
  `while_header_2`, `loop_post_5`, `range_loop_latch_7`, `unreachable_9`, ...).
  Backends do not interpret block names except that the C backend does not
  emit a label for `entry`.
* `Extern` functions (C-ABI declarations) have no blocks and are skipped by all
  passes; calls to them are ordinary side-effecting calls.

Textual form (printer): struct declarations first
(`struct Pair { a:long, b:long }`, fields in declaration order), then globals, as
`global var @counter:int = 0` (`let` for immutable, `<zero>` when Init is
empty); then `%id = op.type operands`, value operands as `%n`,
literals as `lit:type` (or bare `lit` when untyped), e.g.
`%3 = cmp.lt.bool %2, %0`, `ret %16`, `cbr %7, then_3, merge_4`.

## 2. Terminators

| op    | operands                              | meaning |
|-------|---------------------------------------|---------|
| `ret` | none, or one value/literal            | return; a value iff the function is non-void |
| `br`  | one literal block name                | unconditional jump |
| `cbr` | condition (value, or literal `true`/`false`), then-block, else-block | conditional jump |
| `throw` | one `string` value | raise an exception (§5b) |

Every block has exactly one terminator (the `Terminator` field). `throw %v`
is a terminator too (§5b).

## 3. Values, registers and mutable variables

MIR is SSA **except for registers**. This is the most important fact for
anyone writing a pass.

* A value is defined exactly once, by a parameter or an instruction.
* A *register* is a value that is the target (operand 0) of at least one
  `assign`. `%r = <def>` initialises the register; `%a = assign %r, %v`
  overwrites it with `%v`. Every read of `%r` (anywhere) observes the most
  recent write on the executed path. Registers implement mutable variables
  (`var`, `:=`, parameters assigned in the body, loop counters).
* The result `%a` of an `assign` is never read by builder output. Backends
  treat it as an alias of the register (the C backend maps it to the register's
  C variable; the VM stores the value in both).
* There are no phis in builder output: loops and merges need none because a
  variable always lives in its single register. `phi` exists in the op table
  and the verifier (pairs of `value, block`), but the VM's `phi` ignores the
  incoming edge and returns the first value. **Ambiguity:** `phi` is not
  usable by passes until the VM implements it; none of our passes create one.

### Builder rules (since the fixes in this branch)

1. Declaring a variable binds its name to the register/value of the
   initialiser.
2. `x = e`, `x++`, `x--` emit `assign %x_reg, %e` and **keep** the name bound
   to `%x_reg`. (Previously the name was re-bound to the assign's result; that
   value only exists on the path through the assign, so reads after an `if`,
   after a loop, or in a sibling branch read an undefined value: the VM
   printed `<nil>`, the C backend read an uninitialised variable.)
3. When a declaration's initialiser is a value already owned by another
   variable or parameter and either side is mutable (`var b = a`,
   `let t = a` with `a` mutable, `var n = param`), the builder inserts a copy
   `%c = cast.T %a` (identity cast, T scalar) so the two variables get distinct
   registers. Struct values are copied too, whenever they are shared (see
   §5.7). **Limitation:** arrays, maps and function values are not copied;
   they are reference values and the C backend keys per-register metadata
   (e.g. array lengths) on the value ID, so `var ys = xs; ys = other` still
   overwrites `xs`'s register.
4. Scopes (blocks, `if` branches, loop bodies) save and restore the name→value
   environment, so shadowing declarations do not leak out of their scope.

Consequence for invariants: the definition of a register dominates every read
and every `assign` of it, so registers satisfy the same dominance rule as
ordinary values (§7); no verifier exception is needed.

Consequence for optimisation: a register's *contents* are not its defining
value. No pass may propagate a register's definition into its uses (§8).

## 4. Instructions emitted by the builder

Operand conventions: "v" = value operand, "lit" = literal operand. Result type
is the instruction's `Type`.

| op | operands | notes |
|----|----------|-------|
| `const` | 1 lit (with type) | literals: decimal/`0x`/`0b` ints, floats, `true`/`false`, quoted strings and chars, `null` |
| `add` `sub` `mul` `div` `mod` | 2 v (or lit) | result type = left operand type |
| `bitand` `bitor` `bitxor` `lshift` `rshift` | 2 | |
| `cmp.eq` `cmp.neq` `cmp.lt` `cmp.lte` `cmp.gt` `cmp.gte` | 2 | result `bool` |
| `and` `or` | 2 | non-short-circuit boolean ops on two evaluated operands; **no longer emitted** for `&&`/`||` (see §5), kept for compatibility |
| `neg` `not` `bitnot` | 1 | unary `-` `!` `~` |
| `strcat` | 2 | `+` when either side is `string`; also string interpolation |
| `cast` | 1 | `(T) e`; also the identity copy of §3 rule 3 |
| `assign` | v register, v/lit value | §3 |
| `call` | lit callee, args... | direct call by (possibly qualified) name; `std.*` names are runtime intrinsics. `len` is the builtin for arrays, maps and strings. `new T` lowers to `call omni.malloc` of its `sizeof` + `cast *T`; `delete p` to `call omni.free, p` |
| `func.ref` | lit function name | function value; lambdas become module functions `lambda_<n>` |
| `func.call` | v callee, args..., captured... | call through a function value; type = its result type |
| `struct.init` | lit type, (lit field, v value)* | |
| `member` | v struct, lit field | type = the field's declared type (generic arguments substituted); `int` only when the struct is unknown to the builder (e.g. structs of modules that were not merged) |
| `member.assign` | v struct, lit field, v value | store into the field of the struct held in the register; type = the field's declared type |
| `array.init` | v elements... | |
| `map.init` | (v key, v value)* | |
| `index` | v array/map, v index/key | a missing key gives the zero value, or a panic (semantics.md 5c) |
| `index.assign` | v array/map, v index, v value | in-place element store; adds a missing key |
| `await` | v promise | result type = `T` of `Promise<T>` |
| `global.load` | lit global name | reads a module global; printed `global.load.int @name`; type = the global's type |
| `global.store` | lit global name, v value | writes a `var` global; no result (`ID` = invalid); printed `global.store.int @name, %v` |

Accepted by the verifier and backends but never emitted by the builder: `phi`,
`call.int`, `call.void`, `call.string`, `call.bool`. Unsupported binary
operators are lowered to `op.<tok>`, which the verifier rejects.

## 5. Lowering of constructs

1. **if/else**: `cbr cond, then_N, else_M|merge_K`; branches that fall through
   `br merge_K`. If both branches terminate, code after the `if` is not lowered.
2. **while**: `br while_header`; header evaluates the condition and
   `cbr while_body, while_exit`; body ends `br while_header`.
   `continue` → header, `break` → exit.
3. **classic for** (`for init; cond; post`): init in the current block,
   `loop_header` (cond), `loop_body`, `loop_post` (post statement, then
   `br loop_header`), `loop_exit`. `continue` → `loop_post` (it used to target
   the header and skip the post statement, which looped forever).
4. **range for** (`for x in arr`): index register `%i = const 0`, length
   constant, `range_loop_header` (`cmp.lt %i, len`), `range_loop_body`
   (`%x = index arr, %i`), `range_loop_latch` (`assign %i, %i+1`),
   `range_loop_exit`. `continue` → latch, `break` → exit. The length is a
   `const` (the operand count) when the iterable is an `array.init` in the same
   block, otherwise `%len = call.int len, %arr`; it is read once, before the
   loop. The checker rejects iterables that are not arrays.
5. **`&&` / `||`** short-circuit via control flow, with a result register:

   ```
   %l = <a>
   %r = const.bool false          ; true for ||
   cbr %l, and_rhs_N, and_end_M   ; || : cbr %l, or_end_M, or_rhs_N
   and_rhs_N: %v = <b>; %_ = assign.bool %r, %v; br and_end_M
   and_end_M: ... reads %r
   ```

   So `b != 0 && a / b > 1` never divides by zero and `false && f()` never
   calls `f`. Conditions can therefore span several blocks; statement
   lowering always puts the branch on the *current* block (the `while`
   lowering used to hard-code the header block).
6. **break/continue** end the current block and open a fresh `unreachable_N`
   block for any dead statements that follow (removed at O1+).
7. **structs/arrays/maps**: created by `*.init`; stores are `member.assign` /
   `index.assign` and never re-bind names. `Module.Structs` lists every
   declared struct (including those merged from imports, under their
   qualified names); the builder resolves a struct type written inside an
   imported module (`Duration`) to its qualified declaration
   (`std.time.Duration`) to type `member` ops. Structs are **values** in MIR
   (ADR-004): binding a struct that another variable holds inserts a copy
   (`cast.T`, as for scalars, even for `let` because fields are assignable),
   and a nested store `a.b.c = v` is lowered as `%t = member %a, b;
   member.assign %t, c, v; member.assign %a, b, %t` so the update is not lost
   in the copy. The VM, where a struct is a reference, stores the same
   reference back, which is harmless; both C backends have struct values. The same goes for structs in arrays and maps:
   `m[k].f = v` is `index`, `member.assign`, `index.assign`.
8. **closures**: `|a| body` becomes a function `lambda_<n>` (module-unique)
   whose parameters are the lambda parameters followed by one
   `_captured_<name>` parameter, with its own type, per captured variable. The
   enclosing function gets `%f = func.ref lambda_<n>`. A call through the `let`
   variable bound to the lambda appends the registers of the captured
   variables, so the lambda sees their values at the time of the call. There is
   no other way to pass them: the builder rejects any other use of a lambda that
   captures something (`checkCaptures`).
9. **async/await**: an `async` function's `ReturnType` is `Promise<T>`, but its
   `ret` carries a `T`; backends wrap it. `await p` is an instruction.
   **Limitation:** `async` functions without an explicit `return` fail to
   build ("missing return").
10. **try/catch/finally/throw**: see §5b.
11. **imports**: imported/std functions are merged into the module under
    qualified names. Import merging can append the same declaration several
    times; the builder lowers a name once if the bodies are identical and
    reports an error otherwise.

## 5b. Exceptions

Semantics: docs/spec/semantics.md section 6a. MIR uses a dynamic handler
stack per activation:

| op | operands | meaning |
|----|----------|---------|
| `try.push` | lit handler block | register a handler; must be the **last instruction of its block** |
| `try.pop` | — | unregister the innermost handler of this activation |
| `%e = catch.value` | — | first instruction of every handler block: the message (`string`) |
| `throw %v` | v string | **terminator**: unwind to the innermost registered handler (in this function or a caller), popping it, or panic `uncaught exception` |

`try { B } catch (e) { C } finally { F }` lowers to

```
  try.push catch_1; br try_body
try_body: B; try.pop; F; br try_end
catch_1: %e = catch.value
  try.push finally_rethrow_2; br body
body: C; try.pop; F; br try_end
finally_rethrow_2: %e2 = catch.value; F; throw %e2
try_end:
```

Without `catch`, the handler runs `F` and rethrows. `return`, `break` and
`continue` inside a region pop the handlers and lower the `finally` blocks of
every region they leave (innermost first) before the jump, so `finally` is
**duplicated** on each exit path. A `return` value is copied before the
`finally` code runs. In functions with try statements, assigned parameters
get a local copy (the C backend keeps locals volatile, but not parameters).

Verifier rules (`verifyHandlers`, `verifyHandlerDepth`):

* `try.push` is last in its block and names a block starting with
  `catch.value`; `catch.value` appears only there. The CFG has an edge from
  the push block to the handler, so values used in a handler must dominate
  the push, which is exactly what can be live when an exception arrives.
* The number of active handlers is the same on every path into a block,
  never negative, and zero at `ret`. A handler block is entered with the
  depth before its push (the runtime pops the handler).
* Passes keep the structure: block merging never appends to a block ending
  in `try.push`; handlers stay reachable through the push edge; `try.*`,
  `catch.value` and `throw` are never folded or removed.

Backends: the VM keeps a handler list per activation in `machine.run`; a
throw (or an `ExceptionError` returned by a callee) jumps to the innermost
handler or returns the `ExceptionError`, which `vm.Execute` turns into the
uncaught panic. The hosted C backend calls `setjmp` on a per-handler
`jmp_buf` before `omni_try_push`, `omni_throw` `longjmp`s to the innermost
one (runtime: thread-local handler stack, `omni_rt.c`), and all locals of a
function containing `try` are declared `volatile` (C11 7.13.2.1). The
freestanding emitter rejects these ops.

## 5c. Typed pointers

Semantics: docs/spec/semantics.md section 5b. Pointer values have type `*T`
(a string, like every MIR type). Address computations are pure; loads and
stores are memory operations:

| op | operands | meaning |
|----|----------|---------|
| `%v = ptr.load.T %p` | p: `*T` | load a `T` |
| `ptr.store.T %p, %v` | p: `*T`, v: `T` | store; no result |
| `%q = ptr.add.*T %p, %n` | p: `*T`, n: `int`/`long` | `p + n*sizeof(T)` (C pointer arithmetic) |
| `%q = ptr.field.*F %p, f` | p: `*S`, lit field | address of field `f` (type `F`) of the struct `S` at `p` |
| `%q = global.addr.*T @g` | lit global | address of the mutable global `g:T` |
| `%n = sizeof.long T` | lit type | size of `T` in bytes (C layout) |

Lowering: `*p` → `ptr.load`; `*p = v` → `ptr.store`; `p[i]` →
`ptr.add` + load/store; `p - n` → `neg` + `ptr.add`; `p.f` on a struct
pointer → `ptr.field` + load/store; `&g` → `global.addr`; `&p[i]` / `&p.f`
→ the address computation without the access. Chains are lowered as places
(`lowerLvalue`): `p.a.b = v` is `ptr.field a`, `ptr.field b`, `ptr.store`;
`p.next.v = x` loads `p.next` (a pointer-typed field) and stores through it;
every subexpression is evaluated once, target before value. `x.f++` through
memory is load/add/store. Casts between integers and pointers and between
pointer types stay `cast` (`cast.*T %n`, `cast.long %p`); null is
`cast.*T` of `0`. `new T` is `sizeof` + `call omni.malloc` + `cast`
(the dot keeps the name apart from a function `malloc` of the program). Pointer
globals have an integer `Init` (the address).

Verifier (`verifyPointerOps`, run per function with the module's structs):
`ptr.load`/`ptr.store`/`ptr.add`/`ptr.field` require a pointer operand whose
pointee matches the instruction type as in the table; `ptr.store` has no
result; the `ptr.add` offset is an `int` or `long` value; `ptr.field` names a
field of a declared struct and has type `*F`; `global.addr` names a `var`
global and has type `*T`; `sizeof` has type `long`.

Optimisation: `ptr.add`, `ptr.field`, `global.addr` and `sizeof` are pure
(DCE removes them when unused). `ptr.load` is not (it may fault), and
`ptr.store` is a side effect; neither is folded, merged or reordered by the
MIR passes. The backends emit plain C (`*p`, `*p = v`, `p + n`, `&p->f`,
`&omni_g_g`, `(int64_t)sizeof(T)`), so the C compiler applies its usual
(non-volatile) optimisations. The VM rejects modules containing these ops or
pointer-typed globals before executing (`vm.checkSupported`).

## 5a. Global variables

Top-level `let` / `var` declarations become `Module.Globals` (they used to be
ignored, so any use failed with "assignment to undefined variable").

* **Initialisers must be constant expressions**, checked by the builder with a
  positioned error ("initializer of global let X: must be a constant
  expression ..."): an int/long/byte, bool, float/double or string literal;
  unary minus on a numeric literal; a cast of one of those to a numeric type
  (`(long)-7`, `(float)3`). An integer literal may initialise a float global.
  `Init` holds the value as a const literal of the global's type (integers in
  decimal, e.g. `0x10` → `16`, `(float)3` → `3.0`). Allowed types: int, long,
  byte, bool, float, double, string, and pointers initialised with a cast of
  an integer literal (`(*Node)0`; `Init` is the address in decimal). Because initialisers are constants there
  is no initialisation order or static-constructor code.
* **Access**: an identifier not bound in the function's scope that names a
  global lowers to `global.load`; assignment and `++`/`--` lower to
  load/compute/`global.store`. Locals and parameters shadow globals. Storing
  to a `let` global is rejected by the checker ("cannot assign to immutable
  variable") and again by the builder and verifier.
* **Optimisation**: loads and stores are treated as side-effecting. They are
  never folded, propagated or removed (another function may have stored to the
  global, and calls are opaque).
* **Backends**: the VM keeps one global store per `Execute` (shared by async
  goroutines, mutex-protected), initialised from `Init` or the type's zero
  value. The freestanding emitter (`internal/backend/cfree`) emits
  `static [const] T omni_g_<name> = <init>;` (strings as
  `static const char* [const]`); the `omni_g_` prefix is reserved, so globals
  cannot clash with function symbols, and they are not exported. The hosted C
  backend (`internal/backend/c`) uses the same mapping. JSON output gains an optional
  `globals` array.

## 6. Types

Operand `Type` fields are copied from the producer. They are best-effort:
calls to std functions get result types from name-based heuristics, function
values and lambda parameters default to `int`, and `<infer>` appears where
nothing is known. Passes must not rely on types except where noted (constant
folding only folds operands whose `const` types match the instruction).

## 7. Invariants (enforced by `passes.Verify`)

Run on every compile after building (`compiler.Compile`, `runner.Execute`) and
after every optimisation pass (re-verifying each function the pass changed).
For each non-extern function:

1. non-empty name; function names unique in the module;
2. at least one block; block names non-empty and unique; entry = `Blocks[0]`;
3. every block has a terminator with a known op (`ret`/`br`/`cbr`), the right
   operand count, existing branch targets; a literal `cbr` condition is
   `true` or `false`;
4. `ret` carries exactly one operand iff `ReturnType != "void"`;
5. every instruction op is in the op table with its operand shape (fixed
   counts, literal callee/field/type positions, pair structure);
6. every `ValueID` is defined exactly once (params + instruction results) and
   every value operand refers to a defined value;
7. **dominance**: in reachable blocks, a use in the same block as its
   definition comes after it, otherwise the defining block dominates the
   using block (dominators: Cooper–Harvey–Kennedy iterative algorithm over
   reverse post-order). Uses in unreachable blocks only need to be defined;
8. struct declarations have unique names and unique, typed fields;
9. globals have unique names, a type and an initialiser that parses as a
   literal of that type; `global.load`/`global.store` name an existing global,
   carry its exact type, and stores only target `var` globals;
10. phis come first in their block, have `(value, block)` pairs, list each
   predecessor exactly once and nothing else, and each incoming value
   dominates the end of its predecessor;
11. exception handlers are well formed (section 5b);
12. pointer operations are well typed (section 5c).

Extern functions must have no blocks.

## 8. Optimisation levels and passes

| level | MIR passes |
|-------|-----------|
| `O0` (default for `omnic`; `omnir` without `-O`) | none (verification only) |
| `O1`, `O2`, `O3`, `Os`, `Oz` | constfold → branchfold → unreachable → jumpthread → dce, iterated to a fixed point (≤ 8 rounds) |

`omnic -O Ox` selects both the MIR level and the C compiler's level.
`omnir -O Ox` optimises the MIR run by the VM (and, with `-b c`, both MIR and
C). `omnir -b c` without `-O` still passes `-O2` to the C compiler but leaves
the MIR unoptimised (`Config.MIROptLevel`).

Correctness arguments (full versions are in the code comments):

* **constfold** (`constfold.go`): replaces an instruction whose operands are
  all constants by `const` with the same ID, in place; uses are not rewritten.
  A value counts as constant only if it is a typed literal or a non-register
  value defined by `const` — by §3 and the dominance invariant every use of a
  non-register value sees its unique definition. Registers are never treated
  as constants: folding a `var i = 0` loop counter's reads to 0 is exactly the
  "loop variable issue" the old folder was disabled for. (The old folder had
  since gained a "skip assign targets" check; what remained wrong was the
  builder's re-binding of variables to assign results (§3), which made loop
  variables read undefined values on some paths, plus 64-bit non-wrapping
  `int` arithmetic and folding `and`/`or` on integers.) Semantics: int 32-bit,
  long 64-bit two's complement wrapping, byte unsigned 8-bit; `/` `%`
  truncate toward zero; `MIN / -1 = MIN`, `MIN % -1 = 0`; division/modulo by
  zero never folded (run-time panic); shifts folded only for counts in
  `[0, width)`; floats are binary64, folded only for `+ - * /`, negation and
  comparisons with finite results, rendered with a shortest round-trip
  literal that always contains `.` or an exponent. Only `int`, `bool`,
  `float`/`double` results are materialised (the C backend has no `const`
  case for `long`/`byte`). Mixed-type or untyped operands are not folded.
* **branchfold** (`FoldBranches`): `cbr` on a constant (literal or non-register
  `const.bool`) becomes `br` to the taken side; `cbr c, X, X` becomes `br X`.
  The branch always goes that way, and the condition has no side effects.
* **unreachable** (`RemoveUnreachableBlocks`): deletes blocks not reachable
  from entry and their phi inputs. They never execute, and by dominance no
  reachable code uses their values.
* **jumpthread** (`SimplifyJumps`): (1) a non-entry block with no instructions
  ending in `br C` is bypassed (branches to it go to `C`; requires `C` has no
  phis; cycles of empty blocks are preserved); (2) `A: br B` where `A` is
  `B`'s only predecessor, `B` is not entry, has no phis and comes after `A` in
  block order, is merged into `A`. Executing an empty forwarding block has no
  effect; in (2) every execution of `A` continues into `B` and `B` is entered
  from nowhere else, and definitions only move to an earlier textual
  position (the C backend infers types walking blocks in order).
* **dce** (`EliminateDeadCode`): deletes unused results of an explicit
  allow-list of side-effect-free, non-failing ops (`const`, `func.ref`, `phi`,
  `add sub mul`, bitwise and/or/xor, comparisons, `and or not neg bitnot`;
  `div`/`mod` only with a non-zero constant divisor; shifts only with a
  constant count in range). Calls, `assign`, stores, `throw`, `await`,
  `index`, `member`, `cast`, `strcat` and aggregate constructors are never
  removed. A register's definition is used by its `assign`s, so it is never
  removed while a store to it remains.

Not done on purpose: no copy/constant propagation through registers, no CSE,
inlining or loop optimisation.

## 9. Measurements

Corpus: every `.omni` file under `omni/examples`, `omni/tests` and `omni/std`
(338 files) lowered with both the VM's and the C backend's import handling
(the VM path merges all of std into each program): 498 (file, backend) pairs
verify; 178 are rejected by the frontend (negative tests, unsupported
features). Numbers from `go test ./internal/compiler -run TestVerifyCorpus -v`
on an Apple-silicon Mac:

| | instructions | blocks |
|-|-------------:|-------:|
| before (O0) | 257,695 | 123,639 |
| after O2 | 254,946 (−1.1%) | 119,881 (−3.0%) |

| pass | instructions removed | blocks removed | function-changes |
|------|---------------------:|---------------:|-----------------:|
| constfold | 0 (rewrites in place) | 0 | 1,361 |
| branchfold | 0 | 0 | 624 |
| unreachable | 290 | 600 | 544 |
| jumpthread | 0 | 3,158 | 2,151 |
| dce | 2,459 | 0 | 1,643 |

Compile-time cost over the whole corpus: frontend + MIR build ≈ 0.98 s,
module verification ≈ 0.08 s (≈ 8%), O2 pipeline including per-pass
re-verification ≈ 0.38 s (≈ 38% of the frontend; < 1 ms for typical
single-file programs without std).

The gains are small because the builder output contains few foldable
expressions (most constants feed registers or calls) and because the C
compiler re-optimises anyway; the main value of the O1+ pipeline today is
removing dead `unreachable_*` blocks and the extra loop latch/post blocks.

## 10. Validation

See `omni/tests/e2e/mir_opt_test.go`: regression programs for every builder
miscompile fixed here (VM and C, at O0 and O2), and an O0-vs-O2 stdout/exit
comparison on both backends over a curated list of 63 corpus programs plus the
regression programs.

Full-corpus run (all 311 `.omni` files under `examples/` and `tests/`, 10 s
run timeout, stdin `/dev/null`), comparing whole stdout and exit status of the
same backend at `-O O0` and `-O O2`:

* VM (`omnir` vs `omnir -O O2`): 311/311 identical.
* C (`omnic -O O0` vs `omnic -O O2`): 220 programs compile at O0; 218 are
  identical. The 3 differences (`tests/std/std_testing_failures.omni`,
  `tests/std/std_testing_suite.omni`, and `examples/unit_tests_array.omni`
  which segfaults at O0) are undefined behaviour in the generated C (the
  `std.testing` C stubs return uninitialised variables; array helpers read
  garbage): their output already differs between `cc -O0` and `cc -O2` with
  unoptimised MIR, and the only MIR differences are a fold of `1 + 1` and
  jump threading.

Builder fixes versus the previous builder (O0, same corpus): outputs changed
only for programs that were previously wrong (`tests/std/math_gcd.omni` 0→6,
`tests/std/math_lcm.omni` 0→72, `tests/e2e/phi_simple.omni`,
`examples/unit_tests_control_flow.omni` which used to loop forever because
`continue` skipped the `for` post statement).
