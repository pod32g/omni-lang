#!/usr/bin/env bash
# Runs every validation project on both backends and compares the output
# with the project's expected.txt.
#
#   cd omni && make build-runtime && go build -o bin/omnic ./cmd/omnic && go build -o bin/omnir ./cmd/omnir
#   examples/projects/run_all.sh            # all projects
#   examples/projects/run_all.sh calc json  # selected projects
#
# Each project's `backends` file lists the backends it is expected to pass
# on; the script exits non-zero only if one of those fails. Results on the
# other backend are still reported (they document known failures).
#
# Output noise that is being removed elsewhere is filtered: the C runtime's
# "OmniLang program result: N" line, and the VM's trailing print of main's
# return value.
set -u
here="$(cd "$(dirname "$0")" && pwd)"
omni="$(cd "$here/../.." && pwd)"
omnic="$omni/bin/omnic"
omnir="$omni/bin/omnir"
tmp="$(mktemp -d)"
trap 'rm -rf "$tmp"' EXIT
export DYLD_LIBRARY_PATH="$omni/runtime/posix${DYLD_LIBRARY_PATH:+:$DYLD_LIBRARY_PATH}"
export LD_LIBRARY_PATH="$omni/runtime/posix${LD_LIBRARY_PATH:+:$LD_LIBRARY_PATH}"

# with_timeout SECONDS cmd... (omnir ignores SIGALRM, so kill -9 the child)
with_timeout() {
  perl -e 'my $t = shift; my $pid = fork(); if (!$pid) { exec @ARGV; exit 127 }
           $SIG{ALRM} = sub { kill 9, $pid; print STDERR "[timeout]\n"; exit 124 };
           alarm $t; waitpid($pid, 0); exit($? >> 8)' "$@"
}

projects=("$@")
if [ ${#projects[@]} -eq 0 ]; then
  for d in "$here"/*/; do projects+=("$(basename "$d")"); done
fi

status=0
for p in "${projects[@]}"; do
  dir="$here/$p"
  main="$dir/$p.omni"
  expected="$dir/expected.txt"
  wanted="$(cat "$dir/backends" 2>/dev/null || echo "c vm")"
  for backend in c vm; do
    out="$tmp/$p.$backend.out"
    if [ "$backend" = c ]; then
      if ! with_timeout 120 "$omnic" "$main" -o "$tmp/$p.bin" >"$tmp/$p.clog" 2>&1; then
        echo "compile failed" >"$out"
      else
        (cd "$dir" && with_timeout 30 "$tmp/$p.bin") 2>&1 | grep -v '^OmniLang program result: ' >"$out"
      fi
    else
      (cd "$dir" && with_timeout 60 "$omnir" "$main") >"$out" 2>&1
      # Drop the VM's print of main's return value if present.
      if ! cmp -s "$out" "$expected" && [ "$(tail -n 1 "$out")" = "0" ]; then
        sed '$d' "$out" >"$out.trim" && mv "$out.trim" "$out"
      fi
    fi
    if cmp -s "$out" "$expected"; then
      result=PASS
    else
      result=FAIL
    fi
    case " $wanted " in
      *" $backend "*) required=required ;;
      *) required="expected to fail" ;;
    esac
    printf '%-10s %-3s %s (%s)\n' "$p" "$backend" "$result" "$required"
    if [ "$result" = FAIL ] && [ "$required" = required ]; then
      status=1
      diff "$expected" "$out" | head -20
    fi
  done
done
exit $status
