#!/usr/bin/env bash
# Memory audit of compiled OmniLang programs with AddressSanitizer and
# LeakSanitizer on Linux (LSan is not available on macOS). See docs/MEMORY.md.
#
#   cd omni && scripts/asan_linux.sh [outdir]
#
# 1. omnic -emit c turns every program of tests/differential/testdata and
#    examples/projects into C (on the host).
# 2. A debian container compiles each with the runtime using
#    clang -fsanitize=address -g and runs it with leak detection on, in the
#    program's directory (projects read their input files from there).
# 3. A summary goes to <outdir>/summary.txt: per-program error/leak counts and
#    the most frequent leak allocation sites.
#
# Needs docker (pulls debian:stable-slim and installs clang the first time).
set -euo pipefail
omni="$(cd "$(dirname "$0")/.." && pwd)"
out="${1:-$(mktemp -d)}"
mkdir -p "$out/c" "$out/reports"
out="$(cd "$out" && pwd)"

(cd "$omni" && go build -o "$out/omnic" ./cmd/omnic)

# name|source|run directory (relative to omni/)
list="$out/programs.txt"
: >"$list"
for f in "$omni"/tests/differential/testdata/*.omni; do
  n="$(basename "$f" .omni)"
  echo "$n|tests/differential/testdata/$n.omni|tests/differential/testdata" >>"$list"
done
for d in "$omni"/examples/projects/*/; do
  p="$(basename "$d")"
  echo "project_$p|examples/projects/$p/$p.omni|examples/projects/$p" >>"$list"
done

while IFS='|' read -r name src dir; do
  if ! (cd "$omni" && "$out/omnic" -emit c "$src" -o "$out/c/$name.c" >/dev/null 2>"$out/c/$name.err"); then
    echo "skip $name (omnic -emit c failed)" >&2
  fi
done <"$list"

docker run --rm -v "$omni:/omni:ro" -v "$out:/out" debian:stable-slim bash -c '
set -u
export DEBIAN_FRONTEND=noninteractive
apt-get update -qq >/dev/null && apt-get install -y -qq clang >/dev/null
export ASAN_OPTIONS=detect_leaks=1:halt_on_error=0:allocator_may_return_null=1
export LSAN_OPTIONS=report_objects=0
while IFS="|" read -r name src dir; do
  [ -f "/out/c/$name.c" ] || continue
  if ! clang -std=c99 -g -O1 -fno-omit-frame-pointer -fsanitize=address -DLINUX \
      -I /omni/runtime -o "/tmp/$name" "/out/c/$name.c" /omni/runtime/omni_rt.c -lm \
      >"/out/reports/$name.build.txt" 2>&1; then
    echo "build-failed" >"/out/reports/$name.status"
    continue
  fi
  (cd "/omni/$dir" && timeout 60 "/tmp/$name" >/dev/null 2>"/out/reports/$name.txt" </dev/null)
  echo "exit $?" >"/out/reports/$name.status"
done </out/programs.txt
'

{
  printf "%-32s %-12s %6s %8s %12s\n" program status errors leaks leaked_bytes
  while IFS='|' read -r name _ _; do
    r="$out/reports/$name.txt"
    st="$(cat "$out/reports/$name.status" 2>/dev/null || echo "not-built")"
    errs=0; leaks=0; bytes=0
    if [ -f "$r" ]; then
      errs=$(grep -c "ERROR: AddressSanitizer" "$r" || true)
      leaks=$(grep -cE "^(Direct|Indirect) leak" "$r" || true)
      bytes=$(sed -n 's/^SUMMARY: AddressSanitizer: \([0-9]*\) byte.*/\1/p' "$r" | head -1)
    fi
    printf "%-32s %-12s %6s %8s %12s\n" "$name" "$st" "$errs" "$leaks" "${bytes:-0}"
  done <"$list"
  echo
  echo "AddressSanitizer errors (first line of each):"
  grep -h "ERROR: AddressSanitizer" "$out"/reports/*.txt 2>/dev/null | sed 's/==[0-9]*==//' | sort | uniq -c | sort -rn || true
  echo
  echo "Top leak sites (first frame outside the allocator, by number of leak reports):"
  awk '/^(Direct|Indirect) leak/ {inleak=1; next}
       inleak && /#[0-9]+ / && !/malloc|calloc|realloc|strdup|asan|interceptor/ {
         sub(/^ *#[0-9]+ 0x[0-9a-f]+ in /, ""); sub(/ \/[^ ]*\//, " "); print; inleak=0 }' \
      "$out"/reports/*.txt 2>/dev/null | sort | uniq -c | sort -rn | head -25
} | tee "$out/summary.txt"
echo "reports: $out/reports"
