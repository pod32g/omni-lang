# Benchmarks

Harness: `omni/bench/run.py` (`BENCH_RUNS=N python3 bench/run.py [program...]`).
Each program in `omni/bench/testdata` has OmniLang, C and Go versions of the
same algorithm. All values stay within `int32`, so overflow semantics do not
differ. The harness checks that every implementation prints the same result
before timing, and reports wall-clock time per process, including startup.

## Environment and limitations

- Apple M4 Pro, macOS 27 (arm64), Apple clang 21, Go 1.26.5. OmniLang C
  output is compiled by the same clang.
- The machine was shared with other work (load average 9–28 during the
  runs), which shows up as high standard deviation in some rows (e.g. collatz
  O0 and VM). Use **min** for comparisons; medians are noisier.
- 5 runs per row. These are micro-benchmarks (recursion, loops, integer
  arithmetic). They say nothing about strings, collections, allocation or I/O,
  where the runtime currently leaks memory and has not been tuned.

## Results (December 2026, after the MIR, semantics and VM work)

| program | implementation | min s | median s | executable bytes |
|---|---|---|---|---|
| fib(32) | OmniLang C backend `-O O2` | 0.0064 | 0.0067 | 131,072 |
| | OmniLang C backend `-O O0` | 0.0240 | 0.0243 | 181,680 |
| | OmniLang VM (`omnir`) | 0.2646 | 0.2660 | — |
| | C (clang -O2) | 0.0063 | 0.0066 | 33,448 |
| | Go | 0.0083 | 0.0094 | 2,492,562 |
| loops (9M calls) | OmniLang C `-O O2` | 0.0302 | 0.0304 | 131,072 |
| | OmniLang VM | 0.9752 | 1.0210 | — |
| | C (clang -O2) | 0.0312 | 0.0316 | 33,432 |
| | Go | 0.0291 | 0.0303 | 2,492,546 |
| collatz (1..99999) | OmniLang C `-O O2` | 0.0142 | 0.0156 | 131,072 |
| | OmniLang VM | 0.6610 | 1.2375 | — |
| | C (clang -O2) | 0.0098 | 0.0108 | 33,440 |
| | Go | 0.0156 | 0.0165 | 2,492,546 |

Observations:

- On these workloads, OmniLang's C backend at `-O2` performs like hand-written
  C. The UB-free wrapping-arithmetic and division helpers inline completely.
  Collatz is about 40% slower than the C reference, because the language's
  `/` and `%` include the zero and `MIN / -1` checks.
- Executables are about 130–180 KB, mostly the statically included runtime;
  the C reference is about 33 KB. Before December 2026 they were 7.9 MB (see
  `docs/AUDIT.md`).
- The VM is now roughly 40× (fib) to 65× (collatz) slower than compiled code,
  down from 300–600×. It is a development and reference backend. The
  remaining cost is mostly boxing integers into interface values.

## History

| program | VM before (Dec 2026 baseline) | VM after decoding + slice frames | factor |
|---|---|---|---|
| fib | 3.12 s | 0.265 s | 11.8× |
| loops | 8.99 s | 1.00 s | 9.0× |
| collatz | 4.46 s* | 0.666 s | 6.7× |

*At the original baseline, collatz did not run correctly on any OmniLang
backend because of a MIR builder miscompilation. The VM "before" figure was
measured after that fix.

## Compiler performance

- Frontend plus MIR plus C generation for a small program: about 10 ms, 18 MB
  peak RSS (`/usr/bin/time -l`).
- Building an executable: about 0.1 s. The runtime object is cached per
  (source hash, compiler, flags) in the user cache directory. It was 0.15–0.6 s
  when `omni_rt.c` was recompiled for every program.
- Whole corpus (examples, tests and std, 498 lowerings): frontend + MIR build
  0.98 s, verification 0.08 s, O2 pipeline 0.38 s (`docs/spec/mir.md` §9).
