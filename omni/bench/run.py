#!/usr/bin/env python3
"""Runtime benchmark harness for OmniLang.

Builds every program in bench/testdata with each available implementation,
checks that all implementations print the same output, then reports the
median / min / standard deviation of wall-clock time over N runs.

    python3 bench/run.py            # N=5
    BENCH_RUNS=10 python3 bench/run.py fib

Implementations: OmniLang C backend (-O O0 and -O O2), OmniLang VM (omnir),
and reference C (clang -O2) and Go versions of the same algorithm.
Compile time (single run) and executable size are reported for the
OmniLang C builds.
"""
import os
import platform
import shutil
import statistics
import subprocess
import sys
import tempfile
import time

HERE = os.path.dirname(os.path.abspath(__file__))
ROOT = os.path.dirname(HERE)
PROGRAMS = os.path.join(HERE, "testdata")
OMNIC = os.path.join(ROOT, "bin", "omnic")
OMNIR = os.path.join(ROOT, "bin", "omnir")
RUNS = int(os.environ.get("BENCH_RUNS", "5"))
TIMEOUT = 300

ENV = dict(os.environ)
ENV["DYLD_LIBRARY_PATH"] = os.path.join(ROOT, "runtime", "posix")
ENV["LD_LIBRARY_PATH"] = ENV["DYLD_LIBRARY_PATH"]


def run(cmd, **kw):
    return subprocess.run(cmd, capture_output=True, text=True, timeout=TIMEOUT, env=ENV, **kw)


def build(name, impl, tmp):
    """Returns (command to run, compile seconds, binary size) or None."""
    src = os.path.join(PROGRAMS, name)
    out = os.path.join(tmp, f"{name}-{impl}")
    if impl.startswith("omni-c"):
        opt = impl.split("-")[-1]
        start = time.perf_counter()
        r = run([OMNIC, "-q", "-O", opt, f"{src}.omni", "-o", out])
        secs = time.perf_counter() - start
        if r.returncode != 0:
            return None, f"compile failed: {r.stderr.strip()[:200]}"
        return ([out], secs, os.path.getsize(out)), None
    if impl == "omni-vm":
        return ([OMNIR, f"{src}.omni"], None, None), None
    if impl == "c-O2":
        cc = shutil.which("clang") or shutil.which("cc")
        if not cc or not os.path.exists(f"{src}.c"):
            return None, "no C compiler or source"
        r = run([cc, "-O2", f"{src}.c", "-o", out])
        return (([out], None, os.path.getsize(out)), None) if r.returncode == 0 else (None, r.stderr[:200])
    if impl == "go":
        if not shutil.which("go") or not os.path.exists(f"{src}.go"):
            return None, "no go or source"
        r = run(["go", "build", "-o", out, f"{src}.go"])
        return (([out], None, os.path.getsize(out)), None) if r.returncode == 0 else (None, r.stderr[:200])
    return None, "unknown implementation"


def stdout_of(cmd):
    r = run(cmd)
    # omnir prints the return value of main after the program output; compare
    # only the program's first line of output.
    lines = r.stdout.strip().splitlines()
    return lines[0] if lines else ""


def main():
    names = sorted({f.rsplit(".", 1)[0] for f in os.listdir(PROGRAMS) if f.endswith(".omni")})
    if len(sys.argv) > 1:
        names = [n for n in names if n in sys.argv[1:]]
    impls = ["omni-c-O0", "omni-c-O2", "omni-vm", "c-O2", "go"]
    print(f"# Runtime benchmarks ({platform.machine()} {platform.system()} {platform.release()}, "
          f"{RUNS} runs, wall clock)\n")
    print("| program | implementation | output | median s | min s | stdev s | compile s | size bytes |")
    print("|---|---|---|---|---|---|---|---|")
    with tempfile.TemporaryDirectory() as tmp:
        for name in names:
            outputs = {}
            for impl in impls:
                built, err = build(name, impl, tmp)
                if built is None:
                    print(f"| {name} | {impl} | n/a ({err}) | | | | | |")
                    continue
                cmd, csecs, size = built
                outputs[impl] = stdout_of(cmd)
                times = []
                for _ in range(RUNS):
                    start = time.perf_counter()
                    run(cmd)
                    times.append(time.perf_counter() - start)
                sd = statistics.stdev(times) if len(times) > 1 else 0.0
                print(f"| {name} | {impl} | {outputs[impl]} | {statistics.median(times):.4f} | {min(times):.4f} | "
                      f"{sd:.4f} | {'' if csecs is None else f'{csecs:.2f}'} | {'' if size is None else size} |")
            if len(set(outputs.values())) > 1:
                print(f"\n**MISMATCH in {name}: {outputs}**\n")


if __name__ == "__main__":
    main()
